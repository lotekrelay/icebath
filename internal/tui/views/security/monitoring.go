package security

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	monitoringv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1/monitoringv1connect"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// langfuseExport is the name of the export that sends traces to Langfuse.
const langfuseExport = "langfuse"

// monitoringClient returns a client for the server's monitoring service.
func monitoringClient(env *kit.Env) monitoringv1connect.MonitoringServiceClient {
	return monitoringv1connect.NewMonitoringServiceClient(env.Conn())
}

// useMonitoring follows all exports for the profile.
func useMonitoring(c *state.Ctx) kit.Query[*monitoringv1.OverviewResponse] {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*monitoringv1.OverviewResponse)) *icebath.Follower {
		return env.Client.FollowMonitoring(ctx, &monitoringv1.OverviewRequest{}, each, icebath.FollowOptions{}).Follower
	})
}

// exportOf returns the export with a name, or nil.
func exportOf(r *monitoringv1.OverviewResponse, name string) *monitoringv1.Export {
	for _, e := range r.GetExports() {
		if strings.EqualFold(e.GetName(), name) {
			return e
		}
	}
	return nil
}

// marked returns the tone for one of the server's marks.
func marked(m statusv1.Mark) style.Tone {
	switch m {
	case statusv1.Mark_MARK_GOOD:
		return style.Success
	case statusv1.Mark_MARK_WARN:
		return style.Warning
	case statusv1.Mark_MARK_BAD:
		return style.Danger
	}
	return style.Neutral
}

// monitoringView shows all telemetry. Its argument is [status | measures [<word>] | events | test [<export>] |
// flush [<export>] | token].
var monitoringView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	verb, ref := splitVerb(arg)
	overview := useMonitoring(c)
	start, word, wanted := "exports", "", ""
	switch verb {
	case "measures":
		start, word = "measures", ref
	case "events":
		start = "events"
	case "test", "flush":
		wanted = ref
	case "token":
		wanted = "prometheus"
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Telemetry is data about this server's work for other programs. While every export is off, no data leaves the server."),
		Actions: []kit.Action{
			{Label: kit.T("Test every export"), Key: "t", Confirm: kit.T("Send a test through every export that sends data, including exports that are off?"),
				Run: func(ctx context.Context) error { return testExport(ctx, env, "") }},
			{Label: kit.T("Send queued data"), Key: "f", Run: func(ctx context.Context) error { return flushExport(ctx, env, "") }},
			{Label: kit.T("Show scraper token"), Key: "k", Do: func() { askToken(env) }},
			{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, "monitoring") }},
		},
	},
		kit.Load(overview, func(r *monitoringv1.OverviewResponse) element.Node {
			return kit.Tabs(start,
				kit.Tab{ID: "exports", Label: kit.T("Exports"), Badge: count(len(r.GetExports())),
					Content: exportsTab(exportsProps{exports: r.GetExports(), wanted: wanted})},
				kit.Tab{ID: "measures", Label: kit.T("Measures"), Content: measuresTab(word)},
				kit.Tab{ID: "events", Label: kit.T("Events"), Content: eventsTab()},
				kit.Tab{ID: "server", Label: kit.T("Server identity"), Content: identityTab(r)},
			)
		}),
	)
})

type exportsProps struct {
	exports []*monitoringv1.Export
	wanted  string
}

// exportsTab lists the exports.
var exportsTab = component.New(func(c *state.Ctx, props exportsProps) element.Node {
	env := kit.Use(c)
	return lead(kit.Table(kit.TableProps[*monitoringv1.Export]{
		Label: kit.T("Exports"), Items: props.exports, Key: (*monitoringv1.Export).GetName,
		Selected: startRow(props.exports, (*monitoringv1.Export).GetName, props.wanted),
		Columns: []kit.Column[*monitoringv1.Export]{
			{Title: kit.T("Export"), Width: style.Fr(1), Text: (*monitoringv1.Export).GetTitle},
			{Title: kit.T("State"), Width: style.Fr(2), Text: (*monitoringv1.Export).GetHeadline,
				Tone: func(e *monitoringv1.Export) style.Tone { return marked(e.GetMark()) }},
			{Title: kit.T("Queued"), Width: 10, Align: style.End, Text: func(e *monitoringv1.Export) string {
				if e.GetScrape() != nil {
					return "-"
				}
				return kit.Number(e.GetQueued())
			}},
			{Title: kit.T("Problems"), Width: 12, Align: style.End, Text: func(e *monitoringv1.Export) string {
				return kit.Number(len(e.GetProblems()) + len(e.GetWarnings()))
			}},
		},
		OnOpen:  func(e *monitoringv1.Export) { env.Push(e.GetTitle(), exportPage(e.GetName())) },
		Actions: func(e *monitoringv1.Export) []kit.Action { return exportActions(env, e) },
	}))
})

