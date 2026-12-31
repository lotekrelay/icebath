package storage

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// task is one kind of upkeep of the store of conversations.
type task struct {
	kind    sessionsv1.Task
	check   bool   // It is the check of a repair, which changes nothing.
	group   string // Where it stands in the list.
	name    string
	about   string // What it does, in a few words.
	why     string // What it does and when a person wants it.
	do      string // The label of what runs it.
	looks   bool   // It can say first what it would do.
	asks    string // What the question before it says. A task that can look first asks with what it found as well. Empty asks nothing.
	danger  bool   // It deletes something.
	options string // The label of its form, empty for none.
}

const (
	inStore  = "The store"
	upkeep   = "Upkeep"
	tidying  = "Tidy conversations"
	mendings = "Check and repair"
)

// tasks lists the upkeep in the order of the page.
var tasks = []task{
	{kind: sessionsv1.Task_TASK_OPTIMIZE, group: upkeep, name: "Compact the database", about: "Gives free space back to the disk", do: "Compact",
		why: "Merges the search index and rewrites the database file without the space that deleted conversations left in it. Run it after you deleted a lot. Conversations wait to be saved while it runs."},
	{kind: sessionsv1.Task_TASK_OPTIMIZE_STORAGE, group: upkeep, name: "Rebuild the search index", about: "When search misses messages", do: "Rebuild", looks: true, options: "With options",
		why: "Builds the index that search uses again, in a compact form, and then compacts the database. It goes on where an interrupted rebuild stopped, and does nothing while the index is in order."},
	{kind: sessionsv1.Task_TASK_ORPHANS, group: tidying, name: "Reconnect lost chats", about: "Conversations without their chat app", do: "Reconnect", looks: true, options: "With options",
		why:  "Finds conversations of chat apps that no longer know which chat they belong to, and gives each the chat of the conversation it continued.",
		asks: "Each conversation gets the chat it was matched with."},
	{kind: sessionsv1.Task_TASK_RETITLE_SKILLS, group: tidying, name: "Retitle conversations", about: "Titles that only name a skill", do: "Retitle", looks: true,
		why:  "Conversations that opened with a skill can carry the skill's name as their title. This titles them after what you asked for. A title you chose stays.",
		asks: "Titles you chose yourself stay."},
	{kind: sessionsv1.Task_TASK_DELETE_EMPTY, group: tidying, name: "Delete empty conversations", about: "Ended without a message", do: "Delete them", looks: true, danger: true,
		why:  "Deletes conversations that ended without a single message. Archived and pinned ones stay.",
		asks: "Archived and pinned conversations stay."},
	{kind: sessionsv1.Task_TASK_SWEEP_EMPTY, group: tidying, name: "Sweep up abandoned ones", about: "Opened, never used, a day old", do: "Sweep them up", looks: true, danger: true,
		why:  "Deletes what windows, schedules, boards and subagents opened more than a day ago and never wrote in.",
		asks: "Conversations with messages stay."},
	{kind: sessionsv1.Task_TASK_BARE_MARKERS, group: tidying, name: "Clear bare tool markers", about: "Replies that show only a marker", do: "Clear them", looks: true, options: "With options",
		why:  "Some models saved the marker of a tool call as the text of a reply. This clears that text. The tool calls and their results stay.",
		asks: "The tool calls and their results stay."},
	{kind: sessionsv1.Task_TASK_REPAIR, check: true, group: mendings, name: "Check the database", about: "Changes nothing", do: "Check",
		why: "Opens the database, reads its structure and its search index, and says whether anything is damaged."},
	{kind: sessionsv1.Task_TASK_REPAIR, group: mendings, name: "Repair the database", about: "When it does not open cleanly", do: "Repair", options: "With options",
		why:  "Repairs the structure of the database and its search index, and keeps every conversation it can read. A database that is in order stays as it is.",
		asks: "The database is copied beside itself first. One that another version of icebath made is moved aside, and icebath starts a new one."},
	{kind: sessionsv1.Task_TASK_RECOVER, group: mendings, name: "Rescue a damaged database", about: "When a repair failed", do: "Rescue", options: "Choose the files",
		why: "Reads a damaged database without changing it and copies every conversation it can read into a new file, with a report. Use it when a repair failed."},
	{kind: sessionsv1.Task_TASK_JOURNAL_MODE, group: mendings, name: "Switch the journal mode", about: "For disks that cannot share a log", do: "Switch", options: "Choose the mode",
		why:  "SQLite writes changes to a log beside the database (wal), which is fast, or to a journal it deletes after each change (delete), which also works on network and shared disks.",
		asks: "No other process may have the database open."},
}

