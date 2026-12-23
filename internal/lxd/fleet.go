package lxd

import (
	"context"
	"maps"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	lxdclient "github.com/canonical/lxd/client"
	"github.com/canonical/lxd/shared/api"
	"github.com/dihedron/sidereal/pkg/sdk"
)

// The config keys an instance may carry to say how it is reached and
// grouped (spec §4.4 of sidereal-lxd-plugin.md).
const (
	keyAddress = "user.sidereal.address"
	keyPort    = "user.sidereal.port"
	keyUser    = "user.sidereal.user"
	keyBecome  = "user.sidereal.become"
	keyGroups  = "user.sidereal.groups"
	keyVar     = "user.sidereal.var."
	sshDir     = "/etc/ssh"
	maxKeyFile = 16 << 10
)

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

type fleetIn struct {
	Socket     string     `sidereal:"socket" doc:"the Unix socket of a local LXD; default: the snap's, then /var/lib/lxd/unix.socket"`
	URL        string     `sidereal:"url" doc:"https://HOST:PORT of a remote LXD, instead of the socket"`
	ClientCert sdk.Secret `sidereal:"client_cert" doc:"PEM certificate the remote LXD trusts"`
	ClientKey  sdk.Secret `sidereal:"client_key" doc:"its PEM private key"`
	ServerCert sdk.Secret `sidereal:"server_cert" doc:"PEM certificate of the remote LXD: the only one accepted"`
	Project    string     `sidereal:"project,default=default" doc:"the project whose instances are hosts"`
	Select     string     `sidereal:"select" doc:"a config key, such as user.sidereal-lab: only the instances where it is yes are hosts; default: every instance"`
	Status     []string   `sidereal:"status" doc:"the statuses of the instances that are hosts; default: Running"`
	User       string     `sidereal:"user" doc:"the login user of every host, unless the instance sets user.sidereal.user"`
	Become     string     `sidereal:"become" doc:"sudo or doas for every host, unless the instance sets user.sidereal.become"`
	HostKeys   bool       `sidereal:"host_keys,default=true" doc:"read each running instance's /etc/ssh/ssh_host_*_key.pub through LXD, so that SSH checks them strictly"`
}

