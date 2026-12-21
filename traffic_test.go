package main

import (
	"testing"
	"time"
)

func TestTrafficAggregationAndMonthlyAlert(t *testing.T) {
	s := testStore(t)
	id := testServer(t, s)
	v, e := s.Server(id)
	if e != nil {
		t.Fatal(e)
	}
	v.Config.Traffic = TrafficAlertConfig{Enabled: true, QuotaGB: 10, ThresholdGB: 1, Scope: "receive", Channels: []string{"feishu"}}
	if _, e = s.SaveServer(id, v.Config, v.Revision); e != nil {
		t.Fatal(e)
	}
	at := time.Now().Unix() - 20
	result, e := s.DB.Exec(`INSERT INTO history(server_id,at,cpu,memory,restarts) VALUES(?,?,?,?,?)`, id, at, 1, 2, "{}")
	if e != nil {
		t.Fatal(e)
	}
	sampleID, _ := result.LastInsertId()
	if _, e = s.DB.Exec(`INSERT INTO network_history(sample_id,receive,transmit,packets,receive_bytes,transmit_bytes,interface_bytes) VALUES(?,?,?,?,?,?,?)`, sampleID, 1, 1, 1, 1200000000, 300000000, `{"eth0":[1200000000,300000000]}`); e != nil {
		t.Fatal(e)
	}
	usage, e := s.Traffic(id, "month")
	if e != nil || usage.ReceiveBytes != 1200000000 || usage.TransmitBytes != 300000000 {
		t.Fatalf("unexpected traffic usage: %+v, %v", usage, e)
	}
	v, _ = s.Server(id)
	c, _ := s.Config()
	v.SampleAt = at
	s.inspectTraffic(v, c, map[string]bool{})
	alerts := s.Alerts(id)
	if len(alerts) != 1 || alerts[0].Key != id+":traffic:monthly" {
		t.Fatalf("monthly traffic alert missing: %+v", alerts)
	}
	loc, _ := time.LoadLocation(c.Service.Timezone)
	currentStart := time.Date(time.Now().In(loc).Year(), time.Now().In(loc).Month(), 1, 0, 0, 0, 0, loc).Unix()
	result, _ = s.DB.Exec(`INSERT INTO history(server_id,at,cpu,memory,restarts) VALUES(?,?,?,?,?)`, id, currentStart, 1, 2, "{}")
	sampleID, _ = result.LastInsertId()
	_, _ = s.DB.Exec(`INSERT INTO network_history(sample_id,receive,transmit,packets,receive_bytes,transmit_bytes,interface_bytes) VALUES(?,?,?,?,?,?,?)`, sampleID, 1, 1, 1, 999, 999, `{}`)
	previous, e := s.Traffic(id, "prev")
	if e != nil || previous.TotalBytes != 0 {
		t.Fatalf("current-month boundary leaked into previous month: %+v, %v", previous, e)
	}
}

func TestTrafficSamplerCarriesCounterDeltas(t *testing.T) {
	p := networkSampler{at: time.Unix(100, 0), previous: map[string]networkCounters{
		"eth0": {index: 2, values: [8]uint64{100, 1, 0, 0, 200, 2, 0, 0}},
	}}
	out := p.sample(time.Unix(110, 0), map[string]networkCounters{
		"eth0": {index: 2, values: [8]uint64{160, 3, 0, 0, 260, 5, 0, 0}},
	}, time.Minute)
	if len(out) != 1 || !out[0].Ready || out[0].ReceiveBytesTotal != 160 || out[0].TransmitBytesTotal != 260 || out[0].ReceiveBytesDelta != 60 || out[0].TransmitBytesDelta != 60 {
		t.Fatalf("unexpected counter sample: %+v", out)
	}
}

func TestQueueNoticeChannelsDeduplicates(t *testing.T) {
	s := testStore(t)
	c, rev := s.Config()
	c.Notifications.EnabledChannels = []string{"feishu", "bark"}
	if e := s.SaveConfig(c, rev, nil); e != nil {
		t.Fatal(e)
	}
	s.QueueNoticeChannels([]string{"feishu", "bark", "feishu"}, "traffic")
	var count int
	if e := s.DB.QueryRow(`SELECT count(*) FROM outbox`).Scan(&count); e != nil || count != 2 {
		t.Fatalf("unexpected outbox rows: %d, %v", count, e)
	}
}

