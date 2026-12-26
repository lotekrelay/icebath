package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	monitoringv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/monitoring/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/monitoring/v1/monitoringv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// monitoringView shows what icebath sends to an OpenTelemetry collector and serves at /metrics, its current metrics and its recent
// events.
func monitoringView() View {
	return View{
		Target: "monitoring", Title: "Monitoring", About: "What icebath sends to a collector, its metrics and its recent events",
		Group: GroupSystem, Words: "telemetry opentelemetry otel metrics prometheus scrape events traces logs collector",
		Render: func(open Open) m.Node { return monitoringPage(open) },
	}
}

// The monitoring view's tabs.
const (
	// monitoringTabExport shows the export and the scrape status
	monitoringTabExport = "export"
	// monitoringTabMeasures lists the current metrics
	monitoringTabMeasures = "measures"
	// monitoringTabEvents lists the recent events
	monitoringTabEvents = "events"
)

// monitoringPage draws every signal's export and delivery, the /metrics route, current metrics, and recent events, and sends a test
// export or copies the scrape token.
var monitoringPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	_, words := programsWords(open.Argument)
	verb := ""
	if len(words) > 0 {
		verb = strings.ToLower(words[0])
	}
	first := monitoringTabExport
	switch verb {
	case "measures":
		first = monitoringTabMeasures
	case "events":
		first = monitoringTabEvents
	}
	initial := ""
	if verb == "measures" && len(words) > 1 {
		initial = strings.ToLower(strings.Join(words[1:], " "))
	}
	tab, setTab := m.UseState(c, first)
	word, setWord := m.UseState(c, initial)
	tested, setTested := m.UseState(c, (*monitoringv1.TestResponse)(nil))
	overview := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*monitoringv1.OverviewResponse, error) {
		return monitoringv1connect.NewMonitoringServiceClient(conn).Overview(ctx, &monitoringv1.OverviewRequest{})
	}, nil)
	measuring := tab == monitoringTabMeasures
	measures := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*monitoringv1.MeasuresResponse, error) {
		if !measuring {
			return nil, nil
		}
		return monitoringv1connect.NewMonitoringServiceClient(conn).Measures(ctx, &monitoringv1.MeasuresRequest{Word: word})
	}, nil, measuring, word)
	events := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*monitoringv1.EventsResponse, error) {
		return monitoringv1connect.NewMonitoringServiceClient(conn).Events(ctx, &monitoringv1.EventsRequest{})
	}, nil)

	test := func() {
		run.Do(w.T("Monitoring"), func(ctx context.Context, conn core.Conn) error {
			answer, err := monitoringv1connect.NewMonitoringServiceClient(conn).Test(ctx, &monitoringv1.TestRequest{RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			setTested(answer)
			setTab(monitoringTabExport)
			went, failed := 0, 0
			for _, one := range answer.GetTried() {
				switch {
				case one.GetSkipped():
				case one.GetWent():
					went++
				default:
					failed++
				}
			}
			note := core.Note{Tone: core.ToneGood, Title: w.T("Monitoring"), Key: "monitoring-test",
				Text: w.N(went, "The test export of %d signal went through.", "The test exports of %d signals went through.", went)}
			if failed > 0 {
				note.Tone = core.ToneError
				note.Text = w.N(failed, "The test export of %d signal failed.", "The test exports of %d signals failed.", failed)
			}
			app.Notify(note)
			overview.Reload()
			return nil
		})
	}
	token := func() {
		run.Do(w.T("Monitoring"), func(ctx context.Context, conn core.Conn) error {
			answer, err := monitoringv1connect.NewMonitoringServiceClient(conn).Token(ctx, &monitoringv1.TokenRequest{})
			if err != nil {
				return err
			}
			about := w.T("Copied token to clipboard. A Prometheus scraper sends it to /metrics in the header Authorization: Bearer followed by the token.")
			if variable := answer.GetVariable(); variable != "" {
				about += " " + w.T("It is stored as %s in the server profile's .env file.", variable)
			}
			nav.Ask(func(close func()) m.Node {
				return backupCopied(backupCopiedProps{title: w.T("Metrics token"), about: about, text: answer.GetToken(), close: close})
			})
			overview.Reload()
			return nil
		})
	}

	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current {
			return nil
		}
		acted.Current = true
		switch verb {
		case "test":
			test()
		case "token":
			token()
		}
		return nil
	}, m.OnMount)

	tabs := []kit.Tab{
		{ID: monitoringTabExport, Title: w.As("noun", "Export")},
		{ID: monitoringTabMeasures, Title: w.T("Metrics"), Count: len(measures.Value.GetMeasures())},
		{ID: monitoringTabEvents, Title: w.T("Events"), Count: len(events.Value.GetEvents())},
	}
	note := ""
	if overview.Ready {
		note = w.T("export off")
		if overview.Value.GetOn() {
			note = w.T("export on")
		}
	}
	frame := func(reread func(), actions ...kit.Action) kit.PageProps {
		common := []kit.Action{
			{Key: "t", Title: w.T("test export"), Run: test},
			{Key: "c", Title: w.T("copy scrape token"), Run: token},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("monitoring") }},
			{Key: "R", Title: w.T("refresh"), Run: reread},
		}
		return kit.PageProps{Title: w.T("Monitoring"), Note: note, Tabs: tabs, Tab: tab, OnTab: setTab, Close: open.Close,
			Busy: run.Busy || overview.Loading || measures.Loading || events.Loading, Actions: append(actions, common...)}
	}

	switch tab {
	case monitoringTabMeasures:
		// The words the view opened with narrow the metrics on the server. Showing them all again is in the list of everything the tab
		// does, and on the empty list when nothing matches.
		var actions []kit.Action
		var every *kit.Action
		if word != "" {
			every = &kit.Action{Title: w.T("show all metrics"), Run: func() { setWord("") }}
			actions = append(actions, *every)
		}
		listed, groups := monitoringGrouped(measures.Value.GetMeasures())
		return kit.Browse(kit.BrowseProps[*monitoringv1.Measure]{
			Page:  frame(measures.Reload, actions...),
			ID:    "monitoring-measures",
			Items: listed,
			Wide:  true,
			Empty: kit.EmptyProps{Loading: (!measures.Ready || measures.Value == nil) && measures.Problem == "", Problem: measures.Problem,
				Title: w.T("No metrics"), About: off(word != "", w.T("No metric name contains %s.", word)), Action: every},
			Row: func(measure *monitoringv1.Measure) kit.Row {
				group := groups[measure.GetName()]
				title := strings.TrimPrefix(strings.TrimPrefix(measure.GetName(), group), ".")
				if title == "" {
					title = measure.GetName()[strings.LastIndex(measure.GetName(), ".")+1:]
				}
				return kit.Row{Key: measure.GetName(), Title: title, Note: monitoringReading(w, measure), Badge: measure.GetKind(),
					Group: group, Plain: true, Dim: len(measure.GetPoints()) == 0, Find: measure.GetName() + " " + measure.GetAbout()}
			},
			Detail: func(measure *monitoringv1.Measure) m.Node {
				return monitoringMeasureDetail(w, th, measure)
			},
		})
	case monitoringTabEvents:
		listed := slices.Clone(events.Value.GetEvents())
		slices.Reverse(listed)
		return kit.Browse(kit.BrowseProps[*monitoringv1.Event]{
			Page:  frame(events.Reload),
			ID:    "monitoring-events",
			Items: listed,
			Empty: kit.EmptyProps{Loading: !events.Ready && events.Problem == "", Problem: events.Problem, Title: w.T("No events yet"),
				About: w.T("Events are what icebath records as it works, such as a failed export or a restart, newest first.")},
			Row: func(event *monitoringv1.Event) kit.Row {
				at := programsAt(event.GetAt())
				return kit.Row{Key: monitoringEventKey(event), Title: event.GetName(), Note: kit.OneLine(event.GetCause()), Badge: kit.Since(w, at),
					Tone: monitoringSeverity(event.GetSeverity()), Group: kit.Day(w, at)}
			},
			Detail: func(event *monitoringv1.Event) m.Node {
				return monitoringEventDetail(w, th, event)
			},
		})
	}
	return kit.Page(frame(overview.Reload), monitoringExport(w, th, overview, tested))
})

