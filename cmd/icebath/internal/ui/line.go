package ui

import (
	"fmt"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// lineRows is how many output rows the transcript shows for a shell command: the last ones, where a command says how it went.
const lineRows = 16

// lineRow draws one shell command the user ran beside the conversation, and the end of what it wrote.
func lineRow(th m.Theme, w *lang.Language, line core.Line, open bool) m.Node {
	state, ink := "", th.FGSecondary
	switch {
	case line.Running:
	case line.Problem != "":
		state, ink = kit.OneLine(line.Problem), th.Error
	case line.Stopped:
		state = w.T("stopped")
	case line.Code != 0:
		state, ink = w.T("exit %d", line.Code), th.Error
	}
	head := []m.Node{
		m.Text("!", m.NewStyle().W(1).Fixed().FGColor(th.Warning).Bold()),
		m.Text(kit.OneLine(line.Command), kit.Line().FGColor(th.FGHighlight).Flex(1).MinW(0)),
	}
	if line.Running {
		head = append(head, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	}
	if state != "" {
		head = append(head, m.Text(state, kit.Line().FGColor(ink).Shrink(1).MinW(0)))
	}
	rows := []m.Node{m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().PadXY(1, 0).GapAll(1)}, head...)}
	if text := strings.TrimRight(line.Output, "\n"); open && strings.TrimSpace(text) != "" {
		rows = append(rows, m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusMD,
			Style: m.NewStyle().WPct(100).PadXY(2, 0).Col()}, ending(th, w, text, lineRows, line.Cut)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// ending draws the last rows a command wrote, in the command's own colors, and says how many lines came before them.
func ending(th m.Theme, w *lang.Language, text string, shown int, cut bool) m.Node {
	lines := strings.Split(text, "\n")
	before := 0
	if len(lines) > shown {
		before = len(lines) - shown
		lines = lines[before:]
	}
	rows := make([]m.Node, 0, len(lines)+1)
	switch {
	case before > 0:
		rows = append(rows, m.Text(w.N(before, "%d earlier line", "%d earlier lines", before), kit.Line().FGColor(kit.Faint(th))))
	case cut:
		rows = append(rows, m.Text(w.T("earlier output truncated"), kit.Line().FGColor(kit.Faint(th))))
	}
	for n, line := range lines {
		spans := m.ParseANSI(m.ExpandTabs(line, 4))
		if len(spans) == 0 {
			spans = []m.Span{m.S(" ")}
		}
		rows = append(rows, m.RichText(m.Props{Key: fmt.Sprint(before + n), Style: m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapChar)}, spans...))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}
