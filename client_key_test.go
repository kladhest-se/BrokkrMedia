package main

import (
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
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
	w.ui.OpenAccess = false
	post("revealClient", "podarr", 401)
	w.ui.OpenAccess = true
	if post("revealClient", "podarr", 200) != key {
		t.Fatal("wrong revealed key")
	}
	if st, err := os.Stat("client-secrets.key"); err != nil || st.Mode().Perm()&0077 != 0 {
		t.Fatal("insecure key file")
	}
	saved := w.profile("podarr")
	saved.SealedSecret[0] ^= 1
	post("revealClient", "podarr", 409)
	saved.SealedSecret[0] ^= 1
	if post("rotateClient", "podarr", 200) == key || w.keys["podarr"] == sum {
		t.Fatal("rotation failed")
	}
	if post("revealClient", "podarr", 200) == key {
		t.Fatal("rotation retained old secret")
	}
	post("revokeClient", "podarr", 200)
	post("revealClient", "podarr", 409)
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
		p := clientProfile{Name: "Studio NAS", Access: level}
		if err := w.storeClient("podarr", p, hash); err != nil {
			t.Fatal(err)
		}
		restored := Worker{keys: map[string][32]byte{}}
		restored.loadClient("podarr")
		if restored.profile("podarr").Name != p.Name || restored.profile("podarr").Access != level || restored.keys["podarr"] != hash {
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

func TestGenericClientLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("BROKKR_STATE", dir)
	if err := os.WriteFile("server.der", []byte("cert"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{BaseDir: dir, Roots: map[string]map[string]string{"shared": {"films": "/srv/films"}, "library": {"private": "/srv/private"}}}
	if err := cfg.prepareStorage(); err != nil {
		t.Fatal(err)
	}
	w := &Worker{Config: cfg, keys: map[string][32]byte{}}
	w.ui.OpenAccess = true
	id := "client-" + strings.Repeat("a", 32)
	secret := strings.Repeat("d", 64)
	status := func(root string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "https://host/v1/status?root="+root, nil)
		r.Header.Set("X-Transcode-Client", id)
		r.Header.Set("Authorization", "Bearer "+secret)
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		if out.Code != want {
			t.Fatal(root, out.Code, out.Body.String())
		}
	}
	status("films", 401)
	start := time.Now()
	body := map[string]any{"Op": "createClient", "Name": "Third party", "ID": id, "Access": "convert", "Secret": secret}
	submit := func(code int) string {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "https://host/admin", strings.NewReader(string(b)))
		r.Header.Set("Origin", "https://host")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Brokkr", "1")
		out := httptest.NewRecorder()
		w.ServeHTTP(out, r)
		if out.Code != code {
			t.Fatal(out.Code, out.Body.String())
		}
		var reply struct{ Key string }
		json.Unmarshal(out.Body.Bytes(), &reply)
		return reply.Key
	}
	if submit(200) != id+".Y2VydA."+secret {
		t.Fatal("preview changed")
	}
	submit(409)
	w = &Worker{Config: cfg, keys: map[string][32]byte{}}
	w.ui.OpenAccess = true
	if err := w.loadGenericClients(); err != nil {
		t.Fatal(err)
	}
	p := w.profile(id)
	if p.Expires < start.AddDate(1, 0, 0).Unix() || p.Expires > time.Now().AddDate(1, 0, 0).Unix() {
		t.Fatal("expiry")
	}
	if _, err := os.Stat(w.outputFolder(id, p)); err != nil {
		t.Fatal(err)
	}
	status("films", 200)
	body["Op"] = "revealClient"
	if submit(200) != id+".Y2VydA."+secret {
		t.Fatal("key lost after restart")
	}
	status("private", 403)
	status("data", 200)
	body["Op"] = "editClient"
	body["Expires"] = start.Unix() - 1
	submit(400)
	p.Expires = start.Unix() - 1
	w.profiles[id] = p
	status("films", 401)
	body["Expires"] = 0
	submit(200)
	status("films", 200)
	body["Op"] = "revealClient"
	if submit(200) != id+".Y2VydA."+secret {
		t.Fatal("key changed on edit")
	}
	body["Op"] = "revokeClient"
	submit(200)
	status("films", 401)
}
