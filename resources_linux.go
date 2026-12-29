package main

import (
	"context"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func plexBusy() bool {
	files, _ := filepath.Glob("/proc/[0-9]*/comm")
	for _, f := range files {
		if strings.HasPrefix(readText(f), "Plex Transcoder") {
			return true
		}
	}
	return false
}

// Restrict only this FFmpeg process, including decoder and filtering threads.
// Use the service's allowed CPU set so containers and systemd limits are respected.
func manageProcess(ctx context.Context, pid int, report func(engineLoad)) func() {
	l, _ := ctx.Value(resourceKey{}).(limits)
	var allowed unix.CPUSet
	canLimit := unix.SchedGetaffinity(0, &allowed) == nil && (l.Cores > 0 || l.ProtectPlex)
	base := "/proc/" + strconv.Itoa(pid)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var lastE, lastD int64
		var hadE, hadD bool
		then := time.Now()
		for {
			if canLimit {
				n := allowed.Count()
				if l.Cores > 0 {
					n = min(n, l.Cores)
				}
				if l.ProtectPlex && plexBusy() {
					n = max(1, n/2)
				}
				cpus := allowed
				for i := 0; i < 1024; i++ {
					if cpus.IsSet(i) {
						if n <= 0 {
							cpus.Clear(i)
						}
						n--
					}
				}
				tasks, _ := os.ReadDir(base + "/task")
				for _, task := range tasks {
					if tid, e := strconv.Atoi(task.Name()); e == nil {
						unix.SchedSetaffinity(tid, &cpus)
					}
				}
			}
			if report != nil {
				var enc, dec int64
				hasE, hasD := false, false
				seen := map[string]bool{}
				files, _ := filepath.Glob(base + "/fdinfo/*")
				for _, f := range files {
					text := readText(f)
					if !strings.Contains(text, "drm-engine-") {
						continue
					}
					var id string
					for _, line := range strings.Split(text, "\n") {
						if strings.HasPrefix(line, "drm-client-id:") {
							id = line
						}
					}
					if id != "" && seen[id] {
						continue
					}
					seen[id] = true
					for _, line := range strings.Split(text, "\n") {
						fields := strings.Fields(line)
						if len(fields) != 3 || fields[2] != "ns" {
							continue
						}
						value, err := strconv.ParseInt(fields[1], 10, 64)
						if err != nil || value < 0 {
							continue
						}
						switch strings.TrimSuffix(fields[0], ":") {
						case "drm-engine-enc", "drm-engine-encode":
							enc += value
							hasE = true
						case "drm-engine-dec", "drm-engine-decode":
							dec += value
							hasD = true
						}
					}
				}
				now := time.Now()
				delta := max(int64(now.Sub(then)), 1)
				pct := func(n int64) int { return int(max(0, min(100, 100*n/delta))) }
				// Only compare counters present in both consecutive samples.
				eOK, dOK := hasE && hadE && enc >= lastE, hasD && hadD && dec >= lastD
				load := engineLoad{Available: eOK || dOK, EncodeAvailable: eOK, DecodeAvailable: dOK}
				if eOK {
					load.Encode = pct(enc - lastE)
				}
				if dOK {
					load.Decode = pct(dec - lastD)
				}
				report(load)
				hadE, hadD = hasE, hasD
				lastE, lastD, then = enc, dec, now
			}
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
	return func() { close(stop); <-done }
}
