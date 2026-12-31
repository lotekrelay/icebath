package chat

import (
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
)

// areas are the settings sections about conversations, which the panel [thread.Defaults] edits.
var areas = []string{"sessions", "media", "context", "prompt_cache", "references", "tools.checkpoints", "tools.terminal.line_shell", "agent.busy_input_mode"}

// defaults is the panel with the settings behind every conversation of the profile. What holds for one conversation is changed in the
// status row and in the panel This conversation.
var defaults = component.View(func(c *state.Ctx) element.Node {
	return settingsform.Tab("chat", state.Use(c, thread.Current).Visit)
})
