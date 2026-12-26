package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	logsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/logs/v1/logsv1connect"
)

// logsView shows the server's logs live, with secrets masked, narrowed by log, level, component, session and time.
func logsView() View {
	return View{
		Target: "logs", Title: "Logs",
		About: "Follow the server's logs live, with secrets masked, and narrow them by level, component, session and time",
		Group: GroupSystem, Words: "log records errors warnings debug journal tail follow crash",
		Render: func(open Open) m.Node { return logsPage(open) },
	}
}

// logsKeep is how many lines the view keeps, and logsSlack how many more it takes before it drops the oldest down to logsKeep.
const (
	logsKeep  = 5000
	logsSlack = 500
)

// logsAsk is the log the view follows and the filter its records pass.
type logsAsk struct {
	// file is the log, and older reads its rotated older files too
	file  string
	older bool
	// level, component, session, since and search narrow the records
	level, component, session, since, search string
	// count is how many of the last records the first read takes
	count int
	// line is a line of /logs arguments, which the server reads instead of every other field
	line string
}

// logsMark is how one drawn line reads: the time, the level and the component that the columns before it show, where the record's
// fields start in it, and how serious the record is.
type logsMark struct {
	// clock, level and part are the record's time, level and component, set on the first line of a record laid out from its fields
	clock, level, part string
	// fields is the byte offset where the record's fields start in the line, and the line's length for a line without fields
	fields int
	// structured says the line belongs to a record laid out from its fields, which the columns before the lines describe
	structured bool
	// tone is how serious the record is, and debug draws it quietly
	tone  core.Tone
	debug bool
}

// logsShown is what the view draws: the lines, the record behind each line and how it reads, and the read that started them.
type logsShown struct {
	// lines are the drawn lines, texts are those lines in the log's own form for copying, starting with their time, level and
	// component, and records and marks give the record behind each line and how it reads
	lines   []string
	texts   []string
	records []*logsv1.Record
	marks   []logsMark
	// read is the read that replaced every line last, and gen counts those reads
	read *logsv1.ReadResponse
	gen  int
	// total counts the records that arrived since the follow started
	total int
}

// logsPartWidest is the upper limit for the components' column width, so the messages beside it keep their room. A narrow window
// gives the column a tenth of its width, and never less than logsPartLeast.
const (
	logsPartWidest = 14
	logsPartLeast  = 6
)

// logsLevel returns the tone for a log level, and whether it is a quiet level.
func logsLevel(level string) (core.Tone, bool) {
	switch strings.ToLower(level) {
	case "error", "fatal", "panic":
		return core.ToneError, false
	case "warn", "warning":
		return core.ToneWarn, false
	case "debug", "trace":
		return core.ToneInfo, true
	}
	return core.ToneInfo, false
}

// logsDrawn returns the lines that draw a record, the same lines in the log's own form, and how its first line reads. A structured
// record is laid out from its fields, with its time, level and component for the columns before its message, and a line of plain text
// is drawn as written.
func logsDrawn(record *logsv1.Record) ([]string, []string, logsMark) {
	tone, debug := logsLevel(record.GetLevel())
	mark := logsMark{tone: tone, debug: debug}
	if !strings.HasPrefix(record.GetText(), "{") {
		text := cmp.Or(record.GetText(), record.GetLine())
		parts := strings.Split(strings.TrimRight(text, "\n"), "\n")
		for n, part := range parts {
			parts[n] = kit.Clean(strings.TrimRight(part, "\r"))
		}
		return parts, parts, mark
	}
	mark.structured = true
	if at := kit.At(record.GetTime()); !at.IsZero() {
		now := time.Now()
		if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
			mark.clock = at.Format(time.TimeOnly)
		} else {
			mark.clock = at.Format(time.DateTime)
		}
	}
	mark.level = strings.ToLower(cmp.Or(record.GetLevel(), "-"))
	mark.part = kit.OneLine(record.GetComponent())
	message := strings.Split(strings.TrimRight(kit.Clean(record.GetMessage()), "\n"), "\n")
	var line strings.Builder
	line.WriteString(message[0])
	mark.fields = line.Len()
	for _, field := range record.GetFields() {
		line.WriteString(" " + kit.OneLine(field.GetName()) + "=" + logsQuoted(kit.OneLine(field.GetValue())))
	}
	if session := record.GetSession(); session != "" {
		line.WriteString(" session=" + logsQuoted(kit.OneLine(session)))
	}
	if profile := record.GetProfile(); profile != "" {
		line.WriteString(" profile=" + logsQuoted(kit.OneLine(profile)))
	}
	var head []string
	for _, part := range []string{mark.clock, mark.level, mark.part} {
		if part != "" {
			head = append(head, part)
		}
	}
	lines := []string{line.String()}
	texts := []string{strings.Join(append(head, line.String()), "  ")}
	for _, rest := range message[1:] {
		lines = append(lines, "  "+rest)
		texts = append(texts, "    "+rest)
	}
	return lines, texts, mark
}

