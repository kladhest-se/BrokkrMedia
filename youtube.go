package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Only the official Blender Foundation sample is accepted. No user URLs,
// cookies, config files or external plugins are needed.
func downloadSample(ctx context.Context, dir, tool string) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "--js-runtimes", "deno:"+filepath.Join(filepath.Dir(tool), "deno"), "--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--no-playlist", "--no-progress", "--retries", "1", "--socket-timeout", "15",
		"--download-sections", "*00:00:30-00:01:00", "--merge-output-format", "mkv", "-o", "sample.%(ext)s",
		"-f", "bv[height=2160][dynamic_range=SDR][vcodec^=av01]+ba/bv[height=2160][dynamic_range=SDR][vcodec^=vp9]+ba")
	if tools := os.Getenv("BROKKR_TOOLS"); tools != "" {
		cmd.Args = append(cmd.Args, "--ffmpeg-location", tools)
	}
	cmd.Args = append(cmd.Args, "https://www.youtube.com/watch?v=aqz-KE-bpKQ")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DENO_DIR="+filepath.Join(filepath.Dir(tool), "deno-cache"), "TMPDIR="+filepath.Dir(tool), "HOME="+dir)
	// yt-dlp launches FFmpeg for partial downloads.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if _, err := cmd.Output(); err != nil {
		if ctx.Err() != nil {
			return "", "YouTube download timed out or was stopped."
		}
		return "", downloadError(err)
	}
	for _, name := range []string{"sample.mkv", "sample.webm", "sample.mp4"} {
		if st, e := os.Lstat(filepath.Join(dir, name)); e == nil && st.Mode().IsRegular() && st.Size() > 0 {
			return name, ""
		}
	}
	return "", "No usable sample downloaded. Try a mapped file."
}

// Classify failures without exposing signed media URLs or host paths.
func downloadError(err error) string {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return "Cannot start yt-dlp. Check execution permissions on the temporary directory."
	}
	msg := strings.ToLower(string(exit.Stderr))
	switch {
	case strings.Contains(msg, "sign in to confirm"):
		return "YouTube declined the anonymous request."
	case strings.Contains(msg, "403 forbidden"):
		return "YouTube refused the media download (HTTP 403)."
	case strings.Contains(msg, "429"):
		return "YouTube rate limited this request. Try later."
	case strings.Contains(msg, "no supported javascript runtime"):
		return "yt-dlp failed and found no JavaScript runtime. The private Deno runtime was unavailable to yt-dlp."
	case strings.Contains(msg, "requested format is not available"):
		return "YouTube did not offer a matching 4K SDR AV1 or VP9 stream."
	case strings.Contains(msg, "permission denied"):
		return "yt-dlp reported a permission error. Check temporary storage and tool access."
	case strings.Contains(msg, "ffmpeg"):
		return "yt-dlp reported an FFmpeg failure while fetching the clip. Run brokkrmediactl check."
	}
	return fmt.Sprintf("YouTube download failed (yt-dlp exit %d). Try a mapped file.", exit.ExitCode())
}
