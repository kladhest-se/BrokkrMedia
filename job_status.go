package main

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

// Return the newest attempt for the authenticated client, without source paths.
func (w *Worker) jobStatus(out http.ResponseWriter, r *http.Request, app string) {
	if r.Method != "GET" {
		out.Header().Set("Allow", "GET")
		http.Error(out, "Use GET", 405)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/jobs/")
	if _, err := hex.DecodeString(id); err != nil || len(id) != 64 {
		http.NotFound(out, r)
		return
	}
	j, position := w.ui.lookupJob(app, id)
	if j.ID == "" {
		http.NotFound(out, r)
		return
	}
	out.Header().Set("Content-Type", "application/json")
	json.NewEncoder(out).Encode(result{JobID: id, State: j.State, Percent: j.Percent, Position: position, Detail: j.Detail, Size: j.Output})
}

func (d *dashboard) lookupJob(app, id string) (entry, int) {
	d.Lock()
	defer d.Unlock()
	if j := d.Running[id]; j != nil && j.Client == app {
		return *j, 0
	}
	position := 0
	for _, j := range d.Queue {
		if j.State != "Cancelled" {
			position++
		}
		if j.ID == id && j.Client == app {
			if j.State == "Cancelled" {
				return j, 0
			}
			return j, position
		}
	}
	for _, j := range d.History {
		if j.ID == id && j.Client == app {
			return j, 0
		}
	}
	if d.db != nil {
		var raw []byte
		var j entry
		err := d.db.QueryRow("SELECT data FROM jobs WHERE json_extract(CAST(data AS TEXT),'$.ID')=? AND json_extract(CAST(data AS TEXT),'$.Client')=? ORDER BY seq DESC LIMIT 1", id, app).Scan(&raw)
		if err == nil && json.Unmarshal(raw, &j) == nil {
			return j, 0
		}
	}
	return entry{}, 0
}
