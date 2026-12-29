package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"

	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed dashboard.html
var page []byte

//go:embed dashboard.js
var script []byte

//go:embed dashboard.css
var style []byte

type entry struct {
	Verification                          *encodeStats `json:",omitempty"`
	Encoding                              *encodeStats `json:",omitempty"`
	ID, Client, File, Op, State, Detail   string
	Percent                               int
	Seen, Started, Finished, Size, Output int64
}
type ledger struct {
	VerifyMode string
	Limits     limits
	Benchmarks []benchmarkRecord
	// Job keys include the authenticated client. Keep a one-shot reply across restarts.
	CancelReplies  map[string]int64 `json:",omitempty"`
	Permissions    permissions
	YouTubeDelay   *int
	Accelerator    string
	CPUPreset      string
	OpenAccess     bool
	Paused         bool
	From, Until    int
	Active         *entry `json:",omitempty"` // Legacy JSON import
	Running        map[string]*entry
	Parallel       int
	Queue, History []entry
}
type dashboard struct {
	live        bucket
	scanWaiters map[string]chan struct{}
	youtubeLast time.Time
	queueFile   string
	sync.Mutex
	ledger
	password     []byte
	passwordPath string
	sessions     map[string]time.Time
	stops        map[string]context.CancelFunc
	db           *sql.DB
	stats        totals
	pending      []entry
	lastError    string
	encoderInfo  string
	Bench        benchmark
	cancelBench  context.CancelFunc
}

func (w *Worker) loadDashboard() {
	d := &w.ui
	if w.BaseDir != "" {
		d.queueFile = filepath.Join(w.BaseDir, "queue", "waiting.json")
	}
	// Seed new workers before loading any saved device and preset.
	if w.Encoder == "" || w.Encoder == "cpu" {
		d.Accelerator = "cpu"
		if w.Encoder == "" {
			for _, card := range w.cards {
				if card.AMD && card.ID != "" && card.Available && card.Device == w.Device {
					d.Accelerator = card.ID
					break
				}
			}
		}
	}
	d.CPUPreset = "veryfast"
	d.Parallel = 1
	d.From, d.Until = w.From, w.Until
	d.sessions = make(map[string]time.Time)
	d.password, _ = os.ReadFile("admin.digest")
	if dir := os.Getenv("BROKKR_STATE"); dir != "" {
		check(d.loadPassword(dir))
		check(d.openState(dir))
		w.events.load(dir)
		if d.Active != nil {
			d.Active.State = "Interrupted"
			d.record(*d.Active)
			d.Active = nil
		}
		for _, job := range d.Running {
			job.State = "Interrupted"
			d.record(*job)
		}
		clear(d.Running)
	}
	d.persist()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	d.encoderInfo = w.capabilities(ctx, nil)
}
func (d *dashboard) persist() {
	d.wakeScans()
	e := d.saveState()
	if e == nil && d.queueFile != "" {
		waiting := append([]entry{}, d.Queue...)
		raw, _ := json.Marshal(waiting)
		e = save(d.queueFile, raw)
	}
	d.lastError = ""
	if e != nil {
		d.lastError = "Unable to save dashboard state. Check storage permissions."
	}
}
func (d *dashboard) record(j entry) {
	j.Finished = time.Now().Unix()
	if d.db != nil {
		d.pending = append(d.pending, j)
	}
	d.stats.Jobs++
	switch j.State {
	case "Sent":
		d.stats.Sent++
		d.stats.Output += j.Output
	case "Failed":
		d.stats.Failed++
	}
	d.History = append([]entry{j}, d.History...)
	if len(d.History) > 100 {
		d.History = d.History[:100]
	}
}
func (d *dashboard) prune() {
	now := time.Now().Unix()
	for id, until := range d.CancelReplies {
		if until <= now {
			delete(d.CancelReplies, id)
		}
	}
	keep := d.Queue[:0]
	for _, j := range d.Queue {
		if now-j.Seen > 90 {
			j.State = "Expired"
			j.Detail = "Client stopped retrying"
			d.record(j)
		} else {
			keep = append(keep, j)
		}
	}
	if len(keep) != len(d.Queue) {
		d.Queue = keep
		d.persist()
	}
}

