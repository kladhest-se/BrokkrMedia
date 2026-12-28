package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestExplicitTargets(t *testing.T) {
	var o outputSpec
	o.Container = "mp4"
	o.Audio.Codec = "copy"
	o.Video.Quality = 21
	for codec, tag := range map[string]string{"h264": "avc1", "hevc": "hvc1"} {
		o.Video.Codec, o.Video.Tag = codec, tag
		if !o.valid() {
			t.Fatal(codec)
		}
		o.Video.Tag = "-i"
		if o.valid() {
			t.Fatal("accepted arbitrary tag")
		}
		o.Video.Tag = tag
		o.Video.Codec = "-filter_complex"
		if o.valid() {
			t.Fatal("accepted arbitrary codec")
		}
	}
}

func TestProfileStreamCopy(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(mediaTool(tool)); err != nil {
			t.Skip(err)
		}
	}
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mkv")
	if b, e := exec.Command(mediaTool("ffmpeg"), "-v", "error", "-f", "lavfi", "-i", "color=size=128x96:duration=1", "-f", "lavfi", "-i", "sine=duration=1", "-c:v", "libx264", "-c:a", "pcm_s16le", src).CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, b)
	}
	var o outputSpec
	o.Container = "mp4"
	o.Video.Codec = "copy"
	o.Video.Tag = "avc1"
	o.Audio.Codec = "aac"
	o.Audio.Channels = 2
	o.Audio.Bitrate = 192000
	for _, name := range []string{"audio", "remux", "h264"} {
		if name == "remux" {
			o.Audio.Codec = "copy"
			o.Audio.Channels = 0
			o.Audio.Bitrate = 0
		}
		if name == "h264" {
			o.Video.Codec = "h264"
			o.Video.Quality = 21
		}
		f, e := os.Open(src)
		if e != nil {
			t.Fatal(e)
		}
		x, e := probe(ctx, f)
		if e != nil {
			t.Fatal(e)
		}
		r, args := explicitPlan(x, &o)
		if r.State != "Eligible" {
			t.Fatal(r)
		}
		src = filepath.Join(dir, name+".mp4")
		if b, e := encodeCommand(ctx, f, src, args, accelerator{Mode: "cpu"}).CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
		f.Close()
		dst, e := os.Open(src)
		if e != nil {
			t.Fatal(e)
		}
		y, e := probe(ctx, dst)
		dst.Close()
		if e != nil || !o.matches(x, y) {
			t.Fatal(name, e, y)
		}
	}
}
