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
	if err := w.loadWorkerID(); err != nil {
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
	base = w.BaseDir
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
	c := Worker{workerID: w.workerID}
	if err := c.loadStorage(); err != nil || c.BaseDir != base {
		t.Fatal(c.BaseDir, err)
	}
	if b, err := os.ReadFile(filepath.Join(old, "incoming", "keep.mp4")); err != nil || string(b) != "original" {
		t.Fatal(err)
	}
}

func TestWorkersSharingMount(t *testing.T) {
	share, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var first string
	for range 2 {
		t.Setenv("BROKKR_STATE", t.TempDir())
		w := Worker{Config: Config{BaseDir: share}, keys: map[string][32]byte{"studio": {}}, profiles: map[string]clientProfile{"studio": {Generic: true}}}
		if err := w.loadWorkerID(); err != nil {
			t.Fatal(err)
		}
		if w.workerID == first {
			t.Fatal("duplicate ID")
		}
		w.ui.Permissions = permissions{true, "", "770", "660"}
		if err := w.changeStorage(share); err != nil {
			t.Fatal(err)
		}
		base := filepath.Join(share, w.workerID)
		if w.BaseDir != base || w.ui.queueFile != filepath.Join(base, "queue", "waiting.json") || w.WorkDir != filepath.Join(base, "working") {
			t.Fatal(w.BaseDir)
		}
		output := w.outputFolder("studio", w.profile("studio"))
		if output != filepath.Join(base, "finished", "studio") {
			t.Fatal(output)
		}
		if st, err := os.Stat(base); err != nil || st.Mode().Perm() != 0750 {
			t.Fatal(st, err)
		}
		if err := os.WriteFile(filepath.Join(output, "same.mp4"), []byte(w.workerID), 0600); err != nil {
			t.Fatal(err)
		}
		var restarted Worker
		if err := restarted.loadWorkerID(); err != nil {
			t.Fatal(err)
		}
		if err := restarted.loadStorage(); err != nil {
			t.Fatal(err)
		}
		if restarted.workerID != w.workerID || restarted.BaseDir != base {
			t.Fatal("restart changed worker")
		}
		if first == "" {
			first = w.workerID
		}
	}
	data, err := os.ReadFile(filepath.Join(share, first, "finished", "studio", "same.mp4"))
	if err != nil || string(data) != first {
		t.Fatal("output collision")
	}
	if _, err := os.Stat(filepath.Join(share, "queue")); !os.IsNotExist(err) {
		t.Fatal("shared queue")
	}
}

func TestRejectWorkerSymlink(t *testing.T) {
	t.Setenv("BROKKR_STATE", t.TempDir())
	w := Worker{}
	if err := w.loadWorkerID(); err != nil {
		t.Fatal(err)
	}
	share := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(share, w.workerID)); err != nil {
		t.Fatal(err)
	}
	if w.changeStorage(share) == nil {
		t.Fatal("accepted symlink")
	}
}

func TestAutomaticWorkspace(t *testing.T) {
	for _, layout := range []string{"config", "direct", "uuid"} {
		t.Run(layout, func(t *testing.T) {
			t.Setenv("BROKKR_STATE", t.TempDir())
			share, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			w := Worker{Config: Config{BaseDir: share}}
			if err := w.loadWorkerID(); err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(share, w.workerID)
			if layout != "config" {
				path := share
				if layout == "uuid" {
					path = want
				}
				if err := save(storageFile(), []byte(path)); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.loadStorage(); err != nil {
				t.Fatal(err)
			}
			if w.storageRoot() != share || w.BaseDir != want {
				t.Fatal(w.BaseDir)
			}
			for _, name := range []string{"incoming", "working", "finished", "queue"} {
				if st, err := os.Stat(filepath.Join(want, name)); err != nil || !st.IsDir() {
					t.Fatal(name, err)
				}
			}
			if err := w.changeStorage(share); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(want, w.workerID)); !os.IsNotExist(err) {
				t.Fatal("nested UUID")
			}
		})
	}
}