// logsQuoted quotes a field value that is blank or has white space, quotes or an equals sign.
func logsQuoted(value string) string {
	if value == "" || strings.ContainsAny(value, " \t\"=") {
		return strconv.Quote(value)
	}
	return value
}

// logsAdded returns shown with records drawn after its lines.
func logsAdded(shown logsShown, records []*logsv1.Record) logsShown {
	for _, record := range records {
		lines, texts, mark := logsDrawn(record)
		for n, line := range lines {
			shown.lines = append(shown.lines, line)
			shown.texts = append(shown.texts, texts[n])
			shown.records = append(shown.records, record)
			if n == 0 {
				shown.marks = append(shown.marks, mark)
			} else {
				shown.marks = append(shown.marks, logsMark{fields: len(line), structured: mark.structured, tone: mark.tone, debug: mark.debug})
			}
		}
	}
	shown.total += len(records)
	if over := len(shown.lines) - logsKeep; over > logsSlack {
		shown.lines = slices.Clone(shown.lines[over:])
		shown.texts = slices.Clone(shown.texts[over:])
		shown.records = slices.Clone(shown.records[over:])
		shown.marks = slices.Clone(shown.marks[over:])
	}
	return shown
}

// logsApplied returns shown after one change the follower made: a read that replaced every line, or records that joined them.
func logsApplied(shown logsShown, change icebath.LogChange) logsShown {
	if change.Over {
		return logsAdded(logsShown{read: change.Read, gen: shown.gen + 1, total: shown.total}, change.Records)
	}
	return logsAdded(shown, change.Records)
}

