// Package settingsform draws and edits settings. It knows no setting: the sections, titles, help, bounds, choices, defaults and reasons
// all come from the server's ConfigService, and so does every verdict on a value.
//
// # The Settings tab of a page
//
// A page names the settings sections it edits in shell.Page.Areas and shows [Part] as its last tab. The tab lists exactly the settings
// the registry gives to the page, so a section one page names never shows on another. A visit for a setting ([Asked]), which is what
// Nav.Setting, a search hit and the server's settings actions make, turns to the tab, and the tab opens the setting by itself:
//
//	var voice = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
//		at, show := state.UseState(c, "services")
//		shell.UseVisit(c, v, func(v shell.Visit) {
//			if settingsform.Asked(v) {
//				show(settingsform.ID)
//			}
//		})
//		return ui.Parts("Voice", state.Bind(at, show),
//			ui.Part{ID: "services", Label: "Services", Content: services()},
//			settingsform.Part("voice", v))
//	})
//
//	shell.Page{ID: "voice", Title: "Voice", Areas: []string{"voice", "stt", "tts", "wake_word"}, View: ...}
//
// A page that is nothing but settings uses [Tab] as its whole view, and does without [Asked].
//
// Areas go by the start of a key. A section the server lists with another one (Section.into) has a key of its own, so a page names it
// too, as "stt" above. A section nobody names is on the page with the area "*".
//
// A page can name a single key, such as "agent.busy_input_mode", and has that setting then while another page keeps its section: the longest
// start of a key wins. The page with the section still lists the setting in its place, as a line that says which page has it and goes there,
// and a section inside its own that another page has as one such line. So nobody looks for a setting where the server lists it and finds
// nothing.
//
// # One setting
//
// [One] edits a single setting anywhere, such as in a dialog or beside what it configures. To send the person to the page of a setting
// instead, call Nav.Setting with its key.
//
// # Settings that a service manages
//
// The server marks a setting that a feature manages with its own RPCs as custom, and names the domain it belongs to, such as
// "speech.stt". The form lists it when a search finds it, shows its value, and offers to open the page that has the domain among its
// shell.Page.Targets. So a page that manages a domain names it there.
//
// # How it behaves
//
// Enter opens the setting under the cursor, also from the search, where the first match is under it. Down goes from the search
// to the list. A switch turns with Space, and it and a
// choice save at once. Text saves with Enter. What the server refuses stays in the field with the server's reason under
// it. What is typed and not saved survives moving to another setting, another tab and another page, and Esc takes it back. A save that
// needs the person's word asks with the server's own text. Changes made elsewhere arrive by themselves and never move the keyboard or
// touch what is typed.
package settingsform

import (
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// ID is the ID of the tab [Part] returns.
const ID = "settings"

// Part returns the Settings tab of the page with an ID, for ui.Parts. v is the visit the page was drawn with.
func Part(page string, v shell.Visit) ui.Part {
	return ui.Part{ID: ID, Label: "Settings", Content: Tab(page, v)}
}

// Tab shows the settings of the sections in the Areas of the page with an ID, and opens the one a visit asks for.
func Tab(page string, v shell.Visit) element.Node { return form(formProps{page: page, visit: v}) }

// Asks provides the question a page asks before a setting gets a value, and nil for a change that needs none. x is the setting as the server
// lists it. value is what it gets: a bool for a switch, a []any for a list, a map[string]any for a table with all its entries, the text as
// typed for a number or a duration, and nil for the default. It only adds questions. A change the server wants confirmed asks with the
// server's words instead, and the person is asked once.
//
//	element.Provide(settingsform.Asks, ask, settingsform.Tab("approvals", v))
var Asks = state.NewContext[func(x *configv1.Setting, value any) *link.Question](nil)

// Everything is [Tab] with a search that also finds the settings of every other page and opens them there.
func Everything(page string, v shell.Visit) element.Node {
	return form(formProps{page: page, visit: v, beyond: true})
}

// Asked reports whether a page was opened for a setting or a settings section, so the page turns to its Settings tab.
func Asked(v shell.Visit) bool {
	plain := func(key string) string { return strings.ReplaceAll(strings.ToLower(key), "_", "-") }
	return v.Argument != "" && plain(v.Target) == plain(v.Argument)
}

// One edits the setting with a key: its description, its editor and what the server says about it.
func One(key string) element.Node { return one(key) }

var one = component.New(func(c *state.Ctx, key string) element.Node {
	list, s, b, _ := useSchema(c, func(x *configv1.Setting) bool { return x.GetKey() == key })
	nav, here := state.Use(c, shell.Current), state.Use(c, ui.Here)
	return ui.Show(list, func(listing) element.Node {
		x := s.kept(key)
		if x == nil {
			return ui.Status(ui.Failed, "The server lists no setting "+key+".")
		}
		d := desk{schema: s, book: b, nav: nav, here: here, settle: func() {}, reload: list.Reload}
		return component.Col(component.Props{Style: ui.Fill}, detail(detailProps{desk: d, item: item{row: row{Setting: x}}, commands: d.commands(x)}))
	})
})
