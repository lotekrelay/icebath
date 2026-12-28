package hooks

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// askTest asks for a sample event's details, runs the event's hooks on the sample and shows the results. If command is set, only the
// hook with that command runs. The matcher is that hook's tool pattern, which limits the tools offered for the sample.
func askTest(ctx context.Context, d desk, point *hooksv1.Point, command, matcher string) error {
	fields := []string{"payload"}
	var tools []kit.Choice
	if point.GetTool() {
		fields = []string{"tool", "payload"}
		answer, err := d.hooks().Match(ctx, &hooksv1.MatchRequest{Profile: d.profile, Event: point.GetName(), Matcher: matcher})
		if err != nil {
			return err
		}
		for _, t := range answer.GetTools() {
			if t.GetNamed() || t.GetCovered() {
				tools = append(tools, kit.Choice{Value: t.GetName(), Label: t.GetTitle(), Group: t.GetGroup()})
			}
		}
	}
	title := kit.T("Test on \"%s\"", point.GetTitle())
	d.env.Ask(title, kit.FormProps{
		Message: &hooksv1.TestRequest{Profile: d.profile, Event: point.GetName(), Command: command},
		Only:    fields, Lines: []string{"payload"}, Choices: map[string][]kit.Choice{"tool": tools}, Yes: kit.T("Run the test"),
		Labels: map[string]string{"tool": kit.T("Tool"), "payload": kit.T("Change the sample")},
		Hints: map[string]string{
			"tool":    kit.T("The tool in the sample call. If you leave it empty, icebath picks a tool that the hook matches."),
			"payload": kit.T("A JSON object. Its fields replace the sample's fields. You can leave it empty."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.hooks().Test(ctx, m.(*hooksv1.TestRequest))
			if err == nil {
				d.env.Show(title, testedView(answer))
			}
			return err
		},
	})
	return nil
}

// testedView shows what the hooks did in a test.
func testedView(r *hooksv1.TestResponse) element.Node {
	if len(r.GetRuns()) == 0 {
		return kit.Quiet(kit.T("There is no hook on this event."))
	}
	all := make([]element.Node, len(r.GetRuns()))
	for i, t := range r.GetRuns() {
		var skipped element.Node
		if t.GetSkipped() != "" {
			skipped = kit.Toned(kit.T("It did not run. %s", t.GetSkipped()), style.Warning)
		}
		all[i] = component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Section(t.GetCommand(),
			kit.Facts(kit.Fact{Label: kit.T("Sample tool"), Value: t.GetTool()}), skipped), runView(t.GetRun()))
	}
	return component.Col(component.Props{Gap: 1}, all...)
}

// runOutcome returns how a command run ended and the tone for it.
func runOutcome(r *hooksv1.Run) (string, style.Tone) {
	switch {
	case r.GetError() != "":
		return kit.T("It could not start. %s", r.GetError()), style.Danger
	case r.GetTimedOut():
		return kit.T("It took too long and was stopped."), style.Danger
	case r.GetExited() && r.GetExitCode() == 0:
		return kit.T("It succeeded."), style.Success
	case r.GetExited():
		return kit.T("It failed with exit code %d.", r.GetExitCode()), style.Danger
	}
	return kit.T("It was stopped from outside."), style.Danger
}

// runView shows how a command run ended and what it printed. It returns nil when there was no run.
func runView(r *hooksv1.Run) element.Node {
	if r == nil {
		return nil
	}
	said, tone := runOutcome(r)
	took := ""
	if r.GetTook() != nil {
		took = kit.Span(r.GetTook().AsDuration())
	}
	part := func(title, language, text string) element.Node {
		if text == "" {
			return nil
		}
		return kit.Section(title, code(language, text))
	}
	silent := ""
	if r.GetError() == "" && r.GetStdout() == "" && r.GetStderr() == "" {
		silent = kit.T("It printed nothing.")
	}
	cut := ""
	if r.GetTruncated() {
		cut = kit.T("It printed more than icebath keeps, so the end is missing.")
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
		kit.Facts(kit.Fact{Label: kit.T("Result"), Value: said, Tone: tone}, kit.Fact{Label: kit.T("Took"), Value: took},
			kit.Fact{Label: kit.T("Output"), Value: silent}, kit.Fact{Label: kit.T("Cut off"), Value: cut, Tone: style.Warning}),
		part(kit.T("Answer to icebath"), "json", indented(r.GetDirective())),
		part(kit.T("Output"), "", r.GetStdout()),
		part(kit.T("Errors"), "", r.GetStderr()),
	)
}

