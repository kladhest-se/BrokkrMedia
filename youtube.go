package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Only the official Blender Foundation sample is accepted. No user URLs,
// cookies, config files or external plugins are needed.
func downloadSample(ctx context.Context, dir, tool string) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--no-playlist", "--no-progress", "--retries", "1", "--socket-timeout", "15",
		"--download-sections", "*00:00:30-00:01:00", "--merge-output-format", "mkv", "-o", "sample.%(ext)s",
		"-f", "bv[height=2160][dynamic_range=SDR][vcodec^=av01]+ba/bv[height=2160][dynamic_range=SDR][vcodec^=vp9]+ba")
	if tools := os.Getenv("BROKKR_TOOLS"); tools != "" {
		cmd.Args = append(cmd.Args, "--ffmpeg-location", tools)
	}
	cmd.Args = append(cmd.Args, "https://www.youtube.com/watch?v=aqz-KE-bpKQ")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TMPDIR="+filepath.Dir(tool), "HOME="+dir)
	// yt-dlp launches FFmpeg for partial downloads.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if _, err := cmd.Output(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && bytes.Contains(bytes.ToLower(exit.Stderr), []byte("sign in to confirm")) {
			return "", "YouTube declined the anonymous request. No credentials were sent. Choose a mapped file or generated video. Encoder performance was not tested."
		}
		return "", "YouTube download failed. Check connectivity, available 4K formats and Deno. Try a mapped file instead."
	}
	for _, name := range []string{"sample.mkv", "sample.webm", "sample.mp4"} {
		if st, e := os.Lstat(filepath.Join(dir, name)); e == nil && st.Mode().IsRegular() && st.Size() > 0 {
			return name, ""
		}
	}
	return "", "No usable sample downloaded. Try a mapped file."
}
