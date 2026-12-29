package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type capacity struct {
	Hostname                              string   `json:",omitempty"`
	WorkerID                              string   `json:",omitempty"`
	Aliases                               []string `json:",omitempty"`
	Parallel, Running, Waiting, FreeSlots int
	Busy, Paused, Benchmarking, Allowed   bool
	Reason                                string
}

func (w *Worker) capacity(out http.ResponseWriter, r *http.Request, app string, profile clientProfile) {
	if r.Method != "GET" {
		out.Header().Set("Allow", "GET")
		http.Error(out, "Use GET", 405)
		return
	}
	params := r.URL.Query()
	op := params.Get("op")
	if op != "" && op != "scan" && op != "convert" {
		http.Error(out, "Invalid operation", 400)
		return
	}
	if root := params.Get("root"); root != "" && !filepath.IsAbs(w.mediaRoots(app, profile)[root]) {
		http.Error(out, "Unknown root", 403)
		return
	}
	if params.Get("shared") == "1" && !filepath.IsAbs(w.outputFolder(app, profile)) {
		http.Error(out, "Shared output unavailable", 403)
		return
	}
	allowed := op == "scan" || w.allowed()
	d := &w.ui
	d.Lock()
	c := capacity{Parallel: max(1, d.Parallel), Running: len(d.Running), Paused: d.Paused || d.Limits.Maintenance || draining() || d.atLimit(app), Benchmarking: d.Bench.Running, Allowed: allowed}
	now := time.Now().Unix()
	for _, j := range d.Queue {
		if j.State != "Cancelled" && now-j.Seen <= 90 && (op != "scan" || j.Detail != "Outside conversion hours") {
			c.Waiting++
		}
	}
	d.Unlock()
	if params.Get("identity") == "1" {
		c.Hostname, _ = os.Hostname()
		if w.workerFolder(w.BaseDir) {
			c.WorkerID = w.workerID
		}
		for alias := range w.mediaRoots(app, profile) {
			c.Aliases = append(c.Aliases, alias)
		}
		slices.Sort(c.Aliases)
	}
	switch {
	case c.Paused:
		c.Reason = "Paused"
	case c.Benchmarking:
		c.Reason = "Benchmark running"
	case !allowed:
		c.Reason = "Outside conversion hours"
	case c.Waiting > 0:
		c.Reason = "Queued work"
	case c.Running >= c.Parallel:
		c.Reason = "No free slots"
	default:
		c.FreeSlots = c.Parallel - c.Running
	}
	c.Busy = c.FreeSlots == 0
	out.Header().Set("Content-Type", "application/json")
	json.NewEncoder(out).Encode(c)
}
