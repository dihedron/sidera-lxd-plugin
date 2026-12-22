package version

import (
	"context"
	"io"
	"log/slog"
	"os"

	"github.com/dihedron/sidereal-lxd-plugin/pkg/metadata"
	"github.com/dihedron/sidereal/pkg/semver"
)

// Version is the command that prints information about the application
// or plugin to the console; it supports both compact and verbose mode.
type Version struct {
	// Verbose is the flag that indicates whether to print verbose information about the application.
	Verbose bool `short:"v" long:"verbose" description:"Print verbose information about the application."`
	// CheckForUpdates asks GitHub whether a newer release exists; without it,
	// the version command makes no network call.
	CheckForUpdates bool `short:"u" long:"check-for-updates" description:"Ask GitHub for the latest release and say if it is newer."`

	out io.Writer // os.Stdout, unless a test says otherwise
}

// Execute is the real implementation of the Version command.
func (cmd *Version) Execute(args []string) error {
	slog.Debug("running version command")
	out := cmd.out
	if out == nil {
		out = os.Stdout
	}
	var available, latestVersion string
	if cmd.CheckForUpdates {
		v, err := latest(context.Background())
		if err != nil {
			slog.Warn("the check for updates failed", "error", err)
			latestVersion = "unknown (" + err.Error() + ")"
		} else {
			latestVersion = v.String()
			if cur, err := semver.ParseVersion(metadata.Version); err == nil && v.Compare(cur) > 0 {
				available = latestVersion
			}
		}
	}
	if cmd.Verbose {
		metadata.PrintFull(out, latestVersion)
	} else {
		metadata.Print(out, available)
	}
	slog.Debug("command done")
	return nil
}
