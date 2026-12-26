package views

import (
	"cmp"
	"context"
	"strings"
	"time"
	"unicode"

	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// programsInk says how one line a task told is drawn.
type programsInk uint8

// Inks for the lines a task tells.
const (
	// programsPlain is a plain line
	programsPlain programsInk = iota
	// programsHead heads a step in the task
	programsHead
	// programsGood says a step worked
	programsGood
	// programsWarn says something went wrong that did not stop the task
	programsWarn
	// programsBad says something failed
	programsBad
	// programsQuiet is a detail a reader may pass over, such as a path or the end of a log
	programsQuiet
)

// programsTold is how a task that runs on the server tells what happens while it runs.
type programsTold struct {
	// Line adds lines of text, each drawn in ink
	Line func(text string, ink programsInk)
	// Progress updates the task progress line: text describes the step and share is the fraction done from 0 to 1, or negative when
	// unknown. An empty text clears it.
	Progress func(text string, share float64)
	// Offer gives the user one more thing to do once the task ended, such as sending it again with their consent
	Offer func(action kit.Action)
}

// programsTaskProps are the inputs for drawing a task with progress. Their texts are in the window's language already.
type programsTaskProps struct {
	// Title says what the task does
	Title string
	// Run does the task, tells what happens through told, and returns what the task said at its end
	Run func(ctx context.Context, conn core.Conn, told programsTold) (string, error)
	// Ended runs after the task finishes, however it ended, so the view can reload changed data
	Ended func()
	// Close closes the dialog. Closing it while the task runs stops the task
	Close func()
}

// programsLines is how many lines a task keeps to show.
const programsLines = 400

// programsLine is one line a task told.
type programsLine struct {
	// text is the line, cleaned for the terminal
	text string
	// ink is how it is drawn
	ink programsInk
}

// programsProgress is the progress a task shows below its lines.
type programsProgress struct {
	// text says the progress in words, empty when there is none
	text string
	// share is the part done from 0 to 1, below 0 when unknown
	share float64
}

// programsTask runs a task that takes a while on the server, such as an install, a backup or a restore, and shows what it tells while it
// runs: each new line in the color for its meaning, the progress that replaces the progress before it, then how it ended and what the
// user can do next.
var programsTask = m.Component(func(c *m.Ctx, p programsTaskProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	lines, setLines := m.UseUpdater(c, []programsLine(nil))
	progress, setProgress := m.UseState(c, programsProgress{share: -1})
	offer, setOffer := m.UseState(c, (*kit.Action)(nil))
	state, setState := m.UseState(c, 0)
	said, setSaid := m.UseState(c, "")
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			conn, err := app.Conn()
			var end string
			if err == nil {
				end, err = p.Run(ctx, conn, programsTold{
					Line: func(text string, ink programsInk) {
						for _, part := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
							shown := programsLine{text: kit.Clean(part), ink: ink}
							setLines(func(held []programsLine) []programsLine {
								next := append(append(make([]programsLine, 0, len(held)+1), held...), shown)
								if len(next) > programsLines {
									next = next[len(next)-programsLines:]
								}
								return next
							})
						}
					},
					Progress: func(text string, share float64) {
						setProgress(programsProgress{text: kit.OneLine(text), share: share})
					},
					Offer: func(action kit.Action) { setOffer(&action) },
				})
			}
			if p.Ended != nil {
				defer p.Ended()
			}
			if ctx.Err() != nil {
				return
			}
			setProgress(programsProgress{share: -1})
			if err != nil {
				setSaid(app.Say(err))
				setState(2)
				return
			}
			setSaid(end)
			setState(1)
		}()
		return cancel
	}, m.OnMount)

	texts := make([]string, len(lines))
	for n, line := range lines {
		texts[n] = line.text
	}
	body := []m.Node{m.Stream(m.StreamProps{ID: "task-lines", Lines: texts, SoftWrap: true,
		Highlights: func(n int, text string) []m.StyleRange {
			if n < 0 || n >= len(lines) || lines[n].ink == programsPlain {
				return nil
			}
			return []m.StyleRange{{Start: 0, End: len(text), Style: programsInkStyle(th, lines[n].ink)}}
		},
		Style: m.NewStyle().WPct(100).H(max(4, min(len(lines)+1, win.H-16)))})}
	if progress.text != "" {
		body = append(body, m.Text(progress.text, kit.Line().FGColor(th.FGSecondary)))
		if progress.share >= 0 {
			body = append(body, m.Progress(m.ProgressProps{Value: min(1, progress.share), Role: m.RolePrimary, Style: m.NewStyle().WPct(100)}))
		}
	}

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
		row := []m.Node{m.Text(cmp.Or(said, w.As("state", "Done")), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord).Flex(1).MinW(0))}
		if offer != nil {
			next := *offer
			role := m.RolePrimary
			if next.Danger {
				role = m.RoleDanger
			}
			row = append(row, m.Button(m.ButtonProps{ID: "task-next", Label: next.Title, Variant: m.ButtonSolid, Role: role, Compact: true,
				AutoFocus: true, OnClick: func() {
					p.Close()
					next.Run()
				}}))
		}
		row = append(row, m.Button(m.ButtonProps{ID: "task-close", Label: w.T("Close"), Variant: m.ButtonFlat, Compact: true,
			AutoFocus: offer == nil, OnClick: p.Close}))
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, row...)
	}
	return m.Dialog(m.DialogProps{Open: true, Title: p.Title, Width: kit.DialogWidth(win.W, 100), OnClose: p.Close, HideClose: true, Footer: foot},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, body...))
})

