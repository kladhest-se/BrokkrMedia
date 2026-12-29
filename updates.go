package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
)

const repoURL = "https://github.com/kladhest-se/BrokkrMedia.git"
const updateRequest = "/var/lib/brokkrmedia-ui/update.request"

var commitID = regexp.MustCompile("^[0-9a-f]{40}$")

type updateInfo struct {
	Installed, Channel, Version, Commit, Status string
	Ready, Busy                                 bool
}

func installedRevision() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
}
func latestBuild(ctx context.Context, client *http.Client, channel string) (updateInfo, error) {
	x := updateInfo{Channel: channel}
	get := func(path string, dst any) error {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/kladhest-se/BrokkrMedia/"+path, nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return errors.New("Cannot reach GitHub")
		}
		defer res.Body.Close()
		if res.StatusCode == 404 && path == "releases/latest" {
			return errors.New("No stable release published yet")
		}
		if res.StatusCode != 200 {
			return fmt.Errorf("GitHub returned %s", res.Status)
		}
		if json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(dst) != nil {
			return errors.New("Invalid GitHub response")
		}
		return nil
	}
	ref := "main"
	switch channel {
	case "release":
		var r struct {
			Tag               string `json:"tag_name"`
			Draft, Prerelease bool
		}
		if err := get("releases/latest", &r); err != nil {
			return x, err
		}
		if r.Tag == "" || r.Draft || r.Prerelease {
			return x, errors.New("No stable release published yet")
		}
		ref = r.Tag
		x.Version = r.Tag
	case "developer":
		x.Version = "main"
	default:
		return x, errors.New("Unknown update channel")
	}
	var c struct{ SHA string }
	if err := get("commits/"+url.PathEscape(ref), &c); err != nil {
		return x, err
	}
	if !commitID.MatchString(c.SHA) {
		return x, errors.New("Invalid GitHub revision")
	}
	x.Commit = c.SHA
	return x, nil
}
func updateState() updateInfo {
	x := updateInfo{Installed: installedRevision()}
	_, e := os.Stat("/etc/systemd/system/brokkrmedia-update.path")
	x.Ready = e == nil && os.Getenv("BROKKR_STATE") == filepath.Dir(updateRequest)
	_, e = os.Stat(updateRequest)
	x.Busy = e == nil
	if b, e := os.ReadFile("/run/brokkrmedia-update.status"); e == nil {
		x.Status = strings.TrimSpace(string(b))
	}
	return x
}
func queueUpdate(path, channel, sha string) error {
	if (channel != "release" && channel != "developer") || !commitID.MatchString(sha) {
		return errors.New("Invalid update selection")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".update-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = fmt.Fprintln(f, channel, sha)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}
func updateAPI(w http.ResponseWriter, r *http.Request, op, channel, sha string) {
	x := updateState()
	if op != "updateStatus" {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		build, err := latestBuild(ctx, http.DefaultClient, channel)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		x.Channel, x.Commit, x.Version = channel, build.Commit, build.Version
		if op == "installUpdate" {
			if !x.Ready || x.Busy || sha != x.Commit || sha == x.Installed || queueUpdate(updateRequest, channel, sha) != nil {
				http.Error(w, "Update unavailable or changed. Check again.", 409)
				return
			}
			x.Busy = true
			x.Status = "Update requested"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(x)
}

// The isolated builder resolves the selected channel independently of the dashboard.
func buildUpdate(channel, sha string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	build, err := latestBuild(ctx, &http.Client{Timeout: 20 * time.Second}, channel)
	if err != nil {
		return err
	}
	if sha != build.Commit {
		return errors.New("GitHub changed since confirmation")
	}
	for _, args := range [][]string{{"git", "init", "-q"}, {"git", "fetch", "--depth=1", repoURL, sha}, {"git", "checkout", "--detach", sha}, {"go", "build", "-mod=readonly", "-buildvcs=true", "-trimpath", "-o", "../candidate", "."}} {
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	return nil
}
