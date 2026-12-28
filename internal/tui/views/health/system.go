package health

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1/statusv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// systemStart is the status report's parsed argument, which uses the same words as the /system command.
type systemStart struct {
	profile string
	tab     string
	keys    bool // Shows the ends of keys in the text
	look    reportLook
}

// reportLook selects the report to show.
type reportLook struct {
	depth   statusv1.Depth
	section string // Name of a single section to show. Empty means all sections.
	hidden  bool   // Masks secrets completely
}

// parseSystem parses the status report's argument: [@profile] [all|deep] [section], or dump [keys].
func parseSystem(arg string) systemStart {
	profile, rest := splitProfile(arg)
	start := systemStart{profile: profile, tab: "report"}
	words := strings.Fields(rest)
	if len(words) > 0 {
		switch strings.ToLower(words[0]) {
		case "dump":
			start.tab = "text"
			_, start.keys = cut(words, "keys")
			return start
		case "health":
			start.tab = "health"
			return start
		}
	}
	var named []string
	for _, word := range words {
		switch strings.ToLower(word) {
		case "all", "full":
			start.look.depth = max(start.look.depth, statusv1.Depth_DEPTH_FULL)
		case "deep":
			start.look.depth = statusv1.Depth_DEPTH_DEEP
		default:
			named = append(named, word)
		}
	}
	start.look.section = strings.Join(named, " ")
	if start.look.section != "" {
		start.look.depth = max(start.look.depth, statusv1.Depth_DEPTH_FULL)
	}
	return start
}

// systemView is the status report view.
var systemView = component.New(func(c *state.Ctx, arg string) element.Node {
	start := state.UseMemo(c, func() systemStart { return parseSystem(arg) }, state.On(arg))
	tab, setTab := state.UseState(c, start.tab)
	return kit.Body(kit.BodyProps{},
		aboutProfile(start.profile),
		tabs(state.Bind(tab, setTab),
			kit.Tab{ID: "report", Label: kit.T("Report"), Content: reportTab(start)},
			kit.Tab{ID: "health", Label: kit.T("Live health"), Content: healthTab()},
			kit.Tab{ID: "text", Label: kit.T("As text"), Content: dumpTab(start)},
		),
	)
})

// reportRow is a line in the report: a section's row and its nesting depth.
type reportRow struct {
	key     string
	section string
	depth   int
	row     *statusv1.Row
}

// reportRows returns the rows from all sections, each followed by its nested rows.
func reportRows(sections []*statusv1.Section) []reportRow {
	var out []reportRow
	var add func(section, key string, depth int, rows []*statusv1.Row)
	add = func(section, key string, depth int, rows []*statusv1.Row) {
		for i, row := range rows {
			at := fmt.Sprintf("%s/%d", key, i)
			out = append(out, reportRow{key: at, section: section, depth: depth, row: row})
			add(section, at, depth+1, row.GetRows())
		}
	}
	for i, s := range sections {
		title := kit.Or(s.GetTitle(), kit.Humanize(s.GetName()))
		if s.GetClient() {
			title = kit.T("%s (from this client)", title)
		}
		add(title, fmt.Sprintf("%s-%d", s.GetName(), i), 0, s.GetRows())
	}
	return out
}

// standardSections returns the sections that every server has, so that the user can choose them before the first report arrives.
func standardSections() []kit.Choice {
	return []kit.Choice{
		{Value: "icebath", Label: "icebath"}, {Value: "computer", Label: kit.T("This computer")},
		{Value: "profiles", Label: kit.T("Profiles")}, {Value: "server", Label: kit.T("Server")},
		{Value: "models", Label: kit.T("Models")}, {Value: "sessions", Label: kit.T("Sessions")},
		{Value: "chats", Label: kit.T("Chat apps")}, {Value: "automation", Label: kit.T("Automation")},
		{Value: "tools", Label: kit.T("Tools")}, {Value: "extensions", Label: kit.T("Extensions")},
		{Value: "voice", Label: kit.T("Voice")}, {Value: "media", Label: kit.T("Images and video")},
		{Value: "safety", Label: kit.T("Safety")}, {Value: "settings", Label: kit.T("Settings changed")},
		{Value: "logs", Label: kit.T("Logs")},
	}
}

