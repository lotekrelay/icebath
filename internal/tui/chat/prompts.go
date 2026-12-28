package chat

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Asks collects the prompts that reach the window outside the session's own events: sudo passwords, secrets for skills, codes from
// websites, connections for the agent, and actions on this computer.
type Asks struct {
	sudo        *state.Store[[]*terminalv1.SudoAsk]
	secrets     *state.Store[[]*skillsv1.SecretAsk]
	codes       *state.Store[[]*browserv1.CodeAsk]
	connections *state.Store[[]*mcpv1.Operation]
	consents    *state.Store[[]*consent]
}

// consent is an action that a server on another computer wants to take on this computer. It waits for the user's decision.
type consent struct {
	ask    icebath.DeviceConsent
	answer chan icebath.DeviceDecision
}

// NewAsks returns an empty set of prompts.
func NewAsks() *Asks {
	return &Asks{
		sudo: state.NewStore([]*terminalv1.SudoAsk(nil)), secrets: state.NewStore([]*skillsv1.SecretAsk(nil)),
		codes: state.NewStore([]*browserv1.CodeAsk(nil)), connections: state.NewStore([]*mcpv1.Operation(nil)),
		consents: state.NewStore([]*consent(nil)),
	}
}

// Follow keeps the prompts for the window's profile up to date until ctx ends.
func (a *Asks) Follow(ctx context.Context, client *icebath.Client) {
	var sudo *icebath.SudoFollower
	sudo = client.FollowSudo(ctx, &terminalv1.SudoAsksRequest{}, func(*terminalv1.SudoAsksResponse) {
		if sudo != nil {
			a.sudo.Set(sudo.Pending())
		}
	}, icebath.FollowOptions{})
	var secrets *icebath.SecretsFollower
	secrets = client.FollowSecrets(ctx, &skillsv1.SecretsRequest{}, func(*skillsv1.SecretsResponse) {
		if secrets != nil {
			a.secrets.Set(secrets.Pending())
		}
	}, icebath.FollowOptions{})
}

// FollowSession lets the window answer a session's own prompts until ctx ends: codes for its browser and connections for its agent.
// The server opens a connection prompt only in a session that a window follows by its ID.
func (a *Asks) FollowSession(ctx context.Context, client *icebath.Client, session, profile string) {
	a.connections.Set(nil)
	var connections *icebath.ConnectionsFollower
	connections = client.FollowConnections(ctx, &mcpv1.WatchRequest{Session: session, Profile: profile}, func(*mcpv1.Operation, bool) {
		if connections != nil {
			a.connections.Set(connections.Open())
		}
	}, icebath.FollowOptions{})
	a.codes.Set(nil)
	var codes *icebath.CodesFollower
	codes = client.FollowCodes(ctx, &browserv1.CodesRequest{Session: session, Profile: profile}, func(*browserv1.CodeAsk) {
		if codes != nil {
			a.codes.Set(codes.Pending())
		}
	}, icebath.FollowOptions{})
}

// Consent asks the user about an action that a server on another computer wants to take on this computer.
func (a *Asks) Consent(ctx context.Context, ask icebath.DeviceConsent) icebath.DeviceDecision {
	waiting := &consent{ask: ask, answer: make(chan icebath.DeviceDecision, 1)}
	a.consents.Update(func(all []*consent) []*consent { return append(slices.Clone(all), waiting) })
	defer a.consents.Update(func(all []*consent) []*consent {
		return slices.DeleteFunc(slices.Clone(all), func(c *consent) bool { return c == waiting })
	})
	select {
	case decision := <-waiting.answer:
		return decision
	case <-ctx.Done():
		return icebath.DeviceDeny
	}
}

type promptsProps struct {
	ctrl *Controller
	asks *Asks
}

// Prompts shows the prompts that wait for the user, the most urgent first: an action on this computer, an approval, a question from
// the agent, a password, a code, a secret. It is empty when nothing is pending.
func Prompts(ctrl *Controller, asks *Asks) element.Node {
	return prompts(promptsProps{ctrl: ctrl, asks: asks})
}

