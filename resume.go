package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

// A client persists a random attempt ID before submitting. Only that authenticated
// client can attach, acknowledge a verified transfer or explicitly cancel it.
type attemptKey struct{ client, token string }
type attemptStore struct {
	sync.Mutex
	jobs map[attemptKey]*conversionAttempt
}
type conversionAttempt struct {
	id      string
	folder  string
	path    string
	discard bool
	cancel  context.CancelFunc
	latest  result
	done    chan struct{}
	file    *os.File // private unlinked output, released on acknowledgement
}

func (s *attemptStore) control(out http.ResponseWriter, k attemptKey, action string) {
	s.Lock()
	defer s.Unlock()
	a := s.jobs[k]
	if a == nil {
		http.NotFound(out, nil)
		return
	}
	switch action {
	case "cancel":
		a.discard = true
		a.cancel()
	case "ack":
		select {
		case <-a.done:
		default:
			http.Error(out, "Still running", 409)
			return
		}
	default:
		http.Error(out, "Invalid action", 400)
		return
	}
	select {
	case <-a.done:
		if a.discard {
			a.removeShared()
		}
		if a.file != nil {
			a.file.Close()
		}
		removeCheckpoint(a.path)
		delete(s.jobs, k)
	default:
	}
	out.WriteHeader(http.StatusNoContent)
}

// Reconnecting readers share progress but each transfer has its own offset.
func (s *attemptStore) follow(out http.ResponseWriter, r *http.Request, a *conversionAttempt) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		s.Lock()
		x := a.latest
		s.Unlock()
		if x.State != "Encoding" {
			select {
			case <-a.done:
			case <-r.Context().Done():
				return
			}
			s.Lock()
			x = a.latest
			s.Unlock()
		}
		if json.NewEncoder(out).Encode(x) != nil || http.NewResponseController(out).Flush() != nil {
			return
		}
		if x.State != "Encoding" {
			if x.State == "Ready" && a.file != nil {
				io.Copy(out, io.NewSectionReader(a.file, 0, x.Size))
			}
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		case <-a.done:
		}
	}
}

// Shared delivery normally gets cleaned up by the client after import.
// Explicit cancellation can arrive before it has seen the finished filename.
func (a *conversionAttempt) removeShared() {
	if a.latest.File == "" || a.folder == "" {
		return
	}
	if root, err := os.OpenRoot(a.folder); err == nil {
		defer root.Close()
		root.Remove(a.latest.File)
	}
}

func (s *attemptStore) finish(key attemptKey, a *conversionAttempt) {
	s.Lock()
	defer s.Unlock()
	defer close(a.done)
	if a.discard {
		a.removeShared()
		a.latest = result{JobID: a.id, State: "Cancelled", Detail: "Conversion cancelled"}
	}
	if a.latest.State == "Ready" {
		return
	}
	if a.file != nil {
		a.file.Close()
	}
	if a.discard || a.latest.State == "Cancelled" {
		removeCheckpoint(a.path)
	}
	// A dashboard cancellation must also reach a disconnected client.
	if a.discard || a.latest.State != "Cancelled" {
		delete(s.jobs, key)
	}
}
