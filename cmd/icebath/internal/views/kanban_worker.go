package views

import (
	"cmp"
	"context"
	"errors"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/fsx"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
)

// How much of a worker log the view reads.
const (
	// kanbanLogStep is how many of the log's last bytes each read asks for
	kanbanLogStep = 256 << 10
	// kanbanLogLines is how many lines of a log the view keeps, the newest
	kanbanLogLines = 20000
)

// kanbanTaskTicks follows one task's events and returns a count that changes with each, a little after the last of a burst.
func kanbanTaskTicks(c *m.Ctx, board, task string) uint64 {
	ticks := kanbanCounter(c)
	tick, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(uint64)) func() {
		client := app.Client()
		if client == nil || board == "" || task == "" {
			return nil
		}
		bump := func() { each(ticks.Add(1)) }
		return client.FollowBoardEvents(ctx, &kanbanv1.WatchEventsRequest{Board: board, Task: task}, func(*kanbanv1.Event) { bump() }, bump,
			icebath.FollowOptions{}).Stop
	}, board, task)
	return m.UseDebounce(c, tick, 300*time.Millisecond)
}

// kanbanLogProps are the inputs for drawing a task's worker log.
type kanbanLogProps struct {
	// board and task identify the task, and title is what the user reads
	board, task, title string
	// close closes the log
	close func()
}

// kanbanLogRead is what reading a worker log keeps from one read to the next: how far the log was read, and the line it ended inside.
type kanbanLogRead struct {
	// mu keeps one read at a time
	mu sync.Mutex
	// size is how many bytes of the log were read, and rest the line the read ended inside
	size int64
	rest string
}

// kanbanLog shows a task's worker log as it grows: it reads what the log gained each time the task's events say something happened,
// and keeps the newest lines.
var kanbanLog = m.Component(func(c *m.Ctx, p kanbanLogProps) m.Node {
	app := kit.UseApp(c)
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	lines, setLines := m.UseUpdater(c, []string(nil))
	rest, setRest := m.UseState(c, "")
	note, setNote := m.UseState(c, "")
	problem, setProblem := m.UseState(c, "")
	read := m.UseRef(c, &kanbanLogRead{})
	tick := kanbanTaskTicks(c, p.board, p.task)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			held := read.Current
			held.mu.Lock()
			defer held.mu.Unlock()
			if ctx.Err() != nil {
				return
			}
			answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*kanbanv1.LogResponse, error) {
				return kanbanv1connect.NewKanbanServiceClient(conn).Log(ctx, &kanbanv1.LogRequest{Board: p.board, Id: p.task, Tail: kanbanLogStep})
			})
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			setProblem("")
			text, size := answer.GetText(), answer.GetSize()
			from := size - int64(len(text))
			fresh := held.size == 0 || size < held.size || from > held.size
			chunk := text
			switch {
			case fresh && from > 0:
				if cut := strings.IndexByte(chunk, '\n'); cut >= 0 {
					chunk = chunk[cut+1:]
				}
				setNote(w.T("The last %s of %s", w.Size(float64(len(chunk))), w.Size(float64(size))))
			case fresh:
				setNote("")
			default:
				chunk = text[held.size-from:]
			}
			if fresh {
				held.rest = ""
			}
			parts := strings.Split(held.rest+chunk, "\n")
			held.rest, held.size = parts[len(parts)-1], size
			done := make([]string, 0, len(parts)-1)
			for _, line := range parts[:len(parts)-1] {
				done = append(done, kit.Clean(strings.TrimRight(line, "\r")))
			}
			setLines(func(kept []string) []string {
				if fresh {
					kept = nil
				}
				next := append(append(make([]string, 0, len(kept)+len(done)), kept...), done...)
				if len(next) > kanbanLogLines {
					next = next[len(next)-kanbanLogLines:]
				}
				return next
			})
			setRest(kit.Clean(held.rest))
		}()
		return cancel
	}, p.task, tick)

	shown := lines
	if rest != "" {
		shown = append(slices.Clone(lines), rest)
	}
	var body m.Node
	switch {
	case problem != "" && len(shown) == 0:
		body = m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case len(shown) == 0:
		body = m.Text(w.T("The worker has written nothing yet."), m.NewStyle().FGColor(th.FGSecondary))
	default:
		body = m.Stream(m.StreamProps{ID: "kanban-log", Lines: shown, SoftWrap: true, Searchable: true, AutoFocus: true,
			Style: m.NewStyle().WPct(100).H(max(4, win.H-14))})
	}
	quiet := note
	if problem != "" && len(shown) > 0 {
		quiet = problem
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Worker log for %s", kit.OneLine(p.title)), Width: kit.DialogWidth(win.W, 120), OnClose: p.close,
		HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Text(quiet, kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "kanban-log-copy", Label: w.T("Copy"), Variant: m.ButtonFlat, Compact: true,
				OnClick: func() { clip.Copy(strings.Join(shown, "\n")) }}),
			m.Button(m.ButtonProps{ID: "kanban-log-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, OnClick: p.close}),
		)}, body)
})

