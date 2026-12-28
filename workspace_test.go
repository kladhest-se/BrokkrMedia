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
