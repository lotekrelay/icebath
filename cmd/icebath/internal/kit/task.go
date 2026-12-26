package kit

import (
	"cmp"
	"context"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
)

// Scroll draws children in an area that scrolls when they are taller than it, which a report or a long detail fills a view with.
func Scroll(id string, children ...m.Node) m.Node {
	return m.ScrollView(m.ScrollViewProps{ID: id, Focusable: true, AutoFocus: true, Style: Fill()},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).PadTRBL(0, 1, 0, 0)}, children...))
}

// TaskProps describe a task that runs on the server. Its texts are in the window's language already.
type TaskProps struct {
	// Title says what the task does
	Title string
	// Run does the task. It calls tell with each line the server sends, and returns what the task said at its end
	Run func(ctx context.Context, conn core.Conn, tell func(line string)) (string, error)
	// Done hears that the task ended well, before the user closes the dialog
	Done func()
	// Close closes the dialog. Closing it while the task runs stops the task
	Close func()
}

// taskLines is how many lines a task keeps to show.
const taskLines = 400

// Task runs a task that takes a while on the server, such as an install, a backup or a repair, and shows what it tells while it
// runs: each line when it arrives, then how it ended.
var Task = m.Component(func(c *m.Ctx, p TaskProps) m.Node {
	th := m.UseTheme(c)
	w := UseWords(c)
	app := UseApp(c)
	win := m.UseWindowSize(c)
	lines, setLines := m.UseUpdater(c, []string(nil))
	state, setState := m.UseState(c, 0)
	said, setSaid := m.UseState(c, "")
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			conn, err := app.Conn()
			var end string
			if err == nil {
				end, err = p.Run(ctx, conn, func(line string) {
					for _, part := range strings.Split(strings.TrimRight(line, "\n"), "\n") {
						setLines(func(held []string) []string {
							next := append(append(make([]string, 0, len(held)+1), held...), part)
							if len(next) > taskLines {
								next = next[len(next)-taskLines:]
							}
							return next
						})
					}
				})
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setSaid(app.Say(err))
				setState(2)
				return
			}
			setSaid(end)
			setState(1)
			if p.Done != nil {
				p.Done()
			}
		}()
		return cancel
	}, m.OnMount)

	var foot m.Node
	switch state {
	case 0:
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Working")}),
			m.Spacer(),
			m.Button(m.ButtonProps{ID: "task-stop", Label: w.T("Stop"), Variant: m.ButtonFlat, Role: m.RoleDanger, Compact: true, OnClick: p.Close}))
	default:
		ink := th.Success
		if state == 2 {
			ink = th.Error
		}
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Text(cmp.Or(Clean(said), w.As("state", "Done")), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "task-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true, OnClick: p.Close}))
	}
	// A silent task has no rows for lines, and the rows grow as lines arrive.
	var told m.Node
	if len(lines) > 0 {
		told = m.Stream(m.StreamProps{ID: "task-lines", Lines: lines, ANSI: true, SoftWrap: true,
			Style: m.NewStyle().WPct(100).H(max(1, min(len(lines), win.H-14)))})
	}
	wide := DialogWidth(win.W, 100)
	title, heading := Headed(th, p.Title, wide)
	return m.Dialog(m.DialogProps{Open: true, Title: title, Width: wide, OnClose: p.Close, HideClose: true, Footer: foot},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, heading, told))
})