// monitoringGrouped returns metrics sorted by the group each falls in and then by name, with each metric's group by its name. A group
// is a name's first two parts, such as icebath.process, or the whole name of a metric that other names continue. A metric of two
// parts that no name continues falls in the group of its first part.
func monitoringGrouped(measures []*monitoringv1.Measure) ([]*monitoringv1.Measure, map[string]string) {
	groups := make(map[string]string, len(measures))
	for _, measure := range measures {
		name := measure.GetName()
		parts := strings.SplitN(name, ".", 3)
		switch {
		case len(parts) == 3:
			groups[name] = parts[0] + "." + parts[1]
		case len(parts) == 2 && slices.ContainsFunc(measures, func(other *monitoringv1.Measure) bool {
			return strings.HasPrefix(other.GetName(), name+".")
		}):
			groups[name] = name
		default:
			groups[name] = parts[0]
		}
	}
	sorted := slices.Clone(measures)
	slices.SortStableFunc(sorted, func(a, b *monitoringv1.Measure) int {
		return cmp.Or(strings.Compare(groups[a.GetName()], groups[b.GetName()]), strings.Compare(a.GetName(), b.GetName()))
	})
	return sorted, groups
}

// monitoringValue says a metric's value in its unit: bytes as a size, seconds as a length of time, and a count without the word the
// unit names in braces, such as {goroutine}.
func monitoringValue(w *lang.Language, value float64, unit string) string {
	switch {
	case unit == "By":
		return w.Size(value)
	case unit == "s":
		return kit.Took(time.Duration(value * float64(time.Second)))
	case unit == "ms":
		return kit.Took(time.Duration(value * float64(time.Millisecond)))
	case unit == "%":
		return w.T("%s%%", w.Number(value))
	case unit == "" || unit == "1" || strings.HasPrefix(unit, "{") && strings.HasSuffix(unit, "}"):
		return w.Number(value)
	}
	return strings.TrimSpace(w.Number(value) + " " + unit)
}

