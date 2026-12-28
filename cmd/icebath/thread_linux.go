package main

import "runtime"

// The main goroutine keeps the initial OS thread from the start of the process, where the server's orphan reaper works: Go runs every
// init function on that thread and starts main on the thread an init function locked.
func init() {
	runtime.LockOSThread()
}
