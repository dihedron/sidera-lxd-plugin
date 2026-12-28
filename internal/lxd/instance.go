package lxd

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/canonical/lxd/shared/api"
	"github.com/dihedron/sidera/pkg/sdk"
)

type instanceIn struct {
	Name        string                       `sidera:"name,required" doc:"the name of the instance"`
	State       string                       `sidera:"state,enum=running|stopped|off|absent,default=running" doc:"running; stopped, after a shutdown; off, with the power cut; or absent, which cuts the power first"`
	Type        string                       `sidera:"type,enum=container|virtual-machine,default=container" doc:"container or virtual-machine; only the creation sets it"`
	Image       string                       `sidera:"image" doc:"needed to create the instance: an alias or a fingerprint, on the server of the endpoint, on server, or after images:, ubuntu: or ubuntu-daily:, as images:alpine/3.20; only the creation uses it"`
	Server      string                       `sidera:"server" doc:"the image server, such as https://images.lxd.canonical.com"`
	Protocol    string                       `sidera:"protocol,enum=simplestreams|lxd,default=simplestreams" doc:"the protocol of server"`
	Profiles    []string                     `sidera:"profiles" doc:"the profiles, in order; unset keeps those there are (at creation: default)"`
	Description *string                      `sidera:"description" doc:"the description; unset keeps the one there is"`
	Config      map[string]string            `sidera:"config" doc:"config keys to set; the others stay as they are unless exact"`
	Devices     map[string]map[string]string `sidera:"devices" doc:"devices of the instance itself (not of its profiles) to set, each whole"`
	Exact       bool                         `sidera:"exact" doc:"remove the config keys and devices the course does not give, except the owner key and LXD's volatile.* and image.*"`
	WaitAgent   bool                         `sidera:"wait_agent" doc:"once running, wait until the instance answers: for a virtual machine, until lxd-agent is up, so that exec and files work"`
}

// remotes are the image servers a course may name by a prefix, as lxc does.
var remotes = map[string]string{
	"images":       "https://images.lxd.canonical.com",
	"ubuntu":       "https://cloud-images.ubuntu.com/releases",
	"ubuntu-daily": "https://cloud-images.ubuntu.com/daily",
}

var fingerprint = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

// source is where the creation takes the image from.
func (in instanceIn) source() map[string]string {
	image, server := in.Image, in.Server
	if r, alias, ok := strings.Cut(image, ":"); ok && server == "" && remotes[r] != "" {
		image, server = alias, remotes[r]
	}
	src := map[string]string{"type": "image"}
	if server != "" {
		src["server"], src["protocol"] = server, in.Protocol
	}
	if fingerprint.MatchString(image) {
		src["fingerprint"] = image
	} else {
		src["alias"] = image
	}
	return src
}

func (in instanceIn) want() want {
	w := want{kind: "instance", collection: "/1.0/instances", name: in.Name, present: in.State != "absent", exact: in.Exact,
		description: in.Description, config: in.Config, devices: in.Devices, profiles: in.Profiles,
		fixed: []fixed{{arg: "type", field: "type", value: in.Type}},
		carry: []string{"architecture", "ephemeral", "stateful", "profiles"}}
	if w.devices == nil {
		w.devices = map[string]map[string]string{}
	}
	if in.Image == "" {
		w.uncreatable = "image: needed to create the instance"
	} else {
		w.extra = map[string]any{"source": in.source()}
		// shortcut: only a fingerprint is compared with the image of an
		// instance there is; an alias would need its own lookup on the server.
		if in.Server == "" && fingerprint.MatchString(in.Image) {
			w.fixed = append(w.fixed, fixed{arg: "image", field: "config.volatile.base_image", value: in.Image, prefix: true})
		}
	}
	return w
}

