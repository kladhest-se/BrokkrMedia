package main

import (
	"context"
	"time"
)

// Keep a live scan request attached to its queue entry for a short burst.
// Longer waits fall back to the existing client retry protocol.
func (d *dashboard) startScan(ctx context.Context, app string, q request, stop context.CancelFunc) (*entry, result) {
	id := jobKey(app, q)
	d.Lock()
	defer d.Unlock()
	if d.scanWaiters[id] != nil {
		return nil, result{State: "Waiting", Detail: "Already queued"}
	}
	job, wait := d.beginLocked(app, q, stop, true)
	if job != nil || wait.State != "Waiting" || (wait.Detail != "Queued" && wait.Detail != "Worker busy") {
		return job, wait
	}
	if d.scanWaiters == nil {
		d.scanWaiters = make(map[string]chan struct{})
	}
	ready := make(chan struct{}, 1)
	d.scanWaiters[id] = ready
	defer delete(d.scanWaiters, id)
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		d.Unlock()
		expired := false
		select {
		case <-ctx.Done():
		case <-timer.C:
			expired = true
		case <-ready:
		}
		d.Lock()
		if ctx.Err() != nil {
			for i, j := range d.Queue {
				if j.ID == id {
					d.Queue = append(d.Queue[:i], d.Queue[i+1:]...)
					j.State = "Interrupted"
					j.Detail = "Scan client disconnected"
					d.record(j)
					d.persist()
					break
				}
			}
			return nil, result{State: "Cancelled", Detail: "Scan client disconnected"}
		}
		job, wait = d.beginLocked(app, q, stop, true)
		if expired || job != nil || wait.State != "Waiting" || (wait.Detail != "Queued" && wait.Detail != "Worker busy") {
			return job, wait
		}
	}
}

// Called with the dashboard locked. Wake only the head so a large library
// does not cause every queued request to rewrite the queue on each finish.
func (d *dashboard) wakeScans() {
	if len(d.scanWaiters) == 0 {
		return
	}
	free := len(d.Running) < max(1, d.Parallel)
	now := time.Now().Unix()
	for _, j := range d.Queue {
		cancelled := j.State == "Cancelled"
		if !cancelled && (j.Detail == "Outside conversion hours" || now-j.Seen >= 25) {
			continue
		}
		if cancelled || d.Paused || d.Bench.Running || free {
			if ch := d.scanWaiters[j.ID]; ch != nil {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
		}
		if !cancelled {
			free = false
		}
	}
}
