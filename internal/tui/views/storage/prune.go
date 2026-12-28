package storage

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the pruning view.
const (
	partStartup = "startup"
	partDelete  = "delete"
	partArchive = "archive"
	partUnused  = "unused"
)

// cleaning is the pruning view's state. It outlives the components, so the view looks the same when the user returns from a page on top
// of it.
type cleaning struct {
	profile string
	tab     *state.Store[string]
	setting *state.Store[string] // Selected setting
	remove  *sweeping
	archive *sweeping
	unused  *idling
	start   *starting
}

// newPruning returns the state for a view that opens on the given tab, with the filter conditions from a slash command's options.
func newPruning(profile, tab string, given asked) *cleaning {
	conditionsFor := func(part string) map[string]string {
		if part == tab {
			return given.conditionsOf()
		}
		return nil
	}
	return &cleaning{
		profile: profile, tab: state.NewStore(tab), setting: state.NewStore(""), start: &starting{},
		remove:  newSweeping(profile, false, conditionsFor(partDelete)),
		archive: newSweeping(profile, true, conditionsFor(partArchive)),
		unused:  &idling{profile: profile, days: state.NewStore(1.0), selected: state.NewStore("")},
	}
}

// renderPruning returns the pruning view for "[on|off|later|status]", the same argument that /autoprune takes.
func renderPruning(arg string) element.Node {
	profile, rest := splitProfile(arg)
	s := newPruning(profile, partStartup, asked{})
	switch verb := strings.ToLower(strings.TrimSpace(rest)); verb {
	case "on", "off", "later":
		s.start.run = func(env *kit.Env) { askAutoPrune(env, verb, nil) }
	case partDelete, partArchive, partUnused:
		s.tab.Set(verb)
	}
	return pruning(s)
}

// pruning is the view for deleting and archiving old sessions.
func pruning(s *cleaning) *element.Element {
	return element.New(func(c *state.Ctx, s *cleaning) element.Node {
		useStart(c, s.start)
		return kit.Body(kit.BodyProps{},
			aboutProfile(s.profile),
			tabs(tabsProps{at: s.tab, all: []kit.Tab{
				{ID: partStartup, Label: kit.T("At startup"), Content: startup(s)},
				{ID: partDelete, Label: kit.T("Delete"), Content: sweep(s.remove)},
				{ID: partArchive, Label: kit.T("Archive"), Content: sweep(s.archive)},
				{ID: partUnused, Label: kit.T("Never used"), Content: unused(s.unused)},
			}}),
		)
	}, s)
}

// sweeping is the state for deleting or archiving by filter: the conditions and the matching sessions to leave out.
type sweeping struct {
	profile  string
	archive  bool // Archives the sessions instead of deleting them
	narrow   *narrowing
	every    *state.Store[bool]            // Includes all sessions, even when they do not match the conditions
	left     *state.Store[map[string]bool] // Matching sessions to leave out, by ID
	selected *state.Store[string]
}

func newSweeping(profile string, archive bool, values map[string]string) *sweeping {
	use := sessionsv1.FilterUse_FILTER_USE_DELETE
	if archive {
		use = sessionsv1.FilterUse_FILTER_USE_ARCHIVE
	}
	return &sweeping{
		profile: profile, archive: archive, narrow: newNarrowing(profile, use, values), every: state.NewStore(false),
		left: state.NewStore(map[string]bool{}), selected: state.NewStore(""),
	}
}

// swept is a preview for deleting or archiving.
type swept struct {
	filter        *sessionsv1.Filter
	summary       string // Readable description of the filter
	problem       string // Reason why the filter is not available
	sessions      []*sessionsv1.Session
	owned, pinned int32
	estimate      *sessionsv1.PruneEstimate
	counts        *sessionsv1.PruneCounts
}

// filter asks the server to parse the conditions into a filter. When every is set, a delete applies only the archived and pinned
// conditions, and an archive applies only the idle and running conditions.
func (s *sweeping) filter(ctx context.Context, env *kit.Env) (*sessionsv1.ParseFilterResponse, error) {
	values, err := s.narrow.started(ctx, env)
	if err != nil {
		return nil, err
	}
	if !s.every.Get() {
		return s.narrow.read(ctx, env, s.narrow.use, values)
	}
	keep, use := []string{"archived", "pinned"}, s.narrow.use
	if s.archive {
		// The server rejects an archive filter with only an idle time, so this filter is parsed without a specific use.
		keep, use = []string{"idle"}, sessionsv1.FilterUse_FILTER_USE_UNSPECIFIED
	}
	few := map[string]string{}
	for _, key := range keep {
		few[key] = values[key]
	}
	parsed, err := s.narrow.read(ctx, env, use, few)
	if err == nil && s.archive && parsed.GetFilter() != nil {
		parsed.Filter.IncludeOwned = values["running"] == "true"
	}
	return parsed, err
}

