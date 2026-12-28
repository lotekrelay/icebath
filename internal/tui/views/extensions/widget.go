package extensions

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	icebath "github.com/lotekrelay/icebath-server/v2"
	protocolv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/protocol/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// builtIn is the extension name that the server uses for its own widgets.
const builtIn = "icebath"

// widgetPick is a widget to show, and the argument to open it with.
type widgetPick struct {
	extension string
	key       string
	argument  string
}

// parseWidget reads the view's argument, which has the extension, the widget's key and the widget's argument on separate lines.
func parseWidget(arg string) (profile string, pick widgetPick) {
	profile, arg = splitProfile(arg)
	parts := strings.SplitN(arg, "\n", 3)
	parts = append(parts, "", "")
	return profile, widgetPick{extension: strings.TrimSpace(parts[0]), key: strings.TrimSpace(parts[1]),
		argument: strings.TrimSpace(parts[2])}
}

// widgetList is a profile's widget list, kept up to date.
type widgetList struct {
	kit.Query[*extensionsv1.WidgetsResponse]
	again func(ctx context.Context) error // Starts the extensions that are not running yet, and fetches the list
}

// find returns the widget with the given extension and key, or nil.
func (l widgetList) find(pick widgetPick) *extensionsv1.Widget {
	for _, w := range l.Value.GetWidgets() {
		if w.GetExtension() == pick.extension && w.GetKey() == pick.key {
			return w
		}
	}
	return nil
}

// useWidgets follows a profile's widgets: the server's own widgets, and the widgets from each running extension.
func useWidgets(c *state.Ctx, d desk) widgetList {
	got, put := useRelay(c, func(ctx context.Context, emit func(*extensionsv1.WidgetsResponse)) error {
		return d.env.Client.FollowWidgets(ctx, icebath.ListFollow{Profile: d.profile}, func(widgets []*extensionsv1.Widget) {
			emit(&extensionsv1.WidgetsResponse{Widgets: widgets})
		})
	}, d.profile)
	return widgetList{Query: got, again: func(ctx context.Context) error {
		answer, err := d.widgets().List(ctx, &extensionsv1.WidgetsRequest{Profile: d.profile})
		if err == nil {
			put(answer)
		}
		return err
	}}
}

// widgetRoot is the widget view: the widget from its argument, or the list to choose from.
var widgetRoot = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	profile, first := parseWidget(arg)
	d := desk{env: env, profile: profile}
	pick, setPick := state.UseState(c, first)
	pages := kit.UsePages(c)
	listed := useWidgets(c, d)
	if pick.key == "" {
		return component.Col(component.Props{Key: "list", Style: kit.Fill},
			widgetChooser(chooserProps{desk: d, listed: listed, pick: setPick}))
	}
	// Closing a widget that was picked from the list returns to the list. Closing a widget that a command opened returns to the
	// previous view.
	closed := func() { setPick(widgetPick{}) }
	if pick == first && len(pages) > 0 && pages[len(pages)-1].View == kit.WidgetView {
		closed = func() { env.Back() }
	}
	return component.Col(component.Props{Key: strings.Join([]string{"widget", pick.extension, pick.key, pick.argument}, "\n"),
		Style: kit.Fill},
		widgetPage(widgetPageProps{desk: d, listed: listed, pick: pick, closed: closed, all: func() { setPick(widgetPick{}) }}))
})

type chooserProps struct {
	desk
	listed widgetList
	pick   func(widgetPick)
}

// widgetChooser lists all widgets.
var widgetChooser = component.New(func(c *state.Ctx, props chooserProps) element.Node {
	d := props.desk
	open := func(w *extensionsv1.Widget) { props.pick(widgetPick{extension: w.GetExtension(), key: w.GetKey()}) }
	return kit.Body(kit.BodyProps{
		About:   d.about(kit.T("Widgets are small live views. An extension's widgets appear here once the extension is running.")),
		Actions: []kit.Action{{Label: kit.T("Start extensions and refresh"), Key: "r", Run: props.listed.again}},
	}, kit.Load(props.listed.Query, func(r *extensionsv1.WidgetsResponse) element.Node {
		return kit.Table(kit.TableProps[*extensionsv1.Widget]{
			Label: kit.T("Widgets"), Items: r.GetWidgets(),
			Key:   func(w *extensionsv1.Widget) string { return w.GetExtension() + "/" + w.GetKey() },
			Empty: kit.T("There are no widgets."), OnOpen: open,
			Columns: []kit.Column[*extensionsv1.Widget]{
				{Title: kit.T("Widget"), Width: 18, Text: func(w *extensionsv1.Widget) string { return "/" + w.GetSpec().GetId() }},
				{Title: kit.T("Description"), Width: style.Fr(3),
					Text: func(w *extensionsv1.Widget) string { return w.GetSpec().GetHelp() }},
				{Title: kit.T("Argument"), Width: style.Fr(1), Quiet: true,
					Text: func(w *extensionsv1.Widget) string { return w.GetSpec().GetUsage() }},
				{Title: kit.T("From"), Width: style.Fr(1), Quiet: true, Text: (*extensionsv1.Widget).GetExtension},
			},
			Actions: func(w *extensionsv1.Widget) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Open"), Key: "o", Primary: true, Do: func() { open(w) }},
					{Label: kit.T("Open with"), Key: "w", Hidden: w.GetSpec().GetUsage() == "", Do: func() {
						d.env.Prompt(kit.Prompt{
							Title: kit.T("Open /%s", w.GetSpec().GetId()), Label: kit.T("Argument"), Optional: true, Yes: kit.T("Open"),
							Hint: kit.T("Usage: %s", w.GetSpec().GetUsage()),
							Submit: func(_ context.Context, argument string) error {
								props.pick(widgetPick{extension: w.GetExtension(), key: w.GetKey(), argument: strings.TrimSpace(argument)})
								return nil
							},
						})
					}},
				}
			},
		})
	}))
})

