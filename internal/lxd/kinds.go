package lxd

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"strconv"

	"github.com/dihedron/sidera/pkg/sdk"
)

type projectIn struct {
	Name        string            `sidera:"name,required" doc:"the name of the project"`
	State       string            `sidera:"state,enum=present|absent,default=present" doc:"present or absent"`
	Exact       bool              `sidera:"exact" doc:"remove the config keys the course does not give, except the owner key and LXD's volatile.*"`
	Description *string           `sidera:"description" doc:"the description; unset keeps the one there is"`
	Config      map[string]string `sidera:"config" doc:"config keys to set; the others stay as they are unless exact"`
	Features    map[string]bool   `sidera:"features" doc:"the features of the project, such as {\"images\": False}: only its creation sets them"`
}

type networkIn struct {
	Name        string            `sidera:"name,required" doc:"the name of the network"`
	State       string            `sidera:"state,enum=present|absent,default=present" doc:"present or absent"`
	Exact       bool              `sidera:"exact" doc:"remove the config keys the course does not give, except the owner key and LXD's volatile.*"`
	Description *string           `sidera:"description" doc:"the description; unset keeps the one there is"`
	Config      map[string]string `sidera:"config" doc:"config keys to set; the others stay as they are unless exact"`
	Type        string            `sidera:"type" doc:"bridge, macvlan, sriov, ovn or physical; only the creation sets it (LXD's default: bridge)"`
}

type storagePoolIn struct {
	Name        string            `sidera:"name,required" doc:"the name of the storage pool"`
	State       string            `sidera:"state,enum=present|absent,default=present" doc:"present or absent"`
	Exact       bool              `sidera:"exact" doc:"remove the config keys the course does not give, except the owner key and LXD's volatile.*"`
	Description *string           `sidera:"description" doc:"the description; unset keeps the one there is"`
	Config      map[string]string `sidera:"config" doc:"config keys to set; the others stay as they are unless exact"`
	Driver      string            `sidera:"driver" doc:"dir, zfs, btrfs, lvm, ceph...; needed to create the pool, and only the creation sets it"`
	Source      string            `sidera:"source" doc:"the disk, partition or directory of the pool; only the creation sets it"`
}

type storageVolumeIn struct {
	Pool        string            `sidera:"pool,required" doc:"the storage pool"`
	Name        string            `sidera:"name,required" doc:"the name of the volume"`
	State       string            `sidera:"state,enum=present|absent,default=present" doc:"present or absent"`
	Exact       bool              `sidera:"exact" doc:"remove the config keys the course does not give, except the owner key and LXD's volatile.*"`
	Description *string           `sidera:"description" doc:"the description; unset keeps the one there is"`
	Config      map[string]string `sidera:"config" doc:"config keys to set; the others stay as they are unless exact"`
	ContentType string            `sidera:"content_type,enum=filesystem|block,default=filesystem" doc:"filesystem or block; only the creation sets it"`
	Size        string            `sidera:"size" doc:"the size, such as 10GiB: the config key size"`
}

type profileIn struct {
	Name        string                       `sidera:"name,required" doc:"the name of the profile"`
	State       string                       `sidera:"state,enum=present|absent,default=present" doc:"present or absent"`
	Exact       bool                         `sidera:"exact" doc:"remove the config keys and devices the course does not give, except the owner key and LXD's volatile.*"`
	Description *string                      `sidera:"description" doc:"the description; unset keeps the one there is"`
	Config      map[string]string            `sidera:"config" doc:"config keys to set; the others stay as they are unless exact"`
	Devices     map[string]map[string]string `sidera:"devices" doc:"devices to set, each whole, such as {\"root\": {\"type\": \"disk\", \"path\": \"/\", \"pool\": \"default\"}}"`
}

func (in projectIn) want() want {
	w := want{kind: "project", collection: "/1.0/projects", name: in.Name, present: in.State != "absent", exact: in.Exact, description: in.Description, config: in.Config}
	for _, k := range slices.Sorted(maps.Keys(in.Features)) {
		w.fixed = append(w.fixed, fixed{arg: "features." + k, field: "config.features." + k, value: strconv.FormatBool(in.Features[k])})
	}
	return w
}

func (in networkIn) want() want {
	return want{kind: "network", collection: "/1.0/networks", name: in.Name, present: in.State != "absent", exact: in.Exact, description: in.Description, config: in.Config,
		fixed: []fixed{{arg: "type", field: "type", value: in.Type}}}
}

func (in storagePoolIn) want() want {
	w := want{kind: "storage pool", collection: "/1.0/storage-pools", name: in.Name, present: in.State != "absent", exact: in.Exact, description: in.Description, config: in.Config,
		fixed: []fixed{{arg: "driver", field: "driver", value: in.Driver}, {arg: "source", field: "config.source", value: in.Source}}}
	if in.Driver == "" {
		w.uncreatable = "driver: needed to create the pool"
	}
	return w
}

func (in storageVolumeIn) want() want {
	config := in.Config
	if in.Size != "" {
		config = maps.Clone(config)
		if config == nil {
			config = map[string]string{}
		}
		config["size"] = in.Size
	}
	return want{kind: "storage volume", collection: "/1.0/storage-pools/" + url.PathEscape(in.Pool) + "/volumes/custom", name: in.Name, present: in.State != "absent", exact: in.Exact, description: in.Description, config: config,
		fixed: []fixed{{arg: "content_type", field: "content_type", value: in.ContentType}}, extra: map[string]any{"type": "custom"}}
}

func (in profileIn) want() want {
	devices := in.Devices
	if devices == nil {
		devices = map[string]map[string]string{}
	}
	return want{kind: "profile", collection: "/1.0/profiles", name: in.Name, present: in.State != "absent", exact: in.Exact, description: in.Description, config: in.Config, devices: devices}
}

// object is the operation that keeps one kind of object as the course says.
func object[In interface{ want() want }](name string) sdk.Operation {
	return keep(name, func(ctx context.Context, s *session, in In, write bool) (sdk.Plan[objectOut], error) {
		return s.reconcile(ctx, in.want(), write)
	})
}

// keep is an operation that ensures a state: f says what it would change, and with
// write changes it.
func keep[In, Out any](name string, f func(ctx context.Context, s *session, in In, write bool) (sdk.Plan[Out], error)) sdk.Operation {
	run := func(write bool) func(sdk.Ctx, *session, In) (sdk.Plan[Out], error) {
		return func(ctx sdk.Ctx, s *session, in In) (sdk.Plan[Out], error) { return f(ctx, s, in, write) }
	}
	return sdk.APIOp[*session, In, Out]{Name: name, Doc: doc(name), Effect: sdk.Ensures, Check: run(false), Fused: run(true)}
}
