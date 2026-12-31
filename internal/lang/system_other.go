//go:build !windows

package lang

import (
	"cmp"
	"os"
)

// system follows the order of POSIX for the language of messages.
func system() string {
	return cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
}
