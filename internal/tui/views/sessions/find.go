package sessions

import (
	"context"

	"google.golang.org/protobuf/proto"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// create asks for a new session's folder, title, worktree and parent, starts the session, and shows it in the chat.
func create(env *kit.Env) {
	env.Ask(kit.T("Start a session"), kit.FormProps{
		Message: &sessionsv1.CreateRequest{Directory: serverFolder(env)}, Yes: kit.T("Start"), Tone: style.Primary,
		Only: []string{"directory", "title", "worktree", "worktree_name", "parent_id", "relation", "source"},
		Labels: map[string]string{
			"directory": kit.T("Folder"), "title": kit.T("Title"), "worktree": kit.T("Separate git worktree"),
			"worktree_name": kit.T("Worktree name"), "parent_id": kit.T("Parent session ID"),
			"relation": kit.T("Relation to the parent"), "source": kit.T("Surface"),
		},
		Hints: map[string]string{
			"directory": kit.T("The session's working folder on the server's computer."),
			"title":     kit.T("If you leave it empty, the title comes from the first message."),
			"worktree":  kit.T("If you do not set it, the profile's settings decide."),
			"source":    kit.T("Where the session counts as started. Leave it empty for this program."),
		},
		Choices: map[string][]kit.Choice{"relation": {
			{Value: "fork", Label: kit.T("Fork")}, {Value: "spawned", Label: kit.T("Spawned")},
		}},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*sessionsv1.CreateRequest)
			if request.GetParentId() != "" {
				// The server accepts a request ID and an environment only for sessions without a parent.
				request.RequestId = ""
			} else {
				own, err := env.Client.Environment(ctx, "")
				if err != nil {
					return err
				}
				request.ClientEnv, request.ClientHost = &sessionsv1.ClientEnv{Values: own.Env}, own.Host
			}
			made, err := stored(env).Create(ctx, request)
			if err != nil {
				return err
			}
			env.OpenSession(made.GetSession().GetId(), made.GetSession().GetProfile())
			return nil
		},
	})
}

// goTo finds a session by its ID, the start of its ID, or its title, and shows its details and its conversation's parts.
func goTo(env *kit.Env) {
	env.Dialog(kit.Dialog{Title: kit.T("Go to a session"), Width: 84, Body: func(shut func()) element.Node { return finder(shut) }})
}

// finder is the dialog content for goTo.
var finder = component.New(func(c *state.Ctx, shut func()) element.Node {
	env := kit.Use(c)
	ref, setRef := state.UseState(c, "")
	newest, setNewest := state.UseState(c, true)
	busy, setBusy := state.UseState(c, false)
	found, setFound := state.UseState(c, (*sessionsv1.ResolveResponse)(nil))
	failed, setFailed := state.UseState(c, error(nil))
	find := func() {
		if ref == "" || busy {
			return
		}
		setBusy(true)
		go func() {
			answer, err := stored(env).Resolve(env.Life(), &sessionsv1.ResolveRequest{Ref: ref, Tip: newest, Lineage: true})
			setFound(answer)
			setFailed(err)
			setBusy(false)
		}()
	}
	var result element.Node
	switch {
	case busy:
		result = component.Spinner(component.SpinnerProps{Label: kit.T("Looking for the session")})
	case failed != nil:
		result = kit.Banner(style.Danger, kit.Said(failed))
	case found.GetSession() != nil:
		result = component.Col(component.Props{Gap: 1},
			facts(found.GetSession()),
			lineage(lineageProps{ids: found.GetLineage(), at: found.GetSession().GetId(), profile: found.GetSession().GetProfile(), leave: shut}),
			opening(env, found.GetSession(), shut),
		)
	}
	return component.Col(component.Props{Gap: 1},
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("ID or title"), AutoFocus: true}, Value: state.Bind(ref, setRef),
				Hint: kit.T("A session ID, the start of an ID, or a complete title. Press Enter to search."),
			},
			OnSubmit: func(string) { find() },
		}}),
		component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: kit.T("Jump to the newest part of the conversation")}, Value: state.Bind(newest, setNewest),
		}}),
		result,
	)
})

// continueHere shows the session to continue in this folder and lets the user open it.
func continueHere(env *kit.Env) {
	env.Dialog(kit.Dialog{Title: kit.T("Continue a session"), Width: 84, Body: func(shut func()) element.Node { return continuing(shut) }})
}

