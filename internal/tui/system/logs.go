package system

import (
	"context"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1/logsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// logs shows what the server writes down, and everything that carries telemetry off this computer.
var logs = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "records")
	shell.UseVisit(c, v, func(v shell.Visit) {
		word, _, _ := strings.Cut(v.Argument, " ")
		switch {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case v.Target == "logs":
			show("records")
		case word == "metrics" || word == "events":
			show(word)
		default:
			show("exports")
		}
	})
	return ui.Parts("Logs", state.Bind(at, show), ui.Part{ID: "records", Label: "Records", Content: records(v)}, ui.Part{ID: "exports", Label: "Exports", Content: exports()},
		ui.Part{ID: "metrics", Label: "Metrics", Content: metrics()}, ui.Part{ID: "events", Label: "Events", Content: events()}, settingsform.Part("logs", v))
})

// want says which records show. The server applies all of it, so a search covers the whole log rather than what is on screen.
type want struct {
	file, level, component, session, since, search string
	older                                          bool
}

func (w want) request() *logsv1.ReadRequest {
	return &logsv1.ReadRequest{File: w.file, Older: w.older, Count: icebath.LogKeep, Filter: &logsv1.Filter{Level: w.level, Component: w.component,
		Session: w.session, Since: w.since, Search: w.search}}
}

// tape is the followed log: its newest records, and the choices among every record that passed the filter.
type tape struct {
	read    *logsv1.ReadResponse
	records []*logsv1.Record
}

// periods are the starts a person picks from. The server reads them as it reads /logs --since.
var periods = []string{"15m", "1h", "6h", "1d", "7d"}

var records = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	nav, program, words := state.Use(c, shell.Current), state.Use(c, app.Current), link.Words(c)
	here := state.Use(c, ui.Here)
	filter := state.UseBinding(c, state.Default(want{}))
	typed, setTyped := state.UseState(c, "")
	wanted := filter.Get()
	shell.UseVisit(c, v, func(v shell.Visit) {
		if v.Target == "logs" && v.Argument != "" && !strings.HasPrefix(v.Argument, "@") {
			filter.Set(want{file: strings.Fields(v.Argument)[0]})
		}
	})
	// The search reaches the server once the person stops typing.
	search := state.UseDebounce(c, typed, 250*time.Millisecond)
	state.UseEffect(c, func() state.Cleanup {
		filter.Update(func(w want) want { w.search = search; return w })
		return nil
	}, state.On(search))

	files := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*logsv1.File, error) {
		listed, err := logsv1connect.NewLogsServiceClient(conn).Files(ctx, &logsv1.FilesRequest{})
		return listed.GetFiles(), err
	})
	log := link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.LogFollower {
		return w.FollowLog(ctx, wanted.request(), func(icebath.LogChange) { changed() }, icebath.LogOptions{FollowOptions: opts})
	}, func(f *icebath.LogFollower) tape { return tape{f.Read(), f.Records()} }, wanted)

	held, hold := state.UseState[*tape](c, nil)
	selected, choose := state.UseState(c, component.LineRange{})
	opened, open := state.UseState[*logsv1.Record](c, nil)
	field, stream := state.UseRef(c, component.TextHandle{}), state.UseRef[*element.Host](c, nil)

	now, has := log.Value()
	shown := now
	if held != nil {
		shown = *held
	}
	pause := ui.Can("Hold", "p", func() {
		if held == nil {
			hold(&now)
		} else {
			hold(nil)
		}
	})
	if held != nil {
		pause.Label = "Follow"
	}
	pause.Disabled = !has
	everything := func() {
		here.Come()
		setTyped("")
		filter.Set(want{file: wanted.file})
	}
	press := func(id string) func() {
		return func() {
			program.Find(id).Focus()
			program.Find(id).Click()
		}
	}
	ui.UseCommands(c, ui.Can("Search", "/", func() { field.Current.Focus() }), pause, ui.Can("Log", "f", press("log-file")),
		ui.Can("Level", "l", press("log-level")), ui.Can("Component", "c", press("log-component")), ui.Can("Session", "s", press("log-session")),
		ui.Can("Since", "t", press("log-since")), ui.Can("Older files too", "o", func() { filter.Update(func(w want) want { w.older = !w.older; return w }) }),
		ui.Can("Show every record", "a", everything))

	pick := func(id, label, all string, at func(*want) *string, choices []component.Choice[string]) element.Node {
		// The records take the focus back once a choice is made.
		value := filter.Field(at).OnChange(func(string) { here.Come() })
		if v := value.Get(); v != "" && !slices.ContainsFunc(choices, func(o component.Choice[string]) bool { return o.Value == v }) {
			choices = append(choices, component.Choice[string]{Item: component.Item{Label: v}, Value: v})
		}
		if all != "" {
			choices = append([]component.Choice[string]{{Item: component.Item{Label: all}}}, choices...)
		}
		return ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: choices, Filter: component.Filter{Show: len(choices) > 12}},
			Field: component.Field[string]{Value: value, Props: component.Props{ID: id, Tooltip: label, FlexShrink: style.Off, Width: 17}}})
	}
	list, _ := files.Value()
	logged := make([]component.Choice[string], len(list))
	for i, f := range list {
		value := f.GetName()
		if value == "icebath" {
			value = ""
		}
		logged[i] = component.Choice[string]{Item: component.Item{Label: f.GetTitle(), Description: words.Size(float64(f.GetSize()))}, Value: value}
	}
	since := make([]component.Choice[string], len(periods))
	for i, period := range periods {
		since[i] = component.Choice[string]{Item: component.Item{Label: "Last " + period}, Value: period}
	}
	bar := []element.Node{
		pick("log-file", "Log", "", func(w *want) *string { return &w.file }, logged),
		pick("log-level", "Level", "Any level", func(w *want) *string { return &w.level }, plainChoices([]string{"debug", "info", "warn", "error"}, " and above")),
		pick("log-component", "Component", "Any component", func(w *want) *string { return &w.component }, plainChoices(now.read.GetComponents(), "")),
		pick("log-session", "Session", "Any session", func(w *want) *string { return &w.session }, plainChoices(now.read.GetSessions(), "")),
		pick("log-since", "Since", "Any time", func(w *want) *string { return &w.since }, since),
		component.Input(component.InputProps{TextField: component.TextField{Ref: field, Placeholder: "Search the whole log",
			OnSubmit: func(string) { stream.Current.Focus() }, Field: component.Field[string]{Value: state.Bind(typed, setTyped),
				Props: component.Props{Label: "", FlexGrow: 1, MinWidth: 20, MaxWidth: 48, OnKeyDown: func(ev *event.KeyEvent) {
					if ev.Matches("esc") {
						ev.PreventDefault()
						ev.StopPropagation()
						setTyped("")
						stream.Current.Focus()
					}
				}}}}}),
	}
	body := ui.Show(log, func(tape) element.Node {
		if len(shown.records) == 0 {
			if wanted == (want{file: wanted.file}) {
				return ui.Quiet("This log is empty. New records show here as the server writes them.")
			}
			return ui.Empty("No record fits", "The whole log was searched.", ui.Can("Show every record", "a", everything))
		}
		return lines(linesProps{records: shown.records, words: words, ref: stream, selected: state.Bind(selected, choose), open: open})
	})
	return ui.Page(bar, body, standing(standingProps{shown: shown, now: now, held: held != nil, older: wanted.older}),
		recordDialog(recordProps{record: opened, words: words, close: func() { open(nil) },
			narrow: func(change func(*want)) {
				here.Come()
				open(nil)
				filter.Update(func(w want) want { change(&w); return w })
			},
			chat: func(session string) bool { return nav.Chat(opened.GetProfile(), session) }}))
})

