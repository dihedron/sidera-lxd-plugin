// Package lxd is the plugin: the namespace lxd and its operations, which
// .specs/sidera-lxd-plugin.md in sidera's repository describes.
package lxd

import (
	"github.com/dihedron/sidera-lxd-plugin/pkg/metadata"
	"github.com/dihedron/sidera/pkg/sdk"
)

// Plugin is what sidera loads. Its name and version are the ones that
// "sidera plugin install lxd@VERSION FILE" checks: MAJOR.MINOR.PATCH, so
// without the suffix of a snapshot build.
func Plugin() *sdk.Plugin {
	return &sdk.Plugin{
		Name:    "lxd",
		Version: metadata.VersionMajor + "." + metadata.VersionMinor + "." + metadata.VersionPatch,
		Sidera:  "[0.13.0,)",
		Doc:     "Manages LXD: projects, networks, storage, profiles, instances and snapshots.",
		Fleet:   sdk.FleetList[fleetIn](list),
		Namespaces: []sdk.Namespace{{
			Name: "lxd",
			Connect: sdk.Endpoint[*session, connectIn]{
				Doc:        "An LXD, through its Unix socket or over HTTPS, in one project",
				Connect:    connect,
				Disconnect: disconnect,
			},
			Operations: append([]sdk.Operation{
				reader("info", "Read an object: a project, network, storage pool or volume, profile or instance", info),
				reader("query", "Read any path of the API with GET", query),
				object[projectIn]("project", "Keep a project as the course says, or absent"),
				object[networkIn]("network", "Keep a network as the course says, or absent"),
				object[storagePoolIn]("storage_pool", "Keep a storage pool as the course says, or absent"),
				object[storageVolumeIn]("storage_volume", "Keep a custom storage volume as the course says, or absent"),
				object[profileIn]("profile", "Keep a profile as the course says, or absent"),
				instanceOp(),
			}, insideOps()...),
		}},
	}
}

// reader is an operation that only looks: it never counts as a change.
func reader[In, Out any](name, doc string, f func(sdk.Ctx, *session, In) (Out, error)) sdk.Operation {
	look := func(ctx sdk.Ctx, s *session, in In) (sdk.Plan[Out], error) {
		out, err := f(ctx, s, in)
		return sdk.Plan[Out]{Out: out}, err
	}
	return sdk.APIOp[*session, In, Out]{Name: name, Doc: doc, Idempotent: true, Check: look, Fused: look}
}
