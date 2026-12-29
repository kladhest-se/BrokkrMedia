package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Config struct {
	BaseDir     string
	Finished    map[string]string
	WorkDir     string
	Listen      string
	Roots       map[string]map[string]string
	From, Until int
	Encoder     string
	Device      string
}
type Worker struct {
	attempts  attemptStore
	events    eventLog
	storageMu sync.RWMutex
	workerID  string
	profiles  map[string]clientProfile
	Config
	keys  map[string][32]byte
	ui    dashboard
	cards []accelerator
}
type request struct {
	title          string
	attempt        *conversionAttempt
	Version        int         `json:",omitempty"`
	Output         *outputSpec `json:",omitempty"`
	events         *jobEvents
	Shared         bool
	Probe          string
	destination    string
	noQueue        bool
	Op, Root, Path string
	Size, Modified int64
}
type result struct {
	Progress        *encodeStats `json:",omitempty"`
	Media           *sourceMedia `json:",omitempty"`
	metrics         *encodeStats
	JobID           string `json:",omitempty"`
	Position        int    `json:",omitempty"`
	File            string
	State, Detail   string
	Percent, Height int
	Size            int64
	Digest          string
}

func save(name string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(name), ".new-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), name)
}
func check(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func read(name string) []byte { b, e := os.ReadFile(name); check(e); return b }

var clientID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")

func validClient(name string) bool { return clientID.MatchString(name) }
func main() {
	if len(os.Args) == 4 && os.Args[1] == "build-update" {
		check(buildUpdate(os.Args[2], os.Args[3]))
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "init" {
		if _, e := os.Stat("server.key"); !os.IsNotExist(e) {
			log.Fatal("Already initialized")
		}
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		check(e)
		cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "brokkrmedia"}, DNSNames: []string{"brokkrmedia"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, e := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
		check(e)
		check(save("server.der", der))
		check(save("server.key", priv))
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "webcert" {
		webCertificate()
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "admin" {
		password := rand.Text() + rand.Text()
		hash := sha256.Sum256([]byte(password))
		check(save("admin.digest", hash[:]))
		fmt.Println(password)
		return
	}
	der := read("server.der")
	if len(os.Args) == 3 && validClient(os.Args[2]) {
		name := os.Args[2] + ".hash"
		switch os.Args[1] {
		case "pair":
			secret := rand.Text() + rand.Text()
			sum := sha256.Sum256([]byte(secret))
			check(save(name, sum[:]))
			fmt.Println(os.Args[2] + "." + base64.RawURLEncoding.EncodeToString(der) + "." + secret)
			return
		case "revoke":
			if err := os.Remove(name); !os.IsNotExist(err) {
				check(err)
			}
			return
		}
	}
	if len(os.Args) != 1 {
		log.Fatal("usage: brokkrmedia [init | pair APP | revoke APP]")
	}
	var w Worker
	check(json.Unmarshal(read("config.json"), &w.Config))
	check(w.loadWorkerID())
	check(w.loadStorage())
	if w.Listen == "" || w.From < 0 || w.Until < 0 || w.From > 23 || w.Until > 23 {
		log.Fatal("Invalid listen address or schedule")
	}
	if w.Device == "" {
		w.Device = "/dev/dri/renderD128"
	}
	w.discover()
	w.loadDashboard()
	w.sweep()
	go w.drainMonitor()
	go w.monitorUsage()
	w.keys = map[string][32]byte{}
	for app := range w.Roots {
		if !validClient(app) {
			log.Fatalf("Invalid client ID %q", app)
		}
		w.loadClient(app)
	}
	check(w.loadGenericClients())
	if err := w.applyFolders(w.ui.Permissions, w.BaseDir); err != nil {
		log.Printf("Check shared output permissions: %v", err)
		w.ui.Lock()
		w.ui.lastError = "Check shared output permissions: " + err.Error()
		w.ui.Unlock()
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: ed25519.PrivateKey(read("server.key"))}
	certs := []tls.Certificate{cert}
	if _, err := os.Stat("web.crt"); !os.IsNotExist(err) {
		web, err := tls.LoadX509KeyPair("web.crt", "web.key")
		check(err)
		certs = []tls.Certificate{web, cert}
	}
	s := http.Server{Addr: w.Listen, Handler: &w, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: certs, GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if len(certs) > 1 && hello.ServerName != "brokkrmedia" && hello.ServerName != "transcodejetty" && hello.ServerName != "arrtranscoder" {
			return &certs[0], nil
		}
		return &cert, nil
	}}}
	log.Fatal(s.ListenAndServeTLS("", ""))
}
func (w *Worker) allowed() bool {
	w.ui.Lock()
	from, until := w.ui.From, w.ui.Until
	w.ui.Unlock()
	h := time.Now().Hour()
	if from < until && (h < from || h >= until) || from > until && h < from && h >= until {
		return false
	}
	return true
}
func (w *Worker) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	out.Header().Set("Cache-Control", "no-store")
	v2 := r.URL.Path == "/v2/job"
	if !v2 && r.URL.Path != "/v1/job" && r.URL.Path != "/v1/status" && !strings.HasPrefix(r.URL.Path, "/v1/jobs/") {
		w.web(out, r)
		return
	}
	w.storageMu.RLock()
	defer w.storageMu.RUnlock()
	app := r.Header.Get("X-Transcode-Client")
	w.ui.Lock()
	want, ok := w.keys[app]
	profile := w.profile(app)
	w.ui.Unlock()
	auth := r.Header.Get("Authorization")
	got := sha256.Sum256([]byte(strings.TrimPrefix(auth, "Bearer ")))
	if !ok || profile.expired(time.Now()) || !strings.HasPrefix(auth, "Bearer ") || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
		w.events.record(event{Level: "WARN", Message: "Authentication failed", IP: peer(r)})
		http.Error(out, "Unauthorized", 401)
		return
	}
	events := &jobEvents{log: &w.events, base: event{Client: app, Name: profile.Name, IP: peer(r)}}
	w.events.setVersion(app, r.Header.Get("X-Arr-Version"))
	if w.events.connected(app) {
		events.write("INFO", "Client authenticated")
	}
	if r.URL.Path == "/v1/jobs/attempt" && r.Method == "POST" {
		if !profile.permits("convert") {
			http.Error(out, "Denied", 403)
			return
		}
		k := attemptKey{app, r.Header.Get("X-Brokkr-Attempt")}
		action := r.Header.Get("X-Brokkr-Action")
		if action == "ack" || action == "cancel" {
			w.attempts.Lock()
			if w.attempts.jobs[k] == nil {
				path := w.checkpoint(k)
				if action == "cancel" {
					x := readReceipt(path)
					if x.Shared && strings.HasPrefix(x.Ready.File, "brokkr-") && filepath.Base(x.Ready.File) == x.Ready.File {
						a := conversionAttempt{folder: w.outputFolder(app, profile), latest: x.Ready}
						a.removeShared()
					}
				}
				removeCheckpoint(path)
			}
			w.attempts.Unlock()
		}
		w.attempts.control(out, k, action)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v1/jobs/") {
		w.jobStatus(out, r, app)
		return
	}
	if r.URL.Path == "/v1/status" {
		if !profile.permits(r.URL.Query().Get("op")) {
			events.write("WARN", "Client permission denied")
			http.Error(out, "Client permission denied", 403)
			return
		}
		w.capacity(out, r, app, profile)
		return
	}
	var q request
	decoder := json.NewDecoder(http.MaxBytesReader(out, r.Body, 8192))
	if v2 {
		decoder.DisallowUnknownFields()
	}
	if r.Method != "POST" || decoder.Decode(&q) != nil || decoder.Decode(new(any)) != io.EOF || q.Version != 0 || !v2 && q.Output != nil {
		http.Error(out, "Invalid request", 400)
		return
	}
	if v2 {
		if !(q.Op == "scan" && q.Output == nil || q.Op == "convert" && q.Output.valid()) {
			http.Error(out, "Invalid operation or output", 400)
			return
		}
		q.Version = 2
	}
	if !profile.permits(q.Op) {
		events.write("WARN", "Client permission denied")
		http.Error(out, "Client permission denied", 403)
		return
	}
	parent := r.Context()
	key := attemptKey{app, r.Header.Get("X-Brokkr-Attempt")}
	resumable := q.Op == "convert" && key.token != ""
	if resumable {
		if len(key.token) != 26 {
			http.Error(out, "Invalid attempt", 400)
			return
		}
		out.Header().Set("X-Brokkr-Resume", "1")
		parent = context.WithoutCancel(parent)
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Hour)
	defer cancel()
	var current *entry
	var id string
	send := func(x result) {
		x.JobID = id
		if x.metrics != nil {
			x.Progress = x.metrics
		}
		switch x.State {
		case "Connected":
			events.write("INFO", "Connection test successful")
		case "Failed":
			if q.Op == "test" {
				events.write("ERROR", "Connection test failed · Check shared folder mapping and permissions")
			} else {
				events.write("ERROR", "Job failed")
			}
		case "Cancelled":
			events.write("WARN", "Job cancelled")
		case "Skipped":
			events.write("INFO", "Job skipped")
		case "Eligible", "Inspected":
			events.write("INFO", "Scan completed")
		case "Waiting":
			events.write("INFO", "Job waiting")
		}
		if x.State == "Ready" {
			x.Percent = 100
			if q.attempt != nil && q.attempt.saveReceipt(x) != nil {
				events.write("WARN", "Unable to persist delivery receipt")
			}
		}
		if current != nil {
			w.ui.progress(current, x)
		}
		if a := q.attempt; a != nil {
			w.attempts.Lock()
			a.latest = x
			w.attempts.Unlock()
			if x.State != "Encoding" {
				return
			}
			// Losing the progress stream must not abort FFmpeg.
			if r.Context().Err() == nil {
				http.NewResponseController(out).SetWriteDeadline(time.Now().Add(10 * time.Second))
				json.NewEncoder(out).Encode(x)
				http.NewResponseController(out).Flush()
				http.NewResponseController(out).SetWriteDeadline(time.Time{})
			}
			return
		}
		if json.NewEncoder(out).Encode(x) != nil {
			cancel()
		}
		http.NewResponseController(out).Flush()
	}
	q.title = r.Header.Get("X-Arr-Title")
	q.destination = w.outputFolder(app, profile)
	if q.Shared {
		if !filepath.IsAbs(q.destination) {
			send(result{State: "Failed", Detail: "No finished directory configured for this client"})
			return
		}
		if q.Op == "test" {
			if !probeFolder(q.destination, q.Probe) {
				send(result{State: "Failed", Detail: "Finished folder mapping or permissions failed"})
				return
			}
			events.write("INFO", "Shared storage verified")
			send(result{State: "Connected", File: q.Probe, Detail: "Finished folder verified · " + w.capabilities(ctx, w.mediaRoots(app, profile))})
			return
		}
	}
	if q.Op == "test" {
		send(result{State: "Connected", Detail: w.capabilities(ctx, w.mediaRoots(app, profile))})
		return
	}
	base := w.mediaRoots(app, profile)[q.Root]
	if !filepath.IsAbs(base) || !filepath.IsLocal(q.Path) || !strings.Contains("|.mp4|.mkv|.webm|.mov|.m4v|", "|"+strings.ToLower(filepath.Ext(q.Path))+"|") || (q.Op != "scan" && q.Op != "convert") {
		events.write("WARN", "Job rejected · Invalid media root or file")
		http.Error(out, "Invalid root or file", 403)
		return
	}
	q.noQueue = r.Header.Get("X-Brokkr-Queue") == "skip"
	id = jobKey(app, q)
	events.base.Job = id[:12]
	if resumable {
		out.Header().Set("X-Brokkr-Job-ID", id)
		w.attempts.Lock()
		if w.attempts.jobs[key] == nil && !w.attempts.restore(key, w.checkpoint(key), id, q.destination) {
			w.attempts.Unlock()
			http.Error(out, "Saved attempt does not match job", 409)
			return
		}
		if a := w.attempts.jobs[key]; a != nil {
			w.attempts.Unlock()
			if a.id != id {
				http.Error(out, "Attempt does not match job", 409)
				return
			}
			events.write("INFO", "Client reconnected to conversion")
			w.attempts.follow(out, r, a)
			return
		}
		if len(w.attempts.jobs) >= 256 {
			w.attempts.Unlock()
			http.Error(out, "Pending delivery limit", 503)
			return
		}
	}
	events.write("INFO", "Job received · "+q.Op)
	q.events = events
	out.Header().Set("X-Brokkr-Job-ID", id)
	var job *entry
	var wait result
	if q.Op == "scan" && !q.noQueue {
		job, wait = w.ui.startScan(ctx, app, q, cancel)
	} else {
		job, wait = w.ui.begin(app, q, cancel, q.Op != "convert" || w.allowed())
	}
	if resumable {
		if job != nil {
			if w.attempts.jobs == nil {
				w.attempts.jobs = make(map[attemptKey]*conversionAttempt)
			}
			a := &conversionAttempt{id: id, path: w.checkpoint(key), folder: q.destination, cancel: cancel, done: make(chan struct{}), latest: result{JobID: id, State: "Encoding", Detail: "Preparing conversion"}}
			w.attempts.jobs[key] = a
			q.attempt = a
			defer func() {
				w.attempts.finish(key, a)
				if r.Context().Err() == nil {
					w.attempts.follow(out, r, a)
				}
			}()
		}
		w.attempts.Unlock()
	}
	if job == nil {
		if wait.State == "Waiting" && wait.Detail != "Queue full" {
			_, wait.Position = w.ui.lookupJob(app, id)
		}
		send(wait)
		return
	}
	current = job
	defer func() { w.ui.finish(job, ctx.Err() != nil) }()
	root, e := os.OpenRoot(base)
	if e != nil {
		send(result{State: "Failed", Detail: "Media root unavailable"})
		return
	}
	defer root.Close()
	st, e := root.Lstat(q.Path)
	if e != nil || !st.Mode().IsRegular() || st.Size() != q.Size || st.ModTime().Unix() != q.Modified/1e9 {
		send(result{State: "Failed", Detail: "Source missing or size changed"})
		return
	}
	f, e := root.Open(q.Path)
	if e != nil {
		send(result{State: "Failed", Detail: "Cannot read source"})
		return
	}
	defer f.Close()
	if e = w.run(ctx, q, f, out, send); e != nil {
		if ctx.Err() == context.Canceled {
			send(result{State: "Cancelled", Detail: "Conversion cancelled"})
		} else {
			send(result{State: "Failed", Detail: e.Error()})
		}
	}
}
func deliver(ctx context.Context, f *os.File, out io.Writer, send func(result), res result) error {
	h := sha256.New()
	n, e := io.Copy(h, cancellable{ctx, f})
	if e != nil || n == 0 {
		return errors.New("Cannot verify output")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return errors.New("Cannot reopen output")
	}
	res.State = "Ready"
	res.Size = n
	res.Digest = hex.EncodeToString(h.Sum(nil))
	send(res)
	if out == nil {
		return nil
	}
	if sent, err := io.Copy(out, f); err != nil || sent != n {
		return errors.New("Transfer interrupted")
	}
	return nil
}
func (w *Worker) capabilities(ctx context.Context, roots map[string]string) string {
	var a []string
	b, _ := exec.CommandContext(ctx, mediaTool("ffmpeg"), "-hide_banner", "-encoders").Output()
	for _, codec := range []string{"libx264", "libx265", "h264_vaapi", "hevc_vaapi", "h264_nvenc", "hevc_nvenc", "aac"} {
		if strings.Contains(string(b), " "+codec+" ") {
			a = append(a, codec)
		}
	}
	if len(a) == 0 {
		a = append(a, "No supported encoders found")
	}
	if _, e := exec.LookPath(mediaTool("ffprobe")); e != nil {
		a = append(a, "ffprobe missing")
	}
	for k, path := range roots {
		if st, e := os.Stat(path); e != nil || !st.IsDir() {
			k += " unavailable"
		}
		a = append(a, k)
	}
	return strings.Join(a, " · ")
}
