package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type updateTransport func(*http.Request) (*http.Response, error)

func (f updateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestBuildChannels(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, channel := range []string{"release", "developer"} {
		ref := "main"
		if channel == "release" {
			ref = "v1.0"
		}
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			body := `{"sha":"` + sha + `"}`
			if r.URL.Host != "api.github.com" {
				t.Fatal(r.URL)
			}
			switch r.URL.Path {
			case "/repos/kladhest-se/BrokkrMedia/releases/latest":
				body = `{"tag_name":"v1.0"}`
			case "/repos/kladhest-se/BrokkrMedia/commits/" + ref:
			default:
				t.Fatal(r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		x, err := latestBuild(context.Background(), client, channel)
		if err != nil || x.Version != ref || x.Commit != sha {
			t.Fatal(x, err)
		}
		path := filepath.Join(t.TempDir(), "request")
		if queueUpdate(path, channel, "HEAD") == nil || queueUpdate(path, "other", sha) == nil || queueUpdate(path, channel, sha) != nil || queueUpdate(path, channel, sha) == nil {
			t.Fatal("request validation")
		}
	}
}
func TestUpdateAccess(t *testing.T) {
	w := new(Worker)
	for _, open := range []bool{false, true} {
		w.ui.OpenAccess = open
		for _, op := range []string{"updateStatus", "installUpdate"} {
			r := httptest.NewRequest("POST", "https://host/admin", strings.NewReader(`{"Op":"`+op+`","Name":"invalid"}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "https://host")
			r.Header.Set("X-Brokkr", "1")
			out := httptest.NewRecorder()
			w.ServeHTTP(out, r)
			want := 401
			if open {
				want = 200
				if op == "installUpdate" {
					want = 502
				}
			}
			if out.Code != want {
				t.Fatal(open, op, out.Code, out.Body.String())
			}
		}
	}
}

func TestBuildHistory(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, channel := range []string{"developer", "release"} {
		client := &http.Client{Transport: updateTransport(func(r *http.Request) (*http.Response, error) {
			body := `[{"tag_name":"v3","draft":true},{"tag_name":"v2","prerelease":true},{"tag_name":"v1","body":"notes"}]`
			if channel == "developer" {
				if r.URL.Query().Get("sha") != sha {
					t.Fatal(r.URL)
				}
				body = `[{"sha":"` + sha + `","commit":{"message":"notes","committer":{"date":"2026-01-01"}}}]`
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		rows := buildHistory(context.Background(), client, updateInfo{Channel: channel, Commit: sha})
		if len(rows) != 1 || rows[0].Notes != "notes" {
			t.Fatal(rows)
		}
	}
	client := &http.Client{Transport: updateTransport(func(*http.Request) (*http.Response, error) { return nil, io.EOF })}
	if len(buildHistory(context.Background(), client, updateInfo{Channel: "release"})) != 0 {
		t.Fatal("unexpected history")
	}
}

func TestUpdateForbidden(t *testing.T) {
	for _, tc := range []struct {
		header http.Header
		want   string
	}{
		{nil, "GitHub returned 403 Forbidden"},
		{http.Header{"Retry-After": {"120"}}, "Retry in 120 seconds"},
		{http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"1800000000"}}, "Retry after Fri, 15 Jan 2027 08:00:00 UTC"},
	} {
		client := &http.Client{Transport: updateTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 403, Status: "403 Forbidden", Header: tc.header, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
		_, err := latestBuild(context.Background(), client, "developer")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q, got %v", tc.want, err)
		}
	}
}

func TestUpdateStatusAcrossManualInstall(t *testing.T) {
	dir := t.TempDir()
	exe, status := filepath.Join(dir, "worker"), filepath.Join(dir, "status")
	const failure = "Update failed"
	for _, path := range []string{exe, status} {
		if err := os.WriteFile(path, []byte(failure+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		age  int64
		busy bool
		want string
	}{{-60, false, ""}, {-60, true, failure}, {60, false, failure}, {0, false, failure}} {
		for path, seconds := range map[string]int64{exe: 1000000000, status: 1000000000 + tc.age} {
			ts := time.Unix(seconds, 0)
			if err := os.Chtimes(path, ts, ts); err != nil {
				t.Fatal(err)
			}
		}
		if got := readUpdateStatus(status, exe, tc.busy); got != tc.want {
			t.Errorf("%+v got %q", tc, got)
		}
	}
}
