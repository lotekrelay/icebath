package mcp

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Refusal reasons that the view handles when the server refuses a request about a prompt.
const (
	unknownOperation = "unknown_operation"
	invalidParams    = "invalid_params"
	linkStillValid   = "link_still_valid"
)

// reasonOf returns the server's reason for refusing a request about a prompt. It returns an empty string for any other error.
func reasonOf(err error) string {
	if refusal, ok := icebath.RefusalOf(err); ok {
		return refusal.MCP.GetReason()
	}
	return ""
}

// snapshot reads a prompt's current state.
func (d desk) snapshot(ctx context.Context, op *mcpv1.Operation) (*mcpv1.Operation, error) {
	return d.api().Snapshot(ctx, &mcpv1.SnapshotRequest{Id: op.GetId(), Session: op.GetSession()})
}

// respond answers a prompt.
func (d desk) respond(ctx context.Context, op *mcpv1.Operation, request *mcpv1.RespondRequest) error {
	request.Id, request.Session, request.RequestId = op.GetId(), op.GetSession(), uuid.NewString()
	answer, err := d.api().Respond(ctx, request)
	if err == nil && answer.GetSettled() {
		d.env.Done(kit.T("The agent continues"))
	}
	return err
}

// approve approves some of a prompt's rows. If a row needs values, it asks for them first.
func (d desk) approve(ctx context.Context, op *mcpv1.Operation, targets ...*mcpv1.Target) error {
	answers := make([]*mcpv1.TargetAnswer, 0, len(targets))
	for _, t := range targets {
		answer := &mcpv1.TargetAnswer{Name: t.GetName(), Status: "approved"}
		if len(t.GetRequired()) > 0 {
			about := kit.T("%s needs these values before it can connect.", t.GetName())
			values, ok := waitValues(ctx, d.env, kit.T("Values for %s", t.GetName()), about, kit.T("Approve"), t.GetRequired())
			if !ok {
				continue
			}
			answer.Env = values
		}
		answers = append(answers, answer)
	}
	if len(answers) == 0 {
		return nil
	}
	return d.respond(ctx, op, &mcpv1.RespondRequest{Answers: answers})
}

// skip skips a row in a prompt and sends the user's reason with it.
func (d desk) skip(ctx context.Context, op *mcpv1.Operation, name, why string) error {
	return d.respond(ctx, op, &mcpv1.RespondRequest{Answers: []*mcpv1.TargetAnswer{{Name: name, Status: "skipped", Detail: why}}})
}

// retry runs failed rows again. A request to the server can only contain rows with the same kind.
func (d desk) retry(ctx context.Context, op *mcpv1.Operation, targets []*mcpv1.Target) error {
	kinds := map[string][]string{}
	var order []string
	for _, t := range targets {
		if kinds[t.GetKind()] == nil {
			order = append(order, t.GetKind())
		}
		kinds[t.GetKind()] = append(kinds[t.GetKind()], t.GetName())
	}
	for _, kind := range order {
		if err := d.rerun(ctx, op, kinds[kind]); err != nil {
			return err
		}
	}
	return nil
}

// rerun runs rows with the same kind again and handles the server's refusal reasons.
func (d desk) rerun(ctx context.Context, op *mcpv1.Operation, names []string) error {
	_, err := d.api().Retry(ctx, &mcpv1.RetryRequest{Id: op.GetId(), Session: op.GetSession(), Names: names, RequestId: uuid.NewString()})
	switch reasonOf(err) {
	case invalidParams:
		// The rows' kinds have changed since they were listed, so each row is retried separately.
		if len(names) > 1 {
			for _, name := range names {
				if err := d.rerun(ctx, op, []string{name}); err != nil {
					return err
				}
			}
			return nil
		}
	case linkStillValid:
		// The row has not failed. It is waiting for the user to open its existing link.
		now, readErr := d.snapshot(ctx, op)
		if readErr != nil {
			return readErr
		}
		for _, t := range now.GetTargets() {
			if t.GetConnectUrl() != "" && slices.Contains(names, t.GetName()) {
				d.env.Notify(style.Warning, kit.T("The link for %s still works", t.GetName()), kit.T("It was opened again."))
				d.env.OpenLink(t.GetConnectUrl())
				return nil
			}
		}
	}
	// The server's message explains the other cases: an ended prompt, a row that is gone or cannot run again, or a session without
	// connections.
	return err
}

