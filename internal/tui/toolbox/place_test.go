package toolbox_test

import (
	"slices"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/system"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox"
)

func TestMain(m *testing.M) { harness.Main(m) }

// places are the Toolbox and a place that brings the sheet for a sign-in, as the Models place does in the program.
func places() []shell.Place {
	other := system.Place()
	other.Sheets = map[link.Need]shell.Sheet{link.NeedSignIn: signin.Needed}
	return []shell.Place{toolbox.Place(), other}
}

// TestEveryPageOpens opens each page from the search with the keyboard and reaches its content and its Settings tab.
func TestEveryPageOpens(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Places = places()
			r := harness.Start(t, o)
			for _, page := range toolbox.Place().Pages {
				r.Go(page.Title)
				r.See("Toolbox / " + page.Title)
				r.Until(page.Title+" to load", func() bool { return !r.Shows("Loading") })
				if r.Shows("The server sent nothing") || r.Shows("This may be out of date") {
					t.Errorf("%s does not show what it is for:\n%s", page.Title, r.Text())
				}
				if at := r.Focus(); at == "nothing" || strings.HasPrefix(at, "scroll") {
					t.Errorf("%s leaves the keyboard on %s:\n%s", page.Title, at, r.Text())
				}
				for _, stop := range r.Reach() {
					if stop == "nothing" {
						t.Errorf("Tab on %s reaches nothing: %v", page.Title, r.Reach())
						break
					}
				}
				r.Shot("place-" + page.ID + "-" + name)
			}
		})
	}
}

// TestSettingsHaveOnePageEach holds the pages to the server's schema: a section a page names exists, and every one with settings of the
// Toolbox shows on the page that names it.
func TestSettingsHaveOnePageEach(t *testing.T) {
	r := harness.Start(t, harness.Options{Places: places()})
	all, err := configv1connect.NewConfigServiceClient(r.Conn).List(t.Context(), &configv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	known := func(key string) bool {
		return slices.ContainsFunc(all.GetSections(), func(s *configv1.Section) bool { return s.GetKey() == key }) ||
			slices.ContainsFunc(all.GetSettings(), func(s *configv1.Setting) bool { return s.GetKey() == key })
	}
	registry, err := shell.New(places()...)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all.GetSettings() { // The Settings tab leads from a setting a service manages to the page that has its domain.
		page, ok := registry.Area(x.GetKey())
		if !ok || !x.GetCustom() || !slices.ContainsFunc(toolbox.Place().Pages, func(p shell.Page) bool { return p.ID == page.ID }) {
			continue
		}
		if to, ok := registry.Target(x.GetDomain().GetDomain()); !ok || to.ID != page.ID {
			t.Errorf("The setting %s of the page %s belongs to the domain %s, which that page does not answer for.", x.GetKey(), page.ID, x.GetDomain().GetDomain())
		}
	}
	for _, page := range toolbox.Place().Pages {
		for _, area := range page.Areas {
			if !known(area) {
				t.Errorf("The page %s names the settings section %s, which the server does not have.", page.ID, area)
			}
			if !slices.ContainsFunc(all.GetSettings(), func(s *configv1.Setting) bool { return s.GetKey() == area || strings.HasPrefix(s.GetKey(), area+".") }) {
				t.Errorf("The section %s of the page %s holds no setting.", area, page.ID)
			}
		}
	}
}

// TestCommandsLeadHere runs through the server's slash commands: each view that belongs to the Toolbox opens the page that owns it.
func TestCommandsLeadHere(t *testing.T) {
	registry, err := shell.New(places()...)
	if err != nil {
		t.Fatal(err)
	}
	for target, id := range map[string]string{"browser": "browser", "vault": "browser", "computer": "desktop", "desktop": "desktop", "connections": "mcp", "mcp": "mcp",
		"mcp-events": "mcp", "curator": "skills", "design": "skills", "skills": "skills", "extensions": "extensions", "pets": "extensions", "hatch": "extensions", "hooks": "hooks",
		"nemorelay": "hooks", "images": "images", "videos": "images", "journey": "memory", "memory": "memory", "lsp": "lsp", "meet": "meetings",
		"teams-pipeline": "meetings", "spotify": "spotify", "tools": "tools", "web": "web"} {
		if page, ok := registry.Target(target); !ok || page.ID != id {
			t.Errorf("The view %s should open the page %s.", target, id)
		}
	}
	r := harness.Start(t, harness.Options{Places: places()})
	all, err := slashv1connect.NewSlashServiceClient(r.Conn).List(t.Context(), &slashv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, command := range all.GetCommands() {
		if a := command.GetUiAction(); a.GetKind() == slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW {
			seen[a.GetTarget()] = true
		}
	}
	if !seen["mcp"] || !seen["skills"] {
		t.Errorf("The server lists no command that opens the MCP servers or the skills: %v", seen)
	}
}
