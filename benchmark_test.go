package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRelease string

func (digest fakeRelease) RoundTrip(r *http.Request) (*http.Response, error) {
	data := "example"
	if r.URL.String() == latestRelease {
		data = fmt.Sprintf(`{"assets":[{"name":"yt-dlp_linux","browser_download_url":"https://github.com/yt-dlp/yt-dlp/releases/download/test/yt-dlp_linux","digest":"%s"}]}`, digest)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func TestDownloadIntegrity(t *testing.T) {
	for _, valid := range []bool{true, false} {
		dir := t.TempDir()
		digest := "bad"
		if valid {
			digest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("example")))
		}
		_, err := fetchTool(context.Background(), dir, &http.Client{Transport: fakeRelease(digest)})
		st, e := os.Stat(filepath.Join(dir, "yt-dlp"))
		if e != nil || (err == nil) != valid || (st.Mode()&0111 != 0) != valid {
			t.Fatal(err, e)
		}
	}
}
func TestSampleBenchmark(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip()
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "input.mkv")
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30", "-t", "1", "-c:v", "mpeg4", file).CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	w := new(Worker)
	w.WorkDir = dir
	w.Device = "/nonexistent"
	w.runBenchmark(context.Background(), dir, "input.mkv", false)
	r := w.ui.Bench.Results
	if len(r) != 2 || !strings.Contains(r[0], "VAAPI") || !strings.Contains(r[1], "× real time") {
		t.Fatal(r)
	}
	if files, _ := os.ReadDir(dir); len(files) != 1 {
		t.Fatal(files)
	}
	if f, _, _, _ := sample(context.Background(), dir, "../input.mkv"); f != nil {
		t.Fatal("escaped")
	}
}
func TestBenchmarkCancellation(t *testing.T) {
	w := new(Worker)
	w.ui.Bench.Running = true
	ctx, cancel := context.WithCancel(context.Background())
	if j, _ := w.ui.begin("app", request{Op: "convert"}, cancel, true); j != nil {
		t.Fatal("overlap")
	}
	cancel()
	w.runBenchmark(ctx, "", "", false)
	if w.ui.Bench.Running || w.ui.Bench.Stage != "Stopped" {
		t.Fatal(w.ui.Bench)
	}
}

func TestOfflineBenchmarkFallback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BROKKR_TOOLS", dir)
	// Simulate an unavailable sample directory without network access.
	w := new(Worker)
	w.WorkDir = filepath.Join(dir, "missing")
	w.Encoder = "cpu"
	w.runBenchmark(context.Background(), "", "", true)
	if w.ui.Bench.Stage != "No successful measurements" || len(w.ui.Bench.Results) != 2 || !strings.Contains(w.ui.Bench.Results[1], "Generated 2160p") {
		t.Fatal(w.ui.Bench)
	}
}

func TestPrivateRuntime(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "yt-dlp")
	script := `#!/bin/sh
test "$1" = --js-runtimes && test "$2" = "deno:${0%/*}/deno" || exit 2
echo sample > sample.mkv
`
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	name, msg := downloadSample(context.Background(), dir, tool)
	if name != "sample.mkv" {
		t.Fatal(msg)
	}
}

func TestNativeVideoDownload(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "yt-dlp")
	script := `#!/bin/sh
case "$*" in
 *--download-sections*) echo "ERROR: ffmpeg exited" >&2; exit 1;;
 *"--downloader native"*"--max-filesize 1G"*) echo video > video.webm;;
 *) exit 2;;
esac
`
	if e := os.WriteFile(tool, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if _, msg := downloadSample(ctx, dir, tool); msg != clipFailure {
		t.Fatal(msg)
	}
	if name, msg := fetchVideo(ctx, dir, tool, true); name != "video.webm" {
		t.Fatal(name, msg)
	}
}
