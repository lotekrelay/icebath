package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	statusv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/status/v1/statusv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// systemView shows the installation status report at the depth the user picks, and the server's live health.
func systemView() View {
	return View{
		Target: "system", Title: "System status",
		About: "Read the installation status report, check the server's live health, and copy the report with secrets hidden",
		Group: GroupSystem, Words: "status report installation health memory disk dump support",
		Render: func(open Open) m.Node { return systemPage(open) },
	}
}

// The system view's tabs: the report at each depth, and the server's live health.
const (
	systemBrief  = "brief"
	systemFull   = "full"
	systemDeep   = "deep"
	systemHealth = "health"
)

// systemArgs is what an argument to the system view asks for, with the same words as /system.
type systemArgs struct {
	// tab is the tab to open
	tab string
	// section is the section the report keeps, by its name or its title
	section string
	// dump shows the report as text, and keys shows the first and last characters of keys in it
	dump, keys bool
}

// systemAsked reads what an argument to the system view asks for: all, full or deep, a section, or dump with keys.
func systemAsked(argument string) systemArgs {
	asked := systemArgs{tab: systemBrief}
	words := strings.Fields(argument)
	if len(words) > 0 && strings.EqualFold(words[0], "dump") {
		asked.dump = true
		asked.keys = len(words) > 1 && strings.EqualFold(words[1], "keys")
		return asked
	}
	var named []string
	for _, word := range words {
		switch strings.ToLower(word) {
		case "all", "full":
			if asked.tab != systemDeep {
				asked.tab = systemFull
			}
		case "deep":
			asked.tab = systemDeep
		case "health":
			asked.tab = systemHealth
		default:
			named = append(named, word)
		}
	}
	asked.section = strings.Join(named, " ")
	if asked.section != "" && asked.tab == systemBrief {
		asked.tab = systemFull
	}
	return asked
}

// systemDepth returns the report depth a tab shows.
func systemDepth(tab string) statusv1.Depth {
	switch tab {
	case systemFull:
		return statusv1.Depth_DEPTH_FULL
	case systemDeep:
		return statusv1.Depth_DEPTH_DEEP
	}
	return statusv1.Depth_DEPTH_UNSPECIFIED
}

// systemTone returns the tone for a row mark, and whether the row has a mark at all.
func systemTone(mark statusv1.Mark) (core.Tone, bool) {
	switch mark {
	case statusv1.Mark_MARK_GOOD:
		return core.ToneGood, true
	case statusv1.Mark_MARK_OFF:
		return core.ToneInfo, true
	case statusv1.Mark_MARK_WARN:
		return core.ToneWarn, true
	case statusv1.Mark_MARK_BAD:
		return core.ToneError, true
	}
	return core.ToneInfo, false
}

// systemWidth returns how wide the label column of rows is drawn: the widest label with its indent, at most systemLabels cells.
func systemWidth(rows []*statusv1.Row, depth int) int {
	width := 0
	for _, row := range rows {
		if label := kit.OneLine(row.GetLabel()); label != "" {
			width = max(width, m.StringWidth(label)+2*depth)
		}
		width = max(width, systemWidth(row.GetRows(), depth+1))
	}
	return min(width, systemLabels)
}

// systemLabels is the upper limit for the report's label column width. A longer label wraps within it.
const systemLabels = 24

// systemRows draws report rows under each other: each with its mark, its label and its value, then its notes, then its own rows
// indented under it.
func systemRows(th m.Theme, rows []*statusv1.Row, depth, width int, key string) []m.Node {
	var nodes []m.Node
	for n, row := range rows {
		id := key + "/" + strconv.Itoa(n)
		tone, marked := systemTone(row.GetMark())
		var mark m.Node = m.Text(" ", m.NewStyle().W(1).Fixed())
		if marked {
			mark = kit.Dot(th, tone)
		}
		ink := th.FG
		if row.GetMark() == statusv1.Mark_MARK_OFF {
			ink = th.FGSecondary
		}
		cells := []m.Node{mark}
		indent := 2*depth + 2
		if label := kit.OneLine(row.GetLabel()); label != "" {
			cells = append(cells, m.Text(label, m.NewStyle().W(max(1, width-2*depth)).Fixed().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
			indent = width + 3
		}
		cells = append(cells, m.Text(kit.Clean(row.GetValue()), m.NewStyle().Flex(1).MinW(0).FGColor(ink).WrapMode(m.WrapWord)))
		nodes = append(nodes, m.Row(m.Props{Key: id, Style: m.NewStyle().WPct(100).GapAll(1).PadTRBL(0, 0, 0, 2*depth)}, cells...))
		for k, note := range row.GetNotes() {
			if strings.TrimSpace(note) == "" {
				continue
			}
			nodes = append(nodes, m.Box(m.Props{Key: id + "/note/" + strconv.Itoa(k), Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, indent)},
				m.Text(kit.Clean(note), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord))))
		}
		nodes = append(nodes, systemRows(th, row.GetRows(), depth+1, width, id)...)
	}
	return nodes
}

