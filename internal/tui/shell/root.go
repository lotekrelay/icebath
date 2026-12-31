package shell

import (
	"context"
	"slices"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// railFrom is the width from which the rail stands beside a page. A narrower window shows it as a drawer.
const railFrom = 104

// railWidth is the width of the rail in cells.
const railWidth = 28

// everywhere heads the commands of the window itself in help and in the palette.
const everywhere = "Everywhere"

type rootProps struct {
	link     *link.Link
	registry *Registry
}

// Root is the window for a link and the pages of a registry.
func Root(l *link.Link, r *Registry) element.Node {
	return link.Provide(l, ui.Window(root(rootProps{l, r})))
}

var root = component.New(func(c *state.Ctx, p rootProps) element.Node {
	program := state.Use(c, app.Current)
	w := state.UseMemo(c, func() *window { return newWindow(p.link, p.registry, program) }, state.On(p.link, p.registry))
	state.UseLayoutEffect(c, func() state.Cleanup {
		p.link.SetDisplay(program.Capabilities())
		return nil
	}, state.OnMount)
	// Notices stand at the bottom right, away from the title and the state of what a page shows. In the conversation that is the field the person
	// writes in and what waits for their answer above it, which nothing may cover. There they stand under the header, one at a time in a small
	// window, where a panel begins right below.
	notices := component.ToastProviderProps{MaxVisible: 2, Side: style.Bottom | style.Right}
	small := state.Use(c, state.Select(app.Viewport, func(s style.Size) bool { return s.W < railFrom || s.H < 30 }))
	if state.Use(c, w.history).at().page == p.registry.console && p.registry.console != nil {
		notices.Side, notices.Style = style.Top|style.Right, style.Style{Margin: style.Edges{Top: 1, Right: 2}}
		if small {
			notices.MaxVisible = 1
		}
	}
	if useDialog(c) { // One that stands already steps aside for the dialog and is back after it.
		notices.Render = func(component.Toast, func()) element.Node { return nil }
	}
	return component.ToastProvider(notices, element.Provide(Current, Nav{w}, frame(w)))
})

// frame draws the header, the rail and the pages, and owns the window's keys.
var frame = component.New(func(c *state.Ctx, w *window) element.Node {
	nav := Nav{w}
	place := state.Use(c, w.link.Server()).Place()
	h, open := state.Use(c, w.history).in(place), state.Use(c, w.open)
	useLook(c)
	useKeys(c, w)
	useSignals(c, w)
	at := h.at()
	docked := state.Use(c, state.Select(app.Viewport, func(s style.Size) bool { return s.W >= railFrom })) && !at.page.Wide
	tree := state.UseRef(c, component.ListHandle{})
	state.UseLayoutEffect(c, func() state.Cleanup {
		if docked && open.rail {
			tree.Current.Focus()
			w.open.Set(overlays{})
		}
		return nil
	}, state.On(docked, open.rail))

	var beside element.Node
	if docked {
		beside = component.Col(component.Props{Width: railWidth, FlexShrink: style.Off, Padding: style.Edges{Left: 1}}, rail(railProps{w: w, ref: tree}))
	}
	direction := style.DirLTR
	if link.Words(c).RightToLeft() {
		direction = style.DirRTL
	}
	places := make([]element.Node, 0, len(w.registry.places))
	for _, place := range w.registry.places {
		if place.Commands != nil {
			places = append(places, placeCommands(place).Key(place.ID))
		}
		if place.Urgent != nil {
			places = append(places, placeUrgent(place).Key("urgent "+place.ID))
		}
	}
	return component.Col(component.Props{Width: style.Full, Height: style.Full, TextDirection: direction, Gap: 1},
		header(w),
		component.Row(ui.Filling(component.Props{Gap: 1, AlignItems: style.Stretch}),
			beside,
			component.Col(ui.Filling(component.Props{Padding: style.XY(2, 0)}), element.Fragment(append([]element.Node{enters(entering{w, place})}, pages(h)...)...).Key(place))),
		element.Fragment(places...),
		drawer(w), palette(w), help(w), switcher(w), said(w), doorway(w), visitors(w), question(w), sheet(w), requests(w), notices(w), arrivals(w),
		app.Window(app.WindowProps{Title: h.title(at.page) + " - icebath", Status: status(c, nav)}))
})

type entering struct {
	w     *window
	place string
}

// enters notes that the window came to another place, before the first page there asks for the keyboard. The pages are made anew with it, so nothing
// a page held crosses over: a question whether to delete an item would be about the item of that name in the other profile.
var enters = component.New(func(c *state.Ctx, p entering) element.Node {
	state.UseLayoutEffect(c, func() state.Cleanup {
		if p.w.history.Get().place != p.place {
			p.w.shows.Set(nil)
			p.w.history.Update(func(h history) history { return h.in(p.place) })
			p.w.arriving = true
		}
		return nil
	}, state.OnMount)
	return nil
})

// pages draws every page the person was on. The others wait out of sight with their drafts, scroll and selection.
func pages(h history) []element.Node {
	all := slices.SortedFunc(slices.Values(h.recent), func(a, b *Page) int { return strings.Compare(a.ID, b.ID) })
	return []element.Node{element.Each(all, func(p *Page) string { return p.ID }, func(_ int, p *Page) element.Node {
		return element.Activity(p == h.at().page, stage(stageProps{page: p, item: h.trail(p).item, visit: h.visits[p.ID]}))
	})}
}

type stageProps struct {
	page  *Page
	item  string
	visit Visit
}

// stage holds one page. It gives the page its place in the history, and gives the focus back to what had it when the page returns.
var stage = component.New(func(c *state.Ctx, p stageProps) element.Node {
	w := state.Use(c, Current).w
	last, left := state.UseRef[*element.Host](c, nil), state.UseRef(c, false)
	owed := state.UseRef[ui.Target](c, nil)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if left.Current && last.Current != nil {
			if last.Current.Focus(); w.program.Read(app.ActiveElement) == last.Current {
				w.arriving = false
			}
		}
		left.Current = false
		w.resume = func() bool {
			if owed.Current != nil && last.Current == nil {
				t := owed.Current
				owed.Current = nil
				t.Focus()
				return w.program.Read(app.ActiveElement) != nil
			}
			if last.Current == nil {
				return false
			}
			last.Current.Focus()
			return w.program.Read(app.ActiveElement) == last.Current
		}
		return func() { left.Current = true }
	}, state.OnMount)
	// A list that appeared behind a dialog gets the keyboard as the dialog closes, also when that hands it back to the rail, where the window
	// put it while the page had nothing. A person who went to the rail themselves is owed nothing.
	behind := useDialog(c)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if t := owed.Current; !behind && t != nil {
			owed.Current = nil
			if t.Focus(); ui.InDialog(w.program.Read(app.ActiveElement)) {
				owed.Current = t // Another dialog opened in its place.
			}
		}
		return nil
	}, state.On(behind))
	trail := ui.Trail{
		Item: p.item,
		Open: func(key, name string) { w.step(stop{page: p.page, item: key, name: name}, nil) },
		Back: func() { w.back() },
		Come: w.come,
		Heir: func() { w.arriving = true },
		Owed: func(t ui.Target) { owed.Current = t },
		Take: w.take,
	}
	web := ui.Web{Open: Nav{w}.InBrowser, Shows: func(item string) { w.show(p.page.ID, func(s *shown) { s.item = item }) }}
	return component.Col(ui.Filling(component.Props{ID: "page-" + p.page.ID, OnFocus: func(ev *event.FocusEvent) {
		// The page's main list or field takes the focus first as the page returns, which is not where the person left it.
		if !left.Current {
			last.Current = ev.Target
		}
		// The focus comes back to the page from a dialog, or comes to it for the first time. What it is owed to gets it, wherever it fell.
		if ui.InDialog(ev.Target) || owed.Current == nil {
			return
		}
		t := owed.Current
		owed.Current = nil
		if !ev.CurrentTarget.Contains(ev.RelatedTarget) {
			t.Focus()
		}
	}}),
		element.Provide(onPage, p.page.ID, element.Provide(ui.Here, trail, element.Provide(ui.Beyond, web, p.page.View(p.visit)))))
})