// list is the fleet source: one host per instance of the project.
func list(ctx context.Context, in fleetIn) (*sdk.Fleet, error) {
	if in.Select != "" && !strings.HasPrefix(in.Select, "user.") {
		return nil, sdk.Errorf("invalid_argument", "select %q: want a key that starts with user.", in.Select)
	}
	status := in.Status
	if len(status) == 0 {
		status = []string{api.Running.String()}
	}
	s, err := connect(ctx, connectIn{Socket: in.Socket, URL: in.URL, ClientCert: in.ClientCert, ClientKey: in.ClientKey, ServerCert: in.ServerCert, Project: in.Project})
	if api.StatusErrorCheck(err, http.StatusNotFound) {
		// a project not made yet has no instances: the course that builds it
		// runs with an empty fleet, and a host it names is still unknown
		return &sdk.Fleet{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = disconnect(ctx, s) }()
	all, err := s.client(ctx).GetInstances(lxdclient.GetInstancesArgs{InstanceType: api.InstanceTypeAny})
	if err != nil {
		return nil, sdk.Errorf("lxd", "lxd at %s: project %s: instances: %v", s.where, s.project, err)
	}
	slices.SortFunc(all, func(a, b api.Instance) int { return strings.Compare(a.Name, b.Name) })
	f := &sdk.Fleet{}
	groups := map[string]bool{}
	for _, inst := range all {
		if in.Select != "" && inst.ExpandedConfig[in.Select] != "yes" {
			continue
		}
		if !slices.ContainsFunc(status, func(st string) bool { return strings.EqualFold(st, inst.StatusCode.String()) }) {
			continue
		}
		h, err := s.host(ctx, in, inst)
		if err != nil {
			return nil, err
		}
		for _, g := range h.Groups {
			groups[g] = true
		}
		f.Hosts = append(f.Hosts, h)
	}
	for _, g := range slices.Sorted(maps.Keys(groups)) {
		f.Groups = append(f.Groups, sdk.FleetGroup{Name: g})
	}
	return f, nil
}

// host is the host an instance makes.
func (s *session) host(ctx context.Context, in fleetIn, inst api.Instance) (sdk.FleetHost, error) {
	cfg := inst.ExpandedConfig
	bad := func(key, why string) error {
		return sdk.Errorf("invalid_argument", "instance %s: %s %q: %s", inst.Name, key, cfg[key], why)
	}
	h := sdk.FleetHost{Name: inst.Name, Address: cfg[keyAddress], User: in.User, Become: in.Become, Vars: map[string]any{
		"lxd_project":      s.project,
		"lxd_type":         inst.Type,
		"lxd_architecture": inst.Architecture,
		"lxd_os":           cfg["image.os"],
		"lxd_release":      cfg["image.release"],
	}}
	running := inst.StatusCode == api.Running
	if h.Address == "" && running {
		ipv4, _, err := s.addresses(ctx, "/1.0/instances/"+inst.Name)
		if err != nil {
			return h, err
		}
		h.Address = ipv4
	}
	if h.Address == "" {
		return h, sdk.Errorf("precondition", "instance %s: no global IPv4 address and no %s: is it still starting?", inst.Name, keyAddress)
	}
	if p := cfg[keyPort]; p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return h, bad(keyPort, "want a port, 1 to 65535")
		}
		h.Port = int32(n)
	}
	if u := cfg[keyUser]; u != "" {
		h.User = u
	}
	if b := cfg[keyBecome]; b != "" {
		h.Become = b
	}
	for _, g := range strings.Split(cfg[keyGroups], ",") {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(h.Groups, g) {
			h.Groups = append(h.Groups, g)
		}
	}
	for _, g := range append(slices.Clone(inst.Profiles), inst.Type) {
		if !slices.Contains(h.Groups, g) {
			h.Groups = append(h.Groups, g)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(cfg)) {
		name, ok := strings.CutPrefix(k, keyVar)
		if !ok {
			continue
		}
		switch {
		case !identifier.MatchString(name):
			return h, bad(k, "the name after "+keyVar+" must be an identifier")
		case strings.HasPrefix(name, "lxd_"):
			return h, bad(k, "names that start with lxd_ are the plugin's")
		}
		h.Vars[name] = cfg[k]
	}
	if in.HostKeys && running {
		keys, err := s.hostKeys(ctx, inst)
		if err != nil {
			return h, err
		}
		h.HostKeys = keys
	}
	return h, nil
}

// hostKeys reads the public host keys of a running instance through LXD's
// file API, never over the network SSH uses. A virtual machine whose agent
// does not answer has none to give: the host is then checked against
// known_hosts.
func (s *session) hostKeys(ctx context.Context, inst api.Instance) (string, error) {
	r, resp, err := s.client(ctx).GetInstanceFile(inst.Name, sshDir)
	switch {
	case api.StatusErrorCheck(err, http.StatusNotFound):
		return "", nil
	case err != nil && inst.Type == string(api.InstanceTypeVM):
		return "", nil // shortcut: any error of a VM counts as no agent, until LXD tells it apart
	case err != nil:
		return "", sdk.Errorf("lxd", "lxd at %s: read %s in instance %s: %v", s.where, sshDir, inst.Name, err)
	}
	if r != nil {
		_ = r.Close()
	}
	if resp.Type != "directory" {
		return "", nil
	}
	var keys []string
	for _, e := range slices.Sorted(slices.Values(resp.Entries)) {
		if ok, _ := path.Match("ssh_host_*_key.pub", e); !ok {
			continue
		}
		file, err := s.file(ctx, inst.Name, sshDir+"/"+e, maxKeyFile)
		if err != nil {
			return "", err
		}
		if file == nil {
			continue
		}
		if file.truncated {
			return "", sdk.Errorf("precondition", "instance %s: %s/%s is longer than %d bytes: not a public key", inst.Name, sshDir, e, maxKeyFile)
		}
		key := strings.TrimSpace(string(file.content))
		if strings.HasPrefix(key, "ssh-dss ") {
			continue // DSA: OpenSSH no longer offers it, and sidereal does not parse it
		}
		keys = append(keys, key)
	}
	return strings.Join(keys, "\n"), nil
}