var prompts = component.New(func(c *state.Ctx, props promptsProps) element.Node {
	state.Use(c, props.ctrl.rev)
	t := props.ctrl.Transcript()
	sudo := state.Use(c, props.asks.sudo)
	secrets := state.Use(c, props.asks.secrets)
	codes := state.Use(c, props.asks.codes)
	consents := state.Use(c, props.asks.consents)
	connections := state.Use(c, props.asks.connections)

	var shown element.Node
	waiting := len(t.Approvals()) + len(sudo) + len(secrets) + len(codes) + len(consents)
	if t.Questions() != nil {
		waiting++
	}
	switch {
	case len(consents) > 0:
		shown = consentPrompt(consents[0]).Key("consent:" + consents[0].ask.Summary)
	case len(t.Approvals()) > 0:
		a := t.Approvals()[0]
		shown = approvalPrompt(approvalProps{ctrl: props.ctrl, approval: a, more: len(t.Approvals()) - 1}).Key("approval:" + a.GetId())
	case t.Questions() != nil:
		shown = questionPrompt(questionProps{ctrl: props.ctrl, batch: t.Questions()}).Key("questions:" + t.Questions().GetId())
	case len(sudo) > 0:
		shown = sudoPrompt(sudoProps{env: props.ctrl.env, ask: sudo[0]}).Key("sudo:" + sudo[0].GetId())
	case len(codes) > 0:
		shown = codePrompt(codeProps{env: props.ctrl.env, ask: codes[0]}).Key("code:" + codes[0].GetId())
	case len(secrets) > 0:
		shown = secretPrompt(secretProps{env: props.ctrl.env, ask: secrets[0]}).Key("secret:" + secrets[0].GetId())
	}
	var linking element.Node
	if n := len(connections); n > 0 {
		linking = component.Row(component.Props{Gap: 1, Padding: style.XY(1, 0), AlignItems: style.Center},
			kit.Toned(kit.N(n, "The agent is asking for %d connection.", "The agent is asking for %d connections.", n), style.Warning),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: kit.T("Answer"), Style: style.Style{Height: 1},
				Listeners: kit.OnClick(func() { props.ctrl.env.Open("connections", "") }),
			}}),
		)
	}
	if shown == nil && linking == nil {
		return nil
	}
	var more element.Node
	if waiting > 1 {
		more = kit.Quiet(kit.N(waiting-1, "%d more prompt is waiting.", "%d more prompts are waiting.", waiting-1))
	}
	return component.Col(component.Props{FlexShrink: style.Off, MaxHeight: style.Pct(70)}, linking, shown, more)
})

// frame is the box around a prompt.
func frame(theme style.Theme, title string, tone style.Tone, children ...element.Node) element.Node {
	return component.Col(component.Props{
		Margin: style.XY(1, 0), Padding: style.XY(1, 0), Gap: 1, FlexShrink: style.On, MinHeight: style.Zero,
		Border: style.Border{Frame: style.FrameRounded, Title: title, Color: theme.Tone(tone)}, FocusTrap: false,
		Overflow: style.OverflowHidden,
	}, children...)
}

// answerButton is an answer button in a prompt.
func answerButton(label, key string, tone style.Tone, solid, focus bool, do func()) element.Node {
	material := style.Tint
	if solid {
		material = style.Solid
	}
	return component.Button(component.ButtonProps{Props: component.Props{
		Label: label + "  " + key, AutoFocus: focus, Listeners: kit.OnClick(do),
		Style: style.Style{Height: 1, Surface: style.Surface{Material: material, Tone: tone}},
	}})
}

type approvalProps struct {
	ctrl     *Controller
	approval *agentv1.Approval
	more     int
}

