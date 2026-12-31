// Package fleet shows the subagents of a conversation, its goal and what repeats in it.
//
// [Agents] is the panel of the subagents: the ones of this conversation as a tree that changes while they work, and the ones of every
// earlier reply, which the server saves. [Goal] is the panel of the standing goal with its terms, criteria and checks, and of the loops
// and heartbeats. [Keys] is what works while neither is open.
package fleet

import (
	"crypto/rand"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Keys has Alt+U open the subagents from anywhere in the conversation. It draws nothing.
func Keys() element.Node { return keys() }

var keys = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	open := ui.Can("Subagents", "alt+u", func() { chat.Show(thread.Agents, "") })
	open.Global = true
	ui.UseCommands(c, open)
	return nil
})

// Agents is the panel of the subagents, running and saved.
func Agents() element.Node { return agentsView() }

// Goal is the panel of the goal and the automations.
func Goal() element.Node { return goalView() }

// request returns a new request ID, which makes a repeated call harmless.
func request() string { return rand.Text() }