// logsPage draws the log the user follows while the server writes it, with pickers for the log and its filters, and pauses the lines
// it shows while the user reads them.
var logsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	link := kit.UseLink(c)
	clipboard := m.UseClipboard(c)
	win := m.UseWindowSize(c)
	sessions := m.UseStore(c, app.Sessions)
	argument := strings.TrimSpace(open.Argument)
	listing := strings.EqualFold(argument, "list")
	first := logsAsk{count: logsKeep}
	if !listing {
		first.line = argument
	}
	ask, setAsk := m.UseState(c, first)
	shown, setShown := m.UseUpdater(c, logsShown{})
	paused, setPaused := m.UseState(c, (*logsShown)(nil))
	problem, setProblem := m.UseState(c, "")
	wire, setWire := m.UseState(c, "")
	query, setQuery := m.UseState(c, "")
	// selected is the read the selection belongs to, then the first and the last line of the selection
	selected, setSelected := m.UseState(c, [3]int{-1, -1, -1})

	m.UseEffect(c, func() m.Cleanup {
		client := app.Client()
		if link.Phase != core.Connected || client == nil {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		setProblem("")
		setPaused(nil)
		// The lines stay until the new read replaces them, while the filters the view offers come from what it asked for.
		setShown(func(held logsShown) logsShown {
			held.read = nil
			return held
		})
		request := &logsv1.ReadRequest{File: ask.file, Count: int32(ask.count), Older: ask.older, Line: ask.line,
			Filter: &logsv1.Filter{Level: ask.level, Component: ask.component, Session: ask.session, Since: ask.since, Search: ask.search}}
		follower := client.FollowLog(ctx, request, func(change icebath.LogChange) {
			if ctx.Err() == nil {
				setShown(func(held logsShown) logsShown { return logsApplied(held, change) })
			}
		}, icebath.LogOptions{Keep: logsKeep + logsSlack, FollowOptions: icebath.FollowOptions{Events: func(event icebath.FollowEvent) {
			if ctx.Err() != nil {
				return
			}
			switch event.Kind {
			case icebath.FollowBroke:
				setWire(w.T("reconnecting"))
			case icebath.FollowOpened, icebath.FollowResumed, icebath.FollowMoved:
				setWire("")
			}
		}}})
		go func() {
			<-follower.Done()
			if err := follower.Err(); err != nil && ctx.Err() == nil {
				setProblem(app.Say(err))
			}
		}()
		return func() {
			cancel()
			go follower.Stop()
		}
	}, link.Epoch, link.Phase, ask)

	view := shown
	if paused != nil {
		view = *paused
	}
	read := shown.read
	effective := ask
	if read != nil {
		filter := read.GetFilter()
		effective = logsAsk{file: read.GetFile().GetName(), older: read.GetOlder(), count: int(read.GetCount()), level: filter.GetLevel(),
			component: filter.GetComponent(), session: filter.GetSession(), since: filter.GetSince(), search: filter.GetSearch()}
	}
	change := func(edit func(*logsAsk)) {
		next := effective
		edit(&next)
		next.line = ""
		setAsk(next)
	}
	// choose opens a picker for one value of the follow, and sets it with set.
	choose := func(title, current string, custom bool, options []kit.Option, set func(*logsAsk, string)) {
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: title, Options: options, Current: current, Custom: custom, Close: close,
				Submit: func(_ context.Context, value string) error {
					change(func(next *logsAsk) { set(next, strings.TrimSpace(value)) })
					return nil
				}})
		})
	}
	pickLog := func() {
		current := cmp.Or(effective.file, "icebath")
		nav.Ask(func(close func()) m.Node {
			return logsFiles(logsFilesProps{current: current, close: close,
				pick: func(name string) { change(func(next *logsAsk) { next.file = name }) }})
		})
	}
	pickLevel := func() {
		present := map[string]bool{}
		for _, level := range read.GetLevels() {
			present[strings.ToLower(level)] = true
		}
		options := []kit.Option{{Value: "", Title: w.T("Every level")}}
		for _, level := range []struct{ value, title string }{{"debug", w.T("Debug and up")}, {"info", w.T("Info and up")},
			{"warn", w.T("Warnings and errors")}, {"error", w.T("Errors only")}} {
			badge := ""
			if present[level.value] {
				badge = w.T("in the log")
			}
			options = append(options, kit.Option{Value: level.value, Title: level.title, Badge: badge})
		}
		choose(w.T("Show which levels?"), effective.level, false, options, func(next *logsAsk, value string) { next.level = value })
	}
	pickComponent := func() {
		options := []kit.Option{{Value: "", Title: w.T("Every component")}}
		for _, part := range read.GetComponents() {
			options = append(options, kit.Option{Value: part, Title: kit.OneLine(part)})
		}
		choose(w.T("Show which component?"), effective.component, true, options, func(next *logsAsk, value string) { next.component = value })
	}
	pickSession := func() {
		titles := map[string]string{}
		for _, session := range sessions.Rows {
			titles[session.GetId()] = kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview()))
		}
		options := []kit.Option{{Value: "", Title: w.T("Every session")}}
		for _, id := range read.GetSessions() {
			options = append(options, kit.Option{Value: id, Title: cmp.Or(titles[id], id), About: id})
		}
		choose(w.T("Show which session?"), effective.session, true, options, func(next *logsAsk, value string) { next.session = value })
	}
	pickSince := func() {
		options := []kit.Option{{Value: "", Title: w.T("Any time")}, {Value: "15m", Title: w.T("The last 15 minutes")},
			{Value: "1h", Title: w.T("The last hour")}, {Value: "6h", Title: w.T("The last 6 hours")}, {Value: "1d", Title: w.T("The last day")},
			{Value: "7d", Title: w.T("The last week")}}
		choose(w.T("Since when? Type a time such as 2h, 09:30 or 2026-12-01 09:30"), effective.since, true, options,
			func(next *logsAsk, value string) { next.since = value })
	}
	details := func() {
		at := selected[2]
		if at < 0 || at >= len(view.records) || selected[0] != view.gen {
			return
		}
		record := view.records[at]
		nav.Ask(func(close func()) m.Node { return logsRecordDialog(logsRecordProps{record: record, close: close}) })
	}

	filtered := effective.level != "" || effective.component != "" || effective.session != "" || effective.since != "" || effective.search != ""
	unfilter := func() {
		change(func(next *logsAsk) {
			next.level, next.component, next.session, next.since, next.search = "", "", "", "", ""
		})
	}
	// filter asks which part of the follow to narrow, shows each part's current value, and opens that part's picker.
	filter := func() {
		said := func(value, every string) string { return cmp.Or(kit.OneLine(value), every) }
		older := w.T("Excluded")
		if effective.older {
			older = w.T("Included")
		}
		options := []kit.Option{
			{Value: "level", Title: w.T("Level"), About: said(effective.level, w.T("Every level")), Badge: "v"},
			{Value: "component", Title: w.T("Component"), About: said(effective.component, w.T("Every component")), Badge: "p"},
			{Value: "session", Title: w.T("Session"), About: said(effective.session, w.T("Every session")), Badge: "m"},
			{Value: "since", Title: w.T("Since"), About: said(effective.since, w.T("Any time")), Badge: "w"},
			{Value: "older", Title: w.T("Older files"), About: older, Badge: "h"},
			{Value: "clear", Title: w.T("Clear filters"), Off: !filtered, Badge: "x"},
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Filter the log"), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					switch value {
					case "level":
						pickLevel()
					case "component":
						pickComponent()
					case "session":
						pickSession()
					case "since":
						pickSince()
					case "older":
						change(func(next *logsAsk) { next.older = !next.older })
					case "clear":
						unfilter()
					}
					return nil
				}})
		})
	}
	pauseTitle := w.T("pause")
	if paused != nil {
		pauseTitle = w.T("resume")
	}
	olderTitle := w.T("older files")
	if effective.older {
		olderTitle = w.T("current files")
	}
	chosen := selected[2] >= 0 && selected[0] == view.gen && selected[2] < len(view.records)
	// copyLines puts lines in the log's own form on the clipboard, with their time, level and component, and tells the user how many.
	copyLines := func(texts []string) {
		clipboard.Copy(strings.Join(texts, "\n"))
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Logs"), Key: "logs-copy",
			Text: w.N(len(texts), "Copied %d line.", "Copied %d lines.", len(texts))})
	}
	actions := []kit.Action{
		{Key: "enter", Title: w.T("details"), Off: off(!chosen, w.T("Select a line first.")), Run: details},
		{Key: "space", Title: pauseTitle, Run: func() {
			if paused != nil {
				setPaused(nil)
				return
			}
			frozen := shown
			setPaused(&frozen)
		}},
		// The stream searches its lines on this key, so this action only puts the key in the footer.
		{Key: "/", Title: w.T("search")},
		{Key: "f", Title: w.T("filter"), Run: filter},
		{Key: "x", Title: w.T("clear filters"), Off: off(!filtered, w.T("No filter is set.")), Run: unfilter},
		{Key: "l", Title: w.T("log"), Run: pickLog},
		// Each filter has its own key as well, and the list of everything the view does shows those keys.
		{Key: "v", Title: w.T("level"), Quiet: true, Run: pickLevel},
		{Key: "p", Title: w.T("component"), Quiet: true, Run: pickComponent},
		{Key: "m", Title: w.T("session"), Quiet: true, Run: pickSession},
		{Key: "w", Title: w.T("since"), Quiet: true, Run: pickSince},
		{Key: "h", Title: olderTitle, Quiet: true, Run: func() { change(func(next *logsAsk) { next.older = !next.older }) }},
		{Key: "c", Title: w.T("copy"), Off: off(len(view.lines) == 0, w.T("No line is shown yet.")), Run: func() { copyLines(view.texts) }},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("logging") }},
	}
	m.UseEffect(c, func() m.Cleanup {
		if listing {
			pickLog()
		}
		return nil
	}, m.OnMount)

	notes := []string{kit.OneLine(cmp.Or(read.GetFile().GetTitle(), effective.file, "icebath"))}
	for _, part := range []struct{ name, value string }{{w.T("level"), effective.level}, {w.T("component"), effective.component},
		{w.T("session"), effective.session}, {w.T("since"), effective.since}, {w.T("words"), effective.search}} {
		if part.value != "" {
			notes = append(notes, part.name+" "+kit.OneLine(part.value))
		}
	}
	if effective.older {
		notes = append(notes, w.T("with older files"))
	}
	switch {
	case wire != "":
		notes = append(notes, wire)
	case paused != nil:
		notes = append(notes, w.T("paused, %d new", shown.total-paused.total))
	case read.GetCut():
		notes = append(notes, w.N(len(read.GetRecords()), "the last %s record", "the last %s records", w.Number(len(read.GetRecords()))))
	}
	page := kit.PageProps{Title: w.T("Logs"), Note: strings.Join(notes, "  "), Close: open.Close, Actions: actions,
		Busy: read == nil && problem == ""}

	if len(view.lines) == 0 {
		empty := kit.EmptyProps{Loading: read == nil && problem == "", Problem: problem, Title: w.T("No records yet"),
			About: w.T("New records show here the moment the server writes them.")}
		switch {
		case problem != "":
			empty.Action = &kit.Action{Title: w.T("Follow another log"), Run: pickLog}
		case filtered:
			empty.About = w.T("No record in this log passes the filters. New records that pass show here the moment the server writes them.")
			empty.Action = &kit.Action{Title: w.T("Clear filters"), Run: unfilter}
		}
		return kit.Page(page, kit.Empty(empty))
	}
	marks := view.marks
	faint := kit.Faint(th)
	highlights := func(line int, text string) []m.StyleRange {
		if line < 0 || line >= len(marks) {
			return nil
		}
		mark := marks[line]
		switch {
		case mark.debug:
			return []m.StyleRange{{Start: 0, End: len(text), Style: m.NewStyle().FGColor(th.FGSecondary)}}
		case !mark.structured && mark.tone == core.ToneError:
			return []m.StyleRange{{Start: 0, End: len(text), Style: m.NewStyle().FGColor(th.Error)}}
		case mark.structured && mark.fields < len(text):
			return []m.StyleRange{{Start: mark.fields, End: len(text), Style: m.NewStyle().FGColor(th.FGSecondary)}}
		}
		return nil
	}
	// The time, the level and the component of structured records go in columns before their lines, each as wide as its widest
	// entry, so the messages line up and a long message wraps under its own start.
	clockWide, levelWide, partWide := 0, 0, 0
	for _, mark := range marks {
		clockWide, levelWide = max(clockWide, len(mark.clock)), max(levelWide, len(mark.level))
		partWide = max(partWide, min(logsPartWidest, max(logsPartLeast, win.W/10), m.StringWidth(mark.part)))
	}
	var gutter func(line int) m.Node
	if levelWide > 0 {
		wide := 0
		for _, column := range []int{clockWide, levelWide, partWide} {
			if column > 0 {
				wide += column + 2
			}
		}
		gutter = func(line int) m.Node {
			if line < 0 || line >= len(marks) || marks[line].level == "" {
				return m.Box(m.Props{Style: m.NewStyle().W(wide).H(1).Fixed()})
			}
			mark := marks[line]
			ink := kit.Tone(th, mark.tone)
			if mark.debug {
				ink = faint
			}
			cells := make([]m.Node, 0, 4)
			if clockWide > 0 {
				cells = append(cells, m.Text(mark.clock, kit.Line().W(clockWide).FGColor(faint)))
			}
			cells = append(cells, m.Text(mark.level, kit.Line().W(levelWide).FGColor(ink)))
			if partWide > 0 {
				cells = append(cells, m.Text(mark.part, kit.Line().W(partWide).FGColor(th.FGSecondary)))
			}
			return m.Row(m.Props{Style: m.NewStyle().W(wide).H(1).Fixed().GapAll(2).PadTRBL(0, 2, 0, 0)}, cells...)
		}
	}
	gen := view.gen
	return kit.Page(page, m.Stream(m.StreamProps{
		ID: "logs-stream", AutoFocus: true, Lines: view.lines, SoftWrap: true, Searchable: true, DefaultSearchQuery: query,
		OnSearchChange: setQuery, Highlights: highlights, LeftGutter: gutter, Style: kit.Fill(),
		OnSelect: func(first, last int) { setSelected([3]int{gen, first, last}) },
		// The stream copies the lines it draws, and the view then puts them on the clipboard in the log's own form, with their columns.
		OnCopy: func(string) {
			if first, last := selected[1], selected[2]; selected[0] == gen && first >= 0 && first <= last && last < len(view.texts) {
				copyLines(view.texts[first : last+1])
			}
		},
	}).Key("logs-"+strconv.Itoa(gen)))
})

