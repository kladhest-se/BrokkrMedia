package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Never use request strings as filesystem paths. Each attempt belongs to one
// authenticated client. The job hash also binds source revision and profile.
func (w *Worker) checkpoint(k attemptKey) string {
	if w.checkProcessing() != nil || w.processingDir() == "" || k.token == "" {
		return ""
	}
	return filepath.Join(w.processingDir(), fmt.Sprintf(".resume-%x", sha256.Sum256([]byte(k.client+"\x00"+k.token))))
}

type receipt struct {
	ID     string
	Ready  result
	Shared bool
}

func readReceipt(path string) receipt {
	var r receipt
	if path != "" {
		if b, e := os.ReadFile(path + ".json"); e == nil {
			if json.Unmarshal(b, &r) != nil {
				return receipt{}
			}
		}
	}
	return r
}
func (a *conversionAttempt) saveReceipt(x result) error {
	if a.path == "" {
		return nil
	}
	b, e := json.Marshal(receipt{a.id, x, x.File != ""})
	if e != nil {
		return e
	}
	return save(a.path+".json", b)
}
func removeCheckpoint(path string) {
	if path != "" {
		os.Remove(path + ".json")
		os.Remove(path + ".mp4")
	}
}
func (a *conversionAttempt) stage(path string, f *os.File) error {
	if a == nil || a.path == "" {
		return nil
	}
	if err := f.Sync(); err != nil {
		return err
	}
	removeCheckpoint(a.path)
	if err := os.Link(path, a.path+".mp4"); err != nil {
		return err
	}
	return a.saveReceipt(result{})
}
func (s *attemptStore) restore(k attemptKey, path, id, folder string) bool {
	saved := readReceipt(path)
	if saved.ID == "" {
		return true
	}
	if saved.ID != id {
		return false
	}
	if saved.Ready.State != "Ready" {
		return true
	}
	a := &conversionAttempt{id: id, folder: folder, path: path, done: make(chan struct{}), cancel: func() {}, latest: saved.Ready}
	name := path + ".mp4"
	if saved.Shared {
		if filepath.Base(saved.Ready.File) != saved.Ready.File || !strings.HasPrefix(saved.Ready.File, "brokkr-") {
			return false
		}
		name = filepath.Join(folder, saved.Ready.File)
	}
	st, err := os.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() != saved.Ready.Size {
		return true
	}
	if !saved.Shared {
		a.file, err = os.Open(name)
		if err != nil {
			return false
		}
	}
	close(a.done)
	if s.jobs == nil {
		s.jobs = make(map[attemptKey]*conversionAttempt)
	}
	s.jobs[k] = a
	return true
}
func (w *Worker) sweep() {
	if w.checkProcessing() != nil || w.processingDir() == "" {
		return
	}
	work := regexp.MustCompile(`^brokkr-work-[0-9]+[.]mp4$`)
	entries, _ := os.ReadDir(w.processingDir())
	for _, entry := range entries {
		n := entry.Name()
		if !work.MatchString(n) && (!strings.HasPrefix(n, ".resume-") || !strings.HasSuffix(n, ".mp4") || len(n) != 76) {
			continue
		}
		path := filepath.Join(w.processingDir(), n)
		// Only remove uncommitted links. Never age out an unacknowledged result.
		if st, e := entry.Info(); e == nil && st.Mode().IsRegular() && time.Since(st.ModTime()) > 24*time.Hour {
			if _, e = os.Stat(strings.TrimSuffix(path, ".mp4") + ".json"); os.IsNotExist(e) {
				os.Remove(path)
			}
		}
	}
}
func freeBytes(dir string) uint64 {
	if dir == "" {
		dir = os.TempDir()
	}
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return uint64(st.Bavail) * uint64(st.Bsize)
}