// systemSection draws one section of the report: its title, and its rows under it with their labels width cells wide, so the values of
// every section line up.
func systemSection(th m.Theme, w *lang.Language, section *statusv1.Section, width int) m.Node {
	key := "section:" + section.GetName()
	head := []m.Node{kit.Title(th, kit.OneLine(cmp.Or(section.GetTitle(), section.GetName())))}
	if section.GetClient() {
		head = append(head, m.Text(w.T("from this client"), kit.Line().FGColor(kit.Faint(th))))
	}
	rows := systemRows(th, section.GetRows(), 0, width, key)
	if len(rows) == 0 {
		rows = append(rows, kit.Quiet(th, w.T("This section has nothing to report.")))
	}
	return m.Col(m.Props{Key: key, Style: m.NewStyle().WPct(100)},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)}, head...),
		m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...),
	)
}

// systemPage draws the status report in a tab for each depth and the server's live health in its own tab, and copies the report as
// text.
var systemPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clipboard := m.UseClipboard(c)
	asked := m.UseMemo(c, func() systemArgs { return systemAsked(open.Argument) }, m.OnMount)
	tab, setTab := m.UseState(c, asked.tab)
	section, setSection := m.UseState(c, asked.section)
	hidden, setHidden := m.UseState(c, false)

	// dump builds the report as text on the server, with the first and last characters of keys when keys is set.
	dump := func(ctx context.Context, keys bool) (string, error) {
		return core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
			answer, err := statusv1connect.NewStatusServiceClient(conn).Dump(ctx, &statusv1.DumpRequest{Keys: keys})
			return answer.GetText(), err
		})
	}
	copyHidden := func() {
		run.Do(w.T("System status"), func(ctx context.Context, _ core.Conn) error {
			text, err := dump(ctx, false)
			if err == nil {
				clipboard.Copy(text)
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("System status"), Key: "system-copy",
					Text: w.T("Copied report to clipboard. Keys and passwords show only as set, and other secrets are masked.")})
			}
			return err
		})
	}
	copyKeys := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Copy the report with key ends?"), Action: w.T("Copy"), Close: close,
				About: w.T("Keys show their first and last four characters, so share it only with someone you trust."),
				Run: func(ctx context.Context) error {
					text, err := dump(ctx, true)
					if err == nil {
						clipboard.Copy(text)
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("System status"), Key: "system-copy",
							Text: w.T("Copied report to clipboard with the first and last four characters of each key.")})
					}
					return err
				}})
		})
	}
	showText := func(keys bool) {
		run.Do(w.T("System status"), func(ctx context.Context, _ core.Conn) error {
			text, err := dump(ctx, keys)
			if err == nil {
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Status report as text"), Text: text, Close: close})
				})
			}
			return err
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		switch {
		case asked.dump && asked.keys:
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Show the report with key ends?"), Action: w.T("Show"), Close: close,
					About: w.T("Keys show their first and last four characters, so share it only with someone you trust."),
					Run: func(context.Context) error {
						showText(true)
						return nil
					}})
			})
		case asked.dump:
			showText(false)
		}
		return nil
	}, m.OnMount)

	page := kit.PageProps{
		Title: w.T("System status"), Close: open.Close, Busy: run.Busy, Tab: tab, OnTab: setTab,
		Tabs: []kit.Tab{{ID: systemBrief, Title: w.T("Brief")}, {ID: systemFull, Title: w.T("Full")}, {ID: systemDeep, Title: w.T("Deep")},
			{ID: systemHealth, Title: w.T("Health")}},
	}
	lead := []kit.Action{
		{Key: "c", Title: w.T("copy"), Run: copyHidden},
		{Key: "o", Title: w.T("read as text"), Run: func() { showText(false) }},
	}
	tail := []kit.Action{
		{Key: "C", Title: w.T("copy with key ends"), Run: copyKeys},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("status") }},
	}
	if tab == systemHealth {
		return systemHealthTab(systemTabProps{page: page, lead: lead, tail: tail})
	}
	return systemReport(systemTabProps{page: page, lead: lead, tail: tail, depth: systemDepth(tab), section: section, hidden: hidden,
		setSection: setSection, setHidden: setHidden})
})

