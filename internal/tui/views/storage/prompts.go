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

// prompting is the system prompts tab's state.
type prompting struct {
	session  *state.Store[string] // Session to check, by ID, ID prefix or title. Empty means every session in the profile.
	selected *state.Store[string]
}

func newPrompting() *prompting {
	return &prompting{session: state.NewStore(""), selected: state.NewStore("")}
}

// promptsProps are the props of promptsPart.
type promptsProps struct {
	profile string
	at      *prompting
}

// promptRow is a session with a system prompt that is wrong or could not be checked.
type promptRow struct {
	*sessionsv1.PromptFinding
	unsure bool
}

// promptsPart finds saved system prompts that lack information the agent needs about its tools, and lets sessions rebuild their prompts.
var promptsPart = component.New(func(c *state.Ctx, props promptsProps) element.Node {
	env := kit.Use(c)
	session := state.Use(c, props.at.session)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.RepairPromptsResponse, error) {
		return stored(env).RepairPrompts(ctx, &sessionsv1.RepairPromptsRequest{SessionId: session, Profile: props.profile})
	}, session)
	var rows []promptRow
	for _, f := range read.Value.GetFindings() {
		rows = append(rows, promptRow{PromptFinding: f})
	}
	for _, f := range read.Value.GetUnverifiable() {
		rows = append(rows, promptRow{PromptFinding: f, unsure: true})
	}
	selected := rowsOf(c, props.at.selected, rows, func(r promptRow) string { return r.GetId() })
	wrong := len(read.Value.GetFindings())

	repair := func(ctx context.Context, id string) error {
		answer, err := stored(env).RepairPrompts(ctx, &sessionsv1.RepairPromptsRequest{
			SessionId: id, Profile: props.profile, Apply: true, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		read.Reload()
		n := len(answer.GetCleared())
		env.Done(kit.N(n, "%d system prompt was cleared.", "%d system prompts were cleared.", n))
		if held := answer.GetHeld(); len(held) > 0 {
			facts := make([]kit.Fact, len(held))
			for i, f := range held {
				facts[i] = kit.Fact{Label: f.GetId(), Value: line(f.GetReason())}
			}
			env.Show(kit.T("Sessions that kept their prompt"), component.Col(component.Props{Gap: 1},
				component.Text(kit.T("These sessions are running in another window, another program or the server. Clear their prompts after they stop, or use "+
					"\"Rebuild all\".")),
				kit.Facts(facts...)))
		}
		return nil
	}
	refresh := func(ctx context.Context, id string) error {
		answer, err := stored(env).RefreshPrompts(ctx, &sessionsv1.RefreshPromptsRequest{
			SessionId: id, Profile: props.profile, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		read.Reload()
		n := answer.GetSessions()
		if n == 0 {
			env.Notify(style.Neutral, kit.T("No system prompt was saved"), kit.T("The next message will build a new prompt."))
			return nil
		}
		env.Done(kit.N(n, "%d session will rebuild its system prompt with its next message.",
			"%d sessions will rebuild their system prompts with their next message.", n))
		return nil
	}

	about := kit.T("Each session keeps its original system prompt. This check finds prompts that lack information the agent needs about its tools.")
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: kit.T("Clear all wrong prompts"), Key: "f", Primary: wrong > 0, Disabled: wrong == 0,
			Confirm: kit.T("Clear these system prompts? Each session rebuilds its prompt with its next message, which costs one request without the cache."),
			Run:     func(ctx context.Context) error { return repair(ctx, session) }},
		{Label: kit.T("Rebuild all"), Key: "b", Hidden: session != "",
			Confirm: kit.T("Rebuild the system prompt for every session in the profile? This happens with each session's next message and costs one request without the cache per session."),
			Run:     func(ctx context.Context) error { return refresh(ctx, "") }},
		{Label: kit.T("Rebuild this prompt"), Key: "b", Hidden: session == "",
			Run: func(ctx context.Context) error { return refresh(ctx, session) }},
		{Label: kit.T("Choose a session"), Key: "s", Do: func() {
			pickSession(env, kit.T("Session to check"), props.profile, func(_ context.Context, s *sessionsv1.Session) error {
				props.at.session.Set(s.GetId())
				return nil
			})
		}},
		{Label: kit.T("All sessions"), Key: "a", Hidden: session == "", Do: func() { props.at.session.Set("") }},
		{Label: kit.T("Check again"), Key: "r", Do: read.Reload},
	}},
		kit.Load(read, func(r *sessionsv1.RepairPromptsResponse) element.Node {
			if session != "" && r.GetEmpty() {
				return kit.Empty(kit.T("The session %s has no saved system prompt. Its next message will build a new prompt.", kit.Or(r.GetSessionId(), session)))
			}
			empty := kit.T("Every saved system prompt has the information the agent needs.")
			return column(
				kit.Quiet(checkedWhat(session)),
				focused(kit.Table(kit.TableProps[promptRow]{
					Label: kit.T("System prompts"), Items: rows, Key: func(r promptRow) string { return r.GetId() }, Selected: selected,
					Empty: empty, Filter: len(rows) > 10,
					Columns: []kit.Column[promptRow]{
						{Title: kit.T("Session"), Width: 26, Text: func(r promptRow) string { return r.GetId() }},
						{Title: kit.T("State"), Width: 14, Text: func(r promptRow) string {
							if r.unsure {
								return kit.T("Not checked")
							}
							return kit.T("Wrong")
						}, Tone: func(r promptRow) style.Tone {
							if r.unsure {
								return style.Neutral
							}
							return style.Warning
						}},
						{Title: kit.T("Characters"), Width: 11, Align: style.End, Text: func(r promptRow) string { return count(r.GetPromptChars()) }},
						{Title: kit.T("Reason"), Width: style.Fr(1), Text: func(r promptRow) string { return line(r.GetReason()) }},
					},
					OnOpen: func(r promptRow) { env.Push(kit.T("Recap"), recapPage(r.GetId(), props.profile)) },
					Actions: func(r promptRow) []kit.Action {
						return []kit.Action{
							{Label: kit.T("Clear this prompt"), Key: "x", Hidden: r.unsure, Run: func(ctx context.Context) error { return repair(ctx, r.GetId()) }},
							{Label: kit.T("Rebuild"), Key: "g", Run: func(ctx context.Context) error { return refresh(ctx, r.GetId()) }},
							{Label: kit.T("Open in the chat"), Key: "o", Do: func() { env.OpenSession(r.GetId(), props.profile) }},
						}
					},
				})),
			)
		}),
	)
})

// checkedWhat describes which sessions were checked.
func checkedWhat(session string) string {
	if session == "" {
		return kit.T("All sessions in the profile were checked.")
	}
	return kit.T("Only the session %s was checked.", session)
}
