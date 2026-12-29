package main

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

type limits struct {
	Cores, ClientSlots                       int
	ProtectPlex, HardwareDecode, Maintenance bool
}
type engineLoad struct {
	Encode, Decode                   int
	Available                        bool
	EncodeAvailable, DecodeAvailable bool
}
type resourceKey struct{}
type benchmarkRecord struct {
	Device, Stage string
	At            int64
	Results       []string
}

func (w *Worker) resources() limits {
	w.ui.Lock()
	defer w.ui.Unlock()
	return w.ui.Limits
}
func (d *dashboard) atLimit(client string) bool {
	n := d.Limits.ClientSlots
	if n == 0 {
		return false
	}
	for _, j := range d.Running {
		if j.Client == client {
			n--
		}
	}
	return n <= 0
}

func draining() bool {
	dir := os.Getenv("BROKKR_STATE")
	if dir == "" {
		return false
	}
	st, e := os.Stat(filepath.Join(dir, "drain"))
	return e == nil && time.Since(st.ModTime()) < time.Minute
}
func (w *Worker) drainMonitor() {
	dir := os.Getenv("BROKKR_STATE")
	if dir == "" {
		return
	}
	os.WriteFile(filepath.Join(dir, "drain-supported"), []byte("1"), 0600)
	for {
		if draining() {
			w.ui.Lock()
			idle := len(w.ui.Running) == 0 && !w.ui.Bench.Running
			w.ui.Unlock()
			if idle {
				os.WriteFile(filepath.Join(dir, "idle"), []byte("idle"), 0600)
			}
		}
		time.Sleep(time.Second)
	}
}
func resourcesContext(ctx context.Context, l limits) context.Context {
	return context.WithValue(ctx, resourceKey{}, l)
}