// depthName returns the display name for a report depth.
func depthName(d statusv1.Depth) string {
	switch d {
	case statusv1.Depth_DEPTH_FULL:
		return kit.T("Full")
	case statusv1.Depth_DEPTH_DEEP:
		return kit.T("Deep")
	}
	return kit.T("Brief")
}

// allSections is the choice that shows every section.
const allSections = "*"

// reportTab shows the report as rows grouped into sections.
var reportTab = component.New(func(c *state.Ctx, start systemStart) element.Node {
	env := kit.Use(c)
	client := statusv1connect.NewStatusServiceClient(env.Conn())
	look, setLook := state.UseState(c, start.look)
	known := state.UseRef(c, standardSections())
	report := kit.UseQuery(c, func(ctx context.Context) (*statusv1.ReportResponse, error) {
		return client.Report(ctx, &statusv1.ReportRequest{
			Profile: start.profile, Depth: look.depth, Section: look.section, Hidden: look.hidden,
		})
	}, look)
	// Features and this client add more sections, which are learned from the reports.
	for _, s := range report.Value.GetSections() {
		if !slices.ContainsFunc(known.Current, func(o kit.Choice) bool { return o.Value == s.GetName() }) {
			known.Current = append(known.Current, kit.Choice{Value: s.GetName(), Label: s.GetTitle()})
		}
	}

	section := kit.T("all")
	if look.section != "" {
		section = look.section
		for _, o := range known.Current {
			if strings.EqualFold(o.Value, look.section) {
				section = o.Label
			}
		}
	}
	secrets := kit.T("Hide secrets")
	if look.hidden {
		secrets = kit.T("Show the ends of secrets")
	}
	actions := []kit.Action{
		{Label: kit.T("Detail: %s", depthName(look.depth)), Key: "v", Do: func() {
			env.Choose(kit.Choosing{
				Title: kit.T("Report detail"),
				Options: []kit.Choice{
					{Value: "0", Label: kit.T("Brief"), About: kit.T("A line or two about each feature")},
					{Value: "1", Label: kit.T("Full"), About: kit.T("Everything this computer knows")},
					{Value: "2", Label: kit.T("Deep"), About: kit.T("Also asks the services, for example whether a key works")},
				},
				Pick: func(_ context.Context, value string) error {
					next := look
					next.depth = statusv1.Depth(value[0] - '0')
					setLook(next)
					return nil
				},
			})
		}},
		{Label: kit.T("Section: %s", section), Key: "s", Do: func() {
			env.Choose(kit.Choosing{
				Title: kit.T("Section to show"), Custom: true,
				Options: append([]kit.Choice{{Value: allSections, Label: kit.T("All sections")}}, known.Current...),
				Pick: func(_ context.Context, value string) error {
					next := look
					if next.section = value; value == allSections {
						next.section = ""
					} else {
						// The brief report has only a line or two for each section, so a single section shows in full.
						next.depth = max(next.depth, statusv1.Depth_DEPTH_FULL)
					}
					setLook(next)
					return nil
				},
			})
		}},
		{Label: secrets, Key: "h", Do: func() {
			next := look
			next.hidden = !look.hidden
			setLook(next)
		}},
		{Label: kit.T("Reload"), Key: "r", Disabled: report.Pending, Do: report.Reload},
	}
	return kit.Body(kit.BodyProps{Actions: actions, Plain: true},
		kit.Load(report, func(r *statusv1.ReportResponse) element.Node {
			var left element.Node
			if r.GetLeft() != "" {
				left = kit.Banner(style.Warning, r.GetLeft())
			} else if n := r.GetLate() + r.GetBroken(); n > 0 {
				left = kit.Banner(style.Warning, kit.N(n, "%d section was left out.", "%d sections were left out.", n))
			}
			return column(left, reportList(reportListProps{rows: reportRows(r.GetSections()), read: r}))
		}),
	)
})

type reportListProps struct {
	rows []reportRow
	read *statusv1.ReportResponse
}

