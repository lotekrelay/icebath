package shell

import (
	"strconv"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// header is the window's one line: where the person is on the left, and what holds everywhere on the right. Its parts are links for the
// pointer. The keyboard reaches each of them with a key, so they stay out of the Tab order.
var header = component.New(func(c *state.Ctx, w *window) element.Node {
	nav := Nav{w}
	t := state.Use(c, app.Theme)
	h, server := state.Use(c, w.history), state.Use(c, w.link.Server())
	narrow := state.Use(c, state.Select(app.Viewport, func(s style.Size) bool { return s.W < railFrom }))
	at := h.at()
	place := w.registry.of[at.page.ID]

	part := func(text, tip, key string, look style.Style, run func()) element.Node {
		look = style.Merge(style.Style{Padding: style.XY(0, 0), FlexShrink: style.Off, Surface: style.Surface{Material: style.Plain},
			Border: style.Border{Frame: style.FrameNone}}, look)
		return component.Button(component.ButtonProps{Label: text, Tooltip: tip, Shortcut: key, TabIndex: -1, Style: look,
			OnClick: func(*event.MouseEvent) { run() }})
	}
	quiet, strong := style.Style{FG: t.FGSecondary}, style.Style{FG: t.FGHighlight, Attrs: style.Bold}
	// A page keeps its own name, and the name of what is open in it is cut. Where a page shows the title of what it holds, a long one gives
	// way before the name of what is open in it does, which keeps up to half of the line.
	yields := func(look style.Style) style.Style {
		return style.Merge(ui.Line, style.Style{FlexShrink: style.On, MinWidth: style.Zero}, look)
	}
	needs := style.Style{FG: t.Warning, Attrs: style.Bold}
	slash := func() element.Node { return ui.Quiet("/", style.Style{FlexShrink: style.Off}) }

	trail := []element.Node{ui.Brand()}
	if len(h.stops) > 1 {
		trail = append(trail, part("‹", "Back", "esc", quiet, nav.Back))
	}
	first := func() { nav.Go(place.Pages[0].ID) }
	if place.Title != at.page.Title {
		trail = append(trail, part(place.Title, "", "", quiet, first), slash())
	}
	if at.item == "" {
		trail = append(trail, part(h.title(at.page), "", "", yields(strong), func() {}))
	} else {
		page, item := quiet, yields(strong)
		if h.titles[at.page.ID] != "" {
			page, item = yields(quiet), style.Merge(ui.Line, style.Style{FlexShrink: style.Off, MaxWidth: style.Full / 2}, strong)
		}
		trail = append(trail, part(h.title(at.page), "", "", page, func() { nav.Go(at.page.ID) }), slash(), component.Text(at.name, item))
	}

	var facts []element.Node
	waiting := len(state.Use(c, w.link.Waiting()))
	for _, asked := range state.Use(c, w.link.Asked()) {
		if asked.Late {
			waiting++
		}
	}
	if waiting > 0 {
		facts = append(facts, part(strconv.Itoa(waiting)+" waiting", "Answer what waits for you", "alt+r", needs, func() { nav.Requests("") }))
	}
	if stop := state.Use(c, w.link.Pause()).GetHolding(); stop != nil {
		facts = append(facts, part("Paused", stop.GetNotice(), "", needs, func() { nav.Open("pause", "") }))
	}
	if !server.Connected {
		facts = append(facts, component.Row(component.Props{Gap: 1, FlexShrink: style.Off, Tooltip: server.Trouble, Role: "status"},
			ui.Mark(ui.Working), component.Text("Reconnecting", style.Style{FG: t.Warning})))
	}
	if offer := state.Use(c, w.link.Update()); offer.Version != "" {
		facts = append(facts, part("Update "+offer.Version, offer.Text, "", style.Style{FG: t.Primary}, func() { nav.Open("update", "") }))
	}
	open := inBrowser + " ↗"
	if narrow {
		open = "↗"
	}
	if n := signedInCount(c, w); n > 0 {
		words := "1 browser signed in"
		if n > 1 {
			words = strconv.Itoa(n) + " browsers signed in"
		}
		facts = append(facts, part(words, "Signed in from this window", "", style.Style{FG: t.Primary}, func() { w.open.Set(overlays{browsers: true}) }))
	}
	facts = append(facts, part(open, inBrowser, "alt+k", quiet, func() { nav.InBrowser("", "") }))
	where := "@" + server.Profile
	if !narrow || server.Remote() || server.Reach.Fell != "" {
		where = server.Name() + " " + where
	}
	look := quiet
	if server.Reach.Fell != "" {
		look = needs
	}
	facts = append(facts, part(where, "Profile and server", "alt+p", look, func() { w.open.Set(overlays{switcher: true}) }))
	search := "Search"
	if !narrow {
		search += " " + event.KeyName("ctrl+k")
	}
	facts = append(facts, part(search, "Search pages, settings, chats and commands", "ctrl+k", quiet, func() { w.open.Set(overlays{palette: true}) }))

	return component.Row(component.Props{Height: 1, FlexShrink: style.Off, Gap: 2, Padding: style.XY(2, 0), Role: "banner"},
		component.Row(component.Props{Gap: 1, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Overflow: style.OverflowHidden}, trail...),
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, facts...))
})
