package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type benchmark struct {
	Live    benchStats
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
	target, preset := w.encodingSettings()
	d := &w.ui
	successes, expected := 0, 1

	defer func() {
		d.Lock()
		switch {
		case ctx.Err() != nil:
			d.Bench.Stage = "Stopped"
		case successes == 0:
			d.Bench.Stage = "No successful measurements"

		case successes < expected:
			d.Bench.Stage = "Some tests failed"
		default:
			d.Bench.Stage = "Complete"
		}
		d.Bench.Running = false
		d.cancelBench = nil
		d.Benchmarks = append([]benchmarkRecord{{target.Label, d.Bench.Stage, time.Now().Unix(), d.Bench.Results}}, d.Benchmarks...)
		d.Benchmarks = d.Benchmarks[:min(len(d.Benchmarks), 20)]
		d.persist()
		d.Unlock()
	}()
	if err := w.checkProcessing(); err != nil {
		d.Lock()
		d.Bench.Results = append(d.Bench.Results, err.Error())
		d.Unlock()
		return
	}
	run := func(label string, f *os.File, args []string, seconds float64) {
		setPreset(args, preset)
		hw := target.hardware(args)
		for _, gpu := range []bool{true, false} {
			if ctx.Err() != nil || gpu && target.Mode == "cpu" || !gpu && (target.Mode == "vaapi" || target.Mode == "nvenc") {
				continue
			}
			device := accelerator{Mode: "cpu"}
			opts, mode := args, "CPU"
			if gpu {
				device = target
				opts, mode = hw, "VAAPI"
				if device.Mode == "nvenc" {
					mode = "NVENC"
				}
			}
			title := label + " · " + mode
			d.Lock()
			d.Bench.Live = benchStats{}
			d.Bench.Stage = title
			d.Unlock()
			attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
			msg, ok := w.measure(attempt, f, opts, device, seconds)
			if attempt.Err() == context.DeadlineExceeded {
				msg = "Timed out after two minutes. Check system load."
			}
			cancel()
			if ctx.Err() != nil {
				return
			}
			d.Lock()
			if ok {
				d.Bench.Live.Verified = true
				msg += d.Bench.Live.summary()
			}
			d.Bench.Results = append(d.Bench.Results, title+" · "+msg)
			d.Unlock()
			if ok {
				successes++
				return
			}
		}
	}
	generated := func(width, height int, codec string) {
		x := info{Streams: []stream{{Type: "video", Codec: "rawvideo", Pix: "yuv420p", Width: width, Height: height}}}
		x.Format.Duration = "30"
		_, args := plan(x, "")
		run(fmt.Sprintf("Generated %dp %s · 30 fps", height, codec), nil, args, 30)
	}
	unavailable := func(msg string) {
		if ctx.Err() != nil {
			return
		}
		d.Lock()
		d.Bench.Results = append(d.Bench.Results, msg)
		d.Unlock()

	}
	if youtube {
		dir, err := os.MkdirTemp(w.processingDir(), "youtube-benchmark-*")
		if err != nil {
			unavailable("Cannot create sample directory.")
			return
		}
		defer os.RemoveAll(dir)
		d.Lock()
		d.Bench.Stage = "Downloading and verifying yt-dlp"
		d.Unlock()
		tool, cleanup, err := testTool(ctx)
		if err != nil {
			unavailable("Cannot fetch or verify the Linux x86-64 yt-dlp release. Check GitHub access and temporary storage.")
			return
		}
		defer cleanup()
		version, err := toolVersion(ctx, tool)
		if err != nil {
			unavailable("Verified yt-dlp could not start. Check temporary directory execution permissions.")
			return
		}
		d.Lock()
		d.Bench.Results = append(d.Bench.Results, "Verified yt-dlp · "+version)
		d.Bench.Stage = "Downloading and verifying Deno"
		d.Unlock()
		deno, err := fetchAsset(ctx, filepath.Dir(tool), &http.Client{Timeout: 90 * time.Second, CheckRedirect: releaseRedirect}, denoRelease, denoAsset, "deno.zip")
		if err != nil {
			unavailable("Could not download or verify Deno from GitHub. Check network and temporary space.")
			return
		}
		runtimeVersion, err := toolVersion(ctx, deno)
		if err != nil {
			unavailable("Verified Deno could not start on this host.")
			return
		}
		d.Lock()
		d.Bench.Results = append(d.Bench.Results, "Verified runtime · "+runtimeVersion)
		d.Bench.Stage = "Downloading Big Buck Bunny · 4K"
		d.Unlock()
		start := time.Now()
		name, msg := downloadSample(ctx, dir, tool, func(size int64) {
			d.Lock()
			d.Bench.Stage = fmt.Sprintf("Downloading 4K video with yt-dlp · %.1f MiB received · %.1f MiB/s average", float64(size)/(1<<20), float64(size)/(1<<20)/time.Since(start).Seconds())
			d.Unlock()
		})
		d.Lock()
		d.youtubeLast = time.Now()
		d.Unlock()
		source := "YouTube 4K video only · first 30 seconds"
		if name == "" {
			unavailable(msg)
			return
		}
		d.Lock()
		d.Bench.Stage = "Inspecting downloaded 4K video"
		d.Bench.Results = append(d.Bench.Results, fmt.Sprintf("%s · downloaded with yt-dlp in %.1f s", source, time.Since(start).Seconds()))
		d.Unlock()
		base, path = dir, name
	}
	if path != "" {
		f, args, label, seconds := sample(ctx, base, path)
		if f == nil {
			unavailable(label)
			return
		}
		defer f.Close()
		if youtube && seconds < 25 {
			unavailable("Downloaded clip too short for a reliable test.")
			return
		}
		run(label, f, args, seconds)
		return
	}
	expected = 2
	generated(1920, 1080, "H.264")
	generated(3840, 2160, "HEVC")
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

func (w *Worker) measure(ctx context.Context, f *os.File, args []string, device accelerator, seconds float64) (string, bool) {
	tmp, e := os.CreateTemp(w.processingDir(), "benchmark-*.mp4")
	if e != nil {
		return "Cannot write to the working directory.", false
	}
	name := tmp.Name()
	tmp.Close()
	defer os.Remove(name)
	start := time.Now()
	if f != nil {
		e = w.measured(ctx, encodeCommand(ctx, f, name, append(args, "-t", "30"), device), device, seconds)
	} else {
		size := "1920x1080"
		if strings.Contains(strings.Join(args, " "), "hvc1") {
			size = "3840x2160"
		}
		opts := []string{"-nostdin", "-v", "error", "-xerror", "-progress", "pipe:1"}
		opts = append(opts, device.input()...)
		opts = append(opts, "-f", "lavfi", "-i", "testsrc2=size="+size+":rate=30")
		opts = append(opts, args...)
		cmd := exec.CommandContext(ctx, mediaTool("ffmpeg"), append(opts, "-frames:v", "900", "-movflags", "+faststart", "-y", name)...)
		device.configure(cmd)
		e = w.measured(ctx, cmd, device, seconds)
	}
	elapsed := time.Since(start).Seconds()
	if e != nil {
		if device.Mode != "cpu" {
			return "Failed. Check GPU permissions, drivers, FFmpeg and free space.", false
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
	if verifyDecode(ctx, out, x.duration(), nil) != nil {
		return "Output failed full decode verification.", false
	}
	speed := x.duration() / elapsed
	fps := ""
	if f == nil {
		fps = fmt.Sprintf("%.1f fps · ", 900/elapsed)
	}
	return fmt.Sprintf("%s%.2f× real time · %.1f s elapsed · %s", fps, speed, elapsed, advice(speed, f != nil)), true
}
