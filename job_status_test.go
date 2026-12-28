package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJobAPI(t *testing.T) {
	w := new(Worker)
	w.keys = map[string][32]byte{"playarr": sha256.Sum256([]byte("one")), "podarr": sha256.Sum256([]byte("two"))}
	w.Roots = map[string]map[string]string{"playarr": {"tv": t.TempDir()}}
	w.ui.queueFile = filepath.Join(t.TempDir(), "waiting.json")
	w.ui.Paused = true
	payload := `{"Op":"convert","Root":"tv","Path":"video.mkv"}`
	r := httptest.NewRequest("POST", "/v1/job", strings.NewReader(payload))
	r.Header.Set("X-Transcode-Client", "playarr")
	r.Header.Set("Authorization", "Bearer one")
	out := httptest.NewRecorder()
	w.ServeHTTP(out, r)
	var x result
	if json.Unmarshal(out.Body.Bytes(), &x) != nil || len(x.JobID) != 64 || x.Position != 1 {
		t.Fatal(out.Body.String())
	}
	if b, e := os.ReadFile(w.ui.queueFile); e != nil || !strings.Contains(string(b), x.JobID) {
		t.Fatal("missing queue record")
	}
	check := func(app, key string, code int, state string, percent int) {
		r := httptest.NewRequest("GET", "/v1/jobs/"+x.JobID, nil)
		r.Header.Set("X-Transcode-Client", app)
		r.Header.Set("Authorization", "Bearer "+key)
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		var status result
		if out.Code != code || code == 200 && (json.Unmarshal(out.Body.Bytes(), &status) != nil || status.State != state || status.Percent != percent) {
			t.Fatal(out.Code, out.Body.String())
		}
	}
	check("podarr", "two", 404, "", 0)
	check("playarr", "bad", 401, "", 0)
	check("playarr", "one", 200, "Waiting", 0)
	w.ui.Paused = false
	var q request
	json.Unmarshal([]byte(payload), &q)
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	j, _ := w.ui.begin("playarr", q, cancel, true)
	w.ui.progress(j, result{State: "Encoding", Percent: 43})
	check("playarr", "one", 200, "Encoding", 43)
	w.ui.progress(j, result{State: "Ready"})
	w.ui.finish(j, false)
	check("playarr", "one", 200, "Sent", 100)
}
