package lxd

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/dihedron/sidera/pkg/sdk"
	"github.com/dihedron/sidera/pkg/sdk/sdktest"
)

func insideFake() *fake {
	f := newFake()
	f.objects["/1.0/instances/c"] = map[string]any{"name": "c", "type": "container", "status_code": 103, "config": map[string]string{"user.owner": "yes"}}
	f.objects["/1.0/instances/theirs"] = map[string]any{"name": "theirs", "type": "container", "status_code": 103, "config": map[string]string{}}
	return f
}

func TestInsideIdempotent(t *testing.T) {
	t.Setenv("LXD_PLUGIN_TEST_TOKEN", "s3cret")
	f := insideFake()
	lx := fmt.Sprintf("lxd.connect(socket = %q, project = \"lab\", owner = \"user.owner\")", f.unix(t))
	for _, call := range []string{
		`lxd.snapshot(%s, instance = "c", name = "clean")`,
		`lxd.snapshot(%s, instance = "c", name = "clean", state = "absent")`,
		`lxd.file_put(%s, instance = "c", path = "/etc/motd", data = "hello\n")`,
		`lxd.file_put(%s, instance = "c", path = "/etc/motd", data = "hello\n", mode = "0600", uid = 1000)`,
		`lxd.file_put(%s, instance = "c", path = "/etc/motd", data = "bye\n", mode = "0600", uid = 1000)`,
		`lxd.file_put(%s, instance = "c", path = "/root/token", secret_data = secret("env:LXD_PLUGIN_TEST_TOKEN"))`,
		`lxd.object(%s, path = "network-acls", name = "web", body = json.encode({"description": "web", "config": {"user.x": "1"}, "egress": [{"action": "allow", "state": "enabled"}]}))`,
		`lxd.object(%s, path = "network-acls", name = "web", body = json.encode({"config": {"user.x": "2"}}))`,
		`lxd.object(%s, path = "network-acls", name = "web", body = json.encode({"description": "no config"}))`,
		`lxd.object(%s, path = "network-acls", name = "web", state = "absent")`,
	} {
		sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(call, lx))
	}
	if got := f.files["/1.0/instances/c:/etc/motd"]; got.content != "bye\n" || got.mode != 0o600 || got.uid != 1000 {
		t.Errorf("motd: %+v", got)
	}
	if f.look("/1.0/network-acls/web") != nil {
		t.Error("the ACL is still there")
	}
}