// work is one run of a task.
type work struct {
	kind    sessionsv1.Task
	look    bool // It says what it would do and changes nothing.
	force   bool // It goes ahead although another process has the database open.
	bare    bool // It makes no backup first.
	keep    bool // It leaves the file as large as it is.
	partial bool // It takes what is readable although some is not.
	mode    string
	path    string // Another database than the store.
	output  string
	folder  string
	report  string
	rows    int
	gap     int
	why     string // What the server said that makes the person decide again.
}

const (
	usualRows = 1000 // Rows a rescue copies at a time.
	usualGap  = 900  // Seconds between a conversation that lost its chat and the one it continued.
)

func (t task) usual() work {
	return work{kind: t.kind, look: t.check, rows: usualRows, gap: usualGap}
}

func (w work) request() *sessionsv1.MaintainRequest {
	r := &sessionsv1.MaintainRequest{Task: w.kind, Force: w.force, Backup: !w.bare, NoVacuum: w.keep, Path: strings.TrimSpace(w.path)}
	switch w.kind {
	case sessionsv1.Task_TASK_REPAIR:
		r.CheckOnly = w.look
	case sessionsv1.Task_TASK_RECOVER:
		r.CheckOnly, r.Report, r.WorkDir, r.ChunkSize = w.look, strings.TrimSpace(w.report), strings.TrimSpace(w.folder), int32(w.rows)
		if !w.look {
			r.Output, r.AllowPartial = strings.TrimSpace(w.output), w.partial
		}
	case sessionsv1.Task_TASK_JOURNAL_MODE:
		r.Mode = w.mode
	case sessionsv1.Task_TASK_ORPHANS:
		r.GapSeconds, r.DryRun = new(int32(w.gap)), w.look
	default:
		r.DryRun = w.look
	}
	return r
}

// said is what a task told on its way.
type said struct {
	of    work
	lines []archive.Line
	held  string // Why it did not start: another process has the database open.
}

var tones = map[sessionsv1.Tone]ui.State{sessionsv1.Tone_TONE_GOOD: ui.Good, sessionsv1.Tone_TONE_WARN: ui.Attention, sessionsv1.Tone_TONE_BAD: ui.Failed}

// maintain runs a task to its end, telling each line, and judges its last message. far says that the server is another process.
func maintain(ctx context.Context, w *icebath.Client, far bool, p work, tell func(said)) (said, *sessionsv1.MaintainResponse, link.Outcome, error) {
	now := said{of: p}
	tell(now)
	request := p.request()
	request.Profile = link.In(ctx, request.GetProfile()) // The window may have gone on to another profile since.
	last, err := w.MaintainSessions(ctx, request, func(m *sessionsv1.MaintainResponse) {
		line := clean(m.GetLine())
		if p.look {
			line = withoutOrders(line)
		}
		if line != "" && !m.GetDone() {
			now.lines = append(slices.Clip(now.lines), archive.Line{Text: line, State: tones[m.GetTone()]})
			tell(now)
		}
	})
	if failed, ok := errors.AsType[*connect.Error](err); ok && far && !failed.IsRemote() && ctx.Err() == nil {
		// The connection broke, which the transport says in words for a program.
		return now, nil, link.Outcome{Tone: link.Broke, Said: "The connection to the server broke before it said how this ended.",
			Next: "Part of it may be done, so check before you run it again.", Err: err}, nil
	}
	if err != nil {
		return now, nil, link.Outcome{}, err
	}
	line := clean(last.GetLine())
	switch {
	case last.GetFailed():
		if last.GetHeld() {
			now.held = line
			tell(now)
		}
		return now, last, link.Judge(false, line, ""), nil
	case last.GetUnneeded():
		return now, last, link.Outcome{Said: cmp.Or(line, "There was nothing to do.")}, nil
	}
	// The last message says nothing itself. The verdict is the last line with a tone, with what the server said after it.
	out, verdict := link.Outcome{}, 0
	for verdict < len(now.lines)-1 && strings.HasSuffix(now.lines[verdict].Text, "...") {
		verdict++ // It only says what it does now.
	}
	for i, l := range now.lines {
		if l.State != ui.Plain {
			verdict = i
		}
		if l.State == ui.Attention || l.State == ui.Failed {
			out.Tone = link.Warned
		}
	}
	var spoken []string
	for _, l := range now.lines[verdict:] {
		spoken = append(spoken, l.Text)
	}
	if now.lines = now.lines[:verdict]; p.look {
		// What would change comes before what cannot.
		now.lines = slices.Clone(now.lines)
		slices.SortStableFunc(now.lines, func(a, b archive.Line) int { return rank(a.State) - rank(b.State) })
	}
	tell(now)
	out.Said = cmp.Or(strings.Join(spoken, "\n"), line, "It is done.")
	return now, last, out, nil
}

