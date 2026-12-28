package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrowseStorage(t *testing.T) {
	base := t.TempDir()
	t.Setenv("BROKKR_BROWSE_ROOTS", base)
	child := filepath.Join(base, "Shared video")
	for _, name := range []string{child, filepath.Join(base, ".hidden")} {
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	w := &Worker{}
	browse := func(path string, code int) folderPage {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"Op": "browseStorage", "Path": path})
		r := httptest.NewRequest("POST", "https://host/admin", strings.NewReader(string(b)))
		r.Header.Set("Origin", "https://host")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Brokkr", "1")
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		if out.Code != code {
			t.Fatal(path, out.Code, out.Body.String())
		}
		var page folderPage
		if code == 200 {
			if err := json.Unmarshal(out.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
		}
		return page
	}
	browse(base, 401)
	w.ui.OpenAccess = true
	page := browse(base, 200)
	if len(page.Folders) != 1 || page.Folders[0] != child {
		t.Fatal(page)
	}
	if browse(child, 200).Parent != base {
		t.Fatal("wrong parent")
	}
	for _, path := range []string{"/", base + "/..", base + "/.hidden", base + "/link", base + "/file", base + "-other"} {
		browse(path, 403)
	}
}
