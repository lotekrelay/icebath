package ground

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// running is the background processes as the server last told, and when that was, since each tells how long it had run by then.
type running struct {
	all []*terminalv1.Process
	at  time.Time
}

// processesView follows the background processes of the conversation, those of the conversations it continues and of its subagents included.
var processesView = component.View(func(c *state.Ctx) element.Node {
	chat, nav := state.Use(c, thread.Current), state.Use(c, shell.Current)
	var elsewhere []ui.Command
	if _, ok := nav.Registry().Target("services"); ok {
		every := ui.Can("Every process", "o", func() { nav.Open("services", "") })
		elsewhere = append(elsewhere, every)
	}
	ui.UseCommands(c, elsewhere...)
	if chat.ID == "" {
		return nothingRuns("This conversation has not started, so nothing runs for it.", elsewhere)
	}
	return processFeed(elsewhere)
})

var processFeed = component.New(func(c *state.Ctx, elsewhere []ui.Command) element.Node {
	chat := state.Use(c, thread.Current)
	live := link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.ProcessesFollower {
		return w.FollowProcesses(ctx, &terminalv1.WatchRequest{Profile: chat.Profile, SessionId: chat.ID}, func(*terminalv1.WatchResponse) { changed() }, opts)
	}, func(f *icebath.ProcessesFollower) running { return running{f.Processes(), time.Now()} }, chat.Profile, chat.ID)
	return ui.Show(live, func(r running) element.Node {
		if len(r.all) == 0 {
			return nothingRuns("A server, a watcher or a long build that the agent starts shows here with its output.", elsewhere)
		}
		// Those that run come first, and the newest of each kind before the others.
		all := slices.Clone(r.all)
		slices.Reverse(all)
		slices.SortStableFunc(all, func(a, b *terminalv1.Process) int { return rank(a) - rank(b) })
		return processList(processesProps{running{all, r.at}, elsewhere})
	})
})

// nothingRuns says that there is no process, and leads to those of the other conversations.
func nothingRuns(why string, elsewhere []ui.Command) element.Node {
	if len(elsewhere) == 0 {
		return note("Processes", why)
	}
	return ui.Empty("Nothing runs in the background", why, elsewhere[0])
}

func rank(p *terminalv1.Process) int {
	if p.GetStatus() == "running" {
		return 0
	}
	return 1
}

type processesProps struct {
	running
	elsewhere []ui.Command
}

var processList = component.New(func(c *state.Ctx, p processesProps) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	_, tick := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	state.UseInterval(c, time.Second, func() { tick(struct{}{}) })
	selected, choose := state.UseState(c, chat.About)
	state.UseEffect(c, func() state.Cleanup { // A command can name a process while the panel is open.
		if chat.About != "" {
			choose(chat.About)
		}
		return nil
	}, state.On(chat.About))
	at := max(slices.IndexFunc(p.all, func(k *terminalv1.Process) bool { return k.GetId() == selected }), 0)
	one := p.all[at]
	live := slices.ContainsFunc(p.all, func(k *terminalv1.Process) bool { return rank(k) == 0 })

	kill := link.Do(c, link.Act[target]{Name: "Stop the process", Inline: true, Ask: func(t target) *link.Question {
		return &link.Question{Title: "Stop this process?", Text: t.command + "\n\nIt is killed at once and gets no time to finish.", Yes: "Stop it", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
		done, err := terminalv1connect.NewProcessServiceClient(conn).Kill(ctx, &terminalv1.KillRequest{Id: t.id, Profile: chat.Profile, RequestId: request()})
		if err != nil || done.GetStatus() == "killed" {
			return link.Outcome{}, err
		}
		return link.Judge(done.GetStatus() == "already_exited", cmp.Or(done.GetError(), "It had ended already."), ""), nil
	}})
	stop := link.Do(c, link.Act[struct{}]{Name: "Stop every process", Inline: true, Ask: func(struct{}) *link.Question {
		return &link.Question{Title: "Stop everything that runs here?", Text: "Every background process of this conversation is killed, those of its subagents included.", Yes: "Stop all", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := terminalv1connect.NewProcessServiceClient(conn).Stop(ctx, &terminalv1.StopRequest{SessionId: chat.ID, Profile: chat.Profile, RequestId: request()})
		return link.Did("Stopped " + count(words, int64(done.GetKilled()), "process", "processes") + "."), err
	}})
	end := ui.Do("Stop", "x", kill, target{one.GetId(), one.GetCommand()})
	end.Disabled = end.Disabled || rank(one) != 0
	every := ui.Do("Stop all", "a", stop, struct{}{})
	every.Disabled = every.Disabled || !live
	ui.UseCommands(c, end, every)
	return component.Col(ui.Filling(component.Props{Gap: 1, When: style.When{style.MaxHeight(14): {Gap: style.Zero}}}),
		component.List(component.ListProps[*terminalv1.Process]{Ref: list, Label: "Processes", Items: p.all, ItemKey: (*terminalv1.Process).GetId, ItemText: (*terminalv1.Process).GetCommand,
			Selected: state.Bind(one.GetId(), choose), Style: short(len(p.all)),
			Render: func(e component.Entry[*terminalv1.Process]) element.Node {
				mark, word := standing(words, e.Item, time.Since(p.at))
				return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(mark), component.Text(oneLine(e.Item.GetCommand()), ui.Line, ui.Fill), ui.Quiet(word, style.Style{FlexShrink: style.Off, TextWrap: style.WrapNone}))
			}}),
		output(outputProps{process: one, whose: whose(chat, one)}).Key(one.GetId()),
		ui.Outcome(kill), ui.Outcome(stop), foot(append([]ui.Command{end, every}, p.elsewhere...)...))
})