// monitoringUnit says a metric's unit in words. A plain number has an empty unit.
func monitoringUnit(w *lang.Language, unit string) string {
	switch {
	case unit == "By":
		return w.T("Bytes")
	case unit == "s":
		return w.T("Seconds")
	case unit == "ms":
		return w.T("Milliseconds")
	case unit == "%":
		return w.T("Percent")
	case unit == "1":
		return ""
	case strings.HasPrefix(unit, "{") && strings.HasSuffix(unit, "}"):
		return w.Capital(strings.Trim(unit, "{}"))
	}
	return unit
}

// monitoringReading says the value of a metric in a few words: its one value in its unit, or how many points it has.
func monitoringReading(w *lang.Language, measure *monitoringv1.Measure) string {
	points := measure.GetPoints()
	switch {
	case len(points) == 0:
		return w.T("no points yet")
	case len(points) > 1:
		return w.N(len(points), "%d point", "%d points", len(points))
	case len(points[0].GetBuckets()) > 0:
		return w.T("%s samples", w.Number(monitoringCount(points[0])))
	}
	return monitoringValue(w, points[0].GetValue(), measure.GetUnit())
}

// monitoringCount returns a histogram point's sample count.
func monitoringCount(point *monitoringv1.Point) uint64 {
	var count uint64
	for _, bucket := range point.GetBuckets() {
		count += bucket
	}
	return count
}

// monitoringMeasureDetail says what a metric measures, in what unit, and the value of each of its points.
func monitoringMeasureDetail(w *lang.Language, th m.Theme, measure *monitoringv1.Measure) m.Node {
	described := []kit.Fact{
		{Name: w.T("Kind"), Value: w.Capital(measure.GetKind())},
		{Name: w.T("Unit"), Value: monitoringUnit(w, measure.GetUnit())},
	}
	// The metric's sheet and each point's sheet share one name column, so the values start in one column.
	sheets := [][]kit.Fact{described}
	for _, point := range measure.GetPoints() {
		sheets = append(sheets, monitoringPointFacts(w, measure, point))
	}
	width := kit.FactsWidth(sheets...)
	rows := make([]m.Node, 0, len(sheets)-1)
	for n, facts := range sheets[1:] {
		rows = append(rows, m.Col(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100)}, kit.FactsWide(facts, width)))
	}
	points := kit.Quiet(th, w.T("No points yet. The metric gets one once icebath measures it."))
	if len(rows) > 0 {
		points = m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, measure.GetName(), measure.GetAbout()),
		kit.FactsWide(described, width),
		kit.Part(th, w.T("Points"), points),
	)
}

