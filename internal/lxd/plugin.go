// Package lxd is the plugin: the namespace lxd and its operations, which
// .specs/sidera-lxd-plugin.md in sidera's repository describes.
package lxd

import (
	_ "embed" // the documentation of the operations
	"strings"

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
		Sidera:  "[0.17.0,)",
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
				reader("info", info),
				reader("query", query),
				object[projectIn]("project"),
				object[networkIn]("network"),
				object[storagePoolIn]("storage_pool"),
				object[storageVolumeIn]("storage_volume"),
				object[profileIn]("profile"),
				instanceOp(),
			}, insideOps()...),
		}},
	}
}

//go:embed docs/lxd.md
var docs string

// doc is the documentation of an operation: what follows its heading,
// "# lxd.NAME", in docs/lxd.md. It is in the format that sidera reads
// (.specs/sidera-language-server.md of sidera, §2).
func doc(name string) string {
	_, after, ok := strings.Cut("\n"+docs, "\n# lxd."+name+"\n")
	if !ok {
		panic("no documentation of lxd." + name) // a constant name: caught by the first test
	}
	d, _, _ := strings.Cut(after, "\n# ")
	return strings.TrimSpace(d)
}

// reader is an operation that only looks: it never counts as a change.
func reader[In, Out any](name string, f func(sdk.Ctx, *session, In) (Out, error)) sdk.Operation {
	return sdk.APIOp[*session, In, Out]{Name: name, Doc: doc(name), Effect: sdk.Reads, Check: func(ctx sdk.Ctx, s *session, in In) (sdk.Plan[Out], error) {
		out, err := f(ctx, s, in)
		return sdk.Plan[Out]{Out: out}, err
	}}
}