func jobKey(app string, q request) string {
	raw, _ := json.Marshal([]any{app, q})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// A waiting client retries /v1/job to collect its stream. Never run orphaned work.
func (d *dashboard) begin(app string, q request, stop context.CancelFunc, allowed bool) (*entry, result) {
	d.Lock()
	defer d.Unlock()
	if q.noQueue && d.scanWaiters[jobKey(app, q)] != nil {
		return nil, result{State: "Waiting", Detail: "Already queued"}
	}
	return d.beginLocked(app, q, stop, allowed)
}
func (d *dashboard) beginLocked(app string, q request, stop context.CancelFunc, allowed bool) (*entry, result) {
	d.prune()
	now := time.Now().Unix()
	key := jobKey(app, q)
	if d.CancelReplies[key] > now {
		delete(d.CancelReplies, key)
		d.persist()
		return nil, result{State: "Cancelled", Detail: "Removed from queue by administrator"}
	}
	if d.Running[key] != nil {
		return nil, result{State: "Waiting", Detail: "Already running"}
	}
	i := 0
	for i < len(d.Queue) && d.Queue[i].ID != key {
		i++
	}
	newRequest := i == len(d.Queue)
	if newRequest {
		if len(d.Queue) >= 256 {
			return nil, result{State: "Waiting", Detail: "Queue full"}
		}
		d.Queue = append(d.Queue, entry{ID: key, Client: app, File: q.displayName(), Op: q.Op, Size: q.Size, State: "Waiting"})
	}
	j := d.Queue[i]
	j.Seen = now
	if j.State == "Cancelled" {
		d.Queue = append(d.Queue[:i], d.Queue[i+1:]...)
		d.record(j)
		d.persist()
		return nil, result{State: "Cancelled", Detail: "Cancelled by administrator"}
	}
	reason := ""
	switch {
	case d.Limits.Maintenance || draining():
		reason = "Maintenance"
	case d.atLimit(app):
		reason = "Client concurrency limit"
	case d.Paused:
		reason = "Paused by administrator"
	case !allowed:
		reason = "Outside conversion hours"
	case d.Bench.Running:
		reason = "Benchmark running"
	case len(d.Running) >= max(1, d.Parallel):
		reason = "Worker busy"
	default:
		for _, prior := range d.Queue[:i] {
			if !d.atLimit(prior.Client) && prior.State != "Cancelled" && prior.Detail != "Outside conversion hours" && now-prior.Seen < 25 {
				reason = "Queued"
				break
			}
		}
	}
	j.Detail = reason
	if reason != "" {
		if q.noQueue && newRequest {
			d.Queue = d.Queue[:i]
			return nil, result{State: "Waiting", Detail: reason}
		}
		d.Queue[i] = j
		d.persist()
		return nil, result{State: "Waiting", Detail: reason}
	}
	d.Queue = append(d.Queue[:i], d.Queue[i+1:]...)
	j.Started = now
	j.State = "Checking"
	if d.Running == nil {
		d.Running = make(map[string]*entry)
	}
	if d.stops == nil {
		d.stops = make(map[string]context.CancelFunc)
	}
	d.Running[key] = &j
	d.stops[key] = stop
	d.persist()
	return &j, result{}
}
func (d *dashboard) progress(j *entry, x result) {
	d.Lock()
	defer d.Unlock()
	if j.State == "Cancelling" {
		return
	}
	j.State = x.State
	if x.State == "Encoding" {
		j.Verification = x.Progress
		if x.metrics != nil {
			j.Verification = nil
		}
	}
	if x.metrics != nil {
		j.Encoding = x.metrics
	}
	if x.Detail != "" || x.State != "Encoding" {
		j.Detail = x.Detail
	}
	j.Percent = x.Percent
	if x.State == "Ready" {
		j.State = "Sending"
		j.Output = x.Size
		j.Percent = 100
	}
}
func (d *dashboard) finish(j *entry, interrupted bool) {
	d.Lock()
	defer d.Unlock()
	switch {
	case j.State == "Cancelling":
		j.State = "Cancelled"
	case interrupted:
		j.State = "Interrupted"
	case j.State == "Sending":
		j.State = "Sent"
	}
	d.record(*j)
	delete(d.Running, j.ID)
	delete(d.stops, j.ID)
	d.persist()
}

const cookieName = "__Host-brokkr"

// Remove waiting jobs immediately. A connected scan wakes on its own
// channel. Other clients receive the cancellation on their next submission.
func (d *dashboard) removeWaiting(j entry) {
	j.State = "Cancelled"
	j.Detail = "Removed from queue by administrator"
	d.record(j)
	if d.CancelReplies == nil {
		d.CancelReplies = make(map[string]int64)
	}
	d.CancelReplies[j.ID] = time.Now().Add(24 * time.Hour).Unix()
	if ch := d.scanWaiters[j.ID]; ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (d *dashboard) action(op, id string, from, until int) error {
	switch op {
	case "clearWaiting":
		for _, j := range d.Queue {
			d.removeWaiting(j)
		}
		d.Queue = nil
	case "pause", "resume":
		d.Paused = op == "pause"
	case "schedule":
		if from < 0 || until < 0 || from > 23 || until > 23 {
			return errors.New("Invalid hours")
		}
		d.From, d.Until = from, until
	case "cancel", "first":
		if j := d.Running[id]; op == "cancel" && j != nil && d.stops[id] != nil && (j.State == "Checking" || j.State == "Encoding") {
			j.State = "Cancelling"
			d.stops[id]()
			return nil
		}
		for i, j := range d.Queue {
			if j.ID != id || j.State == "Cancelled" {
				continue
			}
			if op == "cancel" {
				d.removeWaiting(j)
				d.Queue = append(d.Queue[:i], d.Queue[i+1:]...)
			} else {
				copy(d.Queue[1:i+1], d.Queue[:i])
				d.Queue[0] = j
			}
			return nil
		}
		return errors.New("Job no longer available")
	default:
		return errors.New("Unknown action")
	}
	return nil
}
func (w *Worker) web(out http.ResponseWriter, r *http.Request) {
	h := out.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if r.TLS == nil {
		http.Error(out, "HTTPS required", 403)
		return
	}
	if r.Method == "GET" {
		switch r.URL.Path {
		case "/":
			h.Set("Content-Type", "text/html; charset=utf-8")
			out.Write(page)
			return
		case "/dashboard.css":
			h.Set("Content-Type", "text/css")
			out.Write(style)
			return
		case "/dashboard.js":
			h.Set("Content-Type", "text/javascript")
			out.Write(script)
			return
		}
	}
	if r.URL.Path != "/admin" {
		http.NotFound(out, r)
		return
	}
	if r.Method != "POST" || r.Header.Get("Origin") != "https://"+r.Host || r.Header.Get("X-Brokkr") != "1" || r.Header.Get("Content-Type") != "application/json" {
		http.Error(out, "Forbidden", 403)
		return
	}
	var input struct {
		Permissions                                                                                       permissions
		Expires                                                                                           *int64
		Secret                                                                                            string
		IncludeLogs                                                                                       bool
		Limits                                                                                            limits
		VerifyMode                                                                                        string
		CPUPreset                                                                                         string
		Op, ID, Name, Access, Username, Password, NewPassword, Digest, Root, Path, Filter, Search, Period string
		YouTube                                                                                           bool
		YouTubeDelay                                                                                      int
		From, Until, Offset, Parallel                                                                     int
	}
	if json.NewDecoder(http.MaxBytesReader(out, r.Body, 65536)).Decode(&input) != nil {
		http.Error(out, "Invalid request", 400)
		return
	}
	d := &w.ui
	d.Lock()
	defer d.Unlock()
	now := time.Now()
	for s, expiry := range d.sessions {
		if !expiry.After(now) {
			delete(d.sessions, s)
		}
	}
	key := ""
	if c, e := r.Cookie(cookieName); e == nil {
		key = c.Value
	}
	set := func(value string, age int) {
		http.SetCookie(out, &http.Cookie{Name: cookieName, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
	}
	if input.Op == "login" && !d.OpenAccess {

		if input.Username != "admin" || !d.accepts(input.Password) {
			http.Error(out, "Sign-in failed", 401)
			return
		}
		delete(d.sessions, key)
		if len(d.sessions) >= 64 {
			http.Error(out, "Session limit reached", 429)
			return
		}
		key = rand.Text() + rand.Text()
		d.sessions[key] = now.Add(8 * time.Hour)
		set(key, 28800)
	}
	if _, ok := d.sessions[key]; !ok && !d.OpenAccess {
		http.Error(out, "Sign in", 401)
		return
	}
	if input.Op == "updateStatus" || input.Op == "checkUpdate" || input.Op == "installUpdate" {
		d.Unlock()
		defer d.Lock()
		updateAPI(out, r, input.Op, input.Name, input.ID)
		return
	}
	if input.Op == "browseStorage" {
		base := w.storageRoot()
		// Slow network mounts must not block worker progress or dashboard polling.
		d.Unlock()
		defer d.Lock()
		browseStorage(out, base, input.Path)
		return
	}
	if input.Op == "logout" {
		delete(d.sessions, key)
		set("", -1)
		out.WriteHeader(204)
		return
	}
	d.prune()
	if input.Op == "register" {
		http.Error(out, "Create a client API key in Clients instead.", 403)
		return
	}
	if input.Op == "revealClient" || input.Op == "editClient" || input.Op == "createClient" || input.Op == "rotateClient" || input.Op == "revokeClient" {
		id := input.ID
		generic := generatedID.MatchString(id) && w.Roots[id] == nil
		if !validClient(id) || (!generic && len(w.Roots[id]) == 0) {
			http.Error(out, "Configure this client’s media folders first", 400)
			return
		}
		_, exists := w.keys[id]
		if exists == (input.Op == "createClient") {
			http.Error(out, "Client status changed. Refresh Clients and try again.", 409)
			return
		}
		if input.Op == "revealClient" {
			key, err := w.revealClientKey(id)
			if err != nil {
				http.Error(out, "Cannot reveal this key. Check the local key backup or rotate the client key.", 409)
				return
			}
			h.Set("Content-Type", "application/json")
			json.NewEncoder(out).Encode(map[string]string{"Key": key})
			return
		}
		if input.Op == "revokeClient" {
			// An empty override prevents fallback to a previous CLI credential on restart.
			if saveWebKey(id, nil) != nil {
				http.Error(out, "Cannot revoke key", 500)
				return
			}
			delete(w.keys, id)
			delete(w.profiles, id)
			h.Set("Content-Type", "application/json")
			json.NewEncoder(out).Encode(map[string]bool{"Revoked": true})
			return
		}
		profile := w.profile(id)
		if input.Op == "createClient" {
			profile.Generic = generic
			profile.Expires = now.AddDate(1, 0, 0).Unix()
		}
		if input.Op == "editClient" || input.Op == "createClient" {
			if generic || input.Op == "editClient" || input.Name != "" || input.Access != "" {
				profile.Name = strings.TrimSpace(input.Name)
				profile.Access = input.Access
			}
			if input.Expires != nil {
				profile.Expires = *input.Expires
			}
			if !profile.valid() || profile.expired(now) || profile.Expires > 253402300799 {
				http.Error(out, "Choose a name, privileges and a future expiration.", 400)
				return
			}

		}
		if generic && input.Op == "createClient" {
			if !generatedSecret.MatchString(input.Secret) {
				http.Error(out, "Generate a new API key.", 400)
				return
			}
			if _, err := os.Stat(webKey(id)); !os.IsNotExist(err) {
				http.Error(out, "Client ID already used.", 409)
				return
			}
			if w.prepareClientFolder(id) != nil {
				http.Error(out, "Cannot create finished folder", 500)
				return
			}
			if err := d.Permissions.folders(w.BaseDir, []string{id}); err != nil {
				http.Error(out, err.Error(), 500)
				return
			}
		}
		if input.Op == "rotateClient" && profile.expired(now) {
			profile.Expires = now.AddDate(1, 0, 0).Unix()
		}
		if input.Op == "editClient" {
			if w.storeClient(id, profile, w.keys[id]) != nil {
				http.Error(out, "Cannot save client", 500)
				return
			}
			h.Set("Content-Type", "application/json")
			json.NewEncoder(out).Encode(map[string]bool{"Saved": true})
			return
		}
		cert, e := os.ReadFile("server.der")
		secret := rand.Text() + rand.Text()
		if generic && input.Op == "createClient" {
			secret = input.Secret
		}
		hash := sha256.Sum256([]byte(secret))
		if e != nil || len(cert) == 0 || profile.sealSecret(id, secret) != nil || w.storeClient(id, profile, hash) != nil {
			http.Error(out, "Cannot save client key", 500)
			return
		}
		h.Set("Content-Type", "application/json")
		json.NewEncoder(out).Encode(map[string]string{"Key": id + "." + base64.RawURLEncoding.EncodeToString(cert) + "." + secret})
		return
	}
	if input.Op == "changePassword" {
		if !d.accepts(input.Password) {
			http.Error(out, "Incorrect current password.", 403)
			return
		}
		if utf8.RuneCountInString(input.NewPassword) < 12 || len(input.NewPassword) > 256 || input.NewPassword == input.Password {
			http.Error(out, "Choose a different password with at least 12 characters and at most 256 bytes.", 400)
			return
		}
		if d.passwordPath == "" || d.changePassword(input.NewPassword) != nil {
			http.Error(out, "Could not save password. Check storage permissions.", 500)
			return
		}
		if !d.OpenAccess {
			key = rand.Text() + rand.Text()
			d.sessions[key] = now.Add(8 * time.Hour)
			set(key, 28800)
		}
	} else if input.Op == "disableLogin" || input.Op == "enableLogin" {

		if d.db == nil {
			http.Error(out, "Dashboard storage unavailable.", 500)
			return
		}
		previous := d.OpenAccess
		d.OpenAccess = input.Op == "disableLogin"
		if err := d.saveState(); err != nil {
			d.OpenAccess = previous
			http.Error(out, "Could not save dashboard access.", 500)
			return
		}
		clear(d.sessions)
		set("", -1)
		if !d.OpenAccess {
			out.WriteHeader(204)
			return
		}
	} else if input.Op == "accelerator" {
		valid := false
		for _, a := range w.cards {
			if a.ID == input.ID && a.Available {
				valid = true
			}
		}
		if !valid || d.db == nil {
			http.Error(out, "Choose an available encoder.", 400)
			return
		}
		switch input.VerifyMode {
		case "", "cpu", "hardware", "quick", "off":
		default:
			http.Error(out, "Unknown verification mode", 400)
			return
		}
		oldMode := d.VerifyMode
		oldPreset := d.CPUPreset
		if input.CPUPreset != "" {
			if !validPreset(input.CPUPreset) {
				http.Error(out, "Unknown CPU preset", 400)
				return
			}
			d.CPUPreset = input.CPUPreset
		}
		if input.VerifyMode != "" {
			d.VerifyMode = input.VerifyMode
		}
		old := d.Accelerator
		d.Accelerator = input.ID
		if d.saveState() != nil {
			d.Accelerator = old
			d.VerifyMode = oldMode
			d.CPUPreset = oldPreset
			http.Error(out, "Cannot save encoder choice.", 500)
			return
		}
	} else if input.Op == "permissions" {
		if err := w.changePermissions(input.Permissions); err != nil {
			http.Error(out, err.Error(), 400)
			return
		}
	} else if input.Op == "storage" {
		if err := w.changeStorage(strings.TrimSpace(input.Path)); err != nil {
			http.Error(out, err.Error(), 400)
			return
		}
	} else if input.Op == "youtubeDelay" {
		if input.YouTubeDelay < 0 || input.YouTubeDelay > 3600 {
			http.Error(out, "Choose 0 to 3600 seconds.", 400)
			return
		}
		previous := d.YouTubeDelay
		delay := input.YouTubeDelay
		d.YouTubeDelay = &delay
		if d.saveState() != nil {
			d.YouTubeDelay = previous
			http.Error(out, "Could not save YouTube delay.", 500)
			return
		}
	} else if input.Op == "parallel" {
		if input.Parallel < 1 || input.Parallel > 8 {
			http.Error(out, "Choose 1 to 8 jobs.", 400)
			return
		}
		if input.Limits.Cores < 0 || input.Limits.Cores > 1024 || input.Limits.ClientSlots < 0 || input.Limits.ClientSlots > 8 {
			http.Error(out, "Invalid resource limit", 400)
			return
		}
		oldLimits := d.Limits
		d.Limits = input.Limits
		previous := d.Parallel
		d.Parallel = input.Parallel
		if err := d.saveState(); err != nil {
			d.Parallel = previous
			d.Limits = oldLimits
			http.Error(out, "Could not save job limit.", 500)
			return
		}
	} else if input.Op == "benchmark" {
		if draining() || d.Limits.Maintenance || len(d.Running) > 0 || len(d.Queue) > 0 || d.Bench.Running || d.Paused {
			http.Error(out, "Wait for an idle, unpaused queue.", 409)
			return
		}
		base := w.Roots[input.ID][input.Root]
		if input.Path != "" && (!filepath.IsAbs(base) || !filepath.IsLocal(input.Path)) {
			http.Error(out, "Select a folder and enter a relative file path.", 400)
			return
		}
		after := d.youtubeLast.Add(youtubeDelay(d.YouTubeDelay))
		var wait time.Duration
		if input.YouTube {
			wait = max(0, time.Until(after))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute+wait)
		d.cancelBench = cancel
		d.Bench = benchmark{Running: true, Stage: "Checking conversion hours"}
		go func() {
			defer cancel()
			for input.YouTube {
				d.Lock()
				left := time.Until(after)
				if left <= 0 {
					d.Unlock()
					break
				}
				d.Bench.Stage = youtubeWait(after, time.Now())
				d.Unlock()
				select {
				case <-ctx.Done():
					d.Lock()
					d.Bench = benchmark{Stage: "Stopped"}
					d.cancelBench = nil
					d.Unlock()
					return
				case <-time.After(min(left, time.Second)):
				}
			}
			if !w.allowed() {
				d.Lock()
				d.Bench = benchmark{Stage: "Outside conversion hours"}
				d.cancelBench = nil
				d.Unlock()
				return
			}
			w.runBenchmark(ctx, base, input.Path, input.YouTube)
		}()
	} else if input.Op == "stopBenchmark" {
		if d.cancelBench != nil {
			d.cancelBench()
		}
	} else if input.Op != "status" && input.Op != "login" {
		count := len(d.Queue)
		if e := d.action(input.Op, input.ID, input.From, input.Until); e != nil {
			http.Error(out, e.Error(), 409)
			return
		}
		d.persist()
		if input.Op == "clearWaiting" {
			w.events.record(event{Level: "INFO", Message: fmt.Sprintf("Cleared %d waiting jobs", count)})
		}
	}
	last, events := w.events.snapshot(input.IncludeLogs)
	clients := map[string]any{}
	for id := range w.keys {
		p := w.profile(id)
		clients[id] = map[string]any{"Version": w.events.version(id), "LastConnected": last[id], "CanReveal": len(p.SealedSecret) > 0, "Name": p.Name, "Access": p.Access, "Expires": p.Expires, "Expired": p.expired(now), "Generic": p.Generic, "Paired": true, "Roots": w.mediaRoots(id, p), "Finished": w.outputFolder(id, p)}
	}
	cert, _ := os.ReadFile("server.der")
	h.Set("Content-Type", "application/json")
	view := d.ledger
	view.CancelReplies = nil
	var series []bucket
	count := d.stats.Jobs
	if input.Period != "" && d.db != nil {
		var err error
		series, err = d.activity(now, input.Period)
		if err != nil {
			http.Error(out, "Cannot load activity", 500)
			return
		}
	}
	if (input.Offset > 0 || input.Filter != "" || input.Search != "") && d.db != nil {
		var err error
		view.History, count, err = d.filteredPage(input.Offset, input.Filter, input.Search)
		if err != nil {
			http.Error(out, "Cannot load history", 500)
			return
		}
	}
	selected := w.selected()
	json.NewEncoder(out).Encode(map[string]any{
		"Free": freeBytes(w.WorkDir), "Version": buildVersion(), "Usage": d.live, "ServerTime": now.Unix(), "Events": events, "Series": series, "Matches": count, "Stats": d.stats, "Benchmark": d.Bench,
		"Jobs": view, "Clients": clients, "Mappings": w.Roots, "Certificate": base64.RawURLEncoding.EncodeToString(cert), "WorkerID": w.workerID, "StorageRoot": w.storageRoot(), "BaseDir": w.BaseDir, "Work": w.WorkDir, "Cards": w.cards,
		"Selected": selected.Label, "Device": selected.Device, "Mode": selected.Mode,
		"Encoders": d.encoderInfo, "Time": now.Format("15:04 MST"), "Warning": d.lastError,
	})
}

func webKey(id string) string { return filepath.Join(os.Getenv("BROKKR_STATE"), "web-"+id+".hash") }
func saveWebKey(id string, hash []byte) error {
	path := webKey(id)
	f, e := os.CreateTemp(filepath.Dir(path), ".pair-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(hash)
	if err := f.Close(); err != nil {
		return err
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
