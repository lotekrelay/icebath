package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	debugv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/debug/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/debug/v1/debugv1connect"
	diagnosticsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/diagnostics/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/diagnostics/v1/diagnosticsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// debugView shows the diagnostic report a user shares with support, the pastes it went to, and the server's memory and CPU profiles.
func debugView() View {
	return View{
		Target: "debug", Also: []string{"heapdump", "cpuprofile"}, Title: "Debug reports",
		About: "Prepare a diagnostic report, see exactly what it sends, share it with support, and write memory and CPU profiles",
		Group: GroupSystem, Words: "support share paste diagnostics heapdump heap dump cpuprofile cpu profile pprof",
		Render: func(open Open) m.Node { return debugPage(open) },
	}
}

// The debug view's tabs: the summary, the full report, the pastes still online, and the memory and CPU profiles.
const (
	debugSummary  = "summary"
	debugFull     = "full"
	debugShared   = "shared"
	debugProfiles = "profiles"
)

// debugFresh is how long a collected report can still be shared: its token lasts 15 minutes, and the view collects again a minute
// before.
const debugFresh = 14 * time.Minute

// debugLinesMost bounds the log lines a report takes from each log.
const debugLinesMost = 5000

// debugArgs is what an argument to the debug view asks for, with the same words as /debug.
type debugArgs struct {
	// profile is the profile an "@profile" word gives
	profile string
	// tab is the tab to open, and lines how many log lines the report takes from each log
	tab   string
	lines int
	// share asks to share the summary once it is ready, and preview opens the full report to read
	share, preview bool
	// write is the profile to write once the profiles tab opens: "heap" for a heap dump, "cpu" for a CPU profile
	write string
	// remove are the paste addresses to delete
	remove []string
}

// debugAsked reads what an argument to the debug view asks for: an "@profile" word, then full with a count of lines, local, share,
// pending, delete with addresses, profiles, or heapdump and cpuprofile to write that profile.
func debugAsked(argument string) debugArgs {
	asked := debugArgs{tab: debugSummary}
	words := strings.Fields(argument)
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) > 0 {
		switch strings.ToLower(words[0]) {
		case "share":
			asked.share = true
			return asked
		case "pending", "pastes":
			asked.tab = debugShared
			return asked
		case "delete":
			asked.tab, asked.remove = debugShared, words[1:]
			return asked
		case "profiles", "dumps":
			asked.tab = debugProfiles
			return asked
		case "heapdump", "heap":
			asked.tab, asked.write = debugProfiles, "heap"
			return asked
		case "cpuprofile", "cpu":
			asked.tab, asked.write = debugProfiles, "cpu"
			return asked
		case "local":
			asked.tab, asked.preview, words = debugFull, true, words[1:]
		}
	}
	for _, word := range words {
		if strings.EqualFold(word, "full") {
			asked.tab = debugFull
			continue
		}
		if n, err := strconv.Atoi(word); err == nil && n > 0 {
			asked.lines = min(n, debugLinesMost)
		}
	}
	return asked
}

// debugNamed returns the argument with an alias's word put first, after an "@profile" word, so /heapdump opens the view like /debug
// heapdump.
func debugNamed(name, argument string) string {
	switch strings.ToLower(name) {
	case "heapdump", "cpuprofile":
	default:
		return argument
	}
	profile, rest := desktopSplit(argument)
	named := strings.TrimSpace(name + " " + rest)
	if profile != "" {
		named = "@" + profile + " " + named
	}
	return named
}

// debugUntil returns when a paste goes offline, in the window's language: the time of day for today, and the date and time otherwise.
func debugUntil(w *lang.Language, at time.Time) string {
	now := time.Now()
	local := at.In(now.Location())
	if local.Year() == now.Year() && local.YearDay() == now.YearDay() {
		return w.Clock(local)
	}
	return w.When(local)
}