// log shows the worker log for the task id as it grows.
func (k kanbanKit) log(id, title string) {
	k.nav.Ask(func(close func()) m.Node {
		return kanbanLog(kanbanLogProps{board: k.board, task: id, title: cmp.Or(title, id), close: close})
	})
}

// attempts lists the attempts at a task, newest first, and shows the attempt the user picks in full.
func (k kanbanKit) attempts(row *kanbanv1.Row) {
	w := k.w
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.RunsResponse, error) {
		return service.Runs(ctx, &kanbanv1.RunsRequest{Board: k.board, Id: row.GetId()})
	}, func(answer *kanbanv1.RunsResponse) {
		options := make([]kit.Option, 0, len(answer.GetRuns()))
		for _, run := range slices.Backward(answer.GetRuns()) {
			outcome := kanbanOutcome(run.GetOutcome())
			if kanbanTime(run.GetEnded()).IsZero() {
				outcome = w.T("running")
			}
			options = append(options, kit.Option{Value: strconv.FormatInt(run.GetId(), 10), Title: w.T("Attempt %d", run.GetId()),
				About: strings.Join(slices.DeleteFunc([]string{run.GetProfile(), outcome, kanbanAgo(w, run.GetStarted())},
					func(part string) bool { return part == "" }), " · "), Badge: kanbanLasted(run.GetStarted(), run.GetEnded())})
		}
		k.nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Attempts at %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					if id, err := strconv.ParseInt(value, 10, 64); err == nil {
						k.attempt(id, row)
					}
					return nil
				}})
		})
	})
}

// attempt shows one attempt in full, and whether its worker is alive.
func (k kanbanKit) attempt(id int64, row *kanbanv1.Row) {
	k.nav.Ask(func(close func()) m.Node { return kanbanRun(kanbanRunProps{k: k, id: id, row: row, close: close}) })
}

// kanbanRunProps are the inputs for drawing an attempt's sheet.
type kanbanRunProps struct {
	// k is everything the board's actions use, id is the attempt's ID, and row is its task, nil when the sheet does not know it
	k   kanbanKit
	id  int64
	row *kanbanv1.Row
	// close closes the sheet
	close func()
}

// kanbanRunRead is what the sheet reads about one attempt: the attempt, and whether its worker is alive while it is open.
type kanbanRunRead struct {
	// run is the attempt, and inspect says whether its worker is alive, nil once the attempt ended
	run     *kanbanv1.Run
	inspect *kanbanv1.InspectResponse
}

