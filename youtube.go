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
func downloadSample(ctx context.Context, dir, tool string, progress func(int64)) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "--js-runtimes", "deno:"+filepath.Join(filepath.Dir(tool), "deno"), "--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--no-playlist", "--no-progress", "--sleep-requests", "1", "--sleep-interval", "2", "--concurrent-fragments", "1", "--retries", "2", "--fragment-retries", "2", "--retry-sleep", "http:exp=5:30", "--retry-sleep", "fragment:exp=5:30", "--socket-timeout", "15")
	cmd.Args = append(cmd.Args, "--downloader", "native", "--fixup", "never", "--max-filesize", "1G", "-f", "bv[protocol=https][height=2160][dynamic_range=SDR][vcodec^=av01]/bv[protocol=https][height=2160][dynamic_range=SDR][vcodec^=vp9]")
	cmd.Args = append(cmd.Args, "-o", "video.%(ext)s")
	cmd.Args = append(cmd.Args, "https://www.youtube.com/watch?v=aqz-KE-bpKQ")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DENO_DIR="+filepath.Join(filepath.Dir(tool), "deno-cache"), "TMPDIR="+filepath.Dir(tool), "HOME="+dir)
	// Stop Deno along with yt-dlp when the benchmark is cancelled.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	done := make(chan error, 1)
	go func() {
		_, err := cmd.Output()
		done <- err
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var err error
download:
	for {
		select {
		case err = <-done:
			break download
		case <-ticker.C:
			for _, name := range []string{"video.mp4.part", "video.webm.part"} {
				if st, e := os.Lstat(filepath.Join(dir, name)); e == nil && st.Mode().IsRegular() {
					progress(st.Size())
				}
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", "YouTube download timed out or was stopped."
		}
		return "", downloadError(err)
	}
	for _, name := range []string{"video.webm", "video.mp4"} {
		if st, e := os.Lstat(filepath.Join(dir, name)); e == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() <= 1<<30 {
			return name, ""
		}
	}
	return "", "No usable 4K video within the 1 GiB download limit."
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
		return "YouTube asked yt-dlp to sign in. The worker does not use your browser session. Try a mapped video or the generated benchmark."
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
	}
	return fmt.Sprintf("YouTube download failed (yt-dlp exit %d). Try a mapped file.", exit.ExitCode())
}
