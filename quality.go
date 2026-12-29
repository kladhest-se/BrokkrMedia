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
}

func (l *decodeLog) Write(p []byte) (int, error) {
	s := l.tail + string(p)
	for _, marker := range []string{"[error]", "[fatal]", "[panic]", "CABAC_MAX_BIN", "corrupt decoded frame"} {
		if strings.Contains(s, marker) {
			l.invalid = true
		}
	}
	l.tail = s[max(0, len(s)-32):]
	return len(p), nil
}

func verifyDecode(ctx context.Context, f *os.File, duration float64, send func(result)) error {
	if _, err := f.Seek(0, 0); err != nil {
		return errors.New("Cannot rewind output")
	}
	args := []string{"-nostdin", "-hide_banner", "-nostats", "-v", "level+warning", "-xerror", "-err_detect", "explode", "-progress", "pipe:1"}
	args = append(args, sourceArgs()...)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?", "-f", "null", "-")
	cmd := exec.CommandContext(ctx, mediaTool("ffmpeg"), args...)
	cmd.ExtraFiles = []*os.File{f}
	var log decodeLog
	cmd.Stderr = &log
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return errors.New("Cannot start FFmpeg verification")
	}
	defer manageProcess(ctx, cmd.Process.Pid, nil)()
	stats := encodeStats{Duration: duration}
	scanner := bufio.NewScanner(pipe)
	frames := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "frame=") {
			n, _ := strconv.Atoi(strings.TrimSpace(line[6:]))
			frames = n > 0
		}
		if stats.read(line) && send != nil {
			snapshot := stats
			send(result{Progress: &snapshot, State: "Encoding", Percent: 99, Detail: fmt.Sprintf("Verifying video and audio · %.0f%%", 100*stats.Position/duration)})
		}
	}
	if scanner.Err() != nil {
		pipe.Close()
	}
	if err := cmd.Wait(); err != nil || scanner.Err() != nil || log.invalid || !frames || stats.Position <= 0 || stats.Position+2 < duration {
		return errors.New("Output failed full FFmpeg decode verification")
	}
	return ctx.Err()
}
