package security

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type allowedProps struct {
	approvals approvals
	rules     *approvalsv1.ListResponse
}

// allowedTab shows the allowlist: the kinds of actions, the patterns and the commands that run without asking.
var allowedTab = component.New(func(c *state.Ctx, props allowedProps) element.Node {
	env, a := kit.Use(c), props.approvals
	rows := props.rules.GetEntries()
	add := kit.Action{Label: kit.T("Allow a command"), Key: "a", Primary: true, Do: func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Let commands run without asking"), Label: kit.T("Commands"), Lines: true, Yes: kit.T("Allow"),
			Hint: kit.T("Enter one per line: a full command, or a pattern where * matches anything, such as git push *."),
			Submit: func(ctx context.Context, value string) error {
				var entries []string
				for _, line := range strings.Split(value, "\n") {
					if line = strings.TrimSpace(line); line != "" {
						entries = append(entries, line)
					}
				}
				return a.allow(ctx, entries...)
			},
		})
	}}
	// The key changes when the first row arrives. The table then starts from scratch, with that row selected and focused.
	key := "rows"
	if len(rows) == 0 {
		key = "empty"
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Runs without asking"), Actions: []kit.Action{add}},
		leading(kit.Table(kit.TableProps[*approvalsv1.Entry]{
			Label: kit.T("Allowlist"), Items: rows, Key: (*approvalsv1.Entry).GetValue, Filter: len(rows) > 10,
			Selected: startRow(rows, (*approvalsv1.Entry).GetValue, ""),
			Empty:    kit.T("The allowlist is empty, so the mode decides about every risky command."),
			Columns: []kit.Column[*approvalsv1.Entry]{
				{Title: kit.T("Entry"), Width: style.Fr(2), Text: (*approvalsv1.Entry).GetTitle},
				{Title: kit.T("Type"), Width: 9, Text: func(e *approvalsv1.Entry) string { return entryKind(e.GetKind()) }},
				{Title: kit.T("Allows"), Width: style.Fr(3), Quiet: true, Text: func(e *approvalsv1.Entry) string {
					return kit.Or(e.GetUnset(), e.GetThrough())
				}},
			},
			OnOpen: func(e *approvalsv1.Entry) {
				env.Show(e.GetTitle(), kit.Facts(
					kit.Fact{Label: kit.T("Entry"), Value: e.GetValue()},
					kit.Fact{Label: kit.T("Type"), Value: entryKind(e.GetKind())},
					kit.Fact{Label: kit.T("Allows"), Value: e.GetThrough()},
					kit.Fact{Label: kit.T("Requested by"), Value: e.GetAbout()},
					kit.Fact{Label: kit.T("Uses variables"), Value: yesNo(e.GetReferencing())},
					kit.Fact{Label: kit.T("Problem"), Value: e.GetUnset(), Tone: style.Warning},
				))
			},
			Actions: func(e *approvalsv1.Entry) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Change"), Key: "e", Do: func() {
						env.Prompt(kit.Prompt{
							Title: kit.T("Change an allowlist entry"), Label: kit.T("Entry"), Value: e.GetValue(), Yes: kit.T("Save"),
							Hint: kit.T("A full command, a pattern where * matches anything, or a kind of action."),
							Submit: func(ctx context.Context, value string) error {
								_, err := a.client().Change(ctx, &approvalsv1.ChangeRequest{
									Profile: a.profile, Old: e.GetValue(), New: value, RequestId: uuid.NewString(),
								})
								if err == nil {
									beat(a.pulse)
									env.Notify(style.Success, kit.T("The entry was changed"), value)
								}
								return err
							},
						})
					}},
					{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
						Confirm: kit.T("Remove \"%s\" from the allowlist? The mode will then decide whether the agent asks about it.", e.GetTitle()),
						Run:     func(ctx context.Context) error { return a.disallow(ctx, e.GetValue()) }},
				}
			},
		})).Key(key))
})

// entryKind returns the display name for an allowlist entry's type.
func entryKind(kind string) string {
	switch kind {
	case "kind", "class":
		return kit.T("Kind")
	case "pattern", "glob":
		return kit.T("Pattern")
	case "command":
		return kit.T("Command")
	}
	return kind
}

