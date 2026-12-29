package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"

	"strings"
	"testing"
	"time"
)

func TestDashboard(t *testing.T) {
	w := new(Worker)
	d := &w.ui
	dir := t.TempDir()
	if err := d.loadPassword(dir); err != nil {
		t.Fatal(err)
	}
	d.sessions = make(map[string]time.Time)
	sum := sha256.Sum256([]byte("private"))
	d.password = sum[:]
	if err := d.openState(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer d.db.Close()
	post := func(op, origin string, c *http.Cookie, code int) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://host/admin", strings.NewReader(op))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Brokkr", "1")
		if c != nil {
			r.AddCookie(c)
		}
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		if out.Code != code {
			t.Fatal(out.Code, out.Body.String())
		}
		return out
	}
	origin := "https://host"
	post(`{"Op":"status"}`, origin, nil, 401)
	post(`{"Op":"login","Username":"admin","Password":"other"}`, origin, nil, 401)
	post(`{"Op":"login","Password":"private"}`, origin, nil, 401)
	c := post(`{"Op":"login","Username":"admin","Password":"private"}`, origin, nil, 200).Result().Cookies()[0]
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("session cookie")
	}
	post(`{"Op":"pause"}`, "https://other", c, 403)
	post(`{"Op":"pause"}`, origin, c, 200)
	q := request{Path: "file.mkv", Op: "convert"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if j, x := d.begin("alpha", q, cancel, true); j != nil || x.State != "Waiting" {
		t.Fatal(x)
	}
	d.begin("beta", q, cancel, true)
	id := d.Queue[1].ID
	post(`{"Op":"first","ID":"`+id+`"}`, origin, c, 200)
	post(`{"Op":"resume"}`, origin, c, 200)
	j, _ := d.begin("beta", q, cancel, true)
	if j == nil {
		t.Fatal("priority")
	}
	post(`{"Op":"cancel","ID":"`+id+`"}`, origin, c, 200)
	if ctx.Err() == nil {
		t.Fatal("cancel")
	}
	d.finish(j, true)
	w.cards = []accelerator{{ID: "cpu", Mode: "cpu", Available: true}, {ID: "disabled"}}
	post(`{"Op":"accelerator","ID":"disabled"}`, origin, c, 400)
	post(`{"Op":"accelerator","ID":"/tmp/unknown"}`, origin, c, 400)
	post(`{"Op":"accelerator","ID":"cpu"}`, origin, c, 200)
	post(`{"Op":"accelerator","ID":"cpu","CPUPreset":"unknown"}`, origin, c, 400)
	post(`{"Op":"accelerator","ID":"cpu","CPUPreset":"superfast"}`, origin, c, 200)
	if _, preset := w.encodingSettings(); preset != "superfast" {
		t.Fatal(preset)
	}
	if w.target().Mode != "cpu" {
		t.Fatal("encoder selection")
	}
	post(`{"Op":"parallel","Parallel":9}`, origin, c, 400)
	post(`{"Op":"parallel","Parallel":2}`, origin, c, 200)
	post(`{"Op":"disableLogin"}`, origin, nil, 401)
	post(`{"Op":"disableLogin"}`, origin, c, 200)
	post(`{"Op":"status"}`, origin, nil, 200)
	post(`{"Op":"register"}`, origin, nil, 403)
	post(`{"Op":"pause"}`, "https://other", nil, 403)
	out := httptest.NewRecorder()
	w.ServeHTTP(out, httptest.NewRequest("POST", "https://host/v1/job", nil))
	if out.Code != 401 {
		t.Fatal("client authentication disabled")
	}
	post(`{"Op":"enableLogin"}`, origin, nil, 204)
	post(`{"Op":"status"}`, origin, c, 401)
	c = post(`{"Op":"login","Username":"admin","Password":"private"}`, origin, nil, 200).Result().Cookies()[0]
	post(`{"Op":"changePassword","Password":"other","NewPassword":"example password"}`, origin, c, 403)
	post(`{"Op":"changePassword","Password":"private","NewPassword":"short"}`, origin, c, 400)
	other := post(`{"Op":"login","Username":"admin","Password":"private"}`, origin, nil, 200).Result().Cookies()[0]
	fresh := post(`{"Op":"changePassword","Password":"private","NewPassword":"example password"}`, origin, c, 200).Result().Cookies()[0]
	post(`{"Op":"status"}`, origin, fresh, 200)
	post(`{"Op":"status"}`, origin, other, 401)
	post(`{"Op":"status"}`, origin, c, 401)
	post(`{"Op":"login","Username":"admin","Password":"private"}`, origin, nil, 401)
	d.password = sum[:]
	if err := d.loadPassword(dir); err != nil {
		t.Fatal(err)
	}
	c = post(`{"Op":"login","Username":"admin","Password":"example password"}`, origin, nil, 200).Result().Cookies()[0]
	post(`{"Op":"logout"}`, origin, c, 204)
	post(`{"Op":"status"}`, origin, c, 401)
}

func TestNewWorkerEncodingDefaults(t *testing.T) {
	t.Setenv("BROKKR_STATE", "")
	for _, mode := range []string{"", "cpu", "vaapi", "auto"} {
		w := Worker{Config: Config{Encoder: mode}}
		w.loadDashboard()
		device, preset := w.encodingSettings()
		want := mode
		if want == "" {
			want = "cpu"
		}
		if device.Mode != want || preset != "veryfast" {
			t.Fatalf("config %q got %q with %q", mode, device.Mode, preset)
		}
	}
}