func TestExec(t *testing.T) {
	f := insideFake()
	s := newSession(t, f, "user.owner")
	ctx := sdk.Ctx{Context: t.Context()}
	user := 1000
	out, err := execute(ctx, s, execIn{Instance: "c", Argv: []string{"echo", "hi"}, Env: map[string]string{"A": "1"},
		SecretEnv: map[string]sdk.Secret{"TOKEN": sdk.Secret("s3cret")}, User: &user, Cwd: "/tmp", MaxOutput: 1 << 20}, sdk.Plan[execOut]{})
	if err != nil || out.RC != 0 || out.Stdout != "echo hi" || !strings.Contains(out.Stderr, "TOKEN:s3cret") || out.Truncated {
		t.Errorf("%+v, %v", out, err)
	}
	if req := f.execs[0]; !req.RecordOutput || req.WaitForWS || req.Interactive || req.User != 1000 || req.Cwd != "/tmp" {
		t.Errorf("request: %+v", req)
	}
	out, err = execute(ctx, s, execIn{Instance: "c", Argv: []string{"false", "with", "words"}, MaxOutput: 5}, sdk.Plan[execOut]{})
	if err != nil || out.RC != 3 || out.Stdout != "false" || !out.Truncated {
		t.Errorf("false: %+v, %v", out, err)
	}
	// LXD fails the operation on 127 and 126; a script's status, all the same
	for argv0, rc := range map[string]int{"missing": 127, "noexec": 126} {
		out, err = execute(ctx, s, execIn{Instance: "c", Argv: []string{argv0, "x"}, MaxOutput: 100}, sdk.Plan[execOut]{})
		if err != nil || out.RC != rc || out.Stdout != argv0+" x" {
			t.Errorf("%s: %+v, %v", argv0, out, err)
		}
	}
	if _, err = execute(ctx, s, execIn{Instance: "c", Argv: []string{"gone"}, MaxOutput: 100}, sdk.Plan[execOut]{}); kind(err) != "lxd" {
		t.Errorf("a failed operation with no status: %v", err)
	}
	// a command that LXD could not report leaves its logs, as LXD does
	delete(f.logs, "/1.0/instances/c/logs/exec-output/exec_5.stdout")
	delete(f.logs, "/1.0/instances/c/logs/exec-output/exec_5.stderr")
	if len(f.logs) != 0 {
		t.Errorf("logs left: %v", f.logs)
	}
	for _, c := range []struct {
		in        execIn
		kind, has string
	}{
		{execIn{Instance: "c"}, "invalid_argument", "argv"},
		{execIn{Instance: "nosuch", Argv: []string{"x"}, SecretEnv: map[string]sdk.Secret{"T": sdk.Secret("s3cret")}}, "not_found", "nosuch"},
		{execIn{Instance: "theirs", Argv: []string{"x"}}, "precondition", "lacks user.owner=yes"},
		{execIn{Instance: "c", Argv: []string{"x"}, Group: new(-1)}, "invalid_argument", "not negative"},
	} {
		_, err := execute(ctx, s, c.in, sdk.Plan[execOut]{})
		if kind(err) != c.kind || !strings.Contains(err.Error(), c.has) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
}

func TestRestoreAndFiles(t *testing.T) {
	f := insideFake()
	f.objects["/1.0/instances/c/snapshots/clean"] = map[string]any{"name": "clean"}
	f.files["/1.0/instances/c:/etc/hostname"] = fakeFile{content: "c\n", mode: 0o644}
	s := newSession(t, f, "user.owner")
	ctx := sdk.Ctx{Context: t.Context()}

	if _, err := restore(ctx, s, restoreIn{Instance: "c", Snapshot: "clean"}, sdk.Plan[doneOut]{}); err != nil {
		t.Error(err)
	}
	f.asked(t, "PUT /1.0/instances/c?project=lab")
	if _, err := restore(ctx, s, restoreIn{Instance: "c", Snapshot: "nosuch"}, sdk.Plan[doneOut]{}); kind(err) != "not_found" {
		t.Errorf("no snapshot: %v", err)
	}
	if _, err := restore(ctx, s, restoreIn{Instance: "theirs", Snapshot: "clean"}, sdk.Plan[doneOut]{}); kind(err) != "precondition" {
		t.Errorf("not owned: %v", err)
	}

	got, err := fileGet(ctx, s, fileGetIn{Instance: "c", Path: "/etc/hostname", MaxBytes: 100})
	if err != nil || got.Content != "c\n" || got.Mode != "0644" {
		t.Errorf("file_get: %+v, %v", got, err)
	}
	for _, c := range []struct {
		in   fileGetIn
		kind string
	}{
		{fileGetIn{Instance: "c", Path: "/etc/hostname", MaxBytes: 1}, "precondition"},
		{fileGetIn{Instance: "c", Path: "/nosuch", MaxBytes: 1}, "not_found"},
		{fileGetIn{Instance: "c", Path: "etc/hostname", MaxBytes: 1}, "invalid_argument"},
	} {
		if _, err := fileGet(ctx, s, c.in); kind(err) != c.kind {
			t.Errorf("%+v: %v", c.in, err)
		}
	}

	data := "x"
	for _, c := range []struct {
		in   filePutIn
		kind string
	}{
		{filePutIn{Instance: "c", Path: "/a", Mode: "0644"}, "invalid_argument"},
		{filePutIn{Instance: "c", Path: "/a", Mode: "0644", Data: &data, SecretData: sdk.Secret("y")}, "invalid_argument"},
		{filePutIn{Instance: "c", Path: "/a", Mode: "999", Data: &data}, "invalid_argument"},
		{filePutIn{Instance: "c", Path: "a", Mode: "0644", Data: &data}, "invalid_argument"},
		{filePutIn{Instance: "theirs", Path: "/a", Mode: "0644", Data: &data}, "precondition"},
	} {
		if _, err := s.filePut(ctx, c.in, true); kind(err) != c.kind {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
	// A secret's diff says nothing of it.
	p, err := s.filePut(ctx, filePutIn{Instance: "c", Path: "/etc/hostname", Mode: "0644", SecretData: sdk.Secret("s3cret")}, false)
	if err != nil || !p.Changed || strings.Contains(p.Diff, "s3cret") {
		t.Errorf("secret diff: %+v, %v", p, err)
	}
}

// create_body goes into the creation only: an identity's certificate, which
// LXD gives back as tls_certificate, is no change on the next run.
func TestGenericCreateBody(t *testing.T) {
	f := insideFake()
	s := newSession(t, f, "")
	in := genericIn{Path: "auth/identities/tls", Name: "spire", Body: `{"groups": ["spire"]}`, Create: `{"certificate": "PEM", "groups": ["other"]}`, State: "present"}
	p, err := s.generic(t.Context(), in, true)
	if err != nil || !p.Changed {
		t.Fatalf("create: %+v, %v", p, err)
	}
	got := f.look("/1.0/auth/identities/tls/spire")
	if got["certificate"] != "PEM" || fmt.Sprint(got["groups"]) != "[spire]" {
		t.Errorf("created %v: body wins over create_body", got)
	}
	delete(f.objects["/1.0/auth/identities/tls/spire"].(map[string]any), "certificate")
	in.Create = `{"certificate": "OTHER"}`
	if p, err := s.generic(t.Context(), in, true); err != nil || p.Changed {
		t.Errorf("again: %+v, %v", p, err)
	}
	in.Create = "[1]"
	if _, err := s.generic(t.Context(), in, false); kind(err) != "invalid_argument" {
		t.Errorf("create_body [1]: %v", err)
	}
}

// A list is the same in any order (LXD sorts the permissions of a group),
// and a changed one replaces the old, as PUT does: LXD's PATCH of a group
// adds permissions instead.
func TestGenericLists(t *testing.T) {
	f := insideFake()
	f.objects["/1.0/auth/groups/g"] = map[string]any{"name": "g", "identities": map[string]any{"tls": []any{"fp"}},
		"permissions": []any{map[string]any{"entitlement": "a", "url": "/1.0"}, map[string]any{"entitlement": "b", "url": "/1.0"}}}
	s := newSession(t, f, "")
	in := genericIn{Path: "auth/groups", Name: "g", Body: `{"permissions": [{"entitlement": "b", "url": "/1.0"}, {"entitlement": "a", "url": "/1.0"}]}`, State: "present"}
	if p, err := s.generic(t.Context(), in, true); err != nil || p.Changed {
		t.Errorf("same list in another order: %+v, %v", p, err)
	}
	in.Body = `{"permissions": [{"entitlement": "c", "url": "/1.0"}]}`
	if p, err := s.generic(t.Context(), in, true); err != nil || !p.Changed {
		t.Fatalf("change: %+v, %v", p, err)
	}
	got := f.look("/1.0/auth/groups/g")
	if fmt.Sprint(got["permissions"]) != "[map[entitlement:c url:/1.0]]" || got["identities"] == nil {
		t.Errorf("after the change: %v", got)
	}
	for _, c := range []struct {
		want, have string
		ok         bool
	}{
		{`[1, 1, 2]`, `[2, 1, 1]`, true},
		{`[1, 1]`, `[1, 2]`, false},
		{`[1]`, `[1, 1]`, false},
		{`[1]`, `{}`, false},
	} {
		var w, h any
		_ = json.Unmarshal([]byte(c.want), &w)
		_ = json.Unmarshal([]byte(c.have), &h)
		if subset(w, h) != c.ok {
			t.Errorf("subset(%s, %s) != %v", c.want, c.have, c.ok)
		}
	}
}

func TestGenericRefusals(t *testing.T) {
	f := insideFake()
	f.objects["/1.0/network-acls/theirs"] = map[string]any{"name": "theirs", "config": map[string]string{}}
	s := newSession(t, f, "user.owner")
	for _, c := range []struct {
		in   genericIn
		kind string
	}{
		{genericIn{Path: "/1.0/network-acls", Name: "x", State: "present"}, "invalid_argument"},
		{genericIn{Path: "../x", Name: "x", State: "present"}, "invalid_argument"},
		{genericIn{Path: "network-acls?x=1", Name: "x", State: "present"}, "invalid_argument"},
		{genericIn{Path: "network-acls", Name: "x", Body: "[1]", State: "present"}, "invalid_argument"},
		{genericIn{Path: "network-acls", Name: "theirs", State: "absent"}, "precondition"},
		{genericIn{Path: "network-acls", Name: "theirs", Body: `{"description": "mine"}`, State: "present"}, "precondition"},
	} {
		if _, err := s.generic(t.Context(), c.in, true); kind(err) != c.kind {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
}

// subset holds for any JSON against itself, and never panics.
func FuzzSubset(f *testing.F) {
	f.Add(`{"a": {"b": [1, "x", null]}, "c": true}`, `{"a": {}}`)
	f.Add(`[]`, `null`)
	f.Fuzz(func(t *testing.T, a, b string) {
		x, err := body(a)
		if err != nil {
			return
		}
		if !subset(any(x), any(x)) {
			t.Errorf("%s is not a subset of itself", a)
		}
		if y, err := body(b); err == nil {
			_ = subset(any(x), any(y))
			_ = fields("+", y)
		}
	})
}

// A log of exec is read only under the instance it ran in.
func TestLogfileOutsideInstance(t *testing.T) {
	s := newSession(t, insideFake(), "")
	for _, log := range []string{"/1.0/instances/other/logs/x", "/1.0/instances/c/logs/../../../x", "/1.0/projects"} {
		if _, _, err := s.logfile(t.Context(), "/1.0/instances/c", log, 10); kind(err) != "lxd" || !strings.Contains(err.Error(), "outside") {
			t.Errorf("%s: %v", log, err)
		}
	}
}

// Every operation reports an LXD that fails, naming it, and changes nothing.
func TestBrokenLXD(t *testing.T) {
	f := insideFake()
	s := newSession(t, f, "user.owner")
	f.mu.Lock()
	f.broken = true
	f.mu.Unlock()
	ctx := sdk.Ctx{Context: t.Context()}
	data := "x"
	for name, call := range map[string]func() error{
		"info": func() error { _, err := info(ctx, s, infoIn{Kind: "instance", Name: "c"}); return err },
		"project": func() error {
			_, err := s.reconcile(ctx, projectIn{Name: "p", State: "present"}.want(), true)
			return err
		},
		"instance": func() error { _, err := s.instance(ctx, instanceIn{Name: "c", State: "running"}, true); return err },
		"snapshot": func() error {
			_, err := s.snapshot(ctx, snapshotIn{Instance: "c", Name: "s", State: "present"}, true)
			return err
		},
		"restore": func() error {
			_, err := restore(ctx, s, restoreIn{Instance: "c", Snapshot: "s"}, sdk.Plan[doneOut]{})
			return err
		},
		"exec": func() error {
			_, err := execute(ctx, s, execIn{Instance: "c", Argv: []string{"x"}}, sdk.Plan[execOut]{})
			return err
		},
		"file_put": func() error {
			_, err := s.filePut(ctx, filePutIn{Instance: "c", Path: "/a", Mode: "0644", Data: &data}, true)
			return err
		},
		"file_get": func() error { _, err := fileGet(ctx, s, fileGetIn{Instance: "c", Path: "/a", MaxBytes: 1}); return err },
		"object": func() error {
			_, err := s.generic(ctx, genericIn{Path: "network-acls", Name: "a", State: "present"}, true)
			return err
		},
		"answers": func() error { _, err := s.answers(ctx, "/1.0/instances/c", "instance c"); return err },
	} {
		if err := call(); kind(err) != "lxd" || !strings.Contains(err.Error(), "broken") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestInsideCheckMode(t *testing.T) {
	f := insideFake()
	f.objects["/1.0/instances/c/snapshots/old"] = map[string]any{"name": "old"}
	f.objects["/1.0/network-acls/web"] = map[string]any{"name": "web", "description": "d", "config": map[string]string{"user.owner": "yes"}}
	s := newSession(t, f, "user.owner")
	ctx := t.Context()
	for name, call := range map[string]func() (bool, string, error){
		"snapshot new": func() (bool, string, error) {
			p, err := s.snapshot(ctx, snapshotIn{Instance: "c", Name: "new", State: "present"}, false)
			return p.Changed, p.Diff, err
		},
		"snapshot gone": func() (bool, string, error) {
			p, err := s.snapshot(ctx, snapshotIn{Instance: "c", Name: "old", State: "absent"}, false)
			return p.Changed, p.Diff, err
		},
		"object new": func() (bool, string, error) {
			p, err := s.generic(ctx, genericIn{Path: "network-acls", Name: "new", Body: `{"description": "n"}`, State: "present"}, false)
			return p.Changed, p.Diff, err
		},
		"object change": func() (bool, string, error) {
			p, err := s.generic(ctx, genericIn{Path: "network-acls", Name: "web", Body: `{"description": "e"}`, State: "present"}, false)
			return p.Changed, p.Diff, err
		},
		"object gone": func() (bool, string, error) {
			p, err := s.generic(ctx, genericIn{Path: "network-acls", Name: "web", State: "absent"}, false)
			return p.Changed, p.Diff, err
		},
	} {
		if changed, diff, err := call(); err != nil || !changed || diff == "" {
			t.Errorf("%s: %v %q %v", name, changed, diff, err)
		}
	}
	if _, err := s.snapshot(ctx, snapshotIn{Instance: "theirs", Name: "s", State: "present"}, false); kind(err) != "precondition" {
		t.Errorf("snapshot of theirs: %v", err)
	}
	if _, err := s.snapshot(ctx, snapshotIn{Instance: "nosuch", Name: "s", State: "present"}, false); kind(err) != "not_found" {
		t.Errorf("snapshot of nosuch: %v", err)
	}
	for _, r := range f.requests {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("check mode sent %s", r)
		}
	}
}

func TestMalformedPaths(t *testing.T) {
	f := insideFake()
	s := newSession(t, f, "")
	if _, err := query(sdk.Ctx{Context: t.Context()}, s, queryIn{Path: "/1.0/%zz"}); kind(err) != "invalid_argument" {
		t.Errorf("query: %v", err)
	}
	if _, _, err := s.logfile(t.Context(), "/1.0/instances/c", "/1.0/instances/c/logs/exec-output/missing", 10); kind(err) != "lxd" || !strings.Contains(err.Error(), "404") {
		t.Errorf("missing log: %v", err)
	}
}

// A command that only looks never counts as a change.
func TestExecQuery(t *testing.T) {
	f := insideFake()
	s := newSession(t, f, "user.owner")
	p, err := execQuery(sdk.Ctx{Context: t.Context()}, s, execIn{Instance: "c", Argv: []string{"cloud-init", "status"}, MaxOutput: 1 << 20})
	if err != nil || p.Changed || p.Out.Stdout != "cloud-init status" || len(f.execs) != 1 {
		t.Errorf("%+v, %v", p, err)
	}
}