// systemTabProps give each tab in the system view its frame, its actions and the report settings.
type systemTabProps struct {
	// page is the frame the tab draws itself in, and lead and tail are the actions before and after its own
	page       kit.PageProps
	lead, tail []kit.Action
	// depth is the depth of the report, section the section it keeps, and hidden masks its secrets completely
	depth   statusv1.Depth
	section string
	hidden  bool
	// setSection and setHidden change the section and the masking
	setSection func(string)
	setHidden  func(bool)
}

// systemReport draws the status report at one depth: each section with its rows, and what the report left out.
var systemReport = m.Component(func(c *m.Ctx, p systemTabProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	report := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*statusv1.ReportResponse, error) {
		return statusv1connect.NewStatusServiceClient(conn).Report(ctx, &statusv1.ReportRequest{Depth: p.depth, Section: p.section, Hidden: p.hidden})
	}, nil, p.depth, p.section, p.hidden)
	known := m.UseRef[[]*statusv1.Section](c, nil)
	if p.section == "" && len(report.Value.GetSections()) > 0 {
		known.Current = report.Value.GetSections()
	}

	pickSection := func() {
		options := []kit.Option{{Value: "", Title: w.T("Every section")}}
		for _, section := range known.Current {
			badge := ""
			if section.GetClient() {
				badge = w.T("this client")
			}
			// The picker shows a section's name, the word for /system, only where it differs from the title.
			title, about := kit.OneLine(cmp.Or(section.GetTitle(), section.GetName())), section.GetName()
			if strings.EqualFold(title, about) {
				about = ""
			}
			options = append(options, kit.Option{Value: section.GetName(), Title: title, About: about, Badge: badge})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Show which section?"), Options: options, Current: p.section, Custom: true, Close: close,
				Submit: func(_ context.Context, value string) error {
					p.setSection(value)
					return nil
				}})
		})
	}
	hideTitle := w.T("hide secrets")
	if p.hidden {
		hideTitle = w.T("show key ends")
	}
	own := []kit.Action{
		{Key: "p", Title: w.T("section"), Run: pickSection},
		{Key: "space", Title: hideTitle, Run: func() { p.setHidden(!p.hidden) }},
		{Key: "R", Title: w.T("refresh"), Run: report.Reload},
	}
	if p.section != "" {
		own = append(own, kit.Action{Key: "x", Title: w.T("every section"), Run: func() { p.setSection("") }})
	}
	page := p.page
	page.Actions = append(append(append([]kit.Action(nil), p.lead...), own...), p.tail...)
	page.Busy = page.Busy || report.Loading && report.Ready
	if read := kit.At(report.Value.GetRead()); !read.IsZero() {
		page.Note = w.T("updated %s", kit.Since(w, read))
	}
	if p.section != "" {
		page.Note = strings.TrimSpace(w.T("section %s", p.section) + "  " + page.Note)
	}

	sections := report.Value.GetSections()
	if len(sections) == 0 {
		empty := kit.EmptyProps{Loading: !report.Ready && report.Problem == "", Problem: report.Problem, Title: w.T("The report is blank"),
			About: w.T("This report has no sections.")}
		if p.section != "" {
			empty.Title = w.T("No section is called %s", p.section)
			empty.About = w.T("Pick another section, or show every section.")
			empty.Action = &kit.Action{Title: w.T("Show every section"), Run: func() { p.setSection("") }}
		}
		return kit.Page(page, kit.Empty(empty))
	}
	nodes := make([]m.Node, 0, len(sections)+2)
	if report.Problem != "" {
		nodes = append(nodes, m.Text(report.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	width := 0
	for _, section := range sections {
		width = max(width, systemWidth(section.GetRows(), 0))
	}
	for _, section := range sections {
		nodes = append(nodes, systemSection(th, w, section, width))
	}
	if late, broken := int(report.Value.GetLate()), int(report.Value.GetBroken()); late+broken > 0 {
		var left []string
		if said := report.Value.GetLeft(); said != "" {
			left = append(left, said)
		} else {
			if late > 0 {
				left = append(left, w.N(late, "%d section timed out and was skipped.", "%d sections timed out and were skipped.", late))
			}
			if broken > 0 {
				left = append(left, w.N(broken, "%d section failed and was skipped.", "%d sections failed and were skipped.", broken))
			}
		}
		nodes = append(nodes, kit.Part(th, w.T("Skipped"), kit.Items(th, core.ToneWarn, left...)))
	}
	return kit.Page(page, kit.Scroll("system-report", nodes...))
})

// systemPressure returns the word and the tone for a memory or disk pressure the server reports, in the words its status report uses.
func systemPressure(w *lang.Language, pressure string) (string, core.Tone) {
	switch pressure {
	case "ok":
		return w.As("state", "OK"), core.ToneGood
	case "elevated":
		return w.T("Elevated"), core.ToneWarn
	case "critical":
		return w.T("Critical"), core.ToneError
	case "":
		return "", core.ToneInfo
	}
	return w.T("Unknown"), core.ToneInfo
}

// systemLifecycle returns the word and the tone for the lifecycle state of the server.
func systemLifecycle(w *lang.Language, state string) (string, core.Tone) {
	switch state {
	case "starting":
		return w.T("Starting"), core.ToneInfo
	case "running":
		return w.T("Running"), core.ToneGood
	case "draining":
		return w.T("Finishing its work before it stops"), core.ToneWarn
	}
	return w.Capital(state), core.ToneInfo
}

// systemPlatform returns the word and the tone for the state of a chat app connection.
func systemPlatform(w *lang.Language, state string) (string, core.Tone) {
	switch state {
	case "connected":
		return w.T("connected"), core.ToneGood
	case "connecting":
		return w.T("connecting"), core.ToneInfo
	case "retrying":
		return w.T("retrying"), core.ToneWarn
	case "fatal":
		return w.T("failed"), core.ToneError
	case "paused":
		return w.T("paused"), core.ToneInfo
	case "disabled":
		return w.T("turned off"), core.ToneInfo
	}
	return w.T("unknown"), core.ToneInfo
}

// systemDelivered returns the word for how the last status report delivery went.
func systemDelivered(w *lang.Language, outcome string) string {
	switch outcome {
	case "stored":
		return w.T("delivered")
	case "throttled":
		return w.T("held back by the receiver")
	case "rejected":
		return w.T("rejected by the receiver")
	case "failed":
		return w.T("failed")
	case "refused":
		return w.T("refused")
	}
	return outcome
}

// systemMegabytes returns a size the server gives in whole mebibytes, in the window's language, or nothing when the size is zero.
func systemMegabytes(w *lang.Language, mb int64) string {
	if mb <= 0 {
		return ""
	}
	return w.Size(float64(mb) * (1 << 20))
}

// systemStall says how much of the time tasks waited for a resource over the last 10 seconds and the last minute.
func systemStall(w *lang.Language, avg10, avg60 float64) string {
	return w.T("%s%% of the last 10 seconds, %s%% of the last minute", w.Number(avg10), w.Number(avg60))
}

// systemHealthTab draws the server's live health: its state, its memory and its disk, its chat app connections and its status report
// delivery. It reads the health again every 15 seconds while it shows.
var systemHealthTab = m.Component(func(c *m.Ctx, p systemTabProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	health := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*statusv1.HealthResponse, error) {
		return statusv1connect.NewStatusServiceClient(conn).Health(ctx, &statusv1.HealthRequest{})
	}, nil)
	m.UseInterval(c, 15*time.Second, health.Reload)
	page := p.page
	page.Actions = append(append(append([]kit.Action(nil), p.lead...), kit.Action{Key: "R", Title: w.T("refresh"), Run: health.Reload}),
		p.tail...)
	page.Busy = page.Busy || health.Loading && health.Ready
	if !health.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: health.Problem == "", Problem: health.Problem}))
	}
	h := health.Value
	state, stateTone := systemLifecycle(w, h.GetState())
	if !h.GetRunning() {
		state, stateTone = w.T("Not answering"), core.ToneError
	}
	stateFacts := []kit.Fact{
		{Name: w.T("State"), Value: state, Tone: stateTone},
		{Name: w.T("Last stop"), Value: h.GetExitReason(), Tone: core.ToneWarn, Code: true},
	}

	mem := h.GetMemory()
	pressure, pressureTone := systemPressure(w, mem.GetPressure())
	system := ""
	var used float64
	if total, free := mem.GetSystemTotalMb(), mem.GetSystemAvailableMb(); total > 0 {
		system = w.T("%s free of %s", systemMegabytes(w, free), systemMegabytes(w, total))
		used = float64(total-free) / float64(total)
	}
	memFacts := []kit.Fact{
		{Name: w.T("Pressure"), Value: pressure, Tone: pressureTone},
		{Name: w.T("Used by icebath"), Value: systemMegabytes(w, mem.GetResidentMb())},
		{Name: w.T("This computer"), Value: system},
		{Name: w.T("Swap in use"), Value: systemMegabytes(w, mem.GetSwapUsedMb())},
		{Name: w.T("Measured"), Value: kit.Since(w, kit.At(mem.GetSampledAt()))},
	}
	if stall := mem.GetMemoryStall(); stall != nil {
		memFacts = append(memFacts,
			kit.Fact{Name: w.T("Memory waits, some tasks"), Value: systemStall(w, stall.GetSomeAvg10(), stall.GetSomeAvg60())},
			kit.Fact{Name: w.T("Memory waits, all tasks"), Value: systemStall(w, stall.GetFullAvg10(), stall.GetFullAvg60())})
	}
	if stall := mem.GetIoStall(); stall != nil {
		memFacts = append(memFacts,
			kit.Fact{Name: w.T("Disk waits, some tasks"), Value: systemStall(w, stall.GetSomeAvg10(), stall.GetSomeAvg60())},
			kit.Fact{Name: w.T("Disk waits, all tasks"), Value: systemStall(w, stall.GetFullAvg10(), stall.GetFullAvg60())})
	}
	var before []string
	if mem.GetLastBootUnclean() {
		before = append(before, w.T("The server's previous run ended without a clean shutdown."))
	}
	if mem.GetLastBootSuspectedOom() {
		before = append(before, w.T("The previous run probably ran out of memory."))
	}
	if mem.GetLastBootWatchdogExit() {
		before = append(before, w.T("The watchdog stopped the previous run."))
	}
	if mem.GetLastBootMemoryStarved() {
		before = append(before, w.T("The previous run was short of memory."))
	}
	switch mem.GetLastBootOomKill() {
	case "cgroup":
		before = append(before, w.T("The kernel stopped a process for lack of memory in this control group when the previous run ended."))
	case "host":
		before = append(before, w.T("The kernel stopped a process for lack of memory on this host when the previous run ended."))
	case "":
	default:
		before = append(before, w.T("The kernel stopped a process for lack of memory when the previous run ended."))
	}
	var meter m.Node
	if used > 0 {
		meter = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)}, kit.Meter(th, used, 24),
			m.Text(w.T("%s%% in use", w.Number(int(used*100+0.5))), kit.Line().FGColor(th.FGSecondary)))
	}

	disk := h.GetDisk()
	diskPressure, diskTone := systemPressure(w, disk.GetPressure())
	free := ""
	if disk.GetTotalMb() > 0 {
		free = w.T("%s free of %s", systemMegabytes(w, disk.GetFreeMb()), systemMegabytes(w, disk.GetTotalMb()))
	}
	var diskMeter m.Node
	if share := disk.GetUsedPercent(); share > 0 {
		diskMeter = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)}, kit.Meter(th, share/100, 24),
			m.Text(w.T("%s%% in use", w.Number(int(share+0.5))), kit.Line().FGColor(th.FGSecondary)))
	}
	diskFacts := []kit.Fact{
		{Name: w.T("Pressure"), Value: diskPressure, Tone: diskTone},
		{Name: w.T("Space"), Value: free},
	}
	reportFacts, reportNote := systemReporting(w, h.GetReport())
	// The tab's sheets share one name column, so their values start in one place.
	wide := kit.FactsWidth(stateFacts, memFacts, diskFacts, reportFacts)
	nodes := []m.Node{
		kit.Heading(th, w.T("This server"), cmp.Or(h.GetVersion(), w.T("A development build"))),
		kit.FactsWide(stateFacts, wide),
	}
	if health.Problem != "" {
		nodes = append(nodes, m.Text(health.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	nodes = append(nodes,
		kit.Part(th, w.As("computer", "Memory"), meter, kit.FactsWide(memFacts, wide), kit.Items(th, core.ToneWarn, before...)),
		kit.Part(th, w.T("Disk with the settings folder"), diskMeter, kit.FactsWide(diskFacts, wide)))

	if platforms := h.GetPlatforms(); len(platforms) > 0 {
		rows := make([]m.Node, 0, len(platforms)*2)
		for _, platform := range platforms {
			word, tone := systemPlatform(w, platform.GetState())
			cells := []m.Node{kit.Dot(th, tone), m.Text(kit.OneLine(platform.GetKey()), kit.Line().FGColor(th.FG).Shrink(1).MinW(8)),
				m.Text(word, kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0))}
			if platform.GetNeedsAttention() {
				cells = append(cells, m.Text(w.T("needs attention"), kit.Line().FGColor(th.Warning)))
			}
			rows = append(rows, m.Row(m.Props{Key: platform.GetKey(), Style: m.NewStyle().WPct(100).GapAll(1)}, cells...))
			var said []string
			if text := kit.OneLine(cmp.Or(platform.GetErrorMessage(), platform.GetErrorCode())); text != "" {
				said = append(said, text)
			}
			if since := kit.At(platform.GetRetryingSince()); !since.IsZero() {
				said = append(said, w.T("Retrying since %s.", w.When(since)))
			}
			if len(said) > 0 {
				rows = append(rows, m.Box(m.Props{Key: platform.GetKey() + "/said", Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2)},
					m.Text(strings.Join(said, " "), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord))))
			}
		}
		rows = append(rows, kit.Buttons("system-chats", kit.Action{Title: w.T("open chat apps"), Run: func() { nav.Open("chatapps", "") }}))
		nodes = append(nodes, kit.Part(th, w.T("Chat apps"), m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)))
	}

	if reportFacts != nil {
		nodes = append(nodes, kit.Part(th, w.T("Status reports"), kit.FactsWide(reportFacts, wide), kit.Quiet(th, reportNote)))
	}
	return kit.Page(page, kit.Scroll("system-health", nodes...))
})

