package lxd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/canonical/lxd/shared/api"
)

// fake answers the requests of LXD's client like an LXD with the objects of
// its map, keyed by path: it reads, creates, changes and deletes them, with
// ETags, and runs the creation of storage volumes in the background. It
// records the requests it got.
type fake struct {
	mu       sync.Mutex
	objects  map[string]any
	requests []string
	stops    []string // how each instance was asked to stop
	// race changes an object behind the client's back before each write.
	race  bool
	ops   map[string]api.Operation // finished background operations, by ID
	logs  map[string]string        // logs of exec, by path
	files map[string]fakeFile      // files of instances, by instance path and file path
	dirs  map[string]bool          // directories of instances, keyed as files
	execs []api.InstanceExecPost
	// broken answers every request but /1.0 with an error.
	broken bool
	// beaten makes each change of state, then refuses it, as LXD does when
	// boot.autostart made the same change first.
	beaten bool
	// refused refuses each change of state, and makes none.
	refused bool
	// falls is how many starts leave the instance stopped, as a machine that
	// goes down while it boots.
	falls int
	// flaky fails the next reads of files with an error of LXD's, as its
	// forkfile does under load.
	flaky int
	// token, if there is one, is what LXD wants instead of a certificate.
	token string
}

type fakeFile struct {
	content        string
	uid, gid, mode int
}

func newFake() *fake {
	return &fake{ops: map[string]api.Operation{}, logs: map[string]string{}, files: map[string]fakeFile{}, dirs: map[string]bool{}, objects: map[string]any{
		"/1.0/projects/default": api.Project{Name: "default"},
		"/1.0/projects/lab":     api.Project{Name: "lab", Config: map[string]string{"user.owner": "yes"}},
	}}
}

// object gives the object at path as JSON would, and its ETag.
func (f *fake) object(path string) (map[string]any, string, bool) {
	o, ok := f.objects[path]
	if !ok {
		return nil, "", false
	}
	b, _ := json.Marshal(o)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	sum := sha256.Sum256(b)
	return m, hex.EncodeToString(sum[:]), true
}

