package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type event struct {
	At                                    int64
	Level, Client, Name, IP, Message, Job string
}

type eventLog struct {
	sync.Mutex
	recent   []event
	path     string
	versions map[string]string
	last     map[string]int64
}

// Only use authenticated profile data and server-defined messages. Never log
// request headers, paths, probe values, or raw errors.
func peer(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func (l *eventLog) connected(id string) bool {
	l.Lock()
	defer l.Unlock()
	if l.last == nil {
		l.last = make(map[string]int64)
	}
	now := time.Now().Unix()
	prior := l.last[id]
	l.last[id] = now
	return now-prior >= 300
}

func (l *eventLog) snapshot(include bool) (map[string]int64, []event) {
	l.Lock()
	defer l.Unlock()
	last := make(map[string]int64, len(l.last))
	for k, v := range l.last {
		last[k] = v
	}
	var rows []event
	if include {
		rows = make([]event, len(l.recent))
		for i, e := range l.recent {
			rows[len(rows)-1-i] = e
		}
	}
	return last, rows
}

func (l *eventLog) record(e event) {
	e.At = time.Now().Unix()
	l.Lock()
	if len(l.recent) == 250 {
		l.recent = l.recent[1:]
	}
	l.recent = append(l.recent, e)
	if l.path != "" {
		if data, err := json.Marshal(l.recent); err == nil {
			save(l.path, data)
		}
	}
	l.Unlock()
	log.Printf("%s %s client=%q id=%q ip=%s job=%s", e.Level, e.Message, e.Name, e.Client, e.IP, e.Job)
}

type jobEvents struct {
	log  *eventLog
	base event
}

func (j *jobEvents) write(level, message string) {
	if j == nil {
		return
	}
	e := j.base
	e.Level, e.Message = level, message
	j.log.record(e)
}
func amdDescription(args []string) string {
	for i, v := range args {
		if v == "-b:v" && i+1 < len(args) {
			return "AMD VAAPI HEVC · " + args[i+1] + "bit/s · 1s keyframes"
		}
	}
	return ""
}
func (j *jobEvents) encoding(args []string) {
	if desc := amdDescription(args); desc != "" {
		j.write("INFO", "Transcoding started encoder=hevc_vaapi · "+desc)
		return
	}
	for i, arg := range args {
		if arg == "-c:v" && i+1 < len(args) {
			j.write("INFO", fmt.Sprintf("Transcoding started encoder=%s", args[i+1]))
			return
		}
	}
	j.write("INFO", "Transcoding started")
}

func (l *eventLog) load(dir string) {
	l.path = filepath.Join(dir, "recent-events.json")
	data, _ := os.ReadFile(l.path)
	if json.Unmarshal(data, &l.recent) != nil {
		l.recent = nil
	}
	if len(l.recent) > 250 {
		l.recent = l.recent[len(l.recent)-250:]
	}
}
func (l *eventLog) setVersion(id, v string) {
	if len(v) > 32 || v == "" {
		return
	}
	l.Lock()
	defer l.Unlock()
	if l.versions == nil {
		l.versions = make(map[string]string)
	}
	l.versions[id] = v
}
func (l *eventLog) version(id string) string {
	l.Lock()
	defer l.Unlock()
	return l.versions[id]
}
func (q request) displayName() string {
	if b, err := base64.RawURLEncoding.DecodeString(q.title); err == nil && len(b) > 0 && len(b) <= 1024 && utf8.Valid(b) && !strings.ContainsAny(string(b), "\x00\r\n") {
		return string(b)
	}
	return filepath.Base(q.Path)
}
func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, kv := range info.Settings {
			if kv.Key == "vcs.revision" && len(kv.Value) >= 8 {
				return kv.Value[:8]
			}
		}
	}
	return "local build"
}