// debugTrigger returns the words for what made the server write a memory dump, and the tone for the dump in the list.
func debugTrigger(w *lang.Language, trigger diagnosticsv1.Trigger) (string, core.Tone) {
	switch trigger {
	case diagnosticsv1.Trigger_TRIGGER_HIGH:
		return w.T("high memory use"), core.ToneWarn
	case diagnosticsv1.Trigger_TRIGGER_LAST:
		return w.T("shutdown near the memory limit"), core.ToneError
	}
	return w.T("on request"), core.ToneInfo
}

// debugPage draws the debug view's tabs and keeps what they share: the tab, the full report's log lines and attachments, and the
// last share.
var debugPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	asked := m.UseMemo(c, func() debugArgs { return debugAsked(debugNamed(open.Name, open.Argument)) }, m.OnMount)
	tab, setTab := m.UseState(c, asked.tab)
	lines, setLines := m.UseState(c, asked.lines)
	alone, setAlone := m.UseState(c, false)
	shared, setShared := m.UseState(c, (*debugv1.ShareResponse)(nil))
	pending, setPending := m.UseState(c, asked)
	page := kit.PageProps{
		Title: w.T("Debug reports"), Close: open.Close, Tab: tab, OnTab: setTab,
		Tabs: []kit.Tab{{ID: debugSummary, Title: w.T("Summary")}, {ID: debugFull, Title: w.T("Full report")},
			{ID: debugShared, Title: w.T("Shared")}, {ID: debugProfiles, Title: w.T("Profiles")}},
	}
	consume := func() { setPending(debugArgs{profile: asked.profile}) }
	switch tab {
	case debugShared:
		return debugSharedTab(debugTabProps{page: page, profile: asked.profile, shared: shared, remove: pending.remove, consume: consume,
			summary: func() { setTab(debugSummary) }})
	case debugProfiles:
		return debugProfilesTab(debugTabProps{page: page, write: pending.write, consume: consume})
	}
	return debugReport(debugTabProps{page: page, profile: asked.profile, full: tab == debugFull, lines: lines, alone: alone,
		setLines: setLines, setAlone: setAlone, share: pending.share && tab == debugSummary, preview: pending.preview && tab == debugFull,
		consume: consume, shared: shared, hear: func(answer *debugv1.ShareResponse) {
			setShared(answer)
			setTab(debugShared)
		}})
})

// debugTabProps give each tab in the debug view its frame and its settings.
type debugTabProps struct {
	// page is the frame the tab draws itself in
	page kit.PageProps
	// profile is the profile the reports are about, or empty when it is the window's profile
	profile string
	// full collects the full report instead of the summary, lines is how many log lines it takes from each log, and alone leaves out
	// the full logs
	full  bool
	lines int
	alone bool
	// setLines and setAlone change the log lines and the attachments
	setLines func(int)
	setAlone func(bool)
	// share and preview ask to share or to read the report once it is ready, remove are pastes to delete, and consume says the tab
	// acted on them
	share, preview bool
	remove         []string
	consume        func()
	// shared is the last share, hear takes a share that worked, and summary opens the summary tab
	shared  *debugv1.ShareResponse
	hear    func(*debugv1.ShareResponse)
	summary func()
	// write is the profile the profiles tab writes once it opens, "heap" or "cpu"
	write string
}

// debugCollected is a report the server collected, with the time it arrived.
type debugCollected struct {
	// report is the report, with the token that shares it
	report *debugv1.CollectResponse
	// at is when it arrived
	at time.Time
}

