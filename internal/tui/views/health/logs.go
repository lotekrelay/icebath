package health

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1/logsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// logQuery selects a log and the records to show from it.
type logQuery struct {
	line      string // A /logs command's arguments. The server reads them instead of the other fields.
	file      string // The log's name. Empty means icebath's own log.
	level     string
	component string
	session   string
	since     string
	search    string
	count     int32 // Maximum number of records to start with. Zero means 500.
	older     bool  // Reads the older, rotated files too
}

// request returns the server request for the query.
func (q logQuery) request(profile string) *logsv1.ReadRequest {
	return &logsv1.ReadRequest{
		Profile: profile, File: q.file, Count: q.count, Older: q.older, Line: q.line,
		Filter: &logsv1.Filter{Level: q.level, Component: q.component, Session: q.session, Since: q.since, Search: q.search},
	}
}

// applied returns the query with its line of arguments replaced by the fields from the server's answer.
func (q logQuery) applied(r *logsv1.ReadResponse) logQuery {
	if q.line == "" || r == nil {
		return q
	}
	f := r.GetFilter()
	return logQuery{
		file: r.GetFile().GetName(), level: f.GetLevel(), component: f.GetComponent(), session: f.GetSession(), since: f.GetSince(),
		search: f.GetSearch(), count: r.GetCount(), older: r.GetOlder(),
	}
}

// narrowed reports whether the query filters the records.
func (q logQuery) narrowed() bool {
	return q.level != "" || q.component != "" || q.session != "" || q.since != "" || q.search != ""
}

// logsView is the logs view: one live log, and the list of all logs.
var logsView = component.New(func(c *state.Ctx, arg string) element.Node {
	profile, rest := splitProfile(arg)
	part, start := "log", logQuery{line: rest}
	switch {
	case strings.EqualFold(rest, "list"):
		part, start.line = "files", ""
	case !strings.ContainsAny(rest, " \t"):
		// A single word is a log name, unless it is a number of records or an option.
		if _, err := strconv.Atoi(rest); err != nil && !strings.HasPrefix(rest, "-") {
			start = logQuery{file: rest}
		}
	}
	tab, setTab := state.UseState(c, part)
	query, setQuery := state.UseState(c, start)
	return kit.Body(kit.BodyProps{},
		aboutProfile(profile),
		tabs(state.Bind(tab, setTab),
			kit.Tab{ID: "log", Label: kit.T("Log"), Content: liveLog(liveLogProps{
				profile: profile, query: query, set: setQuery, list: func() { setTab("files") },
			})},
			kit.Tab{ID: "files", Label: kit.T("All logs"), Content: logFiles(logFilesProps{profile: profile, open: func(f *logsv1.File) {
				setQuery(logQuery{file: f.GetName()})
				setTab("log")
			}})},
		),
	)
})

type logFilesProps struct {
	profile string
	open    func(f *logsv1.File)
}

// logFiles lists all logs.
var logFiles = component.New(func(c *state.Ctx, props logFilesProps) element.Node {
	env := kit.Use(c)
	client := logsv1connect.NewLogsServiceClient(env.Conn())
	files := kit.UseQuery(c, func(ctx context.Context) (*logsv1.FilesResponse, error) {
		return client.Files(ctx, &logsv1.FilesRequest{Profile: props.profile})
	}, props.profile)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Reload"), Key: "r", Do: files.Reload},
	}}, kit.Load(files, func(r *logsv1.FilesResponse) element.Node {
		return lead(kit.Table(kit.TableProps[*logsv1.File]{
			Label: kit.T("Logs"), Items: r.GetFiles(), Filter: true, Empty: kit.T("There are no logs that this connection can read."),
			Key: (*logsv1.File).GetName, Selected: first(r.GetFiles(), (*logsv1.File).GetName),
			Columns: []kit.Column[*logsv1.File]{
				{Title: kit.T("Log"), Width: style.Fr(1), Text: func(f *logsv1.File) string { return f.GetTitle() }},
				{Title: kit.T("Name"), Width: style.Fr(1), Quiet: true, Text: func(f *logsv1.File) string { return f.GetName() }},
				{Title: kit.T("Size"), Width: 12, Align: style.End, Text: func(f *logsv1.File) string { return kit.Size(float64(f.GetSize())) }},
				{Title: kit.T("Older files"), Width: 15, Align: style.End, Text: func(f *logsv1.File) string { return kit.Number(f.GetOlder()) }},
				{Title: kit.T("Last written"), Width: 20, Text: func(f *logsv1.File) string { return kit.Ago(at(f.GetWritten())) }},
			},
			OnOpen: props.open,
			Actions: func(f *logsv1.File) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Open"), Key: "o", Primary: true, Do: func() { props.open(f) }},
					{Label: kit.T("Details"), Key: "v", Do: func() { env.Show(f.GetTitle(), fileDetail(f)) }},
					{Label: kit.T("Copy paths"), Key: "c", Do: func() { env.Copy(strings.Join(f.GetPaths(), "\n")) }},
				}
			},
		}))
	}))
})