type target struct{ id, command string }

// whose says that a process belongs to another session than the one on screen.
func whose(chat thread.Chat, p *terminalv1.Process) string {
	if p.GetSessionId() != "" && p.GetSessionId() != chat.ID {
		return "Started by a subagent or before the last summary. "
	}
	return ""
}

// standing says how a process does. since is how long ago the server told.
func standing(words *lang.Language, p *terminalv1.Process, since time.Duration) (ui.State, string) {
	if rank(p) == 0 {
		return ui.Working, "running " + words.Span((time.Duration(p.GetUptimeSeconds())*time.Second + since).Truncate(time.Second))
	}
	switch p.GetCompletionReason() {
	case "killed":
		return ui.Off, "stopped"
	case "lost":
		return ui.Attention, "lost"
	case "failed_start":
		return ui.Failed, "did not start"
	}
	switch {
	case !p.GetHasExitCode():
		return ui.Off, "ended"
	case p.GetExitCode() == 0:
		return ui.Good, "exit 0"
	}
	return ui.Failed, "exit " + words.Number(p.GetExitCode())
}

// tape is the output of a process as far as the window keeps it.
type tape struct {
	lines []string // The lines that are complete.
	last  string   // The line being written.
	cut   bool     // Earlier output is gone.
}

// tapeMost is how many lines of a process the window keeps.
const tapeMost = 5000

// with returns the tape with more output. The lines of t are never written to, since the screen may still draw them.
func (t tape) with(o icebath.ProcessOutput) tape {
	if o.Over {
		t = tape{}
	}
	t.cut = t.cut || o.Truncated
	parts := strings.Split(t.last+o.Text, "\n")
	t.lines, t.last = append(t.lines, parts[:len(parts)-1]...), parts[len(parts)-1]
	if over := len(t.lines) - tapeMost; over > 0 {
		t.lines, t.cut = t.lines[over:], true
	}
	return t
}

func (t tape) all() []string {
	all := t.lines
	if t.last != "" {
		all = append(slices.Clip(all), t.last)
	}
	drawn := make([]string, len(all))
	for i, line := range all {
		// A program that redraws its line, such as a progress bar, shows the newest state of it.
		line = strings.TrimSuffix(line, "\r")
		drawn[i] = line[strings.LastIndexByte(line, '\r')+1:]
	}
	return drawn
}

type outputProps struct {
	process *terminalv1.Process
	whose   string
}

// output follows what a process writes, and types into one that runs with a terminal.
var output = component.New(func(c *state.Ctx, p outputProps) element.Node {
	chat := state.Use(c, thread.Current)
	id := p.process.GetId()
	live := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(tape), opts icebath.FollowOptions) error {
		var t tape
		emit(t)
		return w.FollowProcess(ctx, &terminalv1.FollowRequest{Profile: chat.Profile, Id: id}, func(o icebath.ProcessOutput) {
			t = t.with(o)
			emit(t)
		}, opts).Wait()
	}, chat.Profile, id)
	typed, setTyped := state.UseState(c, "")
	field := state.UseRef(c, component.TextHandle{})
	type input struct {
		text string
		end  bool
	}
	send := link.Do(c, link.Act[input]{Name: "Send input", Inline: true, Done: func(in input, _ link.Outcome) {
		if !in.end {
			setTyped("")
		}
	}, Call: func(ctx context.Context, conn link.Conn, in input) (link.Outcome, error) {
		done, err := terminalv1connect.NewProcessServiceClient(conn).Input(ctx, &terminalv1.InputRequest{Id: id, Profile: chat.Profile, Text: in.text, Enter: !in.end, End: in.end, RequestId: request()})
		if err != nil || done.GetStatus() == "ok" {
			return link.Outcome{}, err
		}
		return link.Judge(false, done.GetError(), ""), nil
	}})
	write, end := ui.Can("Type into it", "i", func() { field.Current.Focus() }), ui.Do("End its input", "d", send, input{end: true})
	end.Description = "Like Ctrl+D: the program learns that nothing more comes."
	var entry element.Node
	if p.process.GetInteractive() {
		entry = component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
			component.Input(component.InputProps{Prefix: "> ", TextField: component.TextField{Ref: field, Placeholder: "Type into it (i), Enter sends the line", OnSubmit: func(text string) { send.Run(input{text: text}) },
				Field: component.Field[string]{Props: component.Props{Style: ui.Fill, Tooltip: "Input of the process"}, Value: state.Bind(typed, setTyped)}}}),
			ui.Button(end, false))
	} else {
		write.Disabled, end.Disabled = true, true
		write.Description = "This process runs without a terminal, so it reads no input."
	}
	ui.UseCommands(c, write, end)
	return component.Col(ui.Filling(component.Props{}), ui.Quiet(p.whose+"In "+cmp.Or(p.process.GetCwd(), "a folder the server does not name"), ui.Line, style.Style{FlexShrink: style.Off}),
		ui.Show(live, func(t tape) element.Node {
			lines := t.all()
			if len(lines) == 0 {
				return component.Box(component.Props{Style: ui.Fill}, ui.Quiet("It has written nothing yet."))
			}
			if t.cut {
				lines = append([]string{"(earlier output is no longer kept)"}, lines...)
			}
			return component.Stream(component.StreamProps{Props: component.Props{Label: "Output", Style: style.Merge(ui.Fill, style.Style{TextWrap: style.WrapWord})}, Content: lines, ANSI: true, Search: component.Filter{}})
		}), entry, ui.Outcome(send))
})
