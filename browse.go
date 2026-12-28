package main

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type folderPage struct {
	Path, Parent string
	Folders      []string
}

// Offer mounted network shares directly, even if an ancestor only allows traversal.
func storageLocations(base string) []string {
	roots := []string{base, defaultDataDir, "/shared", "/mnt", "/media", "/srv"}
	roots = append(roots, filepath.SplitList(os.Getenv("BROKKR_BROWSE_ROOTS"))...)
	if f, err := os.Open("/proc/self/mounts"); err == nil {
		defer f.Close()
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			fields := strings.Fields(scan.Text())
			if len(fields) < 3 {
				continue
			}
			switch fields[2] {
			case "nfs", "nfs4", "cifs", "smb3":
				if path, err := strconv.Unquote("\"" + fields[1] + "\""); err == nil {
					roots = append(roots, path)
				}
			}
		}
	}
	var paths []string
	for _, path := range roots {
		if !filepath.IsAbs(path) || filepath.Clean(path) == "/" {
			continue
		}
		path = filepath.Clean(path)
		if st, err := os.Lstat(path); err == nil && st.IsDir() {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

func browseStorage(out http.ResponseWriter, base, path string) {
	roots := storageLocations(base)
	page := folderPage{Path: path, Folders: []string{}}
	if path == "" {
		page.Folders = append(page.Folders, roots...)
	} else {
		anchor := ""
		for _, dir := range roots {
			if path == dir || strings.HasPrefix(path, dir+"/") {
				if len(dir) > len(anchor) {
					anchor = dir
				}
				if path != dir {
					page.Parent = filepath.Dir(path)
				}
			}
		}
		if anchor == "" || filepath.Clean(path) != path || strings.Contains(strings.TrimPrefix(path, anchor), "/.") {
			http.Error(out, "Choose a folder under a listed location.", 403)
			return
		}
		root, err := os.OpenRoot(anchor)
		if err != nil {
			http.Error(out, "Location unavailable.", 403)
			return
		}
		defer root.Close()
		rel, _ := filepath.Rel(anchor, path)
		st, err := root.Lstat(rel)
		if err != nil || !st.IsDir() {
			http.Error(out, "Folder unavailable. Check the mount and permissions.", 403)
			return
		}
		entries, err := fs.ReadDir(root.FS(), rel)
		if err != nil {
			http.Error(out, "BrokkrMedia cannot list this folder. Check access or enter the path manually.", 403)
			return
		}
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				page.Folders = append(page.Folders, filepath.Join(path, e.Name()))
			}
		}
	}
	out.Header().Set("Content-Type", "application/json")
	json.NewEncoder(out).Encode(page)
}
