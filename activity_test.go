package main

import (
	"testing"
	"time"
)

func TestActivity(t *testing.T) {
	d := new(dashboard)
	if err := d.openState(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer d.db.Close()
	now := time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)
	d.pending = []entry{{State: "Sent", Output: 42, Finished: now.Unix(), File: "Film.mp4"}, {State: "Failed", Finished: now.Add(-2 * time.Hour).Unix()}}
	for range 102 {
		d.pending = append(d.pending, entry{State: "Skipped", Finished: now.Unix()})
	}
	if err := d.saveState(); err != nil {
		t.Fatal(err)
	}
	page, count, err := d.filteredPage(0, "Sent", "film")
	if err != nil || count != 1 || len(page) != 1 {
		t.Fatal(page, count, err)
	}
	if err := d.saveUsage(now.Unix(), map[string]float64{"cpu": 50, "AMD": 0, "NVIDIA": 67}); err != nil {
		t.Fatal(err)
	}
	for _, period := range []string{"1h", "6h", "12h", "24h", "7d", "1m", "6m", "12m"} {
		data, err := d.activity(now, period)
		if err != nil || len(data) != 24 {
			t.Fatal(period, err)
		}
		var failures int64
		for _, b := range data {
			failures += b.Failed
		}
		last := data[23]
		if last.Bytes != 42 || last.Sent != 1 || last.Jobs != 103+last.Failed || len(last.GPUs) != 2 || last.GPUs["NVIDIA"] != 67 || last.CPU == nil || *last.CPU != 50 || (failures == 0) != (period == "1h") {
			t.Fatal(period, last, failures)
		}
		if period == "1m" && time.Unix(data[0].Start, 0).UTC().Day() != 28 {
			t.Fatal(data[0])
		}
	}
	a := parseCPU("cpu 10 0 0 10 0 0 0 0 0 0")
	b := parseCPU("cpu 15 0 0 25 0 0 0 0 0 0")
	if b.busy(a) == nil || *b.busy(a) != 25 || a.busy(b) != nil {
		t.Fatal(a, b)
	}
}
