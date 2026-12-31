//go:build !linux

package web

import "os"

// rename has no way to give a process another name for this computer here, so pictures that would show the real one are not taken.
func rename() (code int, over bool) {
	realHost, _ = os.Hostname()
	return 0, false
}
