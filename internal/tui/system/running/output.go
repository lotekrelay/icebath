package running

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// linesMost bounds the output that shows. The server keeps less than that of most processes.
const linesMost = 20000

// tape is the output of a process so far. A tape that was handed over never changes.
type tape struct {
	whole  []string // The finished lines.
	rest   string   // The line the process is still writing.
	cut    bool     // Older output is gone.
	hidden bool     // The agent closed the view. The process keeps running.
}

// add returns the tape with a piece of output after it.
func (t tape) add(piece icebath.ProcessOutput) tape {
	if piece.Over {
		t = tape{}
	}
	if piece.Truncated {
		t.whole, t.rest = nil, ""
	}
	t.cut, t.hidden = t.cut || piece.Truncated, piece.Hidden != nil
	lines := strings.Split(t.rest+piece.Text, "\n")
	t.rest = lines[len(lines)-1]
	for _, written := range lines[:len(lines)-1] {
		t.whole = append(t.whole, plain(written))
	}
	if len(t.whole) > linesMost {
		t.whole, t.cut = slices.Clone(t.whole[len(t.whole)-linesMost*3/4:]), true
	}
	return t
}

// lines returns what shows. An unfinished line is one too, since a prompt is.
func (t tape) lines() []string {
	if t.rest == "" {
		return t.whole
	}
	return append(slices.Clip(t.whole), plain(t.rest))
}

// plain is a line as a terminal leaves it: what was written after the last return to its start, without control characters.
func plain(line string) string {
	line = strings.TrimRight(line, "\r")
	line = line[strings.LastIndexByte(line, '\r')+1:]
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, line)
}

// grip holds what of a pane takes the keyboard.
type grip struct {
	field  *state.RefObject[component.TextHandle]
	output *state.RefObject[*element.Host]
}

// focus puts the keyboard on the input or on the output, and returns false while the pane does not show it.
func (g grip) focus(input bool) bool {
	if input && g.field.Current.Host != nil {
		g.field.Current.Focus()
		return true
	}
	g.output.Current.Focus()
	return !input && g.output.Current != nil
}

type paneProps struct {
	*terminalv1.Process
	words *lang.Language
	grip
	drafts *state.RefObject[map[string]string] // What was typed and not sent, by process.
	list   *state.RefObject[*element.Host]     // The list beside the pane, which Esc goes back to.
	whole  bool                                // The pane has the page to itself, so it takes the keyboard as it opens.
}

// rest is what the keyboard goes to from the input: the list, or the output where there is no list.
func (p paneProps) rest() *element.Host {
	if p.whole {
		return p.output.Current
	}
	return p.list.Current
}

// typed is what an input sends.
type typed struct {
	id, profile, text string
	enter, end        bool
}

