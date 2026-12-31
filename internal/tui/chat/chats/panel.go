package chats

import (
	"context"
	"slices"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

const (
	page    = 300 // How many conversations the list reads at a time.
	hitMost = 60  // How many messages a search shows.
	oneFrom = 72  // The width from which a conversation takes one line.
)

// over is what lies over the list.
type over struct {
	what    string // "menu", "export", "import", "adopt" or "idle", and empty for nothing.
	session *sessionsv1.Session
}

// renaming is the name the person writes in the row of a conversation.
type renaming struct{ key, text string }

var panel = component.View(func(c *state.Ctx) element.Node {
	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
		return browser(browserProps{wide: size.W >= oneFrom})
	})
})

type browserProps struct{ wide bool }

var browser = component.New(func(c *state.Ctx, p browserProps) element.Node {
	chat, l, words := state.Use(c, thread.Current), state.Use(c, link.Current), link.Words(c)
	host, view := state.UseRef[*element.Host](c, nil), state.UseRef(c, component.ListHandle{})
	want := state.UseMemo(c, func() *state.Store[int] { return state.NewStore(page) }, state.OnMount)
	old, showOld := state.UseState(c, false)
	unfolded, unfold := state.UseState[[]string](c, nil)
	selected, choose := state.UseState(c, "")
	name, write := state.UseState(c, renaming{})
	on, lay := state.UseState(c, over{})

	// The panel's argument is a search. It counts each time the panel is opened with another one.
	query, ask := state.UseState(c, chat.About)
	asked := state.UseRef(c, chat.About)
	state.UseEffect(c, func() state.Cleanup {
		if chat.Panel == thread.Chats && asked.Current != chat.About {
			asked.Current = chat.About
			ask(chat.About)
		}
		return nil
	}, state.On(chat.Panel, chat.About))

	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (listing, error) {
		return list(ctx, conn, &sessionsv1.Filter{Limit: int32(want.Get()), IncludeChildren: true, IncludeArchived: old, KeepPins: true})
	}, old).On(c, link.TopicSessions)
	roster := useRoster(c)
	search := strings.TrimSpace(state.UseDebounce(c, query, 200*time.Millisecond))
	titles := link.Load(c, func(ctx context.Context, conn link.Conn) (listing, error) {
		if search == "" {
			return listing{}, nil
		}
		return list(ctx, conn, &sessionsv1.Filter{Limit: page, Search: search, IncludeArchived: true})
	}, search).On(c, link.TopicSessions)
	told := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Hit, error) {
		if search == "" {
			return nil, nil
		}
		found, err := sessionsv1connect.NewSessionServiceClient(conn).Search(ctx, &sessionsv1.SearchRequest{Query: search, Limit: hitMost})
		return found.GetHits(), err
	}, search)

	do := useDeeds(c, func() { listed.Reload(); titles.Reload() })
	now := state.UseMemo(c, time.Now, state.On(listed.Phase(), listed.Refreshing(), search))
	stored, has := useLatest(c, listed)
	crew, _ := roster.Value()
	live, waiting := state.Use(c, l.Ongoing()), state.Use(c, l.Waiting())
	matched, _ := titles.Value()
	hits, heard := told.Value()
	typed := strings.TrimSpace(query)
	items := state.UseMemo(c, func() []row {
		r := roll{listed: stored.sessions, live: live, roster: crew, waiting: waiting, open: unfolded}
		if typed == "" {
			return r.rows(words, now)
		}
		return r.found(words, now, typed, matched.sessions, hits)
	}, state.On(stored.sessions, live, crew, waiting, matched.sessions, hits, unfolded, typed, now, words))

	// The list holds still while the person writes a name in it. A search could drop the row meanwhile, and the field with it.
	still := state.UseRef(c, items)
	if name.key == "" {
		still.Current = items
	}
	items = still.Current

	at := useStay(c, stay{view: view, items: items, selected: selected, choose: choose, wide: p.wide, query: typed, shown: chat.ID})
	rename := func(r row) {
		choose(r.key)
		do.rename.Clear()
		write(renaming{r.key, r.GetTitle()})
	}
	back := func() { write(renaming{}); view.Current.Focus() }
	var own []ui.Command
	if at >= 0 {
		own = do.commands(items[at], rename, func(r row) { lay(over{"export", r.Session}) }, func(key string) {
			if slices.Contains(unfolded, key) {
				unfold(slices.DeleteFunc(slices.Clone(unfolded), func(k string) bool { return k == key }))
			} else {
				unfold(append(slices.Clone(unfolded), key))
			}
		})
	}
	hide := "Show archived ones"
	if old {
		hide = "Hide archived ones"
	}
	general := []ui.Command{
		ui.Can("New conversation", "n", func() { chat.Open("", "") }),
		ui.Can(hide, "v", func() { showOld(!old) }),
		ui.Can("Archive idle ones", "shift+a", func() { lay(over{what: "idle"}) }),
		ui.Can("Import an export", "i", func() { lay(over{what: "import"}) }),
		ui.Can("Take over from another program", "t", func() { lay(over{what: "adopt"}) }),
	}
	menu := ui.Can("Actions", "x", func() { lay(over{what: "menu"}) })
	keys := slices.Concat(own, general, []ui.Command{menu})
	if !useWithin(c, host) || on.what != "" || name.key != "" {
		for i := range keys {
			keys[i].Disabled = true
		}
	}
	ui.UseCommands(c, keys...)

	// The name was taken over, so the row shows it again.
	saved, ended := do.rename.Outcome()
	state.UseEffect(c, func() state.Cleanup {
		if name.key != "" && ended && saved.OK() && !do.rename.Pending() {
			back()
		}
		return nil
	}, state.On(do.rename.Pending()))

	var trouble []element.Node
	add := func(what string, err error, again func()) {
		if err != nil {
			trouble = append(trouble, component.Row(component.Props{Gap: 2, FlexShrink: style.Off, AlignItems: style.Start, Role: "alert"},
				ui.Status(ui.Failed, what+" "+link.Sentence(err)), ui.Button(ui.Can("Try again", "", again), false)))
		}
	}
	if has {
		add("The list may be out of date.", listed.Err(), listed.Reload)
	} else {
		add("The conversations could not be read.", listed.Err(), listed.Reload)
	}
	add("What runs could not be read.", roster.Err(), roster.Reload)
	if typed != "" {
		add("The names could not be searched.", titles.Err(), titles.Reload)
		add("The messages could not be searched.", told.Err(), told.Reload)
	}
	// Why a name was refused needs more room than its row has.
	refused := ""
	if out, over := do.rename.Outcome(); name.key != "" && over && !out.OK() && !do.rename.Pending() {
		refused = out.Text()
		for _, r := range items {
			refused = strings.ReplaceAll(refused, r.GetId(), "\""+named(r.Session)+"\"")
		}
	}
	var why element.Node
	if refused != "" {
		why = component.Box(component.Props{FlexShrink: style.Off, Padding: style.Edges{Top: 1}, Role: "alert"}, ui.Status(ui.Failed, refused))
	}

	props := component.ListProps[row]{
		Ref: view, Label: "Conversations", Items: items, ScrollMargin: 1,
		ItemKey: func(r row) string { return r.key }, ItemText: func(r row) string { return named(r.Session) }, Group: func(r row) string { return r.group },
		Selected: state.Bind(selected, choose),
		OnActivate: func(e component.Entry[row]) {
			if name.key == "" {
				do.open.Run(target{e.Item.GetProfile(), e.Item.GetId(), e.Item.hit.GetId()})
			}
		},
		OnRange: func(_, end int) {
			if stored.more && typed == "" && end > len(items)-page/6 && !listed.Refreshing() {
				want.Update(func(n int) int { return max(n, len(stored.sessions)+page) })
				listed.Reload()
			}
		},
		RowHeight: func(r row, _ int) int { return tall(r, p.wide) },
		Filter: component.Filter{Show: true, Placeholder: "Search names and what was said", Query: state.Bind(query, ask), Manual: true,
			Loading: !has && listed.Err() == nil || typed != "" && (search != typed || !heard && told.Err() == nil),
			Empty:   nothing(typed, len(trouble) > 0)},
		Render: func(e component.Entry[row]) element.Node {
			var pen *edit
			if name.key == e.Key {
				pen = &edit{name: state.Bind(name.text, func(text string) { write(renaming{e.Key, text}) }), busy: do.rename.Pending(), refused: refused != "",
					save: func(text string) { do.rename.Run(naming{e.Item.Session, text}) }, leave: back}
			}
			return line(lineProps{row: e.Item, wide: p.wide, now: now, shown: e.Item.GetId() == chat.ID, here: chat.Start.Get().Directory, edit: pen})
		},
	}
	props.Style = ui.Fill
	body := element.Fragment(component.List(props), arrive(view))
	if has && len(items) == 0 && typed == "" {
		body = component.Col(component.Props{Style: ui.Fill}, ui.Empty("No conversations", "Each conversation you start is kept here.", ui.Can("Start one", "", func() { chat.Open("", "") })))
	}
	leave := func() { lay(over{}); view.Current.Focus() }
	var above element.Node
	if len(trouble) > 0 {
		above = component.Col(component.Props{Gap: 1, FlexShrink: style.Off, Padding: style.Edges{Bottom: 1}}, trouble...)
	}
	return component.Col(ui.Filling(component.Props{Ref: host}), above, body, why,
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off, Padding: style.Edges{Top: 1}},
			ui.Button(general[0], false), actions(actionsProps{menu, slices.Concat(own, general[1:]), state.Bind(on.what == "menu", func(open bool) {
				if open {
					menu.Run()
				} else {
					leave()
				}
			})})),
		overlay(overlayProps{on, leave, listed.Reload}))
})