// continuing is the dialog content for continueHere.
var continuing = component.New(func(c *state.Ctx, shut func()) element.Node {
	env := kit.Use(c)
	named := state.UseMemo(c, func() *state.Store[string] { return state.NewStore("") }, state.OnMount)
	answer := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.ContinueResponse, error) {
		return stored(env).Continue(ctx, &sessionsv1.ContinueRequest{
			Folder: serverFolder(env), Last: env.Session().ID, Named: named.Get(),
		})
	})
	var found element.Node
	switch s := answer.Value.GetSession(); {
	case answer.Err != nil:
		found = kit.Banner(style.Danger, kit.Said(answer.Err))
	case answer.Pending:
		found = component.Spinner(component.SpinnerProps{Label: kit.T("Looking for the session")})
	case s == nil:
		found = kit.Quiet(kit.T("This profile has no session to continue."))
	default:
		found = component.Col(component.Props{Gap: 1},
			kit.Banner(style.Primary, foundBy(answer.Value.GetFrom())), facts(s), opening(env, s, shut))
	}
	return component.Col(component.Props{Gap: 1},
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("ID or title")}, Value: state.Bind(state.Use(c, named), named.Set),
				Hint: kit.T("Leave this empty to continue the chat's session, or else the newest session in this folder, or else the profile's newest session. Press Enter to search again."),
			},
			OnSubmit: func(string) { answer.Reload() },
		}}),
		found,
	)
})

// foundBy explains how the server found the session to continue.
func foundBy(from sessionsv1.Continued) string {
	switch from {
	case sessionsv1.Continued_CONTINUED_NAMED:
		return kit.T("This is the session you asked for.")
	case sessionsv1.Continued_CONTINUED_LAST:
		return kit.T("This is the last session the chat showed.")
	case sessionsv1.Continued_CONTINUED_FOLDER:
		return kit.T("This is the newest session in this folder.")
	case sessionsv1.Continued_CONTINUED_LATEST:
		return kit.T("This is the profile's newest session.")
	}
	return kit.T("This is the session to continue.")
}

// opening returns the two buttons below a session found in a dialog. They show its details or open it in the chat.
func opening(env *kit.Env, s *sessionsv1.Session, shut func()) element.Node {
	return component.Row(component.Props{Gap: 1, JustifyContent: style.End},
		component.Button(component.ButtonProps{Label: kit.T("Details"), Height: 1, OnClick: kit.Clicked(func() {
			shut()
			details(env, s.GetId(), s.GetProfile(), titleOf(s))
		})}),
		component.Button(component.ButtonProps{
			Label: kit.T("Open in the chat"), Height: 1, Material: style.Solid, Tone: style.Primary, AutoFocus: true,
			OnClick: kit.Clicked(func() {
				shut()
				env.OpenSession(s.GetId(), s.GetProfile())
			}),
		}),
	)
}

// lineageProps are the props for lineage.
type lineageProps struct {
	ids     []string // The parts' session IDs, oldest first
	at      string   // The current part's session ID
	profile string
	leave   func() // Called before a part opens, to close the dialog on top. It may be nil.
}

// lineage lists a conversation's parts when summaries have split it into several sessions. Each part opens on its own page.
func lineage(props lineageProps) *element.Element {
	return element.New(renderLineage, props)
}

func renderLineage(c *state.Ctx, props lineageProps) element.Node {
	env := kit.Use(c)
	if len(props.ids) < 2 {
		return nil
	}
	return kit.Section(kit.N(len(props.ids), "The conversation has %d part", "The conversation has %d parts", len(props.ids)),
		kit.Table(kit.TableProps[string]{
			Label: kit.T("Conversation parts"), Items: props.ids, Rows: 5, NoSort: true, Key: func(id string) string { return id },
			OnOpen: func(id string) {
				if props.leave != nil {
					props.leave()
				}
				details(env, id, props.profile, id)
			},
			Columns: []kit.Column[string]{
				{Title: kit.T("ID"), Width: style.Fr(1), Text: func(id string) string { return id }},
				{Title: kit.T("Part"), Width: 24, Quiet: true, Text: func(id string) string {
					switch id {
					case props.at:
						return kit.T("This part")
					case props.ids[0]:
						return kit.T("First")
					case props.ids[len(props.ids)-1]:
						return kit.T("Newest")
					}
					return ""
				}},
			},
		}))
}
