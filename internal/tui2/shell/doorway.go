package shell

import (
	"cmp"
	"slices"
	"time"

	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// doorway shows why the browser did not simply open.
var doorway = component.New(func(c *state.Ctx, w *window) element.Node {
	d := state.Use(c, w.open).door
	if d == nil {
		return nil
	}
	return ui.Dialog(component.DialogProps{Title: inBrowser, Width: style.Clamp(40, style.Full-6, 92), Open: state.Bind(true, func(bool) { w.open.Set(overlays{}) })},
		doorSays(doorProps{w, d}))
})

type doorProps struct {
	w *window
	d *door
}

var doorSays = component.New(func(c *state.Ctx, p doorProps) element.Node {
	w, d, program := p.w, p.d, state.Use(c, app.Current)
	launches := state.Use(c, w.launches)
	copied, setCopied := state.UseState(c, "")
	act := link.WebappTurn()
	act.Done = func(bool, link.Outcome) { w.browser(d.arrival) }
	turn := link.Do(c, act)

	take := func(what, text string) func() {
		return func() {
			if err := program.Clipboard().Write(text); err != nil {
				setCopied("The terminal does not let programs use the clipboard. Select the text to copy it.")
			} else {
				setCopied("The " + what + " is on the clipboard.")
			}
		}
	}
	var commands []ui.Command
	if d.link != "" {
		commands = append(commands, ui.Can("Copy the link", "c", take("link", d.link)))
	}
	if d.forward != "" {
		commands = append(commands, ui.Can("Copy the command", "f", take("command", d.forward)))
	}
	if d.launch != 0 {
		commands = append(commands, ui.Can("Make a new link", "n", func() { w.browser(d.arrival) }))
	}
	if d.turn {
		commands = append(commands, ui.Do("Turn the web client on", "t", turn, true))
	}
	ui.UseCommands(c, commands...)

	var said, detail, forward, way, stands, also, told element.Node
	at := slices.IndexFunc(launches, func(l launch) bool { return d.launch != 0 && l.id == d.launch })
	switch {
	case d.launch == 0:
	case at < 0 || launches[at].expired:
		stands = ui.Status(ui.Attention, "The link expired. Make a new one.")
	case launches[at].browser != "":
		stands = ui.Status(ui.Good, "A browser signed in with this link.")
	default:
		stands = countdown(launches[at].until)
	}
	said = ui.Status(d.state, d.said)
	if d.detail != "" {
		detail = ui.Quiet(d.detail, ui.Prose)
	}
	if d.forward != "" {
		forward = component.Col(component.Props{FlexShrink: style.Off}, component.Text("Forward the port of the server first, with this command on the computer with the browser:", ui.Prose), exact(d.forward))
	}
	if d.link != "" {
		way = component.Col(component.Props{MinHeight: style.Zero}, component.Text(d.lead, ui.Prose), exact(d.link), stands)
	}
	if d.also != "" {
		also = ui.Quiet(d.also, ui.Prose)
	}
	if copied != "" {
		told = ui.Status(ui.Plain, copied)
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, component.Col(component.Props{FlexShrink: style.Off}, said, detail), forward, way, also,
		told, ui.Buttons(false, commands...))
})

// exact shows text to copy, character by character.
func exact(text string) element.Node {
	return component.CodeBlock(component.CodeBlockProps{Code: text, Language: "text", Header: element.Fragment(), TextWrap: style.WrapChar, MaxHeight: 5})
}

// visitors shows the browsers signed in and signs them out.
var visitors = component.New(func(c *state.Ctx, w *window) element.Node {
	open := state.Use(c, w.open).browsers
	return ui.Dialog(component.DialogProps{Title: "Browsers signed in", Width: style.Clamp(40, style.Full-6, 92),
		Open: state.Bind(open, func(on bool) { w.open.Set(overlays{browsers: on}) })}, visiting(w))
})

var visiting = component.New(func(c *state.Ctx, w *window) element.Node {
	return ui.Show(link.Webapp(c), func(web *webappv1.GetResponse) element.Node { return visitorList(visitorProps{w, web}) })
})

type visitorProps struct {
	w   *window
	web *webappv1.GetResponse
}

var visitorList = component.New(func(c *state.Ctx, p visitorProps) element.Node {
	words := link.Words(c)
	chosen, choose := state.UseState(c, "")
	act := link.WebappSignOut()
	act.Inline = true
	out := link.Do(c, act)
	own := map[string]bool{}
	for _, l := range state.Use(c, p.w.launches) {
		own[l.browser] = true
	}

	all := p.web.GetBrowsers()
	at := max(slices.IndexFunc(all, func(b *webappv1.Browser) bool { return b.GetId() == chosen }), 0)
	var commands []ui.Command
	if len(all) > 0 {
		commands = []ui.Command{ui.Do("Sign out", "s", out, all[at].GetId()), ui.Do("Sign all out", "a", out, "")}
	}
	ui.UseCommands(c, commands...)
	if p.web.GetProblem() != "" {
		return ui.Status(ui.Attention, p.web.GetProblem())
	}
	if len(all) == 0 {
		return component.Col(component.Props{Gap: 1}, ui.Outcome(out),
			ui.Empty("No browser is signed in", "A browser that opens from here shows until it signs out.", ui.Can(inBrowser+" ↗", "", func() { Nav{p.w}.InBrowser("", "") })))
	}
	b := all[at]
	with := map[webappv1.SignIn]string{webappv1.SignIn_SIGN_IN_LINK: "with a link", webappv1.SignIn_SIGN_IN_PASSWORD: "with the server password"}
	how, reach := "Signed in "+with[b.GetSignIn()], b.GetProfile()
	if own[b.GetId()] {
		how += " from this window"
	}
	if b.GetEveryProfile() {
		reach += ", and every other profile"
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		component.List(component.ListProps[*webappv1.Browser]{Label: "Browsers", AutoFocus: true, Items: all, MaxHeight: 8, MinHeight: style.Cells(min(len(all), 3)),
			ItemKey: (*webappv1.Browser).GetId, ItemText: func(b *webappv1.Browser) string { return link.BrowserName(b.GetUserAgent()) }, Selected: state.Bind(b.GetId(), choose),
			Render: func(e component.Entry[*webappv1.Browser]) element.Node {
				mark, status := ui.Off, "not connected"
				if e.Item.GetConnected() {
					mark, status = ui.Good, "connected now"
				}
				return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(mark), component.Text(link.BrowserName(e.Item.GetUserAgent()), ui.Line, style.Style{FlexShrink: style.Off}),
					ui.Quiet(with[e.Item.GetSignIn()]+", "+words.Ago(time.Since(e.Item.GetSignedIn().AsTime())), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}),
					ui.Quiet(status, style.Style{FlexShrink: style.Off}))
			}}),
		ui.Sheet(ui.Fact{Label: "How", Value: how, Notes: []string{standing(b)}}, ui.Fact{Label: "Profile", Value: reach},
			ui.Fact{Label: "Since", Value: words.When(b.GetSignedIn().AsTime().Local()), Notes: []string{"Signed out by itself " + words.When(b.GetExpires().AsTime().Local()) + " at the latest"}},
			ui.Fact{Label: "From", Value: b.GetFrom()}, ui.Fact{Label: "Calls itself", Value: cmp.Or(b.GetUserAgent(), "nothing")}),
		ui.Outcome(out), ui.Buttons(false, commands...))
})

// standing returns what the way a browser signed in lets it do. WebappService sends no words for it. Neither way is more than the other: a
// browser with a link gets no ticket and offers no computer, which its client may, and one with the password never counts as local.
func standing(b *webappv1.Browser) string {
	return map[webappv1.SignIn]string{webappv1.SignIn_SIGN_IN_LINK: "It may do no more than the client that asked for the link.",
		webappv1.SignIn_SIGN_IN_PASSWORD: "It has the standing of any connection with that password, and is never on the server's computer."}[b.GetSignIn()]
}
