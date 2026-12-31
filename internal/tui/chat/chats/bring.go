package chats

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type bringProps struct {
	leave  func()
	change func()
}

// progress is how far an import came.
type progress struct {
	sent  int64
	size  int64
	lines []string
}

// bring sends an export on this computer to the server, which imports the conversations it does not have.
var bring = component.New(func(c *state.Ctx, p bringProps) element.Node {
	l, words := state.Use(c, link.Current), link.Words(c)
	browse, setBrowse := state.UseState(c, false)
	load := link.Task(c, link.Job[string, progress]{Name: "Import the export", Inline: true,
		Done: func(_ string, out link.Outcome) {
			l.Tell(link.Notice{Tone: out.Tone, Title: "Imported the export", Body: out.Text()})
			p.change()
			p.leave()
		},
		Run: func(ctx context.Context, w *icebath.Client, path string, tell func(progress)) (link.Outcome, error) {
			file, err := os.Open(untilde(path))
			if err != nil {
				return link.Outcome{Tone: link.Broke, Said: "This file cannot be read: " + err.Error() + ".", Field: "path"}, nil
			}
			defer file.Close()
			var now progress
			if about, err := file.Stat(); err == nil {
				if about.IsDir() {
					return link.Outcome{Tone: link.Broke, Said: "This is a folder. Choose a file that ends in .jsonl.", Field: "path"}, nil
				}
				now.size = about.Size()
			}
			tell(now)
			sent, err := w.UploadSessions(ctx, file, func(t icebath.Transfer) { now.sent = t.Bytes; tell(now) })
			if err != nil {
				return link.Outcome{}, err
			}
			// The upload can take a while, and the window can be in another profile by then.
			end, err := w.RestoreSessions(ctx, &sessionsv1.RestoreRequest{Upload: sent.ID, Profile: link.In(ctx, "")}, func(m *sessionsv1.RestoreResponse) {
				if line := strings.TrimSpace(m.GetLine()); line != "" {
					now.lines = append(slices.Clip(now.lines), line)
					tell(now)
				}
			})
			if err != nil {
				return link.Outcome{}, err
			}
			out := link.Judge(!end.GetFailed(), strings.Join(now.lines, "\n"), "")
			if out.OK() && end.GetTone() != sessionsv1.Tone_TONE_UNSPECIFIED {
				out.Tone = toned(end.GetTone())
			}
			return out, nil
		}})
	return component.Form(component.FormProps[string]{Action: load.Submit, Render: func(path state.Binding[string]) element.Node {
		return bringForm(bringForms{path: path, browse: state.Bind(browse, setBrowse), leave: p.leave, stop: load.Cancel, now: load.State(), size: words.Size})
	}})
})

type bringForms struct {
	path   state.Binding[string]
	browse state.Binding[bool]
	now    progress
	size   func(float64) string
	stop   func()
	leave  func()
}

var bringForm = component.New(func(c *state.Ctx, p bringForms) element.Node {
	form := state.Use(c, component.FormStatus)
	var files, tells element.Node
	if p.browse.Get() {
		pick := component.FilePickerProps{Label: "Exports", Extensions: []string{".jsonl"}, ShowSize: true, Height: 10, Value: state.Bind(p.path.Get(), func(path string) {
			p.path.Set(path)
			p.browse.Set(false)
		})}
		if home, err := os.UserHomeDir(); err == nil {
			pick.Dir = state.Default(home)
		}
		files = component.FilePicker(pick)
	}
	if form.Pending {
		tells = component.Col(component.Props{},
			component.Progress(component.ProgressProps{Label: "Sent", Value: float64(p.now.sent), Max: float64(max(p.now.size, 1)), ShowPercent: true}),
			element.Each(p.now.lines, func(line string) string { return line }, func(_ int, line string) element.Node { return ui.Quiet(line, ui.Prose) }))
	}
	label := "Look for it"
	if p.browse.Get() {
		label = "Close the folder"
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		component.Input(component.InputProps{Label: "File", AutoFocus: true, Required: true, Value: p.path, Placeholder: "~/icebath_sessions.jsonl",
			Hint: "An export in JSON lines on this computer. Conversations that are here already are left as they are."}),
		component.Row(component.Props{}, ui.Button(ui.Can(label, "", func() { p.browse.Set(!p.browse.Get()) }), false)),
		files, tells, buttons("Import", form.Pending, "", p.stop, p.leave))
})

// untilde returns the path a person wrote with their home folder in place of ~.
func untilde(path string) string {
	path = strings.TrimSpace(path)
	if rest, short := strings.CutPrefix(path, "~"); short && (rest == "" || os.IsPathSeparator(rest[0])) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}
