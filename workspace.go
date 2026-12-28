package main

import (
	"fmt"
	"os"
	"path/filepath"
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
