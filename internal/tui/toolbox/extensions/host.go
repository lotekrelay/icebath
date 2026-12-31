package extensions

import (
	"context"
	"errors"
	"image"
	"strconv"
	"strings"
	"unicode"

	icebath "github.com/lotekrelay/icebath-server/v2"
	protocolv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/protocol/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pictures"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type hostProps struct {
	want   showing // Zero shows nothing.
	widget *extensionsv1.Widget
	listed []*extensionsv1.Widget
	ready  bool // The list arrived.
	again  func(argument string)
	shut   func()
	tell   func(said string)
}

// face is what a widget shows.
type face struct {
	of     showing
	run    *icebath.WidgetRun
	view   *protocolv1.WidgetView // The last view, which stays when a later call fails.
	failed error
	usage  string // What the widget takes, when it does not take what it was opened with.
	closed bool   // The widget closed itself.
	ended  error  // Why it ended without the person or the widget closing it.
}

// sized is a widget with the room it is opened in.
type sized struct {
	showing
	room style.Size
}

// host runs the widget that is open. The SDK's run holds its state, ticks it and renders it, and host opens it, tells it its size and its
// keys, and closes it. One that takes keys goes on while the person looks at another page, since what they did in it would be lost.
var host = component.New(func(c *state.Ctx, p hostProps) element.Node {
	store := state.UseMemo(c, func() *state.Store[face] { return state.NewStore(face{}) }, state.OnMount)
	now := state.Use(c, store)
	room, measured := state.UseState(c, style.Size{})
	open := link.Task(c, link.Job[sized, struct{}]{Name: "Show a widget", Inline: true, Run: func(ctx context.Context, w *icebath.Client, s sized, _ func(struct{})) (link.Outcome, error) {
		// What one opening says never reaches the face of a later one.
		change := func(do func(*face)) {
			store.Update(func(f face) face {
				if f.of == s.showing {
					do(&f)
				}
				return f
			})
		}
		run, err := w.OpenWidget(ctx, p.widget, icebath.WidgetOptions{Profile: link.In(ctx, ""), Argument: s.argument, Cols: s.room.W, Rows: s.room.H,
			Viewed: func(v *protocolv1.WidgetView) { change(func(f *face) { f.view, f.failed = v, nil }) },
			Failed: func(err error) { change(func(f *face) { f.failed = err }) }})
		if usage, ok := errors.AsType[*icebath.WidgetUsageError](err); ok {
			change(func(f *face) { f.usage = usage.Error() })
			return link.Outcome{}, nil
		}
		if err != nil {
			change(func(f *face) { f.ended = err })
			return link.Outcome{}, nil
		}
		change(func(f *face) { f.run = run })
		<-run.Done()
		if ctx.Err() != nil {
			return link.Outcome{Err: ctx.Err()}, nil
		}
		change(func(f *face) { f.run, f.ended, f.closed = nil, run.Err(), run.Err() == nil })
		return link.Outcome{}, nil
	}})

	// began is the opening that runs or ran last, and left says that the page went out of view and the widget was closed for it.
	began, left := state.UseRef(c, showing{}), state.UseRef(c, false)
	on, busy := open.On()
	fits := !room.Empty()
	state.UseEffect(c, func() state.Cleanup {
		switch {
		case p.want == showing{}:
			if busy {
				open.Cancel()
			}
			began.Current = showing{}
		case busy && on.showing != p.want:
			open.Cancel()
		case busy || !fits || p.widget == nil || began.Current == p.want && !left.Current:
		default:
			began.Current, left.Current = p.want, false
			store.Set(face{of: p.want})
			open.Run(sized{p.want, room})
		}
		return nil
	}, state.On(p.want, busy, fits, p.widget != nil))
	input := p.widget.GetSpec().GetInput()
	rest := state.UseEffectEvent(c, func() {
		if !input && busy {
			left.Current = true
			open.Cancel()
		}
	})
	state.UseEffect(c, func() state.Cleanup { return rest }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		if now.run != nil && fits {
			_ = now.run.Resize(room.W, room.H) // It only refuses a size without a cell.
		}
		return nil
	}, state.On(now.run, room))

	// The widget closes when it is no longer offered or takes keys in another way than it was opened with.
	gone := now.of == p.want && p.want != showing{} && p.ready && (p.widget == nil || now.run != nil && !now.run.Listed(p.listed))
	state.UseEffect(c, func() state.Cleanup {
		if gone {
			open.Cancel()
			p.tell("Its extension no longer offers " + kit.Plain(p.want.key) + ".")
			p.shut()
		}
		return nil
	}, state.On(gone))
	state.UseEffect(c, func() state.Cleanup {
		if now.closed && now.of == p.want {
			p.shut()
		}
		return nil
	}, state.On(now.closed))
	// A widget belongs to the profile it was opened in, so it closes as the window goes to another one.
	at := state.Use(c, state.Use(c, link.Current).Server())
	from := state.UseRef(c, "")
	state.UseEffect(c, func() state.Cleanup {
		here := strconv.Itoa(int(at.Join)) + " " + at.Profile
		if from.Current != "" && from.Current != here && p.want != (showing{}) {
			p.shut()
		}
		from.Current = here
		return nil
	}, state.On(at.Join, at.Profile))
	if p.want == (showing{}) {
		return nil
	}
	if p.widget == nil {
		if !p.ready {
			return working("Loading the widgets")
		}
		return ui.Page(nil, ui.Status(ui.Failed, "There is no widget "+kit.Plain(p.want.key)+". Its extension may be off or still starting."), ui.Buttons(false, ui.Can("Back", "", p.shut)))
	}
	if now.of != p.want {
		now = face{of: p.want}
	}
	return stage(stageProps{hostProps: p, now: now, measured: measured}).Key(p.want.key)
})

