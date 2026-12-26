package views

import (
	"context"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	protocolv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/protocol/v1"
	extensionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/v1"
)

// widgetsView lists the widgets the profile has, and shows or closes them in the window.
func widgetsView() View {
	return View{
		Target: "widgets", Also: []string{"widget"}, Title: "Widgets", About: "Show and close the small live views icebath and extensions bring",
		Group: GroupExtend, Words: "glance live panel ambient ticker",
		Render: func(open Open) m.Node { return widgetsPage(open) },
	}
}

// The size, in character cells, a widget opens at before the window sizes it.
const (
	widgetsCols = 32
	widgetsRows = 12
)

// widgetsPage lists every profile widget, built-in widgets first, each with its help and usage, and opens the chosen widget with the
// argument its usage asks for. The window draws the shown widgets.
var widgetsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	held := m.UseStore(c, app.Widgets)
	shown := map[string]core.Widget{}
	for _, widget := range held.Open {
		shown[widget.Key] = widget
	}
	asked := strings.TrimPrefix(strings.TrimSpace(open.Argument), "/")
	if word, _, ok := strings.Cut(asked, " "); ok {
		asked = word
	}
	choose := ""
	for _, widget := range held.Listed {
		if asked != "" && (widget.GetKey() == asked || widget.GetSpec().GetId() == asked || widget.GetExtension() == asked) {
			choose = core.WidgetKey(widget)
			break
		}
	}
	show := func(widget *extensionsv1.Widget) {
		spec := widget.GetSpec()
		if strings.TrimSpace(spec.GetUsage()) == "" {
			app.ShowWidget(widget, "", widgetsCols, widgetsRows)
			return
		}
		// Brackets around a usage mean the widget shows without it, and the prompt tells the user that, since the brackets alone are easy to miss.
		about := spec.GetHelp()
		if strings.HasPrefix(strings.TrimSpace(spec.GetUsage()), "[") {
			about = strings.TrimSpace(about + "\n" + w.T("You can leave it blank."))
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Show /%s", spec.GetId()), About: about, Hint: spec.GetUsage(), Action: w.T("Show"),
				Close: close,
				Submit: func(_ context.Context, argument string) error {
					app.ShowWidget(widget, strings.TrimSpace(argument), widgetsCols, widgetsRows)
					return nil
				}})
		})
	}
	note := w.N(len(held.Listed), "%d widget", "%d widgets", len(held.Listed))
	if len(held.Open) > 0 {
		note = w.T("%s, %s showing", note, w.Number(len(held.Open)))
	}
	return m.Box(m.Props{Key: choose, Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*extensionsv1.Widget]{
		Page: kit.PageProps{
			Title: w.T("Widgets"), Note: note, Close: open.Close,
			Actions: []kit.Action{
				{Key: "x", Title: w.T("close all"), Off: off(len(held.Open) == 0, w.T("The window does not show a widget.")), Run: func() {
					for _, widget := range held.Open {
						app.CloseWidget(widget.Key)
					}
				}},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("widgets") }},
			},
		},
		ID:     "widgets",
		Items:  held.Listed,
		Choose: choose,
		Empty: kit.EmptyProps{Title: w.T("No widgets"),
			About:  w.T("Widgets are small live views, such as the weather or a ticker. An extension that serves one lists it here once it runs."),
			Action: &kit.Action{Title: w.T("Open extensions"), Run: func() { nav.Open("extensions", "") }}},
		Row: func(widget *extensionsv1.Widget) kit.Row {
			spec, key := widget.GetSpec(), core.WidgetKey(widget)
			row := kit.Row{Key: key, Title: "/" + spec.GetId(), Note: spec.GetHelp(), Plain: true, Group: widgetsGroup(w.T("Built in"), widget),
				Find: widget.GetExtension() + " " + spec.GetUsage()}
			if spec.GetMode() == protocolv1.Mode_MODE_MODAL {
				row.Badge = w.T("takes keys")
			}
			if on, ok := shown[key]; ok {
				row.Plain, row.Tone, row.Badge = false, core.ToneGood, w.T("showing")
				if on.Problem != "" {
					row.Tone = core.ToneError
				}
			}
			return row
		},
		Detail: func(widget *extensionsv1.Widget) m.Node {
			spec := widget.GetSpec()
			kind := w.T("Beside the session, without capturing keys")
			if spec.GetMode() == protocolv1.Mode_MODE_MODAL {
				kind = w.T("Over the window, capturing all input until closed")
			}
			refresh := ""
			if spec.GetRefresh() != nil && spec.GetRefresh().AsDuration() > 0 {
				refresh = w.T("Every %s", kit.Took(spec.GetRefresh().AsDuration()))
			}
			on, showing := shown[core.WidgetKey(widget)]
			state := ""
			if showing {
				state = w.T("The window shows it")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, "/"+spec.GetId(), spec.GetHelp()),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: state, Tone: core.ToneGood},
					{Name: w.T("Problem"), Value: on.Problem, Tone: core.ToneError},
					{Name: w.T("From"), Value: widgetsGroup(w.T("icebath itself"), widget)},
					{Name: w.As("syntax", "Usage"), Value: strings.TrimSpace("/" + spec.GetId() + " " + spec.GetUsage()), Code: true},
					{Name: w.T("Shows"), Value: kind},
					{Name: w.T("Refreshes"), Value: refresh},
				}),
			)
		},
		Actions: func(widget *extensionsv1.Widget) []kit.Action {
			key, extension := core.WidgetKey(widget), widget.GetExtension()
			_, showing := shown[key]
			// Space shows a widget the window does not show and closes one it shows, so before the widget shows, enter and space are one
			// action.
			acts := []kit.Action{{Key: "enter", Also: []string{"space"}, Title: w.T("show"), Main: true, Run: func() { show(widget) }}}
			if showing {
				acts = []kit.Action{
					{Key: "enter", Title: w.T("reopen"), Main: true, Run: func() { show(widget) }},
					{Key: "space", Title: w.T("close"), Run: func() { app.CloseWidget(key) }},
				}
			}
			return append(acts, kit.Action{Key: "o", Title: w.T("open its extension"),
				Off: off(extension == widgetsItself, w.T("icebath itself serves this widget.")), Run: func() { nav.Open("extensions", extension) }})
		},
	}))
})

// widgetsItself is the extension name for the server's own widgets.
const widgetsItself = "icebath"

// widgetsGroup returns the extension that serves widget, and itself for a widget icebath serves.
func widgetsGroup(itself string, widget *extensionsv1.Widget) string {
	if widget.GetExtension() == widgetsItself {
		return itself
	}
	return widget.GetExtension()
}
