//go:build !linux

package harness

// rename has no way to give a process another name for this computer here.
func rename() (code int, over bool) { return 0, false }