// checkTab checks the hooks: whether they can start, are allowed to run, are unchanged and answer correctly.
var checkTab = component.New(func(c *state.Ctx, props listingProps) element.Node {
	checked, setChecked := state.UseState(c, (*hooksv1.CheckResponse)(nil))
	busy, setBusy := state.UseState(c, false)
	event, command := "", ""
	if props.at.Tab == tabCheck {
		event, command = props.at.Name, props.at.Command
	}
	check := func(event, command string) func(context.Context) error {
		return func(ctx context.Context) error {
			setBusy(true)
			defer setBusy(false)
			answer, err := props.hooks().Check(ctx, &hooksv1.CheckRequest{
				Profile: props.profile, Event: event, Command: command, RequestId: uuid.NewString(),
			})
			if err == nil {
				setChecked(answer)
			}
			return err
		}
	}
	none := len(props.listed.GetHooks()) == 0
	var content element.Node
	switch {
	case busy:
		content = kit.Loading(kit.T("Checking the hooks"))
	case none:
		content = kit.Empty(kit.T("There are no shell hooks to check."))
	case checked == nil:
		content = kit.Empty(kit.T("The check runs each allowed hook once on a sample event, and shows what is wrong with the others."))
	default:
		content = component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
			checksView(props.listed, checked.GetChecks()))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Check this hook"), Key: "o", Primary: true, Hidden: event == "" || command == "", Disabled: busy, Run: check(event, command)},
		{Label: kit.T("Check every hook"), Key: "c", Primary: event == "" || command == "", Disabled: busy || none, Run: check("", "")},
	}}, content)
})

// checksView shows the check results for each hook.
func checksView(r *hooksv1.ListResponse, checks []*hooksv1.Checked) element.Node {
	all := make([]element.Node, len(checks))
	for i, c := range checks {
		badge, tone := kit.T("No problems"), style.Success
		if n := c.GetProblems(); n > 0 {
			badge, tone = kit.N(n, "%d problem", "%d problems", n), style.Danger
		} else if c.GetRun() != nil {
			// A hook may answer with an exit code, so the server does not count it as a problem, but it is worth a look.
			if _, ended := runOutcome(c.GetRun()); ended != style.Success {
				badge, tone = kit.T("Its run failed"), style.Warning
			}
		}
		all[i] = component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
			component.Row(component.Props{Gap: 1}, kit.Strong(pointOf(r, c.GetEvent()).GetTitle()), kit.Badge(badge, tone)),
			code("bash", c.GetCommand()),
			kit.Facts(checkFacts(c)...),
			runView(c.GetRun()))
	}
	return component.Col(component.Props{Gap: 1}, all...)
}

// checkFacts lists what a check found out about a hook, apart from its run.
func checkFacts(c *hooksv1.Checked) []kit.Fact {
	start, startTone := kit.T("It can start."), style.Success
	if !c.GetRunnable() {
		start, startTone = kit.Or(c.GetUnrunnable(), kit.T("It cannot start.")), style.Danger
	}
	allowed, allowedTone := kit.T("It waits until you allow it."), style.Danger
	switch {
	case c.GetAllowed() && c.GetApprovedAt() != nil:
		allowed, allowedTone = kit.T("You allowed it on %s.", when(c.GetApprovedAt())), style.Success
	case c.GetAllowed() && c.GetListed():
		allowed, allowedTone = kit.T("You allowed it."), style.Success
	case c.GetAllowed():
		allowed, allowedTone = kit.T("It can run because of automatic approval, or until the server restarts."), style.Warning
	}
	script, scriptTone := "", style.Success
	switch {
	case c.GetChanged():
		script, scriptTone = kit.T("It has changed since you allowed it. The allowed version is from %s and the current version is from %s.",
			when(c.GetChangedWas()), when(c.GetChangedNow())), style.Danger
	case c.GetCompared():
		script = kit.T("It has not changed since you allowed it.")
	}
	output, outputTone := "", style.Success
	switch c.GetOutput() {
	case "json":
		output = kit.T("It answers with JSON, as expected.")
	case "empty":
		output = kit.T("It does not answer anything, so everything continues.")
	case "invalid":
		output, outputTone = kit.T("Its answer is not JSON, so icebath cannot read it."), style.Danger
	}
	return []kit.Fact{
		{Label: kit.T("Start"), Value: start, Tone: startTone},
		{Label: kit.T("Approval"), Value: allowed, Tone: allowedTone},
		{Label: kit.T("Script"), Value: script, Tone: scriptTone},
		{Label: kit.T("Answer"), Value: output, Tone: outputTone},
		{Label: kit.T("Time limit"), Value: seconds(c.GetTimeout())},
	}
}