// fileDetail shows a log's details, including its files.
func fileDetail(f *logsv1.File) element.Node {
	kind := kit.T("Plain text")
	if f.GetOwn() {
		kind = kit.T("icebath records")
	}
	return component.Selectable(component.SelectableProps{}, kit.Facts(
		kit.Fact{Label: kit.T("Name"), Value: f.GetName()},
		kit.Fact{Label: kit.T("Contents"), Value: kind},
		kit.Fact{Label: kit.T("Size"), Value: kit.Size(float64(f.GetSize()))},
		kit.Fact{Label: kit.T("Last written"), Value: moment(f.GetWritten())},
		kit.Fact{Label: kit.T("Older files"), Value: kit.Number(f.GetOlder())},
		kit.Fact{Label: kit.T("Files"), Value: strings.Join(f.GetPaths(), "\n")},
	))
}

// feed is a live log: its newest records as lines, and the stream's status. It is never changed in place.
type feed struct {
	read    *logsv1.ReadResponse
	records []*logsv1.Record
	lines   []string         // The lines to show. A record can span several lines.
	owners  []*logsv1.Record // The record for each line
	cut     bool             // The log has older records that match the filter
	broken  string           // Why the stream is broken. Empty while it runs.
}

// with returns the feed with a change from the follower applied.
func (f feed) with(ch icebath.LogChange) *feed {
	if ch.Over {
		f = feed{read: ch.Read, cut: ch.Read.GetCut() || ch.Dropped > 0}
	}
	f.broken = ""
	f.records = append(slices.Clip(f.records), ch.Records...)
	var lines []string
	var owners []*logsv1.Record
	for _, r := range ch.Records {
		for _, line := range recordLines(r) {
			lines, owners = append(lines, line), append(owners, r)
		}
	}
	f.lines, f.owners = append(slices.Clip(f.lines), lines...), append(slices.Clip(f.owners), owners...)
	if dropped := min(ch.Dropped, len(f.records)); dropped > 0 && !ch.Over {
		f.records, f.cut = f.records[dropped:], true
		first := len(f.owners)
		if len(f.records) > 0 {
			first = slices.Index(f.owners, f.records[0])
		}
		f.lines, f.owners = f.lines[first:], f.owners[first:]
	}
	return &f
}

// dye wraps text in the escape sequence for a terminal color, which the log component understands.
func dye(code, said string) string {
	if code == "" || said == "" {
		return said
	}
	return "\x1b[" + code + "m" + said + "\x1b[0m"
}

// levelCode returns the color codes for a level's label and for its messages.
func levelCode(level string) (label, message string) {
	switch level {
	case "trace", "debug":
		return "2", "2"
	case "info":
		return "32", ""
	case "warn":
		return "33", "33"
	case "error":
		return "31", "31"
	case "fatal", "panic":
		return "1;31", "1;31"
	}
	return "", ""
}

