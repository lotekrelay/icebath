package shell

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// historyMost is how many steps the history keeps.
const historyMost = 100

// stop is one step of the history: a page, and the item open inside it.
type stop struct {
	page       *Page
	item, name string
}

// history is where the window is and how it got there. The last stop shows.
type history struct {
	stops  []stop
	visits map[string]Visit  // What each page was opened for last, by page ID.
	recent []*Page           // The pages the person was on, the newest first.
	titles map[string]string // What each page shows now, in place of its title, by page ID.
	seq    int
	place  string // Where the window works ([link.Server.Place]).
}

// in returns the history for a place. At another one than before the page that shows stays, with nothing open in it and as if it was never
// opened for anything, since an item or a conversation of the place before is not there.
func (h history) in(place string) history {
	if h.place == place {
		return h
	}
	page := h.at().page
	return history{stops: []stop{{page: page}}, visits: map[string]Visit{}, recent: []*Page{page}, seq: h.seq, place: place}
}

// title returns what the header calls a page: what it shows now, or its own title.
func (h history) title(page *Page) string { return cmp.Or(h.titles[page.ID], page.Title) }

func (h history) at() stop { return h.stops[len(h.stops)-1] }

// trail returns the item open in a page, from the newest step that is on it.
func (h history) trail(page *Page) stop {
	for i := len(h.stops) - 1; i >= 0; i-- {
		if h.stops[i].page == page {
			return h.stops[i]
		}
	}
	return stop{page: page}
}

// answer is what a command said when no page takes it.
type answer struct{ title, text string }

// Nav moves the window. Components find it in [Current].
type Nav struct{ w *window }

// Current provides the window's [Nav].
var Current = state.NewContext(Nav{})

// Interrupt says which key asks a page to stop something.
type Interrupt uint8

const (
	Escape Interrupt = iota // Esc, once there is nothing left to close or go back to: stop the reply.
	CtrlC                   // Ctrl+C without a selection: clear the draft, else stop the reply.
)

// window is what the root window keeps beside the component tree, so an event handler and a dialog act on the same state.
type window struct {
	link     *link.Link
	registry *Registry
	history  *state.Store[history]
	open     *state.Store[overlays]
	stops    *state.Store[[]*interrupter]
	program  *app.App
	shows    *state.Store[map[string]shown] // What each page shows, by page ID.
	launches *state.Store[[]launch]         // The links to the web client this window made, and who came with them.
	browser  func(arrival)                  // Opens the browser on a page.
	resume   func() bool                    // Puts the keyboard back on what had it last in the page that shows, and reports whether it could.
	arriving bool                           // The person came to a page and nothing there has the focus yet. Only the window's own goroutine reads it.
}

// overlays are the window's own dialogs. At most one is open, besides a question.
type overlays struct {
	rail, palette, help, switcher bool
	browsers                      bool // The browsers signed in.
	door                          *door
	request                       string // The key of the request that is open.
	answer                        *answer
}

type interrupter struct {
	stop func(Interrupt) bool
	top  func() bool // Nothing stands over what it stops.
}

func newWindow(l *link.Link, r *Registry, program *app.App) *window {
	w := &window{link: l, registry: r, program: program, arriving: true, open: state.NewStore(overlays{}), stops: state.NewStore[[]*interrupter](nil),
		history: state.NewStore(history{stops: []stop{{page: r.pages[0]}}, visits: map[string]Visit{}, recent: []*Page{r.pages[0]}, place: l.Here().Place()}),
		shows:   state.NewStore[map[string]shown](nil), launches: state.NewStore[[]launch](nil)}
	open := link.Single(l, link.Act[arrival]{Name: inBrowser, Call: w.openBrowser})
	w.browser = func(to arrival) { to.asked = time.Now(); open(to) }
	return w
}