type widgetPageProps struct {
	desk
	listed widgetList
	pick   widgetPick
	closed func() // Called after the widget has closed itself
	all    func() // Shows the widget list
}

// widgetPage finds a widget in the list and shows it. A missing widget may belong to an extension that has not started, so the page
// asks the server once to start the extensions.
var widgetPage = component.New(func(c *state.Ctx, props widgetPageProps) element.Node {
	d := props.desk
	round, setRound := state.UseState(c, 0)
	looked, setLooked := state.UseState(c, false)
	failed, setFailed := state.UseState(c, error(nil))
	found := props.listed.find(props.pick)
	// The opened widget. It is kept after the widget leaves the list, so that the page can report that the widget is gone.
	opened := state.UseRef(c, (*extensionsv1.Widget)(nil))
	if opened.Current == nil {
		opened.Current = found
	}
	missing := props.listed.Loaded && opened.Current == nil
	state.UseEffect(c, func() state.Cleanup {
		if missing {
			go func() {
				setFailed(props.listed.again(d.env.Life()))
				setLooked(true)
			}()
		}
		return nil
	}, state.On(missing))
	again := func() {
		opened.Current = found
		setRound(round + 1)
	}
	all := kit.Action{Label: kit.T("All widgets"), Do: props.all}
	switch {
	case opened.Current != nil:
		return widgetBox(widgetBoxProps{desk: d, widget: opened.Current, listed: props.listed.Value.GetWidgets(),
			argument: props.pick.argument,
			again:    again, closed: props.closed, all: props.all}).Key(kit.Number(round))
	case props.listed.Err != nil && !props.listed.Loaded:
		return kit.Failed(props.listed.Err, props.listed.Reload)
	case failed != nil:
		return kit.Failed(failed, props.listed.Reload)
	case looked:
		return kit.Empty(kit.T("The extension %s does not have a widget \"%s\", or it is not running.",
			props.pick.extension, props.pick.key), all)
	}
	return kit.Loading(kit.T("Looking for the widget"))
})

// showing is the state of an open widget.
type showing struct {
	view   *protocolv1.WidgetView
	failed string // Error from the last failed call, cleared by the next successful one
	ended  bool   // The widget has ended
	why    string // Explains why the widget ended. Empty means that it closed itself.
	gone   bool   // The widget is no longer in the list
}

type widgetBoxProps struct {
	desk
	widget   *extensionsv1.Widget
	listed   []*extensionsv1.Widget // All current widgets
	argument string
	again    func() // Opens the widget again
	closed   func() // Called after the widget has closed itself
	all      func() // Shows the widget list
}