// instance keeps an instance as the course says: the object, then whether it
// runs.
// instanceOut is an instance and, when it runs, its addresses.
type instanceOut struct {
	Exists    bool                `sidera:"exists" doc:"the instance is there"`
	JSON      string              `sidera:"json,known_after_apply" doc:"the instance as LXD gives it, for json.decode"`
	IPv4      string              `sidera:"ipv4,known_after_apply" doc:"its first global IPv4 address, by interface name; empty when it has none yet"`
	Addresses map[string][]string `sidera:"addresses,known_after_apply" doc:"global addresses by interface, as the instance names them"`
}

func (s *session) instance(ctx context.Context, in instanceIn, write bool) (sdk.Plan[instanceOut], error) {
	p, err := s.keepInstance(ctx, in, write)
	out := sdk.Plan[instanceOut]{Changed: p.Changed, Diff: p.Diff, Out: instanceOut{Exists: p.Out.Exists, JSON: p.Out.JSON}}
	if err != nil || !p.Out.Exists || in.State != "running" {
		return out, err
	}
	out.Out.IPv4, out.Out.Addresses, err = s.addresses(ctx, "/1.0/instances/"+url.PathEscape(in.Name))
	return out, err
}

// addresses reads the global addresses of a running instance.
func (s *session) addresses(ctx context.Context, path string) (string, map[string][]string, error) {
	raw, _, err := s.read(ctx, path+"/state")
	if err != nil || raw == nil {
		return "", nil, err
	}
	var state struct {
		Network map[string]struct {
			Addresses []struct{ Family, Address, Scope string }
		}
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return "", nil, sdk.Errorf("lxd", "lxd at %s: %s/state: %v", s.where, path, err)
	}
	all := map[string][]string{}
	for name, n := range state.Network {
		for _, a := range n.Addresses {
			if a.Scope == "global" {
				all[name] = append(all[name], a.Address)
			}
		}
	}
	ipv4 := ""
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if ipv4 != "" {
			break
		}
		for _, a := range all[name] {
			if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() {
				ipv4 = a
				break
			}
		}
	}
	return ipv4, all, nil
}

// keepInstance keeps the object, then whether it runs.
func (s *session) keepInstance(ctx context.Context, in instanceIn, write bool) (sdk.Plan[objectOut], error) {
	w := in.want()
	path := w.collection + "/" + url.PathEscape(w.name)
	title := "instance " + w.name

	c, err := s.current(ctx, path)
	if err != nil {
		return sdk.Plan[objectOut]{}, err
	}
	if !w.present {
		// LXD deletes only a stopped instance.
		if c != nil && c.StatusCode != api.Stopped {
			if err := s.owns(title, *c); err != nil {
				return sdk.Plan[objectOut]{}, err
			}
			if write {
				if err := s.write(ctx, http.MethodPut, path+"/state", map[string]any{"action": "stop", "force": true}, ""); err != nil && !s.reached(ctx, path, false) {
					return sdk.Plan[objectOut]{}, fmt.Errorf("stop %s: %w", title, err)
				}
			}
		}
		return s.reconcile(ctx, w, write)
	}

	p, err := s.reconcile(ctx, w, write)
	if err != nil {
		return p, err
	}
	status := api.Stopped // as created
	if write || c != nil {
		if c, err = s.current(ctx, path); err != nil {
			return p, err
		}
		if c != nil {
			status = c.StatusCode
		}
	}
	running := status == api.Running || status == api.Ready
	if running != (in.State == "running") {
		if c != nil {
			if err := s.owns(title, *c); err != nil {
				return p, err
			}
		}
		action, show := "stop", "Stopped"
		change := map[string]any{"timeout": 60}
		switch in.State {
		case "running":
			action, show = "start", "Running"
		case "off":
			show = "Stopped, with the power cut"
			change = map[string]any{"force": true}
		}
		change["action"] = action
		if !p.Changed {
			p.Diff = "~ " + title + "\n"
		}
		p.Changed = true
		p.Diff += "- status: " + status.String() + "\n+ status: " + show + "\n"
		if write {
			if err := s.write(ctx, http.MethodPut, path+"/state", change, ""); err != nil && !s.reached(ctx, path, in.State == "running") {
				return p, fmt.Errorf("%s %s: %w", action, title, err)
			}
		}
	}
	if !write {
		return p, nil
	}
	if in.WaitAgent && in.State == "running" {
		again, err := s.answers(ctx, path, title)
		if err != nil {
			return p, fmt.Errorf("%s: %w", title, err)
		}
		if again {
			if !p.Changed {
				p.Diff = "~ " + title + "\n"
			}
			p.Changed = true
			p.Diff += "- status: Stopped\n+ status: Running\n"
		}
	}
	p.Out, err = s.get(ctx, path)
	return p, err
}