func rank(s ui.State) int {
	if s == ui.Attention {
		return 1
	}
	return 0
}

// useTask is a hook that runs one task. What changes something asks first, with what the task found when it can look first.
func useTask(c *state.Ctx, t task, done func()) link.Doing[work, said] {
	far := state.Use(c, state.Use(c, link.Current).Server()).Reach.Server != ""
	return link.Task(c, link.Job[work, said]{Name: t.name, Inline: true, Done: func(work, link.Outcome) { done() },
		Run: func(ctx context.Context, w *icebath.Client, p work, tell func(said)) (link.Outcome, error) {
			if q := t.question(p); q != nil && !link.Consented(ctx) {
				if t.looks {
					look := p
					look.look = true
					found, last, out, err := maintain(ctx, w, far, look, tell)
					if err != nil || !out.OK() || last.GetUnneeded() {
						found.of = p
						tell(found)
						return out, err
					}
					q.Text = strings.TrimSpace(found.text() + "\n" + out.Said + "\n" + q.Text)
				}
				return link.Outcome{Ask: q}, nil
			}
			_, _, out, err := maintain(ctx, w, far, p, tell)
			return out, err
		}})
}

// question returns what to ask before a run, nil for one that changes nothing a person would miss.
func (t task) question(p work) *link.Question {
	q := &link.Question{Title: t.name + "?", Text: t.asks, Yes: t.do, Danger: t.danger || p.force || p.bare && t.kind == sessionsv1.Task_TASK_REPAIR}
	switch {
	case p.look:
		return nil
	case p.force:
		q.Title, q.Yes = t.name+" anyway?", t.do+" anyway"
		q.Text = strings.TrimSpace(p.why + "\nAnother process that writes to the store may have to wait until this is over.")
	case t.kind == sessionsv1.Task_TASK_REPAIR && p.bare:
		q.Text = "No copy of the database is made first, so a repair that goes wrong cannot be undone. One that another version of icebath made is moved aside, and icebath starts a new one."
	case t.kind == sessionsv1.Task_TASK_BARE_MARKERS && p.bare:
		q.Text += " No copy of the database is made first."
	case t.asks == "":
		return nil
	}
	return q
}

// text puts what a look found into the question that follows it: the first few things that would change. What cannot change is in the
// list behind the question.
func (s said) text() string {
	const most = 3
	var lines []string
	for _, l := range s.lines {
		if l.State != ui.Attention && !strings.HasSuffix(l.Text, "...") {
			lines = append(lines, l.Text)
		}
	}
	if more := len(lines) - most; more > 0 {
		lines = append(lines[:most], "And "+strconv.Itoa(more)+" more.")
	}
	return strings.Join(lines, "\n")
}

