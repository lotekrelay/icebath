package settingsform

import (
	"context"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
)

// TestSchemaListsEverySetting holds the order of the form to the server's own count: every setting it lists stands in the form once, and
// each area has as many as the server says.
func TestSchemaListsEverySetting(t *testing.T) {
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "settings", Title: "Settings", Letter: "e", Pages: []shell.Page{
		{ID: "general", Title: "General", Areas: []string{"*"}, View: func(v shell.Visit) element.Node { return Everything("general", v) }}}}}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	settings := configv1connect.NewConfigServiceClient(r.Conn)
	for _, w := range []struct{ key, value string }{{"peers.list", `{"with.dot": {url: "http://127.0.0.1:1"}}`}, {"agent.reasoning_overrides", `{"m-1.5": high}`}} {
		if _, err := settings.Set(ctx, &configv1.SetRequest{Key: w.key, Value: w.value}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := settings.List(ctx, &configv1.ListRequest{Entries: true})
	if err != nil {
		t.Fatal(err)
	}
	s := read(all)
	seen, editable := map[string]int{}, map[string]int32{}
	for _, r := range s.rows {
		seen[r.GetKey()]++
		if ordinary(r.Setting) {
			editable[r.area]++
		}
		if r.heading == "" {
			t.Errorf("%s stands under no heading.", r.GetKey())
		}
	}
	for _, x := range all.GetSettings() {
		want := 1
		if x.GetInternal() || x.GetEntryOf() != "" {
			want = 0
		}
		if seen[x.GetKey()] != want {
			t.Errorf("%s stands in the form %d times, and should %d times.", x.GetKey(), seen[x.GetKey()], want)
		}
	}
	totals := map[string]int32{}
	for _, x := range all.GetSections() {
		totals[x.GetAreaOf()] += x.GetTotal()
	}
	for area, total := range totals {
		// The total of a section counts those of the sections under it, so only the areas without any compare directly.
		if x := s.sections[area]; x != nil && total == x.GetTotal() && editable[area] != total {
			t.Errorf("The area %s has %d settings in the form, and the server counts %d.", area, editable[area], total)
		}
	}

	yes := func(string) bool { return true }
	for key, want := range map[string]struct{ found, scope string }{
		"agent":                            {"agent.fast_mode_window", ""},
		"api.enabled":                      {"api.enabled", ""},
		"API.Enabled":                      {"api.enabled", ""},
		`peers.list.with\.dot`:             {`peers.list.with\.dot.url`, `peers.list.with\.dot`},
		`peers.list.with\.dot.note`:        {`peers.list.with\.dot.note`, `peers.list.with\.dot`},
		`agent.reasoning_overrides.m-1\.5`: {`agent.reasoning_overrides.m-1\.5`, `agent.reasoning_overrides.m-1\.5`},
		"agent.provider":                   {"agent.model", ""}, // The choice of the model sets it.
		"no.such.setting":                  {"", ""},
	} {
		found, scope := s.find(key, yes)
		if key == "agent" {
			if s.kept(found).GetPlace() != "agent" {
				t.Errorf("The section agent opens at %s.", found)
			}
			continue
		}
		if found != want.found || scope != want.scope {
			t.Errorf("%s leads to %q in %q, not to %q in %q.", key, found, scope, want.found, want.scope)
		}
	}
}
