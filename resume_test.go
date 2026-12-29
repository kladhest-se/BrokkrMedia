package main

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"
)

func TestAttemptControl(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	k := attemptKey{"playarr", "test"}
	f, err := os.CreateTemp(t.TempDir(), "video")
	if err != nil {
		t.Fatal(err)
	}
	a := &conversionAttempt{cancel: cancel, done: make(chan struct{}), file: f}
	s := attemptStore{jobs: map[attemptKey]*conversionAttempt{k: a}}
	control := func(key attemptKey, op string, want int) {
		out := httptest.NewRecorder()
		s.control(out, key, op)
		if out.Code != want {
			t.Fatalf("%s status %d", op, out.Code)
		}
	}
	control(attemptKey{"podarr", "test"}, "cancel", 404)
	control(k, "ack", 409)
	if ctx.Err() != nil {
		t.Fatal("cancelled prematurely")
	}
	control(k, "cancel", 204)
	if ctx.Err() == nil || !a.discard {
		t.Fatal("conversion still running")
	}
	close(a.done)
	control(k, "cancel", 204)
	if _, err = f.Stat(); err == nil || s.jobs[k] != nil {
		t.Fatal("retained after cancellation")
	}
}