// debugReport draws the summary or the full report: where it goes, its parts and their sizes, and its start. It shares the report
// only after the user saw the server's notice and agreed.
var debugReport = m.Component(func(c *m.Ctx, p debugTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clipboard := m.UseClipboard(c)
	used := m.UseRef(c, "")
	collect := func(ctx context.Context, conn core.Conn) (*debugv1.CollectResponse, error) {
		return debugv1connect.NewDebugServiceClient(conn).Collect(ctx, &debugv1.CollectRequest{Profile: p.profile, Lines: int32(p.lines),
			Alone: p.full && p.alone, Full: p.full, RequestId: uuid.NewString()})
	}
	collected := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (debugCollected, error) {
		report, err := collect(ctx, conn)
		return debugCollected{report: report, at: time.Now()}, err
	}, nil, p.full, p.lines, p.alone, p.profile)
	report := collected.Value.report
	parts := report.GetParts()

	// pick acts on one part of the report: at once for a report with a single part, and on the part the user picks otherwise. every
	// offers all parts together as well.
	pick := func(title string, every bool, act func(title, text string)) {
		if len(parts) == 1 {
			act(kit.OneLine(parts[0].GetTitle()), parts[0].GetText())
			return
		}
		var options []kit.Option
		if every {
			options = append(options, kit.Option{Value: "all", Title: w.T("Every part")})
		}
		for n, part := range parts {
			options = append(options, kit.Option{Value: strconv.Itoa(n), Title: kit.OneLine(part.GetTitle()), Badge: w.Size(float64(len(part.GetText())))})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: title, Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					if value == "all" {
						var texts []string
						for _, part := range parts {
							texts = append(texts, "# "+kit.OneLine(part.GetTitle())+"\n\n"+part.GetText())
						}
						act(w.T("Every part"), strings.Join(texts, "\n\n"))
						return nil
					}
					if n, err := strconv.Atoi(value); err == nil && n >= 0 && n < len(parts) {
						act(kit.OneLine(parts[n].GetTitle()), parts[n].GetText())
					}
					return nil
				}})
		})
	}
	read := func() {
		pick(w.T("Read which part?"), false, func(title, text string) {
			nav.Ask(func(close func()) m.Node { return kit.Show(kit.ShowProps{Title: title, Text: text, Close: close}) })
		})
	}
	copyText := func() {
		pick(w.T("Copy which part?"), true, func(title, text string) {
			clipboard.Copy(text)
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Debug reports"), Key: "debug-copy",
				Text: w.T("Copied %s to clipboard. Nothing was uploaded.", title)})
		})
	}
	share := func() {
		if report == nil {
			return
		}
		sent := []string{w.T("These parts go to a paste service on the internet:")}
		for _, part := range parts {
			sent = append(sent, w.T("%s, %s", kit.OneLine(part.GetTitle()), w.Size(float64(len(part.GetText())))))
		}
		title := w.T("Share the debug summary?")
		if p.full {
			title = w.T("Share the full debug report?")
		}
		at, token := collected.Value.at, report.GetToken()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, Detail: strings.Join(sent, "\n"), About: kit.Clean(report.GetNotice()),
				Action: w.T("Share"), Close: close,
				Run: func(ctx context.Context) error {
					if time.Since(at) > debugFresh || used.Current == token {
						again, err := core.Call(app, func(_ context.Context, conn core.Conn) (*debugv1.CollectResponse, error) { return collect(ctx, conn) })
						if err != nil {
							return err
						}
						token = again.GetToken()
					}
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*debugv1.ShareResponse, error) {
						return debugv1connect.NewDebugServiceClient(conn).Share(ctx, &debugv1.ShareRequest{Profile: p.profile, Token: token,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					used.Current = token
					for _, failure := range answer.GetFailures() {
						app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Debug reports"), Text: kit.OneLine(failure)})
					}
					collected.Reload()
					p.hear(answer)
					return nil
				}})
		})
	}
	setLines := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Log lines in the report"), Value: strconv.Itoa(p.lines), Hint: "0", Action: w.T("Collect"),
				About: w.T("How many of the last lines in each log the report takes, at most 5000. Zero takes the number the debug settings give."),
				Close: close,
				Submit: func(_ context.Context, typed string) error {
					n, err := strconv.Atoi(strings.TrimSpace(typed))
					if err != nil || n < 0 || n > debugLinesMost {
						return errors.New(w.T("Type a whole number from 0 to 5000."))
					}
					p.setLines(n)
					return nil
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if report == nil || !p.share && !p.preview {
			return nil
		}
		p.consume()
		if p.share {
			share()
		} else {
			read()
		}
		return nil
	}, report != nil, p.share, p.preview)

	ready := report != nil
	actions := []kit.Action{
		{Key: "p", Title: w.T("share"), Main: true, Off: off(!ready, w.T("The report is not ready yet.")), Run: share},
		{Key: "o", Title: w.T("read"), Off: off(!ready, w.T("The report is not ready yet.")), Run: read},
		{Key: "c", Title: w.T("copy"), Off: off(!ready, w.T("The report is not ready yet.")), Run: copyText},
		{Key: "l", Title: w.T("log lines"), Run: setLines},
	}
	if p.full {
		title := w.T("leave out full logs")
		if p.alone {
			title = w.T("attach full logs")
		}
		actions = append(actions, kit.Action{Key: "space", Title: title, Run: func() { p.setAlone(!p.alone) }})
	}
	actions = append(actions,
		kit.Action{Key: "R", Title: w.T("refresh"), Run: collected.Reload},
		kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("debug") }})
	page := p.page
	page.Actions = actions
	page.Busy = collected.Loading && collected.Ready
	page.Note = w.T("sent only when you share it")
	if !ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: collected.Problem == "", Problem: collected.Problem,
			Action: &kit.Action{Title: w.T("Try again"), Run: collected.Reload}}))
	}

	heading, about := w.T("Debug summary"), w.T("Versions, the names icebath ships, setting names and error counts. It never contains log lines or message text.")
	if report.GetFull() {
		heading, about = w.T("Full debug report"), w.T("The masked report with setup details and recent logs, with each full log as a part of its own.")
	}
	total, column := 0, 0
	for _, part := range parts {
		column = max(column, m.StringWidth(kit.OneLine(part.GetTitle())))
	}
	column = min(column, 32)
	rows := make([]m.Node, 0, len(parts))
	for n, part := range parts {
		size := len(part.GetText())
		total += size
		count := strings.Count(part.GetText(), "\n")
		rows = append(rows, m.Row(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100).GapAll(2)},
			m.Text(kit.OneLine(part.GetTitle()), kit.Line().FGColor(th.FG).W(column).Shrink(1).MinW(8)),
			m.Text(w.N(count, "%s line", "%s lines", w.Number(count)), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			m.Text(w.Size(float64(size)), kit.Line().FGColor(th.FGSecondary))))
	}
	logLines := w.T("As the debug settings say")
	if p.lines > 0 {
		logLines = w.Number(p.lines)
	}
	start := ""
	if len(parts) > 0 {
		head := strings.SplitN(parts[0].GetText(), "\n", 41)
		start = strings.Join(head[:min(len(head), 40)], "\n")
	}
	nodes := []m.Node{
		kit.Heading(th, heading, about),
		kit.Part(th, w.T("Where it goes"), kit.Prose(report.GetNotice())),
		kit.Facts([]kit.Fact{
			{Name: w.T("Size"), Value: w.Size(float64(total))},
			{Name: w.T("Log lines"), Value: logLines},
			{Name: w.T("Collected"), Value: w.Clock(collected.Value.at)},
		}),
		kit.Part(th, w.T("Parts to send"), m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)),
		kit.Part(th, w.T("Start of the report"), kit.Block(th, start)),
		kit.Buttons("debug-report", actions[:3]...),
	}
	if p.shared != nil && len(p.shared.GetLinks()) > 0 {
		nodes = append(nodes, kit.Quiet(th, w.N(len(p.shared.GetLinks()), "The last share made %d paste. The Shared tab lists it.",
			"The last share made %d pastes. The Shared tab lists them.", len(p.shared.GetLinks()))))
	}
	return kit.Page(page, kit.Scroll("debug-report-"+strconv.FormatBool(p.full), nodes...))
})

