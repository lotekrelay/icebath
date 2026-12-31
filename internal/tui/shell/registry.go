// Package shell is the root window: the rail, the header trail, the history, the palette, help, notices, questions and the requests that
// wait for the person. It knows no page itself. Each place hands it a [Place], and [New] puts them into one [Registry].
//
// # What a place registers
//
// A [Place] is a row of the rail with a letter and its pages, the first one first. A [Page] names itself, draws itself and says what it
// answers for:
//
//   - Targets are the server's names for what the page shows: the target of an OPEN_VIEW action, which is the name of the slash command
//     that owns the data ("logs", "doctor"), and any other command that leads here. "_" and "-" count as the same.
//   - Areas are the keys of the settings sections the page edits, for OPEN_AREA and OPEN_SETTING actions and for the settings the palette
//     finds. A section covers the sections under it. The page with the area "*" takes every section no other page claims.
//   - Console is set on the one page that takes a message or a slash command, the conversation. Widgets is set on the one page that shows
//     an extension's widgets.
//   - View draws the page. It gets a [Visit] with what the page was opened for.
//   - Count is a hook for the live number on the page's row of the rail.
//
// A target, a page ID and an area belong to one page each, and New refuses a second claim. Nothing falls back to a default page: an
// action that no page claims returns false, and its caller shows the text the server answered with.
//
// When an action needs a sign-in or a model first, the window shows the [Sheet] a place brought for that need in Place.Sheets.
//
// # Going somewhere
//
// A component moves the window with the [Nav] in [Current]:
//
//	nav := state.Use(c, shell.Current)
//	nav.Open("logs", "errors")        // a server target with its argument
//	nav.Act(response.GetUiAction())   // what a slash command asked for
//	nav.Chat(profile, session)        // a conversation
//	nav.Say("/usage")                 // a command line, answered in the conversation
//	nav.Behind()                      // the title of what Esc goes back to, empty for nothing
//	nav.InBrowser("skills", "")       // the same page in the browser, or what shows now for an empty page
//
// Pages stay mounted when the person leaves them, so drafts, scroll and selection are there when they come back. A page reads what it was
// opened for with [UseVisit], which also runs when an open page is opened again with something else.
//
// # Commands and keys
//
// A page registers its commands with ui.UseCommands or gets that from ui.Browse, and they work while the page shows and nothing stands over
// it. Commands of a place that work on every page go in Place.Commands, and what has to work over a dialog and a question too goes in
// Place.Urgent, which Safety uses for the emergency stop on Alt+. and nothing else should need. Single letters are safe for a page's own commands, except j, k and /,
// which lists use. The window's own keys are Esc, Ctrl+O, Ctrl+K, Ctrl+Q, Ctrl+C, Alt+R, Alt+N, Alt+P, Alt+T, Alt+K and ?. The conversation registers
// Alt+C for a new chat and Alt+V for voice. A page that has a draft or a reply to stop says so with [UseInterrupt].
// A page that shows one thing of many, such as a conversation, puts its title in the header with [UseTitle].
// One with a conversation, a draft or a filter hands it to the browser with [UseCarry].
package shell