// programsInkStyle returns the style for drawing a line in ink.
func programsInkStyle(th m.Theme, ink programsInk) m.Style {
	switch ink {
	case programsHead:
		return m.NewStyle().FGColor(th.FGHighlight).Bold()
	case programsGood:
		return m.NewStyle().FGColor(th.Success)
	case programsWarn:
		return m.NewStyle().FGColor(th.Warning)
	case programsBad:
		return m.NewStyle().FGColor(th.Error)
	case programsQuiet:
		return m.NewStyle().FGColor(th.FGSecondary)
	}
	return m.NewStyle().FGColor(th.FG)
}

// programsWords splits the argument a view was opened with into the profile an "@profile" prefix names and the words after it, where
// quotes keep a word with spaces together.
func programsWords(argument string) (string, []string) {
	argument = strings.TrimSpace(argument)
	profile := ""
	if rest, ok := strings.CutPrefix(argument, "@"); ok {
		profile, argument, _ = strings.Cut(rest, " ")
		argument = strings.TrimSpace(argument)
	}
	var words []string
	var word strings.Builder
	quote, has := rune(0), false
	for _, r := range argument {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote, has = r, true
		case quote == 0 && unicode.IsSpace(r):
			if has {
				words = append(words, word.String())
				word.Reset()
				has = false
			}
		default:
			word.WriteRune(r)
			has = true
		}
	}
	if has {
		words = append(words, word.String())
	}
	return profile, words
}

// programsAt converts a server timestamp to local time, returning the zero time when missing or invalid.
func programsAt(at *timestamppb.Timestamp) time.Time {
	if at == nil || !at.IsValid() {
		return time.Time{}
	}
	return kit.At(at)
}

// programsWhen returns a moment as the day and the time of day it falls on, and nothing when the moment is zero.
func programsWhen(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return kit.Day(w, at) + " " + w.Clock(at.Local())
}

// programsSize returns a number of bytes in the window's language, and nothing when bytes is zero or less.
func programsSize(w *lang.Language, bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	return w.Size(float64(bytes))
}

// programsCount returns a count in the window's language, and nothing when count is zero or less.
func programsCount(w *lang.Language, count int64) string {
	if count <= 0 {
		return ""
	}
	return w.Number(count)
}

// programsYes returns yes or no in the window's language.
func programsYes(w *lang.Language, yes bool) string {
	if yes {
		return w.T("Yes")
	}
	return w.T("No")
}