func plainChoices(values []string, after string) []component.Choice[string] {
	all := make([]component.Choice[string], len(values))
	for i, v := range values {
		all[i] = component.Choice[string]{Item: component.Item{Label: v + after}, Value: v}
	}
	return all
}

type linesProps struct {
	records  []*logsv1.Record
	words    *lang.Language
	ref      *state.RefObject[*element.Host]
	selected state.Binding[component.LineRange]
	open     func(*logsv1.Record)
}

// letters stand for the levels in one column, so a line keeps its width for the message.
var letters = map[string]string{"trace": "T", "debug": "D", "info": "I", "warn": "W", "error": "E", "fatal": "F", "panic": "P"}

// parts are the widths of what comes before a message: the time, the level and the component.
const (
	timeCells  = 8
	levelAt    = timeCells + 1
	sourceAt   = levelAt + 2
	sourceMost = 12
)

// lines draws records one line each and keeps to the newest until the person scrolls up.
var lines = component.New(func(c *state.Ctx, p linesProps) element.Node {
	t := state.Use(c, app.Theme)
	ui.UseArrival(c, func() ui.Target { return p.ref.Current })
	content := state.UseMemo(c, func() []string {
		all := make([]string, len(p.records))
		for i, r := range p.records {
			all[i] = lineOf(r)
		}
		return all
	}, state.On(len(p.records), first(p.records), last(p.records)))
	ink := map[string]style.Ink{"W": {FG: t.Warning, Attrs: style.Bold}, "E": {FG: t.Danger, Attrs: style.Bold}, "F": {FG: t.Danger, Attrs: style.Bold}, "P": {FG: t.Danger, Attrs: style.Bold}}
	quiet := style.Ink{FG: t.FGSecondary}
	return component.Stream(component.StreamProps{Props: component.Props{Label: "Records", Ref: p.ref, Style: ui.Fill, OnKeyDown: func(ev *event.KeyEvent) {
		if at := p.selected.Get(); ev.Matches("enter") && at.End > at.Start && at.End <= len(p.records) {
			ev.PreventDefault()
			ev.StopPropagation()
			p.open(p.records[at.End-1])
		}
	}}, Content: content, Selected: p.selected, Lines: component.Lines{Highlights: func(_ int, line string) []text.Range {
		if len(line) < sourceAt {
			return nil
		}
		level, known := ink[line[levelAt:levelAt+1]]
		if !known {
			level = quiet
		}
		end := sourceAt + strings.IndexByte(line[sourceAt:]+"  ", ' ')
		return []text.Range{{End: timeCells, Ink: quiet}, {Start: levelAt, End: levelAt + 1, Ink: level}, {Start: sourceAt, End: min(end, len(line)), Ink: quiet}}
	}}})
})

