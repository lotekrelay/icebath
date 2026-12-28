package sessions

import (
	"context"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// listed is how many sessions the browser loads at first, and how many more it loads each time the user asks for more.
const listed = 200

// typing is how long the user has to pause typing before the text is sent to the server.
const typing = 250 * time.Millisecond

// browsing is the browser's state: its argument, the search words and the list's filters. It outlives the component, so the list looks
// the same when the user comes back from a page above it.
type browsing struct {
	arg      string                           // The view's argument, until it has been looked up
	words    *state.Store[string]             // Words to find in the ID, the title or the first message
	filter   *state.Store[*narrowed]          // Typed conditions, or nil without a filter
	show     *state.Store[*sessionsv1.Filter] // Kinds of sessions to list, and their order
	limit    *state.Store[int32]              // Maximum number of sessions to list
	selected *state.Store[string]             // The selected session's ID
	running  *state.Store[string]             // The selected running session's ID
	tab      *state.Store[string]             // The visible tab's ID
}

// narrowed is a filter that the user typed as conditions.
type narrowed struct {
	values  map[string]string  // Condition texts by key
	filter  *sessionsv1.Filter // The server's filter for these conditions
	summary string             // The filter in words
}

// newBrowsing returns the state for a browser opened with arg. An empty arg or "all" lists every session, a session ID opens that
// session, and anything else is words to look for.
func newBrowsing(arg string) *browsing {
	arg = strings.TrimSpace(arg)
	if strings.EqualFold(arg, "all") {
		arg = ""
	}
	return &browsing{
		arg:      arg,
		words:    state.NewStore(""),
		filter:   state.NewStore((*narrowed)(nil)),
		show:     state.NewStore(&sessionsv1.Filter{}),
		limit:    state.NewStore(int32(listed)),
		selected: state.NewStore(""),
		running:  state.NewStore(""),
		tab:      state.NewStore("sessions"),
	}
}

// request returns the list's current filter.
func (b *browsing) request() *sessionsv1.Filter {
	f := proto.CloneOf(b.show.Get())
	if n := b.filter.Get(); n != nil {
		// The conditions never turn off something the user chose to show.
		proto.Merge(f, n.filter)
	}
	f.Profile, f.Search, f.Limit, f.Tree, f.Status = "", strings.TrimSpace(b.words.Get()), b.limit.Get(), true, true
	return f
}

// resume is the sessions view: all sessions, the running sessions, and the session store's notices.
var resume = component.New(func(c *state.Ctx, b *browsing) element.Node {
	env := kit.Use(c)
	notices := useNotices(c)
	opening, setOpening := state.UseState(c, b.arg != "")
	state.UseEffect(c, func() state.Cleanup {
		if b.arg == "" {
			return nil
		}
		arg := b.arg
		b.arg = ""
		go func() {
			// Only a complete session ID opens a session. Anything else is words to look for.
			found, err := stored(env).Resolve(env.Life(), &sessionsv1.ResolveRequest{Ref: arg})
			if err == nil && found.GetSession().GetId() == arg {
				env.OpenSession(arg, found.GetSession().GetProfile())
			} else {
				b.words.Set(arg)
			}
			setOpening(false)
		}()
		return nil
	}, state.OnMount)
	if opening {
		return kit.Loading(kit.T("Looking for the session"))
	}
	badge := ""
	if len(notices.said) > 0 {
		badge = kit.Number(len(notices.said))
	}
	return tabs(tabsProps{at: b.tab, all: []kit.Tab{
		{ID: "sessions", Label: kit.T("All sessions"), Content: browser(b)},
		{ID: "running", Label: kit.T("Running"), Content: running(b)},
		{ID: "notices", Label: kit.T("Notices"), Badge: badge, Content: noticeList(notices)},
	}})

})

// browser shows the profile's sessions as a tree, with the actions for each session.
var browser = component.New(func(c *state.Ctx, b *browsing) element.Node {
	env := kit.Use(c)
	chat := kit.UseSession(c)
	words, filter, show, limit := state.Use(c, b.words), state.Use(c, b.filter), state.Use(c, b.show), state.Use(c, b.limit)
	field := state.UseRef(c, component.TextHandle{})
	rows := state.UseRef(c, element.FragmentHandle{})

	changed := useChanges(c)
	list := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.ListResponse, error) {
		return stored(env).List(ctx, &sessionsv1.ListRequest{Filter: b.request()})
	})
	useReload(c, list.Reload, changed.Value, state.UseDebounce(c, words, typing), filter, show, limit)

	folder := serverFolder(env)
	here := folder != "" && show.GetFolder() == folder
	setShow := func(change func(f *sessionsv1.Filter)) {
		next := proto.CloneOf(b.show.Get())
		change(next)
		b.show.Set(next)
	}
	actions := []kit.Action{
		{Label: kit.T("New"), Key: "n", Primary: true, Do: env.NewSession},
		{Label: kit.T("New with options"), Key: "w", Do: func() { create(env) }},
		{Label: kit.T("Continue"), Key: "c", Do: func() { continueHere(env) }},
		{Label: kit.T("Go to"), Key: "g", Do: func() { goTo(env) }},
		{Label: kit.T("Filter"), Key: "f", Do: func() { narrow(env, b) }},
		{Label: kit.T("Clear the filter"), Key: "x", Hidden: filter == nil, Do: func() { b.filter.Set(nil) }},
		{Label: kit.T("Show"), Key: "v", Do: func() { showing(env, b) }},
		{Label: kit.T("This folder only"), Key: "t", Hidden: folder == "" || here,
			Do: func() { setShow(func(f *sessionsv1.Filter) { f.Folder = folder }) }},
		{Label: kit.T("Every folder"), Key: "t", Hidden: !here, Do: func() { setShow(func(f *sessionsv1.Filter) { f.Folder = "" }) }},
		{Label: kit.T("More"), Key: "m", Hidden: !list.Value.GetMore(), Do: func() { b.limit.Update(func(n int32) int32 { return n + listed }) }},
		{Label: kit.T("Reload"), Key: "r", Do: list.Reload},
	}
	kit.UseActions(c, kit.T("This view"), kit.Action{Label: kit.T("Find a session"), Key: "s", Do: func() { field.Current.Focus() }})

	var narrowing element.Node
	if filter != nil {
		narrowing = kit.Banner(style.Primary, kit.T("Filter: %s.", filter.summary))
	}
	return kit.Body(kit.BodyProps{Actions: actions, Plain: true},
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "session-words", Style: style.Style{Height: 1, FlexShrink: style.Off}},
					Value: state.Bind(words, b.words.Set),
				},
				Ref: field, Placeholder: kit.T("Search IDs, titles and first messages"),
				OnSubmit: func(string) { rows.Current.Focus() },
			},
		}),
		narrowing,
		kit.Load(list, func(r *sessionsv1.ListResponse) element.Node {
			return element.FragmentWithRef(rows, tree(treeProps{b: b, list: r, chat: chat.ID, reload: list.Reload}))
		}),
	)
})

