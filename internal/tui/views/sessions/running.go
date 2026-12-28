package sessions

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// working is the server's current activity: its open sessions and the work in them.
type working struct {
	open []*agentv1.LiveSession
	work map[string]*agentv1.RosterSession // Subagents and commands by session ID
	rest []*agentv1.RosterSession          // Sessions with such work that are not open
}

// useWorking returns the server's current activity for the profile and keeps it up to date. The request filters the open sessions.
func useWorking(c *state.Ctx, request *state.Store[*agentv1.LiveRequest]) kit.Query[*working] {
	env := kit.Use(c)
	// The stream signals each change. The list is then read again, because only the list has previews and can be filtered.
	ongoing := kit.UseFollow(c, func(ctx context.Context, each func(*[]*agentv1.LiveSession)) *icebath.Follower {
		return env.Client.FollowOngoing(ctx, func(all []*agentv1.LiveSession) { each(&all) }, icebath.FollowOptions{}).Follower
	})
	read := kit.UseQuery(c, func(ctx context.Context) (*working, error) {
		live, err := agent(env).Live(ctx, request.Get())
		if err != nil {
			return nil, err
		}
		roster, err := agent(env).Roster(ctx, &agentv1.RosterRequest{})
		if err != nil {
			return nil, err
		}
		out := &working{open: live.GetSessions(), work: map[string]*agentv1.RosterSession{}}
		for _, s := range roster.GetSessions() {
			out.work[s.GetSessionId()] = s
		}
		all := map[string]bool{}
		for _, s := range live.GetSessions() {
			all[s.GetSessionId()] = true
		}
		for _, s := range roster.GetSessions() {
			if !all[s.GetSessionId()] {
				out.rest = append(out.rest, s)
			}
		}
		return out, nil
	})
	useReload(c, read.Reload, ongoing.Value, state.Use(c, request))
	return read
}

// running lists the server's running sessions, with the actions to stop each session.
var running = component.New(func(c *state.Ctx, b *browsing) element.Node {
	env := kit.Use(c)
	request := state.UseMemo(c, func() *state.Store[*agentv1.LiveRequest] {
		return state.NewStore(&agentv1.LiveRequest{Picker: true})
	}, state.OnMount)
	asked := state.Use(c, request)
	read := useWorking(c, request)
	change := func(set func(r *agentv1.LiveRequest)) func() {
		return func() {
			next := proto.CloneOf(request.Get())
			set(next)
			request.Set(next)
		}
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("These sessions are open on the server. A session without work closes automatically some time after its last window is gone."),
		Plain: true,
		Actions: []kit.Action{
			{Label: kit.T("This window only"), Key: "o", Hidden: asked.GetMineOnly(), Do: change(func(r *agentv1.LiveRequest) { r.MineOnly = true })},
			{Label: kit.T("All windows"), Key: "o", Hidden: !asked.GetMineOnly(), Do: change(func(r *agentv1.LiveRequest) { r.MineOnly = false })},
			{Label: kit.T("Filter"), Key: "f", Do: func() {
				env.Ask(kit.T("Filter the running sessions"), kit.FormProps{
					Message: request.Get(), Only: []string{"workspace", "limit", "mine_only"}, Yes: kit.T("Show"),
					Labels: map[string]string{
						"workspace": kit.T("Only in this folder"), "limit": kit.T("Maximum number"), "mine_only": kit.T("Only this window's sessions"),
					},
					OnSubmit: func(_ context.Context, m proto.Message) error {
						request.Set(m.(*agentv1.LiveRequest))
						return nil
					},
				})
			}},
			{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		},
	}, kit.Load(read, func(w *working) element.Node {
		return column(
			focused(openTable(openTableProps{read: w, selected: b.running, reload: read.Reload})),
			restTable(env, w.rest),
		)
	}))
})

// openTableProps are the props for openTable.
type openTableProps struct {
	read     *working
	selected *state.Store[string]
	reload   func()
}