// debugSharedTab draws the pastes still online, from the server's list and the last share, and opens, copies and deletes them.
var debugSharedTab = m.Component(func(c *m.Ctx, p debugTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clipboard := m.UseClipboard(c)
	gone, setGone := m.UseState(c, map[string]bool{})
	pending := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*debugv1.PendingResponse, error) {
		return debugv1connect.NewDebugServiceClient(conn).Pending(ctx, &debugv1.PendingRequest{})
	}, nil)
	var links []*debugv1.Link
	seen := map[string]bool{}
	for _, link := range append(slices.Clone(pending.Value.GetLinks()), p.shared.GetLinks()...) {
		if address := link.GetAddress(); address != "" && !seen[address] && !gone[address] {
			seen[address] = true
			links = append(links, link)
		}
	}
	remove := func(addresses []string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*debugv1.DeleteResponse, error) {
				return debugv1connect.NewDebugServiceClient(conn).Delete(ctx, &debugv1.DeleteRequest{Profile: p.profile, Addresses: addresses,
					RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			next := map[string]bool{}
			for address := range gone {
				next[address] = true
			}
			var failed []string
			for _, deleted := range answer.GetDeleted() {
				if deleted.GetDone() {
					next[deleted.GetAddress()] = true
					continue
				}
				failed = append(failed, kit.OneLine(cmp.Or(deleted.GetSaid(), deleted.GetAddress())))
			}
			setGone(next)
			pending.Reload()
			if len(failed) > 0 {
				return errors.New(strings.Join(failed, " "))
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Debug reports"), Key: "debug-delete",
				Text: w.N(len(addresses), "The paste is deleted.", "%d pastes are deleted.", len(addresses))})
			return nil
		}
	}
	ask := func(addresses []string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.N(len(addresses), "Delete this paste?", "Delete %d pastes?", len(addresses)),
				Detail: strings.Join(addresses, "\n"), Danger: true, Action: w.T("Delete"), Close: close,
				About: w.T("The paste service removes what was shared. Its links then lead nowhere."), Run: remove(addresses)})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if len(p.remove) > 0 {
			addresses := p.remove
			p.consume()
			ask(addresses)
		}
		return nil
	}, m.OnMount)

	addresses := make([]string, 0, len(links))
	for _, link := range links {
		addresses = append(addresses, link.GetAddress())
	}
	page := p.page
	page.Busy = pending.Loading && pending.Ready
	page.Note = w.N(len(links), "%d paste online", "%d pastes online", len(links))
	page.Actions = []kit.Action{
		{Key: "D", Title: w.T("delete all"), Danger: true, Off: off(len(links) == 0, w.T("No paste is online.")), Run: func() { ask(addresses) }},
		{Key: "R", Title: w.T("refresh"), Run: pending.Reload},
	}
	return kit.Browse(kit.BrowseProps[*debugv1.Link]{
		Page: page, ID: "debug-shared", Items: links,
		Empty: kit.EmptyProps{Loading: !pending.Ready && pending.Problem == "", Problem: pending.Problem, Title: w.T("Nothing is shared"),
			About:  w.T("A report you share goes to a paste service. Its links show here until icebath deletes them."),
			Action: &kit.Action{Title: w.T("Prepare a summary"), Run: p.summary}},
		Row: func(link *debugv1.Link) kit.Row {
			until := kit.At(link.GetUntil())
			row := kit.Row{Key: link.GetAddress(), Title: kit.OneLine(cmp.Or(link.GetTitle(), link.GetAddress())), Note: kit.OneLine(link.GetService()),
				Find: link.GetAddress(), Tone: core.ToneGood}
			switch {
			case until.IsZero():
				row.Badge, row.Tone = w.T("kept"), core.ToneWarn
			case link.GetDeletes():
				row.Badge = w.T("until %s", debugUntil(w, until))
			default:
				row.Badge, row.Tone = w.T("until %s", debugUntil(w, until)), core.ToneInfo
			}
			return row
		},
		Detail: func(link *debugv1.Link) m.Node {
			until := kit.At(link.GetUntil())
			fate := ""
			switch {
			case until.IsZero():
				fate = w.T("The paste service keeps it until someone removes it.")
			case link.GetDeletes():
				fate = w.T("icebath deletes it at %s.", w.When(until))
			default:
				fate = w.T("The paste service removes it at %s. It cannot be deleted before then.", w.When(until))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(link.GetTitle(), link.GetAddress())), link.GetService()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Address"), Value: link.GetAddress(), Code: true},
					{Name: w.T("Paste service"), Value: link.GetService()},
				}),
				kit.Quiet(th, fate),
			)
		},
		Actions: func(link *debugv1.Link) []kit.Action {
			address := link.GetAddress()
			return []kit.Action{
				{Key: "enter", Also: []string{"o"}, Title: w.T("open"), Main: true, Run: func() { nav.Link(address) }},
				{Key: "c", Title: w.T("copy link"), Run: func() {
					clipboard.Copy(address)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Debug reports"), Text: w.T("Copied link to clipboard."), Key: "debug-copy"})
				}},
				{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { ask([]string{address}) }},
			}
		},
	})
})

