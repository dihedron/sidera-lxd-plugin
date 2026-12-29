package lxd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/dihedron/sidera/pkg/sdk"
)

func kindOf(err error) string {
	var e *sdk.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

func TestConnectSocket(t *testing.T) {
	f := newFake()
	path := f.unix(t)
	s, err := connect(t.Context(), connectIn{Socket: path, Project: "lab", Owner: "user.owner"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disconnect(context.Background(), s) }()
	if s.project != "lab" || s.owner != "user.owner" || s.where != path {
		t.Errorf("%+v", s)
	}
	f.asked(t, "GET /1.0/projects/lab")

	if _, err := connect(t.Context(), connectIn{Socket: path, Project: "nosuch"}); err == nil || !strings.Contains(err.Error(), "project nosuch") {
		t.Errorf("missing project: %v", err)
	}
}

func TestConnectHTTPS(t *testing.T) {
	f := newFake()
	url, server := f.https(t)
	cert, key := keyPair(t)
	s, err := connect(t.Context(), connectIn{URL: url, ClientCert: sdk.Secret(cert), ClientKey: sdk.Secret(key), ServerCert: sdk.Secret(server), Project: "default"})
	if err != nil {
		t.Fatal(err)
	}
	_ = disconnect(context.Background(), s)
	f.asked(t, "GET /1.0/projects/default")

	// another certificate than the server's: refused, and nothing in the error
	// gives the key away
	other, _ := keyPair(t)
	_, err = connect(t.Context(), connectIn{URL: url, ClientCert: sdk.Secret(cert), ClientKey: sdk.Secret(key), ServerCert: sdk.Secret(other), Project: "default"})
	if err == nil || strings.Contains(err.Error(), "PRIVATE KEY") {
		t.Errorf("a server with another certificate: %v", err)
	}
}

// A token is enough, without a certificate. One that LXD does not take is
// refused by name, and shown nowhere.
func TestConnectToken(t *testing.T) {
	f := newFake()
	f.token = "header.claims.signature"
	f.objects["/1.0/instances/c"] = map[string]any{"status_code": 103}
	url, server := f.https(t)
	in := connectIn{URL: url, Token: sdk.Secret(f.token + "\n"), ServerCert: sdk.Secret(server), Project: "lab"}
	s, err := connect(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := info(sdk.Ctx{Context: t.Context()}, s, infoIn{Kind: "project", Name: "lab"}); err != nil || !out.Exists {
		t.Errorf("%+v, %v", out, err)
	}
	// the output of a command comes with a request of its own
	if out, err := execute(sdk.Ctx{Context: t.Context()}, s, execIn{Instance: "c", Argv: []string{"echo", "hi"}, MaxOutput: 100}, sdk.Plan[execOut]{}); err != nil || out.Stdout != "echo hi" {
		t.Errorf("%+v, %v", out, err)
	}
	_ = disconnect(context.Background(), s)
	if _, err := list(t.Context(), fleetIn{URL: url, Token: in.Token, ServerCert: in.ServerCert, Project: "lab"}); err != nil {
		t.Errorf("as the source of a fleet: %v", err)
	}
	other, _ := keyPair(t)
	for name, c := range map[string]struct {
		in         connectIn
		kind, text string
	}{
		"another token":              {connectIn{Token: sdk.Secret("header.claims.other"), ServerCert: in.ServerCert}, "lxd", "does not accept the token"},
		"another server certificate": {connectIn{Token: in.Token, ServerCert: sdk.Secret(other)}, "", "certificate"},
		"no text for a header":       {connectIn{Token: sdk.Secret("header.cla\nims.other"), ServerCert: in.ServerCert}, "invalid_argument", "not a token"},
	} {
		c.in.URL, c.in.Project = url, "lab"
		_, err := connect(t.Context(), c.in)
		if err == nil || kindOf(err) != c.kind || !strings.Contains(err.Error(), c.text) || strings.Contains(err.Error(), "header.") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestConnectRefuses(t *testing.T) {
	cert, key := keyPair(t)
	for name, in := range map[string]connectIn{
		"plain http":       {URL: "http://lxd:8443", ClientCert: sdk.Secret(cert), ClientKey: sdk.Secret(key), ServerCert: sdk.Secret(cert)},
		"no server cert":   {URL: "https://lxd:8443", ClientCert: sdk.Secret(cert), ClientKey: sdk.Secret(key)},
		"no client key":    {URL: "https://lxd:8443", ClientCert: sdk.Secret(cert), ServerCert: sdk.Secret(cert)},
		"token, no server": {URL: "https://lxd:8443", Token: sdk.Secret("a.b.c")},
		"token and cert":   {URL: "https://lxd:8443", Token: sdk.Secret("a.b.c"), ClientCert: sdk.Secret(cert), ServerCert: sdk.Secret(cert)},
		"token, socket":    {Socket: "/x", Token: sdk.Secret("a.b.c")},
		"only blank":       {URL: "https://lxd:8443", Token: sdk.Secret("\n"), ServerCert: sdk.Secret(cert)},
		"socket and url":   {URL: "https://lxd:8443", Socket: "/x"},
		"certs, socket":    {Socket: "/x", ServerCert: sdk.Secret(cert)},
		"owner":            {Socket: "/x", Owner: "managed"},
	} {
		if _, err := connect(t.Context(), in); kindOf(err) != "invalid_argument" {
			t.Errorf("%s: %v", name, err)
		}
	}
	was := sockets
	t.Cleanup(func() { sockets = was })
	sockets = []string{"/nonexistent/unix.socket"}
	if _, err := connect(t.Context(), connectIn{}); kindOf(err) != "endpoint_unreachable" {
		t.Errorf("no socket: %v", err)
	}
	sockets = []string{t.TempDir()} // exists, not a socket
	if _, err := connect(t.Context(), connectIn{Project: "default"}); err == nil {
		t.Error("connected to a directory")
	}
}

func TestInfoAndQuery(t *testing.T) {
	f := newFake()
	f.objects["/1.0/instances/web"] = map[string]any{"name": "web", "status": "Running"}
	f.objects["/1.0/storage-pools/p/volumes/custom/v"] = map[string]any{"name": "v"}
	// The engine ends the context of lxd.connect when the call returns.
	cctx, cancel := context.WithCancel(t.Context())
	s, err := connect(cctx, connectIn{Socket: f.unix(t), Project: "lab"})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	ctx := sdk.Ctx{Context: t.Context()}

	out, err := info(ctx, s, infoIn{Kind: "instance", Name: "web"})
	var web struct{ Status string }
	if err != nil || !out.Exists || json.Unmarshal([]byte(out.JSON), &web) != nil || web.Status != "Running" {
		t.Errorf("%+v, %v", out, err)
	}
	f.asked(t, "GET /1.0/instances/web?project=lab")
	if out, err := info(ctx, s, infoIn{Kind: "storage_volume", Pool: "p", Name: "v"}); err != nil || !out.Exists {
		t.Errorf("volume: %+v, %v", out, err)
	}
	if out, err := info(ctx, s, infoIn{Kind: "profile", Name: "nosuch"}); err != nil || out.Exists || out.JSON != "" {
		t.Errorf("missing: %+v, %v", out, err)
	}
	for _, in := range []infoIn{{Kind: "storage_volume", Name: "v"}, {Kind: "profile", Name: "x", Pool: "p"}} {
		if _, err := info(ctx, s, in); kindOf(err) != "invalid_argument" {
			t.Errorf("%+v: %v", in, err)
		}
	}

	if out, err := query(ctx, s, queryIn{Path: "/1.0/instances/web?project=other"}); err != nil || !out.Exists {
		t.Errorf("query: %+v, %v", out, err)
	}
	f.asked(t, "GET /1.0/instances/web?project=other")
	for _, p := range []string{"/2.0/x", "/1.0/../etc", "instances"} {
		if _, err := query(ctx, s, queryIn{Path: p}); kindOf(err) != "invalid_argument" {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// the plugin's manifest builds: every schema is one the engine accepts
func TestManifest(t *testing.T) {
	conn, stop, err := sdk.InProcess(Plugin(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	stop()
	_ = conn
}
