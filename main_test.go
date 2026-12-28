package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccess(t *testing.T) {
	w := Worker{Config: Config{Roots: map[string]map[string]string{"playarr": {"video": t.TempDir()}, "podarr": {"pod": t.TempDir()}}}, keys: map[string][32]byte{"playarr": sha256.Sum256([]byte("secret")), "podarr": sha256.Sum256([]byte("other"))}}
	for _, c := range []struct {
		app, key, root, path string
		code                 int
	}{
		{"playarr", "", "video", "a.mp4", 401}, {"podarr", "secret", "pod", "a.mp4", 401}, {"playarr", "secret", "pod", "a.mp4", 403}, {"playarr", "secret", "video", "../a.mp4", 403}, {"playarr", "secret", "video", "a.mp4", 200}} {
		r := httptest.NewRequest("POST", "/v1/job", strings.NewReader(`{"Op":"scan","Root":"`+c.root+`","Path":"`+c.path+`"}`))
		r.Header.Set("X-Transcode-Client", c.app)
		r.Header.Set("Authorization", "Bearer "+c.key)
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		if out.Code != c.code {
			t.Fatal(c, out.Code)
		}
	}
}
func TestConversion(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip()
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "input.mkv")
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=size=320x240", "-f", "lavfi", "-i", "sine=frequency=440", "-t", "1", "-c:v", "mpeg4", "-c:a", "aac", name).CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	f, e := os.Open(name)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	w := Worker{Config: Config{Encoder: "cpu"}}
	var buf bytes.Buffer
	var x result
	var latest *encodeStats
	e = w.run(context.Background(), request{Op: "convert", Path: name}, f, &buf, func(y result) {
		x = y
		if y.metrics != nil {
			latest = y.metrics
		}
	})
	if latest == nil || latest.Encoder != "libx264" || latest.Duration <= 0 || latest.Position <= 0 || latest.Bytes <= 0 {
		t.Fatalf("missing FFmpeg statistics: %+v", latest)
	}
	if e != nil || x.State != "Ready" || x.Size != int64(buf.Len()) {
		t.Fatal(e, x)
	}
	dest := filepath.Join(dir, "copy.mp4")
	os.WriteFile(dest, buf.Bytes(), 0600)
	g, _ := os.Open(dest)
	defer g.Close()
	e = w.run(context.Background(), request{Op: "scan", Path: dest}, g, io.Discard, func(y result) { x = y })
	if e != nil || x.Detail != "Already compatible" {
		t.Fatal(e, x)
	}
}
func TestPlan(t *testing.T) {
	x := info{Streams: []stream{{Type: "video", Codec: "av1", Width: 3840, Height: 2160, Pix: "yuv420p"}, {Type: "audio", Codec: "opus", Channels: 2}}}
	x.Format.Duration = "100"
	_, args := plan(x, "input.mkv")
	if !strings.Contains(strings.Join(args, " "), "libx265") || !strings.Contains(strings.Join(hardware(args), " "), "hevc_vaapi") {
		t.Fatal(args)
	}
	x.Streams[0].Color = "smpte2084"
	if r, _ := plan(x, "input.mkv"); r.State != "Skipped" {
		t.Fatal(r)
	}
}

func TestIndependentClient(t *testing.T) {
	for _, id := range []string{"../test", "x/y", "", "-root", "two.words", strings.Repeat("a", 64)} {
		if validClient(id) {
			t.Fatal(id)
		}
	}
	const id = "media_server-7"
	if !validClient(id) {
		t.Fatal(id)
	}
	w := Worker{keys: map[string][32]byte{id: sha256.Sum256([]byte("test-secret"))}}
	r := httptest.NewRequest("POST", "/v1/job", strings.NewReader(`{"Op":"test"}`))
	r.Header.Set("X-Transcode-Client", id)
	r.Header.Set("Authorization", "Bearer test-secret")
	out := httptest.NewRecorder()
	w.ServeHTTP(out, r)
	if !strings.Contains(out.Body.String(), "Connected") {
		t.Fatal(out.Body.String())
	}
}

func TestPrivateMediaTools(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BROKKR_TOOLS", dir)
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if mediaTool(name) != filepath.Join(dir, name) {
			t.Fatal("unexpected fallback", name)
		}
		if _, err := exec.LookPath(mediaTool(name)); err == nil {
			t.Fatal("missing tool accepted", name)
		}
	}
}

func TestEncodingStats(t *testing.T) {
	s := encodeStats{Duration: 600}
	for _, line := range []string{"fps= 42.50", "speed=1.5x", "total_size=1048576", "out_time_us=120000000"} {
		if s.read(line) {
			t.Fatal(line)
		}
	}
	if !s.read("progress=continue") || s.FPS != 42.5 || s.Speed != 1.5 || s.Bytes != 1048576 || s.Position != 120 {
		t.Fatal(s)
	}
	s.read("speed=N/A")
	s.read("fps=NaN")
	if s.FPS != 0 || s.Speed != 0 {
		t.Fatal(s)
	}
	var d dashboard
	j := entry{Detail: "AV1 to HEVC"}
	d.progress(&j, result{State: "Encoding", metrics: &s})
	if j.Detail == "" || j.Encoding == nil {
		t.Fatal(j)
	}
}