// monitoringPointFacts returns a metric point's labels and value as facts.
func monitoringPointFacts(w *lang.Language, measure *monitoringv1.Measure, point *monitoringv1.Point) []kit.Fact {
	facts := make([]kit.Fact, 0, len(point.GetLabels())+4)
	for _, label := range point.GetLabels() {
		facts = append(facts, kit.Fact{Name: label.GetName(), Value: monitoringLabel(w, label)})
	}
	if buckets := point.GetBuckets(); len(buckets) > 0 {
		facts = append(facts,
			kit.Fact{Name: w.T("Samples"), Value: w.Number(monitoringCount(point))},
			kit.Fact{Name: w.T("Sum"), Value: monitoringValue(w, point.GetSum(), measure.GetUnit())},
			kit.Fact{Name: w.T("Buckets"), Value: monitoringBuckets(w, point, measure.GetUnit())},
		)
		return facts
	}
	return append(facts, kit.Fact{Name: w.T("Value"), Value: monitoringValue(w, point.GetValue(), measure.GetUnit())})
}

// monitoringBuckets says how the samples of a histogram point fall into its buckets, the last one above every bound, with the bounds in
// the metric's unit.
func monitoringBuckets(w *lang.Language, point *monitoringv1.Point, unit string) string {
	bounds := point.GetBounds()
	parts := make([]string, 0, len(point.GetBuckets()))
	for n, count := range point.GetBuckets() {
		if count == 0 {
			continue
		}
		if n < len(bounds) {
			parts = append(parts, w.T("%s up to %s", w.Number(count), monitoringValue(w, bounds[n], unit)))
			continue
		}
		above := w.T("above every bound")
		if len(bounds) > 0 {
			above = w.T("above %s", monitoringValue(w, bounds[len(bounds)-1], unit))
		}
		parts = append(parts, w.As("count and range", "%s %s", w.Number(count), above))
	}
	return strings.Join(parts, ", ")
}

// monitoringLabel says the value of a label, and the value it is exported with when that differs.
func monitoringLabel(w *lang.Language, label *monitoringv1.Label) string {
	if sent := label.GetSent(); sent != "" && sent != label.GetValue() {
		return w.T("%s, sent as %s", label.GetValue(), sent)
	}
	return label.GetValue()
}

// monitoringEventKey tells one event from every other: when it happened and its name.
func monitoringEventKey(event *monitoringv1.Event) string {
	return strconv.FormatInt(event.GetAt().GetSeconds(), 10) + "." + strconv.Itoa(int(event.GetAt().GetNanos())) + "." + event.GetName() + "." +
		event.GetCause()
}

