package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestSharedPermissions(t *testing.T) {
	base := t.TempDir()
	w := Worker{Config: Config{BaseDir: base, Roots: map[string]map[string]string{"studio": {}}}, keys: map[string][32]byte{"studio": {}}}
	if err := w.prepareStorage(); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if err := w.ui.openState(state); err != nil {
		t.Fatal(err)
	}
	defer w.ui.db.Close()
	p := permissions{true, strconv.Itoa(os.Getgid()), "770", "660"}
	if err := w.changePermissions(p); err != nil {
		t.Fatal(err)
	}
	var other dashboard
	if err := other.openState(state); err != nil {
		t.Fatal(err)
	}
	defer other.db.Close()
	if other.Permissions != p {
		t.Fatal("not persisted")
	}
	for _, bad := range []permissions{{true, "", "7777", "660"}, {true, "", "770", "676"}, {true, "missing-group-brokkr-test", "770", "660"}} {
		if w.changePermissions(bad) == nil || w.ui.Permissions != p {
			t.Fatal("accepted", bad)
		}
	}
	src, err := os.CreateTemp(t.TempDir(), "src")
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	src.WriteString("example")
	src.Seek(0, 0)
	var res result
	if err := w.publish(context.Background(), src, w.Finished["studio"], func(r result) { res = r }, result{}); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{"finished": 0750, "finished/studio": 0770, "finished/studio/" + res.File: 0660, "working": 0700, "queue": 0700} {
		st, err := os.Stat(filepath.Join(base, path))
		if err != nil || st.Mode().Perm() != mode {
			t.Fatal(path, st, err)
		}
	}
	t.Setenv("BROKKR_STATE", state)
	if err := w.loadWorkerID(); err != nil {
		t.Fatal(err)
	}
	if err := w.changeStorage(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(w.Finished["studio"]); err != nil || st.Mode().Perm() != 0770 {
		t.Fatal(st, err)
	}
}