// recordLines formats a record as lines: its time, level and component in columns, then its message and its other fields.
func recordLines(r *logsv1.Record) []string {
	clock := strings.Repeat(" ", 14)
	if r.GetTime() != nil {
		clock = at(r.GetTime()).Format("01-02 15:04:05")
	}
	level, said := levelCode(r.GetLevel())
	head := dye("2", clock) + " " + dye(level, pad(strings.ToUpper(r.GetLevel()), 5)) + " "
	if r.GetComponent() != "" {
		head += dye("36", pad(r.GetComponent(), 10)) + " "
	}
	message := plain(kit.Or(r.GetMessage(), r.GetText()))
	parts := strings.Split(message, "\n")
	out := make([]string, len(parts))
	for i, part := range parts {
		if out[i] = dye(said, part); i > 0 {
			out[i] = strings.Repeat(" ", 21) + out[i]
		}
	}
	out[0] = head + out[0]
	if len(r.GetFields()) > 0 {
		fields := make([]string, len(r.GetFields()))
		for i, f := range r.GetFields() {
			fields[i] = f.GetName() + "=" + strings.ReplaceAll(plain(f.GetValue()), "\n", " ")
		}
		out[len(out)-1] += " " + dye("2", strings.Join(fields, " "))
	}
	return out
}

// plain removes everything from log text that would move the cursor or change colors.
func plain(s string) string {
	s = strings.ReplaceAll(strings.TrimRight(s, "\r\n"), "\t", "    ")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = text.Strip(line)
	}
	return strings.Join(lines, "\n")
}

// pad adds spaces to the end of s to reach a width.
func pad(s string, width int) string {
	return s + strings.Repeat(" ", max(width-len([]rune(s)), 0))
}

// follow follows a query's log and passes every change to emit.
func follow(ctx context.Context, env *kit.Env, profile string, q logQuery, emit func(*feed)) error {
	if q.line != "" && !strings.HasPrefix(q.line, "-") {
		// A log name can contain spaces, but the server splits a line of arguments at spaces.
		files, err := logsv1connect.NewLogsServiceClient(env.Conn()).Files(ctx, &logsv1.FilesRequest{Profile: profile})
		if err != nil {
			return err
		}
		for _, f := range files.GetFiles() {
			if strings.EqualFold(f.GetName(), q.line) || strings.EqualFold(f.GetTitle(), q.line) || slices.Contains(f.GetPaths(), q.line) {
				q = logQuery{file: f.GetName()}
				break
			}
		}
	}
	now := &feed{}
	options := icebath.LogOptions{}
	options.Events = func(ev icebath.FollowEvent) {
		if ev.Kind == icebath.FollowBroke && now.read != nil {
			next := *now
			next.broken = kit.T("The connection to the log was lost. Trying again in %s.", kit.Span(ev.Pause.Round(time.Second)))
			now = &next
			emit(now)
		} else if ev.Kind == icebath.FollowResumed && now.broken != "" {
			next := *now
			next.broken = ""
			now = &next
			emit(now)
		}
	}
	err := env.Client.FollowLog(ctx, q.request(profile), func(ch icebath.LogChange) {
		now = now.with(ch)
		emit(now)
	}, options).Wait()
	if ctx.Err() != nil {
		return nil
	}
	return err
}

type liveLogProps struct {
	profile string
	query   logQuery
	set     func(logQuery)
	list    func()
}

// anyValue is the choice that removes a filter.
const anyValue = "*"