type stageProps struct {
	hostProps
	now      face
	measured func(style.Size)
}

// wayOut is the one key a widget that takes every key never gets. It gives the keyboard back to the window.
const wayOut = "ctrl+]"

// stage shows the open widget: what it is and what it is opened with on top, a failure over the last view, and the view in the room left.
var stage = component.New(func(c *state.Ctx, p stageProps) element.Node {
	l := state.Use(c, link.Current)
	spec := p.widget.GetSpec()
	box, frame, controls := state.UseRef[*element.Host](c, nil), state.UseRef[*element.Host](c, nil), state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return box.Current })
	argument, write := state.UseState(c, p.want.argument)
	typing, type_ := state.UseState(c, false)
	asks := typing || p.now.usage != ""

	run := p.now.run
	modal := spec.GetInput() && spec.GetMode() == protocolv1.Mode_MODE_MODAL
	press := func(k *protocolv1.Key) {
		l.Touch()
		if run != nil && k != nil {
			_ = run.Press(k) // A run that just ended refuses keys, and says so by ending.
		}
	}
	holds := func() bool { return box.Current != nil && box.Current.State()&style.Focused != 0 }
	within := element.WatchState(box)
	held := state.Use(c, state.Select(within, func(s style.State) bool { return s&style.Focused != 0 }))
	// A widget that takes every key gets it before the window's own commands do.
	app.UseEvents(c, event.Listeners{Capture: event.Handlers{
		OnKeyDown: func(ev *event.KeyEvent) {
			if !modal || !holds() || ev.DefaultPrevented() {
				return
			}
			ev.PreventDefault()
			ev.StopPropagation()
			if ev.Matches(wayOut) {
				controls.Current.Focus()
				return
			}
			press(keyOfEvent(ev))
		},
		OnPaste: func(ev *event.ClipboardEvent) {
			if spec.GetInput() && holds() && !ev.DefaultPrevented() && ev.Text != "" {
				ev.PreventDefault()
				ev.StopPropagation()
				press(&protocolv1.Key{Text: ev.Text, Paste: true})
			}
		},
	}})

	shut := ui.Can("Close", "x", p.shut)
	commands := []ui.Command{shut}
	if modal {
		commands = []ui.Command{ui.Can("Give it the keyboard", "g", func() { box.Current.Focus() }), shut}
	}
	if spec.GetUsage() != "" && !asks {
		commands = append(commands, ui.Can("Show something else", "e", func() { type_(true) }))
	}
	if p.now.ended != nil {
		commands = append([]ui.Command{ui.Can("Open it again", "r", func() { p.again(p.want.argument) })}, commands...)
	}
	if modal && held { // None of these keys reaches the window now. The mouse still closes it.
		commands = []ui.Command{ui.Can("Close", "", p.shut)}
	}
	ui.UseCommands(c, commands...)

	var trouble, ask, hint element.Node
	switch {
	case p.now.ended != nil:
		trouble = ui.Status(ui.Failed, kit.Plain(link.Sentence(p.now.ended)))
	case p.now.failed != nil:
		trouble = ui.Status(ui.Failed, kit.Plain(link.Sentence(p.now.failed)))
	}
	if asks {
		ask = component.Input(component.InputProps{Label: "/" + kit.Plain(spec.GetId()), AutoFocus: true, Placeholder: kit.Plain(spec.GetUsage()), Hint: kit.Plain(p.now.usage), FlexShrink: style.Off,
			Value: state.Bind(argument, write), OnSubmit: func(argument string) { type_(false); p.again(strings.TrimSpace(argument)) }})
	}
	if modal && held && run != nil {
		hint = ui.Status(ui.Attention, "It has every key. Ctrl+] gives the keyboard back.")
	}
	view := component.Col(component.Props{Ref: frame, Style: ui.Fill, OnLayout: func(at element.Layout) { p.measured(at.Content.Size) },
		Capture: event.Handlers{OnKeyDown: func(ev *event.KeyEvent) {
			// A widget beside a session gets the keys the window has no use for.
			if modal || !spec.GetInput() || !holds() || ev.DefaultPrevented() || ev.Matches("esc") || ev.Matches("tab") || ev.Matches("shift+tab") || ev.Matches("ctrl+c") {
				return
			}
			if k := keyOfEvent(ev); k != nil {
				ev.PreventDefault()
				ev.StopPropagation()
				press(k)
			}
		}}},
		component.ScrollView(component.ScrollViewProps{Ref: box, Label: "/" + kit.Plain(spec.GetId()), Style: ui.Fill}, drawn(p.now, spec)))
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexShrink: style.Off, FlexWrap: style.On}, element.FragmentWithRef(controls, ui.Buttons(false, commands...)), hint), trouble, ask, view)
})