// monitoringSeverity returns the tone for an event's severity.
func monitoringSeverity(severity string) core.Tone {
	switch severity {
	case "error":
		return core.ToneError
	case "warning":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// monitoringSeverityWord says an event's severity in words.
func monitoringSeverityWord(w *lang.Language, severity string) string {
	switch severity {
	case "error":
		return w.T("Error")
	case "warning":
		return w.T("Warning")
	case "info":
		return w.T("Information")
	case "debug":
		return w.As("severity", "Detail")
	}
	return w.Capital(kit.OneLine(severity))
}

// monitoringEventDetail says what an event was, when, why, and what it carried.
func monitoringEventDetail(w *lang.Language, th m.Theme, event *monitoringv1.Event) m.Node {
	labels := make([]kit.Fact, 0, len(event.GetLabels()))
	for _, label := range event.GetLabels() {
		labels = append(labels, kit.Fact{Name: label.GetName(), Value: monitoringLabel(w, label)})
	}
	values := make([]kit.Fact, 0, len(event.GetValues()))
	for _, value := range event.GetValues() {
		values = append(values, kit.Fact{Name: value.GetName(), Value: w.Number(value.GetValue())})
	}
	described := []kit.Fact{
		{Name: w.T("Severity"), Value: monitoringSeverityWord(w, event.GetSeverity()), Tone: monitoringSeverity(event.GetSeverity())},
		{Name: w.T("Cause"), Value: event.GetCause()},
	}
	// The event's sheets share one name column, so their values start in one column.
	width := kit.FactsWidth(described, labels, values)
	var labelled, valued m.Node
	if len(labels) > 0 {
		labelled = kit.FactsWide(labels, width)
	}
	if len(values) > 0 {
		valued = kit.FactsWide(values, width)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, event.GetName(), programsWhen(w, programsAt(event.GetAt()))),
		kit.FactsWide(described, width),
		kit.Part(th, w.T("Labels"), labelled),
		kit.Part(th, w.T("Values"), valued),
	)
}

// monitoringExport draws each signal's export and delivery status, the queue, the /metrics route, attributes and IDs included with
// every export, and the last test.
func monitoringExport(w *lang.Language, th m.Theme, overview kit.Load[*monitoringv1.OverviewResponse], tested *monitoringv1.TestResponse) m.Node {
	if !overview.Ready {
		return kit.Empty(kit.EmptyProps{Loading: overview.Problem == "", Problem: overview.Problem})
	}
	answer := overview.Value
	// The heading says what the tab shows and why the export is off when it is, and the colored state follows.
	state, tone := w.T("On"), core.ToneGood
	if !answer.GetOn() {
		state, tone = w.T("Off"), core.ToneInfo
	}
	kind := ""
	switch answer.GetKind() {
	case "server":
		kind = w.T("The icebath server")
	case "embedded":
		kind = w.T("A program that runs an icebath server inside itself")
	}
	queue := ""
	if answer.GetQueue() > 0 {
		queue = w.T("%s of %s events", w.Number(answer.GetQueued()), w.Number(answer.GetQueue()))
	}
	general := []kit.Fact{
		{Name: w.T("State"), Value: state, Tone: tone},
		{Name: w.T("Sent by"), Value: kind},
		{Name: w.T("Metrics every"), Value: monitoringSpan(w, answer.GetInterval().AsDuration())},
		{Name: w.T("Waits up to"), Value: monitoringSpan(w, answer.GetTimeout().AsDuration())},
		{Name: w.T("Retries for"), Value: monitoringSpan(w, answer.GetRetry().AsDuration())},
		{Name: w.T("Counters"), Value: off(answer.GetDelta(), w.T("Sent as the change since the last export"))},
		{Name: w.T("Queued"), Value: queue},
		{Name: w.T("Dropped"), Value: programsCount(w, answer.GetDropped()), Tone: core.ToneWarn},
	}
	token := w.T("Not set")
	if answer.GetToken() {
		token = w.As("state", "Set")
	}
	scrape := w.T("Off")
	if answer.GetScrape() {
		scrape = w.T("On")
	}
	scraping := []kit.Fact{
		{Name: w.T("Served"), Value: scrape},
		{Name: w.T("Who may read it"), Value: monitoringAccess(w, answer.GetAccess())},
		{Name: w.T("Address"), Value: answer.GetScrapeAt(), Code: true},
		{Name: w.T("Token"), Value: token},
	}
	resource := make([]kit.Fact, 0, len(answer.GetResource()))
	for _, attribute := range answer.GetResource() {
		resource = append(resource, kit.Fact{Name: attribute.GetKey(), Value: attribute.GetValue()})
	}
	ids := make([]kit.Fact, 0, len(answer.GetIds()))
	for _, id := range answer.GetIds() {
		ids = append(ids, kit.Fact{Name: id.GetWhat(), Value: id.GetId(), Code: true})
	}
	// Every sheet on the tab shares one name column, so the values start in one column down the whole page.
	sheets := [][]kit.Fact{general, scraping, resource, ids}
	signals := make([][]kit.Fact, 0, len(answer.GetSignals()))
	for _, signal := range answer.GetSignals() {
		signals = append(signals, monitoringSignalFacts(w, signal, answer.GetOn()))
	}
	width := kit.FactsWidth(append(sheets, signals...)...)
	parts := []m.Node{
		kit.Heading(th, w.T("Telemetry export"), off(!answer.GetOn(), answer.GetOff())),
		kit.Items(th, core.ToneError, answer.GetProblems()...),
		kit.FactsWide(general, width),
	}
	// The last test comes first, since the user who sent it looks for its outcome.
	if tested != nil {
		rows := make([]m.Node, 0, len(tested.GetTried()))
		for _, one := range tested.GetTried() {
			tone, said := core.ToneError, one.GetSaid()
			switch {
			case one.GetSkipped():
				tone = core.ToneInfo
				said = cmp.Or(said, w.T("Skipped"))
			case one.GetWent():
				tone = core.ToneGood
				said = cmp.Or(said, w.T("Went through in %s", kit.Took(one.GetTook().AsDuration())))
			}
			rows = append(rows, m.Row(m.Props{Key: one.GetSignal(), Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Dot(th, tone),
				m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(0)},
					m.Text(strings.TrimSpace(monitoringSignalTitle(w, one.GetSignal())+"  "+kit.OneLine(one.GetWhere())+"  "+one.GetProtocol()),
						kit.Line().FGColor(th.FG)),
					m.Text(kit.Clean(said), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
				)))
		}
		if len(rows) > 0 {
			parts = append(parts, kit.Part(th, w.T("Last test"), m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)))
		}
	}
	for n, signal := range answer.GetSignals() {
		parts = append(parts, kit.Part(th, monitoringSignalTitle(w, signal.GetName()), kit.FactsWide(signals[n], width)))
	}
	parts = append(parts, kit.Part(th, w.T("Scraping /metrics"), kit.FactsWide(scraping, width)))
	var attributes m.Node
	if len(resource) > 0 {
		attributes = kit.FactsWide(resource, width)
	}
	parts = append(parts, kit.Part(th, w.T("Attributes sent with every export"), attributes, kit.Items(th, core.ToneWarn, answer.GetUnsent()...)))
	if len(ids) > 0 {
		parts = append(parts, kit.Part(th, w.T("Anonymous IDs"), kit.FactsWide(ids, width)))
	}
	return kit.Scroll("monitoring", parts...)
}

