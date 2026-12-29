//go:build lab

package lxd

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dihedron/sidera/pkg/sdk"
	"github.com/dihedron/sidera/pkg/sdk/sdktest"
	"golang.org/x/crypto/ssh"
)

// labProject is the only project the lab tests make, use and remove.
const labProject = "sidera-plugin-test"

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
	lxc(t, "project", "create", labProject, "-c", "user.sidera-plugin-test=yes", "-c", "features.images=false")
	t.Cleanup(func() { _ = exec.Command("lxc", "project", "delete", labProject).Run() })
}

// TestLabSocket reads a real project through the Unix socket of this machine.
func TestLabSocket(t *testing.T) {
	labSetup(t)

	s, err := connect(t.Context(), connectIn{Project: labProject, Owner: "user.sidera-plugin-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disconnect(context.Background(), s) }()
	ctx := sdk.Ctx{Context: t.Context()}
	out, err := info(ctx, s, infoIn{Kind: "project", Name: labProject})
	var p struct{ Config map[string]string }
	if err != nil || !out.Exists || json.Unmarshal([]byte(out.JSON), &p) != nil || p.Config["user.sidera-plugin-test"] != "yes" {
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

// TestLabToken signs in to an LXD 6 with a bearer token, and runs a command in
// an instance, whose output comes with a request of its own. It takes the LXD from
// SIDERA_TEST_LXD6_URL, _TOKEN and _CERT, a file; the instance is c1 of the
// project default. The manual says how to make it.
func TestLabToken(t *testing.T) {
	url, token := os.Getenv("SIDERA_TEST_LXD6_URL"), os.Getenv("SIDERA_TEST_LXD6_TOKEN")
	if url == "" || token == "" {
		t.Skip("no SIDERA_TEST_LXD6_URL and SIDERA_TEST_LXD6_TOKEN")
	}
	server, err := os.ReadFile(os.Getenv("SIDERA_TEST_LXD6_CERT"))
	if err != nil {
		t.Fatal(err)
	}
	in := connectIn{URL: url, Token: sdk.Secret(token + "\n"), ServerCert: sdk.Secret(server), Project: "default"}
	s, err := connect(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disconnect(context.Background(), s) }()
	ctx := sdk.Ctx{Context: t.Context()}
	if out, err := execute(ctx, s, execIn{Instance: "c1", Argv: []string{"echo", "hello"}, MaxOutput: 100}, sdk.Plan[execOut]{}); err != nil || out.Stdout != "hello\n" {
		t.Errorf("exec: %+v, %v", out, err)
	}
	f, err := list(t.Context(), fleetIn{URL: url, Token: in.Token, ServerCert: in.ServerCert, Project: "default", HostKeys: true})
	if err != nil || len(f.Hosts) != 1 || f.Hosts[0].Name != "c1" {
		t.Errorf("fleet: %+v, %v", f, err)
	}
	in.Token = sdk.Secret(token[:len(token)-8] + "AAAAAAAA")
	if _, err := connect(t.Context(), in); err == nil || strings.Contains(err.Error(), token[:20]) {
		t.Errorf("another signature: %v", err)
	} else {
		t.Logf("another signature: %v", err)
	}
}

// TestLabObjects runs every kind of object through the engine twice, created,
// changed and deleted, against the LXD of this machine. Storage pools and
// bridges belong to no project: the test makes its own, tagged, without
// addresses, and removes them.
func TestLabObjects(t *testing.T) {
	labSetup(t)
	const (
		pool   = "sidera-plugin-test"
		bridge = "sptest0"
		sub    = "sidera-plugin-test-p"
	)
	t.Cleanup(func() {
		for _, args := range [][]string{
			{"profile", "delete", "small", "--project", labProject},
			{"storage", "volume", "delete", pool, "v", "--project", labProject},
			{"storage", "delete", pool},
			{"network", "delete", bridge},
			{"project", "delete", sub},
		} {
			_ = exec.Command("lxc", args...).Run()
		}
	})
	lx := `lxd.connect(project = "` + labProject + `", owner = "user.sidera-plugin-test")`
	for _, call := range []string{
		`lxd.project(%[1]s, name = "` + sub + `", config = {"limits.cpu": "2"}, features = {"images": False})`,
		`lxd.project(%[1]s, name = "` + sub + `", config = {"limits.cpu": "4"}, description = "four")`,
		`lxd.project(%[1]s, name = "` + sub + `", state = "absent")`,
		`lxd.storage_pool(%[1]s, name = "` + pool + `", driver = "dir")`,
		`lxd.storage_pool(%[1]s, name = "` + pool + `", description = "lab")`,
		`lxd.storage_volume(%[1]s, pool = "` + pool + `", name = "v", size = "1GiB")`,
		`lxd.storage_volume(%[1]s, pool = "` + pool + `", name = "v", size = "2GiB")`,
		`lxd.profile(%[1]s, name = "small", config = {"limits.cpu": "1"}, devices = {"root": {"type": "disk", "path": "/", "pool": "` + pool + `"}})`,
		`lxd.profile(%[1]s, name = "small", devices = {"root": {"type": "disk", "path": "/", "pool": "` + pool + `", "size": "5GiB"}})`,
		`lxd.network(%[1]s, name = "` + bridge + `", type = "bridge", config = {"ipv4.address": "none", "ipv6.address": "none"})`,
		`lxd.network(%[1]s, name = "` + bridge + `", description = "lab")`,
		`lxd.profile(%[1]s, name = "small", state = "absent")`,
		`lxd.storage_volume(%[1]s, pool = "` + pool + `", name = "v", state = "absent")`,
		`lxd.storage_pool(%[1]s, name = "` + pool + `", state = "absent")`,
		`lxd.network(%[1]s, name = "` + bridge + `", state = "absent")`,
	} {
		sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(call, lx))
	}

	// What the course does not own is neither changed nor deleted.
	lxc(t, "profile", "create", "theirs", "--project", labProject)
	t.Cleanup(func() { _ = exec.Command("lxc", "profile", "delete", "theirs", "--project", labProject).Run() })
	s, err := connect(t.Context(), connectIn{Project: labProject, Owner: "user.sidera-plugin-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disconnect(context.Background(), s) }()
	if _, err := s.reconcile(t.Context(), profileIn{Name: "theirs", State: "absent"}.want(), true); err == nil || !strings.Contains(err.Error(), "lacks user.sidera-plugin-test=yes") {
		t.Errorf("deleting a profile the course does not own: %v", err)
	}
}

// TestLabInstance runs a container and a virtual machine through every state,
// twice each: created running, stopped, started again until they answer, and
// deleted while running. The virtual machine is made from the Alpine image
// the machine has, if it has one.
func TestLabInstance(t *testing.T) {
	labSetup(t)
	const pool = "sidera-plugin-test"
	vm := ""
	for _, line := range strings.Split(lxc(t, "image", "list", "--project", "default", "-f", "csv", "-c", "ftd"), "\n") {
		if f := strings.Split(line, ","); len(f) == 3 && f[1] == "VIRTUAL-MACHINE" && strings.HasPrefix(f[2], "Alpine") {
			vm = f[0]
		}
	}
	t.Cleanup(func() {
		for _, args := range [][]string{
			{"delete", "-f", "c1", "--project", labProject},
			{"delete", "-f", "vm1", "--project", labProject},
			{"profile", "delete", "sptest", "--project", labProject},
			{"storage", "delete", pool},
		} {
			_ = exec.Command("lxc", args...).Run()
		}
	})
	lx := `lxd.connect(project = "` + labProject + `", owner = "user.sidera-plugin-test")`
	calls := []string{
		`lxd.storage_pool(%[1]s, name = "` + pool + `", driver = "dir")`,
		`lxd.profile(%[1]s, name = "sptest", devices = {"root": {"type": "disk", "path": "/", "pool": "` + pool + `", "size": "4GiB"}})`,
		`lxd.instance(%[1]s, name = "c1", image = "images:alpine/3.23", profiles = ["sptest"], config = {"limits.cpu": "1"})`,
		`lxd.instance(%[1]s, name = "c1", state = "stopped")`,
		`lxd.instance(%[1]s, name = "c1", config = {"limits.cpu": "2"}, wait_agent = True)`,
		`lxd.instance(%[1]s, name = "c1", state = "absent")`,
	}
	if vm != "" {
		calls = append(calls,
			`lxd.instance(%[1]s, name = "vm1", type = "virtual-machine", image = "`+vm+`", profiles = ["sptest"], config = {"security.secureboot": "false", "limits.cpu": "1", "limits.memory": "1GiB"}, wait_agent = True)`,
			"in vm1: echo kept >/root/written", // and not synced: only a shutdown has it on the disk for sure
			`lxd.instance(%[1]s, name = "vm1", type = "virtual-machine", state = "stopped")`,
			`lxd.instance(%[1]s, name = "vm1", type = "virtual-machine", wait_agent = True)`,
			"in vm1: grep -qx kept /root/written",
			`lxd.instance(%[1]s, name = "vm1", type = "virtual-machine", state = "off")`,
			`lxd.instance(%[1]s, name = "vm1", type = "virtual-machine", wait_agent = True)`,
			`lxd.instance(%[1]s, name = "vm1", type = "virtual-machine", state = "absent")`,
		)
	} else {
		t.Log("no Alpine image for virtual machines here: the container only")
	}
	for _, call := range calls {
		if script, ok := strings.CutPrefix(call, "in vm1: "); ok {
			lxc(t, "exec", "vm1", "--project", labProject, "--", "sh", "-c", script)
			continue
		}
		start := time.Now()
		sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(call, lx))
		t.Logf("%s: %s", strings.SplitN(call, ",", 3)[1], time.Since(start).Round(time.Second))
	}
}

// TestLabInside covers snapshots, restore, exec, files and lxd.object on a
// container, and exec through the agent of a virtual machine when the
// machine has an Alpine image for one.
func TestLabInside(t *testing.T) {
	labSetup(t)
	const pool = "sidera-plugin-test"
	vm := ""
	for _, line := range strings.Split(lxc(t, "image", "list", "--project", "default", "-f", "csv", "-c", "ftd"), "\n") {
		if f := strings.Split(line, ","); len(f) == 3 && f[1] == "VIRTUAL-MACHINE" && strings.HasPrefix(f[2], "Alpine") {
			vm = f[0]
		}
	}
	t.Cleanup(func() {
		for _, args := range [][]string{
			{"delete", "-f", "c1", "--project", labProject},
			{"delete", "-f", "vm1", "--project", labProject},
			{"network", "acl", "delete", "sptest-acl"},
			{"profile", "delete", "sptest", "--project", labProject},
			{"storage", "delete", pool},
		} {
			_ = exec.Command("lxc", args...).Run()
		}
	})
	t.Setenv("LXD_PLUGIN_TEST_TOKEN", "s3cret")
	lx := `lxd.connect(project = "` + labProject + `", owner = "user.sidera-plugin-test")`
	for _, call := range []string{
		`lxd.storage_pool(%[1]s, name = "` + pool + `", driver = "dir")`,
		`lxd.profile(%[1]s, name = "sptest", devices = {"root": {"type": "disk", "path": "/", "pool": "` + pool + `", "size": "4GiB"}})`,
		`lxd.instance(%[1]s, name = "c1", image = "images:alpine/3.23", profiles = ["sptest"], wait_agent = True)`,
		`lxd.snapshot(%[1]s, instance = "c1", name = "clean")`,
		`lxd.file_put(%[1]s, instance = "c1", path = "/etc/motd", data = "hello\n", mode = "0600")`,
		`lxd.file_put(%[1]s, instance = "c1", path = "/root/token", secret_data = secret("env:LXD_PLUGIN_TEST_TOKEN"))`,
		`lxd.object(%[1]s, path = "network-acls", name = "sptest-acl", body = json.encode({"description": "lab", "egress": [{"action": "allow", "state": "enabled"}]}))`,
		`lxd.object(%[1]s, path = "network-acls", name = "sptest-acl", body = json.encode({"description": "lab, changed"}))`,
		`lxd.object(%[1]s, path = "network-acls", name = "sptest-acl", state = "absent")`,
	} {
		sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(call, lx))
	}

	s, err := connect(t.Context(), connectIn{Project: labProject, Owner: "user.sidera-plugin-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = disconnect(context.Background(), s) }()
	ctx := sdk.Ctx{Context: t.Context()}
	got, err := fileGet(ctx, s, fileGetIn{Instance: "c1", Path: "/etc/motd", MaxBytes: 1 << 20})
	if err != nil || got.Content != "hello\n" || got.Mode != "0600" {
		t.Errorf("file_get: %+v, %v", got, err)
	}
	out, err := execute(ctx, s, execIn{Instance: "c1", Argv: []string{"sh", "-c", `cat /root/token; echo "$T" >&2; exit 4`},
		SecretEnv: map[string]sdk.Secret{"T": sdk.Secret("env-secret")}, MaxOutput: 1 << 20}, sdk.Plan[execOut]{})
	if err != nil || out.RC != 4 || out.Stdout != "s3cret" || out.Stderr != "env-secret\n" {
		t.Errorf("exec: %+v, %v", out, err)
	}
	if logs := lxc(t, "query", "/1.0/instances/c1/logs/exec-output?project="+labProject); strings.Contains(logs, "exec_") {
		t.Errorf("logs of exec left: %s", logs)
	}
	if _, err := restore(ctx, s, restoreIn{Instance: "c1", Snapshot: "clean"}, sdk.Plan[doneOut]{}); err != nil {
		t.Fatal(err)
	}
	if _, err := fileGet(ctx, s, fileGetIn{Instance: "c1", Path: "/root/token", MaxBytes: 100}); kind(err) != "not_found" {
		t.Errorf("after restore: %v", err)
	}
	sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(`lxd.snapshot(%s, instance = "c1", name = "clean", state = "absent")`, lx))

	if vm == "" {
		t.Log("no Alpine image for virtual machines here: the container only")
		return
	}
	sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(`lxd.instance(%s, name = "vm1", type = "virtual-machine", image = %q, profiles = ["sptest"], config = {"security.secureboot": "false", "limits.memory": "1GiB"}, wait_agent = True)`, lx, vm))
	out, err = execute(ctx, s, execIn{Instance: "vm1", Argv: []string{"cat", "/etc/hostname"}, MaxOutput: 1 << 20}, sdk.Plan[execOut]{})
	if err != nil || out.RC != 0 || out.Stdout != "vm1\n" {
		t.Errorf("exec in the VM: %+v, %v", out, err)
	}
}

// TestLabFleet lists a container with sshd through the fleet source, then
// logs in over SSH accepting only the host keys the source read through
// LXD: no known_hosts, no trust on first use.
func TestLabFleet(t *testing.T) {
	labSetup(t)
	const pool, network = "sidera-plugin-test", "sptest-net"
	t.Cleanup(func() {
		for _, args := range [][]string{
			{"delete", "-f", "fc1", "--project", labProject},
			{"storage", "delete", pool},
			{"network", "delete", network},
		} {
			_ = exec.Command("lxc", args...).Run()
		}
	})
	lxc(t, "storage", "create", pool, "dir")
	lxc(t, "network", "create", network, "ipv4.address=10.245.77.1/24", "ipv4.nat=true", "ipv6.address=none")
	lxc(t, "launch", "images:alpine/3.23", "fc1", "--project", labProject, "--storage", pool, "--network", network,
		"-c", "user.sidera-plugin-test=yes", "-c", "user.sidera.user=deploy", "-c", "user.sidera.groups=lab")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	authorized, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	in := fleetIn{Project: labProject, Select: "user.sidera-plugin-test", HostKeys: true}
	var f *sdk.Fleet
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(2 * time.Second) {
		if f, err = list(t.Context(), in); err == nil && len(f.Hosts) == 1 && f.Hosts[0].Address != "" || time.Now().After(deadline) {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Hosts) != 1 || f.Hosts[0].HostKeys != "" {
		t.Fatalf("before sshd: %+v", f.Hosts)
	}
	lxc(t, "exec", "fc1", "--project", labProject, "--", "sh", "-ec", `apk add -q --no-cache openssh
ssh-keygen -A
adduser -D deploy
echo 'deploy:*' | chpasswd -e
install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
echo '`+strings.TrimSpace(string(ssh.MarshalAuthorizedKey(authorized)))+`' > /home/deploy/.ssh/authorized_keys
chown deploy:deploy /home/deploy/.ssh/authorized_keys
/usr/sbin/sshd`)
	if f, err = list(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	h := f.Hosts[0]
	t.Logf("%+v", h)
	if h.Name != "fc1" || h.User != "deploy" || !strings.HasPrefix(h.Address, "10.245.77.") || strings.Join(h.Groups, ",") != "lab,default,container" || h.Vars["lxd_os"] != "Alpine" {
		t.Errorf("host %+v", h)
	}
	var keys []ssh.PublicKey
	for _, line := range strings.Split(h.HostKeys, "\n") {
		k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			t.Fatalf("host key %q: %v", line, err)
		}
		keys = append(keys, k)
	}
	if len(keys) < 2 {
		t.Fatalf("keys %q", h.HostKeys)
	}
	only := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		for _, k := range keys {
			if bytes.Equal(k.Marshal(), key.Marshal()) {
				return nil
			}
		}
		return fmt.Errorf("not a key the fleet source read: %s", ssh.FingerprintSHA256(key))
	}
	c, err := ssh.Dial("tcp", net.JoinHostPort(h.Address, "22"), &ssh.ClientConfig{User: h.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: only, Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	sess, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := sess.Output("id -un"); err != nil || strings.TrimSpace(string(out)) != "deploy" {
		t.Errorf("ssh: %q %v", out, err)
	}
}