// kindsTab lists the kinds of risky actions and lets the user allow each kind as a whole.
var kindsTab = component.New(func(_ *state.Ctx, props allowedProps) element.Node {
	a, rows := props.approvals, props.rules.GetKinds()
	return lead(kit.Table(kit.TableProps[*approvalsv1.Kind]{
		Label: kit.T("Kinds of actions"), Items: rows, Key: (*approvalsv1.Kind).GetValue, Filter: true,
		Selected: startRow(rows, (*approvalsv1.Kind).GetValue, ""),
		Columns: []kit.Column[*approvalsv1.Kind]{
			{Title: kit.T("Approval"), Width: 12,
				Text: func(k *approvalsv1.Kind) string {
					if k.GetAllowed() {
						return kit.T("Not needed")
					}
					return kit.T("Required")
				},
				Tone: func(k *approvalsv1.Kind) style.Tone {
					if k.GetAllowed() {
						return style.Warning
					}
					return style.Success
				}},
			{Title: kit.T("Kind"), Width: style.Fr(2), Text: (*approvalsv1.Kind).GetTitle},
			{Title: kit.T("Requested by"), Width: style.Fr(2), Quiet: true, Text: (*approvalsv1.Kind).GetAbout},
		},
		Actions: func(k *approvalsv1.Kind) []kit.Action {
			if k.GetAllowed() {
				return []kit.Action{{Label: kit.T("Ask about this kind again"), Key: "o",
					Run: func(ctx context.Context) error { return a.disallow(ctx, k.GetValue()) }}}
			}
			return []kit.Action{{Label: kit.T("Allow the whole kind"), Key: "o", Tone: style.Warning,
				Confirm: kit.T("Let the agent take every \"%s\" action without asking you?", k.GetTitle()),
				Run:     func(ctx context.Context) error { return a.allow(ctx, k.GetValue()) }}}
		},
	}))
})

type suggestProps struct {
	approvals approvals
	arg       string // Rest of the command line after /approvals suggest
}

// suggestRequest parses the options for /approvals suggest: --days N, --min N and --limit N.
func suggestRequest(arg string) *approvalsv1.SuggestRequest {
	request := &approvalsv1.SuggestRequest{}
	words := strings.FieldsFunc(arg, func(r rune) bool { return r == ' ' || r == '=' })
	for i := 0; i+1 < len(words); i++ {
		n, err := strconv.ParseInt(words[i+1], 10, 32)
		if err != nil || n < 0 {
			continue
		}
		switch words[i] {
		case "--days":
			request.Days = proto.Int32(int32(n))
		case "--min":
			request.MinCount = int32(n)
		case "--limit":
			request.Limit = int32(n)
		}
	}
	return request
}

