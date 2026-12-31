package settingsform

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
)

// claims is how the pages of the client share the settings, for the places that are not in this tree too. A key by itself is a claim like
// that of a section, and the longest one that a key starts with wins.
var claims = []struct {
	page  string
	areas []string
}{
	{"General", []string{"*"}},
	{"Chat", []string{"sessions", "media", "projects", "tools.checkpoints", "context", "prompt_cache", "references", "agent.busy_input_mode", "tools.terminal.line_shell"}},
	{"Voice", []string{"voice", "stt", "tts", "wake_word"}},
	{"Agent", []string{"agent", "auxiliary", "delegation"}},
	{"Startup", []string{"launch", "lifecycle", "power"}},
	{"Network", []string{"network", "api", "acp", "transports"}},
	{"Providers", []string{"providers", "models", "credentials", "tokenizers", "codex_app", "agent.provider", "agent.model", "agent.fallback_providers"}},
	{"On this computer", []string{"llamacpp"}},
	{"Share with other apps", []string{"relay", "signin_proxy"}},
	{"Runs", []string{"runner"}},
}

func homes() []shell.Place {
	place := shell.Place{ID: "test", Title: "Test", Letter: "t"}
	for _, claim := range claims {
		id := strings.ReplaceAll(strings.ToLower(claim.page), " ", "-")
		view := func(v shell.Visit) element.Node { return Tab(id, v) }
		if claim.page == "General" {
			view = func(v shell.Visit) element.Node { return Everything(id, v) }
		}
		place.Pages = append(place.Pages, shell.Page{ID: id, Title: claim.page, Areas: claim.areas, View: view})
	}
	return []shell.Place{place}
}

// TestEverySettingHasOneHome walks the whole schema of a server: one page edits each setting, whatever section the server merges into which,
// and a search that finds it opens it on that page. Every other page shows at most a line that leads there.
func TestEverySettingHasOneHome(t *testing.T) {
	r := harness.Start(t, harness.Options{Places: homes()})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	list, err := configv1connect.NewConfigServiceClient(r.Conn).List(ctx, &configv1.ListRequest{Entries: true})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := shell.New(homes()...)
	if err != nil {
		t.Fatal(err)
	}
	s := read(list)
	edits, leads := map[string][]string{}, map[string][]string{}
	for _, page := range registry.Places()[0].Pages {
		for _, search := range []bool{false, true} {
			for _, line := range s.placed(page.ID, registry.Area, func(row) bool { return true }, search) {
				if line.hit == nil && !search {
					edits[line.GetKey()] = append(edits[line.GetKey()], page.Title)
				} else if line.hit != nil {
					leads[line.hit.GetKey()] = append(leads[line.hit.GetKey()], page.Title)
				}
			}
		}
	}
	for _, x := range list.GetSettings() {
		if x.GetInternal() || x.GetEntryOf() != "" {
			continue
		}
		key := x.GetKey()
		home, ok := registry.Area(key)
		if !ok || !slices.Equal(edits[key], []string{home.Title}) {
			t.Errorf("%s is edited on %v, and should be on one page.", key, edits[key])
			continue
		}
		if slices.Contains(leads[key], home.Title) {
			t.Errorf("%s has a line on %s that leads to %s itself.", key, home.Title, home.Title)
		}
		// What a search opens is on the page the search goes to: the setting, or the one whose choice sets it.
		found, _ := s.find(key, func(key string) bool { at, ok := registry.Area(key); return ok && at.ID == home.ID })
		if at, ok := registry.Area(found); !ok || at.ID != home.ID || found != key && found != x.GetCoveredBy() {
			t.Errorf("A search for %s goes to %s and opens %q there.", key, home.Title, found)
		}
	}
	for key, want := range map[string]string{"agent.busy_input_mode": "Chat", "tools.terminal.line_shell": "Chat", "runner": "Runs", "llamacpp": "On this computer", "codex_app": "Providers", "stt": "Voice", "agent.model": "Providers", "agent.provider": "Providers",
		"agent.fallback_providers": "Providers", "agent.reasoning_effort": "Agent", "credentials": "Providers", "relay": "Share with other apps"} {
		if at, _ := registry.Area(key); at.Title != want {
			t.Errorf("%s is on %s, not on %s.", key, at.Title, want)
		}
	}
	// The sections the server merges into one of another page are a line there, and not a set of editors.
	for _, merged := range []struct{ section, page string }{{"llamacpp", "Providers"}, {"codex_app", "Network"}} {
		if !slices.Contains(leads[merged.section], merged.page) {
			t.Errorf("%s has no line that leads to the section %s.", merged.page, merged.section)
		}
	}

	// By keyboard, one setting of each page.
	for _, claim := range claims[1:] {
		key := ""
		for _, x := range s.rows {
			if at, _ := registry.Area(x.GetKey()); at.Title == claim.page && ordinary(x.Setting) && (key == "" || x.GetKey() == claim.areas[len(claim.areas)-1]) {
				key = x.GetKey()
			}
		}
		if key == "" {
			t.Errorf("The page %s has no setting to open.", claim.page)
			continue
		}
		header := func(page string) func() bool {
			return func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], page) }
		}
		r.Go("General")
		r.Until("the page General", header("General"))
		r.See("Every section")
		r.Keys("/", "end", "ctrl+u")
		r.Type(key)
		r.Keys("enter")
		r.Until(claim.page+" for "+key, header(claim.page))
		r.Until("the key "+key, func() bool {
			return strings.Contains(strings.Join(strings.Fields(r.Text()), ""), strings.ReplaceAll(key, " ", "")[:min(len(key), 26)])
		})
	}
}
