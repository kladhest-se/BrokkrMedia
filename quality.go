package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func validPreset(s string) bool {
	switch s {
	case "ultrafast", "superfast", "veryfast", "faster", "fast", "medium":
		return true
	}
	return false
}

func (w *Worker) encodingSettings() (accelerator, string) {
	w.ui.Lock()
	defer w.ui.Unlock()
	preset := w.ui.CPUPreset
	if !validPreset(preset) {
		preset = "veryfast"
	}
	return w.selected(), preset
}

func setPreset(args []string, preset string) {
	for i := 1; i < len(args); i++ {
		if args[i-1] == "-preset" {
			args[i] = preset
		}
	}
}

// Some HEVC errors are logged without a failing FFmpeg exit status.
// Keep only a short suffix so split diagnostics are detected without storing logs.
type decodeLog struct {
	tail    string
	invalid bool
	reason  string
}

func (l *decodeLog) Write(p []byte) (int, error) {
	s := l.tail + string(p)
	for _, marker := range []string{"[error]", "[fatal]", "[panic]", "CABAC_MAX_BIN", "corrupt decoded frame"} {
		if strings.Contains(s, marker) {
			l.invalid = true
			if l.reason == "" {
				l.reason = "FFmpeg " + marker
			}
		}
	}
	// Report recognized diagnostics only. Raw stderr can include private paths.
	for _, reason := range []string{"CABAC_MAX_BIN", "cu_qp_delta", "corrupt decoded frame", "Invalid data found when processing input", "Error while decoding", "Input/output error", "No space left on device"} {
		if strings.Contains(s, reason) && (l.reason == "" || strings.HasPrefix(l.reason, "FFmpeg ")) {
			l.reason = reason
		}
	}
	l.tail = s[max(0, len(s)-64):]
	return len(p), nil
}

func verifyDecode(ctx context.Context, f *os.File, duration float64, send func(result)) error {
	return decodePass(ctx, f, duration, send, "CPU", accelerator{})
}

// Retry verification against the same output before considering a new encode.
func verifyOutput(ctx context.Context, f *os.File, duration float64, send func(result), mode string, device accelerator, events *jobEvents) error {
	switch mode {
	case "off":
		events.write("INFO", "Decode verification disabled")
		return ctx.Err()
	case "quick":
		events.write("INFO", "Quick CPU verification")
		return decodePass(ctx, f, min(duration, 30), send, "CPU · Quick", accelerator{})
	case "hardware":
		if device.Mode == "vaapi" || device.Mode == "nvenc" {
			label := "GPU (VAAPI)"
			if device.Mode == "nvenc" {
				label = "GPU (NVDEC)"
			}
			events.write("INFO", "Verifying video on "+label+" and audio on CPU")
			err := decodePass(ctx, f, duration, send, label, device)
			if err == nil || ctx.Err() != nil {
				return err
			}
		}
		events.write("WARN", "GPU verification unavailable or failed · checking the same output on CPU")
		return decodePass(ctx, f, duration, send, "CPU fallback", accelerator{})
	default:
		events.write("INFO", "Full CPU verification")
		return verifyDecode(ctx, f, duration, send)
	}
}

func decodePass(ctx context.Context, f *os.File, duration float64, send func(result), label string, device accelerator) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if duration <= 0 {
		return errors.New("Invalid verification duration")
	}
	if _, err := f.Seek(0, 0); err != nil {
		return errors.New("Cannot rewind output")
	}
	args := []string{"-nostdin", "-hide_banner", "-nostats", "-v", "level+warning", "-xerror", "-err_detect", "explode", "-progress", "pipe:1"}
	switch device.Mode {
	case "vaapi":
		args = append(args, "-hwaccel", "vaapi", "-hwaccel_device", device.Device, "-hwaccel_output_format", "vaapi")
	case "nvenc":
		args = append(args, "-hwaccel", "cuda", "-hwaccel_device", "0", "-hwaccel_output_format", "cuda")
	}
	args = append(args, sourceArgs()...)
	if label == "CPU · Quick" {
		args = append(args, "-t", "30")
	}
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?", "-f", "null", "-")
	cmd := exec.CommandContext(ctx, mediaTool("ffmpeg"), args...)
	device.configure(cmd)
	cmd.ExtraFiles = []*os.File{f}
	var log decodeLog
	cmd.Stderr = &log
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return errors.New("Cannot start FFmpeg verification")
	}
	defer manageProcess(ctx, cmd.Process.Pid, nil)()
	stats := encodeStats{Duration: duration, Verifier: label}
	report := func() {
		if send != nil {
			snapshot := stats
			send(result{Progress: &snapshot, State: "Encoding", Percent: 99, Detail: fmt.Sprintf("Verifying video and audio · %.0f%%", 100*stats.Position/duration)})
		}
	}
	report()
	scanner := bufio.NewScanner(pipe)
	frames := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "frame=") {
			n, _ := strconv.Atoi(strings.TrimSpace(line[6:]))
			frames = n > 0
		}
		if stats.read(line) {
			report()
		}
	}
	if scanner.Err() != nil {
		pipe.Close()
	}
	if err := cmd.Wait(); err != nil || scanner.Err() != nil || log.invalid || !frames || stats.Position <= 0 || stats.Position+2 < duration {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		reason := log.reason
		if reason == "" {
			switch {
			case err != nil:
				reason = err.Error()
			case scanner.Err() != nil:
				reason = "progress read failed"
			case !frames:
				reason = "no video frames decoded"
			default:
				reason = "incomplete stream"
			}
		}
		return fmt.Errorf("FFmpeg verification failed (%s, %.1f/%.1f s) · %s", label, stats.Position, duration, reason)
	}
	return ctx.Err()
}