// reportList lists a report's rows under their section titles.
var reportList = component.New(func(c *state.Ctx, props reportListProps) element.Node {
	env := kit.Use(c)
	top := ""
	if len(props.rows) > 0 {
		top = props.rows[0].key
	}
	selected, setSelected := state.UseState(c, top)
	at := slices.IndexFunc(props.rows, func(r reportRow) bool { return r.key == selected })
	kit.UseActions(c, kit.T("Report"), kit.Action{
		Label: kit.T("Copy the row"), Key: "c", Disabled: at < 0,
		Do: func() { env.Copy(rowText(props.rows[at].row, 0)) },
	})
	if len(props.rows) == 0 {
		return kit.Empty(kit.T("The report does not have a section with that name or title. Press s to choose another section."))
	}
	return column(
		lead(component.List(component.ListProps[reportRow]{
			Collection: component.Collection[reportRow]{
				Props:   component.Props{Label: kit.T("Report"), Style: kit.Fill},
				Items:   props.rows,
				ItemKey: func(r reportRow) string { return r.key },
				ItemText: func(r reportRow) string {
					return strings.Join(append([]string{r.row.GetLabel(), r.row.GetValue()}, r.row.GetNotes()...), " ")
				},
				Selected: state.Bind(selected, setSelected), Filter: component.Filter{Show: true},
				OnActivate: func(e component.Entry[reportRow]) {
					env.Show(e.Item.row.GetLabel(), component.Selectable(component.SelectableProps{}, rowDetail(e.Item.row)))
				},
			},
			Group:     func(r reportRow) string { return r.section },
			RowHeight: func(r reportRow, _ int) int { return 1 + len(r.row.GetNotes()) },
			Render:    func(e component.Entry[reportRow]) element.Node { return reportLine(e.Item) },
		})),
		kit.Quiet(kit.T("Read at %s.", kit.When(props.read.GetRead().AsTime().Local()))),
	)
})

// markSign returns a mark's sign, meaning and tone.
func markSign(m statusv1.Mark) (sign, meaning string, tone style.Tone) {
	switch m {
	case statusv1.Mark_MARK_GOOD:
		return "✓", kit.T("Works"), style.Success
	case statusv1.Mark_MARK_OFF:
		return "○", kit.T("Off or not set up"), style.Neutral
	case statusv1.Mark_MARK_WARN:
		return "!", kit.T("Works, with a warning"), style.Warning
	case statusv1.Mark_MARK_BAD:
		return "✗", kit.T("Does not work"), style.Danger
	}
	return " ", "", style.ToneAuto
}

// fixed gives a node a fixed width in cells.
func fixed(width int, node element.Node) element.Node {
	return component.Box(component.Props{Width: style.Cells(width), FlexShrink: style.Off}, node)
}

// reportLine draws a report row with its notes below it.
func reportLine(r reportRow) element.Node {
	sign, _, tone := markSign(r.row.GetMark())
	valueTone := tone
	if tone == style.Success {
		valueTone = style.ToneAuto
	}
	indent := 2 * r.depth
	lines := []element.Node{component.Row(component.Props{Gap: 1, Padding: style.Edges{Left: style.Cells(indent)}},
		fixed(1, kit.Toned(sign, tone)),
		fixed(max(26-indent, 12), kit.Strong(r.row.GetLabel())),
		component.Box(component.Props{Style: style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}},
			kit.Toned(r.row.GetValue(), valueTone)),
	)}
	for _, note := range r.row.GetNotes() {
		lines = append(lines, component.Box(component.Props{Padding: style.Edges{Left: style.Cells(indent + 2)}}, kit.Quiet(note)))
	}
	return component.Col(component.Props{}, lines...)
}

// rowDetail shows a row with its notes and nested rows.
func rowDetail(row *statusv1.Row) element.Node {
	_, meaning, tone := markSign(row.GetMark())
	all := []element.Node{kit.Facts(
		kit.Fact{Label: kit.T("Value"), Value: kit.Or(row.GetValue(), "-")},
		kit.Fact{Label: kit.T("State"), Value: meaning, Tone: tone},
	)}
	for _, note := range row.GetNotes() {
		all = append(all, component.Text(note))
	}
	for _, r := range reportRows([]*statusv1.Section{{Rows: row.GetRows()}}) {
		all = append(all, reportLine(r))
	}
	return component.Col(component.Props{Gap: 0}, all...)
}

