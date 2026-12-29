package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type stream struct {
	Profile     string
	Rate        string `json:"avg_frame_rate"`
	Codec       string `json:"codec_name"`
	Type        string `json:"codec_type"`
	Tag         string `json:"codec_tag_string"`
	Color       string `json:"color_transfer"`
	Pix         string `json:"pix_fmt"`
	Disposition struct {
		Cover int `json:"attached_pic"`
	}
	Width, Height, Channels int
}
type info struct {
	Streams []stream
	Format  struct {
		Duration  string
		Container string `json:"format_name"`
	}
}

// Installed workers use absolute paths even if the private pair disappears.
// Standalone development builds can still use PATH.
func mediaTool(name string) string {
	if dir := os.Getenv("BROKKR_TOOLS"); dir != "" {
		return filepath.Join(dir, name)
	}
	return name
}

func sourceArgs() []string {
	path := "/proc/self/fd/3"
	if runtime.GOOS == "darwin" {
		path = "/dev/fd/3"
	}
	return []string{"-protocol_whitelist", "file", "-format_whitelist", "matroska,webm,mov,mp4,m4a,3gp,3g2,mj2", "-i", path}
}
func probe(ctx context.Context, f *os.File) (info, error) {
	var x info
	f.Seek(0, 0)
	cmd := exec.CommandContext(ctx, mediaTool("ffprobe"), append([]string{"-v", "error", "-show_streams", "-show_format", "-of", "json"}, sourceArgs()...)...)
	cmd.ExtraFiles = []*os.File{f}
	data, e := cmd.Output()
	if e != nil || json.Unmarshal(data, &x) != nil {
		return x, errors.New("ffprobe could not inspect video")
	}
	return x, nil
}
func (x info) duration() float64 {
	d, _ := strconv.ParseFloat(x.Format.Duration, 64)
	if math.IsNaN(d) || math.IsInf(d, 0) {
		return 0
	}
	return d
}
func (x info) tracks() (v, a stream) {
	for _, s := range x.Streams {
		if s.Type == "video" {
			v = s
		}
		if s.Type == "audio" {
			a = s
		}
	}
	return
}
func plan(x info, path string) (result, []string) {
	v, a := x.tracks()
	skip := func(reason string) (result, []string) { return result{State: "Skipped", Detail: reason}, nil }
	if v.Width <= 0 || v.Height <= 0 || v.Disposition.Cover != 0 || x.duration() <= 0 || math.IsNaN(x.duration()) || math.IsInf(x.duration(), 0) {
		return skip("Missing video or duration")
	}
	expected := 1
	if a.Codec != "" {
		expected++
	}
	if len(x.Streams) != expected {
		return skip("Multiple tracks or embedded subtitles require review")
	}
	if v.Color == "smpte2084" || v.Color == "arib-std-b67" || strings.Contains(v.Pix, "10") || strings.Contains(v.Pix, "12") {
		return skip("HDR or high bit depth · original retained")
	}
	codec := "h264"
	tag := "avc1"
	if v.Width > 1920 || v.Height > 1080 || v.Codec == "hevc" {
		codec = "hevc"
		tag = "hvc1"
	}
	copyVideo := (v.Codec == "hevc" || v.Codec == "h264") && (v.Pix == "yuv420p" || v.Pix == "yuvj420p")
	if copyVideo {
		codec = v.Codec
		if codec == "h264" {
			tag = "avc1"
		}
	}
	copyAudio := a.Codec == "" || a.Codec == "aac" && a.Channels <= 2
	if copyVideo && copyAudio && strings.EqualFold(filepath.Ext(path), ".mp4") && v.Tag == tag {
		return skip("Already compatible")
	}
	args := []string{"-map", "0:v:0", "-map", "0:a:0?", "-tag:v", tag}
	if copyVideo {
		args = append(args, "-c:v", "copy")
	} else if codec == "hevc" {
		args = append(args, "-c:v", "libx265", "-preset", "fast", "-crf", "23", "-x265-params", "pools=4:frame-threads=2", "-pix_fmt", "yuv420p")
	} else {
		args = append(args, "-c:v", "libx264", "-preset", "fast", "-crf", "20", "-threads", "4", "-pix_fmt", "yuv420p")
	}
	if copyAudio {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "aac", "-b:a", "192k", "-ac", "2")
	}
	detail := fmt.Sprintf("%dp %s → %s", v.Height, v.Codec, codec)
	if a.Codec != "" {
		detail += " · " + a.Codec + " → AAC"
	}
	return result{State: "Eligible", Detail: detail, Height: v.Height}, args
}
func hardware(args []string) []string { return accelerator{}.hardware(args) }
func (a accelerator) hardware(args []string) []string {
	return a.hardwareFor(args, 0, 23)
}
func (a accelerator) hardwareFor(args []string, height, quality int) []string {
	for i, s := range args {
		if s == "libx264" || s == "libx265" {
			codec := "h264"
			if s == "libx265" {
				codec = "hevc"
			}
			j := i
			for args[j] != "-c:a" {
				j++
			}
			out := append([]string{}, args[:i-1]...)
			out = append(out, a.video(codec, height, quality)...)
			return append(out, args[j:]...)
		}
	}
	return nil
}
func encodeCommand(ctx context.Context, f *os.File, path string, args []string, target accelerator) *exec.Cmd {
	f.Seek(0, 0)
	opts := []string{"-nostdin", "-v", "error", "-xerror", "-progress", "pipe:1"}
	opts = append(opts, target.input()...)
	if target.decode {
		if target.Mode == "nvenc" {
			opts = append(opts, "-hwaccel", "cuda")
		} else {
			opts = append(opts, "-hwaccel", "vaapi", "-hwaccel_device", target.Device)
		}
	}
	opts = append(opts, sourceArgs()...)
	opts = append(opts, args...)
	cmd := exec.CommandContext(ctx, mediaTool("ffmpeg"), append(opts, "-movflags", "+faststart", "-y", path)...)
	target.configure(cmd)
	cmd.ExtraFiles = []*os.File{f}
	return cmd
}

