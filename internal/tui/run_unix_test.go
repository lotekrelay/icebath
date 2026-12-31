//go:build unix

package tui

import (
	"image"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// TestRun runs the whole program on a terminal of its own: it connects the way the program does, draws, and quits on Ctrl+Q.
func TestRun(t *testing.T) {
	terminal, ok := utility.OpenPTY(t)
	if !ok {
		t.Skip("This system has no pseudo-terminals.")
	}
	terminal.SetSize(style.Size{W: 100, H: 30}, image.Pt(10, 20))
	program := harness.Program(t)
	program.Env = append(program.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
	program.Stdin, program.Stdout, program.Stderr = terminal.Slave, terminal.Slave, terminal.Slave
	program.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- program.Wait() }()
	t.Cleanup(func() { _ = program.Process.Kill() })
	// The header names the first page, whichever place comes first. The terminal gets only the cells that change, so one word is looked for.
	title, _, _ := strings.Cut(Places(speak.Sound{})[0].Pages[0].Title, " ")
	for end := time.Now().Add(30 * time.Second); !strings.Contains(terminal.Output(), title); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("The first page never showed:\n%s", terminal.Output())
		}
	}
	terminal.Type("\x11")
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("The program ended with %v:\n%s", err, terminal.Output())
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("Ctrl+Q did not end the program:\n%s", terminal.Output())
	}
}
