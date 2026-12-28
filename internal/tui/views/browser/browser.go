// Package browser has the views for the agent's tools beyond files and commands: its browser, computer use, its own desktop with a live
// picture, web search, image and video generation, and the design skills.
package browser

import (
	"strings"

	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	group := kit.T("Tools")
	return []kit.View{
		{
			ID: "browser", Title: kit.T("Browser"), Group: group,
			About:    kit.T("See where the agent's browser runs, or connect the agent to your browser"),
			Keywords: []string{"camofox", "chrome", "chromium", "cdp", "web pages"},
			Render:   func(arg string) element.Node { return browserView(aimed(arg)) },
		},
		{
			ID: "computer", Title: kit.T("Computer use"), Group: group,
			About:    kit.T("The driver that lets the agent use the apps on the server's computer"),
			Keywords: []string{"driver", "permissions", "accessibility", "screen recording"},
			Render:   func(arg string) element.Node { return computerView(aimed(arg)) },
		},
		{
			ID: "desktop", Title: kit.T("Agent desktop"), Group: group,
			About:    kit.T("The agent's hidden desktop: watch it, take control, start it and stop it"),
			Keywords: []string{"vnc", "screen", "take over", "viewer"},
			Render:   func(arg string) element.Node { return desktopView(aimed(arg)) },
		},
		{
			ID: "web", Title: kit.T("Web search and reading"), Group: group,
			About:    kit.T("The services that search the web and read pages for the agent"),
			Keywords: []string{"search engine", "extract"},
			Render:   func(arg string) element.Node { return webView(aimed(arg)) },
		},
		{
			ID: "images", Title: kit.T("Image generation"), Group: group,
			About:    kit.T("Choose the service and the model for images, and make an image"),
			Keywords: []string{"imagegen", "pictures", "draw"},
			Render:   func(arg string) element.Node { return mediaView(mediaProps{aim: aimed(arg)}) },
		},
		{
			ID: "videos", Title: kit.T("Video generation"), Group: group,
			About:    kit.T("Turn video generation on or off, and choose the service and the model for videos"),
			Keywords: []string{"videogen", "movies"},
			Render:   func(arg string) element.Node { return mediaView(mediaProps{aim: aimed(arg), video: true}) },
		},
		{
			ID: "design", Title: kit.T("Design skills"), Group: group,
			About:    kit.T("The design skill packs, their engine and their checks"),
			Keywords: []string{"impeccable", "hallmark", "egm", "lint"},
			Render:   func(arg string) element.Node { return designView(aimed(arg)) },
		},
	}
}

// aim is a view's parsed argument: the profile from a leading @name, and the words after it. An empty profile means the window's profile.
type aim struct {
	profile string
	words   []string
}

// aimed parses a view's argument the same way the server's slash commands parse their arguments.
func aimed(arg string) aim {
	words := strings.Fields(arg)
	var a aim
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		a.profile, words = words[0][1:], words[1:]
	}
	a.words = words
	return a
}

// verb returns the first word in lower case, or an empty string.
func (a aim) verb() string {
	return strings.ToLower(a.word(0))
}

// word returns the word at i, or an empty string.
func (a aim) word(i int) string {
	if i >= len(a.words) {
		return ""
	}
	return a.words[i]
}

// rest returns the words from i to the end, joined by spaces.
func (a aim) rest(i int) string {
	if i >= len(a.words) {
		return ""
	}
	return strings.Join(a.words[i:], " ")
}