// rowText returns a row as plain text, with its notes and nested rows.
func rowText(row *statusv1.Row, depth int) string {
	indent := strings.Repeat("  ", depth)
	text := indent + row.GetLabel()
	if row.GetValue() != "" {
		text += ": " + row.GetValue()
	}
	for _, note := range row.GetNotes() {
		text += "\n" + indent + "  " + note
	}
	for _, inner := range row.GetRows() {
		text += "\n" + rowText(inner, depth+1)
	}
	return text
}

// dumpTab shows the report as text that the user can copy or save.
var dumpTab = component.New(func(c *state.Ctx, start systemStart) element.Node {
	env := kit.Use(c)
	client := statusv1connect.NewStatusServiceClient(env.Conn())
	keys, setKeys := state.UseState(c, start.keys)
	dump := kit.UseQuery(c, func(ctx context.Context) (*statusv1.DumpResponse, error) {
		return client.Dump(ctx, &statusv1.DumpRequest{Profile: start.profile, Keys: keys})
	}, keys)
	toggle, about := kit.T("Show the ends of keys"),
		kit.T("Paste this when you ask for help. It shows only whether keys and passwords are set, and it masks other secrets.")
	if keys {
		toggle, about = kit.T("Mask the keys"),
			kit.T("Keys show their first and last four characters, so share this only with someone you trust.")
	}
	text := dump.Value.GetText()
	return kit.Body(kit.BodyProps{About: about, Plain: true, Actions: []kit.Action{
		{Label: kit.T("Copy all"), Key: "c", Primary: true, Disabled: text == "", Do: func() { env.Copy(text) }},
		{Label: kit.T("Save to a file"), Key: "w", Disabled: text == "", Do: func() {
			saveText(env, kit.T("Save the status report"), stamped("status", ".txt"), text)
		}},
		{Label: toggle, Key: "h", Do: func() { setKeys(!keys) }},
		{Label: kit.T("Reload"), Key: "r", Disabled: dump.Pending, Do: dump.Reload},
	}}, kit.Load(dump, func(r *statusv1.DumpResponse) element.Node { return lead(reader(kit.T("Status report"), r.GetText())) }))
})

// healthEvery is the health tab's refresh interval.
const healthEvery = 5 * time.Second

// healthTab shows the server process's live health.
var healthTab = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	client := statusv1connect.NewStatusServiceClient(env.Conn())
	public, setPublic := state.UseState(c, false)
	health := kit.UseQuery(c, func(ctx context.Context) (*statusv1.HealthResponse, error) {
		return client.Health(ctx, &statusv1.HealthRequest{Public: public})
	}, public)
	state.UseInterval(c, healthEvery, health.Reload)
	toggle, about := kit.T("Show public status"), kit.T("The server's current health, refreshed every few seconds.")
	if public {
		toggle, about = kit.T("Show everything"), kit.T("The status that anyone can read at the address /api/status without signing in.")
	}
	return kit.Body(kit.BodyProps{About: about, Plain: true, Actions: []kit.Action{
		{Label: toggle, Key: "p", Do: func() { setPublic(!public) }},
		{Label: kit.T("Reload"), Key: "r", Do: health.Reload},
	}}, kit.Load(health, healthOf))
})

// stateWord translates the server's code for a state or a pressure level into a word and a tone.
func stateWord(code string) (string, style.Tone) {
	switch code {
	case "":
		return "", style.ToneAuto
	case "running":
		return kit.T("Running"), style.Success
	case "connected":
		return kit.T("Connected"), style.Success
	case "ok":
		return kit.T("Fine"), style.Success
	case "starting":
		return kit.T("Starting"), style.Warning
	case "connecting":
		return kit.T("Connecting"), style.Warning
	case "draining":
		return kit.T("Finishing its work before stopping"), style.Warning
	case "retrying":
		return kit.T("Trying again"), style.Warning
	case "elevated":
		return kit.T("High"), style.Warning
	case "critical":
		return kit.T("Critical"), style.Danger
	case "fatal":
		return kit.T("Stopped by a failure"), style.Danger
	case "disconnected":
		return kit.T("Not connected"), style.Danger
	case "paused":
		return kit.T("Paused"), style.Neutral
	case "disabled":
		return kit.T("Off"), style.Neutral
	case "unknown":
		return kit.T("Unknown"), style.Neutral
	}
	return kit.Humanize(code), style.ToneAuto
}

