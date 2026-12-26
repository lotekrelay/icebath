// Package ui draws the terminal client: the conversation, the session list, the command palette and the views around them.
package ui

import (
	"context"
	"errors"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// Run draws the terminal client until the user quits or ctx ends.
func Run(ctx context.Context) error {
	app := core.New(ctx)
	defer app.Close()
	prefs := app.Prefs.Get()
	dark, light := kit.Themes(prefs)
	opts := []m.Option{m.WithAltScreen(), m.WithMouse(m.MouseModeAll), m.WithTitle("icebath")}
	switch prefs.Mode {
	case "dark":
		opts = append(opts, m.WithTheme(dark))
	case "light":
		opts = append(opts, m.WithTheme(light))
	default:
		opts = append(opts, m.WithAutoTheme(dark, light))
	}
	err := m.RunContext(ctx, root(rootProps{app: app, router: newRouter(app)}), opts...)
	if errors.Is(err, m.ErrInterrupted) {
		return nil
	}
	return err
}

// rootProps are the inputs for the window's root.
type rootProps struct {
	app    *core.App
	router *router
}

// root gives the window its theme and puts the window's state within reach of everything under it.
var root = m.Component(func(c *m.Ctx, p rootProps) m.Node {
	terminal := m.UseTheme(c)
	prefs := m.UseStore(c, p.app.Prefs)
	themes := m.UseMemo(c, func() [2]m.Theme {
		dark, light := kit.Themes(prefs)
		return [2]m.Theme{dark, light}
	}, prefs.Accent, prefs.Compact, prefs.Still)
	theme := themes[0]
	if prefs.Mode == "light" || (prefs.Mode != "dark" && terminal.Mode == m.ModeLight) {
		theme = themes[1]
	}
	nav := m.UseMemo(c, p.router.nav, p.router)
	w := m.UseStore(c, p.app.Words)
	words := m.UseMemo(c, func() m.Words { return libraryWords(w) }, w)
	// A notice takes the corner of a wide window and no more than half of a narrow one.
	win := m.UseWindowSize(c)
	notice := min(noticeWidth, max(noticeNarrow, win.W/2-2))
	return m.ThemeContext.Provider(theme,
		m.WordsContext.Provider(words,
			kit.Provide(p.app, nav,
				// A notice sits under the header row, so it never covers a view's tabs.
				m.ToastProvider(m.ToastProviderProps{Position: m.ToastTopRight, Width: notice, Variant: m.ToastSurface, Margin: m.Edges{Top: 2}},
					shell(shellProps{app: p.app, router: p.router}),
				),
			),
		),
	)
})

// The width of a notice in cells: in a wide window, and the least it shrinks to in a narrow one.
const (
	noticeWidth  = 46
	noticeNarrow = 28
)

// libraryWords returns the words the drawing library writes on its own, in the window's language, so a notice, a list filter, a file
// picker and a search say what they say in the language of everything around them.
func libraryWords(w *lang.Language) m.Words {
	return m.Words{
		Filter:          w.T("Filter"),
		FilterHint:      w.T("Type to filter"),
		Search:          w.T("Search"),
		Searching:       w.T("searching"),
		Select:          w.T("Choose"),
		NoMatches:       w.T("No matches"),
		Loading:         w.T("Loading"),
		Yes:             w.T("Yes"),
		No:              w.T("No"),
		TypeCommand:     w.T("Type a command"),
		NoCommands:      w.T("No matching commands"),
		General:         w.T("General"),
		NoFiles:         w.T("No matching files"),
		EmptyFolder:     w.T("This folder is empty"),
		NoChanges:       w.T("No changes"),
		Image:           w.T("image"),
		Gap:             w.T("Gap"),
		Notice:          w.T("Notice"),
		Success:         w.As("state", "Done"),
		Warning:         w.T("Warning"),
		Error:           w.T("Error"),
		Details:         w.T("Details"),
		ShowLess:        w.T("Show less"),
		Copy:            w.T("Copy"),
		Copied:          w.T("Copied"),
		Notifications:   w.T("Notices"),
		NoNotifications: w.T("No notices"),
		All:             w.T("All"),
		Issues:          w.T("Problems"),
		CloseHint:       w.T("Press Esc to close"),
		ClearAll:        w.T("Clear all"),
		ClickToView:     w.T("Click to view"),
		Matches:         func(n int) string { return w.N(n, "%d match", "%d matches", n) },
		Selected:        func(n int) string { return w.N(n, "%d chosen", "%d chosen", n) },
		AtLeast:         func(chosen, least int) string { return w.T("%d of at least %d", chosen, least) },
		UseTyped:        func(typed string) string { return w.T("Use \"%s\"", typed) },
		MoreLines:       func(n int) string { return w.N(n, "+%d more line", "+%d more lines", n) },
		MoreNotifications: func(n int) string {
			return w.N(n, "+%d more notice", "+%d more notices", n)
		},
		Hunk: func(added, deleted, lines int) string {
			return w.N(lines, "+%d -%d, %d line", "+%d -%d, %d lines", added, deleted, lines)
		},
	}
}
