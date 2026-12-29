package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The shared workspace still owns incoming, queue and finished. Only the
// worker's private scratch files and restart checkpoints use this override.
func (w *Worker) processingDir() string {
	if w.ui.LocalTemp == "" {
		return w.WorkDir
	}
	return filepath.Join(w.ui.LocalTemp, "brokkr-"+w.workerID)
}

func (w *Worker) checkProcessing() error {
	if w.ui.LocalTemp == "" {
		return nil
	}
	path := w.processingDir()
	real, err := filepath.EvalSymlinks(path)
	st, e := os.Lstat(path)
	if err != nil || real != path || e != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return errors.New("Local processing directory unavailable or not private. Check the mount and permissions.")
	}
	return nil
}

// Called with dashboard locked, alongside changeStorage.
func (w *Worker) changeProcessing(path string, reserve int) error {
	d := &w.ui
	if len(d.Running) > 0 || len(d.Queue) > 0 || d.Bench.Running || !w.storageMu.TryLock() {
		return errors.New("Wait for jobs and benchmarks to finish.")
	}
	defer w.storageMu.Unlock()
	if d.db == nil || w.workerID == "" {
		return errors.New("Persistent worker settings unavailable.")
	}
	if reserve < 0 || reserve > 65536 {
		return errors.New("Choose a reserve from 0 to 65536 GiB.")
	}
	path = strings.TrimSpace(path)
	if path != "" {
		if !filepath.IsAbs(path) {
			return errors.New("Enter an absolute local path.")
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || real == "/" {
			return errors.New("Choose an existing writable directory.")
		}
		path = real
	}
	old, oldReserve := d.LocalTemp, d.ReserveGiB
	if old != path {
		if len(w.attempts.jobs) > 0 {
			return errors.New("Wait for pending deliveries to be acknowledged.")
		}
		if current := w.processingDir(); current != "" {
			files, err := os.ReadDir(current)
			if err != nil && !os.IsNotExist(err) {
				return errors.New("Cannot inspect previous processing directory.")
			}
			for _, f := range files {
				if strings.HasPrefix(f.Name(), ".resume-") && strings.HasSuffix(f.Name(), ".json") {
					return errors.New("A saved conversion is waiting for its client. Resume or cancel it first.")
				}
			}
		}
	}
	d.LocalTemp, d.ReserveGiB = path, reserve
	saved := false
	defer func() {
		if !saved {
			d.LocalTemp, d.ReserveGiB = old, oldReserve
		}
	}()
	if path != "" {
		dir := w.processingDir()
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return errors.New("Cannot create worker folder. Check service write access.")
		}
		if err := w.checkProcessing(); err != nil {
			return err
		}
		f, err := os.CreateTemp(dir, ".probe-*")
		if err != nil {
			return errors.New("Processing directory is not writable.")
		}
		defer os.Remove(f.Name())
		if err = f.Close(); err != nil {
			return err
		}
		if err = os.Link(f.Name(), f.Name()+".link"); err != nil {
			return errors.New("Processing directory must support hard links.")
		}
		os.Remove(f.Name() + ".link")
		if freeBytes(dir) <= uint64(reserve)<<30 {
			return fmt.Errorf("Processing directory needs more than %d GiB free.", reserve)
		}
	}
	if err := d.saveState(); err != nil {
		return errors.New("Cannot save processing settings.")
	}
	saved = true
	return nil
}
