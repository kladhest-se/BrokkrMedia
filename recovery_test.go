package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckpointRestartAndRelease(t *testing.T) {
	var w Worker
	w.WorkDir = t.TempDir()
	k := attemptKey{"playarr", strings.Repeat("a", 26)}
	path := w.checkpoint(k)
	f, err := os.CreateTemp(w.WorkDir, "brokkr-work-*.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString("video"); err != nil {
		t.Fatal(err)
	}
	a := conversionAttempt{id: "revision", path: path}
	if err = a.stage(f.Name(), f); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(f.Name()); err != nil {
		t.Fatal(err)
	}
	var store attemptStore
	if store.restore(k, path, "changed", "") {
		t.Fatal("accepted changed source")
	}
	if !store.restore(k, path, a.id, "") || store.jobs[k] != nil {
		t.Fatal("unverified file offered for transfer")
	}
	if err = a.saveReceipt(result{JobID: a.id, State: "Ready", Size: 5}); err != nil {
		t.Fatal(err)
	}
	if !store.restore(k, path, a.id, "") || store.jobs[k] == nil {
		t.Fatal("missing verified result")
	}
	out := httptest.NewRecorder()
	store.follow(out, httptest.NewRequest("POST", "/", nil), store.jobs[k])
	if !strings.HasSuffix(out.Body.String(), "video") {
		t.Fatal("wrong bytes")
	}
	store.control(httptest.NewRecorder(), k, "ack")
	for _, ext := range []string{".json", ".mp4"} {
		if _, err = os.Stat(path + ext); !os.IsNotExist(err) {
			t.Fatal("checkpoint retained")
		}
	}
}
func TestSweepOnlyAbandonedWork(t *testing.T) {
	var w Worker
	w.WorkDir = t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	for _, n := range []string{"brokkr-work-123.mp4", "user.mp4", "brokkr-work-title.mp4", "brokkr-work-2.mp4"} {
		p := filepath.Join(w.WorkDir, n)
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if n != "brokkr-work-2.mp4" {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.sweep()
	list, err := os.ReadDir(w.WorkDir)
	if err != nil || len(list) != 3 || list[0].Name() != "brokkr-work-2.mp4" {
		t.Fatal(list, err)
	}
}