// placeCommands registers the commands of a place that work everywhere.
var placeCommands = component.New(func(c *state.Ctx, place Place) element.Node {
	commands := place.Commands(c, state.Use(c, Current))
	for i := range commands {
		commands[i].Group = everywhere
	}
	all := make([]ui.Command, len(commands))
	for i, k := range commands {
		all[i].Command = k
	}
	ui.UseCommands(c, all...)
	return nil
})

// placeUrgent registers what a place keeps at hand over everything as commands of the window, and draws what they open.
var placeUrgent = component.New(func(c *state.Ctx, place Place) element.Node {
	commands, over := place.Urgent(c, state.Use(c, Current))
	for i := range commands {
		commands[i].Group = everywhere
	}
	ui.UseEverywhere(c, commands...)
	return over
})

// useLook applies the person's choice of theme, which the client keeps in its own file.
func useLook(c *state.Ctx) {
	look := link.Keep(c, "look", ui.System)
	seed, shown := state.Use(c, app.ThemeSeed), state.Use(c, app.Theme).Scheme
	want := ui.Seed(look.Get(), shown)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if seed.Get() != want {
			seed.Set(want)
		}
		return nil
	}, state.On(want))
}

// useKeys registers the keys of the window, which work over a dialog too:
//
//   - Esc closes what is on top. It goes back, or stops the reply, only while nothing is open.
//   - Ctrl+C is for what is on top, and asks to quit when nothing there takes it. A draft or a reply behind a dialog stays as it is.
//   - Ctrl+Q asks to quit when work goes on, over whatever is open.
//   - Ctrl+K, Ctrl+O, Alt+P and Alt+N open in place of the window's own dialogs, and over a question and the dialog of a page.
//   - Alt+R shows the next waiting request in the same way.
//   - ? shows the keys of what is on top, over it.
//   - Alt+K opens the browser on the page, and Alt+T changes the theme. Both leave what is open as it is.
//
// The commands of a page and of a place wait until nothing is open.
func useKeys(c *state.Ctx, w *window) {
	look, shown := link.Keep(c, "look", ui.System), state.Use(c, app.Theme).Scheme
	toasts := state.Use(c, component.Toasts)
	told := state.Use(c, toasts.Center())
	ui.UseLayer(c, told.Get(), func() { told.Set(false) })
	_, shut := ui.UseTop(c)
	leaving := link.Do(c, link.Act[bool]{Name: "Quit", Call: w.parting, Done: func(bool, link.Outcome) { w.program.Quit() }})
	nav := Nav{w}
	quit := func(ask bool) {
		// Without an answer from the server, or when the person asks twice, nothing holds the window open.
		if leaving.Pending() || !w.link.Here().Connected {
			w.program.Quit()
			return
		}
		leaving.Run(ask)
	}
	key := func(label, key string, run func()) component.Command {
		return component.Command{Label: label, Keys: []string{key}, Group: everywhere, Global: true, Run: run}
	}
	commands := []component.Command{
		key("Places", "ctrl+o", func() { w.open.Set(overlays{rail: true}) }),
		key("Search", "ctrl+k", func() { w.open.Set(overlays{palette: true}) }),
		key("Waiting requests", "alt+r", func() { w.ask("") }),
		key("Notices", "alt+n", func() { w.open.Set(overlays{}); told.Set(!told.Get()) }),
		key("Profile and server", "alt+p", func() { w.open.Set(overlays{switcher: true}) }),
		key(inBrowser, "alt+k", func() { nav.InBrowser("", "") }),
		key("Dark or light", "alt+t", func() { look.Set(look.Get().Next(shown)) }),
		key("Quit", "ctrl+q", func() { quit(false) }),
		{Label: "Browsers signed in", Group: everywhere, Run: func() { w.open.Set(overlays{browsers: true}) }},
		{Label: "Keys", Keys: []string{"?"}, Group: everywhere, Run: func() { w.open.Update(func(o overlays) overlays { o.help = true; return o }) }},
	}
	if look.Get() != ui.System {
		commands = append(commands, component.Command{Label: "Follow the terminal's theme", Group: everywhere, Run: func() { look.Set(ui.System) }})
	}
	ui.UseEverywhere(c, commands...)
	app.UseEvents(c, event.Listeners{
		Capture: event.Handlers{
			OnKeyDown: func(ev *event.KeyEvent) {
				w.link.Touch()
				// A person who moves the focus themselves has it where they want it.
				w.arriving = w.arriving && !ev.Matches("tab") && !ev.Matches("shift+tab") && !ev.Matches("ctrl+o")
			},
			OnMouseDown: func(*event.MouseEvent) { w.link.Touch(); w.arriving = false },
			OnWheel:     func(*event.WheelEvent) { w.link.Touch() },
			OnPaste:     func(*event.ClipboardEvent) { w.link.Touch() },
		},
		Handlers: event.Handlers{OnKeyDown: func(ev *event.KeyEvent) {
			if ev.DefaultPrevented() {
				return
			}
			switch {
			case ev.Matches("esc"):
				// A layer takes its own Esc. One that lost the focus is closed here, and nothing goes back behind it.
				if !ev.Repeat && !shut() && !w.back() {
					w.interrupt(Escape)
				}
			case ev.Matches("ctrl+c"):
				if !ev.Repeat && !w.interrupt(CtrlC) {
					quit(true)
				}
			default:
				return
			}
			ev.PreventDefault()
			ev.StopPropagation()
		}},
	})
}

