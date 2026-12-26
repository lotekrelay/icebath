package kit

import (
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// appContext gives every component the window's working state.
var appContext = m.NewContext[*core.App](nil)

// navContext gives every component the way around the window.
var navContext = m.NewContext(Nav{})

// Provide lets every component under children reach app and nav.
func Provide(app *core.App, nav Nav, children ...m.Node) m.Node {
	return appContext.Provider(app, navContext.Provider(nav, children...))
}

// UseApp returns the window's working state.
func UseApp(c *m.Ctx) *core.App {
	return m.UseContext(c, appContext)
}

// UseWords returns the language the window speaks, with the client's own words in it. The component draws again when it changes.
func UseWords(c *m.Ctx) *lang.Language {
	return m.UseStore(c, UseApp(c).Words)
}

// UseLink returns where the client works. The component draws again when the client reaches another server or switches profile.
func UseLink(c *m.Ctx) core.Link {
	return m.UseStore(c, UseApp(c).Link)
}

// UseNav returns the way around the window.
func UseNav(c *m.Ctx) Nav {
	return m.UseContext(c, navContext)
}

// Nav is the way around the window: every place a view can send the user, and every question it can ask them.
type Nav struct {
	// Open shows the view that owns target, narrowed to argument. It reports whether the client has such a view
	Open func(target, argument string) bool
	// Has reports whether the client has a view that target opens, without opening it
	Has func(target string) bool
	// Setting shows the settings with the section or the setting key open
	Setting func(key string)
	// Back leaves the view on top and shows what was under it
	Back func()
	// Home shows the conversation
	Home func()
	// Session shows the session id in the conversation
	Session func(id string)
	// Compose shows the conversation with text in the message field, ready to edit and send
	Compose func(text string)
	// Command runs one slash command line and shows what it answered
	Command func(line string)
	// Palette opens the command palette with query typed in
	Palette func(query string)
	// Ask shows a dialog over the window. render gets a function that closes it
	Ask func(render func(close func()) m.Node)
	// Link opens an address in the user's browser
	Link func(address string)
}