// liveLog shows a live log with its filters.
var liveLog = component.New(func(c *state.Ctx, props liveLogProps) element.Node {
	env := kit.Use(c)
	session := kit.UseSession(c)
	lines, setLines := state.UseState(c, component.LineRange{})
	wrap, setWrap := state.UseState(c, false)
	log := kit.UseStream(c, func(ctx context.Context, emit func(*feed)) error {
		return follow(ctx, env, props.profile, props.query, emit)
	}, props.query, props.profile)
	now := log.Value
	if now == nil {
		now = &feed{}
	}
	query := props.query.applied(now.read)
	if query.file == "" {
		query.file = now.read.GetFile().GetName()
	}
	change := func(fn func(q *logQuery)) {
		next := query
		fn(&next)
		setLines(component.LineRange{})
		props.set(next)
	}
	// choose asks for a filter's value and offers the values found in the records.
	choose := func(title, every string, custom bool, options []kit.Choice, field func(q *logQuery) *string) {
		env.Choose(kit.Choosing{
			Title: title, Custom: custom, Options: append([]kit.Choice{{Value: anyValue, Label: every}}, options...),
			Pick: func(_ context.Context, value string) error {
				if value == anyValue {
					value = ""
				}
				change(func(q *logQuery) { *field(q) = value })
				return nil
			},
		})
	}

	var picked []*logsv1.Record
	for i := max(lines.Start, 0); i < min(lines.End, len(now.owners)); i++ {
		if n := len(picked); n == 0 || picked[n-1] != now.owners[i] {
			picked = append(picked, now.owners[i])
		}
	}
	wrapLabel, olderLabel := kit.T("Wrap lines"), kit.T("Include older files")
	if wrap {
		wrapLabel = kit.T("Do not wrap")
	}
	if query.older {
		olderLabel = kit.T("Current files only")
	}
	actions := []kit.Action{
		{Label: kit.T("Log: %s", kit.Or(now.read.GetFile().GetTitle(), query.file, "icebath")), Key: "o", Do: props.list},
		{Label: kit.T("Level: %s", levelWord(query.level)), Key: "l", Do: func() {
			choose(kit.T("Minimum level to show"), kit.T("All levels"), false, []kit.Choice{
				{Value: "debug", Label: levelWord("debug")}, {Value: "info", Label: levelWord("info")},
				{Value: "warn", Label: levelWord("warn")}, {Value: "error", Label: levelWord("error")},
			}, func(q *logQuery) *string { return &q.level })
		}},
		{Label: kit.T("Part: %s", kit.Or(query.component, kit.T("all"))), Key: "p", Do: func() {
			choose(kit.T("Part of the server"), kit.T("All parts"), true, choices(now.read.GetComponents(), now.records,
				(*logsv1.Record).GetComponent), func(q *logQuery) *string { return &q.component })
		}},
		{Label: kit.T("Session: %s", kit.Or(short(query.session), kit.T("all"))), Key: "s", Do: func() {
			options := choices(now.read.GetSessions(), now.records, (*logsv1.Record).GetSession)
			if session.ID != "" {
				options = slices.DeleteFunc(options, func(o kit.Choice) bool { return o.Value == session.ID })
				options = append([]kit.Choice{{
					Value: session.ID, Label: kit.T("The session in the chat"), About: kit.Or(session.Title, session.ID),
				}}, options...)
			}
			choose(kit.T("Session"), kit.T("All sessions"), true, options, func(q *logQuery) *string { return &q.session })
		}},
		{Label: kit.T("Since: %s", kit.Or(query.since, kit.T("the start"))), Key: "t", Do: func() {
			choose(kit.T("Show records since"), kit.T("The start"), true, []kit.Choice{
				{Value: "15m", Label: kit.T("The last 15 minutes")}, {Value: "1h", Label: kit.T("The last hour")},
				{Value: "6h", Label: kit.T("The last 6 hours")}, {Value: "1d", Label: kit.T("The last day")},
				{Value: "7d", Label: kit.T("The last week")},
				{Value: time.Now().Format("2006-01-02"), Label: kit.T("Today"), About: kit.T("Or enter a time, such as 09:30 or 2026-12-01 09:30")},
			}, func(q *logQuery) *string { return &q.since })
		}},
		{Label: kit.T("Words: %s", kit.Or(query.search, kit.T("any"))), Key: "f", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Words to find"), Label: kit.T("Words"), Value: query.search, Optional: true, Yes: kit.T("Show"),
				Hint: kit.T("Shows only records with all of these words. To search without hiding any records, press / in the log."),
				Submit: func(_ context.Context, value string) error {
					change(func(q *logQuery) { q.search = strings.TrimSpace(value) })
					return nil
				},
			})
		}},
		{Label: kit.T("Clear filters"), Key: "x", Hidden: !query.narrowed(), Do: func() {
			props.set(logQuery{file: query.file, count: query.count, older: query.older})
		}},
		{Label: kit.T("Start with: %d", int(cmp.Or(query.count, 500))), Key: "m", Do: func() { askCount(env, change) }},
		{Label: olderLabel, Key: "e", Do: func() { change(func(q *logQuery) { q.older = !q.older }) }},
		{Label: wrapLabel, Key: "z", Do: func() { setWrap(!wrap) }},
		{Label: kit.T("Details"), Key: "v", Disabled: len(picked) == 0, Do: func() {
			showRecord(env, picked[len(picked)-1], change)
		}},
		{Label: kit.T("Copy"), Key: "c", Disabled: len(now.records) == 0, Do: func() {
			if len(picked) > 0 {
				env.Copy(recordsText(picked))
			} else {
				env.Copy(recordsText(now.records))
			}
		}},
		{Label: kit.T("Save"), Key: "w", Disabled: len(now.records) == 0, Do: func() {
			name := strings.NewReplacer("/", "-", "\\", "-", " ", "-").Replace(kit.Or(query.file, "icebath"))
			saveText(env, kit.T("Save the shown records"), stamped(name, ".log"), recordsText(now.records)+"\n")
		}},
	}
	return kit.Body(kit.BodyProps{Plain: true},
		toolbar(actions),
		kit.Load(log, func(now *feed) element.Node {
			var content element.Node
			if len(now.lines) == 0 {
				said := kit.T("The log is empty. New records show here right away.")
				switch {
				case query.narrowed():
					said = kit.T("No records match these filters. New matching records show here right away.")
				case now.read.GetFile().GetOlder() > 0 && !query.older:
					said = kit.T("The log's current files are empty. Press e to include its older files.")
				}
				content = column(kit.Empty(said))
			} else {
				mode := style.WrapNone
				if wrap {
					mode = style.WrapChar
				}
				content = lead(component.Stream(component.StreamProps{
					Props: component.Props{
						Label: kit.T("Records"), Style: style.Merge(kit.Fill, style.Style{TextWrap: mode}),
					},
					Content: now.lines, ANSI: true, Search: component.Filter{Show: true},
					Selected: state.Bind(lines, setLines),
				}))
			}
			return column(content, logStatus(now, len(picked)))
		}),
	)
})

