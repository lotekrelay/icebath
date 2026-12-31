package ui

import (
	"slices"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// While anything stands over the window that has to be dealt with first, only its own commands work. Those of the page behind it, or of a
// dialog under another one, neither run nor take a key. What counts is what is open and not where the focus is, so a dialog that lost the
// focus for a moment still holds the rest back. Everything that opens such a layer is therefore made here: [Dialog], [Overview], [Palette],
// [Popover] and [Select], and [UseLayer] for one that matrix draws by itself. TestLayersAreKnown fails any other.

// layer is one thing that stands over the window. The window itself is no layer.
type layer struct {
	under *layer // The layer it was opened in, nil for the window.
	level int    // Its place in the stack, before the order in which layers opened.
	looks bool   // It shows the commands of what is under it.
	menu  bool   // It is the menu of a control, which the page goes on around.
	shut  func() // Closes it.
}

// in reports whether l is o or was opened in it, at any depth.
func (l *layer) in(o *layer) bool {
	for ; l != nil; l = l.under {
		if l == o {
			return true
		}
	}
	return false
}

// layers is what stands over one window, and the commands registered in it. Only the window's own goroutine uses it.
type layers struct {
	open *state.Store[[]*layer] // From the lowest to the one on top.
	all  *state.Store[[]registered]
	last int             // Counts registrations.
	key  *event.KeyEvent // The key that was pressed last.
	from *layer          // What was on top as it went down.
}

// registered are the commands one component registered.
type registered struct {
	number   int // In the order of the components.
	at       *layer
	commands []component.Command
}

var (
	window = state.NewContext[*layers](nil)
	inside = state.NewContext[*layer](nil)
)

// Window keeps account of what stands over a window. The root of the window is in it.
func Window(children ...element.Node) element.Node { return accounts(children) }

var accounts = component.New(func(c *state.Ctx, children []element.Node) element.Node {
	w := state.UseMemo(c, func() *layers {
		return &layers{open: state.NewStore[[]*layer](nil), all: state.NewStore[[]registered](nil)}
	}, state.OnMount)
	return element.Provide(window, w, children...)
})

func (w *layers) top() *layer {
	if open := w.open.Get(); len(open) > 0 {
		return open[len(open)-1]
	}
	return nil
}

// looked returns the layer whose commands help and the palette show: the one on top that is neither of the two.
func looked(open []*layer) *layer {
	for _, l := range slices.Backward(open) {
		if !l.looks {
			return l
		}
	}
	return nil
}

func (w *layers) add(l *layer) {
	w.open.Update(func(open []*layer) []*layer {
		// Layers that open together tell of themselves from the inside out.
		at := slices.IndexFunc(open, func(o *layer) bool { return o.in(l) })
		if at < 0 {
			at = len(open)
		}
		open = slices.Insert(slices.Clone(open), at, l)
		slices.SortStableFunc(open, func(a, b *layer) int { return a.level - b.level })
		return open
	})
}

func (w *layers) remove(l *layer) {
	w.open.Update(func(open []*layer) []*layer {
		return slices.DeleteFunc(slices.Clone(open), func(o *layer) bool { return o == l })
	})
}

// held reports whether a key is held down since before what is on top now came there. A key that answered a dialog does nothing to what the
// dialog leaves behind until it was let go.
func (w *layers) held(ev *event.KeyEvent) bool {
	if w.key != ev {
		if w.key = ev; !ev.Repeat {
			w.from = w.top()
		}
	}
	return ev.Repeat && w.from != w.top()
}

// answers reports whether a command in a layer that works has the key.
func (w *layers) answers(at *layer, global bool, ev *event.KeyEvent) bool {
	return w != nil && slices.ContainsFunc(w.all.Get(), func(r registered) bool {
		return r.at == at && slices.ContainsFunc(r.commands, func(k component.Command) bool {
			return k.Global == global && works(k) && slices.ContainsFunc(k.Keys, ev.Matches)
		})
	})
}

type layerProps struct {
	open  bool
	level int
	looks bool
	menu  bool
	shut  func()
}

func useLayer(c *state.Ctx, p layerProps) *layer {
	w, under := state.Use(c, window), state.Use(c, inside)
	level := p.level
	if under != nil {
		level = max(level, under.level)
	}
	me := state.UseMemo(c, func() *layer { return &layer{under: under, level: level, looks: p.looks, menu: p.menu} }, state.On(under, level, p.looks))
	state.UseLayoutEffect(c, func() state.Cleanup {
		me.shut = p.shut
		return nil
	}, state.OnCommit)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if w == nil || !p.open {
			return nil
		}
		w.add(me)
		return func() { w.remove(me) }
	}, state.On(w, me, p.open))
	return me
}

