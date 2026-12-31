package compose

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	linesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1/linesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// outputMost is how much of a running line's output the client keeps, the end of it. The server keeps its own record.
const outputMost = 256 << 10

// besideMost is how long the words about a line may be to stand beside its command.
const besideMost = 32

// linesEvery is how often the panel reads the lines again, which no stream sends.
const linesEvery = 2 * time.Second

// shellLine is a shell line to run in a session.
type shellLine struct{ id, profile, text string }

// output is what a shell line wrote so far, and its record once it ended.
type output struct {
	id, command, text string
	done              *linesv1.Line
}

type running = link.Doing[shellLine, output]

// useLine gives a component shell lines to run in the conversation, one at a time.
func useLine(c *state.Ctx) running {
	return link.Task(c, link.Job[shellLine, output]{Name: "Run the shell line", Inline: true,
		Run: func(ctx context.Context, w *icebath.Client, s shellLine, tell func(output)) (link.Outcome, error) {
			tell(output{id: s.id, command: s.text})
			return drainLine(ctx, w, s, tell)
		}})
}

var drainLine = link.Drain(
	func(ctx context.Context, conn link.Conn, s shellLine) (icebath.Stream[linesv1.RunEvent], error) {
		return linesv1connect.NewLineServiceClient(conn).Run(ctx, &linesv1.RunRequest{SessionId: s.id, Profile: s.profile, Line: s.text})
	},
	func(s shellLine, o output, e *linesv1.RunEvent) (output, *link.Outcome) {
		o.id, o.command = s.id, s.text
		if done := e.GetDone(); done != nil {
			o.done = done
			return o, &link.Outcome{}
		}
		o.text += e.GetOutput()
		if over := len(o.text) - outputMost; over > 0 {
			o.text = o.text[over:]
			_, o.text, _ = strings.Cut(o.text, "\n")
		}
		return o, nil
	})

// ended says how a line went.
func ended(l *linesv1.Line) (ui.State, string) {
	switch {
	case l.GetStopped():
		return ui.Off, "stopped"
	case l.GetError() != "":
		return ui.Failed, l.GetError()
	case l.GetCode() == 124:
		return ui.Failed, "ran too long, exit code 124"
	case l.GetCode() != 0:
		return ui.Failed, fmt.Sprintf("exit code %d", l.GetCode())
	}
	return ui.Good, "finished, exit code 0"
}

// written shows output as it is in a terminal, and follows its end.
func written(label, text string, rows int) element.Node {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if text == "" {
		return nil
	}
	props := component.StreamProps{Content: lines, ANSI: true}
	props.Label, props.Height, props.FlexShrink = label, style.Cells(min(len(lines), rows)), style.Off
	if rows == 0 {
		props.Height, props.Style = 0, ui.Fill
	}
	return component.Stream(props)
}

type lineProps struct {
	run  running
	rows int
	shut func()
}

// lineView shows a shell line with its output, while it runs and until it is put away.
func lineView(p lineProps) element.Node {
	o := p.run.State()
	at, word := ui.Working, "running, Esc stops it"
	text := o.text
	out, over := p.run.Outcome()
	switch {
	case p.run.Pending():
	case o.done != nil:
		at, word = ended(o.done)
		text = cmp.Or(o.done.GetOutput(), text)
	case over && errors.Is(out.Err, context.Canceled):
		at, word = ui.Off, "stopped"
	case over:
		at, word = ui.Failed, out.Text()
	}
	end := []element.Node{}
	if p.shut != nil && !p.run.Pending() {
		end = append(end, ui.Quiet("Esc puts it away", ui.Line, style.Style{FlexShrink: style.Off}))
	}
	// How it went stands beside the command, and under it when it is more than a few words.
	beside, under := element.Node(component.Col(component.Props{FlexShrink: style.Off}, ui.Status(at, word))), element.Node(nil)
	if len(word) > besideMost {
		beside, under = nil, ui.Status(at, word)
	}
	return component.Col(component.Props{Label: "Shell line", Role: "group", FlexShrink: style.Off},
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off, MinWidth: style.Zero}, append([]element.Node{component.Text("! "+o.command, ui.Line), beside}, end...)...),
		under,
		written("Output of "+o.command, text, p.rows))
}

// Lines is the panel of the shell lines run in the conversation.
func Lines() element.Node { return linesView() }

