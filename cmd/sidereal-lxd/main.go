// Command sidereal-lxd is the LXD plugin of sidereal. Started by sidereal, it
// serves the plugin protocol; started by a person, it answers its commands,
// such as version.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/dihedron/sidereal-lxd-plugin/internal/command"
	"github.com/dihedron/sidereal-lxd-plugin/internal/lxd"
	"github.com/dihedron/sidereal/pkg/sdk"
	"github.com/jessevdk/go-flags"
)

// Exit statuses of the command line, as sidereal's (its spec §11).
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 3
)

func main() {
	// sidereal sets the cookie of the handshake when it starts a plugin
	if os.Getenv(sdk.Handshake.MagicCookieKey) != "" {
		sdk.Serve(lxd.Plugin())
		return
	}
	os.Exit(run())
}

// run parses the command line and runs the command; it returns the exit
// status, so that cleanup runs before the process exits.
func run() int {
	defer cleanup()

	options := command.Commands{}
	_, err := flags.NewParser(&options, flags.HelpFlag|flags.PassDoubleDash).Parse()
	if err == nil {
		return exitOK
	}
	var flagsErr *flags.Error
	if errors.As(err, &flagsErr) {
		if flagsErr.Type == flags.ErrHelp {
			_, _ = fmt.Fprintln(os.Stdout, flagsErr.Message)
			return exitOK
		}
		_, _ = fmt.Fprintln(os.Stderr, err)
		return exitUsage
	}
	_, _ = fmt.Fprintln(os.Stderr, "sidereal-lxd:", err)
	return exitFailed
}
