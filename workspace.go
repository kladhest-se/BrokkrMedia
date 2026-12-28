package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// Older configurations may specify individual paths instead.
func (c *Config) prepareStorage() error {
	if c.BaseDir == "" {
		return nil
	}
	base := filepath.Clean(c.BaseDir)
	if !filepath.IsAbs(base) || base == "/" || c.WorkDir != "" || len(c.Finished) != 0 {
		return fmt.Errorf("use one absolute BaseDir separate from media, without WorkDir or Finished")
	}
	for id, folders := range c.Roots {
		if !validClient(id) {
			return fmt.Errorf("invalid client %q", id)
		}
		for _, folder := range folders {
			rel, _ := filepath.Rel(folder, base)
			rev, _ := filepath.Rel(base, folder)
			if filepath.IsLocal(rel) || filepath.IsLocal(rev) {
				return fmt.Errorf("BaseDir and library %s must be separate", folder)
			}
		}
	}
	if _, err := uuid.Parse(filepath.Base(base)); err == nil {
		if err := os.Mkdir(base, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if st, err := os.Lstat(base); err != nil || !st.IsDir() {
			return fmt.Errorf("Expected a real worker directory at %s", base)
		}
	}
	c.BaseDir = base
	root, err := os.OpenRoot(base)
	if err != nil {
		return fmt.Errorf("open BrokkrMedia base directory: %w", err)
	}
	defer root.Close()
	ensure := func(path string, mode os.FileMode) error {
		if err := root.Mkdir(path, mode); err != nil && !os.IsExist(err) {
			return err
		}
		st, err := root.Lstat(path)
		if err != nil || !st.IsDir() {
			return fmt.Errorf("expected directory at %s", path)
		}
		return nil
	}
	if err = ensure("incoming", 0750); err != nil {
		return err
	}
	if err = ensure("queue", 0700); err != nil {
		return err
	}
	if err = ensure("working", 0700); err != nil {
		return err
	}
	if err = ensure("finished", 0750); err != nil {
		return err
	}
	c.WorkDir = filepath.Join(base, "working")
	c.Finished = make(map[string]string)
	for id := range c.Roots {
		path := filepath.Join("finished", id)
		if err = ensure(path, 0770); err != nil {
			return err
		}
		c.Finished[id] = filepath.Join(base, path)
	}
	return nil
}

const defaultDataDir = "/opt/brokkrmedia/data"

func storageFile() string { return filepath.Join(os.Getenv("BROKKR_STATE"), "data-directory") }

func (w *Worker) loadStorage() error {
	c := &w.Config
	path, err := os.ReadFile(storageFile())
	if err == nil {
		c.BaseDir, c.WorkDir, c.Finished = string(path), "", nil
	} else if !os.IsNotExist(err) {
		return err
	} else if c.BaseDir == "" && c.WorkDir == "" && len(c.Finished) == 0 {
		c.BaseDir = defaultDataDir
	}
	if c.BaseDir == "" {
		return c.prepareStorage()
	} // Legacy explicit WorkDir and Finished.
	if c.WorkDir != "" || len(c.Finished) != 0 {
		return fmt.Errorf("BaseDir cannot be combined with WorkDir or Finished")
	}
	base, err := w.workspacePath(c.BaseDir)
	if err != nil {
		return err
	}
	c.BaseDir = base
	return c.prepareStorage()
}

// Keep the identity in local service state, never on the shared mount.
func (w *Worker) loadWorkerID() error {
	path := filepath.Join(os.Getenv("BROKKR_STATE"), "worker-uuid")
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		b = []byte(uuid.NewString())
		if err := save(path, b); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	id, err := uuid.Parse(string(b))
	if err != nil || id.String() != string(b) || id == uuid.Nil {
		return fmt.Errorf("invalid worker UUID in %s", path)
	}
	w.workerID = id.String()
	return nil
}

func (w *Worker) workerFolder(base string) bool {
	return w.workerID != "" && filepath.Base(base) == w.workerID
}

// Older releases persisted either the share root or the full UUID path.
func (w *Worker) workspacePath(path string) (string, error) {
	path = filepath.Clean(path)
	if w.workerFolder(path) {
		path = filepath.Dir(path)
	}
	if w.workerID == "" || !filepath.IsAbs(path) || path == "/" {
		return "", fmt.Errorf("Choose an absolute path to a dedicated data directory.")
	}
	parent, err := filepath.EvalSymlinks(path)
	if err != nil || parent == "/" {
		return "", fmt.Errorf("Choose an existing directory accessible to BrokkrMedia.")
	}
	if _, err := uuid.Parse(filepath.Base(parent)); err == nil {
		return "", fmt.Errorf("Choose the share root above the worker UUID directory.")
	}
	return filepath.Join(parent, w.workerID), nil
}

func (w *Worker) storageRoot() string {
	if w.workerFolder(w.BaseDir) {
		return filepath.Dir(w.BaseDir)
	}
	return w.BaseDir
}

// The dashboard lock protects settings and benchmark starts. Never wait for
// API streams here, since they also acquire the dashboard lock for progress.
func (w *Worker) changeStorage(path string) error {
	d := &w.ui
	if len(d.Running) > 0 || len(d.Queue) > 0 || d.Bench.Running || !w.storageMu.TryLock() {
		return fmt.Errorf("Wait for jobs and benchmarks to finish, then try again.")
	}
	defer w.storageMu.Unlock()
	base, err := w.workspacePath(path)
	if err != nil {
		return err
	}
	if w.BaseDir != "" {
		old, err := filepath.EvalSymlinks(w.BaseDir)
		if err != nil {
			return err
		}
		if old != base && old != filepath.Dir(base) {
			rel, _ := filepath.Rel(old, base)
			rev, _ := filepath.Rel(base, old)
			if filepath.IsLocal(rel) || filepath.IsLocal(rev) {
				return fmt.Errorf("Choose a directory separate from the current workspace.")
			}
		}
	}
	cfg := Config{BaseDir: base, Roots: w.Roots}
	if err := cfg.prepareStorage(); err != nil {
		return err
	}
	next := Worker{Config: cfg}
	for id := range w.keys {
		if w.profile(id).Generic {
			if err := next.prepareClientFolder(id); err != nil {
				return err
			}
		}
	}
	for _, sub := range []string{"queue", "working", "finished"} {
		f, err := os.CreateTemp(filepath.Join(base, sub), ".check-*")
		if err != nil {
			return fmt.Errorf("BrokkrMedia needs write access to %s.", sub)
		}
		f.Close()
		if err := os.Remove(f.Name()); err != nil {
			return err
		}
	}
	if err := w.applyFolders(d.Permissions, base); err != nil {
		return err
	}
	if err := save(storageFile(), []byte(base)); err != nil {
		return fmt.Errorf("Cannot save data directory.")
	}
	w.BaseDir, w.WorkDir, w.Finished = base, cfg.WorkDir, cfg.Finished
	d.queueFile = filepath.Join(base, "queue", "waiting.json")
	d.persist()
	return nil
}