import (
	"fmt"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// Place is one of the window's places, a row of the rail.
type Place struct {
	ID       string                                          // Names the place, such as "system".
	Title    string                                          // What the rail and the header call it.
	Letter   string                                          // The key that opens it in the rail.
	Pages    []Page                                          // Its pages. Opening the place opens the first one.
	Commands func(c *state.Ctx, nav Nav) []component.Command // A hook for commands that work from every page. Nil adds none.
	// Urgent is a hook for what has to be at hand over everything, a dialog and a question too, such as an emergency stop: nobody closes a
	// question first to stop an agent. The window registers the commands as its own and draws what the hook returns over everything.
	// Nil adds nothing.
	Urgent func(c *state.Ctx, nav Nav) ([]component.Command, element.Node)
	Sheets map[link.Need]Sheet // What the window shows when an action needs something of the person first.
}

// Sheet draws what the person fills in before an action can work, inside a dialog of the window. It calls done(true) once that is
// settled, which runs the action again, and done(false) to give up.
type Sheet func(wanted link.Wanted, done func(settled bool)) element.Node

// Page is one page of a place.
type Page struct {
	ID      string   // Names the page across every place, such as "health".
	Title   string   // What the rail, the header and the palette call it.
	Aliases []string // Other words the palette finds it by.
	Targets []string // The server targets and slash commands it answers for. Its ID is one of them.
	Areas   []string // The settings sections it edits, or "*" for those no page claims.
	Wide    bool     // The rail stays closed beside it, as beside the conversation.
	Console bool     // It takes messages and command lines ([Visit.Line], [Visit.Session]).
	Widgets bool     // It shows widgets. [Visit.Argument] is "extension/key" and what the widget opens with, after a space.

	View  func(v Visit) element.Node // Draws the page: a component that takes the visit as its props.
	Count func(c *state.Ctx) Count   // A hook for the number on its row of the rail. Nil shows none.
}

// Count is a number on a row of the rail. Zero shows nothing.
type Count struct {
	N      int
	Urgent bool // Something needs the person.
}

// Visit says what a page was opened for.
type Visit struct {
	Target   string // The server target the page was opened by, such as "monitoring" for a page that answers for more than one.
	Argument string // What the action or the caller asked to see, such as "errors", "@work" or a setting's key.
	Line     string // A slash command or a message to send, for the page with Console set. One that ends in a space waits for the rest.
	Profile  string // The profile of Session, empty for the window's.
	Session  string // The session to show, for the page with Console set.
	Seq      int    // Counts openings. It is 0 for a page that was only gone to.
}

// Registry holds every page and what it answers for.
type Registry struct {
	places  []Place
	pages   []*Page
	of      map[string]*Place // By page ID.
	targets map[string]*Page
	areas   map[string]*Page
	sheets  map[link.Need]Sheet
	console *Page
	widgets *Page
}

// New returns the registry of places, in the order of the rail. It fails when two pages claim the same name.
func New(places ...Place) (*Registry, error) {
	r := &Registry{places: places, of: map[string]*Place{}, targets: map[string]*Page{}, areas: map[string]*Page{},
		sheets: map[link.Need]Sheet{}}
	letters := map[string]string{}
	claim := func(names map[string]*Page, kind, name string, page *Page) error {
		if other := names[name]; other != nil && other != page {
			return fmt.Errorf("The %s %q belongs to the page %s already, so %s cannot claim it.", kind, name, other.ID, page.ID)
		}
		names[name] = page
		return nil
	}
	for i := range places {
		place := &places[i]
		if len(place.Pages) == 0 {
			return nil, fmt.Errorf("The place %s has no page.", place.ID)
		}
		if other, taken := letters[place.Letter]; taken {
			return nil, fmt.Errorf("The places %s and %s have the same letter.", other, place.ID)
		}
		letters[place.Letter] = place.ID
		for need, sheet := range place.Sheets {
			if r.sheets[need] != nil {
				return nil, fmt.Errorf("The place %s brings a sheet another place brought already.", place.ID)
			}
			r.sheets[need] = sheet
		}
		for j := range place.Pages {
			page := &place.Pages[j]
			if page.View == nil || page.ID == "" || page.Title == "" {
				return nil, fmt.Errorf("A page of the place %s lacks its ID, its title or its view.", place.ID)
			}
			if r.of[page.ID] != nil {
				return nil, fmt.Errorf("Two pages have the ID %s.", page.ID)
			}
			r.of[page.ID], r.pages = place, append(r.pages, page)
			for _, target := range append([]string{page.ID}, page.Targets...) {
				if err := claim(r.targets, "target", plain(target), page); err != nil {
					return nil, err
				}
			}
			for _, area := range page.Areas {
				if err := claim(r.areas, "settings section", area, page); err != nil {
					return nil, err
				}
			}
			if page.Console {
				if r.console != nil {
					return nil, fmt.Errorf("The pages %s and %s both take messages.", r.console.ID, page.ID)
				}
				r.console = page
			}
			if page.Widgets {
				if r.widgets != nil {
					return nil, fmt.Errorf("The pages %s and %s both show widgets.", r.widgets.ID, page.ID)
				}
				r.widgets = page
			}
		}
	}
	if len(r.pages) == 0 {
		return nil, fmt.Errorf("The window has no page.")
	}
	return r, nil
}

// plain returns a server target in the one form the registry keeps.
func plain(target string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(target, "/")), "_", "-")
}

// Places returns the places in the order of the rail.
func (r *Registry) Places() []Place { return r.places }

// Target returns the page that answers for a server target, and false when none does.
func (r *Registry) Target(target string) (*Page, bool) {
	page, ok := r.targets[plain(target)]
	return page, ok
}

// Area returns the page that edits the settings section or the setting key: the page that claims the longest section above it, then the
// page that takes every other section. It returns false when there is none.
func (r *Registry) Area(key string) (*Page, bool) {
	for section := key; section != ""; {
		if page := r.areas[section]; page != nil {
			return page, true
		}
		cut := strings.LastIndexByte(section, '.')
		if cut < 0 {
			break
		}
		section = section[:cut]
	}
	page := r.areas["*"]
	return page, page != nil
}

// resolve returns the page an action of the server opens, with what it is opened for, and false when no page answers for it.
func (r *Registry) resolve(action *slashv1.UiAction) (*Page, string, bool) {
	var page *Page
	ok, argument := false, action.GetArgument()
	switch action.GetKind() {
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW:
		page, ok = r.Target(action.GetTarget())
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_AREA, slashv1.UiActionKind_UI_ACTION_KIND_OPEN_SETTING:
		page, ok = r.Area(action.GetTarget())
		argument = action.GetTarget()
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_WIDGET:
		page, ok = r.widgets, r.widgets != nil
		argument = strings.TrimSpace(action.GetExtension() + "/" + action.GetTarget() + " " + action.GetArgument())
	}
	return page, argument, ok
}
