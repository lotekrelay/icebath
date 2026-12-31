package web

import (
	"slices"
	"strings"
	"testing"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
)

// TestToolboxTools turns a tool off and on, a toolset off for one place alone and back, and searches the tools.
func TestToolboxTools(t *testing.T) {
	issues := wiringNewMCP(t, &wiringMCP{})
	r := open(t, options{Path: "tools"})
	client := toolsv1connect.NewToolServiceClient(r.Conn)
	list := func() *toolsv1.ListResponse { return ask(r, client.List, &toolsv1.ListRequest{}) }
	r.Until("the tools", wiringPage+`?.querySelector('.grid tbody tr[data-row]')`)
	r.Press("Escape")
	r.Shot("tools")
	disabled := func(name string) bool {
		all := list().GetTools()
		return all[slices.IndexFunc(all, func(tool *toolsv1.Tool) bool { return tool.GetName() == name })].GetDisabled()
	}
	r.Press("/")
	r.Type("write_file")
	r.Until("the one", wiringPage+`.querySelectorAll('.grid tbody tr[data-row]').length === 1`)
	r.Reach("Write")
	r.Until("the row", `document.activeElement.matches('tr[data-row]')`)
	r.Press("Space")
	r.Eventually("it off", func() bool { return disabled("write_file") })
	r.Until("the switch", `document.activeElement.querySelector('[role=switch]').getAttribute('aria-checked') === 'false'`)
	r.Press("Space")
	r.Eventually("it on", func() bool { return !disabled("write_file") })
	r.Press("Enter")
	r.Until("all about it", inDialog+`?.innerText.includes('What the model is told')`)
	r.Shot("tools-one")
	r.Press("Escape")

	// A toolset for one place.
	place := list().GetPlaces()[0]
	r.Visit("tools?tab=places&place=" + place.GetName())
	r.Until("the place", wiringPage+`.querySelector('.dh h2')?.innerText === `+quoted(place.GetTitle())+` && `+wiringPage+`.querySelector('.grid tr[data-row] [aria-checked=true]')`)
	r.Shot("tools-places")
	r.Eval(wiringPage+`.querySelector('.grid tr[data-row]:has([aria-checked=true])').focus()`, nil)
	r.Press("Space")
	now := func() *toolsv1.Place {
		all := list().GetPlaces()
		return all[slices.IndexFunc(all, func(p *toolsv1.Place) bool { return p.GetName() == place.GetName() })]
	}
	r.Eventually("the toolset off there", func() bool { return len(now().GetOff()) == 1 })
	r.Reach("Put it back")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Put the place back?')`)
	r.ReachBack("Put it back")
	r.Press("Enter")
	r.Eventually("the place as it came", func() bool { return len(now().GetOff()) == 0 })

	r.Visit("tools?tab=sets")
	r.Until("the toolsets", wiringPage+`.querySelectorAll('.srv').length > 3`)
	r.Shot("tools-sets")
	r.Visit("mcp")
	r.Press("a")
	r.Until("the field", inDialog+` && document.activeElement.matches('.in.w-big')`)
	r.Type(issues.URL)
	r.Until("an address", inDialog+`.innerText.includes('An address.')`)
	r.Press("Enter")
	r.Until("it added", `!`+inDialog+` && `+wiringPage+`.querySelector('.dh .st.ok')`)
	r.Visit("tools?tab=search")
	r.Until("the form", wiringPage+`.querySelector('textarea')`)
	r.Reach("What the agent looks for")
	r.Type("remove an issue")
	r.Reach("Search")
	r.Press("Enter")
	r.Until("what it found", wiringPage+`.querySelector('.form .outcome, .stack .line')`)
	r.Shot("tools-search")
	answer := ask(r, client.Search, &toolsv1.SearchRequest{Queries: []string{"remove an issue"}})
	if found := answer.GetTotal() > 0 && len(answer.GetAnswers()[0].GetTools()) > 0; found != r.Has(".tabbody .stack .line") {
		t.Errorf("The page and the server differ on what the search found: %v", answer)
	}
}

// TestToolboxToolsSettings holds which settings the page of the tools has: those no other page claims. It fails until the shared form leaves out the
// sections of other pages.
func TestToolboxToolsSettings(t *testing.T) {
	r := open(t, options{Path: "tools?tab=settings"})
	r.Until("the settings", wiringPage+`?.querySelectorAll('.set').length > 3`)
	var keys []string
	r.Eval(`[...`+wiringPage+`.querySelectorAll('.set .ti')].map(e => e.title || e.innerText)`, &keys)
	var text string
	r.Eval(wiringPage+`.querySelector('.tabbody').innerText`, &text)
	for _, other := range []string{"MCP servers", "Language servers", "Spotify", "Google Meet", "X search"} {
		if strings.Contains(text, other) {
			t.Errorf("The settings of the tools show the section %s, which another page has. The settings are %q.", other, keys)
		}
	}
}
