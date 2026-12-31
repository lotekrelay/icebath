// Package extensions is the Extensions page of the Toolbox: what is installed and how it runs, installing and updating through a review, the
// extensions of projects, the work they do while nobody writes, and their widgets. It is the only place that shows a widget.
package extensions

import (
	"slices"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "extensions", Title: "Extensions", Aliases: []string{"plugins", "widgets", "pets", "add-ons"},
		Targets: []string{"pets", "hatch"}, Widgets: true,
		Areas: []string{"extensions", "widgets", "auxiliary.extensions", "auxiliary.extensions_images"},
		View:  func(v shell.Visit) element.Node { return view(v) }}
}

// The tabs besides the settings.
const (
	main     = "main"
	widgets  = "widgets"
	projects = "projects"
	idle     = "idle"
)

// askedWidget returns the key of the widget a visit opens, as "extension/key", with what the widget opens with. It returns false for a visit
// that opens none.
func askedWidget(v shell.Visit) (key, argument string, ok bool) {
	key, argument, _ = strings.Cut(v.Argument, " ")
	_, name, found := strings.Cut(key, "/")
	plain := strings.NewReplacer("_", "-")
	return key, argument, found && name != "" && plain.Replace(strings.ToLower(name)) == plain.Replace(strings.ToLower(v.Target))
}

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at := kit.UseTabs(c, v, main, func(v shell.Visit) string {
		if _, _, ok := askedWidget(v); ok || v.Target == "pets" || v.Target == "hatch" {
			return widgets
		}
		switch first := slices.Concat(strings.Fields(v.Argument), []string{""})[0]; first {
		case "project", "projects":
			return projects
		case "idle":
			return idle
		}
		return main
	})
	return ui.Parts("Extensions", at,
		ui.Part{ID: main, Label: "Extensions", Content: kit.Tab(main, installed(v))},
		ui.Part{ID: widgets, Label: "Widgets", Content: kit.Tab(widgets, shows(v))},
		ui.Part{ID: projects, Label: "Projects", Content: kit.Tab(projects, local())},
		ui.Part{ID: idle, Label: "Idle work", Content: kit.Tab(idle, tasks())},
		settingsform.Part("extensions", v))
})