// drawn is the last view of a widget, or what stands in for it before there is one.
func drawn(now face, spec *protocolv1.Widget) element.Node {
	switch {
	case now.view != nil && len(now.view.GetLines()) == 0:
		return ui.Quiet("The widget shows nothing right now.")
	case now.view != nil:
		lines := make([]element.Node, len(now.view.GetLines()))
		for i, line := range now.view.GetLines() {
			if lines[i] = spans(line); len(line.GetPicture()) > 0 {
				lines[i] = picture(string(line.GetPicture()))
			}
		}
		return component.Col(component.Props{FlexShrink: style.Off}, lines...)
	case now.usage != "" || now.failed != nil || now.ended != nil:
		return ui.Quiet(kit.Plain(spec.GetHelp()))
	}
	return working("Opening /" + kit.Plain(spec.GetId()))
}

// pixels is the most a picture of a widget may have.
const pixels = 16 << 20

// picture draws a picture as large as it is, and smaller where the room asks for it.
var picture = component.New(func(c *state.Ctx, data string) element.Node {
	type read struct {
		image image.Image
		err   error
	}
	at := state.UseMemo(c, func() read {
		decoded, _, err := pictures.Read([]byte(data), pixels)
		return read{decoded, err}
	}, state.On(data))
	if at.err != nil {
		return ui.Status(ui.Failed, "The picture cannot be shown. "+link.Sentence(at.err))
	}
	return component.Row(component.Props{AlignItems: style.Start, MinWidth: style.Zero, FlexShrink: style.Off}, component.Image(component.ImageProps{Source: at.image, Label: "Picture"}))
})

