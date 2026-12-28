package storage

import (
	"context"

	"github.com/google/uuid"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// lostMost is the number of newest sessions to search for interrupted turns.
const lostMost = 100

// losing is the interrupted turns tab's state.
type losing struct {
	session  *state.Store[string] // Session to check, by ID, ID prefix or title. Empty means the newest sessions.
	selected *state.Store[string]
}

func newLosing() *losing {
	return &losing{session: state.NewStore(""), selected: state.NewStore("")}
}

// lostProps are the props of lostPart.
type lostProps struct {
	profile string
	at      *losing
}

// lostTurn is a turn that a server crash or stop interrupted, with its session.
type lostTurn struct {
	*sessionsv1.Admission
	session, title string
}

// lostTurns is the result of a search for interrupted turns.
type lostTurns struct {
	turns  []lostTurn
	looked int // Number of sessions checked
}

// readLost fetches the interrupted turns in the given session, or in the newest sessions when session is empty.
func readLost(ctx context.Context, env *kit.Env, profile, session string) (*lostTurns, error) {
	var all []*sessionsv1.Session
	if session != "" {
		found, err := stored(env).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: session, Profile: profile})
		if err != nil {
			return nil, err
		}
		all = append(all, found.GetSession())
	} else {
		listed, err := stored(env).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{
			Profile: profile, Limit: lostMost, IncludeArchived: true, IncludeEmpty: true, IncludeChildren: true,
		}})
		if err != nil {
			return nil, err
		}
		all = listed.GetSessions()
	}
	out := &lostTurns{looked: len(all)}
	for _, s := range all {
		answer, err := stored(env).Lost(ctx, &sessionsv1.LostRequest{Session: s.GetId(), Profile: profile})
		if err != nil {
			return nil, err
		}
		for _, a := range answer.GetAdmissions() {
			out.turns = append(out.turns, lostTurn{Admission: a, session: answer.GetSessionId(), title: titleOf(s)})
		}
	}
	return out, nil
}

// lostPart lists the turns that a server crash or stop interrupted and can discard them.
var lostPart = component.New(func(c *state.Ctx, props lostProps) element.Node {
	env := kit.Use(c)
	chat := kit.UseSession(c)
	session := state.Use(c, props.at.session)
	read := kit.UseQuery(c, func(ctx context.Context) (*lostTurns, error) {
		return readLost(ctx, env, props.profile, session)
	}, session)
	turnsOf := func() []lostTurn {
		if read.Value == nil {
			return nil
		}
		return read.Value.turns
	}
	turns := turnsOf()
	selected := rowsOf(c, props.at.selected, turns, lostTurn.GetId)
	discard := func(ctx context.Context, session string, ids ...string) error {
		answer, err := stored(env).Discard(ctx, &sessionsv1.DiscardRequest{
			Session: session, Admissions: ids, Profile: props.profile, RequestId: uuid.NewString(),
		})
		// A discard that fails halfway has still discarded some turns.
		read.Reload()
		if err != nil {
			return err
		}
		n := len(answer.GetDiscarded())
		env.Done(kit.N(n, "%d interrupted message was discarded.", "%d interrupted messages were discarded.", n))
		return nil
	}
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("When the server stops in the middle of a reply, the session does not accept new messages until you discard the interrupted one."),
		Actions: []kit.Action{
			{Label: kit.T("The chat's session"), Key: "c", Hidden: chat.ID == "" || session == chat.ID, Do: func() { props.at.session.Set(chat.ID) }},
			{Label: kit.T("Choose a session"), Key: "s", Do: func() {
				pickSession(env, kit.T("Session to check"), props.profile, func(_ context.Context, s *sessionsv1.Session) error {
					props.at.session.Set(s.GetId())
					return nil
				})
			}},
			{Label: kit.T("The newest sessions"), Key: "a", Hidden: session == "", Do: func() { props.at.session.Set("") }},
			{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		},
	},
		kit.Load(read, func(r *lostTurns) element.Node {
			empty := kit.T("The session %s has no interrupted messages.", session)
			if session == "" {
				empty = kit.N(r.looked, "Nothing was interrupted in the %d session checked.",
					"Nothing was interrupted in the newest %d sessions.", r.looked)
			}
			return focused(kit.Table(kit.TableProps[lostTurn]{
				Label: kit.T("Interrupted messages"), Items: turns, Key: lostTurn.GetId, Selected: selected, Empty: empty,
				Columns: []kit.Column[lostTurn]{
					{Title: kit.T("Session"), Width: style.Fr(2), Text: func(t lostTurn) string { return t.title }},
					{Title: kit.T("Message"), Width: style.Fr(3), Text: func(t lostTurn) string { return kit.Or(line(t.GetText()), "-") }},
					{Title: kit.T("Sent"), Width: 18, Text: func(t lostTurn) string { return kit.Short(at(t.GetCreated())) }},
					{Title: kit.T("Tries"), Width: 8, Align: style.End, Text: func(t lostTurn) string { return count(int64(t.GetAttempts())) }},
				},
				OnOpen: func(t lostTurn) {
					env.Show(t.title, component.Col(component.Props{Gap: 1},
						component.Markdown(component.MarkdownProps{Content: t.GetText()}), kit.Detail(kit.DetailProps{Message: t.Admission, Skip: []string{"text"}})))
				},
				Actions: func(t lostTurn) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Discard"), Key: "d", Tone: style.Danger,
							Confirm: kit.T("Discard this message? The agent will not answer it, and the session will accept new messages again."),
							Run:     func(ctx context.Context) error { return discard(ctx, t.session, t.GetId()) }},
						{Label: kit.T("Discard all in this session"), Key: "x", Tone: style.Danger,
							Confirm: kit.T("Discard every interrupted message in %s? The agent will not answer them.", t.title),
							Run:     func(ctx context.Context) error { return discard(ctx, t.session) }},
						{Label: kit.T("Copy the message"), Key: "y", Do: func() { env.Copy(t.GetText()) }},
						{Label: kit.T("Open in the chat"), Key: "o", Do: func() { env.OpenSession(t.session, props.profile) }},
					}
				},
			}))
		}),
	)
})
