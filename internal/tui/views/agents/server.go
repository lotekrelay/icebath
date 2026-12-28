package agents

import (
	"context"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// methods lists the extension methods that a client can call.
var methods = component.New(func(c *state.Ctx, props partProps) element.Node {
	env, s := kit.Use(c), props.session
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.MethodsResponse, error) {
		return service(env).Methods(ctx, &agentv1.MethodsRequest{})
	})
	key := func(m *agentv1.ExtensionMethod) string { return m.GetExtension() + "\x00" + m.GetName() }
	all := listed.Value.GetMethods()
	selected := useRow(c, props.at.row(tabMethods), keysOf(all, key))
	call := func(m *agentv1.ExtensionMethod) { askCall(env, s, m) }
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("The server's extensions can provide methods for clients to call."),
		Actions: []kit.Action{
			{Label: kit.T("Call by name"), Key: "n", Do: func() { call(nil) }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	}, kit.Load(listed, func(*agentv1.MethodsResponse) element.Node {
		return focused(kit.Table(kit.TableProps[*agentv1.ExtensionMethod]{
			Label: kit.T("Methods"), Items: all, Key: key, Selected: selected, Filter: len(all) > 8, OnOpen: call,
			Empty: kit.T("No running extension provides a method to call. Use \"Call by name\" for a method that is not listed."),
			Actions: func(m *agentv1.ExtensionMethod) []kit.Action {
				return []kit.Action{{Label: kit.T("Call"), Key: "c", Primary: true, Do: func() { call(m) }}}
			},
			Columns: []kit.Column[*agentv1.ExtensionMethod]{
				{Title: kit.T("Extension"), Width: 22, Text: func(m *agentv1.ExtensionMethod) string { return kit.Or(m.GetTitle(), m.GetExtension()) }},
				{Title: kit.T("Method"), Width: 24, Text: (*agentv1.ExtensionMethod).GetName},
				{Title: kit.T("Description"), Width: style.Fr(1), Quiet: true, Text: (*agentv1.ExtensionMethod).GetAbout},
			},
		}))
	}))
})

// askCall asks for the arguments to an extension's method, calls the method and shows its answer. If m is nil, it also asks for
// the extension and the method.
func askCall(env *kit.Env, s kit.Session, m *agentv1.ExtensionMethod) {
	request := &agentv1.CallRequest{Profile: s.Profile, Extension: m.GetExtension(), Method: m.GetName(), SessionId: s.ID}
	title := kit.T("Call a method")
	only := []string{"extension", "method", "params"}
	if m != nil {
		title, only = kit.T("Call %s", m.GetName()), []string{"params"}
	}
	choices := map[string][]kit.Choice{}
	if s.ID != "" {
		only = append(only, "session_id")
		choices["session_id"] = []kit.Choice{{Value: s.ID, Label: kit.T("This session")}}
	}
	env.Ask(title, kit.FormProps{
		Message: request, Only: only, Yes: kit.T("Call"), Choices: choices,
		Labels: map[string]string{
			"extension": kit.T("Extension"), "method": kit.T("Method"), "params": kit.T("Arguments"), "session_id": kit.T("Session"),
		},
		Hints: map[string]string{
			"extension":  kit.T("An extension in this profile."),
			"method":     kit.T("The method's name in the extension."),
			"params":     kit.Or(m.GetAbout(), kit.T("The extension decides which arguments it accepts.")) + " " + kit.T("Write them as a JSON object, or leave this empty if there are none."),
			"session_id": kit.T("The session for this call, if the method needs a session."),
		},
		OnSubmit: func(ctx context.Context, filled proto.Message) error {
			r, err := service(env).Call(ctx, filled.(*agentv1.CallRequest))
			if err != nil {
				return err
			}
			env.Show(kit.T("Answer from %s", filled.(*agentv1.CallRequest).GetMethod()), callAnswer(r.GetResult()))
			return nil
		},
	})
}

// callAnswer shows a method's answer.
func callAnswer(v *structpb.Value) element.Node {
	if v == nil {
		return kit.Quiet(kit.T("The answer is empty."))
	}
	if said, ok := v.GetKind().(*structpb.Value_StringValue); ok {
		return component.Text(said.StringValue)
	}
	out, err := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(v)
	if err != nil {
		return kit.Banner(style.Danger, kit.Said(err))
	}
	return component.CodeBlock(component.CodeBlockProps{Code: string(out), Language: "json"})
}

