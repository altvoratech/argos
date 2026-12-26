//go:build !linux

package writers

// New returns a meter that finds nobody: only Linux tells who writes without privileges.
func New(string) Meter { return Meter{} }