// look gives the object at path as JSON would, nil if there is none.
func (f *fake) look(path string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, _, _ := f.object(path)
	return o
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
	reply := func(code int, etag string, v any) {
		w.Header().Set("Content-Type", "application/json")
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	ok := func(v any) {
		reply(http.StatusOK, "", api.ResponseRaw{Type: api.SyncResponse, Status: "Success", StatusCode: http.StatusOK, Metadata: v})
	}
	fail := func(code int, msg string) {
		reply(code, "", api.ResponseRaw{Type: api.ErrorResponse, Code: code, Error: msg})
	}
	path := r.URL.Path
	auth := "trusted"
	if f.token != "" && r.Header.Get("Authorization") != "Bearer "+f.token {
		auth = "untrusted"
	}
	if path == "/1.0" {
		ok(api.Server{ServerUntrusted: api.ServerUntrusted{APIVersion: "1.0", Auth: auth, APIExtensions: []string{"projects"}}})
		return
	}
	if auth != "trusted" {
		fail(http.StatusForbidden, "not authorized")
		return
	}
	if f.broken {
		fail(http.StatusInternalServerError, "broken")
		return
	}
	if id, cut := strings.CutPrefix(path, "/1.0/operations/"); cut {
		op, found := f.ops[strings.TrimSuffix(id, "/wait")]
		if !found {
			op = api.Operation{ID: "op", Status: "Success", StatusCode: api.Success}
		}
		// as LXD: waiting for a failed operation answers its error
		if strings.HasSuffix(id, "/wait") && op.StatusCode == api.Failure {
			fail(http.StatusBadRequest, op.Err)
			return
		}
		ok(op)
		return
	}
	if instance, cut := strings.CutSuffix(path, "/exec"); cut && r.Method == http.MethodPost {
		f.exec(instance, r, reply)
		return
	}
	if strings.Contains(path, "/logs/") {
		text, found := f.logs[path]
		switch {
		case !found:
			fail(http.StatusNotFound, "Not Found")
		case r.Method == http.MethodDelete:
			delete(f.logs, path)
			ok(nil)
		default:
			_, _ = io.WriteString(w, text)
		}
		return
	}
	if instance, cut := strings.CutSuffix(path, "/files"); cut {
		key := instance + ":" + r.URL.Query().Get("path")
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			uid, _ := strconv.Atoi(r.Header.Get("X-LXD-uid"))
			gid, _ := strconv.Atoi(r.Header.Get("X-LXD-gid"))
			mode, _ := strconv.ParseInt(r.Header.Get("X-LXD-mode"), 8, 32)
			f.files[key] = fakeFile{content: string(b), uid: uid, gid: gid, mode: int(mode)}
			ok(nil)
			return
		}
		if f.flaky > 0 {
			f.flaky--
			fail(http.StatusInternalServerError, "error receiving version packet from server: connection reset by peer")
			return
		}
		file, found := f.files[key]
		if dir := r.URL.Query().Get("path"); !found && f.dirs[instance+":"+dir] {
			var entries []string
			for k := range f.files {
				if name, ok := strings.CutPrefix(k, instance+":"+dir+"/"); ok && !strings.Contains(name, "/") {
					entries = append(entries, name)
				}
			}
			w.Header().Set("X-LXD-type", "directory")
			ok(entries)
			return
		}
		if !found {
			fail(http.StatusNotFound, "Not Found")
			return
		}
		w.Header().Set("X-LXD-uid", strconv.Itoa(file.uid))
		w.Header().Set("X-LXD-gid", strconv.Itoa(file.gid))
		w.Header().Set("X-LXD-mode", fmt.Sprintf("%04o", file.mode))
		w.Header().Set("X-LXD-type", "file")
		_, _ = io.WriteString(w, file.content)
		return
	}
	if instance, cut := strings.CutSuffix(path, "/state"); cut && strings.HasPrefix(path, "/1.0/instances/") {
		f.state(instance, r, ok, fail)
		return
	}
	if path == "/1.0/instances" && r.Method == http.MethodGet && r.URL.Query().Get("recursion") == "1" {
		list := []map[string]any{}
		for _, at := range slices.Sorted(maps.Keys(f.objects)) {
			if name, ok := strings.CutPrefix(at, path+"/"); ok && !strings.Contains(name, "/") {
				o, _, _ := f.object(at)
				o["name"] = name
				code, _ := o["status_code"].(float64)
				o["status"] = api.StatusCode(code).String()
				list = append(list, o)
			}
		}
		ok(list)
		return
	}
	o, etag, exists := f.object(path)
	if r.Method != http.MethodGet && f.race && exists {
		o["description"] = "changed by someone else"
		f.objects[path] = o
		_, etag, _ = f.object(path)
	}
	if m := r.Header.Get("If-Match"); m != "" && m != etag {
		fail(http.StatusPreconditionFailed, "ETag doesn't match")
		return
	}
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	switch r.Method {
	case http.MethodGet:
		if !exists {
			fail(http.StatusNotFound, "Not Found")
			return
		}
		reply(http.StatusOK, etag, api.ResponseRaw{Type: api.SyncResponse, Status: "Success", StatusCode: http.StatusOK, Metadata: o})
	case http.MethodPost:
		name, _ := body["name"].(string)
		at := path + "/" + name
		if _, ok := f.objects[at]; ok {
			fail(http.StatusConflict, "Already exists")
			return
		}
		if path == "/1.0/instances" {
			body["status_code"] = api.Stopped
			if src, _ := body["source"].(map[string]any); src["fingerprint"] != nil {
				config, _ := body["config"].(map[string]any)
				config["volatile.base_image"] = src["fingerprint"].(string) + "0000"
			}
		}
		f.objects[at] = body
		if strings.Contains(path, "/volumes/") || path == "/1.0/instances" {
			reply(http.StatusAccepted, "", api.ResponseRaw{Type: api.AsyncResponse, Status: "Operation created", StatusCode: int(api.OperationCreated),
				Operation: "/1.0/operations/op", Metadata: api.Operation{ID: "op", Status: "Running", StatusCode: api.Running}})
			return
		}
		ok(nil)
	case http.MethodPut:
		if !exists {
			fail(http.StatusNotFound, "Not Found")
			return
		}
		maps.Copy(o, body)
		f.objects[path] = o
		ok(nil)
	case http.MethodDelete:
		if !exists {
			fail(http.StatusNotFound, "Not Found")
			return
		}
		if code, _ := o["status_code"].(float64); api.StatusCode(code) == api.Running {
			fail(http.StatusBadRequest, "Instance is running")
			return
		}
		delete(f.objects, path)
		ok(nil)
	}
}

