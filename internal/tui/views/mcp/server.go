package mcp

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/protobuf/proto"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// serverPageProps are the props of serverPage.
type serverPageProps struct {
	desk desk
	name string
}

// serverPage is a server's own page. It updates when the server's state changes.
var serverPage = component.New(func(c *state.Ctx, props serverPageProps) element.Node {
	return kit.Load(useServers(c, props.desk), func(r *mcpv1.ListResponse) element.Node {
		s := serverOf(r, props.name)
		if s == nil {
			return kit.Empty(kit.T("This server was removed."))
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0)})},
			serverView(serverProps{desk: props.desk, server: s, tab: tabOverview, leave: func() { props.desk.env.Back() }}))
	})
})

// serverProps are the props of serverView.
type serverProps struct {
	desk   desk
	server *mcpv1.Server
	tab    string // Tab to open first
	leave  func() // Called after the server is removed
}

// serverView shows a server: its status and setup, its tools, and its settings.
var serverView = component.New(func(c *state.Ctx, props serverProps) element.Node {
	s := props.server
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
			kit.Strong(s.GetName()), kit.Badge(s.GetShown(), standing(s)), kit.Quiet(transportWords(s.GetTransport()))),
		kit.Tabs(props.tab,
			kit.Tab{ID: tabOverview, Label: kit.T("Overview"), Content: overview(props)},
			kit.Tab{ID: tabTools, Label: kit.T("Tools"), Badge: count(int(s.GetTools())), Content: toolsTab(props)},
			kit.Tab{ID: tabSettings, Label: kit.T("Settings"), Content: settingsTab(props)},
		),
	)
})

// overview shows a server's status and offers every action for it.
var overview = component.New(func(c *state.Ctx, props serverProps) element.Node {
	d := props.desk
	// The answer for a single server masks any credentials in its address or its command. It is loaded again when anything about the
	// server changes.
	got := asked(c, kit.UseQuery(c, func(ctx context.Context) (*mcpv1.GetResponse, error) {
		return d.api().Get(ctx, &mcpv1.GetRequest{Profile: d.profile, Name: props.server.GetName()})
	}, d.profile), kit.JSON(props.server))
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This server"), Actions: d.serverActions(props.server, true, props.leave)},
		kit.Load(got, func(r *mcpv1.GetResponse) element.Node {
			s := r.GetServer()
			var problem, missing element.Node
			if s.GetError() != "" {
				problem = kit.Banner(style.Danger, s.GetError())
			}
			if len(s.GetMissing()) > 0 {
				missing = component.Col(component.Props{FlexShrink: style.Off},
					kit.Banner(style.Warning, kit.T("These values are not set: %s.", strings.Join(s.GetMissing(), ", "))),
					component.Row(component.Props{Gap: 1, FlexWrap: style.On}, valueButtons(d, s.GetMissing())...))
			}
			return scroll(problem, missing, kit.Facts(serverFacts(s)...))
		}))
})

// valueButtons returns a button for each value in a list. The button asks for that value.
func valueButtons(d desk, names []string) []element.Node {
	all := make([]element.Node, len(names))
	for i, name := range names {
		all[i] = button(kit.T("Set %s", name), style.ToneAuto, func() { d.setValue(name) })
	}
	return all
}

// serverFacts describes a server's connection, its needs and its activity.
func serverFacts(s *mcpv1.Server) []kit.Fact {
	signs, tone := "", style.Neutral
	switch {
	case s.GetNeedsAuth() && s.GetSignedIn():
		signs, tone = kit.T("With OAuth. The saved sign-in was rejected, so sign in again."), style.Danger
	case s.GetOauth() && s.GetSignedIn():
		signs, tone = kit.T("With OAuth. You are signed in."), style.Success
	case s.GetOauth():
		signs, tone = kit.T("With OAuth. You are not signed in."), style.Warning
	case s.GetAuth() == "header":
		signs = kit.T("With a token in a header")
	}
	facts := []kit.Fact{
		{Label: kit.T("State"), Value: s.GetShown(), Tone: standing(s)},
		{Label: kit.T("Address"), Value: s.GetUrl()},
	}
	if s.GetCommand() != "" {
		facts = append(facts, kit.Fact{Label: kit.T("Command"), Value: commandLine(s.GetCommand(), s.GetArgs())})
	}
	return append(facts,
		kit.Fact{Label: kit.T("Sign-in"), Value: signs, Tone: tone},
		kit.Fact{Label: kit.T("The agent may use"), Value: filterWords(s)},
		kit.Fact{Label: kit.T("Tools for the agent"), Value: kit.Number(s.GetTools())},
		kit.Fact{Label: kit.T("Variables"), Value: strings.Join(s.GetEnv(), ", ")},
		kit.Fact{Label: kit.T("Values it uses"), Value: strings.Join(s.GetValues(), ", ")},
		kit.Fact{Label: kit.T("Comes with"), Value: s.GetExtension()},
		kit.Fact{Label: kit.T("Model requests"), Value: tally(s.GetSampling()), Hint: kit.T("Requests from the server to the model.")},
		kit.Fact{Label: kit.T("Questions to you"), Value: tally(s.GetElicitation()), Hint: kit.T("Questions from the server to you.")},
	)
}

