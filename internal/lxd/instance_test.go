package lxd

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dihedron/sidera/pkg/sdk"
	"github.com/dihedron/sidera/pkg/sdk/sdktest"
)

// An instance goes through every state, twice each, through the engine.
func TestInstanceIdempotent(t *testing.T) {
	poll = time.Millisecond
	f := newFake()
	lx := fmt.Sprintf("lxd.connect(socket = %q, project = \"lab\", owner = \"user.owner\")", f.unix(t))
	for _, call := range []string{
		`lxd.instance(%s, name = "c1", image = "images:alpine/3.20", profiles = ["default"], config = {"limits.cpu": "1"})`,
		`lxd.instance(%s, name = "c1", state = "stopped")`,
		`lxd.instance(%s, name = "c1", config = {"limits.cpu": "2"}, wait_agent = True)`,
		`lxd.instance(%s, name = "c1", devices = {"data": {"type": "disk", "source": "/srv", "path": "/srv"}}, profiles = [])`,
		`lxd.instance(%s, name = "c1", state = "off")`,
		`lxd.instance(%s, name = "c1", state = "absent")`,
	} {
		sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(call, lx))
	}
	f.asked(t, "PUT /1.0/instances/c1/state?project=lab")
	if f.look("/1.0/instances/c1") != nil {
		t.Error("instance c1 is still there")
	}
}

// A change of state that something else made first is no failure; one that
// did not happen is.
func TestInstanceBeaten(t *testing.T) {
	f := newFake()
	lx := fmt.Sprintf("lxd.connect(socket = %q, project = \"lab\", owner = \"user.owner\")", f.unix(t))
	sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(`lxd.instance(%s, name = "c1", image = "images:alpine/3.20", state = "stopped")`, lx))
	f.beaten = true
	for _, state := range []string{"running", "stopped", "absent"} {
		sdktest.Idempotent(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(`lxd.instance(%s, name = "c1", state = %q)`, lx, state))
	}
	s := newSession(t, f, "user.owner")
	f.mu.Lock()
	f.beaten, f.refused = false, true
	f.mu.Unlock()
	if _, err := s.instance(sdk.Ctx{Context: t.Context()}, instanceIn{Name: "c1", Image: "images:alpine/3.20", State: "running"}, true); err == nil || !strings.Contains(err.Error(), "start instance c1") {
		t.Errorf("a refused start: %v", err)
	}
}

func TestInstanceSource(t *testing.T) {
	for _, c := range []struct {
		in   instanceIn
		want map[string]string
	}{
		{instanceIn{Image: "images:alpine/3.20", Protocol: "simplestreams"}, map[string]string{"type": "image", "alias": "alpine/3.20", "server": "https://images.lxd.canonical.com", "protocol": "simplestreams"}},
		{instanceIn{Image: "9258a31e2289"}, map[string]string{"type": "image", "fingerprint": "9258a31e2289"}},
		{instanceIn{Image: "debian/12", Server: "https://example.org", Protocol: "lxd"}, map[string]string{"type": "image", "alias": "debian/12", "server": "https://example.org", "protocol": "lxd"}},
		{instanceIn{Image: "mine:x"}, map[string]string{"type": "image", "alias": "mine:x"}},
	} {
		if got := c.in.source(); !maps.Equal(got, c.want) {
			t.Errorf("%+v: %v, want %v", c.in, got, c.want)
		}
	}
}

