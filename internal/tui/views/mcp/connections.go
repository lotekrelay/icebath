package mcp

import (
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// endedMost is how many ended prompts the view keeps.
const endedMost = 20

// Tabs in the connections view.
const (
	tabOpen  = "open"
	tabEnded = "ended"
)

// prompts are the profile's connection prompts: the open prompts, and the prompts that ended while the view was open.
type prompts struct {
	following bool // The prompts are being followed, even if there are none
	open      []*mcpv1.Operation
	ended     []*mcpv1.Operation // Latest first
}

// useConnections follows the connection prompts in all of the profile's sessions. Following them also makes the server start connecting
// the profile's servers.
//
// The chat's session is also followed by its ID. The agent opens a prompt only in a session that is followed by ID. In any other session
// it gives links in its reply.
func useConnections(c *state.Ctx, session string) kit.Query[prompts] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(prompts)) error {
		emit(prompts{following: true})
		if session != "" {
			env.Client.FollowConnections(ctx, &mcpv1.WatchRequest{Session: session}, nil, icebath.FollowOptions{})
		}
		var ended []*mcpv1.Operation
		var follower *icebath.ConnectionsFollower
		ready := make(chan struct{})
		follower = env.Client.FollowConnections(ctx, &mcpv1.WatchRequest{}, func(op *mcpv1.Operation, over bool) {
			<-ready
			if over {
				ended = append([]*mcpv1.Operation{op}, ended...)
				ended = ended[:min(len(ended), endedMost)]
			}
			emit(prompts{following: true, open: follower.Open(), ended: slices.Clone(ended)})
		}, icebath.FollowOptions{})
		close(ready)
		if err := follower.Wait(); ctx.Err() == nil {
			return err
		}
		return nil
	}, session)
}

// connectionsView shows the connections that the agent asks the user to make. The argument is "all" for every session or a prompt's ID.
// An empty argument means the chat's session.
var connectionsView = component.New(func(c *state.Ctx, arg string) element.Node {
	d := desk{env: kit.Use(c)}
	arg = strings.TrimSpace(arg)
	session := kit.UseSession(c)
	every, setEvery := state.UseState(c, arg != "")
	selected, choose := state.UseState(c, arg)
	followed := useConnections(c, session.ID)
	all := every || session.ID == ""

	scope := kit.Action{Label: kit.T("Show all sessions"), Key: "m", Hidden: session.ID == "", Do: func() { setEvery(!every) }}
	if all {
		scope.Label = kit.T("Show only this chat")
	}
	about := kit.T("Everything the agent asks you to connect in this chat. The agent waits for your answer and continues on its own after a while.")
	switch {
	case session.ID == "":
		about = kit.T("The chat has no session yet, so this shows everything the agent asks you to connect in any session.")
	case all:
		about = kit.T("Everything the agent asks you to connect in this profile's sessions.")
	}
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{scope}},
		kit.Load(followed, func(p prompts) element.Node {
			open, ended, others := p.open, p.ended, 0
			if !all {
				open, others = mine(p.open, session.ID)
				ended, _ = mine(p.ended, session.ID)
			}
			return kit.Tabs(tabOpen,
				kit.Tab{ID: tabOpen, Label: kit.T("Waiting for you"), Badge: count(len(open)), Content: openPrompts(openProps{
					desk: d, open: open, ended: ended, others: others, selected: state.Bind(selected, choose),
				})},
				kit.Tab{ID: tabEnded, Label: kit.T("Ended"), Badge: count(len(ended)), Content: endedPrompts(openProps{desk: d, ended: ended})},
			)
		}))
})

// mine returns a session's prompts and the number of other prompts.
func mine(all []*mcpv1.Operation, session string) (own []*mcpv1.Operation, others int) {
	for _, op := range all {
		if op.GetSession() == session {
			own = append(own, op)
		} else {
			others++
		}
	}
	return own, others
}

// openProps are the props of openPrompts and endedPrompts.
type openProps struct {
	desk     desk
	open     []*mcpv1.Operation
	ended    []*mcpv1.Operation
	others   int // Number of prompts waiting in other sessions
	selected state.Binding[string]
}

// openPrompts shows the waiting prompts: a list if there are several, and the selected prompt in full.
var openPrompts = component.New(func(_ *state.Ctx, props openProps) element.Node {
	var others, last, list, shown element.Node
	if props.others > 0 {
		others = kit.Banner(style.Warning, kit.N(props.others, "Another session has %d prompt waiting for you. Use \"Show all sessions\" to see it.",
			"Other sessions have %d prompts waiting for you. Use \"Show all sessions\" to see them.", props.others))
	}
	if len(props.open) == 0 {
		if len(props.ended) > 0 {
			op := props.ended[0]
			last = kit.Quiet(kit.T("The last prompt has ended: %s", endWords(op)))
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, others,
			kit.Empty(kit.T("Nothing is waiting for you. When the agent wants to connect a server, a plugin or a skill, its request appears here.")), last)
	}
	current := props.open[0]
	for _, op := range props.open {
		if op.GetId() == props.selected.Get() {
			current = op
		}
	}
	if len(props.open) > 1 {
		list = kit.Table(kit.TableProps[*mcpv1.Operation]{
			Label: kit.T("Prompts"), Items: props.open, Key: (*mcpv1.Operation).GetId, Rows: 4, NoSort: true, Selected: props.selected,
			Columns: []kit.Column[*mcpv1.Operation]{
				{Title: kit.T("Request"), Width: style.Fr(3), Text: askWords},
				{Title: kit.T("Done"), Width: 7, Text: doneWords},
				{Title: kit.T("Continues at"), Width: 16, Text: func(op *mcpv1.Operation) string { return kit.Short(timeOf(op.GetDeadline())) }},
				{Title: kit.T("Session"), Width: style.Fr(2), Text: (*mcpv1.Operation).GetSession, Quiet: true},
			},
		})
	}
	shown = component.Col(component.Props{Key: current.GetId(), Style: kit.Fill}, promptView(promptProps{desk: props.desk, op: current}))
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, others, list, shown)
})

