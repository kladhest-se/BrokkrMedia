package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type benchmark struct {
	Running bool
	Stage   string
	Results []string
}

func advice(speed float64, realFile bool) string {
	switch {
	case !realFile:
		if speed >= 1 {
			return "Keeps up with 30 fps. Test a typical file before considering an upgrade."
		}
		return "Below 30 fps. Check system load and test a typical file before buying hardware."
	case speed >= 1:
		return "Meets real time on this sample. Keep this hardware for one stream."
	default:
		return "Suitable for offline work if the queue clears. If real time is required, check decoding, storage and encoder load before upgrading the bottleneck."
	}
}

// The dashboard mutex protects both the benchmark reservation and its report.
func (w *Worker) runBenchmark(ctx context.Context, base, path string, youtube bool) {
	d := &w.ui
	defer func() {
		d.Lock()
		if ctx.Err() != nil {
			d.Bench.Stage = "Stopped"
		} else {
			d.Bench.Stage = "Complete"
		}
		d.Bench.Running = false
		d.cancelBench = nil
		d.Unlock()
	}()
	run := func(label string, f *os.File, args []string, seconds float64) {
		hw := hardware(args)
		for _, gpu := range []bool{true, false} {
			if ctx.Err() != nil || gpu && w.Encoder == "cpu" || !gpu && w.Encoder == "vaapi" {
				continue
			}
			opts, mode := args, "CPU"
			if gpu {
				opts, mode = hw, "VAAPI"
			}
			title := label + " · " + mode
			d.Lock()
			d.Bench.Stage = title
			d.Unlock()
			attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
			msg, ok := w.measure(attempt, f, opts, gpu, seconds)
			if attempt.Err() == context.DeadlineExceeded {
				msg = "Timed out after two minutes. Check system load."
			}
			cancel()
			if ctx.Err() != nil {
				return
			}
			d.Lock()
			d.Bench.Results = append(d.Bench.Results, title+" · "+msg)
			d.Unlock()
			if ok {
				return
			}
		}
	}
	if youtube {
		dir, err := os.MkdirTemp(w.WorkDir, "youtube-benchmark-*")
		if err != nil {
			d.Lock()
			d.Bench.Results = []string{"Cannot create sample directory."}
			d.Unlock()
			return
		}
		defer os.RemoveAll(dir)
		d.Lock()
		d.Bench.Stage = "Downloading and verifying yt-dlp"
		d.Unlock()
		tool, cleanup, err := testTool(ctx)
		if err != nil {
			d.Lock()
			d.Bench.Results = []string{"Cannot fetch or verify the Linux x86-64 yt-dlp release. Check GitHub access and temporary storage."}
			d.Unlock()
			return
		}
		defer cleanup()
		d.Lock()
		d.Bench.Stage = "Downloading Big Buck Bunny · 4K"
		d.Unlock()
		start := time.Now()
		name, msg := downloadSample(ctx, dir, tool)
		if name == "" {
			d.Lock()
			d.Bench.Results = []string{msg}
			d.Unlock()
			return
		}
		d.Lock()
		d.Bench.Results = []string{fmt.Sprintf("YouTube download · %.1f s", time.Since(start).Seconds())}
		d.Unlock()
		base, path = dir, name
	}
	if path != "" {
		f, args, label, seconds := sample(ctx, base, path)
		if f == nil {
			d.Lock()
			d.Bench.Results = append(d.Bench.Results, label)
			d.Unlock()
			return
		}
		defer f.Close()
		if youtube && seconds < 25 {
			d.Lock()
			d.Bench.Results = append(d.Bench.Results, "Downloaded clip too short for a reliable test.")
			d.Unlock()
			return
		}
		run(label, f, args, seconds)
		return
	}
	for _, size := range [][2]int{{1920, 1080}, {3840, 2160}} {
		x := info{Streams: []stream{{Type: "video", Codec: "rawvideo", Pix: "yuv420p", Width: size[0], Height: size[1]}}}
		x.Format.Duration = "30"
		_, args := plan(x, "")
		run(fmt.Sprintf("%dp %s", size[1], map[int]string{1080: "H.264", 2160: "HEVC"}[size[1]]), nil, args, 30)
	}
}

func sample(ctx context.Context, base, path string) (*os.File, []string, string, float64) {
	fail := "Choose a readable video inside the selected media folder."
	if !filepath.IsAbs(base) || !filepath.IsLocal(path) {
		return nil, nil, fail, 0
	}
	root, e := os.OpenRoot(base)
	if e != nil {
		return nil, nil, fail, 0
	}
	defer root.Close()
	st, e := root.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return nil, nil, fail, 0
	}
	f, e := root.Open(path)
	if e != nil {
		return nil, nil, fail, 0
	}
	x, e := probe(ctx, f)
	if e != nil {
		f.Close()
		return nil, nil, "Cannot probe this file. Check ffprobe and file access.", 0
	}
	res, args := plan(x, path)
	if args == nil || hardware(args) == nil {
		f.Close()
		return nil, nil, res.Detail + ". Choose an SDR file requiring video encoding.", 0
	}
	return f, args, res.Detail, min(30, x.duration())
}

func (w *Worker) measure(ctx context.Context, f *os.File, args []string, gpu bool, seconds float64) (string, bool) {
	tmp, e := os.CreateTemp(w.WorkDir, "benchmark-*.mp4")
	if e != nil {
		return "Cannot write to the working directory.", false
	}
	name := tmp.Name()
	tmp.Close()
	defer os.Remove(name)
	start := time.Now()
	if f != nil {
		e = w.encode(ctx, f, name, append(args, "-t", "30"), gpu, seconds, func(result) {})
	} else {
		size := "1920x1080"
		if strings.Contains(strings.Join(args, " "), "hvc1") {
			size = "3840x2160"
		}
		opts := []string{"-nostdin", "-v", "error", "-xerror"}
		if gpu {
			opts = append(opts, "-vaapi_device", w.Device)
		}
		opts = append(opts, "-f", "lavfi", "-i", "testsrc2=size="+size+":rate=30")
		opts = append(opts, args...)
		e = exec.CommandContext(ctx, mediaTool("ffmpeg"), append(opts, "-frames:v", "900", "-movflags", "+faststart", "-y", name)...).Run()
	}
	elapsed := time.Since(start).Seconds()
	if e != nil {
		if gpu {
			return "Failed. Check render permissions, VAAPI profiles, FFmpeg and free space.", false
		}
		return "Failed. Check FFmpeg software encoders, source and free space.", false
	}
	out, e := os.Open(name)
	if e != nil {
		return "Cannot read test output.", false
	}
	defer out.Close()
	x, e := probe(ctx, out)
	v, _ := x.tracks()
	if e != nil || v.Width <= 0 || x.duration() < seconds*0.95 || x.duration() > 31 {
		return "Incomplete or unreadable test output.", false
	}
	speed := x.duration() / elapsed
	fps := ""
	if f == nil {
		fps = fmt.Sprintf("%.1f fps · ", 900/elapsed)
	}
	return fmt.Sprintf("%s%.2f× real time · %.1f s elapsed · %s", fps, speed, elapsed, advice(speed, f != nil)), true
}
