package lxd

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/dihedron/sidereal/pkg/sdk"
	"github.com/dihedron/sidereal/pkg/sdk/sdktest"
)

// Every kind is idempotent through the engine: created, changed, deleted.
func TestObjectsIdempotent(t *testing.T) {
	f := newFake()
	f.objects["/1.0/storage-pools/p"] = map[string]any{"name": "p", "driver": "dir", "config": map[string]string{"user.owner": "yes"}}
	lx := fmt.Sprintf("lxd.connect(socket = %q, project = \"lab\", owner = \"user.owner\")", f.unix(t))
	for _, call := range []string{
		`lxd.project(%s, name = "p1", config = {"limits.cpus": "2"}, features = {"images": False})`,
		`lxd.project(%s, name = "p1", config = {"limits.cpus": "4"}, description = "four")`,
		`lxd.project(%s, name = "p1", state = "absent")`,
		`lxd.network(%s, name = "br1", type = "bridge", config = {"ipv4.address": "10.9.0.1/24"})`,
		`lxd.network(%s, name = "br1", config = {"ipv4.nat": "true"})`,
		`lxd.storage_pool(%s, name = "p2", driver = "dir", source = "/srv/p2")`,
		`lxd.storage_volume(%s, pool = "p", name = "v", size = "1GiB")`,
		`lxd.storage_volume(%s, pool = "p", name = "v", size = "2GiB")`,
		`lxd.profile(%s, name = "small", config = {"limits.cpu": "1"}, devices = {"root": {"type": "disk", "path": "/", "pool": "p"}})`,
		`lxd.profile(%s, name = "small", devices = {"root": {"type": "disk", "path": "/", "pool": "p", "size": "5GiB"}})`,
		`lxd.profile(%s, name = "small", state = "absent")`,
	} {
		sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(call, lx))
	}
	f.asked(t, "POST /1.0/storage-pools/p/volumes/custom")
	f.asked(t, "GET /1.0/operations/op/wait")
	if b := f.look("/1.0/projects/p1"); b != nil {
		t.Errorf("project p1 is still there: %v", b)
	}
	net := f.look("/1.0/networks/br1")
	if c := net["config"].(map[string]any); c["user.owner"] != "yes" || c["ipv4.address"] != "10.9.0.1/24" || c["ipv4.nat"] != "true" {
		t.Errorf("network: %v", net)
	}
}