// withoutOrders leaves out what a dry run says about how to go on, which the buttons do here.
func withoutOrders(line string) string {
	sentences := strings.SplitAfter(line, ". ")
	sentences = slices.DeleteFunc(sentences, func(s string) bool {
		return strings.HasPrefix(s, "Run ") || strings.HasPrefix(s, "Re-run ")
	})
	line = strings.TrimSpace(strings.Join(sentences, ""))
	if would, found := strings.CutPrefix(line, "Dry run: w"); found {
		line = "W" + would
	}
	return line
}

// commands returns what can be done with a task. busy says that another one runs.
func (t task) commands(d link.Doing[work, said], busy bool, options func()) []ui.Command {
	if d.Pending() {
		return []ui.Command{ui.Can("Stop", "x", d.Cancel)}
	}
	var all []ui.Command
	if s := d.State(); s.held != "" {
		again := s.of
		again.force, again.why = true, s.held
		all = append(all, ui.Do(t.do+" anyway", "f", d, again))
	}
	if s := d.State(); s.of.path != "" && s.of.look && t.kind == sessionsv1.Task_TASK_REPAIR {
		mend := s.of
		mend.look = false
		all = append(all, ui.Do(t.do+" that file", "p", d, mend))
	}
	usual := t.usual()
	if t.looks {
		look := usual
		look.look = true
		all = append(all, ui.Do("See what it would do", "l", d, look))
	}
	if t.kind != sessionsv1.Task_TASK_RECOVER && t.kind != sessionsv1.Task_TASK_JOURNAL_MODE {
		all = append(all, ui.Do(t.do, "u", d, usual))
	}
	if t.options != "" {
		all = append(all, ui.Can(t.options, "o", options))
	}
	for i := range all {
		all[i].Disabled = all[i].Disabled || busy
	}
	return all
}

// row says how the last run of the task went.
func (t task) row(d link.Doing[work, said]) (ui.State, string) {
	out, over := d.Outcome()
	switch {
	case d.Pending():
		return ui.Working, "running"
	case d.State().held != "":
		return ui.Attention, "in use elsewhere"
	case !over:
		return ui.Plain, ""
	case errors.Is(out.Err, context.Canceled) && out.Text() == "": // The person said no.
		return ui.Plain, ""
	case errors.Is(out.Err, context.Canceled):
		return ui.Plain, "stopped"
	case !out.OK():
		return ui.Failed, "failed"
	case d.State().of.look && !t.check:
		return ui.Plain, "looked"
	}
	return ui.StateOf(out.Tone), "done"
}

// result shows how a task ended, or that it runs. It stands above everything else, since what the task said can be long.
func result(d link.Doing[work, said]) element.Node {
	if d.Pending() {
		return component.Progress(component.ProgressProps{Indeterminate: true, Style: style.Style{MaxWidth: 60, FlexShrink: style.Off}})
	}
	if out, _ := d.Outcome(); out.Text() == "" && d.State().held != "" {
		return ui.Status(ui.Failed, d.State().held)
	}
	return ui.Outcome(d)
}

// progress shows what a task said on its way.
func progress(d link.Doing[work, said]) element.Node {
	now := d.State()
	const most = 200
	var lines []element.Node
	for _, l := range now.lines[max(0, len(now.lines)-most):] {
		lines = append(lines, component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, ui.Mark(l.State), component.Text(l.Text, ui.Prose, ui.Fill)))
	}
	if len(lines) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, lines...)
}

type optionsProps struct {
	task   task
	value  state.Binding[work]
	run    func(work)
	remote bool
}

