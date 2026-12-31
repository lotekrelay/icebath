package settings_test

import (
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// TestSectionsStayTogether holds the pages of the whole client to the server's section tree. A section the server lists inside another one
// can have a key that does not start like it, and falls to General when the page with the other one does not name it too.
func TestSectionsStayTogether(t *testing.T) {
	r := start(t, harness.Options{})
	all, err := configv1connect.NewConfigServiceClient(r.Conn).List(background(t), &configv1.ListRequest{Bare: true})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := shell.New(tui.Places(speak.Sound{})...)
	if err != nil {
		t.Fatal(err)
	}
	// While places are missing, a section can be on General because the page it belongs to is not there. With all nine it is a mistake.
	const places = 9
	wrong := t.Errorf
	if len(registry.Places()) < places {
		wrong = t.Logf
	}
	sections := map[string]*configv1.Section{}
	for _, x := range all.GetSections() {
		sections[x.GetKey()] = x
	}
	for _, x := range all.GetSections() {
		around := x.GetInto()
		if around == "" {
			around = x.GetParent()
		}
		if x.GetArea() || around == "" {
			continue
		}
		home, ok := registry.Area(x.GetKey())
		whole, found := registry.Area(around)
		if !ok || !found {
			t.Errorf("No page has the section %s.", x.GetKey())
			continue
		}
		if home.ID == "general" && whole.ID != "general" {
			wrong("The section %s (%s) is on General, and the server lists it in %s, which is on %s. Add %q to the Areas of the page %s.", x.GetKey(), x.GetTitle(), around, whole.Title, x.GetKey(), whole.ID)
		}
	}
	for _, x := range all.GetSettings() {
		if _, ok := registry.Area(x.GetKey()); !ok {
			t.Errorf("No page has the setting %s.", x.GetKey())
		}
	}
}
