// Package kit is what the pages of the Toolbox share: their tabs, and how they show text somebody else wrote.
package kit

import (
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// UseTabs is a hook that keeps which tab of a page shows, first to begin with. A visit for a setting turns to the Settings tab, and any
// other visit turns to the tab that part returns for it, or stays where it is when part is nil or returns nothing. A person who goes to
// another tab leaves the item that is open in the one they were in, so the header and Esc go by what they see.
func UseTabs(c *state.Ctx, v shell.Visit, first string, part func(shell.Visit) string) state.Binding[string] {
	here := state.Use(c, ui.Here)
	at, show := state.UseState(c, first)
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
		} else if part != nil {
			if to := part(v); to != "" {
				show(to)
			}
		}
	})
	return state.Bind(at, func(to string) {
		if to != at && here.Item != "" {
			here.Back()
		}
		show(to)
	})
}

// Plain returns text that a model, a tool, a server, a page or another person wrote, with hidden characters and those that turn the
// direction of writing as escapes. It goes around every such text a page draws, names included.
func Plain(text string) string { return safetext.Reveal(text) }

// Plains is [Plain] for each of several texts.
func Plains(texts []string) []string {
	all := make([]string, len(texts))
	for i, text := range texts {
		all[i] = Plain(text)
	}
	return all
}

// Stack is a column of the parts of a detail pane with a blank row between them. Parts that are nil take no room.
func Stack(parts ...element.Node) element.Node {
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

// Section is a heading with what stands under it.
func Section(title string, body ...element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: style.Off}, append([]element.Node{ui.Heading(title)}, body...)...)
}