// settingsTab shows a server's saved settings.
var settingsTab = component.New(func(c *state.Ctx, props serverProps) element.Node {
	d, s := props.desk, props.server
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This server"), Actions: []kit.Action{
		{Label: kit.T("Edit the settings"), Key: "e", Primary: true, Do: func() { openEditor(d, s.GetName(), s.GetSettings()) }},
		{Label: kit.T("All MCP settings"), Do: func() { d.env.Open(kit.SettingsView, "tools.mcp") }},
	}}, scroll(kit.Quiet(kit.T("Secrets are masked. ${NAME} refers to a value saved under \"Values\".")), code(s.GetSettings())))
})

// test connects to a server once and shows what it offers.
func (d desk) test(name string) {
	d.env.Task(kit.Task{Title: kit.T("Test %s", name), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("Connecting to %s", name), 0, 0)
		answer, err := d.api().Get(ctx, &mcpv1.GetRequest{Profile: d.profile, Name: name, Probe: true})
		if err != nil {
			return err
		}
		return tellProbe(log, answer.GetProbe())
	}})
}

// testWith connects to a server once with other values or another time limit.
func (d desk) testWith(name string) {
	d.env.Ask(kit.T("Test %s", name), kit.FormProps{
		Message: &mcpv1.ProbeRequest{Profile: d.profile, Name: name}, Only: []string{"values", "connect_timeout", "live"},
		Yes: kit.T("Test"), Tone: style.Primary,
		Labels: map[string]string{"values": kit.T("Values"), "connect_timeout": kit.T("Time limit in seconds"), "live": kit.T("Use the running connection")},
		Hints: map[string]string{
			"values":          kit.T("Only for this test. They replace the saved values and are not saved."),
			"connect_timeout": kit.T("0 means the limit from the server's settings."),
			"live":            kit.T("If the server is connected, its tools are read without a second connection."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			d.probe(kit.T("Test %s", name), m.(*mcpv1.ProbeRequest))
			return nil
		},
	})
}

// probe runs a test as a task.
func (d desk) probe(title string, request *mcpv1.ProbeRequest) {
	d.env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("Connecting to %s", request.GetName()), 0, 0)
		answer, err := d.api().Probe(ctx, request)
		if err != nil {
			return err
		}
		return tellProbe(log, answer)
	}})
}

// tellProbe logs the result of a test connection. If the connection failed, it returns the reason as an error.
func tellProbe(log *kit.Log, r *mcpv1.ProbeResponse) error {
	if !r.GetOk() {
		if r.GetInitialized() {
			log.Line(kit.T("The server answered, but then something went wrong."))
		}
		if r.GetNextStep() != "" {
			log.Say(style.Warning, r.GetNextStep())
		}
		return errors.New(kit.Or(r.GetError(), kit.T("Could not connect to the server.")))
	}
	if r.GetLive() {
		log.Say(style.Success, kit.T("The server is already connected."))
	} else {
		log.Say(style.Success, kit.T("Connected."))
	}
	on := 0
	for _, t := range r.GetTools() {
		if t.GetEnabled() {
			on++
		}
	}
	log.Line(kit.T("Tools: %d. The agent may use %d of them.", len(r.GetTools()), on))
	for _, t := range r.GetTools() {
		line := "  " + t.GetName()
		if about := strings.Join(strings.Fields(t.GetDescription()), " "); about != "" {
			line += ": " + about
		}
		if t.GetEnabled() {
			log.Line(line)
		} else {
			log.Quiet(line + " (" + kit.T("off") + ")")
		}
	}
	if r.Prompts != nil {
		log.Line(kit.T("Prompts: %d", r.GetPrompts()))
	}
	if r.Resources != nil {
		log.Line(kit.T("Resources: %d", r.GetResources()))
	}
	return nil
}
