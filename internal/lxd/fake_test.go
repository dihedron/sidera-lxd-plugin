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
	"io"
	"log"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	// race changes an object behind the client's back before each write.
	race bool
}

func newFake() *fake {
	return &fake{objects: map[string]any{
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
	if path == "/1.0" {
		ok(api.Server{ServerUntrusted: api.ServerUntrusted{APIVersion: "1.0", Auth: "trusted", APIExtensions: []string{"projects"}}})
		return
	}
	if strings.HasPrefix(path, "/1.0/operations/") {
		ok(api.Operation{ID: "op", Status: "Success", StatusCode: api.Success})
		return
	}
	if instance, cut := strings.CutSuffix(path, "/state"); cut && strings.HasPrefix(path, "/1.0/instances/") {
		f.state(instance, r, ok, fail)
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
		ok(map[string]any{"processes": processes})
		return
	}
	var body struct{ Action string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch body.Action {
	case "start":
		o["status_code"] = api.Running
	case "stop":
		o["status_code"] = api.Stopped
	default:
		fail(http.StatusBadRequest, "bad action "+body.Action)
		return
	}
	f.objects[path] = o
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
	s.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS12}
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
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "sidereal"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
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