// kanbanRun draws one attempt in full: who made it, how it went and ended, and whether its worker is alive, as its task's events come.
var kanbanRun = m.Component(func(c *m.Ctx, p kanbanRunProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	k := p.k
	task := p.row.GetId()
	tick := kanbanTaskTicks(c, k.board, task)
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (kanbanRunRead, error) {
		service := kanbanv1connect.NewKanbanServiceClient(conn)
		answer, err := service.Run(ctx, &kanbanv1.RunRequest{Board: k.board, Run: p.id})
		if err != nil {
			return kanbanRunRead{}, err
		}
		read := kanbanRunRead{run: answer.GetRun()}
		if kanbanTime(read.run.GetEnded()).IsZero() {
			if inspect, err := service.Inspect(ctx, &kanbanv1.RunRequest{Board: k.board, Run: p.id}); err == nil {
				read.inspect = inspect
			}
		}
		return read, nil
	}, nil, p.id, tick)
	run, inspect := read.Value.run, read.Value.inspect
	if task == "" {
		task = run.GetTask()
	}
	open := run != nil && kanbanTime(run.GetEnded()).IsZero()
	var rows []m.Node
	switch {
	case run == nil && read.Problem != "":
		rows = append(rows, m.Text(read.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case run == nil:
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	default:
		outcome, tone := w.Capital(kanbanOutcome(run.GetOutcome())), core.ToneInfo
		if open {
			outcome, tone = w.T("Running"), core.ToneGood
		}
		if run.GetError() != "" {
			tone = core.ToneError
		}
		lane := ""
		if run.GetLane() == kanbanReview {
			lane = w.T("a review")
		}
		claim := run.GetClaim()
		if claim != "" && run.GetLeaseSeconds() > 0 {
			claim = w.T("%s, the lease lasts %s", claim, kit.Took(time.Duration(run.GetLeaseSeconds())*time.Second))
		}
		longest := ""
		if seconds := run.GetMaxRuntimeSeconds(); seconds > 0 {
			longest = kit.Took(time.Duration(seconds) * time.Second)
		}
		// The attempt's sheet and its worker's sheet share one name column.
		attempt := []kit.Fact{
			{Name: w.T("Task"), Value: k.title(task)},
			{Name: w.T("Profile"), Value: run.GetProfile()},
			{Name: w.T("Outcome"), Value: outcome, Tone: tone},
			{Name: w.T("Kind"), Value: lane},
			{Name: w.T("Started"), Value: kanbanAt(w, run.GetStarted())},
			{Name: w.T("Ended"), Value: kanbanAt(w, run.GetEnded())},
			{Name: w.T("Took"), Value: kanbanLasted(run.GetStarted(), run.GetEnded())},
			{Name: w.T("Time limit"), Value: longest},
			{Name: w.T("Goal turns"), Value: kanbanCount(w, run.GetTurns())},
			{Name: w.T("Resumed"), Value: kanbanCount(w, run.GetResumes())},
			{Name: w.T("Claimed by hand"), Value: claim},
			{Name: w.T("Claim runs out"), Value: kanbanAt(w, run.GetExpires())},
			{Name: w.T("Last heartbeat"), Value: kanbanAgo(w, run.GetHeartbeat())},
			{Name: w.T("Session"), Value: run.GetSession(), Code: true},
		}
		var worker []kit.Fact
		if inspect != nil {
			alive, ink := w.T("No"), core.ToneWarn
			if inspect.GetAlive() {
				alive, ink = w.T("Yes"), core.ToneGood
			}
			worker = []kit.Fact{{Name: w.T("Worker alive"), Value: alive, Tone: ink}, {Name: w.T("Why not"), Value: inspect.GetReason()}}
			if inspect.GetAlive() {
				worker = append(worker,
					kit.Fact{Name: w.T("Running for"), Value: kit.Took(time.Duration(inspect.GetRuntimeSeconds()) * time.Second)},
					kit.Fact{Name: w.T("Heartbeat"), Value: w.T("%s ago", kit.Took(time.Duration(inspect.GetHeartbeatAgeSeconds())*time.Second))})
			}
		}
		width := kit.FactsWidth(attempt, worker)
		rows = append(rows, kit.FactsWide(attempt, width))
		if worker != nil {
			rows = append(rows, kit.Part(th, w.T("Worker"), kit.FactsWide(worker, width)))
		}
		if summary := kit.Prose(run.GetSummary()); summary != nil {
			rows = append(rows, kit.Part(th, w.T("Handoff summary"), summary))
		}
		if failure := strings.TrimSpace(run.GetError()); failure != "" {
			rows = append(rows, kit.Part(th, w.T("Failure"), m.Text(kit.Clean(failure), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))))
		}
		if metadata := kit.Block(th, kanbanJSON(run.GetMetadata())); metadata != nil {
			rows = append(rows, kit.Part(th, w.T("Handoff metadata"), metadata))
		}
	}
	session := run.GetSession()
	buttons := []m.Node{m.Spacer()}
	if open {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "kanban-run-stop", Label: w.T("Stop"), Variant: m.ButtonFlat, Role: m.RoleDanger,
			Compact: true, OnClick: func() { k.terminate(p.id, k.title(task)) }}))
	}
	if session != "" && run.GetProfile() == k.profile {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "kanban-run-session", Label: w.T("Open its session"), Variant: m.ButtonFlat,
			Compact: true, OnClick: func() { k.nav.Session(session) }}))
	}
	if task != "" {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "kanban-run-log", Label: w.T("Log"), Variant: m.ButtonFlat, Compact: true,
			OnClick: func() { k.log(task, k.title(task)) }}))
	}
	buttons = append(buttons, m.Button(m.ButtonProps{ID: "kanban-run-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true,
		AutoFocus: true, OnClick: p.close}))
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Attempt %d", p.id), Width: kit.DialogWidth(win.W, 96), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, buttons...)},
		m.ScrollView(m.ScrollViewProps{ID: "kanban-run", Focusable: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})