// logsRecordProps give the record dialog its record and the way to close it.
type logsRecordProps struct {
	// record is the record to show
	record *logsv1.Record
	// close closes the dialog
	close func()
}

// logsRecordDialog shows one log record with every field it has, and the text the log keeps for it.
var logsRecordDialog = m.Component(func(c *m.Ctx, p logsRecordProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	clipboard := m.UseClipboard(c)
	record := p.record
	tone, _ := logsLevel(record.GetLevel())
	when := ""
	if at := kit.At(record.GetTime()); !at.IsZero() {
		when = w.When(at)
	}
	fields := make([]kit.Fact, 0, len(record.GetFields()))
	for _, field := range record.GetFields() {
		fields = append(fields, kit.Fact{Name: kit.OneLine(field.GetName()), Value: field.GetValue(), Code: true})
	}
	body := []m.Node{
		kit.Facts([]kit.Fact{
			{Name: w.T("Time"), Value: when},
			{Name: w.T("Level"), Value: record.GetLevel(), Tone: tone},
			{Name: w.T("Component"), Value: record.GetComponent()},
			{Name: w.T("Session"), Value: record.GetSession(), Code: true},
			{Name: w.T("Profile"), Value: record.GetProfile()},
			{Name: w.T("Written by"), Value: record.GetCaller(), Code: true},
		}),
		kit.Part(th, w.T("Message"), kit.Block(th, record.GetMessage())),
		kit.Part(th, w.T("Fields"), m.Col(m.Props{Style: m.NewStyle().WPct(100)}, kit.Facts(fields))),
		kit.Part(th, w.T("As written in the log"), kit.Block(th, record.GetText())),
	}
	if len(fields) == 0 {
		body[2] = nil
	}
	buttons := []m.Node{
		m.Button(m.ButtonProps{ID: "logs-record-copy", Label: w.T("Copy"), Variant: m.ButtonFlat, Compact: true, OnClick: func() {
			clipboard.Copy(cmp.Or(record.GetText(), record.GetLine()))
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Logs"), Text: w.T("Copied record to clipboard."), Key: "logs-copy"})
		}}),
	}
	if session := record.GetSession(); session != "" {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "logs-record-session", Label: w.T("Open the session"), Variant: m.ButtonFlat,
			Compact: true, OnClick: func() { nav.Session(session) }}))
	}
	buttons = append(buttons, m.Button(m.ButtonProps{ID: "logs-record-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true,
		OnClick: p.close}))
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Log record"), Width: kit.DialogWidth(win.W, 110), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)}, buttons...)},
		m.ScrollView(m.ScrollViewProps{ID: "logs-record", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, body...)))
})