// openTable lists the sessions that are open on the server.
var openTable = component.New(func(c *state.Ctx, props openTableProps) element.Node {
	env := kit.Use(c)
	keys := make([]string, len(props.read.open))
	for i, s := range props.read.open {
		keys[i] = s.GetSessionId()
	}
	selected := useSelected(c, props.selected, keys)
	var current *agentv1.LiveSession
	for _, s := range props.read.open {
		if s.GetSessionId() == selected.Get() {
			current = s
		}
	}
	var about element.Node
	if current != nil {
		short := style.Style{TextWrap: style.WrapTruncate}
		about = component.Col(component.Props{FlexShrink: style.Off, Padding: style.XY(1, 0)},
			component.Text(sum(current.GetSessionId(), current.GetProject(), current.GetDirectory(), current.GetGitBranch(), current.GetModel(),
				current.GetProviderTitle()), short),
			component.Text(line(kit.Or(current.GetGoal(), current.GetLastReply(), current.GetPreview())), short))
	}
	return component.Col(component.Props{Style: kit.Fill},
		kit.Table(kit.TableProps[*agentv1.LiveSession]{
			Label: kit.T("Running sessions"), Items: props.read.open, NoSort: true, Selected: selected,
			Key: (*agentv1.LiveSession).GetSessionId, Empty: kit.T("No sessions are open on the server."),
			OnOpen: func(s *agentv1.LiveSession) { env.OpenSession(s.GetSessionId(), s.GetProfile()) },
			Actions: func(s *agentv1.LiveSession) []kit.Action {
				return stops(env, s, props.read.work[s.GetSessionId()], props.reload)
			},
			Columns: []kit.Column[*agentv1.LiveSession]{
				{Title: kit.T("Session"), Width: style.Fr(1), Text: liveTitle},
				{Title: kit.T("State"), Width: 24, Text: func(s *agentv1.LiveSession) string { said, _ := doing(s); return said },
					Tone: func(s *agentv1.LiveSession) style.Tone { _, tone := doing(s); return tone }},
				{Title: kit.T("Work"), Width: 18, Quiet: true, Text: func(s *agentv1.LiveSession) string { return workSaid(props.read.work[s.GetSessionId()]) }},
				{Title: kit.T("Surface"), Width: 11, Quiet: true, Text: func(s *agentv1.LiveSession) string { return sourceOf(s.GetSurface()) }},
				{Title: kit.T("Windows"), Width: 9, Text: watched},
			},
		}),
		about,
	)
})

// liveTitle returns a running session's title, or its preview or goal if it is untitled.
func liveTitle(s *agentv1.LiveSession) string {
	return kit.Or(line(s.GetTitle()), line(s.GetPreview()), line(s.GetGoal()), kit.T("Untitled session"))
}

// doing describes a running session's current activity.
func doing(s *agentv1.LiveSession) (string, style.Tone) {
	switch {
	case s.GetWaiting():
		return waitsFor(s.GetWaitingOn()), style.Warning
	case s.GetBusy():
		return kit.Or(line(s.GetActivity()), kit.T("Working")), style.Success
	case s.GetFailed():
		return kit.T("The last reply failed"), style.Danger
	}
	return kit.Or(line(s.GetActivity()), kit.T("Open")), style.Neutral
}

// watched returns how many windows show a session, and whether this window or another one controls it.
func watched(s *agentv1.LiveSession) string {
	n := kit.Number(s.GetWatchers())
	switch {
	case s.GetMine():
		return kit.T("%s, yours", n)
	case s.GetHolder() != "":
		return kit.T("%s, held", n)
	}
	return n
}

// workSaid counts a session's running subagents and commands.
func workSaid(r *agentv1.RosterSession) string {
	var parts []string
	if n := r.GetSubagents(); n > 0 {
		parts = append(parts, kit.N(n, "%d subagent", "%d subagents", n))
	}
	if n := r.GetBackground(); n > 0 {
		parts = append(parts, kit.N(n, "%d command", "%d commands", n))
	}
	return strings.Join(parts, ", ")
}