// kanbanCount returns a count, and nothing when the count is zero.
func kanbanCount(w interface{ Number(any) string }, n int32) string {
	if n <= 0 {
		return ""
	}
	return w.Number(n)
}

// terminate stops an open attempt, after asking why.
func (k kanbanKit) terminate(id int64, title string) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Stop attempt %d?", id), Action: w.T("Stop"), Close: close, Hint: w.T("Why it stops"),
			About: w.T("The worker running %s stops, and the task goes back to its queue.", kit.OneLine(title)),
			Submit: func(_ context.Context, reason string) error {
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Terminate(ctx, &kanbanv1.TerminateRequest{Board: k.board, Run: id, Reason: strings.TrimSpace(reason),
						RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
			}})
	})
}

// kanbanFileProps are the inputs for drawing the picker that chooses a file on this computer.
type kanbanFileProps struct {
	// title says why the file is picked
	title string
	// submit takes the picked file's path. If it fails, the picker stays open and shows what went wrong
	submit func(ctx context.Context, path string) error
	// close closes the picker
	close func()
}

// kanbanFile lets the user pick a file on this computer, passes its path to submit, and shows what went wrong when that fails.
var kanbanFile = m.Component(func(c *m.Ctx, p kanbanFileProps) m.Node {
	app := kit.UseApp(c)
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	life := m.UseRef(c, context.Context(nil))
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		return func() { cancel() }
	}, m.OnMount)
	pick := func(path string) {
		if busy {
			return
		}
		base := life.Current
		if base == nil {
			base = app.Context()
		}
		setBusy(true)
		setProblem("")
		go func() {
			err := p.submit(base, path)
			if base.Err() != nil {
				return
			}
			if err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.close()
		}()
	}
	rows := []m.Node{m.FilePicker(m.FilePickerProps{DefaultDir: cmp.Or(app.Folder, app.Home, "."), ShowSize: true, FileAllowed: true,
		ID: "kanban-file", AutoFocus: true, Height: max(6, min(20, win.H-14)), OnSelect: pick, Style: m.NewStyle().WPct(100)})}
	if busy {
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Working")}))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 96), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Text(w.T("enter picks a file, right opens a folder"), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "kanban-file-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: p.close}),
		)}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// pickFile lets the user pick a file on this computer for what title says, and passes its path to submit.
func (k kanbanKit) pickFile(title string, submit func(ctx context.Context, path string) error) {
	k.nav.Ask(func(close func()) m.Node {
		return kanbanFile(kanbanFileProps{title: title, submit: submit, close: close})
	})
}

// source asks where a file comes from: this computer, or, from a remote server, a path on the host. here
// takes a file on this computer, and there the full path to a file on the host.
func (k kanbanKit) source(title string, here func(ctx context.Context, path string) error, there func(ctx context.Context, path string) error) {
	w := k.w
	if k.here {
		k.pickFile(title, here)
		return
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: title, Close: close, Options: []kit.Option{
			{Value: "here", Title: w.T("A file on this computer"), About: w.T("Sent to the server")},
			{Value: "there", Title: w.T("A file on the host"), About: w.T("Named by its full path")},
		}, Submit: func(_ context.Context, value string) error {
			if value == "here" {
				k.pickFile(title, here)
				return nil
			}
			k.nav.Ask(func(close func()) m.Node {
				return kit.Prompt(kit.PromptProps{Title: title, About: w.T("The file's full path on the host."),
					Hint: "/srv/files/report.pdf", Action: w.T("Next"), Close: close, Submit: there})
			})
			return nil
		}})
	})
}

// kanbanLocal reads a file on this computer, saying in the window's language when it cannot.
func kanbanLocal(w interface{ T(string, ...any) string }, path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New(w.T("%s could not be read.", kit.Tilde(path)))
	}
	return data, nil
}

