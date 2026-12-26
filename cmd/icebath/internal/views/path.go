package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	shellpathv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/shellpath/v1/shellpathv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// pathView shows how shells on the server host find icebath and the profile launchers.
func pathView() View {
	return View{
		Target: "path", Title: "Shell path", About: "See how shells on the server host find icebath, and set it up",
		Group: GroupSystem, Words: "PATH shell launcher bin terminal command line alias",
		Render: func(open Open) m.Node { return pathPage(open) },
	}
}

// pathRow is a row in the shell path view: a report finding, or a note about this host when item is nil.
type pathRow struct {
	// item is the finding
	item *shellpathv1.Item
	// key, title and text are the note, and tone the mark it gets
	key, title, text string
	tone             core.Tone
}

// pathPage lists the shell path report's findings by section, each with its meaning and its fix, and sets the path up.
var pathPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	report := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*shellpathv1.ReportResponse, error) {
		return shellpathv1connect.NewShellPathServiceClient(conn).Report(ctx, &shellpathv1.ReportRequest{})
	}, nil)
	asked := m.UseRef(c, false)

	rep := report.Value
	// A settling install comes first, since the findings may change once it settles, and the advice for open shells comes last.
	var rows []pathRow
	if settling := strings.TrimSpace(rep.GetSettling()); settling != "" {
		rows = append(rows, pathRow{key: ":settling", title: w.T("Settling after the install"), text: settling, tone: core.ToneWarn})
	}
	fixes := 0
	for _, item := range rep.GetItems() {
		rows = append(rows, pathRow{item: item})
		if state := item.GetState(); state == "warn" || state == "bad" {
			fixes++
		}
	}
	if running := strings.TrimSpace(rep.GetRunning()); running != "" {
		title := w.T("Shells already open")
		if !rep.GetHere() {
			title = w.T("Shells already open on the server host")
		}
		rows = append(rows, pathRow{key: ":running", title: title, text: running, tone: core.ToneInfo})
	}
	files := pathFiles(rep.GetItems())

	// show tells what setting the path up did, step by step, and how open shells find icebath afterwards.
	show := func(answer *shellpathv1.SetUpResponse) {
		lines := make([]string, 0, len(answer.GetLines())+2)
		failed := false
		for _, line := range answer.GetLines() {
			lines = append(lines, kit.OneLine(line.GetText()))
			failed = failed || line.GetState() == "bad"
		}
		if running := strings.TrimSpace(answer.GetRunning()); running != "" {
			lines = append(lines, "", running)
		}
		if len(lines) == 0 {
			lines = append(lines, w.T("The shell path needs no change."))
		}
		report.Reload()
		nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: w.T("Shell path"), Text: strings.Join(lines, "\n"), Failed: failed, Close: close})
		})
	}
	setUp := func(ctx context.Context, chosen []string) error {
		answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*shellpathv1.SetUpResponse, error) {
			return shellpathv1connect.NewShellPathServiceClient(conn).SetUp(ctx, &shellpathv1.SetUpRequest{Files: chosen})
		})
		if err != nil {
			return err
		}
		show(answer)
		return nil
	}
	// all offers every file setting the path up writes, each with the findings it repairs, and writes those the user keeps marked.
	all := func() {
		options := make([]kit.Option, 0, len(files))
		for _, file := range files {
			var fixed []string
			for _, item := range rep.GetItems() {
				if item.GetRepairs() && slices.Contains(item.GetFiles(), file) {
					fixed = append(fixed, kit.OneLine(item.GetTitle()))
				}
			}
			options = append(options, kit.Option{Value: file, Title: kit.Tilde(file), About: w.List(fixed...)})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Many(kit.ManyProps{Title: w.T("Repair the shell path"), Options: options, Chosen: files, Action: w.T("Write them"), Close: close,
				About: w.T("The repair writes only the marked files. Open shells see the change after restarting."),
				Submit: func(ctx context.Context, chosen []string) error {
					if len(chosen) == 0 {
						return errors.New(w.T("Mark at least one file to write, or cancel."))
					}
					return setUp(ctx, chosen)
				}})
		})
	}
	// fix repairs one finding, after showing the files it writes.
	fix := func(item *shellpathv1.Item) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Repair %s?", kit.OneLine(item.GetTitle())), Action: w.T("Repair"), Close: close,
				Detail: strings.Join(pathTilde(item.GetFiles()), "\n"),
				About:  cmp.Or(item.GetFix(), w.T("These files are written to repair it.")),
				Run:    func(ctx context.Context) error { return setUp(ctx, item.GetFiles()) }})
		})
	}

	// The view opens the set-up dialog once when /path setup opened it.
	m.UseEffect(c, func() m.Cleanup {
		if asked.Current || !report.Ready {
			return nil
		}
		asked.Current = true
		if words := strings.Fields(strings.ToLower(open.Argument)); len(words) > 0 && words[0] == "setup" && len(files) > 0 {
			all()
		}
		return nil
	}, report.Ready)

	note := w.T("Nothing to fix")
	switch {
	case !report.Ready:
		note = ""
	case fixes > 0:
		note = w.N(fixes, "%d thing to fix", "%d things to fix", fixes)
	}
	if report.Ready && !rep.GetHere() {
		note = w.T("%s, on the server host", note)
	}

	return kit.Browse(kit.BrowseProps[pathRow]{
		Page: kit.PageProps{
			Title: w.T("Shell path"), Note: note, Close: open.Close, Busy: report.Loading && report.Ready,
			Actions: []kit.Action{
				{Key: "f", Title: w.T("repair all"), Run: all, Off: off(len(files) == 0, w.T("The shell path needs no change."))},
				{Key: "R", Title: w.T("refresh"), Run: report.Reload},
			},
		},
		ID:    "path",
		Items: rows,
		Wide:  true,
		Empty: kit.EmptyProps{Loading: !report.Ready && report.Problem == "", Problem: report.Problem, Title: w.T("No findings"),
			About: w.T("The report found nothing to check on the server host.")},
		Row: func(row pathRow) kit.Row {
			if row.item == nil {
				return kit.Row{Key: row.key, Title: row.title, Note: kit.OneLine(row.text), Tone: row.tone, Busy: row.key == ":settling",
					Group: off(row.key == ":running", w.T("Notes"))}
			}
			item := row.item
			badge := ""
			if item.GetRepairs() {
				badge = w.T("fixable")
			}
			return kit.Row{Key: cmp.Or(item.GetKey(), item.GetGroup()+"\x00"+item.GetTitle()), Title: kit.OneLine(item.GetTitle()),
				Note: kit.OneLine(item.GetValue()), Badge: badge, Tone: pathTone(item.GetState()), Group: item.GetGroup(),
				Find: item.GetDetail() + " " + item.GetFix() + " " + item.GetProfile()}
		},
		Detail: func(row pathRow) m.Node {
			if row.item == nil {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, kit.Heading(th, row.title, ""), kit.Quiet(th, row.text))
			}
			return pathDetail(th, w, row.item)
		},
		Actions: func(row pathRow) []kit.Action {
			// A note is advice to read, with nothing in it to repair or copy.
			if row.item == nil {
				return nil
			}
			item := row.item
			return []kit.Action{
				{Key: "enter", Title: w.T("repair"), Main: true, Run: func() { fix(item) },
					Off: off(!item.GetRepairs() || len(item.GetFiles()) == 0, w.T("This finding needs no change here."))},
				{Key: "c", Title: w.T("copy"), Run: func() { clip.Copy(cmp.Or(item.GetValue(), item.GetTitle())) },
					Off: off(item.GetValue() == "", w.T("This finding has no value to copy."))},
			}
		},
	})
})

