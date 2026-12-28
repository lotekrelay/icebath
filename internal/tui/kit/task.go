package kit

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"
)

// Task is server work that takes time and reports its progress, such as an install or a backup.
type Task struct {
	Title string                                    // Describes the work
	Run   func(ctx context.Context, log *Log) error // Does the work and writes its progress to the log
	Done  func(err error)                           // Called after the work ends, with the error that Run returned
}

// Running is a task that was started, with its log and its state.
type Running struct {
	ID      int64
	Title   string
	Started time.Time
	Log     *Log
	stop    context.CancelFunc
	state   *state.Store[RunState]
}

// RunState is a task's current state.
type RunState struct {
	Ended  bool   // The task has finished
	Failed string // Error text, empty unless the task failed
	Took   time.Duration
}

// State returns the task's state, for use with state.Use.
func (r *Running) State() state.Usable[RunState] {
	return r.state
}

// Peek returns the task's current state.
func (r *Running) Peek() RunState {
	return r.state.Get()
}

// Stop ends the task, to the extent that the server allows it.
func (r *Running) Stop() {
	r.stop()
}

// UseTasks returns the tasks that were started in this program, newest first.
func UseTasks(c *state.Ctx) []*Running {
	return state.Use(c, Use(c).runs)
}

// Task starts a task and shows its log in a dialog. The task keeps running after the dialog is closed, and the task list can show
// the log again.
func (e *Env) Task(t Task) *Running {
	ctx, stop := context.WithCancel(e.life)
	run := &Running{
		ID: e.seq.Add(1), Title: t.Title, Started: time.Now(), Log: NewLog(), stop: stop,
		state: state.NewStore(RunState{}),
	}
	e.runs.Update(func(all []*Running) []*Running {
		all = append([]*Running{run}, all...)
		if len(all) > 50 {
			all = slices.Clone(all[:50])
		}
		return all
	})
	go func() {
		err := t.Run(ctx, run.Log)
		stopped := ctx.Err() != nil
		stop()
		ended := RunState{Ended: true, Took: time.Since(run.Started)}
		switch {
		case err != nil && stopped:
			ended.Failed = T("Stopped.")
			run.Log.Say(style.Warning, ended.Failed)
		case err != nil:
			ended.Failed = Said(err)
			run.Log.Say(style.Danger, ended.Failed)
		}
		run.Log.Progress("", 0, 0)
		run.state.Set(ended)
		if t.Done != nil {
			t.Done(err)
		}
		if e.life.Err() == nil {
			if ended.Failed != "" {
				e.Notify(style.Danger, t.Title, ended.Failed)
			} else {
				e.Notify(style.Success, t.Title, T("Done."))
			}
		}
	}()
	e.ShowTask(run)
	return run
}

// ShowTask shows a task's log in a dialog.
func (e *Env) ShowTask(run *Running) {
	e.Dialog(Dialog{Title: run.Title, Width: style.Pct(80), Body: func(shut func()) element.Node {
		return taskBody(taskProps{run: run, shut: shut})
	}})
}

type taskProps struct {
	run  *Running
	shut func()
}

var taskBody = component.New(func(c *state.Ctx, props taskProps) element.Node {
	now := state.Use(c, props.run.state)
	var status element.Node
	var buttons []element.Node
	switch {
	case !now.Ended:
		status = component.Spinner(component.SpinnerProps{Props: component.Props{Label: T("Running")}})
		buttons = append(buttons,
			component.Button(component.ButtonProps{Props: component.Props{
				Label: T("Stop"), Listeners: listen(props.run.Stop),
				Style: style.Style{Height: 1, Surface: style.Surface{Tone: style.Danger}},
			}}),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: T("Keep running in the background"), Style: style.Style{Height: 1}, Listeners: listen(props.shut),
			}}),
		)
	case now.Failed != "":
		status = Toned(T("Failed after %s.", Span(now.Took.Round(time.Second))), style.Danger)
	default:
		status = Toned(T("Done in %s.", Span(now.Took.Round(time.Second))), style.Success)
	}
	if now.Ended {
		buttons = append(buttons, component.Button(component.ButtonProps{Props: component.Props{
			Label: T("Close"), AutoFocus: true, Listeners: listen(props.shut),
			Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
		}}))
	}
	// The log uses the room that the terminal has left, so that the status and the buttons below it are always visible.
	room := state.Use(c, app.Viewport).H - 10
	return component.Col(component.Props{Gap: 1},
		LogView(LogProps{Log: props.run.Log, Style: style.Style{Height: style.Cells(min(max(room, 4), 16))}}),
		component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			status, component.Spacer(), element.Fragment(buttons...)),
	)
})

// Log is a task's output so far. It is safe to write to from any goroutine.
type Log struct {
	lines *state.Store[logLines]
}

type logLines struct {
	lines    []string
	progress string
	share    float64 // From 0 to 1, or negative if it is not known
}

// logMost is the maximum number of lines in a log.
const logMost = 5000