// reached tells whether an instance is running (or stopped) after a change
// of state failed: something else, such as boot.autostart when its host
// starts, may have made the same change meanwhile, and LXD then refuses
// ours ("The instance is already running").
func (s *session) reached(ctx context.Context, path string, running bool) bool {
	c, err := s.current(ctx, path)
	if err != nil || c == nil {
		return false
	}
	return (c.StatusCode == api.Running || c.StatusCode == api.Ready) == running
}

// current reads an instance, nil if there is none.
func (s *session) current(ctx context.Context, path string) (*current, error) {
	raw, _, err := s.read(ctx, path)
	if err != nil || raw == nil {
		return nil, err
	}
	var c current
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, sdk.Errorf("lxd", "lxd at %s: %s: %v", s.where, path, err)
	}
	if err := json.Unmarshal(raw, &c.raw); err != nil {
		return nil, sdk.Errorf("lxd", "lxd at %s: %s: %v", s.where, path, err)
	}
	return &c, nil
}

// poll is how often answers asks.
var poll = time.Second

// grace is how many polls in a row find an instance stopped before answers
// starts it again: one that reboots is stopped for a moment, until LXD starts
// it, which LXD can fail to do.
const grace = 30

// answers waits until the instance answers: LXD calls it ready, or it
// reports processes, which a virtual machine does through its agent only. An
// instance that stopped meanwhile is started again, once; again tells so.
func (s *session) answers(ctx context.Context, path, title string) (again bool, err error) {
	t := time.NewTicker(poll)
	defer t.Stop()
	stopped := 0
	for {
		c, ok, err := s.answering(ctx, path)
		switch {
		case ctx.Err() != nil:
			return again, sdk.Errorf("timeout", "waiting for the agent: %v", ctx.Err())
		case err != nil || ok:
			return again, err
		}
		if c == nil || c.StatusCode != api.Stopped {
			stopped = 0
		} else if stopped++; stopped == grace {
			if again {
				return again, sdk.Errorf("lxd", "stopped again after it was started a second time: its console may say why")
			}
			if err := s.owns(title, *c); err != nil {
				return again, err
			}
			if err := s.write(ctx, http.MethodPut, path+"/state", map[string]any{"action": "start", "timeout": 60}, ""); err != nil && !s.reached(ctx, path, true) {
				return again, fmt.Errorf("start it again: %w", err)
			}
			again, stopped = true, 0
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

func (s *session) answering(ctx context.Context, path string) (*current, bool, error) {
	c, err := s.current(ctx, path)
	if err != nil || (c != nil && c.StatusCode == api.Ready) {
		return c, err == nil, err
	}
	raw, _, err := s.read(ctx, path+"/state")
	var state struct{ Processes int64 }
	return c, err == nil && raw != nil && json.Unmarshal(raw, &state) == nil && state.Processes > 0, err
}

func instanceOp() sdk.Operation {
	return keep("instance", func(ctx context.Context, s *session, in instanceIn, write bool) (sdk.Plan[instanceOut], error) {
		return s.instance(ctx, in, write)
	})
}