// pathTone returns the tone for the outcome a finding reports: good, warn, bad or note.
func pathTone(state string) core.Tone {
	switch state {
	case "good":
		return core.ToneGood
	case "warn":
		return core.ToneWarn
	case "bad":
		return core.ToneError
	}
	return core.ToneInfo
}

// pathFiles returns every file a repair writes, each once, in report order.
func pathFiles(items []*shellpathv1.Item) []string {
	var files []string
	for _, item := range items {
		if !item.GetRepairs() {
			continue
		}
		for _, file := range item.GetFiles() {
			if file != "" && !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	return files
}

// pathTilde returns paths with the home folder written as "~".
func pathTilde(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		out = append(out, kit.Tilde(path))
	}
	return out
}

// pathOutcome returns the label for a finding's outcome.
func pathOutcome(w *lang.Language, state string) string {
	switch state {
	case "good":
		return w.T("Good")
	case "warn":
		return w.T("Needs a look")
	case "bad":
		return w.T("Broken")
	case "note":
		return w.As("severity", "Note")
	default:
		return state
	}
}

// pathDetail draws one finding: what it found, what it means, how to fix it, and the files its repair writes.
func pathDetail(th m.Theme, w *lang.Language, item *shellpathv1.Item) m.Node {
	parts := []m.Node{
		kit.Heading(th, kit.OneLine(item.GetTitle()), item.GetValue()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Outcome"), Value: pathOutcome(w, item.GetState()), Tone: pathTone(item.GetState())},
			{Name: w.T("Profile"), Value: item.GetProfile()},
		}),
		kit.Quiet(th, item.GetDetail()),
	}
	if fix := strings.TrimSpace(item.GetFix()); fix != "" {
		parts = append(parts, kit.Part(th, w.T("How to fix it"), kit.Quiet(th, fix)))
	}
	if files := item.GetFiles(); len(files) > 0 {
		title := w.T("Files")
		if item.GetRepairs() {
			title = w.T("Written by the repair")
		}
		parts = append(parts, kit.Part(th, title, kit.Block(th, strings.Join(pathTilde(files), "\n"))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
}