// leaving shows what keeps running in this window's sessions when it closes, and offers to run their end hooks.
var leaving = component.New(func(c *state.Ctx, props partProps) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.PartingResponse, error) {
		return service(env).Parting(ctx, &agentv1.PartingRequest{})
	}, props.beat.turns, props.beat.agents)
	all := listed.Value.GetSessions()
	selected := useRow(c, props.at.row(tabLeaving), keysOf(all, (*agentv1.PartingSession).GetSessionId))
	title := func(p *agentv1.PartingSession) string { return kit.Or(line(p.GetTitle()), kit.T("Untitled session")) }
	open := func(p *agentv1.PartingSession) {
		env.Push(title(p), kit.Body(kit.BodyProps{Scroll: true}, partingFacts(p),
			kit.Section(kit.T("Since this window's first message"), visitFacts(p.GetVisit()))))
	}
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("These sessions are open in this window or received messages from it. The list shows what keeps running if you leave now."),
		Actions: []kit.Action{
			{Label: kit.T("Run all end hooks"), Key: "c", Tone: style.Danger, Disabled: len(all) == 0, Do: func() { askFinalize(env, all, listed.Reload) }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	}, kit.Load(listed, func(*agentv1.PartingResponse) element.Node {
		return focused(kit.Table(kit.TableProps[*agentv1.PartingSession]{
			Label: kit.T("This window's sessions"), Items: all, Key: (*agentv1.PartingSession).GetSessionId, Selected: selected, OnOpen: open, NoSort: true,
			Empty: kit.T("This window has no open session and has not sent any messages."),
			Actions: func(p *agentv1.PartingSession) []kit.Action {
				return []kit.Action{
					{Label: kit.T("View"), Key: "w", Do: func() { open(p) }},
					{Label: kit.T("Open in the chat"), Key: "o", Do: func() { env.OpenSession(p.GetSessionId(), p.GetProfile()) }},
					{Label: kit.T("Run its end hooks"), Key: "x", Tone: style.Danger, Do: func() { askFinalize(env, []*agentv1.PartingSession{p}, listed.Reload) }},
				}
			},
			Columns: []kit.Column[*agentv1.PartingSession]{
				{Title: kit.T("Session"), Width: style.Fr(1), Text: title},
				{Title: kit.T("State"), Width: 18, Text: func(p *agentv1.PartingSession) string { said, _ := phaseSaid(p.GetPhase()); return said },
					Tone: func(p *agentv1.PartingSession) style.Tone { _, tone := phaseSaid(p.GetPhase()); return tone }},
				{Title: kit.T("When you leave"), Width: style.Fr(2), Quiet: true, Text: func(p *agentv1.PartingSession) string {
					return kit.Or(p.GetWords(), kit.T("Nothing keeps running."))
				}},
			},
		}))
	}))
})

// phaseSaid describes what a session is doing.
func phaseSaid(phase string) (string, style.Tone) {
	switch phase {
	case "replying":
		return kit.T("Replying"), style.Primary
	case "waiting":
		return kit.T("Waiting for you"), style.Warning
	case "":
		return kit.T("Idle"), style.Neutral
	}
	return kit.Humanize(phase), style.Neutral
}

// partingFacts shows what keeps running in a session when the window closes.
func partingFacts(p *agentv1.PartingSession) element.Node {
	said, tone := phaseSaid(p.GetPhase())
	resumes := ""
	if p.GetResumesWithinSeconds() > 0 {
		resumes = kit.T("Within %s after the server stops", kit.Span(time.Duration(p.GetResumesWithinSeconds())*time.Second))
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
		kit.Fact{Label: kit.T("When you leave"), Value: kit.Or(p.GetWords(), kit.T("Nothing keeps running."))},
		kit.Fact{Label: kit.T("Running subagents"), Value: positive(p.GetSubagents())},
		kit.Fact{Label: kit.T("Running commands"), Value: positive(p.GetBackground())},
		kit.Fact{Label: kit.T("Interrupted reply can resume"), Value: resumes},
		kit.Fact{Label: kit.T("Profile"), Value: p.GetProfile()},
		kit.Fact{Label: kit.T("ID"), Value: p.GetSessionId()},
	)
}