// endedPrompts lists the prompts that ended while the view was open and shows a prompt's details when it is opened.
var endedPrompts = component.New(func(_ *state.Ctx, props openProps) element.Node {
	d := props.desk
	read := func(held *mcpv1.Operation) {
		d.env.Go(kit.T("Load the prompt"), func(ctx context.Context) error {
			op, err := d.snapshot(ctx, held)
			if reasonOf(err) == unknownOperation {
				// The server forgets a prompt after it ends. The last frame has the same details.
				op, err = held, nil
			}
			if err != nil {
				return err
			}
			d.env.Show(askWords(op), endedDetail(op))
			return nil
		})
	}
	return kit.Table(kit.TableProps[*mcpv1.Operation]{
		Label: kit.T("Ended prompts"), Items: props.ended, Key: (*mcpv1.Operation).GetId, NoSort: true, OnOpen: read,
		Empty: kit.T("No prompt has ended since this view was opened."),
		Columns: []kit.Column[*mcpv1.Operation]{
			{Title: kit.T("Request"), Width: style.Fr(3), Text: askWords},
			{Title: kit.T("How it ended"), Width: style.Fr(3), Text: endWords},
			{Title: kit.T("Ended"), Width: 16, Text: func(op *mcpv1.Operation) string { return kit.Short(timeOf(op.GetSettledAt())) }},
		},
		Actions: func(op *mcpv1.Operation) []kit.Action {
			return []kit.Action{{Label: kit.T("See how it ended"), Key: "v", Do: func() { read(op) }}}
		},
	})
})

// endedDetail shows the outcome for each row in a prompt.
func endedDetail(op *mcpv1.Operation) element.Node {
	facts := []kit.Fact{
		{Label: kit.T("How it ended"), Value: endWords(op)}, {Label: kit.T("When"), Value: longTime(op.GetSettledAt())},
		{Label: kit.T("Session"), Value: op.GetSession()},
	}
	for _, t := range op.GetTargets() {
		said := rowState(t)
		if t.GetDetail() != "" {
			said += ". " + t.GetDetail()
		}
		if len(t.GetTools()) > 0 {
			said += "\n" + kit.T("Tools: %s", strings.Join(t.GetTools(), ", "))
		}
		facts = append(facts, kit.Fact{Label: t.GetName(), Value: said, Tone: rowTone(t)})
	}
	return kit.Facts(facts...)
}

// askWords describes the agent's request in a prompt.
func askWords(op *mcpv1.Operation) string {
	if op.GetDisplay() != nil {
		return kit.T("Choose servers to connect")
	}
	names := make([]string, len(op.GetTargets()))
	for i, t := range op.GetTargets() {
		names[i] = t.GetName()
	}
	all := strings.Join(names, ", ")
	switch op.GetAction() {
	case "install":
		return kit.T("Install %s", all)
	case "enable":
		return kit.T("Turn on %s", all)
	case "authorize":
		return kit.T("Sign in to %s", all)
	}
	return kit.T("Connect %s", all)
}

// doneWords returns how many of a prompt's rows are done.
func doneWords(op *mcpv1.Operation) string {
	if len(op.GetTargets()) == 0 {
		return "-"
	}
	done := 0
	for _, t := range op.GetTargets() {
		if t.GetResolved() {
			done++
		}
	}
	return kit.T("%d of %d", done, len(op.GetTargets()))
}

// endWords describes how a prompt ended.
func endWords(op *mcpv1.Operation) string {
	switch op.GetSettled() {
	case "all_resolved":
		return kit.T("Every row is done.")
	case "continue":
		return kit.T("You let the agent continue.")
	case "deadline":
		return kit.T("The time ran out.")
	case "interrupt":
		return kit.T("The reply was stopped.")
	}
	return kit.T("It ended while the connection was down.")
}

// rowState describes a row's state.
func rowState(t *mcpv1.Target) string {
	switch t.GetState() {
	case "pending":
		return kit.T("Waiting for you")
	case "initiated":
		if t.GetConnectUrl() != "" {
			return kit.T("Waiting for sign-in")
		}
		if t.GetPhase() != "" {
			return kit.Humanize(t.GetPhase())
		}
		return kit.T("Connecting")
	case "connected":
		return kit.T("Connected")
	case "skipped":
		return kit.T("Skipped")
	case "failed":
		return kit.T("Failed")
	case "not_connected":
		return kit.T("Not connected")
	}
	return kit.Humanize(t.GetState())
}

// rowTone returns the tone for a row's state.
func rowTone(t *mcpv1.Target) style.Tone {
	switch t.GetState() {
	case "pending":
		return style.Warning
	case "initiated":
		return style.Primary
	case "connected":
		return style.Success
	case "failed", "not_connected":
		return style.Danger
	}
	return style.Neutral
}

// kindWords returns the kind of thing that a row connects.
func kindWords(t *mcpv1.Target) string {
	switch t.GetKind() {
	case "mcp":
		return kit.T("Server")
	case "plugin":
		return kit.T("Plugin")
	case "skill":
		return kit.T("Skill")
	}
	return t.GetKind()
}
