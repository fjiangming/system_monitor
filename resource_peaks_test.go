package main

import (
	"database/sql"
	"encoding/json"
	"math"
	"net/http"
	"path/filepath"
	"testing"
)

func resourceFixture(t *testing.T, s *Store, id string, at int64, snapshot *Snapshot) {
	t.Helper()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	memory := 0.0
	if snapshot.MemoryTotal > 0 {
		memory = float64(snapshot.MemoryUsed) / float64(snapshot.MemoryTotal) * 100
	}
	row, err := tx.Exec(`INSERT INTO history(server_id,at,cpu,memory,restarts) VALUES(?,?,?,?,'{}')`, id, at, snapshot.CPU, memory)
	if err != nil {
		t.Fatal(err)
	}
	sampleID, err := row.LastInsertId()
	if err == nil {
		err = saveResourceHistory(tx, sampleID, snapshot)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestResourcePeaksUseAllRetainedSamplesNotChartLimit(t *testing.T) {
	s := testStore(t)
	id := testServer(t, s)
	other := testServer(t, s)
	now := unixNow()
	if _, err := s.DB.Exec(`DELETE FROM history`); err != nil {
		t.Fatal(err)
	}
	base := Snapshot{Cores: 4, CPU: 10, MemoryUsed: 2 << 30, MemoryTotal: 8 << 30}
	for i := 0; i < 130; i++ {
		resourceFixture(t, s, id, now-int64(i*10), &base)
	}
	high := base
	high.CPU, high.MemoryUsed = 90, 6<<30
	resourceFixture(t, s, id, now-3600, &high)
	high.CPU, high.MemoryUsed = 95, 7<<30
	resourceFixture(t, s, id, now-2*86400, &high)
	high.CPU, high.MemoryUsed = 100, 8<<30
	resourceFixture(t, s, id, now-8*86400, &high)
	resourceFixture(t, s, id, now+3600, &high)
	resourceFixture(t, s, other, now, &high)
	day, err := s.ResourcePeaks(id, "24h", now)
	if err != nil {
		t.Fatal(err)
	}
	if day.Samples != 131 || day.CPU == nil || day.CPU.Percent != 90 || day.CPU.At != now-3600 || day.CPU.Cores != 4 || day.Memory.Percent != 75 || day.Memory.MemoryUsed != 6<<30 {
		t.Fatalf("unexpected daily peaks: %+v CPU=%+v memory=%+v", day, day.CPU, day.Memory)
	}
	if len(s.History(id)) != 120 || day.CPU.Average >= 90 || day.MaxGapSeconds < 80000 {
		t.Fatal("chart limit, average or incomplete observation is incorrect")
	}
	week, err := s.ResourcePeaks(id, "7d", now)
	if err != nil || week.Samples != 132 || week.CPU.Percent != 95 || week.Memory.Percent != 87.5 {
		t.Fatalf("weekly peaks: %+v %v", week, err)
	}
	month, err := s.ResourcePeaks(id, "30d", now)
	if err != nil || month.Samples != week.Samples || month.RetentionDays != 7 || month.CPU.Percent != 95 {
		t.Fatalf("ignored configured retention: %+v %v", month, err)
	}
	c, rev := s.Config()
	c.Storage.MetricsDays = 30
	if err := s.SaveConfig(c, rev, nil); err != nil {
		t.Fatal(err)
	}
	month, err = s.ResourcePeaks(id, "30d", now)
	if err != nil || month.Samples != 133 || month.CPU.Percent != 100 || month.Memory.Percent != 100 {
		t.Fatalf("monthly peaks: %+v %v", month, err)
	}
}

func TestResourcePeaksBoundariesTiesAndInvalidSamples(t *testing.T) {
	s := testStore(t)
	id := testServer(t, s)
	now := unixNow()
	_, _ = s.DB.Exec(`DELETE FROM history`)
	base := Snapshot{Cores: 4, CPU: 50, MemoryUsed: 4 << 30, MemoryTotal: 8 << 30}
	for _, at := range []int64{now - 86400, now} {
		resourceFixture(t, s, id, at, &base)
	}
	outside := base
	outside.CPU, outside.MemoryUsed = 99, 7<<30
	resourceFixture(t, s, id, now-86401, &outside)
	resourceFixture(t, s, id, now+1, &outside)
	invalid := Snapshot{Cores: 4, CPU: 101, MemoryUsed: 9 << 30, MemoryTotal: 8 << 30}
	resourceFixture(t, s, id, now-1, &invalid)
	invalid.CPU, invalid.MemoryTotal = 80, 0
	invalid.Errors = []string{"CPU 采集失败"}
	resourceFixture(t, s, id, now-2, &invalid)
	zero := Snapshot{Cores: 4, MemoryTotal: 8 << 30}
	resourceFixture(t, s, id, now-3, &zero)
	got, err := s.ResourcePeaks(id, "24h", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Samples != 5 || got.CPUSamples != 3 || got.MemorySamples != 3 || got.CPU.Percent != 50 || got.CPU.At != now || got.Memory.At != now || math.Abs(got.CPU.Average-100.0/3) > 0.001 {
		t.Fatalf("unexpected boundaries or invalid samples: %+v cpu=%+v memory=%+v", got, got.CPU, got.Memory)
	}
	_, _ = s.DB.Exec(`DELETE FROM history`)
	resourceFixture(t, s, id, now, &invalid)
	got, err = s.ResourcePeaks(id, "24h", now)
	if err != nil || got.CPU != nil || got.Memory != nil {
		t.Fatalf("missing resources became zero readings: %+v %v", got, err)
	}
	if _, err = s.ResourcePeaks(id, "invalid", now); err == nil {
		t.Fatal("accepted unbounded range")
	}
	if _, err = s.ResourcePeaks("missing", "24h", now); err != sql.ErrNoRows {
		t.Fatal("missing server", err)
	}
}

func TestResourcePeaksPersistUpgradeAndFollowRetention(t *testing.T) {
	root := filepath.Join(t.TempDir(), "hub")
	s, err := openStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	id := testServer(t, s)
	now := unixNow()
	_, _ = s.DB.Exec(`DELETE FROM history`)
	if _, err = s.DB.Exec(`DROP TABLE resource_history`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(`INSERT INTO history(server_id,at,cpu,memory,restarts) VALUES(?,?,95,90,'{}')`, id, now-60); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openStore(root)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := s.ResourcePeaks(id, "24h", now)
	if err != nil || legacy.CPU.Percent != 95 || legacy.Memory.Percent != 90 || legacy.CPU.Cores != 0 || legacy.Memory.MemoryTotal != 0 {
		t.Fatalf("legacy record lost or given invented capacity: %+v %v", legacy, err)
	}
	newer := Snapshot{Cores: 4, CPU: 20, MemoryUsed: 3 << 30, MemoryTotal: 8 << 30}
	if err = s.SaveSample(id, &newer); err != nil {
		t.Fatal(err)
	}
	newer.Cores, newer.MemoryTotal = 2, 16<<30
	resourceFixture(t, s, id, now-30, &newer)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openStore(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ResourcePeaks(id, "24h", unixNow())
	if err != nil || !got.CapacityChanged || got.CPU.Percent != 95 {
		t.Fatalf("capacity changes or historical peak lost: %+v %v", got, err)
	}
	if _, err = s.DB.Exec(`UPDATE history SET at=1`); err != nil {
		t.Fatal(err)
	}
	s.Prune()
	var count int
	if err = s.DB.QueryRow(`SELECT COUNT(*) FROM resource_history`).Scan(&count); err != nil || count != 0 {
		t.Fatal("resource metadata escaped history retention", count, err)
	}
	got, err = s.ResourcePeaks(id, "24h", unixNow())
	if err != nil || got.Samples != 0 || got.CPU != nil || got.Memory != nil {
		t.Fatalf("expired peak remained or became zero: %+v %v", got, err)
	}
}

func TestResourcePeaksDetectInternalAndTrailingGaps(t *testing.T) {
	s := testStore(t)
	id := testServer(t, s)
	now := unixNow()
	_, _ = s.DB.Exec(`DELETE FROM history`)
	_, err := s.DB.Exec(`WITH RECURSIVE points(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM points WHERE n<2880)
INSERT INTO history(server_id,at,cpu,memory,restarts) SELECT ?,?+n*30,25,50,'{}' FROM points`, id, now-86400)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ResourcePeaks(id, "24h", now)
	if err != nil || got.Samples != 2881 || got.MaxGapSeconds != 30 || got.CPU.Average != 25 || got.Memory.Average != 50 {
		t.Fatalf("complete window: %+v %v", got, err)
	}
	if _, err := s.DB.Exec(`DELETE FROM history WHERE at>? AND at<?`, now-1000, now-500); err != nil {
		t.Fatal(err)
	}
	got, err = s.ResourcePeaks(id, "24h", now)
	if err != nil || got.MaxGapSeconds != 540 {
		t.Fatalf("internal gap hidden: %+v %v", got, err)
	}
	got, err = s.ResourcePeaks(id, "24h", now+1800)
	if err != nil || got.MaxGapSeconds != 1800 {
		t.Fatalf("offline tail hidden: %+v %v", got, err)
	}
}

func TestResourcePeaksAPIAuthenticationAndReadOnlyViewer(t *testing.T) {
	s := testStore(t)
	id := testServer(t, s)
	h := newHubAPI(s, make(chan struct{}, 1))
	url := "/api/resource-peaks?id=" + id
	if w := requestJSON(t, h, url, nil, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous resource access", w.Code)
	}
	if err := s.Setup(s.SetupCode(), "admin", "a-long-test-password"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveUser("", "reader", "viewer", "a-long-viewer-password", true); err != nil {
		t.Fatal(err)
	}
	for _, username := range []string{"admin", "reader"} {
		password := "a-long-test-password"
		if username == "reader" {
			password = "a-long-viewer-password"
		}
		token, _, _, err := s.Login(username, password, "127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			query  string
			status int
		}{
			{url, 200}, {url + "&range=7d", 200}, {url + "&range=30d", 200},
			{url + "&range=0", 400}, {"/api/resource-peaks?id=missing", 404},
		} {
			w := requestJSON(t, h, tc.query, nil, token, "")
			if w.Code != tc.status {
				t.Fatalf("%s %s returned %d: %s", username, tc.query, w.Code, w.Body.String())
			}
			if tc.status == 200 {
				var peaks ResourcePeaks
				if err := json.Unmarshal(w.Body.Bytes(), &peaks); err != nil || peaks.Memory == nil || peaks.Memory.Percent != 25 {
					t.Fatalf("invalid API summary: %s (%v)", w.Body.String(), err)
				}
			}
		}
	}
	token, _, _, err := s.Login("admin", "a-long-test-password", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DROP TABLE resource_history`); err != nil {
		t.Fatal(err)
	}
	if w := requestJSON(t, h, url, nil, token, ""); w.Code != http.StatusInternalServerError {
		t.Fatal("storage failure was presented as empty history", w.Code, w.Body.String())
	}
}
