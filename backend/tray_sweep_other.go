//go:build !windows

package backend

// sweepStaleTrayIcons is a no-op: only the Windows shell keeps icons of dead
// processes around.
func sweepStaleTrayIcons() {}
