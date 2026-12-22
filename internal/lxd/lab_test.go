//go:build lab

package lxd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dihedron/sidereal/pkg/sdk"
)

// labProject is the only project the lab tests make, use and remove.
const labProject = "sidereal-plugin-test"

// lxc runs the lxc command of the machine, for what the plugin cannot do yet.
func lxc(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("lxc", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("lxc %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// labSetup makes the project of the lab tests, and removes it at the end.
func labSetup(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("lxc"); err != nil {
		t.Skip("no lxc")
	}
	lxc(t, "project", "create", labProject, "-c", "user.sidereal-plugin-test=yes", "-c", "features.images=false")
	t.Cleanup(func() { _ = exec.Command("lxc", "project", "delete", labProject).Run() })
}

// TestLabSocket reads a real project through the Unix socket of this machine.
func TestLabSocket(t *testing.T) {
	labSetup(t)

	s, err := connect(t.Context(), connectIn{Project: labProject, Owner: "user.sidereal-plugin-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disconnect(context.Background(), s) }()
	ctx := sdk.Ctx{Context: t.Context()}
	out, err := info(ctx, s, infoIn{Kind: "project", Name: labProject})
	var p struct{ Config map[string]string }
	if err != nil || !out.Exists || json.Unmarshal([]byte(out.JSON), &p) != nil || p.Config["user.sidereal-plugin-test"] != "yes" {
		t.Errorf("%+v, %v", out, err)
	}
	if out, err := info(ctx, s, infoIn{Kind: "instance", Name: "nosuch"}); err != nil || out.Exists {
		t.Errorf("missing instance: %+v, %v", out, err)
	}
	if out, err := query(ctx, s, queryIn{Path: "/1.0"}); err != nil || !strings.Contains(out.JSON, `"api_version":"1.0"`) {
		t.Errorf("query: %+v, %v", out, err)
	}
}

// TestLabHTTPS reads a real project over HTTPS, with a client certificate
// that LXD trusts for the project of the tests only, and removes the trust at
// the end. It needs the HTTPS listener (core.https_address).
func TestLabHTTPS(t *testing.T) {
	labSetup(t)
	address := lxc(t, "config", "get", "core.https_address")
	if address == "" {
		t.Skip("LXD does not listen on HTTPS: set core.https_address")
	}
	if strings.HasPrefix(address, ":") || strings.HasPrefix(address, "[::]") || strings.HasPrefix(address, "0.0.0.0") {
		address = "127.0.0.1" + address[strings.LastIndex(address, ":"):]
	}
	var server struct{ Environment struct{ Certificate string } }
	if err := json.Unmarshal([]byte(lxc(t, "query", "/1.0")), &server); err != nil || server.Environment.Certificate == "" {
		t.Fatalf("the server certificate: %v", err)
	}

	cert, key := keyPair(t)
	file := filepath.Join(t.TempDir(), "client.crt")
	if err := os.WriteFile(file, []byte(cert), 0o600); err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode([]byte(cert))
	sum := sha256.Sum256(block.Bytes)
	lxc(t, "config", "trust", "add", file, "--name", labProject, "--restricted", "--projects", labProject)
	t.Cleanup(func() { _ = exec.Command("lxc", "config", "trust", "remove", hex.EncodeToString(sum[:])).Run() })

	in := connectIn{
		URL:        "https://" + address,
		ClientCert: sdk.Secret(cert),
		ClientKey:  sdk.Secret(key),
		ServerCert: sdk.Secret(server.Environment.Certificate),
		Project:    labProject,
	}
	s, err := connect(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disconnect(context.Background(), s) }()
	ctx := sdk.Ctx{Context: t.Context()}
	if out, err := info(ctx, s, infoIn{Kind: "project", Name: labProject}); err != nil || !out.Exists {
		t.Errorf("project: %+v, %v", out, err)
	}
	if out, err := info(ctx, s, infoIn{Kind: "instance", Name: "nosuch"}); err != nil || out.Exists {
		t.Errorf("missing instance: %+v, %v", out, err)
	}

	// The certificate is restricted to the project of the tests.
	other := in
	other.Project = "default"
	if _, err := connect(t.Context(), other); err == nil {
		t.Error("a restricted certificate reached the project default")
	} else {
		t.Logf("project default: %v", err)
	}
	// Another server certificate is refused.
	other = in
	other.ServerCert = sdk.Secret(cert)
	if _, err := connect(t.Context(), other); err == nil {
		t.Error("connected to a server whose certificate is not the pinned one")
	} else {
		t.Logf("another server certificate: %v", err)
	}
}