// step pushes a stop.
func (w *window) step(to stop, visit *Visit) {
	if visit == nil && w.history.Get().at() == to {
		// The person is there already. What had the keyboard before the search or the rail opened has it again.
		w.open.Set(overlays{})
		if !ui.InDialog(w.program.Read(app.ActiveElement)) && (w.resume == nil || !w.resume()) {
			w.come() // Nothing on the page had it yet, so it only leaves the rail.
		}
		return
	}
	w.come()
	if visit != nil {
		w.show(to.page.ID, func(s *shown) { s.item = "" })
	}
	w.open.Set(overlays{})
	w.history.Update(func(h history) history {
		if visit != nil {
			h.seq++
			visit.Seq = h.seq
			visits := make(map[string]Visit, len(h.visits)+1)
			for page, v := range h.visits {
				visits[page] = v
			}
			visits[to.page.ID] = *visit
			h.visits = visits
		}
		if h.at() != to {
			h.stops = append(slices.Clone(h.stops[max(0, len(h.stops)-historyMost+1):]), to)
		}
		h.recent = append([]*Page{to.page}, slices.DeleteFunc(slices.Clone(h.recent), func(p *Page) bool { return p == to.page })...)
		return h
	})
}

// come takes the focus from what had it, so the page or the part of a page the person comes to can put it on its main list or field.
func (w *window) come() {
	w.program.Read(app.ActiveElement).Blur()
	w.arriving = true
}

// take reports once for each arrival that a page may put the focus on its main list or field.
func (w *window) take() bool {
	free := w.arriving
	w.arriving = false
	return free
}

// back goes back one step and reports whether there was one.
func (w *window) back() bool {
	h := w.history.Get()
	if len(h.stops) < 2 {
		return false
	}
	w.history.Update(func(h history) history {
		h.stops = slices.Clone(h.stops[:len(h.stops)-1])
		return h
	})
	return true
}

// Registry returns every page of the window.
func (n Nav) Registry() *Registry { return n.w.registry }

// Go shows a page as the person left it.
func (n Nav) Go(page string) bool {
	for _, p := range n.w.registry.pages {
		if p.ID == page {
			n.w.step(stop{page: p}, nil)
			return true
		}
	}
	return false
}

// Open shows the page that answers for a server target, with what to show there. It returns false when no page does.
func (n Nav) Open(target, argument string) bool {
	page, ok := n.w.registry.Target(target)
	if ok {
		n.w.step(stop{page: page}, &Visit{Target: plain(target), Argument: argument})
	}
	return ok
}

// Act does what a slash command asks of the client beside its text. It returns false when nothing in this client answers for it, and
// the caller then shows the command's text. A link to the web client brings what the page shows along, and the web client's own view is the
// window's list of browsers while no page claims it.
func (n Nav) Act(action *slashv1.UiAction) bool {
	if action.GetKind() == slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION {
		if action.GetTarget() != icebath.ActionOpen {
			return false
		}
		if entry, _, found := strings.Cut(action.GetArgument(), "#ticket="); found && strings.HasSuffix(entry, webappPath+"launch") {
			to := n.w.looksAt()
			to.link = action.GetArgument()
			n.w.browser(to)
			return true
		}
		n.w.link.Follow(action.GetArgument())
		return true
	}
	page, argument, ok := n.w.registry.resolve(action)
	if ok {
		n.w.step(stop{page: page}, &Visit{Target: plain(action.GetTarget()), Argument: argument})
	} else if action.GetKind() == slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW && plain(action.GetTarget()) == "webapp" {
		n.w.open.Set(overlays{browsers: true})
		return true
	}
	return ok
}

// Setting shows a setting or a settings section on the page that edits it. It returns false when no page does.
func (n Nav) Setting(key string) bool {
	return n.Act(&slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_OPEN_SETTING, Target: key})
}

// Chat shows a session in the conversation. An empty profile means the window's. It returns false while the window has no conversation.
func (n Nav) Chat(profile, session string) bool {
	page := n.w.registry.console
	if page != nil {
		n.w.step(stop{page: page}, &Visit{Profile: profile, Session: session})
	}
	return page != nil
}

