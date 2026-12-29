package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifiedFallback(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "input.mp4")
	if b, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=128x96:rate=15", "-f", "lavfi", "-i", "sine", "-t", "1", "-c:v", "libx264", "-c:a", "aac", input).CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	t.Setenv("BROKKR_TOOLS", dir)
	t.Setenv("REAL_FFMPEG", ff)
	if err := os.Symlink(probe, filepath.Join(dir, "ffprobe")); err != nil {
		t.Fatal(err)
	}
	// Simulate VAAPI on CPU-only hosts. Both encodes produce real MP4s.
	script := `#!/bin/sh
 case " $* " in
 *" -vaapi_device "*)
  echo gpu >> "$BROKKR_TOOLS/attempts"
  if [ "$MODE" = "encode" ]; then exit 1; fi
  for last do :; done
  exec "$REAL_FFMPEG" -v error -i "$BROKKR_TOOLS/input.mp4" -c:v libx265 -tag:v hvc1 -c:a copy -y "$last";;
 *" -f null "*)
  if [ "$MODE" = "both" ] || { [ "$MODE" = "decode" ] && ! grep -q cpu "$BROKKR_TOOLS/attempts"; }; then
   echo 'CABAC_MAX_BIN : 28' >&2
  fi;;
 *" -preset veryfast "*) echo cpu >> "$BROKKR_TOOLS/attempts";;
 esac
 exec "$REAL_FFMPEG" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"success", "encode", "decode", "both", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("MODE", mode)
			log := filepath.Join(dir, "attempts")
			if err := os.WriteFile(log, nil, 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(input)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			w := Worker{Config: Config{Encoder: "vaapi", Device: "simulated", WorkDir: dir}}
			o := &outputSpec{Container: "mp4"}
			o.Video.Codec = "hevc"
			o.Video.Tag = "hvc1"
			o.Video.Quality = 23
			o.Audio.Codec = "copy"
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out bytes.Buffer
			var ready, fallback bool
			err = w.run(ctx, request{Op: "convert", Version: 2, Output: o, Path: input}, f, &out, func(r result) {
				if r.metrics != nil && r.metrics.Fallback {
					fallback = true
				}
				if mode == "cancel" && strings.HasPrefix(r.Detail, "Verifying") {
					cancel()
				}
				if r.State == "Ready" {
					ready = true
				}
			})
			attempts, _ := os.ReadFile(log)
			expectRetry := mode != "success" && mode != "cancel"
			expected := "gpu"
			if expectRetry {
				expected += " cpu"
			}
			if strings.Join(strings.Fields(string(attempts)), " ") != expected || fallback != expectRetry {
				t.Fatalf("attempts %q fallback %v err %v", attempts, fallback, err)
			}
			ok := mode != "both" && mode != "cancel"
			if (err == nil) != ok || ready != ok || (out.Len() > 0) != ok {
				t.Fatalf("delivery %v bytes %d err %v", ready, out.Len(), err)
			}
		})
	}
}

func TestSplitDecoderWarning(t *testing.T) {
	var l decodeLog
	l.Write([]byte("[hevc] CABAC_"))
	l.Write([]byte("MAX_BIN : 28"))
	if !l.invalid {
		t.Fatal("missed decoder warning")
	}
}

func TestVerificationModes(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	t.Setenv("BROKKR_TOOLS", dir)
	if err = os.Symlink(ff, filepath.Join(dir, "ffmpeg")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sample.mp4")
	if b, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=64x64:rate=5", "-t", "34", "-c:v", "libx264", path).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, tc := range []struct {
		mode, label string
		seconds     float64
	}{
		{"", "CPU", 34}, {"cpu", "CPU", 34}, {"quick", "CPU · Quick", 30}, {"off", "", 0}, {"hardware", "CPU fallback", 34},
	} {
		t.Run("mode-"+tc.mode, func(t *testing.T) {
			var last encodeStats
			var triedGPU bool
			send := func(r result) { last = *r.Progress; triedGPU = triedGPU || strings.HasPrefix(last.Verifier, "GPU") }
			err := verifyOutput(context.Background(), f, 34, send, tc.mode, accelerator{Mode: "vaapi", Device: filepath.Join(dir, "missing")}, nil)
			if err != nil || last.Verifier != tc.label || last.Duration != tc.seconds || last.Position < tc.seconds-1 || triedGPU != (tc.mode == "hardware") {
				t.Fatalf("%+v %v", last, err)
			}
		})
	}
}