// arrive gives the list the focus as it appears for a person who just opened the panel.
var arrive = component.New(func(c *state.Ctx, view *state.RefObject[component.ListHandle]) element.Node {
	ui.UseArrival(c, func() ui.Target { return view.Current })
	return nil
})

// nothing is what the list shows when a search finds nothing. A search that failed says so above, and is not nothing.
func nothing(typed string, failed bool) element.Node {
	if failed {
		return component.Box(component.Props{})
	}
	return component.Col(component.Props{Padding: style.XY(1, 0), Role: "status"}, component.Text("No conversation has these words."), ui.Quiet("Esc clears the search."))
}

// useWithin is a hook that reports whether the person is in the part of the page that host holds. A dialog of the window that takes the
// focus for a moment, such as the help, does not change that.
func useWithin(c *state.Ctx, host *state.RefObject[*element.Host]) bool {
	const away, inside, elsewhere = 0, 1, 2
	at := state.Use(c, state.Select(app.ActiveElement, func(h *element.Host) int {
		if h == nil {
			return away
		}
		if host.Current.Contains(h) {
			return inside
		}
		for ; h != nil; h = h.Parent() {
			if strings.HasPrefix(h.ID(), "page-") {
				return elsewhere
			}
		}
		return away
	}))
	in := state.UseRef(c, false)
	if at != away {
		in.Current = at == inside
	}
	return in.Current
}

