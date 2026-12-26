package ui

import (
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
)

// keysProps are the inputs to the keyboard shortcut reference dialog.
type keysProps struct {
	close func()
}

// keysDialog lists every keyboard shortcut grouped by where it applies.
var keysDialog = m.Component(func(c *m.Ctx, p keysProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	group := func(title string, keys ...[2]string) m.Node {
		rows := []m.Node{m.Text(title, kit.Line().FGColor(th.Primary).Bold())}
		for _, key := range keys {
			rows = append(rows, m.Row(m.Props{Key: key[0], Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)},
				m.Text(key[0], kit.Line().W(16).FGColor(th.FG)),
				m.Text(key[1], kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			))
		}
		return m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(30)}, rows...)
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.As("keyboard", "Keys"), Width: kit.DialogWidth(win.W, 104), OnClose: p.close},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).GapXY(4, 1).WrapItems()},
			group(w.T("Everywhere"),
				[2]string{"ctrl+k", w.T("Search commands, views, sessions, or settings")},
				[2]string{"f2", w.T("Browse views and settings")},
				[2]string{"ctrl+n", w.T("Start a new conversation")},
				[2]string{"ctrl+r", w.T("Resume an earlier session")},
				[2]string{"ctrl+b", w.T("Show or hide the sidebar")},
				[2]string{"ctrl+o", w.T("Show or hide session details")},
				[2]string{"ctrl+g", w.T("Return to chat from anywhere")},
				[2]string{"ctrl+t", w.T("Toggle voice mode")},
				[2]string{"esc", w.T("Close overlay or go back")},
				[2]string{"ctrl+c", w.T("Clear, stop, then quit")},
			),
			group(w.T("Composer"),
				[2]string{"enter", w.T("Send")},
				[2]string{"shift+enter", w.T("Insert a new line")},
				[2]string{"/", w.T("Complete a slash command")},
				[2]string{"@", w.T("Mention a file or another reference")},
				[2]string{"!", w.T("Run a local shell command")},
				[2]string{"ctrl+v", w.T("Attach image from clipboard")},
				[2]string{"up", w.T("Recall previous message")},
				[2]string{"esc", w.T("Stop current reply")},
				[2]string{"tab", w.T("Move to the transcript")},
			),
			group(w.T("Transcript"),
				[2]string{"up  down", w.T("Move between messages")},
				[2]string{"enter", w.T("Expand or collapse selected item")},
				[2]string{"c", w.T("Copy selected item")},
				[2]string{"e", w.T("Edit selected message")},
				[2]string{"b", w.T("Branch new session from message")},
				[2]string{"pgup  pgdn", w.T("Scroll")},
				[2]string{"g  G", w.T("Jump to oldest or newest message")},
				[2]string{"tab", w.T("Return to composer")},
			),
			group(w.T("Views"),
				[2]string{"up  down", w.T("Move selection")},
				[2]string{"/", w.T("Filter list")},
				[2]string{"[  ]", w.T("Switch tabs")},
				[2]string{"enter", w.T("Open or run primary action")},
				[2]string{"esc", w.As("navigation", "Go back")},
			),
			group(w.T("Prompts"),
				[2]string{"y", w.T("Allow once")},
				[2]string{"s", w.T("Allow for this session")},
				[2]string{"a", w.T("Always allow")},
				[2]string{"n", w.T("Deny")},
				[2]string{"r", w.T("Deny with a reason")},
			),
		))
})