// exportActions returns the actions for an export.
func exportActions(env *kit.Env, e *monitoringv1.Export) []kit.Action {
	turn := kit.Action{Label: kit.T("Turn it on"), Key: "o", Hidden: e.GetSetting() == "", Do: func() { switchExport(env, e.GetName()) }}
	if e.GetEnabled() {
		turn.Label, turn.Tone = kit.T("Turn it off"), style.Warning
	}
	read := e.GetScrape() != nil
	return []kit.Action{
		turn,
		{Label: kit.T("Test it"), Key: "e", Hidden: read, Run: func(ctx context.Context) error { return testExport(ctx, env, e.GetName()) }},
		{Label: kit.T("Send its queued data"), Key: "l", Hidden: read,
			Run: func(ctx context.Context) error { return flushExport(ctx, env, e.GetName()) }},
		{Label: kit.T("Copy the address"), Key: "y", Hidden: e.GetScrape().GetAt() == "", Do: func() { env.Copy(e.GetScrape().GetAt()) }},
	}
}

// switchExport turns an export on or off after asking the server's confirmation question. It fetches the export first because the
// question depends on the export's destination.
func switchExport(env *kit.Env, name string) {
	env.Go(kit.T("Change the export"), func(ctx context.Context) error {
		now, err := monitoringClient(env).Overview(ctx, &monitoringv1.OverviewRequest{})
		if err != nil {
			return err
		}
		e := exportOf(now, name)
		if e == nil {
			env.Notify(style.Warning, kit.T("Change the export"), kit.T("The server no longer has this export."))
			return nil
		}
		title, yes := kit.T("Turn %s on", e.GetTitle()), kit.T("Turn it on")
		if e.GetEnabled() {
			title, yes = kit.T("Turn %s off", e.GetTitle()), kit.T("Turn it off")
		}
		env.Confirm(kit.Confirmation{
			Title: title, Body: strings.TrimSpace(e.GetConfirm() + " " + e.GetLeaves()), Tone: style.Warning, Yes: yes,
			Run: func(ctx context.Context) error {
				return saveSetting(ctx, env, "", e.GetTitle(), e.GetSetting(), !e.GetEnabled(), nil)
			},
		})
		return nil
	})
}

