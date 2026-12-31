package ui

import (
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
)

// Web is how a page reaches the client in a browser, which has the same pages.
type Web struct {
	Open  func(page, argument string) // Opens the browser on a page, with what to show there.
	Shows func(item string)           // Says which item the person chose on this page, so the browser opens on it too.
}

// Beyond provides the [Web] of the page a component is in. The root window provides it to each page.
var Beyond = state.NewContext(Web{Open: func(string, string) {}, Shows: func(string) {}})

// UseInBrowser is a hook that returns the command for what this client leaves to the browser. It reads like "All settings ↗" and opens the
// browser on a page, named by its ID, with an argument. It goes with the page's other commands, such as in [Browser.Page].
func UseInBrowser(c *state.Ctx, label, key, page, argument string) Command {
	open := state.Use(c, Beyond).Open
	command := Can(label+" ↗", key, func() { open(page, argument) })
	command.Description = "Opens in your browser"
	return command
}

type inBrowser struct{ label, key, page, argument string }

// InBrowser is a row with the command of [UseInBrowser], whose key works while the row shows. TestCoverage looks for one of the two in the
// place of each page that leaves something to the browser, so page is written out in the call.
func InBrowser(label, key, page, argument string) element.Node {
	return leads(inBrowser{label, key, page, argument})
}

var leads = component.New(func(c *state.Ctx, p inBrowser) element.Node {
	command := UseInBrowser(c, p.label, p.key, p.page, p.argument)
	UseCommands(c, command)
	return Buttons(false, command)
})