// NewLog returns an empty log.
func NewLog() *Log {
	return &Log{lines: state.NewStore(logLines{share: -1})}
}

// Say adds a line in a tone's color. Text with several lines adds several lines.
func (l *Log) Say(tone style.Tone, said string) {
	said = strings.TrimRight(said, "\r\n")
	var add []string
	for _, line := range strings.Split(said, "\n") {
		add = append(add, paint(tone, clean(line)))
	}
	l.lines.Update(func(now logLines) logLines {
		now.lines = append(slices.Clone(now.lines), add...)
		if over := len(now.lines) - logMost; over > 0 {
			now.lines = now.lines[over:]
		}
		return now
	})
}

// Line adds a plain line.
func (l *Log) Line(said string) {
	l.Say(style.ToneAuto, said)
}

// Quiet adds a line in a less prominent color, for example for a detail.
func (l *Log) Quiet(said string) {
	l.Say(style.Neutral, said)
}

// Raw adds a program's output unchanged, with its own colors.
func (l *Log) Raw(output string) {
	output = strings.TrimRight(output, "\r\n")
	if output == "" {
		return
	}
	add := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	l.lines.Update(func(now logLines) logLines {
		now.lines = append(slices.Clone(now.lines), add...)
		if over := len(now.lines) - logMost; over > 0 {
			now.lines = now.lines[over:]
		}
		return now
	})
}

// Progress replaces the line that describes the task's current step. If total is positive, it also shows how much is done. Empty
// text removes the line.
func (l *Log) Progress(said string, done, total float64) {
	l.lines.Update(func(now logLines) logLines {
		now.progress, now.share = clean(said), -1
		if total > 0 {
			now.share = min(max(done/total, 0), 1)
		}
		return now
	})
}

// Event adds a line with every field that is set in a stream message. A view that knows the message type can write a better line
// itself.
func (l *Log) Event(m proto.Message) {
	if m == nil {
		return
	}
	var parts []string
	r := m.ProtoReflect()
	r.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsList() || fd.IsMap():
			parts = append(parts, Humanize(string(fd.Name()))+": "+JSON(holderOf(r, fd)))
		default:
			parts = append(parts, Humanize(string(fd.Name()))+": "+FieldText(fd, v))
		}
		return true
	})
	slices.Sort(parts)
	if len(parts) > 0 {
		l.Line(strings.Join(parts, "  "))
	}
}

// holderOf returns a message with only one field copied from m.
func holderOf(m protoreflect.Message, fd protoreflect.FieldDescriptor) proto.Message {
	holder := m.New()
	holder.Set(fd, m.Get(fd))
	return holder.Interface()
}

// clean returns text without the escape sequences that move the cursor or change colors.
func clean(s string) string {
	return text.Strip(strings.ReplaceAll(s, "\t", "    "))
}

// paint returns a line in a tone's color, using escape sequences that the log view understands.
func paint(tone style.Tone, line string) string {
	code := ""
	switch tone {
	case style.Success:
		code = "32"
	case style.Warning:
		code = "33"
	case style.Danger:
		code = "31"
	case style.Primary:
		code = "1"
	case style.Secondary:
		code = "36"
	case style.Neutral:
		code = "2"
	}
	if code == "" || line == "" {
		return line
	}
	return "\x1b[" + code + "m" + line + "\x1b[0m"
}

// LogProps are the props for LogView.
type LogProps struct {
	Log    *Log
	Search bool        // Shows a search field
	Style  style.Style // Log style. If the height is not set, the log fills the remaining room.
}

// LogView shows a log as it grows, with the task's current step below it.
func LogView(props LogProps) element.Node {
	return logView(props)
}

var logView = component.New(func(c *state.Ctx, props LogProps) element.Node {
	now := state.Use(c, props.Log.lines)
	var progress element.Node
	if now.progress != "" || now.share >= 0 {
		bar := component.ProgressProps{Props: component.Props{Label: now.progress}, Indeterminate: now.share < 0}
		if now.share >= 0 {
			bar.Value, bar.ShowPercent = now.share, true
		}
		progress = component.Col(component.Props{FlexShrink: style.Off},
			Quiet(now.progress), component.Progress(bar))
	}
	look := props.Style
	if look.Height == style.Auto {
		look = style.Merge(Fill, look)
	}
	return component.Col(component.Props{Style: look},
		component.Stream(component.StreamProps{
			// A line that is longer than the view wraps to the next row, so that the task's output is never cut off.
			Props:   component.Props{Label: T("Log"), Style: style.Merge(Fill, style.Style{TextWrap: style.WrapWord})},
			Content: now.lines, ANSI: true, Search: component.Filter{Show: props.Search},
		}),
		progress,
	)
})

// Each reads a server stream to its end and passes every message to each. It closes the stream.
func Each[M any, S interface {
	Receive() (*M, error)
	Close() error
}](stream S, each func(*M)) error {
	defer stream.Close()
	for {
		m, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		each(m)
	}
}