// megabytes formats a number of megabytes as a size. It returns an empty string when mb is nil, which means that the server does not
// know the size.
func megabytes(mb *int64) string {
	if mb == nil {
		return ""
	}
	return kit.Size(float64(*mb << 20))
}

// stalls describes how long work waited for a resource. It returns an empty string when s is nil, which means that the system does
// not report it.
func stalls(s *statusv1.PressureStall) string {
	if s == nil {
		return ""
	}
	return kit.T("In the last 10 seconds, some work waited %.1f%% of the time and all work %.1f%%. In the last minute, it was %.1f%% and %.1f%%.",
		s.GetSomeAvg10(), s.GetFullAvg10(), s.GetSomeAvg60(), s.GetFullAvg60())
}

// healthOf shows the server's health.
func healthOf(r *statusv1.HealthResponse) element.Node {
	word, tone := stateWord(r.GetState())
	if !r.GetRunning() {
		word, tone = kit.T("Not running"), style.Danger
	}
	parts := []element.Node{kit.Section(kit.T("Server"), kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: word, Tone: tone},
		kit.Fact{Label: kit.T("Version"), Value: kit.Or(r.GetVersion(), kit.T("Development build"))},
		kit.Fact{Label: kit.T("Last exit reason"), Value: exitReason(r.GetExitReason())},
	))}
	if m := r.GetMemory(); m != nil {
		parts = append(parts, kit.Section(kit.T("Memory"), memoryFacts(m)))
	}
	if d := r.GetDisk(); d != nil {
		word, tone := stateWord(d.GetPressure())
		used := ""
		if d.UsedPercent != nil {
			used = kit.T("%.1f%%", d.GetUsedPercent())
		}
		parts = append(parts, kit.Section(kit.T("Disk with the settings folder"), kit.Facts(
			kit.Fact{Label: kit.T("Pressure"), Value: word, Tone: tone},
			kit.Fact{Label: kit.T("Free"), Value: megabytes(d.FreeMb)},
			kit.Fact{Label: kit.T("Total"), Value: megabytes(d.TotalMb)},
			kit.Fact{Label: kit.T("Used"), Value: used},
		)))
	}
	parts = append(parts, kit.Section(kit.T("Chat apps"), platforms(r.GetPlatforms())))
	if d := r.GetReport(); d != nil {
		parts = append(parts, kit.Section(kit.T("Status reports to this server's host"), deliveryFacts(d)))
	}
	return scroll(parts...)
}

// exitReason returns the reason the server's previous run ended, in words.
func exitReason(code string) string {
	if code == "" || strings.Contains(code, " ") {
		return code
	}
	return kit.Humanize(code)
}

// memoryFacts shows memory use for the server and its computer, and how the server's previous run ended.
func memoryFacts(m *statusv1.MemoryHealth) element.Node {
	word, tone := stateWord(m.GetPressure())
	var ended []string
	for _, told := range []struct {
		holds bool
		said  string
	}{
		{m.GetLastBootUnclean(), kit.T("it did not shut down cleanly")},
		{m.GetLastBootSuspectedOom(), kit.T("it probably ran out of memory")},
		{m.GetLastBootWatchdogExit(), kit.T("its watchdog stopped it")},
		{m.GetLastBootMemoryStarved(), kit.T("it was low on memory")},
		{m.GetLastBootOomKill() == "cgroup", kit.T("the system stopped a program in its group to free memory")},
		{m.GetLastBootOomKill() == "host", kit.T("the system stopped a program to free memory")},
	} {
		if told.holds {
			ended = append(ended, told.said)
		}
	}
	endedTone := style.Warning
	if len(ended) == 0 {
		ended, endedTone = []string{kit.T("normally")}, style.ToneAuto
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Pressure"), Value: word, Tone: tone},
		kit.Fact{Label: kit.T("Used by the server"), Value: megabytes(m.ResidentMb)},
		kit.Fact{Label: kit.T("Available"), Value: megabytes(m.SystemAvailableMb)},
		kit.Fact{Label: kit.T("Total"), Value: megabytes(m.SystemTotalMb)},
		kit.Fact{Label: kit.T("Swap used"), Value: megabytes(m.SwapUsedMb)},
		kit.Fact{Label: kit.T("Waiting for memory"), Value: stalls(m.GetMemoryStall())},
		kit.Fact{Label: kit.T("Waiting for the disk"), Value: stalls(m.GetIoStall())},
		kit.Fact{Label: kit.T("Previous run ended"), Value: strings.Join(ended, ", "), Tone: endedTone},
		kit.Fact{Label: kit.T("Measured"), Value: moment(m.GetSampledAt())},
		kit.Fact{Label: kit.T("Run ID"), Value: m.GetBootId(), Hint: kit.T("Identifies the server's current run.")},
	)
}