// systemReporting returns the sheet about status report delivery and the server's note about it. The sheet is nil when the server
// sent nothing about report delivery.
func systemReporting(w *lang.Language, report *statusv1.ReportDelivery) ([]kit.Fact, string) {
	if report == nil {
		return nil, ""
	}
	last := w.Capital(systemDelivered(w, report.GetOutcome()))
	if code := report.GetStatusCode(); code > 0 && last != "" {
		last = w.T("%s, answered with %d", last, code)
	}
	sender := ""
	if report.GetEnabled() {
		sender = w.T("Another process")
		if report.GetSender() {
			sender = w.T("This server")
		}
	}
	every := ""
	if span := report.GetInterval().AsDuration(); span > 0 {
		every = kit.Took(span)
	}
	seq := ""
	if report.GetSeq() > 0 {
		seq = w.Number(report.GetSeq())
	}
	return []kit.Fact{
		{Name: w.As("noun", "Sending"), Value: w.OnOff(report.GetEnabled())},
		{Name: w.T("Sent by"), Value: sender},
		{Name: w.T("Last report"), Value: last},
		{Name: w.T("Last sent"), Value: kit.Since(w, kit.At(report.GetLastAt()))},
		{Name: w.As("time", "Next"), Value: systemNext(w, kit.At(report.GetNextAt()))},
		{Name: w.T("Every"), Value: every},
		{Name: w.T("Report number"), Value: seq},
		{Name: w.T("Server run"), Value: report.GetBootId(), Code: true},
	}, report.GetNote()
}

// systemNext returns when something is due, in the window's language, or nothing when at is zero.
func systemNext(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return w.When(at)
}
