package web

import (
	"strings"
	"testing"
)

// toolboxPages are the pages of the Toolbox place, by ID, with their titles.
var toolboxPages = []struct{ id, title string }{
	{"tools", "Tools"}, {"mcp", "MCP servers"}, {"skills", "Skills"}, {"extensions", "Extensions"}, {"memory", "Memory"}, {"browser", "Browser"}, {"desktop", "Desktop"},
	{"lsp", "Language servers"}, {"web", "Web search"}, {"images", "Images and video"}, {"meetings", "Meetings"}, {"spotify", "Spotify"}, {"hooks", "Hooks"},
}

// TestToolboxOpens opens every page of the place from its column with the keyboard and waits until each has read what it shows.
func TestToolboxOpens(t *testing.T) {
	r := open(t, options{Path: "tools"})
	for _, page := range toolboxPages {
		r.Visit(page.id)
		r.Until(page.title, `document.querySelector('.page:not([hidden]) .ph h1')?.innerText === `+quoted(page.title)+` && !document.querySelector('.page:not([hidden]) .loading')`)
		var broken string
		r.Eval(`[...document.querySelectorAll('.page:not([hidden]) .empty.broken')].map(e => e.innerText).join('\n')`, &broken)
		if strings.TrimSpace(broken) != "" {
			t.Errorf("%s: %s", page.title, broken)
		}
	}
}