// askFinalize runs the end hooks for the given sessions and shows their messages.
func askFinalize(env *kit.Env, all []*agentv1.PartingSession, after func()) {
	n := len(all)
	env.Ask(kit.N(n, "Run a session's end hooks", "Run the end hooks for %d sessions", n), kit.FormProps{
		Message: &agentv1.FinalizeRequest{Reason: "shutdown"}, Only: []string{"reason"}, Tone: style.Danger, Yes: kit.T("Run the hooks"),
		Labels: map[string]string{"reason": kit.T("Reason")},
		Hints: map[string]string{
			"reason": kit.T("The hooks receive this reason. They run once per session, and a Git worktree created for the session is cleaned up. The session stays open."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			// A request covers sessions from one profile, but the window may have sessions from several.
			byProfile := map[string][]string{}
			var order []string
			for _, p := range all {
				if byProfile[p.GetProfile()] == nil {
					order = append(order, p.GetProfile())
				}
				byProfile[p.GetProfile()] = append(byProfile[p.GetProfile()], p.GetSessionId())
			}
			var said []string
			for _, profile := range order {
				r, err := service(env).Finalize(ctx, &agentv1.FinalizeRequest{
					SessionIds: byProfile[profile], Profile: profile, Reason: m.(*agentv1.FinalizeRequest).GetReason(),
				})
				if err != nil {
					return err
				}
				said = append(said, r.GetMessages()...)
			}
			after()
			if len(said) > 0 {
				env.Show(kit.T("Messages from the hooks"), markdown(strings.Join(said, "\n\n")))
			}
			env.Done(kit.T("The end hooks have run"))
			return nil
		},
	})
}

// server shows information about the server's computer and the profile's environment file, and offers actions for clients that run
// commands on their own.
var server = component.New(func(c *state.Ctx, props partProps) element.Node {
	env, s := kit.Use(c), props.session
	battery := kit.UseQuery(c, func(ctx context.Context) (*agentv1.BatteryResponse, error) {
		return service(env).Battery(ctx, &agentv1.BatteryRequest{})
	})
	file := state.Use(c, props.at.env)
	var variables element.Node
	if file == nil {
		variables = kit.Quiet(kit.T("Reload the environment file to see which variables it sets. Their values never leave the server."))
	} else {
		variables = kit.Facts(
			kit.Fact{Label: kit.T("File"), Value: file.GetPath()},
			kit.Fact{Label: kit.T("In short"), Value: file.GetSaid()},
			kit.Fact{Label: kit.T("Changed variables"), Value: kit.Number(file.GetUpdated())},
			kit.Fact{Label: kit.T("Variables"), Value: kit.Or(strings.Join(file.GetNames(), ", "), kit.T("None"))},
		)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Reload the environment file"), Key: "e", Primary: file == nil, Run: func(ctx context.Context) error {
			r, err := service(env).ReloadEnv(ctx, &agentv1.ReloadEnvRequest{SessionId: s.ID, Profile: s.Profile, RequestId: newRequest()})
			if err != nil {
				return err
			}
			props.at.env.Set(r)
			env.Notify(style.Success, kit.T("Environment file reloaded"), r.GetSaid())
			return nil
		}},
		{Label: kit.T("Ask to confirm a command"), Key: "c", Disabled: s.ID == "", Do: func() { askConfirm(env, s) }},
		{Label: kit.T("Tell the hooks about a command"), Key: "h", Disabled: s.ID == "", Do: func() { askObserve(env, s) }},
		{Label: kit.T("Reload"), Key: "r", Do: battery.Reload},
	}}, scroll(
		kit.Section(kit.T("The server's battery"), inline(battery, batteryFacts)),
		kit.Section(kit.T("The profile's environment file"), variables),
		kit.Section(kit.T("Commands run by other programs"), kit.Quiet(kit.T("A script or another program that runs a slash command on its own can make the session ask for "+
			"your approval first, and can inform the hooks that listen for commands. You can try both here."))),
	))
})

