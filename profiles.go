package main

import (
	"fmt"
	"strconv"
	"strings"
)

type sourceMedia struct {
	Width, Height, Channels                                                      int
	Duration                                                                     float64
	Video, Audio, PixelFormat, Tag, AudioProfile, FrameRate, Container, Transfer string
	Tracks                                                                       int
	Cover                                                                        bool
}
type outputSpec struct {
	Container string
	Video     struct {
		Codec, Tag string
		Quality    int
	}
	Audio struct {
		Codec             string
		Bitrate, Channels int
	}
}

func describeMedia(x info) sourceMedia {
	v, a := x.tracks()
	return sourceMedia{Width: v.Width, Height: v.Height, Channels: a.Channels, Duration: x.duration(), Video: v.Codec, Audio: a.Codec, PixelFormat: v.Pix, Tag: v.Tag, AudioProfile: a.Profile, FrameRate: v.Rate, Container: x.Format.Container, Transfer: v.Color, Tracks: len(x.Streams), Cover: v.Disposition.Cover != 0}
}

func (o *outputSpec) valid() bool {
	if o == nil || o.Container != "mp4" {
		return false
	}
	v, a := o.Video, o.Audio
	switch v.Codec {
	case "copy":
		if v.Quality != 0 || v.Tag != "avc1" && v.Tag != "hvc1" {
			return false
		}
	case "hevc", "h264":
		if v.Quality < 16 || v.Quality > 32 || v.Codec == "hevc" && v.Tag != "hvc1" || v.Codec == "h264" && v.Tag != "avc1" {
			return false
		}
	default:
		return false
	}
	return a.Codec == "copy" && a.Bitrate == 0 && a.Channels == 0 || a.Codec == "aac" && a.Channels == 2 && a.Bitrate >= 96000 && a.Bitrate <= 320000
}

func explicitPlan(x info, o *outputSpec) (result, []string) {
	m := describeMedia(x)
	fail := func(reason string) (result, []string) { return result{State: "Failed", Detail: reason}, nil }
	if o == nil {
		return result{State: "Inspected", Media: &m, Height: m.Height, Detail: fmt.Sprintf("%dp %s · %s", m.Height, m.Video, m.Audio)}, nil
	}
	if !o.valid() {
		return fail("Unsupported output")
	}
	if m.Width <= 0 || m.Height <= 0 || m.Duration <= 0 || m.Cover || m.Tracks != 1+lenIfAudio(m.Audio) || m.Transfer == "smpte2084" || m.Transfer == "arib-std-b67" || strings.Contains(m.PixelFormat, "10") || strings.Contains(m.PixelFormat, "12") {
		return fail("Source requires manual review")
	}
	v, a := o.Video, o.Audio
	args := []string{"-map", "0:v:0", "-map", "0:a:0?", "-tag:v", v.Tag}
	if v.Codec == "copy" {
		if !(m.Video == "hevc" && v.Tag == "hvc1" || m.Video == "h264" && v.Tag == "avc1") || m.PixelFormat != "yuv420p" && m.PixelFormat != "yuvj420p" {
			return fail("Incompatible video copy")
		}
		args = append(args, "-c:v", "copy")
	} else {
		encoder := "libx264"
		if v.Codec == "hevc" {
			encoder = "libx265"
		}
		args = append(args, "-c:v", encoder, "-preset", "fast", "-crf", strconv.Itoa(v.Quality), "-pix_fmt", "yuv420p")
		if v.Codec == "hevc" {
			args = append(args, "-x265-params", "pools=4:frame-threads=2")
		} else {
			args = append(args, "-threads", "4")
		}
	}
	if a.Codec == "copy" {
		if m.Audio != "" && (m.Audio != "aac" || m.AudioProfile != "LC" || m.Channels > 2) {
			return fail("Incompatible audio copy")
		}
		args = append(args, "-c:a", "copy")
	} else {
		if m.Audio == "" {
			return fail("Source has no audio")
		}
		args = append(args, "-c:a", "aac", "-profile:a", "aac_low", "-ac", "2", "-b:a", strconv.Itoa(a.Bitrate))
	}
	return result{State: "Eligible", Height: m.Height, Detail: fmt.Sprintf("%dp %s → %s · audio %s", m.Height, m.Video, v.Codec, a.Codec)}, args
}
func lenIfAudio(codec string) int {
	if codec != "" {
		return 1
	}
	return 0
}
func (o *outputSpec) matches(src, dst info) bool {
	if o == nil {
		return true
	}
	v, a := dst.tracks()
	sv, sa := src.tracks()
	codec := o.Video.Codec
	if codec == "copy" {
		codec = sv.Codec
	}
	return v.Codec == codec && v.Tag == o.Video.Tag && (sa.Codec == "" && a.Codec == "" || a.Codec == "aac" && a.Profile == "LC" && (o.Audio.Codec == "copy" && a.Channels == sa.Channels || o.Audio.Codec == "aac" && a.Channels == 2))
}