// pane follows the output of a process at full height, with a line to type into it while it reads one.
var pane = component.New(func(c *state.Ctx, p paneProps) element.Node {
	id := p.GetId()
	draft, set := state.UseState(c, p.drafts.Current[id])
	keep := func(text string) {
		p.drafts.Current[id] = text
		set(text)
	}
	out := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(tape), opts icebath.FollowOptions) error {
		var t tape
		emit(t) // The server sends nothing for a process that wrote nothing.
		return w.FollowProcess(ctx, &terminalv1.FollowRequest{Id: id, Profile: p.GetProfile()}, func(piece icebath.ProcessOutput) {
			t = t.add(piece)
			emit(t)
		}, opts).Wait()
	}, id, p.GetProfile())
	send := link.Do(c, link.Act[typed]{Name: "Type into the process", Inline: true,
		Call: func(ctx context.Context, conn link.Conn, t typed) (link.Outcome, error) {
			done, err := terminalv1connect.NewProcessServiceClient(conn).Input(ctx, &terminalv1.InputRequest{Id: t.id, Profile: t.profile, Text: t.text,
				Enter: t.enter, End: t.end, RequestId: rand.Text()})
			if err != nil || done.GetStatus() == "ok" {
				return link.Outcome{}, err
			}
			return link.Judge(false, done.GetError(), ""), nil
		},
		// What was typed goes once the process has it, and stays when the server refused it.
		Done: func(t typed, _ link.Outcome) {
			if p.drafts.Current[id] == t.text {
				keep("")
			}
		}})
	running := p.GetStatus() == "running"
	reads := running && p.GetInteractive()

	// The input goes when the process ends. The keyboard then moves on to what stays.
	typing := state.UseRef(c, false)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if !reads {
			if typing.Current {
				typing.Current = false
				p.rest().Focus()
			}
			return nil
		}
		field := p.field.Current
		return func() { typing.Current = field.State()&(style.Focused|style.FocusWithin) != 0 }
	}, state.On(reads))
	finding, find := state.UseState(c, false)
	ui.UseCommands(c, ui.Can(map[bool]string{false: "Search the output", true: "Close the search"}[finding], "f", func() { find(!finding) }))

	leave := func(ev *event.KeyEvent) {
		if ev.Matches("esc") && !p.whole {
			ev.PreventDefault()
			ev.StopPropagation()
			p.rest().Focus()
		}
	}
	now, _ := out.Value()
	var above, below element.Node
	if now.cut {
		above = ui.Quiet("Older output is gone. The server keeps the newest part.", line)
	}
	switch {
	case now.hidden:
		below = component.Col(component.Props{Gap: 1, FlexShrink: style.Off, AlignItems: style.Start}, ui.Status(ui.Attention, "The agent closed this view. The process keeps running."),
			ui.Button(ui.Can("Show it again", "", out.Reload), false))
	case reads:
		submit := func(t typed) {
			t.id, t.profile = id, p.GetProfile()
			send.Run(t)
		}
		finish := ui.Can(map[bool]string{true: "End input", false: "Send without Enter"}[draft == ""], "ctrl+d", func() { submit(typed{text: draft, end: draft == ""}) })
		finish.Busy = send.Pending()
		below = component.Row(component.Props{ColumnGap: 1, RowGap: style.Zero, FlexShrink: style.Off, FlexWrap: style.On, AlignItems: style.Center},
			component.Input(component.InputProps{Prefix: "> ", TextField: component.TextField{Ref: p.field, Placeholder: "Type a line, Enter sends it",
				OnSubmit: func(text string) { submit(typed{text: text, enter: true}) },
				Field: component.Field[string]{Value: state.Bind(draft, keep), Props: component.Props{Height: 1, FlexGrow: 1, MinWidth: 16,
					OnKeyDown: func(ev *event.KeyEvent) {
						switch {
						case ev.Matches("ctrl+d"):
							// As in a terminal: what is typed goes without Enter, and an empty line ends the input.
							ev.PreventDefault()
							ev.StopPropagation()
							submit(typed{text: draft, end: draft == ""})
						case ev.Matches("esc"):
							ev.PreventDefault()
							ev.StopPropagation()
							p.rest().Focus()
						}
					}}}}}),
			ui.Button(finish, false))
	case draft != "":
		below = ui.Quiet("It ended before this was sent: "+draft, line)
	}
	height := style.Style{Gap: 1, Height: style.Full, MinWidth: style.Zero}
	if p.whole {
		height = style.Merge(ui.Fill, style.Style{Gap: 1})
	}
	return component.Col(component.Props{Style: height},
		ui.Quiet(about(p.words, p.Process), style.Style{TextWrap: style.WrapWord, FlexShrink: style.Off}), above,
		ui.Show(out, func(t tape) element.Node {
			lines := t.lines()
			if len(lines) == 0 {
				said := "No output so far."
				if !running {
					said = "It wrote nothing."
				}
				lines = []string{said}
			}
			stream := component.Stream(component.StreamProps{Content: lines, Search: component.Filter{Show: finding, Placeholder: "Search the output"},
				Props: component.Props{Label: "Output", Ref: p.output, OnKeyDown: leave, Style: style.Merge(ui.Fill, style.Style{TextWrap: style.WrapChar})}})
			if p.whole {
				return written(writtenProps{p.grip, reads && !now.hidden}, stream)
			}
			return stream
		}), ui.Outcome(send), below)
})

type writtenProps struct {
	grip
	input bool
}

// written holds the output of a pane that has the page to itself, and gives the keyboard to its input, or to the output of a process that
// reads none.
var written = component.New(func(c *state.Ctx, p writtenProps) element.Node {
	ui.UseArrival(c, func() ui.Target {
		if p.input && p.field.Current.Host != nil {
			return p.field.Current
		}
		return p.output.Current
	})
	return element.Fragment(element.Children(c)...)
})
