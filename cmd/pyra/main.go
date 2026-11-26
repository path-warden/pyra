// Command pyra converts documentation into Open Knowledge Format bundles.
package main

import (
	"errors"
	"os"

	"github.com/chasedputnam/pyra/internal/cli"
)

// Version is set at build time via ldflags.
var version = "dev"

func main() {
	cli.SetVersion(version)
	if err := cli.Execute(); err != nil {
		var exit *cli.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}
		os.Exit(1)
	}
}