// debugProfilesTab draws the memory dumps the server saved, writes a new one, and records the server's CPU use.
var debugProfilesTab = m.Component(func(c *m.Ctx, p debugTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clipboard := m.UseClipboard(c)
	dumps := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*diagnosticsv1.DumpsResponse, error) {
		return diagnosticsv1connect.NewDiagnosticsServiceClient(conn).Dumps(ctx, &diagnosticsv1.DumpsRequest{})
	}, nil)
	heap := func() {
		run.Do(w.T("Debug reports"), func(ctx context.Context, conn core.Conn) error {
			answer, err := diagnosticsv1connect.NewDiagnosticsServiceClient(conn).HeapDump(ctx, &diagnosticsv1.HeapDumpRequest{RequestId: uuid.NewString()})
			if err == nil {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Debug reports"), Key: "debug-heap",
					Text: w.T("The heap dump is written to %s.", kit.Tilde(cmp.Or(answer.GetDump().GetProfile(), answer.GetDump().GetFacts())))})
			}
			return err
		}, dumps.Reload)
	}
	record := func(span time.Duration) {
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: w.T("CPU profile"), Close: close,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					tell(w.T("Recording the server's CPU use for %s.", kit.Took(span)))
					answer, err := diagnosticsv1connect.NewDiagnosticsServiceClient(conn).CpuProfile(ctx, &diagnosticsv1.CpuProfileRequest{
						Duration: durationpb.New(span), RequestId: uuid.NewString()})
					if err != nil {
						return "", err
					}
					if answer.GetContinuous() {
						tell(w.T("The CPU profile from the settings is recording, so this summarizes it instead of starting a second recording."))
					}
					tell(w.T("Recorded %s, with %s of CPU time sampled.", kit.Took(answer.GetRecorded().AsDuration()),
						kit.Took(answer.GetSampled().AsDuration())))
					tell(w.T("Profile: %s", kit.Tilde(answer.GetPath())))
					tell(w.T("Text summary: %s", kit.Tilde(answer.GetText())))
					if functions := answer.GetFunctions(); len(functions) > 0 {
						tell(w.T("Busiest functions by cumulative time:"))
						for _, function := range functions[:min(len(functions), 25)] {
							tell(w.T("%s: %s, %s in itself", kit.OneLine(function.GetName()), kit.Took(function.GetCumulative().AsDuration()),
								kit.Took(function.GetFlat().AsDuration())))
						}
					}
					return w.T("Open the profile with go tool pprof for the full call graph."), nil
				}})
		})
	}
	profile := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Record CPU use"), Value: "30", Hint: "30", Action: w.T("Record"), Close: close,
				About: w.T("How long to record, in seconds or as a duration such as 2m, at most 10 minutes. The server keeps working meanwhile."),
				Submit: func(_ context.Context, typed string) error {
					typed = strings.TrimSpace(typed)
					span, err := time.ParseDuration(typed)
					if seconds, failed := strconv.Atoi(typed); failed == nil {
						span, err = time.Duration(seconds)*time.Second, nil
					}
					if err != nil || span <= 0 || span > 10*time.Minute {
						return errors.New(w.T("Give a length from 1 second to 10 minutes, such as 30 or 2m."))
					}
					record(span)
					return nil
				}})
		})
	}

	// write asks which profile to write: a heap dump at once, or a CPU profile over a length of time.
	write := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Write which profile?"), Close: close,
				Options: []kit.Option{
					{Value: "heap", Title: w.T("Heap dump"), About: w.T("The server's memory right now, written at once")},
					{Value: "cpu", Title: w.T("CPU profile"), About: w.T("The server's CPU use, recorded for as long as you say")},
				},
				Submit: func(_ context.Context, value string) error {
					if value == "cpu" {
						profile()
					} else {
						heap()
					}
					return nil
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		switch p.write {
		case "heap":
			p.consume()
			heap()
		case "cpu":
			p.consume()
			profile()
		}
		return nil
	}, m.OnMount)

	page := p.page
	page.Busy = run.Busy || dumps.Loading && dumps.Ready
	page.Note = kit.Tilde(dumps.Value.GetFolder())
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("new profile"), Run: write},
		{Key: "R", Title: w.T("refresh"), Run: dumps.Reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("diagnostics") }},
	}
	return kit.Browse(kit.BrowseProps[*diagnosticsv1.Dump]{
		Page: page, ID: "debug-profiles", Items: dumps.Value.GetDumps(),
		Empty: kit.EmptyProps{Loading: !dumps.Ready && dumps.Problem == "", Problem: dumps.Problem, Title: w.T("No memory dumps"),
			About:  w.T("A memory dump saves the server's heap profile and memory facts for support. icebath also writes a dump when memory use runs high."),
			Action: &kit.Action{Title: w.T("Write a heap dump"), Run: heap}},
		Row: func(dump *diagnosticsv1.Dump) kit.Row {
			why, tone := debugTrigger(w, dump.GetTrigger())
			at := kit.At(dump.GetAt())
			return kit.Row{Key: cmp.Or(dump.GetProfile(), dump.GetFacts()) + "@" + at.String(), Title: w.Clock(at), Note: why,
				Tone: tone, Badge: w.Size(float64(dump.GetSize())), Group: kit.Day(w, at), Find: w.When(at)}
		},
		Detail: func(dump *diagnosticsv1.Dump) m.Node {
			why, tone := debugTrigger(w, dump.GetTrigger())
			pid := ""
			if dump.GetPid() > 0 {
				pid = strconv.Itoa(int(dump.GetPid()))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, w.T("Memory dump"), w.When(kit.At(dump.GetAt()))),
				kit.Facts([]kit.Fact{
					{Name: w.T("Why"), Value: w.Capital(why), Tone: tone},
					{Name: w.T("Process"), Value: pid},
					{Name: w.T("Size"), Value: w.Size(float64(dump.GetSize()))},
					{Name: w.T("Heap profile"), Value: kit.Tilde(dump.GetProfile()), Code: true},
					{Name: w.T("Memory facts"), Value: kit.Tilde(dump.GetFacts()), Code: true},
				}),
				kit.Quiet(th, w.T("Open the heap profile with go tool pprof, or share both files with support. They have code symbols and memory statistics, and no messages or replies.")),
			)
		},
		Actions: func(dump *diagnosticsv1.Dump) []kit.Action {
			paths := []string{dump.GetProfile(), dump.GetFacts()}
			return []kit.Action{{Key: "c", Title: w.T("copy paths"), Run: func() {
				clipboard.Copy(strings.TrimSpace(strings.Join(paths, "\n")))
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Debug reports"), Text: w.T("Copied paths to clipboard."), Key: "debug-copy"})
			}}}
		},
	})
})