// look finds the matching sessions without changing anything.
func (s *sweeping) look(ctx context.Context, env *kit.Env) (*swept, error) {
	parsed, err := s.filter(ctx, env)
	if err != nil {
		return nil, err
	}
	out := &swept{filter: parsed.GetFilter(), summary: parsed.GetSummary()}
	if problems := parsed.GetProblems(); len(problems) > 0 {
		all := make([]string, len(problems))
		for i, p := range problems {
			all[i] = p.GetError()
		}
		out.problem = strings.Join(all, " ")
		return out, nil
	}
	if s.archive {
		answer, err := stored(env).Archive(ctx, &sessionsv1.ArchiveRequest{Filter: out.filter, DryRun: true, Every: s.every.Get()})
		if err != nil {
			return nil, err
		}
		out.sessions, out.owned, out.pinned = answer.GetSessions(), answer.GetOwned(), answer.GetPinned()
		return out, nil
	}
	request := &sessionsv1.PruneRequest{Filter: out.filter, DryRun: true, Every: s.every.Get()}
	answer, err := stored(env).Prune(ctx, request)
	if err != nil {
		return nil, err
	}
	out.sessions, out.owned, out.pinned = answer.GetSessions(), answer.GetOwned(), answer.GetPinned()
	guess, err := stored(env).Prune(ctx, &sessionsv1.PruneRequest{Filter: out.filter, Estimate: true, Whole: true, Every: s.every.Get()})
	if err != nil {
		return nil, err
	}
	out.estimate, out.counts = guess.GetEstimate(), guess.GetCounts()
	return out, nil
}

// notes describes the filter's result and the matching sessions that will be kept.
func (s *sweeping) notes(w *swept, every bool, taken int) element.Node {
	if w.problem != "" {
		return kit.Banner(style.Warning, w.problem)
	}
	first := kit.T("The filter: %s.", w.summary)
	switch {
	case every && s.archive:
		first = kit.T("Every idle session: %s.", w.summary)
	case every:
		first = kit.T("Every ended session in the profile.")
	case w.summary == "":
		first = kit.T("No condition is set, so every session unused for longer than the profile's retention time matches.")
	}
	all := []string{kit.N(taken, "%d session is chosen.", "%d sessions are chosen.", taken)}
	if e := w.estimate; e.GetPrunable() > 0 {
		all = append(all, kit.T("The complete conversations have %s of messages in %d of the store's %d sessions.",
			kit.Size(float64(e.GetPrunableBytes())), e.GetPrunable(), e.GetTotal()))
	}
	if w.pinned > 0 {
		all = append(all, kit.N(w.pinned, "%d pinned session also matches but will be kept.", "%d pinned sessions also match but will be kept.", w.pinned))
	}
	if open := max(int64(w.owned), w.counts.GetOpen()); open > 0 {
		all = append(all, kit.N(open, "%d running session also matches but will be kept.", "%d running sessions also match but will be kept.", open))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, kit.Banner(style.Primary, first), kit.Quiet(strings.Join(all, " ")))
}

