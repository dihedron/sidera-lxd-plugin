// Package command is the command line of sidereal-lxd, for a person: sidereal
// itself speaks to the plugin over the plugin protocol.
package command

import "github.com/dihedron/sidereal-lxd-plugin/internal/command/version"

// Commands is the set of top-level commands.
type Commands struct {
	Version version.Version `command:"version" description:"Show the version and exit"`
}
