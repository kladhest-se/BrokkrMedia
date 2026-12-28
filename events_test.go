package main

import (
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectionEvents(t *testing.T) {
	dir := t.TempDir()
	const probe = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if err := os.WriteFile(filepath.Join(dir, ".probe-"+probe), []byte(probe), 0600); err != nil {
		t.Fatal(err)
	}
	w := Worker{Config: Config{Finished: map[string]string{"podarr": dir}}, keys: map[string][32]byte{"podarr": sha256.Sum256([]byte("private-token"))}}
	call := func(id, key string) {
		r := httptest.NewRequest("POST", "/v1/job", strings.NewReader(`{"Op":"test","Shared":true,"Probe":"`+probe+`"}`))
		r.Header.Set("X-Transcode-Client", id)
		r.Header.Set("Authorization", "Bearer "+key)
		w.ServeHTTP(httptest.NewRecorder(), r)
	}
	call("unknown-header", "bad-token")
	last, rows := w.events.snapshot(false)
	if len(last) != 0 || rows != nil {
		t.Fatal("unexpected activity")
	}
	call("podarr", "private-token")
	last, rows = w.events.snapshot(true)
	if last["podarr"] == 0 || len(rows) != 4 || rows[0].Message != "Connection test successful" || rows[1].Message != "Shared storage verified" || rows[3].Level != "WARN" {
		t.Fatal(rows)
	}
	data, _ := json.Marshal(rows)
	for _, secret := range []string{"private-token", "bad-token", "unknown-header", probe, dir} {
		if strings.Contains(string(data), secret) {
			t.Fatal("sensitive value in event")
		}
	}
}