// promptProps are the props of promptView.
type promptProps struct {
	desk desk
	op   *mcpv1.Operation
}

// promptView shows an open prompt with all of its rows and lets the user answer it.
var promptView = component.New(func(c *state.Ctx, props promptProps) element.Node {
	d, op := props.desk, props.op
	// A manually read snapshot is used until the stream has a newer state.
	read, setRead := state.UseState(c, (*mcpv1.Operation)(nil))
	if read.GetId() == op.GetId() && read.GetSeq() > op.GetSeq() {
		op = read
	}
	row, choose := state.UseState(c, "")
	var pending, failed []*mcpv1.Target
	for _, t := range op.GetTargets() {
		switch {
		case t.GetState() == "pending" && t.GetAction() != "authorize":
			pending = append(pending, t)
		case t.GetState() == "failed":
			failed = append(failed, t)
		}
	}
	offers := op.GetDisplay() != nil
	actions := []kit.Action{
		{Label: kit.T("Approve all"), Key: "y", Primary: true, Tone: style.Primary, Hidden: len(pending) < 2,
			Run: func(ctx context.Context) error { return d.approve(ctx, op, pending...) }},
		{Label: kit.T("Try all again"), Key: "x", Hidden: len(failed) < 2,
			Run: func(ctx context.Context) error { return d.retry(ctx, op, failed) }},
		{Label: kit.T("Answer in words"), Key: "w", Hidden: !offers, Primary: true, Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Answer the agent"), Label: kit.T("Your answer"), Lines: true, Yes: kit.T("Send"),
				Hint: kit.T("The agent reads your answer instead of a choice and continues."),
				Submit: func(ctx context.Context, said string) error {
					return d.respond(ctx, op, &mcpv1.RespondRequest{Said: said})
				},
			})
		}},
		{Label: kit.T("Continue with the current connections"), Key: "g", Run: func(ctx context.Context) error {
			return d.respond(ctx, op, &mcpv1.RespondRequest{Settle: true})
		}},
		{Label: kit.T("Check again"), Key: "c", Run: func(ctx context.Context) error {
			if _, err := d.api().Wake(ctx, &mcpv1.WakeRequest{Id: op.GetId(), Session: op.GetSession()}); err != nil {
				return err
			}
			now, err := d.snapshot(ctx, op)
			if err == nil {
				setRead(now)
			}
			return err
		}},
		{Label: kit.T("Open the session"), Key: "l", Hidden: op.GetSession() == "" || op.GetSession() == d.env.Session().ID,
			Do: func() { d.env.OpenSession(op.GetSession(), "") }},
	}
	when := ""
	if op.GetDeadline() != nil {
		when = kit.T("The agent continues with the current connections at %s.", kit.Short(timeOf(op.GetDeadline())))
	}
	header := component.Col(component.Props{FlexShrink: style.Off}, kit.Strong(askWords(op)), kit.Quiet(when))
	if offers {
		return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This prompt"), Actions: actions}, header,
			suggestions(suggestionsProps{desk: d, names: op.GetDisplay().GetSuggested()}))
	}
	targets := op.GetTargets()
	var current *mcpv1.Target
	for i, t := range targets {
		if i == 0 || t.GetName() == row {
			current = t
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This prompt"), Actions: actions}, header,
		kit.Table(kit.TableProps[*mcpv1.Target]{
			Label: kit.T("What to connect"), Items: targets, Key: (*mcpv1.Target).GetName, Rows: 5, NoSort: true,
			Selected: state.Bind(row, choose),
			Columns: []kit.Column[*mcpv1.Target]{
				{Title: kit.T("Name"), Width: style.Fr(2), Text: (*mcpv1.Target).GetName},
				{Title: kit.T("Kind"), Width: 7, Text: kindWords},
				{Title: kit.T("State"), Width: 22, Text: rowState, Tone: rowTone},
				{Title: kit.T("Details"), Width: style.Fr(4), Text: (*mcpv1.Target).GetDetail, Quiet: true},
			},
			Actions: func(t *mcpv1.Target) []kit.Action { return d.rowActions(op, t) },
		}),
		rowDetail(current))
})