// batteryFacts shows the server's battery charge.
func batteryFacts(r *agentv1.BatteryResponse) element.Node {
	if !r.GetAvailable() {
		return kit.Quiet(kit.T("The server's computer has no battery, or its charge cannot be read."))
	}
	tone := style.Success
	switch r.GetCategory() {
	case "warn":
		tone = style.Warning
	case "bad", "critical":
		tone = style.Danger
	case "unknown":
		tone = style.Neutral
	}
	power := kit.T("On battery")
	switch {
	case r.GetCharging():
		power = kit.T("Charging")
	case r.GetPlugged():
		power = kit.T("Plugged in")
	}
	left, saver := "", kit.T("Off")
	if r.GetSecondsLeft() > 0 {
		left = kit.Span((time.Duration(r.GetSecondsLeft()) * time.Second).Round(time.Minute))
	}
	if r.GetSaver() {
		saver = kit.T("On")
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Charge"), Value: kit.T("%d%%", r.GetPercent()), Tone: tone},
		kit.Fact{Label: kit.T("Power"), Value: power},
		kit.Fact{Label: kit.T("Lasts about"), Value: left},
		kit.Fact{Label: kit.T("Power saving"), Value: saver},
	)
}

// askConfirm makes the session ask the user whether a command may go ahead, the same way a client asks before a destructive
// command.
func askConfirm(env *kit.Env, s kit.Session) {
	env.Ask(kit.T("Ask to confirm a command"), kit.FormProps{
		Message: &agentv1.ConfirmRequest{SessionId: s.ID, Profile: s.Profile}, Only: []string{"command", "detail"}, Yes: kit.T("Ask"),
		Labels: map[string]string{"command": kit.T("Command"), "detail": kit.T("Details")},
		Hints: map[string]string{
			"command": kit.T("A slash command without its slash, such as \"quit --delete\". This only asks the question. The command does not run."),
			"detail":  kit.T("Describe what the command deletes or resets. The question includes this text."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*agentv1.ConfirmRequest)
			request.Command = strings.TrimPrefix(strings.TrimSpace(request.GetCommand()), "/")
			// The call lasts until the user answers the question in the chat.
			env.Task(kit.Task{Title: kit.T("Confirm /%s", request.GetCommand()), Run: func(ctx context.Context, log *kit.Log) error {
				log.Line(kit.T("The question is in the chat. Keep this running in the background and answer the question there."))
				log.Progress(kit.T("Waiting for the answer"), 0, 0)
				r, err := service(env).Confirm(ctx, request)
				if err != nil {
					return err
				}
				if r.GetOk() {
					log.Say(style.Success, kit.T("The command may go ahead."))
				} else {
					log.Say(style.Warning, kit.T("The command may not go ahead."))
				}
				if r.GetNote() != "" {
					log.Line(r.GetNote())
				}
				return nil
			}})
			return nil
		},
	})
}

// askObserve informs the hooks that listen for commands about a command that ran outside the server.
func askObserve(env *kit.Env, s kit.Session) {
	env.Ask(kit.T("Tell the hooks about a command"), kit.FormProps{
		Message: &agentv1.ObserveRequest{SessionId: s.ID, Profile: s.Profile}, Only: []string{"command", "alias", "args"}, Yes: kit.T("Tell the hooks"),
		Labels: map[string]string{"command": kit.T("Command"), "alias": kit.T("Name as typed"), "args": kit.T("Arguments")},
		Hints: map[string]string{
			"command": kit.T("The name of the slash command without its slash, such as \"new\"."),
			"alias":   kit.T("The alias that was typed for the command, such as \"reset\". If you leave it empty, the command's name is used."),
			"args":    kit.T("The text typed after the name."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*agentv1.ObserveRequest)
			request.Command = strings.TrimPrefix(strings.TrimSpace(request.GetCommand()), "/")
			request.Alias = kit.Or(strings.TrimPrefix(strings.TrimSpace(request.GetAlias()), "/"), request.GetCommand())
			if _, err := service(env).Observe(ctx, request); err != nil {
				return err
			}
			env.Notify(style.Success, kit.T("Hooks informed"), kit.T("Hooks that listen for commands run in the background."))
			return nil
		},
	})
}
