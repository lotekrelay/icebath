package shell

import (
	"slices"
	"testing"

	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
)

// TestAWidgetsCommandIsSaid lists the command of a widget next to one that opens a page. The page that shows widgets is not what the widget's
// command stands for, so the palette lists the command itself and the page keeps its own row.
func TestAWidgetsCommandIsSaid(t *testing.T) {
	view := func(Visit) element.Node { return nil }
	registry, err := New(Place{ID: "yard", Title: "Yard", Letter: "y", Pages: []Page{{ID: "shed", Title: "Shed", View: view}, {ID: "gadgets", Title: "Gadgets", Widgets: true, View: view}}})
	if err != nil {
		t.Fatal(err)
	}
	w := &window{registry: registry}
	slash := []*slashv1.Command{
		{Name: "shed", Help: "Opens the shed", UiAction: &slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW, Target: "shed"}},
		{Name: "rain", Help: "Shows the rain", UiAction: &slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_OPEN_WIDGET, Extension: "weather", Target: "rain"}},
	}
	labels := func(rows []component.Command) (all []string) {
		for _, row := range rows {
			all = append(all, row.Label+" "+row.Badge)
		}
		return all
	}
	if got := labels(w.slashRows(slash)); !slices.Equal(got, []string{"/rain "}) {
		t.Errorf("The commands that are said are %q.", got)
	}
	if got := labels(w.pageRows(slash)); !slices.Equal(got, []string{"Shed /shed", "Gadgets "}) {
		t.Errorf("The pages and their commands are %q.", got)
	}
}