// rowActions returns the actions for a row in its current state, starting with the most likely action.
func (d desk) rowActions(op *mcpv1.Operation, t *mcpv1.Target) []kit.Action {
	name := t.GetName()
	waits := t.GetState() == "pending" && t.GetAction() != "authorize"
	link := t.GetConnectUrl() != ""
	return []kit.Action{
		{Label: kit.T("Approve"), Key: "a", Primary: true, Tone: style.Primary, Hidden: !waits,
			Run: func(ctx context.Context) error { return d.approve(ctx, op, t) }},
		{Label: kit.T("Open the link"), Key: "o", Primary: true, Tone: style.Primary, Hidden: !link, Do: func() { d.env.OpenLink(t.GetConnectUrl()) }},
		{Label: kit.T("Copy the link"), Hidden: !link, Do: func() { d.env.Copy(t.GetConnectUrl()) }},
		{Label: kit.T("Paste the address"), Key: "p", Hidden: t.GetSignin() == "", Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Finish the sign-in to %s", name), Label: kit.T("Address"), Yes: kit.T("Send"),
				Hint: kit.T("Paste the address your browser ended up at after you signed in, even if the page did not load."),
				Submit: func(ctx context.Context, pasted string) error {
					_, err := d.signIns().Answer(ctx, &signinv1.AnswerRequest{
						Id: t.GetSignin(), Pasted: strings.TrimSpace(pasted), RequestId: uuid.NewString(),
					})
					if err == nil {
						d.env.Done(kit.T("The address was accepted"))
					}
					return err
				},
			})
		}},
		{Label: kit.T("End the sign-in"), Key: "e", Tone: style.Danger, Hidden: t.GetSignin() == "",
			Confirm: kit.T("End the sign-in to %s? Its link stops working. You can try again afterwards.", name),
			Run: func(ctx context.Context) error {
				_, err := d.signIns().Cancel(ctx, &signinv1.CancelRequest{Id: t.GetSignin()})
				return err
			}},
		{Label: kit.T("Try again"), Key: "t", Primary: true, Hidden: t.GetState() != "failed",
			Run: func(ctx context.Context) error { return d.retry(ctx, op, []*mcpv1.Target{t}) }},
		{Label: kit.T("Try other values"), Key: "v", Hidden: t.GetState() != "failed" || len(t.GetRequired()) == 0,
			Run: func(ctx context.Context) error { return d.approve(ctx, op, t) }},
		{Label: kit.T("Skip"), Key: "s", Hidden: t.GetResolved(), Run: func(ctx context.Context) error { return d.skip(ctx, op, name, "") }},
		{Label: kit.T("Skip with a reason"), Key: "n", Hidden: t.GetResolved(), Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Skip %s", name), Label: kit.T("Reason"), Yes: kit.T("Skip"),
				Submit: func(ctx context.Context, why string) error { return d.skip(ctx, op, name, why) },
			})
		}},
	}
}

// rowDetail shows everything about a row: the program it runs or the address it contacts, its instructions, and the values it needs.
func rowDetail(t *mcpv1.Target) element.Node {
	if t == nil {
		return nil
	}
	var needs, todo element.Node
	if len(t.GetRequired()) > 0 {
		needs = kit.Section(kit.T("Values it needs"), kit.Facts(specFacts(&mcpv1.Entry{Requires: t.GetRequired(), Missing: needed(t.GetRequired())})...))
	}
	if t.GetInstructions() != "" {
		todo = kit.Section(kit.T("What to do"), component.Markdown(component.MarkdownProps{Content: t.GetInstructions()}))
	}
	launch := t.GetLaunch()
	runs := kit.T("Contacts")
	if launch.GetKind() == "stdio" {
		runs = kit.T("Runs on the server's computer")
	}
	return scroll(
		kit.Facts(
			kit.Fact{Label: runs, Value: launch.GetTarget()},
			kit.Fact{Label: kit.T("In the folder"), Value: launch.GetCwd()},
			kit.Fact{Label: kit.T("Variables"), Value: strings.Join(launch.GetEnv(), ", ")},
			kit.Fact{Label: kit.T("Details"), Value: t.GetDetail(), Tone: rowTone(t)},
			kit.Fact{Label: kit.T("Link"), Node: linkText(t.GetConnectUrl())},
			kit.Fact{Label: kit.T("Tools"), Value: strings.Join(t.GetTools(), ", ")},
			kit.Fact{Label: kit.T("Tools unavailable"), Value: t.GetDiscoveryError(), Tone: style.Danger},
		),
		needs, todo)
}

