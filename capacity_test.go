package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestCapacityAndAdmission(t *testing.T) {
	w := new(Worker)
	w.keys = map[string][32]byte{"app": sha256.Sum256([]byte("secret"))}
	w.ui.OpenAccess = true
	w.ui.Parallel = 2
	get := func(key string) capacity {
		r := httptest.NewRequest("GET", "/v1/status", nil)
		r.Header.Set("X-Transcode-Client", "app")
		r.Header.Set("Authorization", "Bearer "+key)
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		var c capacity
		if key != "secret" {
			if out.Code != 401 {
				t.Fatal(out.Code)
			}
		} else if json.Unmarshal(out.Body.Bytes(), &c) != nil {
			t.Fatal(out.Body.String())
		}
		return c
	}
	get("bad")
	if get("secret").FreeSlots != 2 {
		t.Fatal("capacity")
	}
	w.ui.Paused = true
	if !get("secret").Busy {
		t.Fatal("paused")
	}
	if j, x := w.ui.begin("app", request{noQueue: true}, nil, true); j != nil || x.State != "Waiting" || len(w.ui.Queue) != 0 {
		t.Fatal(j, x)
	}
	w.ui.Paused = false
	w.ui.begin("app", request{Path: "private"}, context.CancelFunc(func() {}), true)
	if get("secret").FreeSlots != 1 {
		t.Fatal("slot count")
	}
}
func TestDevices(t *testing.T) {
	cards, use := parseNvidia("GPU-a, NVIDIA A, 001, 54\nGPU-b, NVIDIA B, 002, N/A\n")
	if len(cards) != 2 || len(use) != 1 || use["GPU-a"] != 54 {
		t.Fatal(cards, use)
	}
	a := cards[1]
	cmd := exec.Command("ffmpeg")
	a.configure(cmd)
	if !strings.Contains(strings.Join(cmd.Env, " "), "CUDA_VISIBLE_DEVICES=GPU-b") || len(a.input()) != 0 {
		t.Fatal("device selection")
	}
	for _, codec := range []string{"libx264", "libx265"} {
		args := a.hardware([]string{"-c:v", codec, "-c:a", "copy"})
		if !strings.Contains(strings.Join(args, " "), "_nvenc -gpu 0") {
			t.Fatal(args)
		}
	}
}