// logStatus shows the number of records and the stream's status.
func logStatus(now *feed, picked int) element.Node {
	if now.broken != "" {
		return kit.Banner(style.Warning, now.broken)
	}
	said := []string{kit.N(len(now.records), "%d record.", "%d records.", len(now.records))}
	if now.cut {
		said = append(said, kit.T("The log has older records."))
	}
	if picked > 0 {
		said = append(said, kit.N(picked, "%d selected.", "%d selected.", picked))
	} else {
		said = append(said, kit.T("New records show right away. Select with the arrow keys."))
	}
	return kit.Quiet(strings.Join(said, " "))
}

// levelWord describes the records that match a level filter.
func levelWord(level string) string {
	switch strings.ToLower(level) {
	case "":
		return kit.T("all")
	case "debug":
		return kit.T("debug and up")
	case "info":
		return kit.T("info and up")
	case "warn", "warning":
		return kit.T("warnings and errors")
	case "error":
		return kit.T("errors")
	}
	return level
}

// choices returns a filter's possible values, both from the server's search through the whole log and from the newer records.
func choices(found []string, records []*logsv1.Record, of func(*logsv1.Record) string) []kit.Choice {
	seen := map[string]bool{}
	for _, value := range found {
		seen[value] = true
	}
	for _, r := range records {
		seen[of(r)] = true
	}
	delete(seen, "")
	out := make([]kit.Choice, 0, len(seen))
	for value := range seen {
		out = append(out, kit.Choice{Value: value})
	}
	slices.SortFunc(out, func(a, b kit.Choice) int { return cmp.Compare(a.Value, b.Value) })
	return out
}

