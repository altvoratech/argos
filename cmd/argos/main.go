// Command argos watches the disk, services, databases and job queues of a project.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/cli"
	"github.com/altvoratech/argos/internal/lang"
)

func main() {
	lang.Use(lang.Detect())
	err := cli.Run(os.Args[1:])
	var status cli.Status
	switch {
	case err == nil:
	case errors.As(err, &status):
		os.Exit(check.Level(status).ExitCode())
	default:
		fmt.Fprintln(os.Stderr, "argos:", lang.Text(err.Error()))
		// Failing to look is not the same as finding a problem.
		os.Exit(check.Unknown.ExitCode())
	}
}