func (w *Worker) encode(ctx context.Context, f *os.File, path string, args []string, target accelerator, dur float64, fallback bool, send func(result)) error {
	cmd := encodeCommand(ctx, f, path, args, target)
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	var load atomic.Pointer[engineLoad]
	defer manageProcess(ctx, cmd.Process.Pid, func(v engineLoad) { load.Store(&v) })()
	scan := bufio.NewScanner(pipe)
	stats := encodeStats{Duration: dur, Fallback: fallback}
	for i, arg := range args {
		if arg == "-c:v" && i+1 < len(args) {
			stats.Encoder = args[i+1]
			break
		}
	}
	report := func() {
		snapshot := stats
		snapshot.Engines = load.Load()
		snapshot.HardwareDecode = target.decode
		send(result{State: "Encoding", Percent: int(min(99, 100*stats.Position/dur)), metrics: &snapshot})
	}
	report()
	for scan.Scan() {
		if stats.read(scan.Text()) {
			report()
		}
	}
	return cmd.Wait()
}
func (w *Worker) run(ctx context.Context, q request, f *os.File, out io.Writer, send func(result)) error {
	src, e := probe(ctx, f)
	if e != nil {
		return e
	}
	var res result
	var args []string
	if q.Version == 2 {
		res, args = explicitPlan(src, q.Output)
	} else {
		res, args = plan(src, q.Path)
	}
	if args == nil || q.Op == "scan" {
		send(res)
		return nil
	}
	send(result{State: "Encoding", Detail: res.Detail})
	resume := false
	if q.attempt != nil && q.attempt.path != "" && readReceipt(q.attempt.path).ID == q.attempt.id {
		st, err := os.Lstat(q.attempt.path + ".mp4")
		resume = err == nil && st.Mode().IsRegular()
	}
	if free := freeBytes(w.WorkDir); !resume && free > 0 && free < uint64(max(q.Size, 0))+64<<20 {
		return errors.New("Insufficient disk space for conversion")
	}
	tmp, e := os.CreateTemp(w.WorkDir, "brokkr-work-*.mp4")
	if e != nil {
		return errors.New("No temporary storage")
	}
	name := tmp.Name()
	tmp.Close()
	defer os.Remove(name)
	started := time.Now()
	limits := w.resources()
	ctx = resourcesContext(ctx, limits)
	target, preset := w.encodingSettings()
	w.ui.Lock()
	mode := w.ui.VerifyMode
	w.ui.Unlock()
	setPreset(args, preset)
	quality := 23
	if q.Output != nil {
		quality = q.Output.Video.Quality
	}
	hw := target.hardwareFor(args, res.Height, quality)
	if q.Output != nil {
		for i, s := range hw {
			if s == "-qp" {
				hw[i+1] = strconv.Itoa(q.Output.Video.Quality)
			}
		}
	}

	var verified *os.File
	var video, audio stream
	attempt := func(opts []string, device accelerator, fallback bool) error {
		recovering := resume
		resume = false
		if recovering {
			q.events.write("INFO", "Resuming verification of completed encode")
			os.Remove(name)
			if err := os.Link(q.attempt.path+".mp4", name); err != nil {
				return errors.New("Cannot reopen saved encode")
			}
		} else {
			q.events.encoding(opts)
			device.decode = limits.HardwareDecode && device.Mode != "cpu"
			err := w.encode(ctx, f, name, opts, device, src.duration(), fallback, send)
			if err != nil && device.decode && ctx.Err() == nil {
				q.events.write("WARN", "Hardware decode attempt failed · retrying with software decoding")
				device.decode = false
				err = w.encode(ctx, f, name, opts, device, src.duration(), fallback, send)
			}
			if err != nil {
				return errors.New("FFmpeg failed. Check encoders, render access and temporary space")
			}
		}
		output, e := os.Open(name)
		if e != nil {
			return errors.New("Cannot open converted file")
		}

		dst, e := probe(ctx, output)
		v, a := dst.tracks()
		sv, sa := src.tracks()
		if e != nil || !q.Output.matches(src, dst) || v.Width != sv.Width || v.Height != sv.Height || v.Codec != "hevc" && v.Codec != "h264" || v.Codec == "hevc" && v.Tag != "hvc1" || sa.Codec != "" && a.Codec != "aac" || dst.duration() <= 0 || math.Abs(dst.duration()-src.duration()) > 2 {
			if q.attempt != nil && ctx.Err() == nil {
				removeCheckpoint(q.attempt.path)
			}
			output.Close()
			return errors.New("Output metadata verification failed")
		}

		if !recovering && q.attempt.stage(name, output) != nil {
			output.Close()
			return errors.New("Cannot save completed encode")
		}
		if err := verifyOutput(ctx, output, dst.duration(), send, mode, target, q.events); err != nil {
			if q.attempt != nil && ctx.Err() == nil {
				removeCheckpoint(q.attempt.path)
			}
			output.Close()
			return err
		}
		verified = output
		video, audio = v, a
		return nil
	}
	useGPU := resume || hw != nil && target.Mode != "cpu"
	if useGPU {
		e = attempt(hw, target, false)
	}
	if !useGPU || e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if useGPU {
			q.events.write("WARN", "Hardware attempt failed · "+e.Error()+" · Retrying on CPU")
			send(result{State: "Encoding", Detail: res.Detail + " · CPU fallback · " + preset + " · " + e.Error()})
		}
		e = attempt(args, accelerator{Mode: "cpu"}, useGPU)
	}
	if e != nil {
		return e
	}
	output := verified
	defer func() {
		if q.attempt == nil || q.attempt.file != output {
			output.Close()
		}
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	v, a := video, audio
	q.events.write("INFO", "Transcoding completed duration="+time.Since(started).Round(time.Millisecond).String())
	if _, err := output.Seek(0, 0); err != nil {
		return errors.New("Cannot rewind verified output")
	}
	res.Detail = fmt.Sprintf("%dp · %s · %s", v.Height, v.Codec, a.Codec)
	publish := func() error {
		err := w.publish(ctx, output, q.destination, send, res)
		if err == nil {
			q.events.write("INFO", "Output delivered via shared storage")
		}
		return err
	}
	// Both delivery modes use the instance workspace. Keep verified output
	// private until the client has a complete file to read.
	if w.BaseDir != "" && q.destination != "" {
		if err := output.Sync(); err != nil {
			return errors.New("Cannot sync verified MP4")
		}
		if q.Shared {
			return publish()
		}
		path := filepath.Join(q.destination, filepath.Base(name))
		if err := os.Link(name, path); err != nil {
			return errors.New("Cannot move verified MP4 to finished folder")
		}
		defer os.Remove(path)
		os.Remove(name)
	}
	if q.Shared {
		return publish()
	}
	if q.attempt != nil {
		q.attempt.file = output
		return deliver(ctx, output, nil, send, res)
	}
	e = deliver(ctx, output, out, send, res)
	if e == nil {
		q.events.write("INFO", "Output delivered via HTTPS")
	}
	return e
}

// FFmpeg writes key=value blocks terminated by progress=continue or end.
type encodeStats struct {
	Verifier                       string `json:",omitempty"`
	Engines                        *engineLoad
	HardwareDecode                 bool
	Encoder                        string
	Fallback                       bool
	Duration, Position, FPS, Speed float64
	Bytes                          int64
}

func (s *encodeStats) read(line string) bool {
	key, raw, ok := strings.Cut(line, "=")
	if !ok {
		return false
	}
	if key == "progress" {
		return true
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(raw, "x")), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		value = 0
	}
	switch key {
	case "out_time_us":
		s.Position = min(s.Duration, value/1e6)
	case "fps":
		s.FPS = value
	case "speed":
		s.Speed = value
	case "total_size":
		s.Bytes = int64(value)
	}
	return false
}
