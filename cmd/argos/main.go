// Command argos watches the disk, services, databases and job queues of a project.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/cli"
)

func main() {
	err := cli.Run(os.Args[1:])
	var status cli.Status
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
	case errors.As(err, &status):
		os.Exit(check.Level(status).ExitCode())
	default:
		fmt.Fprintln(os.Stderr, "argos:", err)
		// Failing to look is not the same as finding a problem.
		os.Exit(check.Unknown.ExitCode())
	}
}