func newSession(t *testing.T, f *fake, owner string) *session {
	t.Helper()
	s, err := connect(t.Context(), connectIn{Socket: f.unix(t), Project: "lab", Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func kind(err error) string {
	var e *sdk.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

func TestObjectsCheckModeWritesNothing(t *testing.T) {
	f := newFake()
	s := newSession(t, f, "user.owner")
	p, err := s.reconcile(t.Context(), projectIn{Name: "new", State: "present", Config: map[string]string{"limits.cpus": "2"}, Features: map[string]bool{"images": false}}.want(), false)
	if err != nil || !p.Changed || !p.Out.Exists {
		t.Fatalf("%+v, %v", p, err)
	}
	for _, line := range []string{"+ project new", "+ config.features.images: false", "+ config.limits.cpus: 2", "+ config.user.owner: yes"} {
		if !strings.Contains(p.Diff, line+"\n") {
			t.Errorf("no %q in\n%s", line, p.Diff)
		}
	}
	for _, r := range f.requests {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("check mode sent %s", r)
		}
	}
}

func TestObjectsOwner(t *testing.T) {
	f := newFake()
	f.objects["/1.0/profiles/theirs"] = map[string]any{"name": "theirs", "config": map[string]string{"limits.cpu": "1"}}
	s := newSession(t, f, "user.owner")
	ctx := t.Context()

	// Reading what is already as asked is fine.
	if p, err := s.reconcile(ctx, profileIn{Name: "theirs", State: "present", Config: map[string]string{"limits.cpu": "1"}}.want(), true); err != nil || p.Changed {
		t.Errorf("unchanged: %+v, %v", p, err)
	}
	for _, in := range []profileIn{
		{Name: "theirs", State: "present", Config: map[string]string{"limits.cpu": "2"}},
		{Name: "theirs", State: "absent"},
	} {
		if _, err := s.reconcile(ctx, in.want(), true); kind(err) != "precondition" || !strings.Contains(err.Error(), "lacks user.owner=yes") {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if f.look("/1.0/profiles/theirs") == nil {
		t.Error("deleted what the course does not own")
	}
	// Without owner, the endpoint changes anything.
	if p, err := newSession(t, f, "").reconcile(ctx, profileIn{Name: "theirs", State: "absent"}.want(), true); err != nil || !p.Changed {
		t.Errorf("no owner: %+v, %v", p, err)
	}
}

func TestObjectsFixedAndExact(t *testing.T) {
	f := newFake()
	f.objects["/1.0/networks/br"] = map[string]any{"name": "br", "type": "bridge", "description": "d",
		"config": map[string]string{"user.owner": "yes", "ipv4.address": "10.0.0.1/24", "ipv4.nat": "true", "volatile.x": "1"}}
	s := newSession(t, f, "user.owner")
	ctx := t.Context()

	if _, err := s.reconcile(ctx, networkIn{Name: "br", State: "present", Type: "macvlan"}.want(), true); kind(err) != "precondition" || !strings.Contains(err.Error(), `type is "bridge", not "macvlan"`) {
		t.Errorf("type: %v", err)
	}
	p, err := s.reconcile(ctx, networkIn{Name: "br", State: "present", Exact: true, Config: map[string]string{"ipv4.address": "10.0.0.1/24"}}.want(), true)
	if err != nil || !p.Changed || p.Diff != "~ network br\n- config.ipv4.nat: true\n" {
		t.Fatalf("exact: %+v, %v", p, err)
	}
	o := f.look("/1.0/networks/br")
	c := o["config"].(map[string]any)
	if _, ok := c["ipv4.nat"]; ok || c["user.owner"] != "yes" || c["volatile.x"] != "1" || o["description"] != "d" {
		t.Errorf("after exact: %v", o)
	}
	f.asked(t, "PUT /1.0/networks/br?project=lab")
}

func TestObjectsRefusals(t *testing.T) {
	f := newFake()
	f.objects["/1.0/profiles/p"] = map[string]any{"name": "p", "config": map[string]string{"user.owner": "yes"}}
	s := newSession(t, f, "user.owner")
	ctx := t.Context()

	if _, err := s.reconcile(ctx, storagePoolIn{Name: "nodriver", State: "present"}.want(), true); kind(err) != "invalid_argument" || !strings.Contains(err.Error(), "driver") {
		t.Errorf("pool without driver: %v", err)
	}
	f.race = true
	if _, err := s.reconcile(ctx, profileIn{Name: "p", State: "present", Config: map[string]string{"a": "b"}}.want(), true); kind(err) != "concurrent_modification" {
		t.Errorf("race: %v", err)
	}
}

// An address asked as auto is the one LXD chose for it, unless there is none.
func TestSettled(t *testing.T) {
	want := map[string]string{"ipv6.address": "auto", "ipv4.address": "auto", "bridge.mtu": "auto", "ipv4.nat": "true"}
	got := settled(want, map[string]string{"ipv6.address": "fd42::1/64", "ipv4.address": "none", "bridge.mtu": "1500"})
	if !maps.Equal(got, map[string]string{"ipv6.address": "fd42::1/64", "ipv4.address": "auto", "bridge.mtu": "auto", "ipv4.nat": "true"}) {
		t.Errorf("settled: %v", got)
	}
	if want["ipv6.address"] != "auto" {
		t.Error("settled changed what the course asked")
	}
}