// sweep shows the sessions that would be deleted or archived, and runs the action.
var sweep = component.New(func(c *state.Ctx, s *sweeping) element.Node {
	env := kit.Use(c)
	values, every, left := state.Use(c, s.narrow.values), state.Use(c, s.every), state.Use(c, s.left)
	read := kit.UseQuery(c, func(ctx context.Context) (*swept, error) { return s.look(ctx, env) }, values, every)
	w := read.Value
	if w == nil {
		w = &swept{}
	}
	var taken []*sessionsv1.Session
	for _, one := range w.sessions {
		if !left[one.GetId()] {
			taken = append(taken, one)
		}
	}
	selected := rowsOf(c, s.selected, w.sessions, (*sessionsv1.Session).GetId)
	n := len(taken)
	do := kit.Action{Label: kit.T("Delete sessions"), Key: "d", Tone: style.Danger, Primary: true, Disabled: n == 0,
		Confirm: kit.N(n, "Delete %d session with its messages? This cannot be undone.", "Delete %d sessions with their messages? This cannot be undone.", n),
		Run:     func(ctx context.Context) error { return s.remove(ctx, env, w.filter, taken, false, read.Reload) }}
	all, conditions := kit.T("Every ended session"), kit.T("Back to the conditions")
	about := kit.T("Delete old sessions permanently. The list shows the sessions to delete. Pinned and archived sessions are kept unless a condition includes them.")
	if s.archive {
		do = kit.Action{Label: kit.T("Archive sessions"), Key: "d", Primary: true, Disabled: n == 0,
			Confirm: kit.N(n, "Archive %d session? It disappears from the lists, and you can restore it later.",
				"Archive %d sessions? They disappear from the lists, and you can restore them later.", n),
			Run: func(ctx context.Context) error { return s.store(ctx, env, w.filter, taken, read.Reload) }}
		all = kit.T("Every idle session")
		about = kit.T("Remove old sessions from the lists without deleting them. The list below shows the sessions to archive.")
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		do,
		{Label: kit.T("Conditions"), Key: "f", Hidden: every, Do: func() { s.narrow.ask(env, kit.T("Which sessions")) }},
		{Label: all, Key: "v", Hidden: every, Do: func() { s.every.Set(true) }},
		{Label: conditions, Key: "v", Hidden: !every, Do: func() { s.every.Set(false) }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}},
		kit.Load(read, func(w *swept) element.Node {
			empty := kit.T("No session matches.")
			if w.problem != "" {
				empty = kit.T("Set the conditions to see which sessions match.")
			}
			return column(
				s.notes(w, every, n),
				component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
					columns := append([]kit.Column[*sessionsv1.Session]{{Title: "", Width: 2, Text: func(one *sessionsv1.Session) string {
						if left[one.GetId()] {
							return " "
						}
						return "✓"
					}, Tone: func(*sessionsv1.Session) style.Tone { return style.Success }}}, sessionColumns(size.W >= 100)...)
					return focused(kit.Table(kit.TableProps[*sessionsv1.Session]{
						Label: kit.T("Sessions"), Items: w.sessions, Key: (*sessionsv1.Session).GetId, Selected: selected, Empty: empty,
						Filter: len(w.sessions) > 12, Columns: columns,
						OnOpen: func(one *sessionsv1.Session) { env.Push(titleOf(one), recapPage(one.GetId(), one.GetProfile())) },
						Actions: func(one *sessionsv1.Session) []kit.Action {
							label := kit.T("Leave out")
							if left[one.GetId()] {
								label = kit.T("Include")
							}
							return []kit.Action{
								{Label: label, Key: "x", Do: func() {
									s.left.Update(func(all map[string]bool) map[string]bool {
										next := map[string]bool{}
										for id, out := range all {
											next[id] = out
										}
										next[one.GetId()] = !all[one.GetId()]
										return next
									})
								}},
								{Label: kit.T("Open in the chat"), Key: "o", Do: func() { env.OpenSession(one.GetId(), one.GetProfile()) }},
							}
						},
					}))
				}),
			)
		}),
	)
})

// only narrows a filter to some of its matching sessions.
func only(filter *sessionsv1.Filter, taken []*sessionsv1.Session) *sessionsv1.Filter {
	filter = proto.CloneOf(filter)
	filter.Ids = make([]string, len(taken))
	for i, s := range taken {
		filter.Ids[i] = s.GetId()
	}
	return filter
}

// contended reports whether the server rejected a delete because another program has the store open. A forced delete ignores that.
func contended(err error) bool {
	refusal, ok := icebath.RefusalOf(err)
	return ok && refusal.Session == nil && refusal.Code == connect.CodeAborted
}

// remove deletes sessions. When another program has the store open, it asks whether to delete anyway.
func (s *sweeping) remove(ctx context.Context, env *kit.Env, filter *sessionsv1.Filter, taken []*sessionsv1.Session, force bool, done func()) error {
	answer, err := stored(env).Prune(ctx, &sessionsv1.PruneRequest{
		Filter: only(filter, taken), Force: force, Every: s.every.Get(), RequestId: uuid.NewString(),
	})
	if contended(err) && !force {
		askForce(env, err, func(ctx context.Context) error { return s.remove(ctx, env, filter, taken, true, done) })
		return nil
	}
	if err != nil {
		return err
	}
	done()
	pruned(env, answer)
	return nil
}

// askForce asks whether to delete even though another program has the store open.
func askForce(env *kit.Env, why error, again func(ctx context.Context) error) {
	env.Confirm(kit.Confirmation{
		Title: kit.T("Another program has the store open"), Tone: style.Warning, Yes: kit.T("Delete anyway"),
		Body: kit.Said(why), Run: again,
	})
}

// pruned shows a delete's result in a toast.
func pruned(env *kit.Env, r *sessionsv1.PruneResponse) {
	var more []string
	if n := len(r.GetSkipped()); n > 0 {
		more = append(more, kit.N(n, "%d conversation was kept because it is in use.", "%d conversations were kept because they are in use.", n))
	}
	if n := r.GetPinned(); n > 0 {
		more = append(more, kit.N(n, "%d pinned conversation was kept.", "%d pinned conversations were kept.", n))
	}
	if n := r.GetRoutes(); n > 0 {
		more = append(more, kit.N(n, "%d chat starts over with its next message.", "%d chats start over with their next message.", n))
	}
	if r.GetVacuumed() {
		more = append(more, kit.T("The store was compacted."))
	}
	tone := style.Success
	if r.GetStoppedEarly() {
		tone = style.Warning
		more = append(more, kit.T("Another program kept the store busy, so some sessions remain. Try deleting them again."))
	}
	n := r.GetDeleted()
	env.Notify(tone, kit.N(n, "%d session was deleted", "%d sessions were deleted", n), strings.Join(more, " "))
}

