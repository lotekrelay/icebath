//go:build !linux

package web

// rename has no way to give a process other names here, so pictures that would show the real ones are not taken.
func rename() (code int, over bool) {
	real = realNames()
	return 0, false
}