func first(all []*logsv1.Record) *logsv1.Record {
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

func last(all []*logsv1.Record) *logsv1.Record {
	if len(all) == 0 {
		return nil
	}
	return all[len(all)-1]
}

// lineOf writes a record on one line: when, how severe, where from and what.
func lineOf(r *logsv1.Record) string {
	at := strings.Repeat(" ", timeCells)
	if r.GetTime() != nil {
		at = r.GetTime().AsTime().Local().Format(time.TimeOnly)
	}
	letter := letters[r.GetLevel()]
	if letter == "" {
		letter = " "
	}
	source := text.Truncate(r.GetComponent(), sourceMost, "~")
	message, more, _ := strings.Cut(r.GetMessage(), "\n")
	if more != "" {
		message += " ..."
	}
	for _, f := range r.GetFields() {
		message += "  " + f.GetName() + "=" + strings.ReplaceAll(f.GetValue(), "\n", " ")
	}
	return at + " " + letter + " " + source + strings.Repeat(" ", sourceMost+1-text.Width(source)) + message
}

type standingProps struct {
	shown, now  tape
	held, older bool
}

// standing says how much of the log shows and whether new records keep coming.
var standing = component.New(func(c *state.Ctx, p standingProps) element.Node {
	parts := []string{plural(len(p.shown.records), "record", "records")}
	if p.now.read.GetCut() {
		parts[0] = "The newest " + parts[0]
	}
	if p.older {
		parts = append(parts, "older files included")
	}
	if p.held {
		return ui.Status(ui.Attention, strings.Join(append(parts, "held, "+plural(since(p.shown.records, p.now.records), "new record waits", "new records wait")), ", "))
	}
	return ui.Quiet(strings.Join(append(parts, "following"), ", "), style.Style{FlexShrink: style.Off})
})

// since counts the records that came after the last one of before.
func since(before, now []*logsv1.Record) int {
	at := slices.Index(now, last(before))
	return len(now) - at - 1
}

type recordProps struct {
	record *logsv1.Record
	words  *lang.Language
	close  func()
	narrow func(func(*want))
	chat   func(session string) bool
}

// recordDialog shows a record whole, and turns what it holds into a filter.
var recordDialog = component.New(func(c *state.Ctx, p recordProps) element.Node {
	r := p.record
	if r == nil {
		return nil
	}
	facts := []ui.Fact{{Label: "Level", Value: r.GetLevel()}, {Label: "Component", Value: r.GetComponent()}, {Label: "Written by", Value: r.GetCaller()},
		{Label: "Session", Value: r.GetSession()}, {Label: "Profile", Value: r.GetProfile()}}
	if r.GetTime() != nil {
		facts = append([]ui.Fact{{Label: "Time", Value: p.words.When(r.GetTime().AsTime().Local())}}, facts...)
	}
	for _, f := range r.GetFields() {
		facts = append(facts, ui.Fact{Label: f.GetName(), Value: f.GetValue()})
	}
	facts = slices.DeleteFunc(facts, func(f ui.Fact) bool { return f.Value == "" })
	var commands []ui.Command
	if r.GetComponent() != "" {
		commands = append(commands, ui.Can("Only this component", "c", func() { p.narrow(func(w *want) { w.component = r.GetComponent() }) }))
	}
	if r.GetSession() != "" {
		commands = append(commands, ui.Can("Only this session", "s", func() { p.narrow(func(w *want) { w.session = r.GetSession() }) }),
			ui.Can("Open the chat", "o", func() { p.chat(r.GetSession()) }))
	}
	return ui.Dialog(component.DialogProps{Title: "Record", Width: style.Clamp(40, style.Full-6, 100), Open: state.Bind(true, func(bool) { p.close() })},
		component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, component.Text(r.GetMessage(), ui.Prose), ui.Sheet(facts...), recordKeys(keysProps{commands})))
})

type keysProps struct{ commands []ui.Command }

var recordKeys = component.New(func(c *state.Ctx, p keysProps) element.Node {
	ui.UseCommands(c, p.commands...)
	return ui.Buttons(false, p.commands...)
})