// store archives sessions. A single session is archived only if it has not changed since the list showed it.
func (s *sweeping) store(ctx context.Context, env *kit.Env, filter *sessionsv1.Filter, taken []*sessionsv1.Session, done func()) error {
	request := &sessionsv1.ArchiveRequest{Filter: only(filter, taken), Every: s.every.Get(), RequestId: uuid.NewString()}
	if len(taken) == 1 {
		request.ExpectedRevision, request.ExpectedGeneration = icebath.Fences(taken[0])
	}
	answer, err := stored(env).Archive(ctx, request)
	if err != nil {
		return err
	}
	done()
	more := ""
	if n := answer.GetOwned(); n > 0 {
		more = kit.N(n, "%d session was not archived because it is running.", "%d sessions were not archived because they are running.", n)
	}
	n := answer.GetArchived()
	env.Notify(style.Success, kit.N(n, "%d session was archived", "%d sessions were archived", n), more)
	return nil
}

// idling is the state for deleting sessions that were opened but never used.
type idling struct {
	profile  string
	days     *state.Store[float64] // Minimum age in days
	selected *state.Store[string]
}

// request returns the request to delete the unused sessions.
func (s *idling) request() *sessionsv1.PruneRequest {
	days := s.days.Get()
	return &sessionsv1.PruneRequest{Filter: &sessionsv1.Filter{Profile: s.profile}, NeverActiveDays: &days}
}

// remove deletes the unused sessions. When another program has the store open, it asks whether to delete anyway.
func (s *idling) remove(ctx context.Context, env *kit.Env, force bool, done func()) error {
	request := s.request()
	request.Force, request.RequestId = force, uuid.NewString()
	answer, err := stored(env).Prune(ctx, request)
	if contended(err) && !force {
		askForce(env, err, func(ctx context.Context) error { return s.remove(ctx, env, true, done) })
		return nil
	}
	if err != nil {
		return err
	}
	done()
	pruned(env, answer)
	return nil
}

// unused lists the sessions that were opened but never used, and can delete them.
var unused = component.New(func(c *state.Ctx, s *idling) element.Node {
	env := kit.Use(c)
	days := state.Use(c, s.days)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.PruneResponse, error) {
		request := s.request()
		request.DryRun = true
		return stored(env).Prune(ctx, request)
	}, days)
	all := read.Value.GetSessions()
	selected := rowsOf(c, s.selected, all, (*sessionsv1.Session).GetId)
	n := len(all)
	shown := strconv.FormatFloat(days, 'g', -1, 64)
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("Chats that were opened but never got an answer from the agent. Pinned and archived sessions are kept."),
		Actions: []kit.Action{
			{Label: kit.T("Delete sessions"), Key: "d", Tone: style.Danger, Primary: true, Disabled: n == 0,
				Confirm: kit.N(n, "Delete %d unused session? A chat app starts a new session with its next message.",
					"Delete %d unused sessions? A chat app starts a new session with its next message.", n),
				Run: func(ctx context.Context) error { return s.remove(ctx, env, false, read.Reload) }},
			{Label: kit.T("Change the age"), Key: "a", Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Minimum age"), Label: kit.T("Days"), Value: shown, Hint: kit.T("Enter 0 to include all unused sessions."),
					Submit: func(_ context.Context, value string) error {
						days, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
						if err != nil || !(days >= 0) || days > 100000 {
							return errors.New(kit.T("Enter a number of days, such as 7."))
						}
						s.days.Set(days)
						return nil
					},
				})
			}},
			{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		},
	},
		kit.Load(read, func(*sessionsv1.PruneResponse) element.Node {
			age := kit.T("Older than %s days.", shown)
			if days == 0 {
				age = kit.T("Any age.")
			}
			return column(
				kit.Quiet(age),
				component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
					return focused(kit.Table(kit.TableProps[*sessionsv1.Session]{
						Label: kit.T("Sessions"), Items: all, Key: (*sessionsv1.Session).GetId, Selected: selected, Filter: n > 12,
						Empty: kit.T("There are no unused sessions."), Columns: sessionColumns(size.W >= 100),
						Actions: func(one *sessionsv1.Session) []kit.Action {
							return []kit.Action{{Label: kit.T("Open in the chat"), Key: "o", Do: func() { env.OpenSession(one.GetId(), one.GetProfile()) }}}
						},
					}))
				}),
			)
		}),
	)
})
