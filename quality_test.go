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
 *" -init_hw_device "*" -b:v 9000k "*)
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
			w.cards = []accelerator{{Mode: "vaapi", AMD: true, Device: "simulated", Available: true}}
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
	if !l.invalid || l.reason != "CABAC_MAX_BIN" {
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

func TestAMDCompatibility(t *testing.T) {
	a := accelerator{ID: "drm:test", AMD: true, Mode: "vaapi", Available: true, Device: "/dev/dri/renderD128"}
	args := []string{"-tag:v", "hvc1", "-c:v", "libx265", "-crf", "23", "-c:a", "aac", "-b:a", "192k"}
	for h, rate := range map[int]string{720: "9000k", 1080: "20121k", 1440: "25000k", 2160: "30000k"} {
		hw := a.hardwareFor(args, h, 23)
		cmd := strings.Join(hw, " ")
		for _, part := range []string{"-tag:v hvc1", "-c:v hevc_vaapi", "-b:v " + rate + " -maxrate " + rate, "-bsf:v extract_extradata", "-sei:v -a53_cc", "-force_key_frames expr:gte(t,n_forced*1)", "-c:a aac -b:a 192k"} {
			if !strings.Contains(cmd, part) {
				t.Fatalf("missing %s in %s", part, cmd)
			}
		}
		if strings.Contains(cmd, "-qp") || amdDescription(hw) == "" || amdRate(h, 28) >= amdRate(h, 23) {
			t.Fatal(cmd)
		}
	}
	if !strings.Contains(strings.Join(a.hardwareFor(args, 2160, 23), " "), "-bufsize 60000k") {
		t.Fatal("4K buffer")
	}
	if !strings.Contains(strings.Join(a.video("h264", 1080, 23), " "), "-qp 23") {
		t.Fatal("changed AVC")
	}
	intel := a
	intel.AMD = false
	if !strings.Contains(strings.Join(intel.hardwareFor(args, 2160, 23), " "), "-qp 23") {
		t.Fatal("changed Intel")
	}
	t.Setenv("BROKKR_STATE", "")
	w := Worker{Config: Config{Device: a.Device}, cards: []accelerator{a}}
	w.loadDashboard()
	if card, preset := w.encodingSettings(); !card.AMD || preset != "veryfast" {
		t.Fatal(card, preset)
	}
}
