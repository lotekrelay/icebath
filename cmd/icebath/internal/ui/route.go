package ui

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/views"
	"github.com/lotekrelay/icebath/v2/pkg/browser"
	slashv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1"
)

// place is one view the window shows over the conversation.
type place struct {
	key      string
	view     views.View
	name     string
	argument string
}

// dialog is one dialog the window shows over everything else.
type dialog struct {
	key    string
	render func(close func()) m.Node
}

// route is where in the window the user is: the views stacked over the conversation, the dialogs over those, and the palette.
type route struct {
	// Pages are the views over the conversation, the one on top last
	Pages []place
	// Dialogs are the dialogs over the views, the one on top last
	Dialogs []dialog
	// Palette says the command palette is open, and Query what it opens with
	Palette bool
	Query   string
	// Keys says the list of keys is open
	Keys bool
	// Draft is text to put into the message field, and DraftSeq changes with each one
	Draft    string
	DraftSeq uint64
	// Add is text to put into the message field where the caret is, and AddSeq changes with each one
	Add    string
	AddSeq uint64
	// LastView remembers the most recent non-dialog view target for reopening the hub
	LastView string
	// HubFocus asks the navigation rail filter to take focus once visible
	HubFocus bool
}

// router moves the window between its places.
type router struct {
	app   *core.App
	store *m.Store[route]
	seq   atomic.Uint64
}

// newRouter returns a router that starts at the conversation.
func newRouter(app *core.App) *router {
	return &router{app: app, store: m.NewStore(route{})}
}

// key returns a key that no other place or dialog in the window has.
func (r *router) key(prefix string) string {
	return prefix + strconv.FormatUint(r.seq.Add(1), 10)
}

// open shows the view that owns target, narrowed to argument, and reports whether the client has such a view.
func (r *router) open(target, argument string) bool {
	view, ok := views.Find(target)
	if !ok {
		return false
	}
	name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(target), "/"))
	if view.Dialog {
		r.ask(func(close func()) m.Node {
			return view.Render(views.Open{Name: name, Argument: argument, Close: close, Front: true})
		})
		return true
	}
	opened := place{key: r.key("page"), view: view, name: name, argument: argument}
	r.store.Update(func(at route) route {
		at.Palette, at.Keys = false, false
		at.LastView = view.Target
		if n := len(at.Pages); n > 0 && at.Pages[n-1].view.Target == view.Target {
			at.Pages = append(append([]place(nil), at.Pages[:n-1]...), opened)
			return at
		}
		at.Pages = append(append([]place(nil), at.Pages...), opened)
		return at
	})
	return true
}

// switchView replaces the active view stack with target and reports whether a matching view exists.
func (r *router) switchView(target string) bool {
	view, ok := views.Find(target)
	if !ok {
		return false
	}
	name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(target), "/"))
	if view.Dialog {
		r.ask(func(close func()) m.Node {
			return view.Render(views.Open{Name: name, Argument: "", Close: close, Front: true})
		})
		return true
	}
	opened := place{key: r.key("page"), view: view, name: name}
	r.store.Update(func(at route) route {
		at.Palette, at.Keys = false, false
		at.LastView = view.Target
		if len(at.Pages) == 1 && at.Pages[0].view.Target == view.Target && at.Pages[0].argument == "" {
			return at
		}
		at.Pages = []place{opened}
		return at
	})
	return true
}

// openHub opens the navigation hub on the last visited view, or settings when none was visited.
func (r *router) openHub() {
	target := r.store.Get().LastView
	if target == "" {
		target = "settings"
	}
	if !r.switchView(target) {
		r.switchView("settings")
	}
}

// browse toggles between chat and the navigation hub.
func (r *router) browse() {
	if len(r.store.Get().Pages) > 0 {
		r.home()
		return
	}
	r.openHub()
}

// focusHub signals the navigation rail filter to take focus.
func (r *router) focusHub() {
	r.store.Update(func(at route) route {
		at.HubFocus = true
		return at
	})
}

// clearHubFocus clears a pending navigation rail filter focus request.
func (r *router) clearHubFocus() {
	r.store.Update(func(at route) route {
		at.HubFocus = false
		return at
	})
}

