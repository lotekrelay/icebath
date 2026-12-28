package sessions

import (
	"context"
	"slices"
	"strconv"
	"strings"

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

// hitsPage is the number of matches per page.
const hitsPage = 30

// The server's marks around the found words.
const (
	hitOpen  = ">>>"
	hitClose = "<<<"
)

// searching is the search view's state. It outlives the component, so the matches look the same when the user comes back.
type searching struct {
	profile  string                                  // Profile to search. Empty means the window's profile.
	words    *state.Store[string]                    // Words to look for
	narrow   *state.Store[*sessionsv1.SearchRequest] // Where to search, and how to sort the matches
	pages    *state.Store[int]                       // Number of pages to show
	selected *state.Store[string]                    // The selected match's key
}

// newSearching returns the state for a search opened with "[@profile] words", the same argument that /search accepts.
func newSearching(arg string) *searching {
	arg, profile := strings.TrimSpace(arg), ""
	if strings.HasPrefix(arg, "@") {
		profile, arg, _ = strings.Cut(arg[1:], " ")
	}
	return &searching{
		profile:  profile,
		words:    state.NewStore(strings.TrimSpace(arg)),
		narrow:   state.NewStore(&sessionsv1.SearchRequest{}),
		pages:    state.NewStore(1),
		selected: state.NewStore(""),
	}
}

// matches are a search's results.
type matches struct {
	words   string // The search words
	hits    []*sessionsv1.Hit
	more    bool   // There may be more matches
	profile string // The searched profile
}

// read requests every page of matches to show.
func (s *searching) read(ctx context.Context, env *kit.Env) (*matches, error) {
	out := &matches{words: strings.TrimSpace(s.words.Get())}
	if out.words == "" {
		return out, nil
	}
	for page := range s.pages.Get() {
		request := proto.CloneOf(s.narrow.Get())
		request.Query, request.Profile, request.Context = out.words, s.profile, true
		if !request.GetUnlimited() {
			request.Limit, request.Offset = hitsPage, int32(page*hitsPage)
		}
		answer, err := stored(env).Search(ctx, request)
		if err != nil {
			return nil, err
		}
		out.hits, out.profile = append(out.hits, answer.GetHits()...), answer.GetProfile()
		out.more = !request.GetUnlimited() && len(answer.GetHits()) >= hitsPage
		if !out.more {
			break
		}
	}
	return out, nil
}

// hitKey returns a match's key.
func hitKey(h *sessionsv1.Hit) string {
	return strconv.FormatInt(h.GetId(), 10)
}

// search is the view for finding words in every session's messages.
var search = component.New(func(c *state.Ctx, s *searching) element.Node {
	env := kit.Use(c)
	words, narrowed, pages := state.Use(c, s.words), state.Use(c, s.narrow), state.Use(c, s.pages)
	field := state.UseRef(c, component.TextHandle{})
	list := state.UseRef(c, element.FragmentHandle{})
	read := kit.UseQuery(c, func(ctx context.Context) (*matches, error) { return s.read(ctx, env) })
	settled := state.UseDebounce(c, words, typing)
	useReload(c, read.Reload, settled, narrowed, pages)
	narrowing := !proto.Equal(narrowed, &sessionsv1.SearchRequest{})
	order := func(sort string) func() {
		return func() {
			next := proto.CloneOf(s.narrow.Get())
			next.Sort = sort
			s.narrow.Set(next)
		}
	}
	about := kit.T("Search the messages in all of this profile's sessions.")
	if s.profile != "" {
		about = kit.T("Search the messages in every session that belongs to the profile %s.", s.profile)
	}
	return kit.Body(kit.BodyProps{
		About: about,
		Actions: []kit.Action{
			{Label: kit.T("Change words"), Key: "s", Do: func() { field.Current.Focus() }},
			{Label: kit.T("Newest first"), Key: "t", Hidden: narrowed.GetSort() == "newest", Do: order("newest")},
			{Label: kit.T("Best match first"), Key: "t", Hidden: narrowed.GetSort() != "newest", Do: order("")},
			{Label: kit.T("Filter"), Key: "f", Do: func() { narrowSearch(env, s) }},
			{Label: kit.T("Clear the filter"), Key: "x", Hidden: !narrowing, Do: func() { s.narrow.Set(&sessionsv1.SearchRequest{}) }},
			{Label: kit.T("More matches"), Key: "m", Hidden: !read.Value.further(), Do: func() { s.pages.Update(func(n int) int { return n + 1 }) }},
		},
	},
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: "search-words", AutoFocus: words == "", Style: style.Style{Height: 1, FlexShrink: style.Off}},
				Value: state.Bind(words, func(next string) {
					s.words.Set(next)
					s.pages.Set(1)
				}),
			},
			Ref: field, Placeholder: kit.T("Words, or \"an exact phrase\""),
			OnSubmit: func(string) {
				read.Reload()
				list.Current.Focus()
			},
		}}),
		kit.Load(read, func(m *matches) element.Node {
			switch {
			case m.words == "":
				return kit.Empty(kit.T("Type the words to look for."))
			case len(m.hits) == 0:
				return kit.Empty(kit.T("No message contains these words."))
			}
			return element.FragmentWithRef(list, focused(hits(hitsProps{s: s, found: m})))
		}),
	)
})