// treeProps are the props for tree.
type treeProps struct {
	b      *browsing
	list   *sessionsv1.ListResponse
	chat   string // The chat's session ID
	reload func()
}

// tree is the session table, with each session below its parent.
var tree = component.New(func(c *state.Ctx, props treeProps) element.Node {
	env := kit.Use(c)
	theme := state.Use(c, app.Theme)
	listed := props.list.GetSessions()
	keys := make([]string, len(listed))
	for i, s := range listed {
		keys[i] = s.GetId()
	}
	selected := useSelected(c, props.b.selected, keys)
	var current *sessionsv1.Session
	for _, s := range listed {
		if s.GetId() == selected.Get() {
			current = s
		}
	}
	empty := kit.T("No session matches. Choose \"Show\" to list archived, hidden and empty sessions too.")
	small := state.Use(c, state.Select(app.Viewport, func(size style.Size) bool { return size.W < 110 }))
	columns := []kit.Column[*sessionsv1.Session]{
		{
			Title: kit.T("Session"), Width: style.Fr(1), Text: titleOf,
			Cell: func(s *sessionsv1.Session) element.Node { return titleCell(theme, s, s.GetId() == props.chat) },
		},
		{
			Title: kit.T("State"), Width: 12, Text: func(s *sessionsv1.Session) string { said, _ := standing(s); return said },
			Tone: func(s *sessionsv1.Session) style.Tone { _, tone := standing(s); return tone },
		},
	}
	if !small {
		columns = append(columns, kit.Column[*sessionsv1.Session]{
			Title: kit.T("From"), Width: 19, Quiet: true, Text: (*sessionsv1.Session).GetSourceTitle,
		})
	}
	columns = append(columns,
		kit.Column[*sessionsv1.Session]{
			Title: kit.T("Messages"), Width: 9, Align: style.End, Text: func(s *sessionsv1.Session) string { return kit.Number(s.GetMessages()) },
		},
		kit.Column[*sessionsv1.Session]{
			Title: kit.T("Last used"), Width: 17, Quiet: true, Text: func(s *sessionsv1.Session) string { return ago(s.GetUpdated()) },
		},
	)
	table := kit.Table(kit.TableProps[*sessionsv1.Session]{
		Label: kit.T("Sessions"), Items: listed, Key: (*sessionsv1.Session).GetId, Empty: empty, NoSort: true, Selected: selected,
		OnOpen: func(s *sessionsv1.Session) { env.OpenSession(s.GetId(), s.GetProfile()) },
		Actions: func(s *sessionsv1.Session) []kit.Action {
			return append([]kit.Action{
				{Label: kit.T("Details"), Key: "i", Do: func() { details(env, s.GetId(), s.GetProfile(), titleOf(s)) }},
			}, changes(env, s, props.reload)...)
		},
		Columns: columns,
	})
	var about element.Node
	if current != nil {
		about = aboutLine(current)
	}
	var left element.Node
	if props.list.GetArchived() {
		left = kit.Quiet(kit.T("Archived sessions are left out. Choose \"Show\" to list them."))
	}
	return component.Col(component.Props{Style: kit.Fill}, focused(table), about, left)
})