// parting asks before the window closes: always when ask is set, and otherwise when work goes on without it.
func (w *window) parting(ctx context.Context, _ link.Conn, ask bool) (link.Outcome, error) {
	if link.Consented(ctx) {
		return link.Outcome{}, nil
	}
	words, err := w.link.Parting(ctx)
	if err != nil {
		words = []string{"The server did not say what is still running. " + link.Sentence(err)}
	}
	if len(words) == 0 && !ask {
		return link.Outcome{}, nil
	}
	return link.Outcome{Ask: &link.Question{Title: "Quit icebath?", Text: strings.Join(words, "\n"), Yes: "Quit"}}, nil
}

// useSignals gets the person's attention for a new request while they are at another window.
func useSignals(c *state.Ctx, w *window) {
	waiting := state.Use(c, w.link.Waiting())
	known := state.UseRef(c, map[string]bool{})
	state.UseEffect(c, func() state.Cleanup {
		next := map[string]bool{}
		for _, r := range waiting {
			if next[r.Key] = true; !known.Current[r.Key] {
				w.program.Bell()
				if !w.program.Read(app.WindowFocused) {
					w.program.Notify(app.Notification{ID: r.Key, Title: "icebath needs you", Body: ask(r), Tone: style.Warning})
				}
			}
		}
		known.Current = next
		return nil
	}, state.On(len(waiting), firstKey(waiting)))
}

func firstKey(waiting []link.Request) string {
	if len(waiting) == 0 {
		return ""
	}
	return waiting[0].Key
}

// status tells the terminal what the window does, for its tab.
func status(c *state.Ctx, nav Nav) *app.Status {
	if waiting := state.Use(c, nav.w.link.Waiting()); len(waiting) > 0 {
		reason := app.BlockQuestion
		if waiting[0].Approval != nil || waiting[0].Device != nil {
			reason = app.BlockPermission
		}
		return &app.Status{State: app.StatusBlocked, Reason: reason, Message: ask(waiting[0])}
	}
	for _, session := range state.Use(c, nav.w.link.Ongoing()) {
		if session.GetBusy() && (session.GetMine() || session.GetTouched()) {
			return &app.Status{State: app.StatusWorking, Message: session.GetTitle()}
		}
	}
	return &app.Status{State: app.StatusIdle}
}
