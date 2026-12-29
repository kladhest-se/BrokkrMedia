package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLocalProcessingSettings(t *testing.T) {
	var w Worker
	state := t.TempDir()
	w.workerID = "test"
	w.WorkDir = t.TempDir()
	if err := w.ui.openState(state); err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()
	if w.processingDir() != w.WorkDir {
		t.Fatal("default changed")
	}
	w.ui.Bench.Running = true
	if w.changeProcessing(local, 0) == nil {
		t.Fatal("changed while running")
	}
	w.ui.Bench.Running = false
	if err := w.changeProcessing(local, 0); err != nil {
		t.Fatal(err)
	}
	path := w.processingDir()
	if path == w.WorkDir || w.changeProcessing("relative", 0) == nil {
		t.Fatal(path)
	}
	if err := w.ui.db.Close(); err != nil {
		t.Fatal(err)
	}
	var next Worker
	next.workerID = w.workerID
	next.WorkDir = w.WorkDir
	if err := next.ui.openState(state); err != nil {
		t.Fatal(err)
	}
	defer next.ui.db.Close()
	if next.processingDir() != path {
		t.Fatal("lost override")
	}
	a := conversionAttempt{id: "job", path: next.checkpoint(attemptKey{"playarr", "test"})}
	if filepath.Dir(a.path) != path {
		t.Fatal(a.path)
	}
	if err := a.saveReceipt(result{}); err != nil {
		t.Fatal(err)
	}
	if next.changeProcessing("", 0) == nil {
		t.Fatal("abandoned checkpoint")
	}
	removeCheckpoint(a.path)
	if err := next.changeProcessing("", 0); err != nil || next.processingDir() != next.WorkDir {
		t.Fatal(err)
	}
}

func TestLocalProcessingDelivery(t *testing.T) {
	ff, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip(e)
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip(err)
	}
	var w Worker
	w.workerID = "test"
	w.Encoder = "cpu"
	w.BaseDir = t.TempDir()
	w.WorkDir = filepath.Join(w.BaseDir, "unused")
	if err := w.ui.openState(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer w.ui.db.Close()
	if err := w.changeProcessing(t.TempDir(), 0); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "source.mp4")
	if b, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=128x96:rate=15", "-f", "lavfi", "-i", "sine", "-t", "1", "-c:v", "libx264", "-c:a", "aac", input).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	o := &outputSpec{Container: "mp4"}
	o.Video.Codec = "hevc"
	o.Video.Tag = "hvc1"
	o.Video.Quality = 23
	o.Audio.Codec = "copy"
	for _, shared := range []bool{false, true} {
		f, err := os.Open(input)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		dir := t.TempDir()
		if !shared {
			dir = filepath.Join(dir, "no-shared-folder")
		}
		var stream bytes.Buffer
		var ready result
		sawLocal := false
		err = w.run(context.Background(), request{Version: 2, Op: "convert", Output: o, Shared: shared, destination: dir, Path: input}, f, &stream, func(r result) {
			if r.Progress != nil && r.Progress.Verifier == "CPU" {
				files, _ := filepath.Glob(filepath.Join(w.processingDir(), "brokkr-work-*.mp4"))
				sawLocal = len(files) == 1
			}
			if r.State == "Ready" {
				ready = r
			}
		})
		if err != nil || !sawLocal || ready.Size <= 0 {
			t.Fatal(shared, err, sawLocal, ready)
		}
		if shared {
			st, err := os.Stat(filepath.Join(dir, ready.File))
			if err != nil || st.Size() != ready.Size {
				t.Fatal(err)
			}
		} else if int64(stream.Len()) != ready.Size {
			t.Fatal("bad stream")
		}
	}
}
