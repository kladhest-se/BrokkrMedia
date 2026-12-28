package main

import (
	"encoding/json"
	"os"
	"strings"
	"unicode/utf8"
)

type clientProfile struct{ Name, Access string }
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
	return clientProfile{id, "convert"}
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
