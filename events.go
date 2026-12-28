package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

type event struct {
	At                                    int64
	Level, Client, Name, IP, Message, Job string
}

type eventLog struct {
	sync.Mutex
	recent []event
	last   map[string]int64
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
func (j *jobEvents) encoding(args []string) {
	for i, arg := range args {
		if arg == "-c:v" && i+1 < len(args) {
			j.write("INFO", fmt.Sprintf("Transcoding started encoder=%s", args[i+1]))
			return
		}
	}
	j.write("INFO", "Transcoding started")
}
