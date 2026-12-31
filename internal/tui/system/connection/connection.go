// Package connection is the Connection page of the System place: which server this window works on, who else reaches that server, and how
// it starts. What a person needs while the connection is broken stands first.
//
//   - server.go says where the window works, and saved.go changes the server a profile uses.
//   - sharing.go holds the link for another computer and the windows that show a chat.
//   - web.go is the client in a browser.
//   - device.go is what an agent on another computer may do on this one.
//   - service.go is the background service, and path.go is how shells find icebath.
//   - The last tab edits the settings of the sections the page names in shell.Page.Areas.
package connection

import (
	"strings"
	"unicode"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// View draws the Connection page.
func View(v shell.Visit) element.Node { return page(v) }

// Count puts a number on the page's row of the rail while the window does not work where it should: its server does not answer, or it
// uses another server than the one the profile saved.
func Count(c *state.Ctx) shell.Count {
	here := state.Use(c, state.Use(c, link.Current).Server())
	if here.Connected && here.Reach.Fell == "" {
		return shell.Count{}
	}
	return shell.Count{N: 1, Urgent: true}
}

var page = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "server")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
			return
		}
		show(tab(v))
	})
	return ui.Parts("Connection", state.Bind(at, show),
		ui.Part{ID: "server", Label: "Server", Content: serverPart()},
		ui.Part{ID: "sharing", Label: "Sharing", Content: sharingPart()},
		ui.Part{ID: "web", Label: "Web client", Content: webPart()},
		ui.Part{ID: "device", Label: "Agent access", Content: devicePart()},
		ui.Part{ID: "service", Label: "Service", Content: servicePart()},
		ui.Part{ID: "path", Label: "PATH", Content: pathPart()},
		settingsform.Part("connection", v))
})

// tab returns the tab that answers the slash command the page was opened for.
func tab(v shell.Visit) string {
	switch {
	case v.Target == "webapp":
		return "web"
	case v.Target == "service", v.Target == "path":
		return v.Target
	case strings.HasPrefix(v.Argument, "link"):
		return "sharing"
	}
	return "server"
}

// sheet lays out a tab of facts: its commands on top, which have the keyboard on arrival and work by their keys, and a body that
// scrolls.
func sheet(label string, bar []ui.Command, body ...element.Node) element.Node {
	return sheetView(sheetProps{label, bar, body})
}

type sheetProps struct {
	label string
	bar   []ui.Command
	body  []element.Node
}

var sheetView = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	ui.UseCommands(c, p.bar...)
	var top element.Node
	if len(p.bar) > 0 {
		top = commandBar(p.bar)
	}
	return ui.Page(nil, top, component.ScrollView(component.ScrollViewProps{Label: p.label, Style: ui.Fill},
		component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, p.body...)))
})

// commandBar is a row of buttons that has the keyboard when the person comes to the tab.
var commandBar = component.New(func(c *state.Ctx, all []ui.Command) element.Node {
	buttons := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return buttons.Current })
	return element.FragmentWithRef(buttons, ui.Buttons(false, all...))
})

// group is a heading with what belongs under it.
func group(title string, body ...element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: style.Off}, append([]element.Node{ui.Heading(title)}, body...)...)
}

// broken shows why something could not be read, and nothing while it could.
func broken[T any](d link.Data[T]) element.Node {
	if d.Err() == nil {
		return nil
	}
	return ui.Show(d, func(T) element.Node { return nil })
}

// visible returns text from elsewhere without the control and formatting characters that would change how the line reads.
func visible(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)
}

// sentences joins what is not empty with a line for each.
func sentences(all ...string) string { return joined("\n", all) }

// paragraphs joins what is not empty with an empty line in between, for a question that says more than one thing.
func paragraphs(all ...string) string { return joined("\n\n", all) }

func joined(with string, all []string) string {
	var kept []string
	for _, s := range all {
		if s = strings.TrimSpace(s); s != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, with)
}