// testExport sends a test through an export and shows the result. An empty name tests all exports.
func testExport(ctx context.Context, env *kit.Env, name string) error {
	env.Notify(style.Primary, kit.T("Sending the test"), "")
	answer, err := monitoringClient(env).Test(ctx, &monitoringv1.TestRequest{Export: name, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	var all []element.Node
	for _, t := range answer.GetTried() {
		result, tone := kit.T("Arrived"), style.Success
		switch {
		case t.GetSkipped():
			result, tone = kit.T("Not sent"), style.Neutral
		case !t.GetWent():
			result, tone = kit.T("Failed"), style.Danger
		}
		where := t.GetWhere()
		if t.GetProtocol() != "" {
			where += " (" + t.GetProtocol() + ")"
		}
		took := ""
		if t.GetTook().AsDuration() > 0 {
			took = kit.Span(t.GetTook().AsDuration())
		}
		all = append(all, kit.Section(kit.T("%s: %s", t.GetExport(), t.GetSignal()), kit.Facts(
			kit.Fact{Label: kit.T("Result"), Value: result, Tone: tone},
			kit.Fact{Label: kit.T("Details"), Value: t.GetSaid()},
			kit.Fact{Label: kit.T("Address"), Value: where},
			kit.Fact{Label: kit.T("Took"), Value: took},
		)))
	}
	if len(all) == 0 {
		all = append(all, component.Text(kit.T("There is no export to test.")))
	}
	env.Show(kit.T("Test results"), component.Col(component.Props{Gap: 1}, all...))
	return nil
}

// flushExport sends an export's queued data and shows the result. An empty name sends the queued data for all exports.
func flushExport(ctx context.Context, env *kit.Env, name string) error {
	answer, err := monitoringClient(env).Flush(ctx, &monitoringv1.FlushRequest{Export: name})
	if err != nil {
		return err
	}
	var all []kit.Fact
	for _, f := range answer.GetFlushed() {
		tone := style.Success
		switch {
		case f.GetSkipped():
			tone = style.Neutral
		case !f.GetWent():
			tone = style.Danger
		}
		all = append(all, kit.Fact{Label: f.GetExport(), Value: f.GetSaid(), Tone: tone})
	}
	node := kit.Facts(all...)
	if node == nil {
		node = component.Text(kit.T("None of the exports send data."))
	}
	env.Show(kit.T("Delivery results"), node)
	return nil
}

// askToken shows the token that lets a scraper read the metrics. It asks first because the server creates a token if there is none yet.
func askToken(env *kit.Env) {
	env.Confirm(kit.Confirmation{
		Title: kit.T("Scraper token"), Tone: style.Warning, Yes: kit.T("Show it"), No: kit.T("Cancel"),
		Body: kit.T("Show the token that gives access to all metrics on this server, for every profile? If there is no token yet, the server creates and saves one."),
		Run: func(ctx context.Context) error {
			answer, err := monitoringClient(env).Token(ctx, &monitoringv1.TokenRequest{})
			if err != nil {
				return err
			}
			env.Show(kit.T("Scraper token"), component.Col(component.Props{Gap: 1},
				component.Text(kit.T("Configure your scraper to send this header with each request:")),
				component.Selectable(component.SelectableProps{}, component.Text("Authorization: Bearer "+answer.GetToken())),
				kit.Quiet(kit.T("The token is saved as %s in the keys file for the server's profile.", answer.GetVariable())),
				kit.Buttons(kit.Action{Label: kit.T("Copy the token"), Primary: true, Do: func() { env.Copy(answer.GetToken()) }}),
			))
			return nil
		},
	})
}

// exportPage shows an export's details and keeps them up to date. Its argument is the export's name.
var exportPage = component.New(func(c *state.Ctx, name string) element.Node {
	return kit.Load(useMonitoring(c), func(r *monitoringv1.OverviewResponse) element.Node {
		e := exportOf(r, name)
		if e == nil {
			return kit.Empty(kit.T("The server does not have an export named %s.", name))
		}
		return exportBody(exportBodyProps{export: e})
	})
})

// langfuseView shows only the Langfuse export.
var langfuseView = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	return kit.Load(useMonitoring(c), func(r *monitoringv1.OverviewResponse) element.Node {
		settings := kit.Action{Label: kit.T("Keys and settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, langfuseExport) }}
		e := exportOf(r, langfuseExport)
		if e == nil {
			return kit.Empty(kit.T("This server cannot send traces to Langfuse because the Langfuse extension is off."), settings)
		}
		return exportBody(exportBodyProps{export: e, more: []kit.Action{settings},
			about: kit.T("Langfuse records the agent's work in a session: its messages, its tool calls and their cost.")})
	})
})

type exportBodyProps struct {
	export *monitoringv1.Export
	about  string
	more   []kit.Action
}

// exportBody shows everything about an export: its state, its destination, the data it sends and its delivery status.
var exportBody = component.New(func(c *state.Ctx, props exportBodyProps) element.Node {
	env := kit.Use(c)
	e := props.export
	facts := []kit.Fact{
		{Label: kit.T("State"), Value: e.GetHeadline(), Tone: marked(e.GetMark())},
		{Label: kit.T("Why it is not sending"), Value: e.GetOff()},
		{Label: kit.T("Profile"), Value: kit.Or(e.GetProfile(), kit.T("The whole server"))},
		{Label: kit.T("Setting"), Value: e.GetSetting()},
	}
	if s := e.GetScrape(); s != nil {
		access := map[string]string{
			"token": kit.T("Anyone with the token"), "local": kit.T("Programs on the server's computer"), "open": kit.T("Anyone who can reach the server"),
		}
		token := kit.T("Not created yet")
		if s.GetToken() {
			token = kit.T("Created")
		}
		facts = append(facts,
			kit.Fact{Label: kit.T("Address"), Value: kit.Or(s.GetAt(), kit.T("The server is not listening on any address"))},
			kit.Fact{Label: kit.T("Who can read it"), Value: kit.Or(access[s.GetAccess()], s.GetAccess())},
			kit.Fact{Label: kit.T("Token"), Value: token},
		)
	} else {
		facts = append(facts,
			kit.Fact{Label: kit.T("Service running"), Value: yesNo(e.GetRunning())},
			kit.Fact{Label: kit.T("Sends every"), Value: kit.Span(e.GetInterval().AsDuration())},
			kit.Fact{Label: kit.T("Request timeout"), Value: kit.Span(e.GetTimeout().AsDuration())},
			kit.Fact{Label: kit.T("Retries for"), Value: kit.Span(e.GetRetry().AsDuration())},
			kit.Fact{Label: kit.T("Queued"), Value: kit.T("%s of %s", kit.Number(e.GetQueued()), kit.Number(e.GetQueue()))},
			kit.Fact{Label: kit.T("Still recording"), Value: kit.Number(e.GetOpen())},
			kit.Fact{Label: kit.T("Waiting to retry"), Value: kit.Number(e.GetRetrying())},
			kit.Fact{Label: kit.T("Kept on disk"), Value: kit.Number(e.GetSpooled())},
			kit.Fact{Label: kit.T("Dropped"), Value: kit.Number(e.GetDropped())},
		)
	}
	for _, f := range e.GetFacts() {
		facts = append(facts, kit.Fact{Label: f.GetName(), Value: f.GetValue()})
	}
	parts := []element.Node{
		banners(style.Danger, e.GetProblems()...),
		banners(style.Warning, e.GetWarnings()...),
		kit.Facts(facts...),
	}
	if e.GetLeaves() != "" {
		parts = append(parts, kit.Section(kit.T("Data sent"), component.Text(e.GetLeaves())))
	}
	if e.GetSaid() != "" {
		parts = append(parts, kit.Section(kit.T("Summary"), component.Text(e.GetSaid())))
	}
	for _, s := range e.GetSignals() {
		parts = append(parts, signalSection(s))
	}
	actions := append(exportActions(env, e), props.more...)
	actions = append(actions, kit.Action{Label: kit.T("Show scraper token"), Key: "k", Hidden: e.GetScrape() == nil, Do: func() { askToken(env) }})
	return kit.Body(kit.BodyProps{About: props.about, Actions: actions, Scroll: true, Group: kit.T("This export")}, parts...)
})

// signalSection shows an export's destination and delivery status for one kind of telemetry.
func signalSection(s *monitoringv1.Signal) element.Node {
	names := map[string]string{
		"metrics": kit.T("Metrics"), "logs": kit.T("Logs"), "traces": kit.T("Traces"), "media": kit.T("Pictures and other media"),
	}
	where := s.GetWhere()
	if s.GetStandard() {
		where = kit.T("%s (default, because no address is set)", where)
	}
	return kit.Section(kit.Or(names[s.GetName()], s.GetName()), kit.Facts(
		kit.Fact{Label: kit.T("Sent"), Value: yesNo(s.GetSent())},
		kit.Fact{Label: kit.T("Address"), Value: where},
		kit.Fact{Label: kit.T("Protocol"), Value: s.GetProtocol()},
		kit.Fact{Label: kit.T("Compression"), Value: s.GetCompression()},
		kit.Fact{Label: kit.T("Headers"), Value: strings.Join(s.GetHeaders(), ", ")},
		kit.Fact{Label: kit.T("Counters as changes"), Value: yesNo(s.GetDelta())},
		kit.Fact{Label: kit.T("Last sent"), Value: kit.Ago(s.GetLast().AsTime())},
		kit.Fact{Label: kit.T("Last attempt"), Value: kit.Ago(s.GetTried().AsTime())},
		kit.Fact{Label: kit.T("Last failure"), Value: s.GetFailure(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Failed requests"), Value: kit.Number(s.GetFailures())},
		kit.Fact{Label: kit.T("Accepted"), Value: kit.Number(s.GetTaken())},
		kit.Fact{Label: kit.T("Rejected"), Value: kit.Number(s.GetRefused())},
		kit.Fact{Label: kit.T("Lost"), Value: kit.Number(s.GetLost())},
	))
}

// identityTab shows how the exports identify this server.
func identityTab(r *monitoringv1.OverviewResponse) element.Node {
	kinds := map[string]string{"server": kit.T("The icebath program"), "embedded": kit.T("A server inside another program")}
	facts := []kit.Fact{{Label: kit.T("Runs as"), Value: kit.Or(kinds[r.GetKind()], r.GetKind())}}
	for _, a := range r.GetResource() {
		facts = append(facts, kit.Fact{Label: a.GetKey(), Value: a.GetValue()})
	}
	var ids []kit.Fact
	for _, id := range r.GetIds() {
		ids = append(ids, kit.Fact{Label: id.GetWhat(), Value: id.GetId()})
	}
	parts := []element.Node{
		kit.Section(kit.T("Sent with every export"), component.Selectable(component.SelectableProps{}, kit.Facts(facts...))),
		kit.Section(kit.T("IDs sent instead of names"), component.Selectable(component.SelectableProps{}, kit.Facts(ids...))),
	}
	if len(r.GetUnsent()) > 0 {
		parts = append(parts, kit.Section(kit.T("Left out"), component.Text(strings.Join(r.GetUnsent(), "\n"))))
	}
	return scroll(parts...)
}

// measuresTab lists the server's measures, filtered by a word. Its argument is the initial word.
var measuresTab = component.New(func(c *state.Ctx, start string) element.Node {
	env := kit.Use(c)
	word, setWord := state.UseState(c, start)
	listed := kit.UseQuery(c, func(ctx context.Context) (*monitoringv1.MeasuresResponse, error) {
		return monitoringClient(env).Measures(ctx, &monitoringv1.MeasuresRequest{Word: word})
	}, word)
	narrow := kit.T("Filter by name")
	if word != "" {
		narrow = kit.T("Filter by name: \"%s\"", word)
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Measures"), Actions: []kit.Action{
		{Label: kit.T("Refresh"), Key: "r", Do: listed.Reload},
		{Label: narrow, Key: "w", Do: func() {
			env.Prompt(kit.Prompt{Title: kit.T("Filter by name"), Label: kit.T("Word"), Value: word, Optional: true,
				Hint: kit.T("Leave it empty to see every measure."),
				Submit: func(_ context.Context, value string) error {
					setWord(strings.TrimSpace(value))
					return nil
				}})
		}},
	}}, kit.Load(listed, func(r *monitoringv1.MeasuresResponse) element.Node {
		rows := r.GetMeasures()
		return lead(kit.Table(kit.TableProps[*monitoringv1.Measure]{
			Label: kit.T("Measures"), Items: rows, Key: (*monitoringv1.Measure).GetName, Filter: true,
			Selected: startRow(rows, (*monitoringv1.Measure).GetName, ""),
			Empty:    kit.T("There are no measures with this word in their name."),
			Columns: []kit.Column[*monitoringv1.Measure]{
				{Title: kit.T("Measure"), Width: style.Fr(2), Text: (*monitoringv1.Measure).GetName},
				{Title: kit.T("Value"), Width: 16, Align: style.End, Text: measured},
				{Title: kit.T("Description"), Width: style.Fr(2), Quiet: true, Text: (*monitoringv1.Measure).GetAbout},
			},
			OnOpen: func(m *monitoringv1.Measure) { env.Push(m.GetName(), measurePage(m)) },
		}))
	}))
})

// measured returns a short text for a measure: its value if it has exactly one, or the number of values.
func measured(m *monitoringv1.Measure) string {
	points := m.GetPoints()
	switch len(points) {
	case 0:
		return "-"
	case 1:
		return pointValue(m, points[0])
	}
	return kit.N(len(points), "%d value", "%d values", len(points))
}

// pointValue returns a point's value with its unit. For a histogram, it returns the number of samples.
func pointValue(m *monitoringv1.Measure, p *monitoringv1.Point) string {
	if m.GetKind() == "histogram" {
		total := samples(p)
		return kit.N(total, "%d sample", "%d samples", total)
	}
	if m.GetUnit() == "By" || m.GetUnit() == "bytes" {
		return kit.Size(p.GetValue())
	}
	value := kit.Number(p.GetValue())
	if unit := m.GetUnit(); unit != "" && unit != "1" && !strings.HasPrefix(unit, "{") {
		value += " " + unit
	}
	return value
}

// samples returns the number of samples in a histogram point.
func samples(p *monitoringv1.Point) uint64 {
	var total uint64
	for _, n := range p.GetBuckets() {
		total += n
	}
	return total
}

// labelText returns labels as text. If a label is exported with a different value, the text includes that value too.
func labelText(labels []*monitoringv1.Label) string {
	parts := make([]string, len(labels))
	for i, l := range labels {
		parts[i] = l.GetName() + "=" + l.GetValue()
		if l.GetSent() != l.GetValue() {
			parts[i] = kit.T("%s=%s (sent as %s)", l.GetName(), l.GetValue(), kit.Or(l.GetSent(), kit.T("nothing")))
		}
	}
	return strings.Join(parts, "  ")
}

// measurePage shows every value of a measure.
var measurePage = component.New(func(_ *state.Ctx, m *monitoringv1.Measure) element.Node {
	kinds := map[string]string{
		"gauge": kit.T("A value that goes up and down"), "counter": kit.T("A count that only goes up"),
		"histogram": kit.T("Samples grouped by size"),
	}
	parts := []element.Node{kit.Facts(
		kit.Fact{Label: kit.T("Description"), Value: m.GetAbout()},
		kit.Fact{Label: kit.T("Kind"), Value: kit.Or(kinds[m.GetKind()], m.GetKind())},
		kit.Fact{Label: kit.T("Unit"), Value: m.GetUnit()},
	)}
	for i, p := range m.GetPoints() {
		facts := []kit.Fact{{Label: kit.T("Value"), Value: pointValue(m, p)}}
		if m.GetKind() == "histogram" {
			facts = append(facts, kit.Fact{Label: kit.T("Sum"), Value: kit.Number(p.GetSum())})
			for b, n := range p.GetBuckets() {
				label := kit.T("Above the last limit")
				if b < len(p.GetBounds()) {
					label = kit.T("Up to %s", kit.Number(p.GetBounds()[b]))
				}
				if n > 0 {
					facts = append(facts, kit.Fact{Label: label, Value: kit.Number(n)})
				}
			}
		}
		parts = append(parts, kit.Section(kit.Or(labelText(p.GetLabels()), kit.T("Value %d", i+1)), kit.Facts(facts...)))
	}
	if len(m.GetPoints()) == 0 {
		parts = append(parts, kit.Quiet(kit.T("The server has not measured this yet.")))
	}
	return kit.Body(kit.BodyProps{}, scroll(parts...))
})

// eventsTab lists the latest events, starting with the newest.
var eventsTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*monitoringv1.EventsResponse, error) {
		return monitoringClient(env).Events(ctx, &monitoringv1.EventsRequest{})
	})
	graded := func(e *monitoringv1.Event) (string, style.Tone) {
		switch e.GetSeverity() {
		case "warning":
			return kit.T("Warning"), style.Warning
		case "error":
			return kit.T("Error"), style.Danger
		}
		return kit.T("Info"), style.Neutral
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Events"), Actions: []kit.Action{
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, kit.Load(listed, func(r *monitoringv1.EventsResponse) element.Node {
		rows := slices.Clone(r.GetEvents())
		slices.Reverse(rows)
		return lead(kit.Table(kit.TableProps[*monitoringv1.Event]{
			Label: kit.T("Events"), Items: rows, Filter: true, NoSort: true,
			Empty: kit.T("The server has not recorded any events since it started."),
			Columns: []kit.Column[*monitoringv1.Event]{
				{Title: kit.T("Time"), Width: 16, Text: func(e *monitoringv1.Event) string { return kit.Short(e.GetAt().AsTime()) }},
				{Title: kit.T("Severity"), Width: 9,
					Text: func(e *monitoringv1.Event) string { word, _ := graded(e); return word },
					Tone: func(e *monitoringv1.Event) style.Tone { _, tone := graded(e); return tone }},
				{Title: kit.T("Event"), Width: style.Fr(1), Text: (*monitoringv1.Event).GetName},
				{Title: kit.T("About"), Width: style.Fr(2), Quiet: true, Text: func(e *monitoringv1.Event) string {
					return strings.TrimSpace(e.GetCause() + "  " + labelText(e.GetLabels()))
				}},
			},
			OnOpen: func(e *monitoringv1.Event) {
				word, tone := graded(e)
				facts := []kit.Fact{
					{Label: kit.T("Time"), Value: kit.When(e.GetAt().AsTime())},
					{Label: kit.T("Severity"), Value: word, Tone: tone},
					{Label: kit.T("Cause"), Value: e.GetCause()},
				}
				for _, l := range e.GetLabels() {
					facts = append(facts, kit.Fact{Label: l.GetName(), Value: strings.TrimPrefix(labelText([]*monitoringv1.Label{l}), l.GetName()+"=")})
				}
				for _, v := range e.GetValues() {
					facts = append(facts, kit.Fact{Label: v.GetName(), Value: kit.Number(v.GetValue())})
				}
				env.Show(e.GetName(), kit.Facts(facts...))
			},
		}))
	}))
})