// exec runs nothing: its stdout is the command, its stderr the environment,
// and its status 3 for the command false.
func (f *fake) exec(instance string, r *http.Request, reply func(int, string, any)) {
	var req api.InstanceExecPost
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.execs = append(f.execs, req)
	n := strconv.Itoa(len(f.execs))
	out, errs := instance+"/logs/exec-output/exec_"+n+".stdout", instance+"/logs/exec-output/exec_"+n+".stderr"
	f.logs[out] = strings.Join(req.Command, " ")
	f.logs[errs] = fmt.Sprint(req.Environment)
	rc, status, code, opErr := 0, "Success", api.Success, ""
	switch req.Command[0] {
	case "false":
		rc = 3
	case "missing", "noexec": // LXD fails the operation on the statuses 127 and 126
		rc, status, code, opErr = 127, "Failure", api.Failure, "Command not found"
		if req.Command[0] == "noexec" {
			rc, opErr = 126, "Command not executable"
		}
	case "gone": // the instance went away: no status
		rc, status, code, opErr = -1, "Failure", api.Failure, "Instance stopped"
	}
	metadata := map[string]any{"return": rc, "output": map[string]any{"1": out, "2": errs}}
	if rc == -1 {
		delete(metadata, "return")
	}
	f.ops["exec"+n] = api.Operation{ID: "exec" + n, Status: status, StatusCode: code, Err: opErr, Metadata: metadata}
	reply(http.StatusAccepted, "", api.ResponseRaw{Type: api.AsyncResponse, Status: "Operation created", StatusCode: int(api.OperationCreated),
		Operation: "/1.0/operations/exec" + n, Metadata: api.Operation{ID: "exec" + n, Status: "Running", StatusCode: api.Running}})
}

// state reads or changes whether an instance runs.
func (f *fake) state(path string, r *http.Request, ok func(any), fail func(int, string)) {
	o, _, exists := f.object(path)
	if !exists {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	code, _ := o["status_code"].(float64)
	if r.Method == http.MethodGet {
		processes := 0
		if api.StatusCode(code) == api.Running {
			processes = 3
		}
		state := map[string]any{"processes": processes}
		if processes > 0 {
			addr := func(family, address, scope string) map[string]any {
				return map[string]any{"family": family, "address": address, "scope": scope}
			}
			state["network"] = map[string]any{
				"lo":     map[string]any{"addresses": []any{addr("inet", "127.0.0.1", "local")}},
				"enp6s0": map[string]any{"addresses": []any{addr("inet6", "fd42::6", "global")}},
				"enp5s0": map[string]any{"addresses": []any{addr("inet6", "fe80::5", "link"), addr("inet", "10.0.0.5", "global"), addr("inet6", "fd42::5", "global")}},
			}
		}
		ok(state)
		return
	}
	var body struct {
		Action  string
		Force   bool
		Timeout int
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if f.refused {
		fail(http.StatusBadRequest, "refused")
		return
	}
	switch body.Action {
	case "start":
		if f.falls > 0 {
			f.falls--
			break
		}
		o["status_code"] = api.Running
	case "stop":
		f.stops = append(f.stops, fmt.Sprintf("force=%v timeout=%d", body.Force, body.Timeout))
		o["status_code"] = api.Stopped
	default:
		fail(http.StatusBadRequest, "bad action "+body.Action)
		return
	}
	f.objects[path] = o
	if f.beaten {
		fail(http.StatusBadRequest, "The instance is already in that state")
		return
	}
	ok(nil)
}

// unix serves f on a Unix socket and gives its path.
func (f *fake) unix(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "unix.socket")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	s := &httptest.Server{Listener: l, Config: &http.Server{Handler: f, ReadHeaderTimeout: time.Second}}
	s.Start()
	t.Cleanup(s.Close)
	return path
}

// https serves f over TLS, asking for a client certificate, and gives its URL
// and the PEM of its certificate.
func (f *fake) https(t *testing.T) (string, string) {
	t.Helper()
	s := httptest.NewUnstartedServer(f)
	s.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshakes are expected
	// nothing but the post-quantum key exchange: the plugin must have it
	auth := tls.RequireAnyClientCert
	if f.token != "" {
		auth = tls.RequestClientCert
	}
	s.TLS = &tls.Config{ClientAuth: auth, MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519MLKEM768}}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s.URL, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}))
}

// keyPair makes a certificate and its key, as PEM.
func keyPair(t *testing.T) (string, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "sidera"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}))
}

func (f *fake) asked(t *testing.T, want string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests {
		if strings.HasPrefix(r, want) {
			return
		}
	}
	t.Errorf("no request %q in %q", want, f.requests)
}
