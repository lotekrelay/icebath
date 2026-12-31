package tasks_test

import (
	"testing"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// The browser opens on the card that is open, and on the board for what this client leaves to it.
func TestTheBrowserOpensOnTheCard(t *testing.T) {
	var id string
	r := start(t, harness.Options{Webapp: true}, off(t), func(conn link.Conn) { id = add(t, conn, "Draw the logo") })
	has(r, "listbox Ready")
	r.Keys("enter")
	r.See("About it")
	r.Keys("alt+k")
	came := harness.Arrive(t, r.Opens(1))
	if to, at, board := came.Brought.Get("to"), came.Brought.Get("arg"), came.Brought.Get("board"); to != "board" || at != id || board != "default" {
		t.Fatalf("The browser opened on %q, %q on the board %q.", to, at, board)
	}
	r.Keys("esc")
	has(r, "listbox Ready")
	r.Keys("w")
	if came := harness.Arrive(t, r.Opens(2)); came.Brought.Get("to") != "board" {
		t.Fatalf("The browser opened on %v.", came.Brought)
	}
}