// suggestTab lists allowlist suggestions, based on the commands the user approves often.
var suggestTab = component.New(func(c *state.Ctx, props suggestProps) element.Node {
	env, a := kit.Use(c), props.approvals
	request, setRequest := state.UseState(c, suggestRequest(props.arg))
	listed := kit.UseQuery(c, func(ctx context.Context) (*approvalsv1.SuggestResponse, error) {
		asked := proto.Clone(request).(*approvalsv1.SuggestRequest)
		asked.Profile = a.profile
		return a.client().Suggest(ctx, asked)
	}, request)
	useAgain(c, listed.Reload, state.Use(c, a.pulse))
	proposals := listed.Value.GetProposals()
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Suggestions"), Actions: []kit.Action{
		{Label: kit.T("Change search"), Key: "w", Do: func() {
			env.Ask(kit.T("Search for suggestions"), kit.FormProps{
				Message: request, Yes: kit.T("Search"),
				Labels: map[string]string{
					"days": kit.T("Days"), "min_count": kit.T("Approved at least"), "limit": kit.T("Maximum suggestions"), "store": kit.T("Session store"),
				},
				Hints: map[string]string{
					"days":      kit.T("How many days of sessions to search. Leave it empty for 90 days, or enter 0 for all sessions."),
					"min_count": kit.T("How many times you must have approved a command. Leave it empty for 2."),
					"limit":     kit.T("Leave it empty for 20."),
					"store":     kit.T("The session store to search. Leave it empty to use the profile's store."),
				},
				OnSubmit: func(_ context.Context, m proto.Message) error {
					setRequest(m.(*approvalsv1.SuggestRequest))
					return nil
				},
			})
		}},
		{Label: kit.T("Allow all"), Key: "a", Tone: style.Warning, Disabled: len(proposals) == 0,
			Confirm: kit.N(len(proposals), "Let everything covered by %d suggestion run without asking?",
				"Let everything covered by %d suggestions run without asking?", len(proposals)),
			Run: func(ctx context.Context) error {
				entries := make([]string, len(proposals))
				for i, p := range proposals {
					entries[i] = p.GetPattern()
				}
				return a.allow(ctx, entries...)
			}},
	}}, kit.Load(listed, func(r *approvalsv1.SuggestResponse) element.Node {
		read := kit.T("Based on all sessions.")
		if r.GetDays() > 0 {
			read = kit.N(r.GetDays(), "Based on sessions from the last %d day.", "Based on sessions from the last %d days.", r.GetDays())
		}
		read += " " + kit.N(r.GetMinCount(), "Commands appear here after %d approval.", "Commands appear here after %d approvals.", r.GetMinCount())
		read += " " + kit.N(r.GetLimit(), "The list is limited to %d suggestion.", "The list is limited to %d suggestions.", r.GetLimit())
		rows := r.GetProposals()
		return column(kit.Quiet(read), lead(kit.Table(kit.TableProps[*approvalsv1.Proposal]{
			Label: kit.T("Suggestions"), Items: rows, Key: (*approvalsv1.Proposal).GetPattern,
			Selected: startRow(rows, (*approvalsv1.Proposal).GetPattern, ""),
			Empty:    kit.T("There are no suggestions yet. Commands you often approve in the chat appear here."),
			Columns: []kit.Column[*approvalsv1.Proposal]{
				{Title: kit.T("Approved"), Width: 9, Align: style.End, Text: func(p *approvalsv1.Proposal) string { return kit.Number(p.GetCount()) }},
				{Title: kit.T("Suggestion"), Width: style.Fr(2), Text: (*approvalsv1.Proposal).GetPattern},
				{Title: kit.T("Type"), Width: 9, Text: func(p *approvalsv1.Proposal) string { return entryKind(p.GetKind()) }},
				{Title: kit.T("Kinds of actions"), Width: style.Fr(2), Quiet: true,
					Text: func(p *approvalsv1.Proposal) string { return strings.Join(p.GetClasses(), ", ") }},
			},
			OnOpen: func(p *approvalsv1.Proposal) {
				env.Show(p.GetPattern(), component.Col(component.Props{Gap: 1},
					kit.Facts(
						kit.Fact{Label: kit.T("Type"), Value: entryKind(p.GetKind())},
						kit.Fact{Label: kit.T("Approved"), Value: kit.N(p.GetCount(), "%d time", "%d times", p.GetCount())},
						kit.Fact{Label: kit.T("Kinds of actions"), Value: strings.Join(p.GetClasses(), ", ")},
					),
					kit.Section(kit.T("Commands you approved"), component.Text(strings.Join(p.GetExamples(), "\n"))),
				))
			},
			Actions: func(p *approvalsv1.Proposal) []kit.Action {
				return []kit.Action{{Label: kit.T("Allow"), Key: "o", Primary: true,
					Confirm: kit.T("Let \"%s\" run without asking you?", p.GetPattern()),
					Run:     func(ctx context.Context) error { return a.allow(ctx, p.GetPattern()) }}}
			},
		})))
	}))
})

type tryProps struct {
	approvals approvals
	arg       string // Rest of the command line after /approvals test
	mine      bool   // Whether the view was opened with /approvals test
}

// splitBackend parses the arguments for /approvals test: an optional --backend name, and the command.
func splitBackend(arg string) (backend, command string) {
	word, rest, _ := strings.Cut(strings.TrimSpace(arg), " ")
	switch {
	case strings.HasPrefix(word, "--backend="):
		return strings.TrimPrefix(word, "--backend="), strings.TrimSpace(rest)
	case word == "--backend":
		backend, command, _ = strings.Cut(strings.TrimSpace(rest), " ")
		return backend, strings.TrimSpace(command)
	}
	return "", strings.TrimSpace(arg)
}