// logsFilesProps give the picker for the log to follow its current log and what it does with a pick.
type logsFilesProps struct {
	// current is the log the view follows
	current string
	// pick takes the log the user picked, and close closes the picker
	pick  func(name string)
	close func()
}

// logsFiles lets the user pick the log to follow, with the size of each log and when it was last written, the logs icebath keeps first.
var logsFiles = m.Component(func(c *m.Ctx, p logsFilesProps) m.Node {
	w := kit.UseWords(c)
	files := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*logsv1.FilesResponse, error) {
		return logsv1connect.NewLogsServiceClient(conn).Files(ctx, &logsv1.FilesRequest{})
	}, nil)
	options := make([]kit.Option, 0, len(files.Value.GetFiles()))
	for _, file := range files.Value.GetFiles() {
		about := w.Size(float64(file.GetSize()))
		if written := kit.At(file.GetWritten()); !written.IsZero() {
			about = w.T("%s, written %s", about, kit.Since(w, written))
		}
		group := w.T("Kept by features and programs")
		if file.GetOwn() {
			group = w.T("Kept by icebath")
		}
		badge := ""
		if older := int(file.GetOlder()); older > 0 {
			badge = w.N(older, "%d older file", "%d older files", older)
		}
		options = append(options, kit.Option{Value: file.GetName(), Title: kit.OneLine(cmp.Or(file.GetTitle(), file.GetName())), About: about,
			Badge: badge, Group: group})
	}
	return kit.Pick(kit.PickProps{Title: w.T("Follow which log?"), Options: options, Current: p.current, Loading: !files.Ready,
		Problem: files.Problem, Close: p.close,
		Submit: func(_ context.Context, value string) error {
			p.pick(value)
			return nil
		}})
})