// approvalPrompt asks whether the agent may do something, such as run a command, change files or install a program.
var approvalPrompt = component.New(func(c *state.Ctx, props approvalProps) element.Node {
	theme := state.Use(c, app.Theme)
	a, ctrl := props.approval, props.ctrl
	// The server needs to know that the prompt is on the screen.
	state.UseEffect(c, func() state.Cleanup {
		session, profile := ctrl.Session()
		ctrl.env.Go(kit.T("Acknowledge the prompt"), func(ctx context.Context) error {
			_, _ = ctrl.agent.Acknowledge(ctx, &agentv1.AcknowledgeRequest{SessionId: session, Profile: profile, Id: a.GetId()})
			return nil
		})
		return nil
	}, state.OnMount)

	offered := map[string]string{}
	for _, choice := range a.GetChoices() {
		offered[choice.GetValue()] = choice.GetLabel()
	}
	if len(offered) == 0 {
		offered = map[string]string{"once": kit.T("Allow once"), "deny": kit.T("Deny")}
	}
	var actions []kit.Action
	add := func(value, key string, tone style.Tone, do func()) {
		if label, ok := offered[value]; ok {
			actions = append(actions, kit.Action{Label: label, Key: key, Tone: tone, Do: do})
		}
	}
	add("once", "y", style.Success, func() { ctrl.Approve(a.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE) })
	add("session", "s", style.Primary, func() { ctrl.Approve(a.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_SESSION) })
	add("always", "a", style.Warning, func() { ctrl.Approve(a.GetId(), agentv1.ApprovalScope_APPROVAL_SCOPE_ALWAYS) })
	add("deny", "n", style.Danger, func() { ctrl.Deny(a.GetId(), "") })
	actions = append(actions, kit.Action{Label: kit.T("Deny and say why"), Key: "r", Tone: style.Danger, Do: func() {
		ctrl.env.Prompt(kit.Prompt{
			Title: kit.T("Deny"), Label: kit.T("Tell the agent what to do instead"), Lines: true, Yes: kit.T("Deny"),
			Submit: func(_ context.Context, reason string) error {
				ctrl.Deny(a.GetId(), reason)
				return nil
			},
		})
	}})
	kit.UseActions(c, kit.T("Approval"), actions...)

	var rows []element.Node
	if reason := a.GetReason(); reason != "" {
		rows = append(rows, component.Text(reason))
	}
	if command := a.GetCommand(); command != "" {
		rows = append(rows, component.ScrollView(component.ScrollViewProps{Props: component.Props{
			Style: style.Style{MaxHeight: 8, FlexShrink: style.On, MinHeight: 1},
		}}, component.Text(command, style.Style{Ink: style.Ink{FG: theme.FGHighlight}, TextWrap: style.WrapChar})))
	}
	for _, edit := range a.GetEdits() {
		rows = append(rows, component.DiffView(component.DiffViewProps{
			Props: component.Props{Style: style.Style{MaxHeight: 12, FlexShrink: style.On, MinHeight: 2}},
			Old:   edit.GetBefore(), New: edit.GetAfter(), FileName: edit.GetPath(), WordDiff: true, ContextLines: 2,
		}))
	}
	if a.GetSmartDenied() {
		rows = append(rows, kit.Toned(kit.T("The reviewer flagged this as dangerous."), style.Danger))
	}
	if keys := a.GetKeys(); len(keys) > 0 {
		rows = append(rows, kit.Quiet(kit.T("Allowing more than once covers: %s", strings.Join(keys, ", "))))
	}
	buttons := make([]element.Node, len(actions))
	for i, action := range actions {
		buttons[i] = answerButton(action.Label, action.Key, action.Tone, i == 0, i == 0, action.Do)
	}
	rows = append(rows, component.Row(component.Props{Gap: 1, FlexWrap: style.On, FlexShrink: style.Off}, buttons...))
	return frame(theme, kit.Or(a.GetTitle(), kit.T("The agent asks for approval")), style.Warning, rows...)
})

type questionProps struct {
	ctrl  *Controller
	batch *agentv1.Questions
}