func TestInstanceRefusals(t *testing.T) {
	poll = time.Millisecond
	f := newFake()
	f.objects["/1.0/instances/vm"] = map[string]any{"name": "vm", "type": "virtual-machine", "status_code": 103,
		"config": map[string]string{"user.owner": "yes", "volatile.base_image": "9258a31e2289abcd"}}
	f.objects["/1.0/instances/theirs"] = map[string]any{"name": "theirs", "type": "container", "status_code": 103, "config": map[string]string{}}
	s := newSession(t, f, "user.owner")
	ctx := t.Context()

	for _, c := range []struct {
		in        instanceIn
		kind, has string
	}{
		{instanceIn{Name: "new", State: "running", Type: "container"}, "invalid_argument", "image: needed"},
		{instanceIn{Name: "vm", State: "running", Type: "container"}, "precondition", `type is "virtual-machine"`},
		{instanceIn{Name: "vm", State: "running", Type: "virtual-machine", Image: "1ddb98ec9752"}, "precondition", "image is"},
		{instanceIn{Name: "theirs", State: "stopped", Type: "container"}, "precondition", "lacks user.owner=yes"},
		{instanceIn{Name: "theirs", State: "absent", Type: "container"}, "precondition", "lacks user.owner=yes"},
	} {
		if _, err := s.instance(ctx, c.in, true); kind(err) != c.kind || !strings.Contains(err.Error(), c.has) {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
	// The same image, by a prefix of its fingerprint, is fine.
	if p, err := s.instance(ctx, instanceIn{Name: "vm", State: "running", Type: "virtual-machine", Image: "9258a31e2289"}, true); err != nil || p.Changed {
		t.Errorf("same image: %+v, %v", p, err)
	}
	if f.look("/1.0/instances/theirs")["status_code"] != float64(103) {
		t.Error("stopped what the course does not own")
	}
}

func TestInstanceCheckMode(t *testing.T) {
	f := newFake()
	f.objects["/1.0/instances/c"] = map[string]any{"name": "c", "type": "container", "status_code": 102, "config": map[string]string{"user.owner": "yes"}}
	s := newSession(t, f, "user.owner")
	p, err := s.instance(t.Context(), instanceIn{Name: "c", State: "running", Type: "container", Config: map[string]string{"limits.cpu": "1"}}, false)
	if err != nil || !p.Changed || p.Diff != "~ instance c\n+ config.limits.cpu: 1\n- status: Stopped\n+ status: Running\n" {
		t.Fatalf("%+v, %v", p, err)
	}
	p, err = s.instance(t.Context(), instanceIn{Name: "new", State: "running", Type: "container", Image: "images:alpine/3.20", Protocol: "simplestreams"}, false)
	if err != nil || !p.Changed || !strings.Contains(p.Diff, "+ source.alias: alpine/3.20\n") || !strings.HasSuffix(p.Diff, "- status: Stopped\n+ status: Running\n") {
		t.Fatalf("new: %+v, %v", p, err)
	}
	for _, r := range f.requests {
		if !strings.HasPrefix(r, "GET ") {
			t.Errorf("check mode sent %s", r)
		}
	}
}

// stopped is a shutdown with a time limit, off and absent cut the power, and an
// instance that is down is both stopped and off.
func TestInstanceStopsAndOff(t *testing.T) {
	for state, c := range map[string]struct{ stop, diff string }{
		"stopped": {"force=false timeout=60", "~ instance c\n- status: Running\n+ status: Stopped\n"},
		"off":     {"force=true timeout=0", "~ instance c\n- status: Running\n+ status: Stopped, with the power cut\n"},
		"absent":  {"force=true timeout=0", ""},
	} {
		f := newFake()
		f.objects["/1.0/instances/c"] = map[string]any{"name": "c", "type": "container", "status_code": 103, "config": map[string]string{"user.owner": "yes"}}
		s := newSession(t, f, "user.owner")
		in := instanceIn{Name: "c", State: state, Type: "container"}
		p, err := s.instance(t.Context(), in, true)
		if err != nil || !p.Changed || !slices.Equal(f.stops, []string{c.stop}) || c.diff != "" && p.Diff != c.diff {
			t.Errorf("%s: %+v, %v, %v", state, p, err, f.stops)
		}
		for _, again := range []string{state, "off", "stopped"} {
			if again != state && state == "absent" {
				break // it is gone
			}
			in.State = again
			if p, err := s.instance(t.Context(), in, true); err != nil || p.Changed || len(f.stops) != 1 {
				t.Errorf("%s, then %s: %+v, %v", state, again, p, err)
			}
		}
	}
}

func TestInstanceAnswers(t *testing.T) {
	poll = time.Millisecond
	f := newFake()
	f.objects["/1.0/instances/ready"] = map[string]any{"name": "ready", "status_code": 113}
	f.objects["/1.0/instances/silent"] = map[string]any{"name": "silent", "status_code": 110}
	s := newSession(t, f, "")
	if again, err := s.answers(t.Context(), "/1.0/instances/ready", "instance ready"); err != nil || again {
		t.Errorf("ready: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.answers(ctx, "/1.0/instances/silent", "instance silent"); kind(err) != "timeout" {
		t.Errorf("silent: %v", err)
	}
}

// A machine that stops while the operation waits for its agent is started
// again, once: LXD can fail to bring back one that reboots as it starts.
func TestInstanceStopsWhileWaiting(t *testing.T) {
	poll = time.Millisecond
	vm := instanceIn{Name: "vm", Image: "images:debian/12/cloud", State: "running", Type: "virtual-machine", Protocol: "simplestreams", WaitAgent: true}
	path := "/1.0/instances/vm"
	starts := func(f *fake) int {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := 0
		for _, r := range f.requests {
			if strings.HasPrefix(r, "PUT "+path+"/state") {
				n++
			}
		}
		return n
	}

	f := newFake()
	f.falls = 1
	s := newSession(t, f, "user.owner")
	p, err := s.instance(t.Context(), vm, true)
	if err != nil || !p.Changed || starts(f) != 2 || strings.Count(p.Diff, "+ status: Running\n") != 2 {
		t.Errorf("one fall: %+v, %v, %d starts", p, err, starts(f))
	}
	if p, err := s.instance(t.Context(), vm, true); err != nil || p.Changed || starts(f) != 2 {
		t.Errorf("then quiet: %+v, %v", p, err)
	}

	f = newFake()
	f.falls = 5
	s = newSession(t, f, "user.owner")
	if _, err := s.instance(t.Context(), vm, true); kind(err) != "lxd" || !strings.Contains(err.Error(), "instance vm: stopped again") || starts(f) != 2 {
		t.Errorf("many falls: %v, %d starts", err, starts(f))
	}

	// stopped by a reboot for less than the grace: left to LXD
	f = newFake()
	f.objects[path] = map[string]any{"name": "vm", "status_code": 102, "config": map[string]string{"user.owner": "yes"}}
	s = newSession(t, f, "user.owner")
	go func() {
		time.Sleep(5 * time.Millisecond)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.objects[path] = map[string]any{"name": "vm", "status_code": 103, "config": map[string]string{"user.owner": "yes"}}
	}()
	if again, err := s.answers(t.Context(), path, "instance vm"); err != nil || again || starts(f) != 0 {
		t.Errorf("a reboot: %v, %v, %d starts", again, err, starts(f))
	}

	// not the course's: never started
	f.objects[path] = map[string]any{"name": "vm", "status_code": 102, "config": map[string]string{}}
	if _, err := s.answers(t.Context(), path, "instance vm"); kind(err) != "precondition" || starts(f) != 0 {
		t.Errorf("theirs: %v, %d starts", err, starts(f))
	}

	// a start that LXD refuses is the error
	f.objects[path] = map[string]any{"name": "vm", "status_code": 102, "config": map[string]string{"user.owner": "yes"}}
	f.refused = true
	if _, err := s.answers(t.Context(), path, "instance vm"); kind(err) != "lxd" || !strings.Contains(err.Error(), "refused") {
		t.Errorf("refused: %v", err)
	}
}

// A running instance gives its global addresses; a stopped one none.
func TestInstanceAddresses(t *testing.T) {
	poll = time.Millisecond
	f := newFake()
	s, err := connect(t.Context(), connectIn{Socket: f.unix(t), Project: "lab", Owner: "user.owner"})
	if err != nil {
		t.Fatal(err)
	}
	in := instanceIn{Name: "c1", Image: "images:alpine/3.20", State: "running", Type: "container", Protocol: "simplestreams"}
	p, err := s.instance(t.Context(), in, true)
	want := map[string][]string{"enp5s0": {"10.0.0.5", "fd42::5"}, "enp6s0": {"fd42::6"}}
	if err != nil || p.Out.IPv4 != "10.0.0.5" || !maps.EqualFunc(p.Out.Addresses, want, slices.Equal) || !p.Out.Exists {
		t.Fatalf("%+v %v", p.Out.Addresses, err)
	}
	in.State = "stopped"
	if p, err = s.instance(t.Context(), in, true); err != nil || p.Out.IPv4 != "" || p.Out.Addresses != nil {
		t.Errorf("%+v %v", p.Out, err)
	}
}