// back closes what is on top: the palette, a dialog, or the view over the conversation.
func (r *router) back() {
	r.store.Update(func(at route) route {
		switch {
		case at.Keys:
			at.Keys = false
		case at.Palette:
			at.Palette = false
		case len(at.Dialogs) > 0:
			at.Dialogs = append([]dialog(nil), at.Dialogs[:len(at.Dialogs)-1]...)
		case len(at.Pages) > 0:
			at.Pages = append([]place(nil), at.Pages[:len(at.Pages)-1]...)
		}
		return at
	})
}

// home closes every view and dialog and shows the conversation.
func (r *router) home() {
	r.store.Update(func(at route) route {
		at.Pages, at.Dialogs, at.Palette, at.Keys, at.HubFocus = nil, nil, false, false, false
		return at
	})
}

// ask shows a dialog over the window.
func (r *router) ask(render func(close func()) m.Node) {
	key := r.key("dialog")
	r.store.Update(func(at route) route {
		at.Palette, at.Keys = false, false
		at.Dialogs = append(append([]dialog(nil), at.Dialogs...), dialog{key: key, render: render})
		return at
	})
}

// dismiss closes the dialog key.
func (r *router) dismiss(key string) {
	r.store.Update(func(at route) route {
		var kept []dialog
		for _, shown := range at.Dialogs {
			if shown.key != key {
				kept = append(kept, shown)
			}
		}
		at.Dialogs = kept
		return at
	})
}

// palette opens the command palette with query typed in.
func (r *router) palette(query string) {
	r.store.Update(func(at route) route {
		at.Palette, at.Query, at.Keys = true, query, false
		return at
	})
}

// compose shows the conversation with text in the message field.
func (r *router) compose(text string) {
	r.store.Update(func(at route) route {
		at.Pages, at.Dialogs, at.Palette, at.Keys = nil, nil, false, false
		at.Draft, at.DraftSeq = text, at.DraftSeq+1
		return at
	})
}

// insert shows the conversation and puts text into the message field where the caret is.
func (r *router) insert(text string) {
	r.store.Update(func(at route) route {
		at.Pages, at.Dialogs, at.Palette, at.Keys = nil, nil, false, false
		at.Add, at.AddSeq = text, at.AddSeq+1
		return at
	})
}

// session shows the session id in the conversation.
func (r *router) session(id string) {
	r.home()
	r.app.Open(id)
}

// command runs one slash command line outside the transcript, does what its answer asks and shows what it said.
func (r *router) command(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if !strings.HasPrefix(line, "/") {
		line = "/" + line
	}
	go func() {
		answer, err := r.app.Run(r.app.Context(), line)
		if err != nil {
			r.app.Fail(line, err)
			return
		}
		r.app.Act(answer.GetUiAction())
		if output := strings.TrimSpace(answer.GetOutput()); output != "" && answer.GetUiAction().GetKind() == slashv1.UiActionKind_UI_ACTION_KIND_UNSPECIFIED {
			r.ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: line, Prose: output, Failed: answer.GetOutcome() != "ran", Close: close})
			})
		}
	}()
}

// act does what a slash command that ran on the server asks the window to show.
func (r *router) act(act core.Act) {
	switch act.Kind {
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW:
		r.open(act.Target, act.Argument)
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_AREA, slashv1.UiActionKind_UI_ACTION_KIND_OPEN_SETTING:
		r.open("settings", act.Target)
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_WIDGET:
		if widget := r.app.FindWidget(act.Extension, act.Target); widget != nil {
			r.app.ShowWidget(widget, act.Argument, widgetCols, widgetRows)
		}
	}
}

// nav returns the way around the window every view gets.
func (r *router) nav() kit.Nav {
	return kit.Nav{
		Open:    r.open,
		Has:     func(target string) bool { _, ok := views.Find(target); return ok },
		Setting: func(key string) { r.open("settings", key) },
		Back:    r.back,
		Home:    r.home,
		Session: r.session,
		Compose: r.compose,
		Command: r.command,
		Palette: r.palette,
		Ask:     r.ask,
		Link: func(address string) {
			go func() {
				if err := browser.Open(context.WithoutCancel(r.app.Context()), address); err != nil {
					r.app.Fail(r.app.Words.Get().T("Open link"), err)
				}
			}()
		},
	}
}