// further reports whether there may be more matches to load.
func (m *matches) further() bool { return m != nil && m.more }

// hitsProps are the props for hits.
type hitsProps struct {
	s     *searching
	found *matches
}

// hits lists the matches and shows the messages around the selected match.
var hits = component.New(func(c *state.Ctx, props hitsProps) element.Node {
	env := kit.Use(c)
	theme := state.Use(c, app.Theme)
	all := props.found.hits
	keys := make([]string, len(all))
	for i, h := range all {
		keys[i] = hitKey(h)
	}
	selected := useSelected(c, props.s.selected, keys)
	current := all[max(slices.Index(keys, selected.Get()), 0)]
	at := sessionProps{id: current.GetSessionId(), profile: props.found.profile}
	name := kit.Or(line(current.GetTitle()), kit.T("Untitled session"))
	actions := []kit.Action{
		{Label: kit.T("Open the session"), Key: "o", Primary: true, Do: openSession(env, at.id, at.profile)},
		{Label: kit.T("View in transcript"), Key: "v", Run: func(ctx context.Context) error {
			from, err := promptBefore(ctx, env, at, current.GetId())
			if err != nil {
				return err
			}
			env.Push(name, kit.Body(kit.BodyProps{}, transcript(startingAt(at, from, current.GetId()))))
			return nil
		}},
		{Label: kit.T("Details"), Key: "i", Do: func() { details(env, at.id, at.profile, name) }},
		{Label: kit.T("Branch"), Key: "b", Run: func(ctx context.Context) error { return branchBefore(ctx, env, at, 0) }},
	}
	kit.UseActions(c, kit.T("Match"), actions...)

	table := component.List(component.ListProps[*sessionsv1.Hit]{
		Collection: component.Collection[*sessionsv1.Hit]{
			Props: component.Props{Label: kit.T("Matches"), Style: kit.Fill}, Items: all, ItemKey: hitKey, ItemText: (*sessionsv1.Hit).GetSnippet,
			Selected: selected, ScrollMargin: 1,
			OnActivate: func(e component.Entry[*sessionsv1.Hit]) { env.OpenSession(e.Item.GetSessionId(), at.profile) },
		},
		RowHeight: func(*sessionsv1.Hit, int) int { return 3 },
		Render:    func(e component.Entry[*sessionsv1.Hit]) element.Node { return hitRow(theme, e.Item) },
	})
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		kit.Split("search-matches", 0.55, table, kit.Panel(kit.T("Around the match"), around(theme, current))),
		kit.Buttons(actions...),
	)
})

// hitRow draws a match: its session, its author, and the text around the found words.
func hitRow(theme style.Theme, h *sessionsv1.Hit) element.Node {
	who, tone := roleOf(&sessionsv1.Message{Role: h.GetRole()})
	return component.Col(component.Props{Padding: style.Edges{Bottom: 1}},
		component.Row(component.Props{Gap: 1},
			component.Text(kit.Or(line(h.GetTitle()), kit.T("Untitled session")), style.Style{
				Ink: style.Ink{FG: theme.FGHighlight, Attrs: style.Bold}, TextWrap: style.WrapTruncate,
			}),
			kit.Badge(kit.Or(h.GetToolTitle(), who), tone),
			component.Text(sum(ago(h.GetTime()), sourceOf(h.GetSource())), style.Style{
				Ink: style.Ink{FG: theme.FGSecondary}, TextWrap: style.WrapTruncate,
			}),
		),
		component.RichText(component.Props{}, highlighted(theme, line(h.GetSnippet()))...),
	)
}