// platforms lists the chat app connections.
func platforms(all []*statusv1.PlatformHealth) element.Node {
	if len(all) == 0 {
		return kit.Quiet(kit.T("No chat app is connected to this server."))
	}
	rows := make([]element.Node, 0, len(all))
	for _, p := range all {
		word, tone := stateWord(p.GetState())
		said := []string{word}
		if p.GetNeedsAttention() {
			said, tone = append(said, kit.T("needs your attention")), style.Warning
		}
		if p.GetErrorCode() != "" {
			said = append(said, kit.Humanize(p.GetErrorCode()))
		}
		if p.GetErrorMessage() != "" {
			said = append(said, p.GetErrorMessage())
		}
		if p.GetRetryingSince() != nil {
			said = append(said, kit.T("trying since %s", kit.When(at(p.GetRetryingSince()))))
		}
		if p.GetUpdatedAt() != nil {
			said = append(said, kit.T("changed %s", kit.Ago(at(p.GetUpdatedAt()))))
		}
		rows = append(rows, kit.Facts(kit.Fact{Label: p.GetKey(), Value: strings.Join(said, ", "), Tone: tone}))
	}
	return component.Col(component.Props{}, rows...)
}

// deliveryFacts shows the delivery status for the reports that a hosted server sends to its host.
func deliveryFacts(d *statusv1.ReportDelivery) element.Node {
	outcome, tone := "", style.ToneAuto
	switch d.GetOutcome() {
	case "":
	case "stored":
		outcome, tone = kit.T("Accepted"), style.Success
	case "throttled":
		outcome, tone = kit.T("Sent too often"), style.Warning
	case "rejected":
		outcome, tone = kit.T("Rejected"), style.Danger
	case "refused":
		outcome, tone = kit.T("Refused"), style.Danger
	case "failed":
		outcome, tone = kit.T("Failed"), style.Danger
	default:
		outcome = kit.Humanize(d.GetOutcome())
	}
	facts := []kit.Fact{
		{Label: kit.T("On"), Value: yesNo(d.GetEnabled())},
		{Label: kit.T("Note"), Value: d.GetNote()},
	}
	if d.GetEnabled() {
		status, number := "", ""
		if d.GetStatusCode() != 0 {
			status = fmt.Sprint(d.GetStatusCode())
		}
		if d.GetSeq() != 0 {
			number = fmt.Sprint(d.GetSeq())
		}
		facts = append(facts,
			kit.Fact{Label: kit.T("Sent from here"), Value: yesNo(d.GetSender())},
			kit.Fact{Label: kit.T("Last report"), Value: outcome, Tone: tone},
			kit.Fact{Label: kit.T("Sent"), Value: moment(d.GetLastAt())},
			kit.Fact{Label: kit.T("HTTP status"), Value: status},
			kit.Fact{Label: kit.T("Next report"), Value: kit.When(at(d.GetNextAt()))},
			kit.Fact{Label: kit.T("Interval"), Value: kit.Span(d.GetInterval().AsDuration())},
			kit.Fact{Label: kit.T("Reports so far"), Value: number},
			kit.Fact{Label: kit.T("Sent with run ID"), Value: d.GetBootId()},
		)
	}
	return kit.Facts(facts...)
}
