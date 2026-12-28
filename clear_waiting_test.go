package main

import (
	"context"
	"testing"
	"time"
)

func TestClearWaitingLiveScan(t *testing.T) {
	var d dashboard
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	active, _ := d.begin("alpha", request{Op: "convert"}, cancel, true)
	done := make(chan result, 1)
	go func() { _, r := d.startScan(ctx, "beta", request{Op: "scan", Path: "clip.mp4"}, cancel); done <- r }()
	waitScans(t, &d, 1)
	d.Lock()
	err := d.action("clearWaiting", "", 0, 0)
	d.persist()
	d.Unlock()
	select {
	case r := <-done:
		if err != nil || r.State != "Cancelled" || len(d.Queue) != 0 || len(d.History) != 1 || d.Running[active.ID] != active || ctx.Err() != nil {
			t.Fatal(err, r)
		}
	case <-ctx.Done():
		t.Fatal("scan did not wake")
	}
	d.finish(active, false)
}

func TestClearWaitingRestart(t *testing.T) {
	dir := t.TempDir()
	var d dashboard
	if err := d.openState(dir); err != nil {
		t.Fatal(err)
	}
	d.Paused = true
	q := request{Op: "convert", Path: "clip.mkv"}
	for _, app := range []string{"alpha", "beta"} {
		d.begin(app, q, nil, true)
	}
	if err := d.action("clearWaiting", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	d.persist()
	d.db.Close()
	var restored dashboard
	if err := restored.openState(dir); err != nil {
		t.Fatal(err)
	}
	defer restored.db.Close()
	if len(restored.Queue) != 0 || len(restored.History) != 2 {
		t.Fatal("clear not persisted")
	}
	id := jobKey("alpha", q)
	if j, _ := restored.lookupJob("beta", id); j.ID != "" {
		t.Fatal("cross-client leak")
	}
	if j, _ := restored.lookupJob("alpha", id); j.State != "Cancelled" {
		t.Fatal(j)
	}
	restored.Paused = false
	for _, app := range []string{"alpha", "beta"} {
		if j, r := restored.begin(app, q, nil, true); j != nil || r.State != "Cancelled" {
			t.Fatal(r)
		}
	}
	if j, _ := restored.begin("alpha", q, nil, true); j == nil {
		t.Fatal("explicit retry blocked")
	}
}
