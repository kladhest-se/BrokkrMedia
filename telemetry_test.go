package main

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestProcessStats(t *testing.T) {
	ticks, ram := processTicks("45 (ffmpeg ) worker) S 1 2 3 4 5 6 7 8 9 10 101 12 13 14 15 16 17 18 19 20 512")
	if ticks != 113 || ram <= 0 {
		t.Fatal(ticks, ram)
	}
	a := procSample{at: time.Now(), ticks: 13, total: 500, engines: map[string]int64{}}
	b := procSample{at: a.at.Add(time.Second), ticks: ticks, total: 900, engines: map[string]int64{}}
	cpu, gpu := b.usage(a)
	if cpu != 25 || gpu != -1 {
		t.Fatal(cpu, gpu)
	}
	addEngines(a.engines, "drm-client-id: 1\ndrm-engine-enc: 100 ns")
	addEngines(b.engines, "drm-client-id: 1\ndrm-engine-enc: 750000100 ns")
	_, gpu = b.usage(a)
	if gpu != 75 {
		t.Fatal(gpu)
	}
	if encoderLoad("0 33 C 0 0 12 0 ffmpeg\n0 45 C 0 0 52 0 ffmpeg", "45") != 52 {
		t.Fatal("wrong PID")
	}
}
func TestMeasuredProgress(t *testing.T) {
	ff, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("no ffmpeg")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ff, "-nostdin", "-progress", "pipe:1", "-f", "lavfi", "-i", "testsrc2=size=128x72:rate=30", "-frames:v", "30", "-f", "null", "-")
	w := new(Worker)
	if err := w.measured(ctx, cmd, accelerator{Mode: "cpu"}, 1); err != nil {
		t.Fatal(err)
	}
	s := w.ui.Bench.Live
	if s.Frames != 30 || s.Media < 0.9 || s.Verified || s.GPU != -1 {
		t.Fatal(s)
	}
}