// stops returns the actions for inspecting a running session and for closing or ending it.
func stops(env *kit.Env, s *agentv1.LiveSession, work *agentv1.RosterSession, reload func()) []kit.Action {
	id, profile := s.GetSessionId(), s.GetProfile()
	shut := func(idle bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			_, err := agent(env).Shut(ctx, &agentv1.ShutRequest{SessionId: id, Profile: profile, Idle: idle, RequestId: newRequest()})
			if err == nil {
				env.Done(kit.T("The session is closed"))
			}
			reload()
			return err
		}
	}
	return []kit.Action{
		{Label: kit.T("Details"), Key: "i", Do: func() {
			env.Push(liveTitle(s), kit.Body(kit.BodyProps{Scroll: true, Actions: []kit.Action{
				{Label: kit.T("Open in the chat"), Key: "o", Primary: true, Do: openSession(env, id, profile)},
				{Label: kit.T("Messages"), Key: "m", Do: func() { details(env, id, profile, liveTitle(s)) }},
			}}, kit.DetailOf(s), tasks(work)))
		}},
		{Label: kit.T("Close if idle"), Key: "c", Run: shut(true)},
		{Label: kit.T("Stop"), Key: "s", Tone: style.Danger, Run: shut(false),
			Confirm: kit.T("Stop this session's reply and work, and close it on the server? Its messages stay, and you can open it again.")},
		{Label: kit.T("End"), Key: "e", Tone: style.Danger,
			Confirm: kit.T("End this session for good? Its reply stops, the session end hooks run, and it is marked as ended."),
			Run: func(ctx context.Context) error {
				answer, err := agent(env).End(ctx, &agentv1.EndRequest{SessionId: id, Profile: profile})
				if err != nil {
					return err
				}
				reload()
				told(env, kit.T("The session has ended"), answer.GetMessages())
				return nil
			}},
		{Label: kit.T("Start over"), Key: "w", Do: func() { renew(env, s) }},
		{Label: kit.T("Leave"), Key: "l", Run: func(ctx context.Context) error {
			answer, err := agent(env).Leave(ctx, &agentv1.LeaveRequest{SessionId: id, Profile: profile, Reason: "client_close"})
			if err != nil {
				return err
			}
			reload()
			switch {
			case answer.GetEnded():
				told(env, kit.T("The session has ended"), answer.GetMessages())
			case answer.GetPending():
				env.Notify(style.Primary, kit.T("The session ends soon"), kit.T("It ends once its work is done."))
			default:
				env.Notify(style.Primary, kit.T("The session stays open"), kit.T("Another window shows it, or something in it is still running."))
			}
			return nil
		}},
	}
}

// renew ends a session and shows the new session that replaces it.
func renew(env *kit.Env, s *agentv1.LiveSession) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Start over"), Label: kit.T("New session title"), Optional: true, Yes: kit.T("End and start over"),
		Hint: kit.T("The session ends, and a new, empty session replaces it in the same folder. If you leave the title empty, the new session is untitled at first."),
		Submit: func(ctx context.Context, title string) error {
			answer, err := agent(env).Renew(ctx, &agentv1.RenewRequest{
				SessionId: s.GetSessionId(), Profile: s.GetProfile(), Title: title, RequestId: newRequest(),
			})
			if err != nil {
				return err
			}
			env.OpenSession(answer.GetSessionId(), s.GetProfile())
			told(env, kit.T("A new session has started"), answer.GetMessages())
			return nil
		},
	})
}

// tasks lists a session's running subagents.
func tasks(work *agentv1.RosterSession) element.Node {
	if len(work.GetTasks()) == 0 {
		return nil
	}
	return kit.Section(kit.T("Running subagents"), kit.Table(kit.TableProps[*agentv1.RosterTask]{
		Label: kit.T("Running subagents"), Items: work.GetTasks(), Key: (*agentv1.RosterTask).GetSubagentId, Rows: 8, NoSort: true,
		Columns: []kit.Column[*agentv1.RosterTask]{
			{Title: kit.T("Goal"), Width: style.Fr(1), Text: (*agentv1.RosterTask).GetGoal},
			{Title: kit.T("State"), Width: 10, Text: func(t *agentv1.RosterTask) string { return kit.Humanize(t.GetStatus()) }},
			{Title: kit.T("Started"), Width: 16, Quiet: true, Text: func(t *agentv1.RosterTask) string { return ago(t.GetStarted()) }},
		},
	}))
}

// restTable lists the sessions that have running work but are not in the list of open sessions. It returns nil if rest is empty.
func restTable(env *kit.Env, rest []*agentv1.RosterSession) element.Node {
	if len(rest) == 0 {
		return nil
	}
	return kit.Section(kit.T("Running work in other sessions"), kit.Table(kit.TableProps[*agentv1.RosterSession]{
		Label: kit.T("Work in other sessions"), Items: rest, Key: (*agentv1.RosterSession).GetSessionId, Rows: 4, NoSort: true,
		OnOpen: func(s *agentv1.RosterSession) { env.OpenSession(s.GetSessionId(), "") },
		Columns: []kit.Column[*agentv1.RosterSession]{
			{Title: kit.T("Session"), Width: style.Fr(1), Text: func(s *agentv1.RosterSession) string { return kit.Or(line(s.GetTitle()), s.GetSessionId()) }},
			{Title: kit.T("Work"), Width: 28, Text: workSaid},
		},
	}))
}