// tryTab shows how the rules treat a command, without running it.
var tryTab = component.New(func(c *state.Ctx, props tryProps) element.Node {
	env, a := kit.Use(c), props.approvals
	var given [2]string
	if props.mine {
		given[0], given[1] = splitBackend(props.arg)
	}
	backend, setBackend := state.UseState(c, given[0])
	command, setCommand := state.UseState(c, given[1])
	mine, setMine := state.UseState(c, a.session != "")
	result, setResult := state.UseState[*approvalsv1.TestResponse](c, nil)
	places := kit.UseQuery(c, func(ctx context.Context) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(env.Conn()).Options(ctx, &configv1.OptionsRequest{
			Profile: a.profile, Key: backendSetting,
		})
	}, a.profile)

	test := func(ctx context.Context) error {
		request := &approvalsv1.TestRequest{Profile: a.profile, Command: command, Backend: backend}
		if mine {
			request.Session = a.session
		}
		answer, err := a.client().Test(ctx, request)
		if err == nil {
			setResult(answer)
		}
		return err
	}
	state.UseEffect(c, func() state.Cleanup {
		if command != "" {
			env.Go(kit.T("Try a command"), test)
		}
		return nil
	}, state.OnMount)

	options := []component.Choice[string]{{Item: component.Item{ID: "none", Label: kit.T("The profile's setting")}, Value: ""}}
	for _, o := range places.Value.GetOptions() {
		options = append(options, component.Choice[string]{
			Item: component.Item{Label: kit.Or(o.GetTitle(), o.GetValue()), Description: o.GetDescription()}, Value: o.GetValue(),
		})
	}
	if !slices.ContainsFunc(options, func(o component.Choice[string]) bool { return o.Value == backend }) {
		options = append(options, component.Choice[string]{Item: component.Item{Label: backend}, Value: backend})
	}
	var own, answer element.Node
	if a.session != "" {
		own = component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: kit.T("Use this session's mode")}, Value: state.Bind(mine, setMine),
		}})
	}
	if result != nil {
		answer = tried(result)
	}
	return scroll(
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Command")}, Value: state.Bind(command, setCommand),
				Hint: kit.T("Press Enter to check the command against the rules. It does not run."),
			},
			Placeholder: "rm -rf build",
			OnSubmit:    func(string) { env.Go(kit.T("Try a command"), test) },
		}}),
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Where it would run")}, Value: state.Bind(backend, setBackend),
			},
			Choices: component.Choices[string]{Options: options},
		}),
		own,
		kit.Buttons(kit.Action{Label: kit.T("Try it"), Primary: true, Disabled: strings.TrimSpace(command) == "", Run: test}),
		answer,
	)
})

// tried shows how the rules treat a command.
func tried(r *approvalsv1.TestResponse) element.Node {
	said, tone := r.GetVerdict(), style.Neutral
	switch r.GetVerdict() {
	case "allow":
		said, tone = kit.T("It runs without asking."), style.Success
	case "ask-approval":
		said, tone = kit.T("The agent asks first."), style.Warning
	case "hardline-deny":
		said, tone = kit.T("It is always refused."), style.Danger
	case "user-deny":
		said, tone = kit.T("It is on your list of blocked commands."), style.Danger
	}
	place := kit.Or(r.GetBackendTitle(), r.GetBackend())
	if r.GetIsolated() {
		place = kit.T("%s, an isolated sandbox that only checks for blocked commands", place)
	}
	return component.Col(component.Props{Gap: 1},
		kit.Banner(tone, said),
		kit.Facts(
			kit.Fact{Label: kit.T("Command"), Value: r.GetCommand()},
			kit.Fact{Label: kit.T("Why"), Value: r.GetDetail()},
			kit.Fact{Label: kit.T("Rule"), Value: r.GetRule()},
			kit.Fact{Label: kit.T("Where it would run"), Value: place},
			kit.Fact{Label: kit.T("Interpreted as"), Value: strings.Join(r.GetVariants(), "\n")},
		),
	)
}