// optionsForm asks for what a run of a task can take. It keeps what the person chose, also when the task then fails.
var optionsForm = component.New(func(c *state.Ctx, p optionsProps) element.Node {
	look := func(w work) { w.look = true; p.run(w) }
	return component.Form(component.FormProps[work]{Value: p.value, Action: func(_ context.Context, w work) error {
		p.run(w)
		return nil
	}, Render: func(w state.Binding[work]) element.Node {
		file := func(label, hint string, need, first bool, at func(*work) *string) element.Node {
			return component.Input(component.InputProps{Label: label, Hint: hint, Required: need, AutoFocus: first, Value: w.Field(at)})
		}
		box := func(label, hint string, first bool, value state.Prop[bool]) element.Node {
			return component.Checkbox(component.ToggleProps{Label: label, Hint: hint, AutoFocus: first, Value: value})
		}
		not := func(b bool) bool { return !b }
		backup := w.Field(func(w *work) *bool { return &w.bare }).Map(not, not)
		other := "Leave it empty for the store of this server."
		submit := component.Button(component.ButtonProps{Label: p.task.do, Submit: true})
		var fields []element.Node
		var extra element.Node
		switch p.task.kind {
		case sessionsv1.Task_TASK_OPTIMIZE_STORAGE:
			fields = append(fields, box("Compact the database afterwards", "Without it the file stays as large as it is, and the rebuild needs less free disk space.", true,
				w.Field(func(w *work) *bool { return &w.keep }).Map(not, not)))
		case sessionsv1.Task_TASK_ORPHANS:
			fields = append(fields, component.NumberInput(component.NumberInputProps{Number: component.Number{Field: component.Field[float64]{
				Props: component.Props{Label: "Seconds between the two conversations", AutoFocus: true}, Hint: "How far apart a conversation and the one it continued may be. 0 takes only an exact match.",
				Value: w.Field(func(w *work) *int { return &w.gap }).Map(func(n int) float64 { return float64(n) }, func(n float64) int { return int(n) })}, Max: 7 * 86400, Step: 60}}))
		case sessionsv1.Task_TASK_BARE_MARKERS:
			fields = append(fields, box("Copy the database first", "The copy stays beside the database.", true, backup))
		case sessionsv1.Task_TASK_REPAIR:
			fields = append(fields, file("Database file", other, false, true, func(w *work) *string { return &w.path }),
				box("Copy the database first", "The copy stays beside the database.", false, backup))
			extra = ui.Button(ui.Can("Only check it", "", func() { look(w.Get()) }), false)
		case sessionsv1.Task_TASK_RECOVER:
			fields = append(fields, file("Damaged database", "It is only read.", true, true, func(w *work) *string { return &w.path }),
				file("New database", "A file that does not exist. Leave it empty to only check what is readable.", false, false, func(w *work) *string { return &w.output }),
				box("Take what is readable although some is not", "", false, w.Field(func(w *work) *bool { return &w.partial })),
				file("Report", "Leave it empty to write it beside the new database.", false, false, func(w *work) *string { return &w.report }),
				file("Folder to work in", "It needs room for a copy of the damaged database.", false, false, func(w *work) *string { return &w.folder }),
				component.NumberInput(component.NumberInputProps{Number: component.Number{Field: component.Field[float64]{Props: component.Props{Label: "Rows at a time"},
					Value: w.Field(func(w *work) *int { return &w.rows }).Map(func(n int) float64 { return float64(n) }, func(n float64) int { return int(n) })}, Min: 1, Max: 100000, Step: 100}}))
			if strings.TrimSpace(w.Get().output) == "" {
				submit = component.Button(component.ButtonProps{Label: "Check what is readable", Submit: true})
			}
		case sessionsv1.Task_TASK_JOURNAL_MODE:
			fields = append(fields, component.RadioGroup(component.RadioGroupProps[string]{Label: "Journal mode", Required: true, AutoFocus: true, Value: w.Field(func(w *work) *string { return &w.mode }),
				Options: []component.Choice[string]{{Label: "Write-ahead log (wal)", Value: "wal"}, {Label: "Journal deleted after each change (delete)", Value: "delete"}}}),
				file("Database file", other, false, false, func(w *work) *string { return &w.path }))
		}
		var where element.Node
		if p.remote && (p.task.kind == sessionsv1.Task_TASK_RECOVER || p.task.kind == sessionsv1.Task_TASK_REPAIR || p.task.kind == sessionsv1.Task_TASK_JOURNAL_MODE) {
			where = ui.Status(ui.Attention, "The files are on the server's computer, and only a window there may name them.")
		}
		return component.Col(component.Props{Gap: 1}, append(append([]element.Node{ui.Quiet(p.task.why, ui.Prose), where}, fields...),
			component.Row(component.Props{Gap: 1}, submit, extra))...)
	}})
})