// widgetBox runs a widget while it is mounted. It opens the widget at the available size, draws each view that the server renders,
// and sends key presses to a widget that accepts them.
var widgetBox = component.New(func(c *state.Ctx, props widgetBoxProps) element.Node {
	d, spec := props.desk, props.widget.GetSpec()
	size, setSize := state.UseState(c, style.Size{})
	store := state.UseMemo(c, func() *state.Store[showing] { return state.NewStore(showing{}) }, state.OnMount)
	run := state.UseMemo(c, func() *atomic.Pointer[icebath.WidgetRun] { return &atomic.Pointer[icebath.WidgetRun]{} }, state.OnMount)
	latest := state.UseMemo(c, func() *atomic.Pointer[style.Size] { return &atomic.Pointer[style.Size]{} }, state.OnMount)
	now := state.Use(c, store)
	ready := !size.Empty()

	state.UseEffect(c, func() state.Cleanup {
		if !ready {
			return nil
		}
		// The widget starts from scratch when the view comes back from behind another view, so the previous state is cleared.
		store.Set(showing{})
		ctx, cancel := context.WithCancel(d.env.Life())
		update := func(change func(*showing)) {
			if ctx.Err() == nil {
				store.Update(func(s showing) showing {
					change(&s)
					return s
				})
			}
		}
		end := func(why string) { update(func(s *showing) { s.ended, s.why = true, why }) }
		go func() {
			r, err := d.env.Client.OpenWidget(ctx, props.widget, icebath.WidgetOptions{
				Profile: d.profile, Argument: props.argument, Cols: size.W, Rows: size.H,
				Viewed: func(v *protocolv1.WidgetView) { update(func(s *showing) { s.view, s.failed = v, "" }) },
				Failed: func(err error) { update(func(s *showing) { s.failed = kit.Said(err) }) },
			})
			if err != nil {
				if usage, ok := errors.AsType[*icebath.WidgetUsageError](err); ok {
					end(usage.Error())
				} else {
					end(kit.Said(err))
				}
				return
			}
			run.Store(r)
			// The available room may have changed while the widget was opening.
			if s := latest.Load(); s != nil {
				_ = r.Resize(s.W, s.H)
			}
			<-r.Done()
			end(kit.Said(r.Err()))
		}()
		return func() {
			cancel()
			if r := run.Swap(nil); r != nil {
				r.Close()
			}
		}
	}, state.On(ready))

	state.UseEffect(c, func() state.Cleanup {
		if ready {
			latest.Store(&size)
			if r := run.Load(); r != nil {
				_ = r.Resize(size.W, size.H)
			}
		}
		return nil
	}, state.On(size))

	state.UseEffect(c, func() state.Cleanup {
		if r := run.Load(); r != nil && props.listed != nil && !r.Listed(props.listed) {
			store.Update(func(s showing) showing {
				s.gone = true
				return s
			})
			r.Close()
		}
		return nil
	}, state.On(props.listed, now.view != nil))

	itself := now.ended && now.why == "" && !now.gone
	state.UseEffect(c, func() state.Cleanup {
		if itself {
			props.closed()
		}
		return nil
	}, state.On(itself))

	press := func(key *protocolv1.Key) bool {
		r := run.Load()
		return key != nil && r != nil && spec.GetInput() && !now.ended && r.Press(key) == nil
	}
	listen := event.Listeners{Handlers: event.Handlers{
		OnKeyDown: func(ev *event.KeyEvent) {
			if press(keyOf(ev)) {
				ev.StopPropagation()
				ev.PreventDefault()
			}
		},
		OnPaste: func(ev *event.ClipboardEvent) {
			if press(&protocolv1.Key{Paste: true, Text: ev.Text}) {
				ev.StopPropagation()
				ev.PreventDefault()
			}
		},
	}}

	var content element.Node
	switch {
	case now.gone:
		content = kit.Banner(style.Warning, kit.T("This widget is no longer available. Its extension was stopped, turned off or changed."))
	case now.ended && now.why != "":
		content = kit.Banner(style.Warning, now.why)
	case now.ended:
		content = kit.Quiet(kit.T("The widget has closed."))
	case now.view != nil:
		content = drawn(drawnProps{view: now.view, size: size, label: kit.Or(spec.GetHelp(), spec.GetId())})
	case now.failed != "":
		content = kit.Banner(style.Danger, now.failed)
	default:
		content = kit.Loading(kit.T("Opening the widget"))
	}
	// Errors are shown below the widget in a reserved row, so that the widget keeps its size.
	below := kit.Quiet(spec.GetHelp())
	switch {
	case now.failed != "" && now.view != nil && !now.ended:
		below = kit.Toned(now.failed, style.Danger)
	case spec.GetInput() && !now.ended:
		below = kit.Quiet(kit.T("The widget receives your key presses. Press Ctrl+W to close it."))
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Widget"), Actions: []kit.Action{
		{Label: kit.T("Open again"), Key: "o", Primary: now.ended, Hidden: !now.ended || now.gone, Do: props.again},
		{Label: kit.T("Close"), Key: "ctrl+w", Global: true, Hidden: now.ended, Do: props.closed},
		{Label: kit.T("All widgets"), Key: "a", Do: props.all},
		{Label: kit.T("Settings"), Key: "s", Hidden: props.widget.GetExtension() != builtIn,
			Do: func() { d.open(kit.SettingsView, "widgets") }},
		{Label: kit.T("Show extension"), Key: "e", Hidden: props.widget.GetExtension() == builtIn,
			Do: func() { d.open("extensions", "show "+props.widget.GetExtension()) }},
	}},
		component.Box(component.Props{
			Label: kit.T("Widget"), Focusable: spec.GetInput(), AutoFocus: spec.GetInput(),
			Style:     style.Merge(kit.Fill, style.Style{Overflow: style.OverflowHidden}),
			Listeners: listen,
			OnLayout:  func(l element.Layout) { setSize(l.Content.Size) },
		}, content),
		component.Box(component.Props{Height: 2, FlexShrink: style.Off, Overflow: style.OverflowHidden}, below))
})