var linesView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	kept := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*linesv1.Line, error) {
		if chat.ID == "" {
			return nil, nil
		}
		all, err := linesv1connect.NewLineServiceClient(conn).List(ctx, &linesv1.ListRequest{SessionId: chat.ID, Profile: chat.Profile})
		return all.GetLines(), err
	}, chat.ID, chat.Profile)
	run := useLine(c)
	state.UseInterval(c, linesEvery, kept.Reload)
	state.UseEffect(c, func() state.Cleanup { kept.Reload(); return nil }, state.On(run.Pending()))
	return ui.Show(kept, func(all []*linesv1.Line) element.Node { return linesList(linesProps{chat, all, run}) })
})

type linesProps struct {
	chat thread.Chat
	all  []*linesv1.Line
	run  running
}

// numbered is a line with its place in the record, which names it.
type numbered struct {
	*linesv1.Line
	n int
}

var linesList = component.New(func(c *state.Ctx, p linesProps) element.Node {
	words := link.Words(c)
	list := state.UseRef(c, component.ListHandle{})
	chosen, choose := state.UseState(c, "")
	items := make([]numbered, len(p.all))
	for i, l := range p.all {
		items[len(p.all)-1-i] = numbered{l, i}
	}
	at := slices.IndexFunc(items, func(l numbered) bool { return strconv.Itoa(l.n) == chosen })
	if at < 0 && len(items) > 0 {
		at = 0
	}
	if len(items) == 0 {
		return ui.Empty("No shell lines", "A message that starts with ! runs in a shell in the conversation's folder. The agent does not see it. Each line is kept here.",
			ui.Can("Write one", "w", func() { p.chat.Write(thread.Draft{Text: "!"}) }))
	}
	now := items[at]
	again := ui.Do("Run it again", "r", p.run, shellLine{p.chat.ID, p.chat.Profile, now.GetCommand()})
	stop := ui.Can("Stop it", "x", p.run.Cancel)
	if p.run.Pending() {
		again = stop
	}
	commands := []ui.Command{again, ui.Can("Change it first", "e", func() { p.chat.Write(thread.Draft{Text: "!" + now.GetCommand()}) })}
	shown := output{command: now.GetCommand(), text: now.GetOutput(), done: now.Line}
	_, over := p.run.Outcome()
	live := p.run.State().command == now.GetCommand() && (p.run.Pending() || over && at == 0)
	var below element.Node
	if live {
		below = component.Col(ui.Filling(component.Props{FlexGrow: 2}), lineView(lineProps{run: p.run}))
	} else {
		_, word := ended(shown.done)
		facts := words.When(now.GetTime().AsTime().Local()) + " in " + now.GetFolder() + ", " + word
		if now.GetCut() {
			facts += ". Only the end of the output is kept."
		}
		below = component.Col(ui.Filling(component.Props{FlexGrow: 2}), component.Text("! "+now.GetCommand(), style.Style{TextWrap: style.WrapWord, FlexShrink: style.Off}), ui.Quiet(facts, style.Style{TextWrap: style.WrapWord, FlexShrink: style.Off}),
			written("Output of "+now.GetCommand(), shown.text, 0))
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		arrive(arriving{list, component.List(component.ListProps[numbered]{Ref: list, Label: "Shell lines", Items: items, ItemKey: func(l numbered) string { return strconv.Itoa(l.n) },
			ItemText: func(l numbered) string { return l.GetCommand() }, Selected: state.Bind(strconv.Itoa(now.n), choose),
			OnActivate: func(component.Entry[numbered]) { p.run.Run(shellLine{p.chat.ID, p.chat.Profile, now.GetCommand()}) }, Style: listed(len(items)),
			Render: func(e component.Entry[numbered]) element.Node {
				how, _ := ended(e.Item.Line)
				return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(how),
					component.Text(strings.ReplaceAll(e.Item.GetCommand(), "\n", " "), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}),
					ui.Quiet(words.Ago(time.Since(e.Item.GetTime().AsTime())), ui.Line, style.Style{FlexShrink: style.Off}))
			}})}),
		commandRow(commands), below)
})

// listed is the style of a panel's main list of n rows: as high as its rows, up to half of the panel.
func listed(n int) style.Style {
	return style.Style{Height: style.Cells(n), MaxHeight: style.Full / 2, MinHeight: style.Cells(min(n, 3)), FlexShrink: style.Off, MinWidth: style.Zero}
}

type arriving struct {
	list *state.RefObject[component.ListHandle]
	node element.Node
}

// arrive draws the main list of a panel, which gets the focus when the person opens the panel.
var arrive = component.New(func(c *state.Ctx, p arriving) element.Node {
	ui.UseArrival(c, func() ui.Target { return p.list.Current })
	return p.node
})

// commandRow shows commands as buttons and gives them their keys.
var commandRow = component.New(func(c *state.Ctx, commands []ui.Command) element.Node {
	ui.UseCommands(c, commands...)
	return ui.Buttons(false, commands...)
})
