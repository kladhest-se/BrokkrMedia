package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type benchStats struct {
	Verified                                    bool
	Duration, Media, Elapsed, MiB, RAM, PeakRAM float64
	Frames                                      int
	CPU, GPU, PeakCPU, PeakGPU                  float64
	GPUName                                     string
}

func (s benchStats) summary() string {
	line := ""
	if s.PeakCPU >= 0 {
		line += fmt.Sprintf(" · Peak CPU %.1f%%", s.PeakCPU)
	}
	if s.PeakGPU >= 0 {
		line += fmt.Sprintf(" · Peak %s %.1f%%", s.GPUName, s.PeakGPU)
	}
	if s.PeakRAM > 0 {
		line += fmt.Sprintf(" · Peak RAM %.0f MiB", s.PeakRAM)
	}
	return line
}

type procSample struct {
	at           time.Time
	ticks, total int64
	engines      map[string]int64
}

func processTicks(stat string) (int64, float64) {
	end := strings.LastIndexByte(stat, ')')
	fields := strings.Fields(stat[end+1:])
	if end < 0 || len(fields) < 22 {
		return -1, 0
	}
	u, e := strconv.ParseInt(fields[11], 10, 64)
	v, f := strconv.ParseInt(fields[12], 10, 64)
	if e != nil || f != nil {
		return -1, 0
	}
	pages, _ := strconv.ParseInt(fields[21], 10, 64)
	return u + v, float64(pages*int64(os.Getpagesize())) / (1 << 20)
}

// Duplicate file descriptors may refer to the same DRM client.
func addEngines(dst map[string]int64, info string) {
	_, id, ok := strings.Cut(info, "drm-client-id:")
	if !ok {
		return
	}
	id, _, _ = strings.Cut(id, "\n")
	for _, line := range strings.Split(info, "\n") {
		if !strings.HasPrefix(line, "drm-engine-") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 3 || parts[2] != "ns" {
			continue
		}
		if n, e := strconv.ParseInt(parts[1], 10, 64); e == nil {
			dst[id+parts[0]] = n
		}
	}
}

func (p procSample) usage(old procSample) (float64, float64) {
	cpu, gpu := -1., -1.
	if old.total > 0 && p.total > old.total && old.ticks >= 0 && p.ticks >= old.ticks {
		cpu = min(100., 100*float64(p.ticks-old.ticks)/float64(p.total-old.total))
	}
	if dt := p.at.Sub(old.at); dt > 0 {
		for k, n := range p.engines {
			if prev, ok := old.engines[k]; ok && n >= prev {
				gpu = max(gpu, min(100., 100*float64(n-prev)/float64(dt)))
			}
		}
	}
	return cpu, gpu
}

func encoderLoad(output, pid string) float64 {
	for _, line := range strings.Split(output, "\n") {
		cols := strings.Fields(line)
		if len(cols) >= 6 && cols[1] == pid {
			if n, e := strconv.Atoi(cols[5]); e == nil && n >= 0 && n <= 100 {
				return float64(n)
			}
		}
	}
	return -1
}

func watchEncoder(ctx context.Context, pid string, out chan float64) {
	for ctx.Err() == nil {
		data, e := exec.CommandContext(ctx, "nvidia-smi", "pmon", "-s", "u", "-c", "1").Output()
		if e != nil {
			return
		}
		select {
		case out <- encoderLoad(string(data), pid):
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return
		}
	}
}

func (w *Worker) measured(ctx context.Context, cmd *exec.Cmd, device accelerator, duration float64) error {
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	start := time.Now()
	if e = cmd.Start(); e != nil {
		return e
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	root := "/proc/" + pid + "/"
	s := benchStats{Duration: duration, CPU: -1, GPU: -1, PeakCPU: -1, PeakGPU: -1, GPUName: "GPU"}
	var nv chan float64
	if device.Mode == "nvenc" {
		s.GPUName = "FFmpeg NVENC"
		sub, cancel := context.WithCancel(ctx)
		defer cancel()
		nv = make(chan float64, 1)
		go watchEncoder(sub, pid, nv)
	} else if device.Mode != "cpu" {
		s.GPUName = "FFmpeg GPU engine"
		w.ui.Lock()
		for _, card := range w.cards {
			if card.Device == device.Device && device.Device != "" {
				device.sensor = card.sensor
			}
		}
		w.ui.Unlock()
	}
	var old procSample
	sample := func() {
		now := procSample{at: time.Now(), total: readCPU().total, engines: map[string]int64{}}
		now.ticks, s.RAM = processTicks(readText(root + "stat"))
		s.PeakRAM = max(s.RAM, s.PeakRAM)
		if nv == nil && device.Mode != "cpu" {
			files, _ := os.ReadDir(root + "fdinfo")
			for _, file := range files {
				addEngines(now.engines, readText(root+"fdinfo/"+file.Name()))
			}
		}
		cpu, gpu := now.usage(old)
		old = now
		s.CPU = cpu
		s.PeakCPU = max(cpu, s.PeakCPU)
		if nv != nil {
			select {
			case s.GPU = <-nv:
			default:
			}
		} else if gpu >= 0 {
			if s.GPUName == "GPU device" {
				s.PeakGPU = -1
			}
			s.GPUName = "FFmpeg GPU engine"
			s.GPU = gpu
		} else {
			s.GPU = -1
			if device.sensor != "" && (s.PeakGPU < 0 || s.GPUName == "GPU device") {
				if v, err := strconv.Atoi(readText(device.sensor)); err == nil && v >= 0 && v <= 100 {
					s.GPUName = "GPU device"
					s.GPU = float64(v)
				}
			}
		}
		s.PeakGPU = max(s.GPU, s.PeakGPU)
		s.Elapsed = time.Since(start).Seconds()
		w.ui.Lock()
		w.ui.Bench.Live = s
		w.ui.Unlock()
	}
	sample()
	scan := bufio.NewScanner(pipe)
	for scan.Scan() {
		k, v, _ := strings.Cut(scan.Text(), "=")
		switch k {
		case "frame":
			s.Frames, _ = strconv.Atoi(strings.TrimSpace(v))
		case "out_time_us":
			if us, err := strconv.ParseInt(v, 10, 64); err == nil {
				s.Media = max(0., float64(us)/1e6)
			}
		case "total_size":
			if size, err := strconv.ParseInt(v, 10, 64); err == nil {
				s.MiB = float64(size) / (1 << 20)
			}
		case "progress":
			sample()
		}
	}
	pipe.Close()
	if e = cmd.Wait(); e != nil {
		return e
	}
	return scan.Err()
}