// around shows the messages next to a match. It also warns when another process is running the session or when the message has a newer
// version.
func around(theme style.Theme, h *sessionsv1.Hit) element.Node {
	var rows []element.Node
	if o := h.GetOwner(); o.GetProcess() != "" && !o.GetHere() {
		rows = append(rows, kit.Banner(style.Warning,
			kit.T("Another icebath process on %s is running this session. Branch it to continue it here.", kit.Or(o.GetHost(), "-"))))
	}
	if h.GetSuperseded() {
		rows = append(rows, kit.Banner(style.Warning, kit.T("The session has a newer version of this message.")))
	}
	for _, n := range h.GetContext() {
		who, tone := roleOf(&sessionsv1.Message{Role: n.GetRole()})
		rows = append(rows, component.Col(component.Props{},
			component.Row(component.Props{}, kit.Badge(who, tone)),
			component.RichText(component.Props{}, highlighted(theme, strings.TrimSpace(n.GetText()))...)))
	}
	rows = append(rows, kit.Facts(
		kit.Fact{Label: kit.T("Session"), Value: h.GetSessionId()},
		kit.Fact{Label: kit.T("Started"), Value: when(h.GetSessionStarted())},
		kit.Fact{Label: kit.T("Written"), Value: when(h.GetTime())},
		kit.Fact{Label: kit.T("Model"), Value: h.GetModel()},
		kit.Fact{Label: kit.T("Tool"), Value: kit.Or(h.GetToolTitle(), h.GetToolName())},
	))
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, rows...))
}

// highlighted returns a text with the found words in color.
func highlighted(theme style.Theme, said string) []text.Span {
	var spans []text.Span
	for {
		before, rest, ok := strings.Cut(said, hitOpen)
		found, after, closed := strings.Cut(rest, hitClose)
		if !ok || !closed {
			return append(spans, text.Span{Text: said})
		}
		spans = append(spans, text.Span{Text: before},
			text.Span{Text: found, Ink: style.Ink{FG: theme.Primary, Attrs: style.Bold}})
		said = after
	}
}

// promptBefore returns the prompt ID for a message. That is the newest prompt at or before the message, or 0 if there is no such prompt.
func promptBefore(ctx context.Context, env *kit.Env, at sessionProps, id int64) (int64, error) {
	entries, err := timeline(ctx, env, at)
	if err != nil {
		return 0, err
	}
	found := int64(0)
	for _, e := range entries {
		if e.GetMessage() <= id {
			found = max(found, e.GetMessage())
		}
	}
	return found, nil
}

// narrowSearch asks where to search and how to sort the matches.
func narrowSearch(env *kit.Env, s *searching) {
	env.Ask(kit.T("Filter the search"), kit.FormProps{
		Message: s.narrow.Get(), Yes: kit.T("Search"),
		Only: []string{
			"sort", "roles", "after", "before", "sources", "exclude_sources", "sessions", "source_scope", "include_inactive", "compacted_in", "unlimited",
		},
		Labels: map[string]string{
			"sort": kit.T("Order"), "roles": kit.T("Written by"), "after": kit.T("Written after"), "before": kit.T("Written before"),
			"sources": kit.T("Sources"), "exclude_sources": kit.T("Sources to leave out"), "sessions": kit.T("Only these sessions"),
			"sessions.ids": kit.T("Session IDs"), "source_scope": kit.T("Limit to these sources"), "source_scope.names": kit.T("Sources"),
			"include_inactive": kit.T("Include messages that were taken back"), "compacted_in": kit.T("Only messages summarized in this session"),
			"unlimited": kit.T("All matches at once"),
		},
		Hints: map[string]string{
			"roles":              kit.T("One per line: user, assistant or tool."),
			"sources":            kit.T("One per line, such as cron or telegram."),
			"exclude_sources":    kit.T("One per line, such as cron or telegram."),
			"sessions":           kit.T("Without an ID, every session is searched."),
			"sessions.ids":       kit.T("One per line."),
			"source_scope":       kit.T("Applies in addition to the sources above. Without a name, every source is searched."),
			"source_scope.names": kit.T("One per line, such as cron or telegram."),
			"compacted_in":       kit.T("A session ID."),
		},
		Choices: map[string][]kit.Choice{"sort": {
			{Value: "newest", Label: kit.T("Newest first")}, {Value: "oldest", Label: kit.T("Oldest first")},
		}},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*sessionsv1.SearchRequest)
			// An empty scope does not match anything, so a scope without entries is left out.
			if len(request.GetSessions().GetIds()) == 0 {
				request.Sessions = nil
			}
			if len(request.GetSourceScope().GetNames()) == 0 {
				request.SourceScope = nil
			}
			s.pages.Set(1)
			s.narrow.Set(request)
			return nil
		},
	})
}
