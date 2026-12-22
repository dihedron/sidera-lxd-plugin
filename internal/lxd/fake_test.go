package lxd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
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
// its map, keyed by path; it records the requests it got.
type fake struct {
	mu       sync.Mutex
	objects  map[string]any
	requests []string
}

func newFake() *fake {
	return &fake{objects: map[string]any{
		"/1.0/projects/default": api.Project{Name: "default"},
		"/1.0/projects/lab":     api.Project{Name: "lab", Config: map[string]string{"user.owner": "yes"}},
	}}
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.URL.Path == "/1.0" {
		reply(http.StatusOK, api.ResponseRaw{Type: api.SyncResponse, Status: "Success", StatusCode: http.StatusOK, Metadata: api.Server{
			ServerUntrusted: api.ServerUntrusted{APIVersion: "1.0", Auth: "trusted", APIExtensions: []string{"projects"}},
		}})
		return
	}
	o, ok := f.objects[r.URL.Path]
	if !ok || r.Method != http.MethodGet {
		reply(http.StatusNotFound, api.ResponseRaw{Type: api.ErrorResponse, Code: http.StatusNotFound, Error: "Not Found"})
		return
	}
	reply(http.StatusOK, api.ResponseRaw{Type: api.SyncResponse, Status: "Success", StatusCode: http.StatusOK, Metadata: o})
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
