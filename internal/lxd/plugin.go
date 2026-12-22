// Package lxd is the plugin: the namespace lxd and its operations, which
// .specs/sidereal-lxd-plugin.md in sidereal's repository describes.
package lxd

import (
	"github.com/dihedron/sidereal-lxd-plugin/pkg/metadata"
	"github.com/dihedron/sidereal/pkg/sdk"
)

// Plugin is what sidereal loads. Its name and version are the ones that
// "sidereal plugin install lxd@VERSION FILE" checks: MAJOR.MINOR.PATCH, so
// without the suffix of a snapshot build.
func Plugin() *sdk.Plugin {
	return &sdk.Plugin{
		Name:    "lxd",
		Version: metadata.VersionMajor + "." + metadata.VersionMinor + "." + metadata.VersionPatch,
		Doc:     "Manages LXD: projects, networks, storage, profiles, instances and snapshots.",
		// shortcut: no operations yet; the plan of the spec adds them step by step
		Namespaces: []sdk.Namespace{},
	}
}
