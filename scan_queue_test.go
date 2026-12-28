package main

import (
	"context"
	"strconv"
	"testing"
	"time"
)

func waitScans(t *testing.T, d *dashboard, n int) {
	t.Helper()
	limit := time.Now().Add(3 * time.Second)
	for time.Now().Before(limit) {
		d.Lock()
		count := len(d.scanWaiters)
		d.Unlock()
		if count == n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("waiting scan count did not reach", n)
}

func TestScanBurst(t *testing.T) {
	var d dashboard
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, _ := d.begin("app", request{Op: "convert"}, cancel, true)
	started := make(chan *entry, 92)
	for i := range 92 {
		q := request{Op: "scan", Path: strconv.Itoa(i) + ".mp4"}
		go func() {
			j, _ := d.startScan(ctx, "app", q, cancel)
			started <- j
		}()
		waitScans(t, &d, i+1)
	}
	d.finish(first, false)
	for i := range 92 {
		select {
		case j := <-started:
			if j == nil || j.File != strconv.Itoa(i)+".mp4" {
				t.Fatal("scan out of order", i, j)
			}
			d.finish(j, false)
		case <-ctx.Done():
			t.Fatal("scan stalled", i)
		}
	}
	if len(d.Queue)+len(d.Running)+len(d.scanWaiters) != 0 {
		t.Fatal("queue did not drain")
	}
}

func TestScanDisconnect(t *testing.T) {
	var d dashboard
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, _ := d.begin("app", request{Op: "convert"}, cancel, true)
	done := make(chan result, 1)
	q := request{Op: "scan", Path: "clip.mp4"}
	go func() { _, r := d.startScan(ctx, "app", q, cancel); done <- r }()
	waitScans(t, &d, 1)
	if j, r := d.startScan(ctx, "app", q, cancel); j != nil || r.Detail != "Already queued" {
		t.Fatal(r)
	}
	cancel()
	if r := <-done; r.State != "Cancelled" || len(d.Queue) != 0 {
		t.Fatal(r)
	}
	d.finish(first, false)
}