// titleCell draws a session's title, indented below its parent. Its marks come before the title, and its relation to the parent comes
// after it.
func titleCell(theme style.Theme, s *sessionsv1.Session, chat bool) element.Node {
	spans := []text.Span{{Text: strings.Repeat("  ", int(s.GetDepth()))}}
	if s.GetDepth() > 0 {
		spans = append(spans, text.Span{Text: "└ ", Ink: style.Ink{FG: theme.FGSecondary}})
	}
	if s.GetUnread() {
		spans = append(spans, text.Span{Text: "● ", Ink: style.Ink{FG: theme.Primary}})
	}
	if s.GetPinned() {
		spans = append(spans, text.Span{Text: "★ ", Ink: style.Ink{FG: theme.Warning}})
	}
	ink := style.Ink{}
	if s.GetUnread() || chat {
		ink = style.Ink{FG: theme.FGHighlight, Attrs: style.Bold}
	}
	spans = append(spans, text.Span{Text: titleOf(s), Ink: ink})
	if chat {
		spans = append(spans, text.Span{Text: "  " + kit.T("in the chat"), Ink: style.Ink{FG: theme.Primary}})
	}
	if from := s.GetRelationTitle(); from != "" {
		spans = append(spans, text.Span{Text: "  " + line(from), Ink: style.Ink{FG: theme.FGSecondary}})
	}
	return component.RichText(component.Props{Style: style.Style{TextWrap: style.WrapTruncate}}, spans...)
}

// standing returns a session's status in a word or two, and the status color.
func standing(s *sessionsv1.Session) (string, style.Tone) {
	live := s.GetLive()
	switch {
	case live.GetWaiting():
		return kit.T("Needs you"), style.Warning
	case live.GetBusy() || s.GetTurnRunning():
		return kit.T("Working"), style.Success
	case live.GetFailed() || s.GetStatus() == "error":
		return kit.T("Failed"), style.Danger
	case live != nil:
		return kit.T("Open"), style.Primary
	case s.GetArchived():
		return kit.T("Archived"), style.Neutral
	case s.GetHidden():
		return kit.T("Hidden"), style.Neutral
	case s.GetStatus() == "interrupted":
		return kit.T("Interrupted"), style.Warning
	}
	return "", style.Neutral
}

// waitsFor returns the text for a waiting session, given the server's word for the reason.
func waitsFor(on string) string {
	switch on {
	case "approval":
		return kit.T("Waiting for approval")
	case "questions":
		return kit.T("Waiting for your answers")
	case "account":
		return kit.T("Waiting for you to choose an account")
	}
	return kit.T("Waiting for you")
}

// aboutLine shows more about the selected session: its current activity, where it works, and how it started.
func aboutLine(s *sessionsv1.Session) element.Node {
	doing := ""
	if live := s.GetLive(); live.GetWaiting() {
		doing = waitsFor(live.GetWaitingOn())
	} else if live.GetActivity() != "" {
		doing = line(live.GetActivity())
	}
	said := sum(doing, s.GetId(), s.GetSourceTitle(), s.GetDirectory(), s.GetGitBranch(), s.GetModel())
	preview := line(kit.Or(s.GetFirstBranchMessage(), s.GetPreview()))
	short := style.Style{TextWrap: style.WrapTruncate}
	return component.Col(component.Props{FlexShrink: style.Off, Padding: style.XY(1, 0)},
		component.Text(said, short),
		component.Text(preview, short),
	)
}

// showing asks which kinds of sessions to list, and in what order.
func showing(env *kit.Env, b *browsing) {
	env.Ask(kit.T("Choose what to list"), kit.FormProps{
		Message: b.show.Get(), Yes: kit.T("Show"),
		Only: []string{
			"include_empty", "include_archived", "include_children", "include_hidden", "only_pinned", "only_archived", "only_owned",
			"by_start", "keep_pins", "folder", "relations", "exclude_sources",
		},
		Labels: map[string]string{
			"include_empty": kit.T("Sessions without a message"), "include_archived": kit.T("Archived sessions"),
			"include_children": kit.T("Subagent sessions"), "include_hidden": kit.T("Hidden sessions"),
			"only_pinned": kit.T("Pinned sessions only"), "only_archived": kit.T("Archived sessions only"),
			"only_owned": kit.T("Running sessions only"), "by_start": kit.T("Sort by start time, newest first"),
			"keep_pins": kit.T("Always list pinned sessions"), "folder": kit.T("Folder"),
			"relations": kit.T("Only sessions with this relation to their parent"), "exclude_sources": kit.T("Sources to leave out"),
		},
		Hints: map[string]string{
			"relations":       kit.T("One per line: continuation, branch, subagent, fork or spawned."),
			"exclude_sources": kit.T("One per line, such as cron or telegram."),
			"by_start":        kit.T("Otherwise the most recently used session comes first."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			b.show.Set(m.(*sessionsv1.Filter))
			return nil
		},
	})
}