// UseLayer is a hook that says that something matrix draws by itself stands over the window while open is set, and how it closes.
func UseLayer(c *state.Ctx, open bool, shut func()) { useLayer(c, layerProps{open: open, shut: shut}) }

// UseTop is a hook that returns what tells an event handler about the layer on top. here reports whether the component is in that layer, or on
// the page while nothing stands over it. shut closes the layer on top and reports whether there was one.
func UseTop(c *state.Ctx) (here func() bool, shut func() bool) {
	w, at := state.Use(c, window), state.Use(c, inside)
	return func() bool { return w == nil || w.top() == at }, func() bool {
		if w == nil || w.top() == nil {
			return false
		}
		if top := w.top(); top.shut != nil {
			top.shut()
		}
		return true
	}
}

// UseCovered is a hook that reports whether a dialog stands over the page, whether or not it has the focus. The menu of a control does not
// count.
func UseCovered(c *state.Ctx) bool {
	w := state.Use(c, window)
	open := state.UseMemo(c, func() *state.Store[[]*layer] {
		if w == nil {
			return state.NewStore[[]*layer](nil)
		}
		return w.open
	}, state.On(w))
	return state.Use(c, state.Select(open, func(open []*layer) bool {
		return slices.ContainsFunc(open, func(l *layer) bool { return !l.menu })
	}))
}

type dialogProps struct {
	component.DialogProps
	looks bool
	body  []element.Node
}

// Dialog is a dialog over the page. While it is open, only the commands registered in it work. It takes what component.Dialog takes.
func Dialog(p component.DialogProps, body ...element.Node) element.Node {
	return dialog(dialogProps{p, false, body}).Key(p.Key)
}

// Overview is a [Dialog] that shows the commands of what is under it, which [Commands] returns while it is open.
func Overview(p component.DialogProps, body ...element.Node) element.Node {
	return dialog(dialogProps{p, true, body}).Key(p.Key)
}

var dialog = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	open := state.UseBinding(c, p.Open)
	me := useLayer(c, layerProps{open: open.Get(), level: p.ZIndex, looks: p.looks, shut: func() { open.Set(false) }})
	p.Open = open
	return element.Provide(inside, me, component.Dialog(p.DialogProps, p.body...))
})

// Palette is component.CommandPalette as a layer. [Commands] returns the commands of what is under it while it is open.
func Palette(p component.CommandPaletteProps) element.Node { return search(p).Key(p.Key) }

var search = component.New(func(c *state.Ctx, p component.CommandPaletteProps) element.Node {
	open := state.UseBinding(c, p.Open)
	me := useLayer(c, layerProps{open: open.Get(), level: p.ZIndex, looks: true, shut: func() { open.Set(false) }})
	p.Open = open
	return element.Provide(inside, me, component.CommandPalette(p))
})

type popoverProps struct {
	component.PopoverProps
	trigger element.Node
}

// Popover is component.Popover as a layer. One with NonModal set is none: it only stands beside what the person goes on with, such as what
// completes a word, and the page keeps its keys.
func Popover(p component.PopoverProps, trigger element.Node) element.Node {
	return popover(popoverProps{p, trigger}).Key(p.Key)
}

var popover = component.New(func(c *state.Ctx, p popoverProps) element.Node {
	open := state.UseBinding(c, p.Open)
	me := useLayer(c, layerProps{open: open.Get() && !p.NonModal, level: p.ZIndex, shut: func() { open.Set(false) }})
	p.Open = open
	if p.Content != nil && !p.NonModal {
		p.Content = element.Provide(inside, me, p.Content)
	}
	return component.Popover(p.PopoverProps, p.trigger)
})