// attach attaches a file to a task: one on this computer, or one on the host.
func (k kanbanKit) attach(row *kanbanv1.Row, reload func()) {
	w := k.w
	id := row.GetId()
	send := func(request *kanbanv1.AttachRequest) error {
		request.Board, request.Id, request.RequestId = k.board, id, uuid.NewString()
		if request.ContentType == "" {
			request.ContentType = mime.TypeByExtension(filepath.Ext(cmp.Or(request.Name, request.Path)))
		}
		err := k.send(func(ctx context.Context, service kanbanService) (string, error) {
			answer, err := service.Attach(ctx, request)
			return answer.GetMessage(), err
		})
		if err == nil && reload != nil {
			reload()
		}
		return err
	}
	k.source(w.T("Attach a file to %s", kit.OneLine(cmp.Or(row.GetTitle(), id))),
		func(_ context.Context, path string) error {
			if k.here {
				return send(&kanbanv1.AttachRequest{Path: path, Name: filepath.Base(path)})
			}
			data, err := kanbanLocal(w, path)
			if err != nil {
				return err
			}
			return send(&kanbanv1.AttachRequest{Content: data, Name: filepath.Base(path)})
		},
		func(_ context.Context, path string) error {
			return send(&kanbanv1.AttachRequest{Path: strings.TrimSpace(path)})
		})
}

// file offers what can be done with a file attached to a task: save a copy on this computer, read it, copy its path, or remove it.
func (k kanbanKit) file(file *kanbanv1.Attachment, reload func()) {
	w := k.w
	name := kit.OneLine(cmp.Or(file.GetName(), strconv.FormatInt(file.GetId(), 10)))
	fetch := func() (*kanbanv1.DownloadResponse, error) {
		return kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.DownloadResponse, error) {
			return service.Download(ctx, &kanbanv1.DownloadRequest{Board: k.board, Attachment: file.GetId()})
		})
	}
	options := []kit.Option{
		{Value: "save", Title: w.T("Save a copy on this computer")},
		{Value: "read", Title: w.T("Read it here"), About: w.T("For a text file")},
	}
	if file.GetPath() != "" {
		options = append(options, kit.Option{Value: "path", Title: w.T("Copy its path"), About: file.GetPath()})
	}
	options = append(options, kit.Option{Value: "remove", Title: w.T("Remove it"), About: w.T("The file leaves the task")})
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: name, Options: options, Close: close, Submit: func(_ context.Context, value string) error {
			switch value {
			case "save":
				k.nav.Ask(func(close func()) m.Node {
					return kit.Prompt(kit.PromptProps{Title: w.T("Save %s", name), About: w.T("Where on this computer the copy goes."),
						Value: filepath.Join(k.folder, filepath.Base(file.GetName())), Action: w.T("Save"), Close: close,
						Submit: func(_ context.Context, path string) error {
							path = strings.TrimSpace(path)
							if _, err := os.Stat(path); err == nil {
								return errors.New(w.T("%s already exists. Pick another name.", kit.Tilde(path)))
							}
							answer, err := fetch()
							if err != nil {
								return err
							}
							if err := fsx.Write(path, answer.GetContent(), 0o644); err != nil {
								return errors.New(w.T("%s could not be written.", kit.Tilde(path)))
							}
							k.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Task board"), Text: w.T("Saved %s.", kit.Tilde(path)), Key: "kanban"})
							return nil
						}})
				})
			case "read":
				answer, err := fetch()
				if err != nil {
					return err
				}
				if !utf8.Valid(answer.GetContent()) || slices.Contains(answer.GetContent(), 0) {
					return errors.New(w.T("This file is not text. Save a copy to open it."))
				}
				k.nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: name, Text: string(answer.GetContent()), Close: close})
				})
			case "path":
				k.clip.Copy(file.GetPath())
				k.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Task board"), Text: w.T("Copied %s.", file.GetPath()), Key: "kanban"})
			case "remove":
				k.nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", name), Action: w.T("Remove"), Danger: true, Close: close,
						About: w.T("The file is deleted from the task's attachments."),
						Run: func(context.Context) error {
							err := k.send(func(ctx context.Context, service kanbanService) (string, error) {
								answer, err := service.Detach(ctx, &kanbanv1.DetachRequest{Board: k.board, Attachment: file.GetId(),
									RequestId: uuid.NewString()})
								return answer.GetMessage(), err
							})
							if err == nil && reload != nil {
								reload()
							}
							return err
						}})
				})
			}
			return nil
		}})
	})
}
