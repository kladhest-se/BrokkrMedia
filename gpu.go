package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type accelerator struct {
	decode                  bool
	AMD                     bool
	ID, Label, Mode, Device string
	Available               bool
	sensor                  string
}

func readText(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimSpace(string(data))
}

func drmDevices(root string) []accelerator {
	paths, _ := filepath.Glob(filepath.Join(root, "renderD[0-9]*"))
	var devices []accelerator
	for _, path := range paths {
		node := filepath.Base(path)
		if _, err := strconv.Atoi(strings.TrimPrefix(node, "renderD")); err != nil {
			continue
		}
		base, err := filepath.EvalSymlinks(filepath.Join(path, "device"))
		if err != nil {
			continue
		}
		vendor := readText(filepath.Join(base, "vendor"))
		if vendor == "0x10de" {
			continue
		}
		brand := map[string]string{"0x1002": "AMD", "0x8086": "Intel"}[vendor]
		if brand == "" {
			brand = "DRM"
		}
		slot := filepath.Base(base)
		devices = append(devices, accelerator{AMD: vendor == "0x1002", ID: "drm:" + slot, Label: brand + " · " + slot + " · " + node, Mode: "vaapi", Device: "/dev/dri/" + node, sensor: filepath.Join(base, "gpu_busy_percent")})
	}
	return devices
}

func nvidiaSnapshot() (devices []accelerator, usage map[string]float64) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=uuid,name,pci.bus_id,utilization.gpu", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil, nil
	}
	return parseNvidia(string(output))
}

func parseNvidia(text string) ([]accelerator, map[string]float64) {
	reader := csv.NewReader(strings.NewReader(text))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = 4
	usage := map[string]float64{}
	var devices []accelerator
	for {
		row, err := reader.Read()
		if err != nil {
			break
		}
		if !strings.HasPrefix(row[0], "GPU-") {
			continue
		}
		card := accelerator{ID: row[0], Label: row[1] + " · " + row[2], Mode: "nvenc", Device: row[0]}
		devices = append(devices, card)
		if n, err := strconv.Atoi(row[3]); err == nil && n >= 0 && n <= 100 {
			usage[card.ID] = float64(n)
		}
	}
	return devices, usage
}

func (a accelerator) input() []string {
	if a.Mode == "nvenc" || a.Mode == "cpu" {
		return nil
	}
	if a.AMD {
		return []string{"-init_hw_device", "vaapi=vaapi:" + a.Device, "-filter_hw_device", "vaapi"}
	}
	return []string{"-vaapi_device", a.Device}
}
func (a accelerator) configure(cmd *exec.Cmd) {
	if a.Mode == "nvenc" {
		cmd.Env = append(os.Environ(), "CUDA_VISIBLE_DEVICES="+a.Device)
	}
}

// Match the validated 1080p and 2160p rates at the standard quality of 23.
// Preserve the ordering of custom quality and compact profiles.
func amdRate(height, quality int) int {
	rate := 30000
	switch {
	case height <= 720:
		rate = 9000
	case height <= 1080:
		rate = 20121
	case height <= 1440:
		rate = 25000
	}
	if quality == 0 {
		quality = 23
	}
	return rate * (35 - quality) / 12
}
func (a accelerator) video(codec string, height, quality int) []string {
	if a.AMD && a.Mode != "cpu" && codec == "hevc" {
		rate := amdRate(height, quality)
		kb := strconv.Itoa(rate) + "k"
		return []string{"-vf", "format=nv12,hwupload", "-c:v", "hevc_vaapi", "-b:v", kb, "-maxrate", kb, "-bufsize", strconv.Itoa(rate*2) + "k", "-bsf:v", "extract_extradata", "-sei:v", "-a53_cc", "-force_key_frames", "expr:gte(t,n_forced*1)"}
	}
	if a.Mode == "nvenc" {
		return []string{"-pix_fmt", "yuv420p", "-c:v", codec + "_nvenc", "-gpu", "0", "-rc", "constqp", "-qp", "23"}
	}
	return []string{"-vf", "format=nv12,hwupload", "-c:v", codec + "_vaapi", "-qp", "23"}
}

func (a accelerator) probe(ctx context.Context) bool {
	for _, codec := range []string{"h264", "hevc"} {
		args := append(a.input(), "-f", "lavfi", "-i", "color=size=640x480", "-frames:v", "1")
		args = append(args, a.video(codec, 480, 23)...)
		cmd := exec.CommandContext(ctx, mediaTool("ffmpeg"), append(args, "-f", "null", "-")...)
		a.configure(cmd)
		if cmd.Run() != nil {
			return false
		}
	}
	return true
}

func (w *Worker) discover() {
	nv, _ := nvidiaSnapshot()
	cards := append(drmDevices("/sys/class/drm"), nv...)
	w.cards = []accelerator{{Label: fmt.Sprintf("Server default · %s", w.Device), Mode: w.Encoder, Device: w.Device, Available: true}, {ID: "cpu", Mode: "cpu", Label: "CPU only", Available: true}}
	for _, card := range cards {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		card.Available = card.probe(ctx)
		cancel()
		if card.AMD && card.Device == w.Device && w.Encoder != "cpu" {
			w.cards[0].AMD = true
			w.cards[0].Label += " · AMD"
		}
		w.cards = append(w.cards, card)
	}
}

// Caller holds the dashboard lock. Keep each job on its original device.
func (w *Worker) selected() accelerator {
	for _, a := range w.cards {
		if a.ID == w.ui.Accelerator && a.Available {
			return a
		}
	}
	if w.ui.Accelerator != "" {
		return accelerator{Mode: "cpu", Label: "Selected GPU unavailable · CPU only"}
	}
	return accelerator{Mode: w.Encoder, Device: w.Device}
}
func (w *Worker) target() accelerator {
	w.ui.Lock()
	defer w.ui.Unlock()
	return w.selected()
}