// monitoringSpan returns a length of time a setting gives in words, such as 1 minute or 10 seconds, and nothing when it is not positive.
func monitoringSpan(w *lang.Language, length time.Duration) string {
	if length <= 0 {
		return ""
	}
	return w.Span(length)
}

// monitoringAccess says who may read /metrics, for the access policy the server names.
func monitoringAccess(w *lang.Language, access string) string {
	switch access {
	case "open":
		return w.T("Anyone who reaches the server")
	case "local":
		return w.T("Programs on this host, and remote scrapers with the token")
	case "token":
		return w.T("Only scrapers with the token")
	}
	return kit.OneLine(access)
}

// monitoringSignalTitle returns the title of the part that exports one signal.
func monitoringSignalTitle(w *lang.Language, name string) string {
	switch name {
	case "metrics":
		return w.T("Metrics export")
	case "logs":
		return w.T("Log export")
	case "traces":
		return w.T("Trace export")
	}
	return w.T("%s export", w.Capital(kit.OneLine(name)))
}

// monitoringSignalFacts says where one signal goes, whether it is sent, and how its deliveries went since icebath started. While the
// whole export is off, a signal that is on waits for it.
func monitoringSignalFacts(w *lang.Language, signal *monitoringv1.Signal, on bool) []kit.Fact {
	sent, tone := w.T("Sent"), core.ToneGood
	switch {
	case !signal.GetSent():
		sent, tone = w.T("Not sent"), core.ToneInfo
	case !on:
		sent, tone = w.T("On, and sent once the export is on"), core.ToneInfo
	}
	if signal.GetFailure() != "" {
		tone = core.ToneError
	}
	where := signal.GetWhere()
	if signal.GetStandard() {
		where = w.T("%s, the default local collector", where)
	}
	return []kit.Fact{
		{Name: w.T("State"), Value: sent, Tone: tone},
		{Name: w.T("Goes to"), Value: where, Code: !signal.GetStandard()},
		{Name: w.T("Protocol"), Value: strings.TrimSpace(signal.GetProtocol() + " " + signal.GetCompression())},
		{Name: w.T("Headers"), Value: strings.Join(signal.GetHeaders(), ", ")},
		{Name: w.T("Last export"), Value: programsWhen(w, programsAt(signal.GetLast()))},
		{Name: w.T("Last try"), Value: programsWhen(w, programsAt(signal.GetTried()))},
		{Name: w.T("Last failure"), Value: signal.GetFailure(), Tone: core.ToneError},
		{Name: w.T("Failed exports"), Value: programsCount(w, int64(signal.GetFailures())), Tone: core.ToneWarn},
		{Name: w.T("Accepted"), Value: programsCount(w, signal.GetTaken())},
		{Name: w.T("Refused"), Value: programsCount(w, signal.GetRefused()), Tone: core.ToneWarn},
		{Name: w.T("Lost"), Value: programsCount(w, signal.GetLost()), Tone: core.ToneError},
	}
}
