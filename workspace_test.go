package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspace(t *testing.T) {
	base := t.TempDir()
	for range 2 {
		c := Config{BaseDir: base, Roots: map[string]map[string]string{"playarr": {}, "podarr": {}}}
		if err := c.prepareStorage(); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"queue", "working", "finished/playarr", "finished/podarr"} {
			if st, err := os.Stat(filepath.Join(base, name)); err != nil || !st.IsDir() {
				t.Fatal(name, err)
			}
		}
	}
	c := Config{BaseDir: base, Roots: map[string]map[string]string{"playarr": {"tv": base}}}
	if c.prepareStorage() == nil {
		t.Fatal("library overlap")
	}
}

func TestGeneralStorage(t *testing.T) {
	t.Setenv("BROKKR_STATE", t.TempDir())
	old, base := t.TempDir(), t.TempDir()
	const id = "client-0123456789abcdef"
	w := Worker{Config: Config{BaseDir: old}, keys: map[string][32]byte{id: {}}, profiles: map[string]clientProfile{id: {Generic: true}}}
	if err := w.prepareStorage(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "incoming", "keep.mp4"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	w.storageMu.RLock()
	err := w.changeStorage(base)
	w.storageMu.RUnlock()
	if err == nil {
		t.Fatal("changed during stream")
	}
	w.ui.Queue = []entry{{}}
	if w.changeStorage(base) == nil {
		t.Fatal("changed with pending jobs")
	}
	w.ui.Queue = nil
	for _, path := range []string{"", "relative", "/", filepath.Join(old, "incoming"), filepath.Join(base, "missing")} {
		if w.changeStorage(path) == nil {
			t.Fatal(path)
		}
	}
	if err := w.changeStorage(base); err != nil {
		t.Fatal(err)
	}
	base, _ = filepath.EvalSymlinks(base)
	if err := os.Mkdir(filepath.Join(base, "incoming", "tv"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(old, filepath.Join(base, "incoming", "private")); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{id, "legacy"} {
		roots := w.mediaRoots(key, w.profile(key))
		if roots["private"] != "" || roots["tv"] != filepath.Join(base, "incoming", "tv") || roots["data"] != filepath.Join(base, "incoming") {
			t.Fatal(key)
		}
	}
	for _, path := range []string{"incoming", "working", "finished/" + id, "queue/waiting.json"} {
		if _, err := os.Stat(filepath.Join(base, path)); err != nil {
			t.Fatal(err)
		}
	}
	c := Config{BaseDir: old}
	if err := c.loadStorage(); err != nil || c.BaseDir != base {
		t.Fatal(c, err)
	}
	if b, err := os.ReadFile(filepath.Join(old, "incoming", "keep.mp4")); err != nil || string(b) != "original" {
		t.Fatal(err)
	}
}