func TestTrafficLedgerKeepsExactIntervalsAndGaps(t *testing.T) {
	s := testStore(t)
	id := testServer(t, s)
	snap := Snapshot{
		Network:         []NetworkInterface{{Name: "eth0", Ready: true, ReceiveBytesDelta: 100, TransmitBytesDelta: 40}},
		NetworkCounters: true, NetworkIntervalStart: 100, NetworkIntervalEnd: 110, NetworkIntervalComplete: true,
	}
	if err := s.SaveSample(id, &snap); err != nil {
		t.Fatal(err)
	}
	// Retrying the same poll must not double count the interval.
	if err := s.SaveSample(id, &snap); err != nil {
		t.Fatal(err)
	}
	usage, err := s.TrafficRange(id, 100, 110)
	if err != nil || !usage.Exact || usage.ReceiveBytes != 100 || usage.TransmitBytes != 40 || usage.CoveredSeconds != 10 || usage.MissingSeconds != 0 {
		t.Fatalf("unexpected exact usage: %+v, %v", usage, err)
	}
	var rows int
	if err := s.DB.QueryRow(`SELECT count(*) FROM traffic_ledger WHERE server_id=?`, id).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("duplicate interval was stored: rows=%d err=%v", rows, err)
	}
	// An explicit incomplete interval is a gap, never an estimated delta.
	snap.NetworkIntervalStart, snap.NetworkIntervalEnd = 110, 120
	snap.NetworkIntervalComplete = false
	if err := s.SaveSample(id, &snap); err != nil {
		t.Fatal(err)
	}
	usage, err = s.TrafficRange(id, 100, 120)
	if err != nil || usage.Exact || usage.ReceiveBytes != 100 || usage.TransmitBytes != 40 || usage.MissingSeconds != 10 || usage.UnknownIntervals != 1 {
		t.Fatalf("unexpected partial usage: %+v, %v", usage, err)
	}
}

func TestTrafficLedgerSurvivesMetricPruning(t *testing.T) {
	s := testStore(t)
	id := testServer(t, s)
	snap := Snapshot{
		Network:         []NetworkInterface{{Name: "eth0", Ready: true, ReceiveBytesDelta: 7, TransmitBytesDelta: 9}},
		NetworkCounters: true, NetworkIntervalStart: unixNow() - 100, NetworkIntervalEnd: unixNow() - 90, NetworkIntervalComplete: true,
	}
	if err := s.SaveSample(id, &snap); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE history SET at=1 WHERE server_id=?`, id); err != nil {
		t.Fatal(err)
	}
	c, rev := s.Config()
	c.Storage.MetricsDays = 1
	c.Storage.TrafficDays = 400
	if err := s.SaveConfig(c, rev, nil); err != nil {
		t.Fatal(err)
	}
	s.Prune()
	var ledger, history int
	if err := s.DB.QueryRow(`SELECT count(*) FROM traffic_ledger WHERE server_id=?`, id).Scan(&ledger); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRow(`SELECT count(*) FROM history WHERE server_id=?`, id).Scan(&history); err != nil {
		t.Fatal(err)
	}
	if ledger != 1 || history != 0 {
		t.Fatalf("metric pruning changed traffic ledger: ledger=%d history=%d", ledger, history)
	}
}

func TestTrafficSinceBootUsesReportedUptime(t *testing.T) {
	s := testStore(t)
	id := testServer(t, s)
	server, err := s.Server(id)
	if err != nil {
		t.Fatal(err)
	}
	at := unixNow()
	server.SampleAt = at
	server.Snapshot.At = at
	server.Snapshot.Uptime = 3600
	server.Snapshot.NetworkCounters = true
	server.Snapshot.Network = []NetworkInterface{{Name: "eth0", ReceiveBytesTotal: 500, TransmitBytesTotal: 700}}
	if _, err := s.DB.Exec(`UPDATE servers SET sample_at=?,snapshot=? WHERE id=?`, at, encode(server.Snapshot), id); err != nil {
		t.Fatal(err)
	}
	usage, err := s.Traffic(id, "boot")
	if err != nil || usage.Period != "boot" || usage.Label != "开机以来" || usage.BootAt != at-3600 || usage.Start != at-3600 || !usage.CounterTotal || usage.ReceiveBytes != 500 || usage.TransmitBytes != 700 || usage.TotalBytes != 1200 {
		t.Fatalf("unexpected since-boot usage: %+v, %v", usage, err)
	}
}