// stay is what keeps the row under the cursor in its place.
type stay struct {
	view     *state.RefObject[component.ListHandle]
	items    []row
	selected string
	choose   func(string)
	wide     bool
	query    string
	shown    string // The conversation on screen, where the list starts.
}

// useStay is a hook that returns the index of the selected row. The list changes all the time, so the row the person chose stays on the
// line of the screen it is on when others come and go above it, and the one that takes its place is selected when it goes away.
func useStay(c *state.Ctx, s stay) int {
	last := state.UseRef(c, struct {
		key   string
		index int
		line  int
	}{index: -1})
	find := func(key string) int { return parentOf(s.items, key) }
	at := find(s.selected)
	empty := len(s.items) == 0 // Nothing was read yet or nothing was found, and the choice counts again once there are rows.
	switch was := last.Current; {
	case at >= 0 || empty:
	case s.selected != "" && was.key == s.selected && was.index >= 0 && s.query == "":
		at = min(was.index, len(s.items)-1)
	default:
		at = max(find(s.shown), 0)
		if s.query != "" {
			at = 0
		}
	}
	key, top := "", 0
	if at >= 0 {
		key = s.items[at].key
		for i := range at + 1 {
			if i == 0 || s.items[i].group != s.items[i-1].group {
				top++
			}
			if i < at {
				top += tall(s.items[i], s.wide)
			}
		}
	}
	state.UseLayoutEffect(c, func() state.Cleanup {
		if empty {
			return nil
		}
		was := last.Current
		last.Current.key, last.Current.index, last.Current.line = key, at, top
		if key != s.selected {
			s.choose(key)
		}
		if now := s.view.Current.Layout().Scroll; was.key == key && was.line != top && now.Y > 0 {
			s.view.Current.ScrollTo(style.Point{X: now.X, Y: now.Y + top - was.line})
		}
		return nil
	}, state.On(key, at, top, s.selected, empty))
	return at
}