// needed returns only the required values.
func needed(specs []*mcpv1.EnvSpec) []*mcpv1.EnvSpec {
	var all []*mcpv1.EnvSpec
	for _, spec := range specs {
		if spec.GetRequired() {
			all = append(all, spec)
		}
	}
	return all
}

// linkText shows an address as a link. It returns nil if the address is empty.
func linkText(url string) element.Node {
	if url == "" {
		return nil
	}
	return component.Text(url, style.Style{
		Ink: style.Ink{Link: url, Underline: style.UnderlineSingle}, TextWrap: style.WrapChar, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero,
	})
}

// suggestionsProps are the props of suggestions.
type suggestionsProps struct {
	desk  desk
	names []string // Servers that the agent suggests
}

// suggestion is a server that the agent suggests, with its details from the profile and the catalog.
type suggestion struct {
	name   string
	server *mcpv1.Server // The server in the profile, or nil
	entry  *mcpv1.Entry  // The entry in the catalog, or nil
}

// suggestions shows the servers that a prompt offers and connects them. The prompt ends when the user lets the agent continue.
var suggestions = component.New(func(c *state.Ctx, props suggestionsProps) element.Node {
	d := props.desk
	listed, catalog := useServers(c, d), useCatalog(c, d)
	items := make([]suggestion, len(props.names))
	for i, name := range props.names {
		items[i] = suggestion{name: name, server: serverOf(listed.Value, name), entry: entryOf(catalog.Value, name)}
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		component.Text(kit.T("The agent offers to connect servers. Add the ones you want, then let the agent continue.")),
		kit.Table(kit.TableProps[suggestion]{
			Label: kit.T("Suggested servers"), Items: items, Key: func(s suggestion) string { return s.name }, NoSort: true,
			Empty: kit.T("The agent did not suggest a specific server. The catalog has servers that are quick to set up."),
			Columns: []kit.Column[suggestion]{
				{Title: kit.T("Server"), Width: style.Fr(2), Text: func(s suggestion) string { return s.name }},
				{Title: kit.T("State"), Width: 16, Text: func(s suggestion) string {
					if s.server != nil {
						return s.server.GetShown()
					}
					return kit.T("Not added")
				}, Tone: func(s suggestion) style.Tone { return standing(s.server) }},
				{Title: kit.T("Description"), Width: style.Fr(4), Text: func(s suggestion) string { return s.entry.GetDescription() }, Quiet: true},
			},
			Actions: func(s suggestion) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Install"), Key: "i", Primary: true, Hidden: s.server != nil || s.entry == nil,
						Do: func() { d.install(s.entry, &mcpv1.AddRequest{}) }},
					{Label: kit.T("Turn on"), Key: "o", Primary: true, Hidden: s.server == nil || s.server.GetEnabled(), Run: d.enabling(s.name, true)},
					{Label: kit.T("Sign in"), Key: "s", Primary: true, Hidden: !s.server.GetOauth() || s.server.GetSignedIn() && !s.server.GetNeedsAuth(),
						Do: func() { d.signIn(s.name, "") }},
				}
			},
		}),
		kit.Buttons(kit.Action{Label: kit.T("Open the catalog"), Do: func() { d.env.Open("mcp", "catalog") }},
			kit.Action{Label: kit.T("Add another server"), Do: func() { openAdd(d) }}),
	)
})
