package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type clientProfile struct {
	SealedSecret []byte `json:",omitempty"`
	Name, Access string
	Expires      int64
	Generic      bool
	Grants       map[string]string
}
type clientRecord struct {
	clientProfile
	Hash []byte
}

func (p clientProfile) valid() bool {
	return strings.TrimSpace(p.Name) != "" && utf8.RuneCountInString(p.Name) <= 80 && (p.Access == "convert" || p.Access == "scan" || p.Access == "status")
}
func (p clientProfile) permits(op string) bool {
	return op == "" || op == "test" || p.Access == "convert" || (op == "scan" && p.Access == "scan")
}
func (w *Worker) profile(id string) clientProfile {
	if p, ok := w.profiles[id]; ok {
		return p
	}
	return clientProfile{Name: id, Access: "convert"}
}
func (w *Worker) loadClient(id string) {
	data, err := os.ReadFile(webKey(id))
	if os.IsNotExist(err) {
		data, err = os.ReadFile(id + ".hash")
	}
	if err != nil {
		return
	}
	// Existing web and CLI keys are raw SHA-256 digests.
	if len(data) == 32 {
		w.keys[id] = [32]byte(data)
		return
	}
	var record clientRecord
	if json.Unmarshal(data, &record) != nil || !record.valid() || len(record.Hash) != 32 {
		return
	}
	if w.profiles == nil {
		w.profiles = make(map[string]clientProfile)
	}
	w.profiles[id] = record.clientProfile
	w.keys[id] = [32]byte(record.Hash)
}

// Persist the key digest and permissions in one atomic replacement under the dashboard lock.
func (w *Worker) storeClient(id string, profile clientProfile, hash [32]byte) error {
	data, err := json.Marshal(clientRecord{profile, hash[:]})
	if err != nil {
		return err
	}
	if err = saveWebKey(id, data); err != nil {
		return err
	}
	if w.profiles == nil {
		w.profiles = make(map[string]clientProfile)
	}
	w.profiles[id] = profile
	w.keys[id] = hash
	return nil
}

// A dedicated input subtree keeps queue records and outputs out of the API.
func (w *Worker) mediaRoots(id string, p clientProfile) map[string]string {
	roots := map[string]string{}
	for alias, path := range w.Roots["shared"] {
		roots[alias] = path
	}
	// Keep pre-upgrade source mappings working without sharing private mounts.
	if !p.Generic {
		for alias, path := range w.Roots[id] {
			roots[alias] = path
		}
	} else {
		for alias, source := range p.Grants {
			if path := w.Roots[source][alias]; path != "" {
				roots[alias] = path
			}
		}
	}
	if w.BaseDir != "" {
		incoming := filepath.Join(w.BaseDir, "incoming")
		roots["data"] = incoming
		// Existing library clients send a folder alias and a path relative to it.
		entries, _ := os.ReadDir(incoming)
		for _, entry := range entries {
			alias := entry.Name()
			if entry.IsDir() && roots[alias] == "" && !strings.HasPrefix(alias, ".") {
				roots[alias] = filepath.Join(incoming, alias)
			}
		}
	}
	return roots
}
func (w *Worker) outputFolder(id string, p clientProfile) string {
	if p.Generic && w.BaseDir != "" {
		return filepath.Join(w.BaseDir, "finished", id)
	}
	return w.Finished[id]
}
func (w *Worker) prepareClientFolder(id string) error {
	if w.BaseDir == "" {
		return nil
	}
	root, err := os.OpenRoot(w.BaseDir)
	if err != nil {
		return err
	}
	defer root.Close()
	path := filepath.Join("finished", id)
	if err := root.Mkdir(path, 0770); err != nil && !os.IsExist(err) {
		return err
	}
	st, err := root.Lstat(path)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("invalid finished folder")
	}
	return nil
}

var generatedID = regexp.MustCompile("^client-[a-f0-9]{32}$")
var generatedSecret = regexp.MustCompile("^[a-f0-9]{64}$")

func (w *Worker) loadGenericClients() error {
	dir := os.Getenv("BROKKR_STATE")
	if dir == "" {
		dir = "."
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "web-") || !strings.HasSuffix(name, ".hash") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(name, "web-"), ".hash")
		if !generatedID.MatchString(id) {
			continue
		}
		w.loadClient(id)
		if w.profile(id).Generic {
			if err := w.prepareClientFolder(id); err != nil {
				return err
			}
		}
	}
	return nil
}
func (p clientProfile) expired(now time.Time) bool { return p.Expires != 0 && now.Unix() >= p.Expires }