// spans draws a line of text in the colors its roles have in this theme.
var spans = component.New(func(c *state.Ctx, line *protocolv1.WidgetLine) element.Node {
	t := state.Use(c, app.Theme)
	all := make([]text.Span, len(line.GetSpans()))
	for i, s := range line.GetSpans() {
		ink := style.Ink{FG: t.FG}
		switch s.GetRole() {
		case protocolv1.Role_ROLE_PRIMARY, protocolv1.Role_ROLE_ACCENT:
			ink.FG = t.Primary
		case protocolv1.Role_ROLE_MUTED:
			ink.FG = t.FGSecondary
		case protocolv1.Role_ROLE_LABEL:
			ink.FG = t.FGHighlight
		case protocolv1.Role_ROLE_OK:
			ink.FG = t.Success
		case protocolv1.Role_ROLE_ERROR:
			ink.FG = t.Danger
		case protocolv1.Role_ROLE_WARN:
			ink.FG = t.Warning
		}
		if s.GetBold() {
			ink.Attrs |= style.Bold
		}
		if s.GetItalic() {
			ink.Attrs |= style.Italic
		}
		if s.GetUnderline() {
			ink.Underline = style.UnderlineSingle
		}
		all[i] = text.Span{Text: kit.Plain(s.GetText()), Ink: ink}
	}
	if len(all) == 0 {
		all = []text.Span{{Text: " "}}
	}
	return component.RichText(component.Props{TextWrap: style.WrapNone, MinHeight: 1, FlexShrink: style.Off}, all...)
})

// names are the names widgets know keys by.
var names = map[event.Key]string{event.KeyEnter: icebath.KeyEnter, event.KeyTab: icebath.KeyTab, event.KeyBackTab: icebath.KeyTab, event.KeyBackspace: icebath.KeyBackspace,
	event.KeyEscape: icebath.KeyEsc, event.KeySpace: icebath.KeySpace, event.KeyUp: icebath.KeyUp, event.KeyDown: icebath.KeyDown, event.KeyLeft: icebath.KeyLeft,
	event.KeyRight: icebath.KeyRight, event.KeyHome: icebath.KeyHome, event.KeyEnd: icebath.KeyEnd, event.KeyPageUp: icebath.KeyPageUp, event.KeyPageDown: icebath.KeyPageDown,
	event.KeyInsert: icebath.KeyInsert, event.KeyDelete: icebath.KeyDelete}

// keyOfEvent names a key as widgets know it, and returns nil for one they know no name for.
func keyOfEvent(ev *event.KeyEvent) *protocolv1.Key {
	k := &protocolv1.Key{Ctrl: ev.Mod.Has(event.ModCtrl), Alt: ev.Mod.Has(event.ModAlt), Shift: ev.Mod.Has(event.ModShift) || ev.Key == event.KeyBackTab}
	types := !k.Ctrl && !k.Alt
	switch {
	case ev.Key == event.KeyRune:
		r := ev.Rune
		if k.Shift && ev.ShiftedRune != 0 && types {
			r = ev.ShiftedRune
		}
		lower := unicode.ToLower(r)
		k.Name, k.Shift = string(lower), k.Shift || lower != r
		if types {
			if k.Text = ev.Text; k.Text == "" {
				if k.Text = string(r); k.Shift {
					k.Text = string(unicode.ToUpper(r))
				}
			}
		}
	case ev.Key == event.KeySpace:
		k.Name = icebath.KeySpace
		if types {
			k.Text = " "
		}
	case ev.Key >= event.KeyF1 && ev.Key <= event.KeyF24:
		k.Name = icebath.FunctionKey(int(ev.Key-event.KeyF1) + 1)
	default:
		if k.Name = names[ev.Key]; k.Name == "" {
			return nil
		}
	}
	return k
}