// questionPrompt asks a batch's questions one after the other.
var questionPrompt = component.New(func(c *state.Ctx, props questionProps) element.Node {
	theme := state.Use(c, app.Theme)
	batch, ctrl := props.batch, props.ctrl
	typed, setTyped := state.UseState(c, "")
	picked, setPicked := state.UseState(c, []string(nil))
	var q *agentv1.Question
	left := 0
	for _, each := range batch.GetQuestions() {
		if _, answered := batch.GetAnswers()[each.GetId()]; !answered {
			if q == nil {
				q = each
			}
			left++
		}
	}
	dismiss := kit.Action{Label: kit.T("Dismiss the questions"), Key: "ctrl+x", Global: true, Do: func() { ctrl.Dismiss(batch.GetId()) }}
	kit.UseActions(c, kit.T("Questions"), dismiss)
	if q == nil {
		return nil
	}
	answer := func(values ...string) {
		setTyped("")
		setPicked(nil)
		ctrl.Answer(batch.GetId(), q.GetId(), values...)
	}
	title := kit.T("The agent asks")
	if from := batch.GetFrom(); from != "" {
		title = kit.T("%s asks", from)
	}
	rows := []element.Node{component.Markdown(component.MarkdownProps{Content: q.GetText()})}
	choices := q.GetChoices()
	switch {
	case len(choices) > 0 && q.GetMultiSelect():
		options := make([]component.Choice[string], len(choices))
		for i, choice := range choices {
			options[i] = component.Choice[string]{Item: component.Item{Label: choice}, Value: choice}
		}
		rows = append(rows, component.MultiSelect(component.MultiSelectProps[string]{
			Field: component.Field[[]string]{
				Props: component.Props{Label: kit.T("Choose any"), AutoFocus: true, Style: style.Style{MaxHeight: 10}},
				Value: state.Bind(picked, setPicked),
			},
			Choices:  component.Choices[string]{Options: options},
			OnSubmit: func(values []string) { answer(values...) },
		}))
	case len(choices) > 0:
		rows = append(rows, component.List(component.ListProps[string]{
			Collection: component.Collection[string]{
				Props:      component.Props{Label: kit.T("Choose one"), AutoFocus: true, Style: style.Style{MaxHeight: 10}},
				Items:      choices,
				ItemKey:    func(s string) string { return s },
				OnActivate: func(e component.Entry[string]) { answer(e.Item) },
			},
		}))
	}
	if len(choices) == 0 || !q.GetClosed() {
		in := component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Your answer"), AutoFocus: len(choices) == 0},
				Value: state.Bind(typed, setTyped),
			},
			OnSubmit: func(value string) {
				if value != "" {
					answer(value)
				}
			},
		}}
		if q.GetSecret() {
			in.Mask = '•'
		}
		rows = append(rows, component.Input(in))
	}
	if left > 1 {
		rows = append(rows, kit.Quiet(kit.N(left-1, "%d more question follows.", "%d more questions follow.", left-1)))
	}
	rows = append(rows, component.Row(component.Props{JustifyContent: style.End},
		answerButton(dismiss.Label, "ctrl+x", style.Neutral, false, false, dismiss.Do)))
	return frame(theme, title, style.Primary, rows...)
})

type sudoProps struct {
	env *kit.Env
	ask *terminalv1.SudoAsk
}

// sudoPrompt asks for the password that one of the agent's commands needs.
var sudoPrompt = component.New(func(c *state.Ctx, props sudoProps) element.Node {
	theme := state.Use(c, app.Theme)
	typed, setTyped := state.UseState(c, "")
	answer := func(password string) {
		props.env.Go(kit.T("Answer the password prompt"), func(ctx context.Context) error {
			_, err := terminalv1connect.NewSudoServiceClient(props.env.Conn()).Answer(ctx, &terminalv1.AnswerSudoRequest{
				Id: props.ask.GetId(), Password: password, Profile: props.ask.GetProfile(), RequestId: uuid.NewString(),
			})
			return err
		})
	}
	var again element.Node
	if props.ask.GetAgain() {
		again = kit.Toned(kit.T("The last password was wrong."), style.Danger)
	}
	return frame(theme, kit.T("A command needs your password"), style.Warning,
		component.Text(props.ask.GetCommand(), style.Style{Ink: style.Ink{FG: theme.FGHighlight}, TextWrap: style.WrapChar}),
		again,
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Password for sudo"), AutoFocus: true},
					Value: state.Bind(typed, setTyped), Hint: kit.T("It is passed to the command and is not saved."),
				},
				OnSubmit: answer,
			},
			Mask: '•',
		}),
		component.Row(component.Props{JustifyContent: style.End},
			answerButton(kit.T("Decline"), "", style.Neutral, false, false, func() { answer("") })),
	)
})

type codeProps struct {
	env *kit.Env
	ask *browserv1.CodeAsk
}

