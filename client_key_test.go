package main

import (
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestClientKeys(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("BROKKR_STATE", dir)
	if err := os.WriteFile("server.der", []byte("cert"), 0600); err != nil {
		t.Fatal(err)
	}
	w := &Worker{keys: map[string][32]byte{}}
	w.Roots = map[string]map[string]string{"podarr": {"media": dir}}
	post := func(op, id string, code int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "https://host/admin", strings.NewReader(`{"Op":"`+op+`","ID":"`+id+`"}`))
		r.Header.Set("Origin", "https://host")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Brokkr", "1")
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		if out.Code != code {
			t.Fatal(out.Code, out.Body.String())
		}
		var reply struct{ Key string }
		if code == 200 {
			if err := json.Unmarshal(out.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
		}
		return reply.Key
	}
	post("createClient", "podarr", 401)
	w.ui.OpenAccess = true
	post("createClient", "other", 400)
	key := post("createClient", "podarr", 200)
	parts := strings.Split(key, ".")
	if len(parts) != 3 || parts[0] != "podarr" || parts[1] != "Y2VydA" || len(parts[2]) < 32 {
		t.Fatal("invalid pairing format")
	}
	sum := sha256.Sum256([]byte(parts[2]))
	stored, err := os.ReadFile(webKey("podarr"))
	if err != nil || strings.Contains(string(stored), parts[2]) || w.keys["podarr"] != sum {
		t.Fatal("digest mismatch")
	}
	post("createClient", "podarr", 409)
	if post("rotateClient", "podarr", 200) == key || w.keys["podarr"] == sum {
		t.Fatal("rotation failed")
	}
	post("revokeClient", "podarr", 200)
	if _, ok := w.keys["podarr"]; ok {
		t.Fatal("key still active")
	}
	if b, e := os.ReadFile(webKey("podarr")); e != nil || len(b) != 0 {
		t.Fatal("old key may return")
	}
}

func TestClientPrivileges(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BROKKR_STATE", dir)
	w := Worker{keys: map[string][32]byte{}}
	hash := sha256.Sum256([]byte("token"))
	if err := saveWebKey("podarr", hash[:]); err != nil {
		t.Fatal(err)
	}
	w.loadClient("podarr")
	if w.keys["podarr"] != hash || !w.profile("podarr").permits("convert") {
		t.Fatal("legacy key")
	}
	for _, level := range []string{"status", "scan", "convert"} {
		p := clientProfile{"Studio NAS", level}
		if err := w.storeClient("podarr", p, hash); err != nil {
			t.Fatal(err)
		}
		restored := Worker{keys: map[string][32]byte{}}
		restored.loadClient("podarr")
		if restored.profile("podarr") != p || restored.keys["podarr"] != hash {
			t.Fatal("profile not persisted")
		}
		for _, op := range []string{"", "scan", "convert"} {
			r := httptest.NewRequest("GET", "https://host/v1/status?op="+op, nil)
			r.Header.Set("X-Transcode-Client", "podarr")
			r.Header.Set("Authorization", "Bearer token")
			out := httptest.NewRecorder()
			restored.ServeHTTP(out, r)
			want := 200
			if op != "" && (level == "status" || op == "convert" && level == "scan") {
				want = 403
			}
			if out.Code != want {
				t.Fatal(level, op, out.Code)
			}
		}
	}
}
