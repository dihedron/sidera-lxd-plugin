package lxd

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dihedron/sidera/pkg/sdk"
)

// fleetFake has a running container with keys, a running VM without, a
// stopped container and a running one that is not selected.
func fleetFake() *fake {
	f := newFake()
	f.objects["/1.0/instances/c1"] = map[string]any{"status_code": 103, "type": "container", "architecture": "x86_64", "profiles": []string{"default", "web"},
		"expanded_config": map[string]string{"user.lab": "yes", "user.sidera.groups": "db, web,", "user.sidera.var.env": "prod", "image.os": "Alpine", "image.release": "3.20"}}
	f.objects["/1.0/instances/v1"] = map[string]any{"status_code": 103, "type": "virtual-machine", "architecture": "x86_64", "profiles": []string{"default"},
		"expanded_config": map[string]string{"user.lab": "yes", "user.sidera.user": "root", "user.sidera.port": "2222", "user.sidera.become": "doas"}}
	f.objects["/1.0/instances/s1"] = map[string]any{"status_code": 102, "type": "container", "expanded_config": map[string]string{"user.lab": "yes"}}
	f.objects["/1.0/instances/x1"] = map[string]any{"status_code": 103, "type": "container"}
	f.dirs["/1.0/instances/c1:/etc/ssh"] = true
	for name, content := range map[string]string{
		"ssh_host_ed25519_key.pub": "ssh-ed25519 AAAAed c1\n",
		"ssh_host_rsa_key.pub":     "ssh-rsa AAAArsa c1\n",
		"ssh_host_dsa_key.pub":     "ssh-dss AAAAdss c1\n",
		"ssh_host_ed25519_key":     "PRIVATE",
		"moduli":                   "x",
	} {
		f.files["/1.0/instances/c1:/etc/ssh/"+name] = fakeFile{content: content, mode: 0o644}
	}
	return f
}

func TestFleetSource(t *testing.T) {
	f := fleetFake()
	in := fleetIn{Socket: f.unix(t), Project: "lab", Select: "user.lab", User: "deploy", Become: "sudo", HostKeys: true}
	want := &sdk.Fleet{
		Groups: []sdk.FleetGroup{{Name: "container"}, {Name: "db"}, {Name: "default"}, {Name: "virtual-machine"}, {Name: "web"}},
		Hosts: []sdk.FleetHost{
			{Name: "c1", Address: "10.0.0.5", User: "deploy", Become: "sudo", Groups: []string{"db", "web", "default", "container"},
				Vars:     map[string]any{"env": "prod", "lxd_project": "lab", "lxd_type": "container", "lxd_architecture": "x86_64", "lxd_os": "Alpine", "lxd_release": "3.20"},
				HostKeys: "ssh-ed25519 AAAAed c1\nssh-rsa AAAArsa c1"},
			{Name: "v1", Address: "10.0.0.5", Port: 2222, User: "root", Become: "doas", Groups: []string{"default", "virtual-machine"},
				Vars: map[string]any{"lxd_project": "lab", "lxd_type": "virtual-machine", "lxd_architecture": "x86_64", "lxd_os": "", "lxd_release": ""}},
		},
	}
	for i := range 2 { // the same answer twice
		got, err := list(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("pass %d:\n got %+v\nwant %+v", i, got, want)
		}
	}
	// a project that does not exist yet has no instances: a course makes it
	missing := in
	missing.Project = "nolab"
	if got, err := list(t.Context(), missing); err != nil || len(got.Hosts) != 0 || len(got.Groups) != 0 {
		t.Errorf("missing project: %+v %v", got, err)
	}
	// no keys when asked for none; every running instance without select
	in.HostKeys, in.Select = false, ""
	got, err := list(t.Context(), in)
	if err != nil || len(got.Hosts) != 3 || got.Hosts[0].HostKeys != "" || got.Hosts[2].Name != "x1" {
		t.Errorf("%+v %v", got, err)
	}
	// a stopped instance has no address, unless it says one: it is a host
	// that cannot be reached, not a fleet that fails
	in.Status = []string{"stopped"}
	if got, err := list(t.Context(), in); err != nil || len(got.Hosts) != 1 || got.Hosts[0].Address != "" ||
		!strings.Contains(got.Hosts[0].Unreachable, "no global IPv4 address") {
		t.Errorf("stopped: %+v %v", got, err)
	}
	f.objects["/1.0/instances/s1"].(map[string]any)["expanded_config"] = map[string]string{"user.sidera.address": "s1.lab"}
	if got, err := list(t.Context(), in); err != nil || len(got.Hosts) != 1 || got.Hosts[0].Address != "s1.lab" {
		t.Errorf("stopped with an address: %+v %v", got, err)
	}
}

func TestFleetSourceRefusals(t *testing.T) {
	for key, want := range map[string]string{
		"user.sidera.port=0":           `user.sidera.port "0": want a port`,
		"user.sidera.port=ssh":         `user.sidera.port "ssh": want a port`,
		"user.sidera.var.a-b=1":        "must be an identifier",
		"user.sidera.var.lxd_os=Linux": "the plugin's",
	} {
		f := fleetFake()
		k, v, _ := strings.Cut(key, "=")
		f.objects["/1.0/instances/c1"].(map[string]any)["expanded_config"].(map[string]string)[k] = v
		if _, err := list(t.Context(), fleetIn{Socket: f.unix(t), Project: "lab"}); kind(err) != "invalid_argument" || !strings.Contains(err.Error(), "instance c1: ") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", key, err)
		}
	}
	f := fleetFake()
	if _, err := list(t.Context(), fleetIn{Socket: f.unix(t), Project: "lab", Select: "lab"}); kind(err) != "invalid_argument" {
		t.Errorf("select: %v", err)
	}
	f.files["/1.0/instances/c1:/etc/ssh/ssh_host_big_key.pub"] = fakeFile{content: strings.Repeat("k", maxKeyFile+1)}
	if _, err := list(t.Context(), fleetIn{Socket: f.unix(t), Project: "lab", HostKeys: true}); kind(err) != "precondition" || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("a big key file: %v", err)
	}
	// /etc/ssh that is not a directory has no keys to give
	g := fleetFake()
	delete(g.dirs, "/1.0/instances/c1:/etc/ssh")
	g.files["/1.0/instances/c1:/etc/ssh"] = fakeFile{content: "x"}
	if got, err := list(t.Context(), fleetIn{Socket: g.unix(t), Project: "lab", HostKeys: true}); err != nil || got.Hosts[0].HostKeys != "" {
		t.Errorf("/etc/ssh a file: %+v %v", got, err)
	}
	f.broken = true
	if _, err := list(t.Context(), fleetIn{Socket: f.unix(t), Project: "lab"}); err == nil {
		t.Error("a broken LXD")
	}
}

// A read of LXD's that fails now and then is tried again; one that keeps
// failing fails the fleet, naming the instance.
func TestFleetSourceFlakyFiles(t *testing.T) {
	f := fleetFake()
	in := fleetIn{Socket: f.unix(t), Project: "lab", Select: "user.lab", User: "deploy", HostKeys: true}
	f.flaky = 2
	got, err := list(t.Context(), in)
	if err != nil || got.Hosts[0].HostKeys != "ssh-ed25519 AAAAed c1\nssh-rsa AAAArsa c1" {
		t.Fatalf("flaky reads: %v, %+v", err, got)
	}
	f.flaky = 100
	if _, err := list(t.Context(), in); kind(err) != "lxd" || !strings.Contains(err.Error(), "in instance c1") {
		t.Fatalf("failing reads: %v", err)
	}
}