// Select is component.Select, whose menu is a layer while it is open.
func Select[T comparable](p component.SelectProps[T]) element.Node {
	return element.New(renderSelect[T], p).Key(p.Key)
}

func renderSelect[T comparable](c *state.Ctx, p component.SelectProps[T]) element.Node {
	field := state.UseRef[*element.Host](c, nil)
	open := state.Use(c, state.Select(element.WatchState(field), func(s style.State) bool { return s&style.Expanded != 0 }))
	useLayer(c, layerProps{open: open, menu: true})
	p.Ref = state.JoinRefs[*element.Host](p.Ref, field)
	return component.Select(p)
}

// UseEverywhere registers the commands of the window itself, which work over everything that is open. A page and a place use [UseCommands].
func UseEverywhere(c *state.Ctx, commands ...component.Command) { useCommands(c, true, commands) }

// Commands is a hook that returns the commands that work where the person is, with those of the window. Help and the palette show them, so
// neither counts as where the person is.
func Commands(c *state.Ctx) []component.Command {
	w := state.Use(c, window)
	if w == nil {
		return nil
	}
	at := looked(state.Use(c, w.open))
	var all []component.Command
	for _, r := range state.Use(c, w.all) {
		if r.at == at || r.at == everywhere {
			all = append(all, r.commands...)
		}
	}
	return all
}

// everywhere stands for every layer and the page. It is never open.
var everywhere = &layer{}

// useCommands registers commands and answers their keys. matrix has the like, but its keys work behind a dialog, and a key whose command is
// off goes on to whoever else has it.
func useCommands(c *state.Ctx, always bool, commands []component.Command) {
	w, at := state.Use(c, window), state.Use(c, inside)
	if always {
		at = everywhere
	}
	latest := state.UseRef(c, commands)
	state.UseLayoutEffect(c, func() state.Cleanup {
		latest.Current = commands
		return nil
	}, state.OnCommit)

	// What is listed changes only when it looks different, and runs what the component registered last.
	shown, runs := slices.Clone(commands), make([]bool, len(commands))
	for i := range shown {
		runs[i], shown[i].Run = shown[i].Run != nil, nil
	}
	listed := state.UseMemo(c, func() []component.Command {
		for i := range shown {
			if runs[i] {
				shown[i].Run = func() {
					if now := latest.Current; i < len(now) && works(now[i]) {
						now[i].Run()
					}
				}
			}
		}
		return shown
	}, state.On(slices.Clone(shown), runs))
	number := state.UseMemo(c, func() int {
		if w == nil {
			return 0
		}
		w.last++
		return w.last
	}, state.On(w))
	state.UseLayoutEffect(c, func() state.Cleanup {
		if w == nil || len(listed) == 0 {
			return nil
		}
		w.all.Update(func(all []registered) []registered {
			i, _ := slices.BinarySearchFunc(all, number, func(r registered, n int) int { return r.number - n })
			return slices.Insert(slices.Clone(all), i, registered{number, at, listed})
		})
		return func() {
			w.all.Update(func(all []registered) []registered {
				return slices.DeleteFunc(slices.Clone(all), func(r registered) bool { return r.number == number })
			})
		}
	}, state.On(w, at, listed))

	press := func(global bool) func(*event.KeyEvent) {
		return func(ev *event.KeyEvent) {
			held := w != nil && w.held(ev)
			if ev.DefaultPrevented() || held || w != nil && at != everywhere && w.top() != at {
				return
			}
			off := false
			for _, k := range commands {
				if k.Global != global || !slices.ContainsFunc(k.Keys, ev.Matches) {
					continue
				}
				if works(k) {
					take(ev)
					k.Run()
					return
				}
				off = true
			}
			// The key of a command that is off does nothing, unless another component in the same place has a command for it that is on. Esc
			// always leads out.
			if off && !ev.Matches("esc") && !w.answers(at, global, ev) {
				take(ev)
			}
		}
	}
	app.UseEvents(c, event.Listeners{Handlers: event.Handlers{OnKeyDown: press(false)}, Capture: event.Handlers{OnKeyDown: press(true)}})
}

func works(k component.Command) bool { return !k.Disabled && k.Run != nil }

func take(ev *event.KeyEvent) {
	ev.StopPropagation()
	ev.PreventDefault()
}
