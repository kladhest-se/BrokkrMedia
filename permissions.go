package main

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"
)

type permissions struct {
	Enabled                     bool
	Group, FolderMode, FileMode string
}

func (p permissions) resolve() (int, os.FileMode, os.FileMode, error) {
	if !p.Enabled {
		return -1, 0700, 0640, nil
	}
	folder, err := strconv.ParseUint(p.FolderMode, 8, 9)
	if err != nil || len(p.FolderMode) != 3 || folder&0700 != 0700 {
		return -1, 0, 0, fmt.Errorf("Use three octal digits starting with 7 for folders.")
	}
	file, err := strconv.ParseUint(p.FileMode, 8, 9)
	if err != nil || len(p.FileMode) != 3 || file&0600 != 0600 || file&0111 != 0 {
		return -1, 0, 0, fmt.Errorf("Use three octal digits with owner read/write and no execute bits for files.")
	}
	gid := -1
	if p.Group != "" {
		n, err := strconv.ParseUint(p.Group, 10, 31)
		if err != nil {
			g, err := user.LookupGroup(p.Group)
			if err != nil {
				return -1, 0, 0, fmt.Errorf("Unknown worker group. Enter a local group name or numeric GID.")
			}
			n, err = strconv.ParseUint(g.Gid, 10, 31)
			if err != nil {
				return -1, 0, 0, err
			}
		}
		gid = int(n)
	}
	return gid, os.FileMode(folder), os.FileMode(file), nil
}

func setMode(f *os.File, gid int, mode os.FileMode) error {
	if gid >= 0 {
		if err := f.Chown(-1, gid); err != nil {
			return fmt.Errorf("Cannot set group %d. Check worker membership and share permissions: %w", gid, err)
		}
	}
	return f.Chmod(mode)
}

// Only change managed output directories. Never walk client-provided trees.
func (p permissions) folders(base string, ids []string) error {
	if !p.Enabled {
		return nil
	}
	if base == "" {
		return fmt.Errorf("Choose a data directory first.")
	}
	gid, mode, _, err := p.resolve()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	apply := func(dir *os.Root, name string, m os.FileMode) error {
		st, err := dir.Lstat(name)
		if err != nil || !st.IsDir() {
			return fmt.Errorf("Invalid output directory %s", name)
		}
		f, err := dir.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		return setMode(f, gid, m)
	}
	if err := apply(root, "finished", mode&0755); err != nil {
		return err
	}
	finished, err := root.OpenRoot("finished")
	if err != nil {
		return err
	}
	defer finished.Close()
	for _, id := range ids {
		if !validClient(id) {
			return fmt.Errorf("Invalid client ID")
		}
		if err := apply(finished, id, mode); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) applyFolders(p permissions, base string) error {
	// The worker UUID directory is created private under the service umask.
	// Allow group traversal without changing ownership of the NAS share root.
	if p.Enabled && w.workerFolder(base) {
		gid, mode, _, err := p.resolve()
		if err != nil {
			return err
		}
		dir, err := os.Open(base)
		if err != nil {
			return err
		}
		defer dir.Close()
		if err := setMode(dir, gid, mode&0755); err != nil {
			return err
		}
	}
	ids := make([]string, 0, len(w.keys))
	for id := range w.keys {
		ids = append(ids, id)
	}
	return p.folders(base, ids)
}

func (w *Worker) changePermissions(p permissions) error {
	if !w.storageMu.TryLock() {
		return fmt.Errorf("Wait for active requests to finish and try again.")
	}
	defer w.storageMu.Unlock()
	p.Group = strings.TrimSpace(p.Group)
	if err := w.applyFolders(p, w.BaseDir); err != nil {
		return err
	}
	previous := w.ui.Permissions
	w.ui.Permissions = p
	if err := w.ui.saveState(); err != nil {
		w.ui.Permissions = previous
		return err
	}
	return nil
}