// codePrompt asks for the code that a website sent while the agent was signing in there.
var codePrompt = component.New(func(c *state.Ctx, props codeProps) element.Node {
	theme := state.Use(c, app.Theme)
	typed, setTyped := state.UseState(c, "")
	answer := func(code string) {
		if code == "" {
			return
		}
		props.env.Go(kit.T("Send the code"), func(ctx context.Context) error {
			_, err := browserv1connect.NewBrowserServiceClient(props.env.Conn()).Code(ctx, &browserv1.CodeRequest{
				Id: props.ask.GetId(), Code: code, Profile: props.ask.GetProfile(), RequestId: uuid.NewString(),
			})
			return err
		})
	}
	said := kit.T("%s asks for a one-time code.", props.ask.GetSite())
	if hint := props.ask.GetHint(); hint != "" {
		said = kit.T("%s asks for a one-time code, which it sent to %s.", props.ask.GetSite(), hint)
	}
	var until element.Node
	if deadline := props.ask.GetDeadline(); deadline > 0 {
		until = kit.Quiet(kit.T("It waits until %s.", kit.Language().Clock(time.Unix(int64(deadline), 0))))
	}
	return frame(theme, kit.T("A website asks for a code"), style.Primary,
		component.Text(said), until,
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Code"), AutoFocus: true}, Value: state.Bind(typed, setTyped),
				Hint: kit.T("It goes straight to the page and is not saved."),
			},
			OnSubmit: answer,
		}}),
	)
})

type secretProps struct {
	env *kit.Env
	ask *skillsv1.SecretAsk
}

// secretPrompt asks for a secret that a skill needs, such as an API key.
var secretPrompt = component.New(func(c *state.Ctx, props secretProps) element.Node {
	theme := state.Use(c, app.Theme)
	typed, setTyped := state.UseState(c, "")
	ask := props.ask
	answer := func(value string) {
		props.env.Go(kit.T("Answer the secret prompt"), func(ctx context.Context) error {
			_, err := skillsv1connect.NewSkillsServiceClient(props.env.Conn()).AnswerSecret(ctx, &skillsv1.AnswerSecretRequest{
				Scope: &skillsv1.Scope{Profile: ask.GetProfile()}, Id: ask.GetId(), Value: value, RequestId: uuid.NewString(),
			})
			return err
		})
	}
	return frame(theme, kit.T("The skill %s needs a secret", ask.GetSkill()), style.Primary,
		component.Text(kit.Or(ask.GetPrompt(), ask.GetVariable())),
		kit.Quiet(ask.GetHelp()),
		kit.Quiet(ask.GetRequiredFor()),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: ask.GetVariable(), AutoFocus: true}, Value: state.Bind(typed, setTyped),
					Hint: kit.T("It is saved in the profile's keys file."),
				},
				OnSubmit: func(value string) {
					if value != "" {
						answer(value)
					}
				},
			},
			Mask: '•',
		}),
		component.Row(component.Props{JustifyContent: style.End},
			answerButton(kit.T("Skip"), "", style.Neutral, false, false, func() { answer("") })),
	)
})

// consentPrompt asks whether an agent from a server on another computer may act on this computer.
var consentPrompt = component.New(func(c *state.Ctx, waiting *consent) element.Node {
	theme := state.Use(c, app.Theme)
	answer := func(decision icebath.DeviceDecision) func() {
		return func() {
			select {
			case waiting.answer <- decision:
			default:
			}
		}
	}
	actions := []kit.Action{
		{Label: kit.T("Allow once"), Key: "y", Tone: style.Success, Do: answer(icebath.DeviceAllowOnce)},
		{Label: kit.T("Allow for this session"), Key: "s", Tone: style.Primary, Do: answer(icebath.DeviceAllowSession)},
		{Label: kit.T("Deny"), Key: "n", Tone: style.Danger, Do: answer(icebath.DeviceDeny)},
	}
	kit.UseActions(c, kit.T("This computer"), actions...)
	ask := waiting.ask
	var hidden element.Node
	if ask.Hidden {
		hidden = kit.Toned(kit.T("This contains hidden or control characters, shown here as escapes."), style.Danger)
	}
	buttons := make([]element.Node, len(actions))
	for i, action := range actions {
		buttons[i] = answerButton(action.Label, action.Key, action.Tone, i == 0, i == 0, action.Do)
	}
	return frame(theme, kit.T("An agent on another computer wants to use this computer"), style.Warning,
		kit.Facts(
			kit.Fact{Label: kit.T("Tool"), Value: ask.Tool},
			kit.Fact{Label: kit.T("Session"), Value: ask.Session},
			kit.Fact{Label: kit.T("Profile"), Value: ask.Profile},
		),
		component.Text(ask.Summary),
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: 8, MinHeight: 1}}},
			component.Text(ask.Detail, style.Style{Ink: style.Ink{FG: theme.FGHighlight}, TextWrap: style.WrapChar})),
		hidden,
		component.Row(component.Props{Gap: 1, FlexWrap: style.On, FlexShrink: style.Off}, buttons...),
	)
})
