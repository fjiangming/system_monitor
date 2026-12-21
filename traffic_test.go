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