// short shortens a long ID to its first 12 characters.
func short(id string) string {
	if r := []rune(id); len(r) > 12 {
		return string(r[:12])
	}
	return id
}

// askCount asks for the number of records to start with.
func askCount(env *kit.Env, change func(func(q *logQuery))) {
	env.Choose(kit.Choosing{
		Title: kit.T("Maximum number of records to start with"), Custom: true,
		Options: []kit.Choice{{Value: "100"}, {Value: "500"}, {Value: "1000"}, {Value: "5000", About: kit.T("The maximum")}},
		Pick: func(_ context.Context, value string) error {
			n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 32)
			if err != nil || n <= 0 {
				return errors.New(kit.T("Enter a whole number above zero."))
			}
			change(func(q *logQuery) { q.count = int32(n) })
			return nil
		},
	})
}

// recordsText joins records into one text, using the server's line for each record.
func recordsText(records []*logsv1.Record) string {
	lines := make([]string, len(records))
	for i, r := range records {
		lines[i] = kit.Or(r.GetLine(), r.GetText(), r.GetMessage())
	}
	return strings.Join(lines, "\n")
}

// levelTone returns a level's tone.
func levelTone(level string) style.Tone {
	switch level {
	case "info":
		return style.Success
	case "warn":
		return style.Warning
	case "error", "fatal", "panic":
		return style.Danger
	}
	return style.Neutral
}

// showRecord shows everything in a record, with buttons that filter the log by the record's values.
func showRecord(env *kit.Env, r *logsv1.Record, change func(func(q *logQuery))) {
	env.Dialog(kit.Dialog{Title: kit.T("Record"), Width: style.Pct(80), Body: func(shut func()) element.Node {
		facts := []kit.Fact{
			{Label: kit.T("Time"), Value: momentExact(r)},
			{Label: kit.T("Level"), Value: kit.Humanize(r.GetLevel()), Tone: levelTone(r.GetLevel())},
			{Label: kit.T("Part"), Value: r.GetComponent()},
			{Label: kit.T("Session"), Value: r.GetSession()},
			{Label: kit.T("Profile"), Value: r.GetProfile()},
			{Label: kit.T("Written by"), Value: r.GetCaller()},
		}
		for _, f := range r.GetFields() {
			facts = append(facts, kit.Fact{Label: f.GetName(), Value: plain(f.GetValue())})
		}
		only := func(fn func(q *logQuery)) func() {
			return func() {
				shut()
				change(fn)
			}
		}
		return component.Col(component.Props{Gap: 1},
			component.ScrollView(component.ScrollViewProps{Props: component.Props{Focusable: true, AutoFocus: true, Style: style.Style{MaxHeight: 18}}},
				component.Selectable(component.SelectableProps{}, component.Col(component.Props{Gap: 1},
					kit.Strong(plain(kit.Or(r.GetMessage(), r.GetText()))),
					kit.Facts(facts...),
					kit.Section(kit.T("Original text"), kit.Quiet(plain(r.GetText()))),
				))),
			kit.Buttons(
				kit.Action{Label: kit.T("Copy"), Do: func() { env.Copy(r.GetText()) }},
				kit.Action{Label: kit.T("Only this part"), Hidden: r.GetComponent() == "",
					Do: only(func(q *logQuery) { q.component = r.GetComponent() })},
				kit.Action{Label: kit.T("Only this session"), Hidden: r.GetSession() == "",
					Do: only(func(q *logQuery) { q.session = r.GetSession() })},
				kit.Action{Label: kit.T("Open the session"), Hidden: r.GetSession() == "", Do: func() {
					shut()
					env.OpenSession(r.GetSession(), r.GetProfile())
				}},
				kit.Action{Label: kit.T("Close"), Primary: true, Do: shut},
			),
		)
	}})
}

// momentExact returns a record's time to the millisecond.
func momentExact(r *logsv1.Record) string {
	if r.GetTime() == nil {
		return ""
	}
	return at(r.GetTime()).Format("2006-01-02 15:04:05.000")
}