// Say sends a slash command or a message in the conversation, which shows the answer. A line that ends in a space waits there for the
// person to complete it. A window without a conversation runs a slash command by itself and shows what it said.
func (n Nav) Say(line string) {
	if page := n.w.registry.console; page != nil {
		n.w.step(stop{page: page}, &Visit{Line: line})
		return
	}
	link.Once(n.w.link, link.Act[string]{Name: line, Call: n.command}, line)
}

// command runs a slash command outside a session. Its answer opens the page it asks for, or shows as text when no page takes it.
func (n Nav) command(ctx context.Context, conn link.Conn, line string) (link.Outcome, error) {
	said, err := agentv1connect.NewAgentServiceClient(conn).Command(ctx, &agentv1.CommandRequest{Line: line, Surface: icebath.KindTUI})
	if err != nil {
		return link.Outcome{}, err
	}
	if said.GetUiAction() == nil || !n.Act(said.GetUiAction()) {
		n.w.open.Set(overlays{answer: &answer{title: line, text: said.GetOutput()}})
	}
	return link.Outcome{}, nil
}

// Back goes back one step of the history.
func (n Nav) Back() { n.w.back() }

// Behind returns the title of what Esc goes back to, empty when there is nothing to go back to.
func (n Nav) Behind() string {
	h := n.w.history.Get()
	if len(h.stops) < 2 {
		return ""
	}
	to := h.stops[len(h.stops)-2]
	return cmp.Or(to.name, h.title(to.page))
}

// Requests opens the requests that wait for the person, at the one with key, or at the first one when key is empty.
func (n Nav) Requests(key string) { n.w.ask(key) }

// UseVisit is a hook that runs do each time the page is opened for something, and once as it mounts when it was. Coming back to the page
// runs nothing.
func UseVisit(c *state.Ctx, v Visit, do func(Visit)) {
	done := state.UseRef(c, 0) // A page that returns to view runs its effects again.
	state.UseEffect(c, func() state.Cleanup {
		if v.Seq > 0 && done.Current != v.Seq {
			done.Current = v.Seq
			do(v)
		}
		return nil
	}, state.On(v.Seq))
}

// onPage provides the ID of the page a component is in.
var onPage = state.NewContext("")

// UseTitle is a hook that has the header and the terminal's title show what the page holds, such as the title of a conversation, in
// place of the page's own title. It holds while the page shows. An empty title shows the page's own.
func UseTitle(c *state.Ctx, title string) {
	w, page := state.Use(c, Current).w, state.Use(c, onPage)
	state.UseLayoutEffect(c, func() state.Cleanup {
		w.name(page, title)
		return func() { w.name(page, "") }
	}, state.On(page, title))
}

// name records what a page shows now, empty for its own title.
func (w *window) name(page, title string) {
	w.history.Update(func(h history) history {
		titles := maps.Clone(h.titles)
		if titles == nil {
			titles = map[string]string{}
		}
		if titles[page] = title; title == "" {
			delete(titles, page)
		}
		h.titles = titles
		return h
	})
}

// UseInterrupt is a hook for a page that has something to stop. stop returns true when it stopped or cleared something, and false to let
// the key do what it does otherwise.
func UseInterrupt(c *state.Ctx, stop func(Interrupt) bool) {
	w := state.Use(c, Current).w
	top, _ := ui.UseTop(c)
	i := state.UseMemo(c, func() *interrupter { return &interrupter{} }, state.OnMount)
	state.UseLayoutEffect(c, func() state.Cleanup {
		i.stop, i.top = stop, top
		return nil
	}, state.OnCommit)
	state.UseLayoutEffect(c, func() state.Cleanup {
		w.stops.Update(func(all []*interrupter) []*interrupter { return append(slices.Clone(all), i) })
		return func() {
			w.stops.Update(func(all []*interrupter) []*interrupter {
				return slices.DeleteFunc(slices.Clone(all), func(o *interrupter) bool { return o == i })
			})
		}
	}, state.OnMount)
}

// interrupt offers a key to what is on top of the screen, the newest first. What a dialog covers is not stopped behind it.
func (w *window) interrupt(by Interrupt) bool {
	all := w.stops.Get()
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].top() && all[i].stop(by) {
			return true
		}
	}
	return false
}
