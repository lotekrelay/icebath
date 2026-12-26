package ui

import (
	"path/filepath"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	setupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/setup/v1"
)

// recentShown is how many earlier sessions a new conversation offers to resume.
const recentShown = 5

// welcomeProps are the inputs for drawing the start of a new conversation.
type welcomeProps struct {
	app    *core.App
	router *router
}

// welcome draws the start of a new conversation: what setup still needs, and this folder's sessions to resume.
var welcome = m.Component(func(c *m.Ctx, p welcomeProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	sessions := m.UseStore(c, p.app.Sessions)
	ready := m.UseStore(c, p.app.Ready)
	setup := m.UseStore(c, p.app.Setup)

	rows := []m.Node{
		m.Text("icebath", m.NewStyle().Bold().FGColor(th.Primary)),
	}
	switch {
	case setup.GetDue() && setup.GetAttention() != setupv1.Attention_ATTENTION_UNSPECIFIED:
		rows = append(rows, m.Text(w.T("Let's get you set up."), m.NewStyle().FGColor(th.FG)),
			m.Row(m.Props{Style: m.NewStyle().GapAll(1)},
				m.Button(m.ButtonProps{ID: "welcome-setup", Label: w.T("Start setup"), Variant: m.ButtonSolid, Compact: true,
					OnClick: func() { p.router.open("setup", "") }})))
	case ready != nil && !ready.GetReady():
		rows = append(rows, m.Text(kit.Clean(said(ready.GetUnready(), w.T("No model configured yet."))), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
			m.Row(m.Props{Style: m.NewStyle().GapAll(1)},
				m.Button(m.ButtonProps{ID: "welcome-model", Label: w.T("Connect a model"), Variant: m.ButtonSolid, Compact: true,
					OnClick: func() { p.router.open("providers", ready.GetUnreadyProvider()) }})))
	default:
		rows = append(rows, m.Text(w.T("What are we working on?"), m.NewStyle().FGColor(th.FG)))
	}

	recent, local := recentIn(sessions.Rows, p.app.Folder)
	if len(recent) > 0 {
		heading := w.T("Recent sessions")
		if local {
			heading = w.T("Recent here")
		}
		list := []m.Node{m.Text(heading, kit.Line().FGColor(th.FGSecondary).MarginTRBL(1, 0, 0, 0))}
		for _, session := range recent {
			id := session.GetId()
			title := kit.OneLine(said(session.GetTitle(), session.GetPreview(), w.T("Untitled")))
			list = append(list, m.Row(m.Props{Key: id, Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2).CursorShape(m.MouseShapePointer),
				OnClick: func(*m.MouseEvent) { p.router.session(id) }},
				m.Text(title, kit.Line().FGColor(th.FG).Flex(1).MinW(0)),
				m.Text(kit.Since(w, kit.At(session.GetUpdated())), kit.Line().FGColor(th.FGSecondary)),
			))
		}
		rows = append(rows, m.Col(m.Props{Style: m.NewStyle().WPct(100)}, list...))
	}
	return m.Col(m.Props{Style: kit.Fill().Justify(m.JustifyCenter).Align(m.AlignCenter)},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).MaxW(64).GapAll(1)}, rows...))
})

// sameOrNested reports whether a and b refer to the same folder or one is inside the other.
func sameOrNested(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	within := func(base, target string) bool {
		rel, err := filepath.Rel(base, target)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return within(a, b) || within(b, a)
}

// recentIn returns the newest sessions in folder (with local true), or the profile's newest sessions (with local false).
func recentIn(rows []*sessionsv1.Session, folder string) ([]*sessionsv1.Session, bool) {
	var here, all []*sessionsv1.Session
	for _, session := range rows {
		if session.GetArchived() || session.GetDepth() > 0 {
			continue
		}
		if len(all) < recentShown {
			all = append(all, session)
		}
		at := said(session.GetWorkspace(), session.GetGitRoot(), session.GetDirectory())
		if sameOrNested(folder, at) && len(here) < recentShown {
			here = append(here, session)
		}
	}
	if len(here) > 0 {
		return here, true
	}
	return all, false
}
