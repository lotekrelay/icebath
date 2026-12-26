package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	terminalv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/safetext"
)

// processesView is the view that lists the background processes the agent runs.
func processesView() View {
	return View{
		Target: "processes", Also: []string{"ps"}, Title: "Background processes",
		About: "Background commands the agent started, with their live output and a way to stop them", Group: GroupSession,
		Words:  "ps jobs commands servers output logs kill stop terminal",
		Render: func(open Open) m.Node { return processesPage(open) },
	}
}

// The view's tabs: the shown session's processes, and every process in the profile.
const (
	processesHere  = "session"
	processesEvery = "every"
)

// processesKept is how many lines of a process's output the view keeps.
const processesKept = 5000

// processesRow is one background process in the list.
type processesRow struct {
	// proc is the process the server sent last
	proc *terminalv1.Process
	// began is when the process started, and ended when it ended, both worked out when the server sent it
	began, ended time.Time
	// hidden says the agent asked clients to stop showing its live output
	hidden bool
}

// processesHeld is the list of background processes the stream sent, in the order they joined it.
type processesHeld struct {
	// scope is the tab and the session the list belongs to
	scope string
	// rows are the processes
	rows []processesRow
	// listed says the stream sent every process it had when it began
	listed bool
}

// processesShown is one process's output, ready to draw.
type processesShown struct {
	// lines are the output lines, and the process may still add to the last one
	lines []string
	// started says the first piece of output arrived, or the follow ended
	started bool
	// closed is the process as it ended, and hidden the process the agent hid from its clients, each nil until it happens
	closed, hidden *terminalv1.Process
	// problem says why the output cannot be followed, empty while it can
	problem string
}

// processesAsked is what the view opens on, read from the argument given to /processes: a process to show, or one to stop.
type processesAsked struct {
	// pick is the ID, or the start of the ID, of the process to open
	pick string
	// kill asks to stop the process at once
	kill bool
}

// processesRead returns what argument asks the view to open on.
func processesRead(argument string) processesAsked {
	words := strings.Fields(argument)
	switch {
	case len(words) == 2 && strings.EqualFold(words[0], "kill"):
		return processesAsked{pick: words[1], kill: true}
	case len(words) == 1 && !strings.EqualFold(words[0], "kill"):
		return processesAsked{pick: words[0]}
	}
	return processesAsked{}
}

// processesPage draws the background processes in the shown session or in the whole profile, with the chosen process's live output,
// and stops them. Enter shows that output over the whole window.
var processesPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	handle := m.UseApp(c)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	sessions := m.UseStore(c, app.Sessions)
	asked := processesRead(open.Argument)
	first := processesHere
	if shown == "" && asked.pick != "" {
		first = processesEvery
	}
	tab, setTab := m.UseState(c, first)
	watching, setWatching := m.UseState(c, "")
	picked, setPicked := m.UseState(c, "")
	scope := tab + "\x00" + shown

	held, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(processesHeld)) func() {
		client := app.Client()
		if client == nil || (tab == processesHere && shown == "") {
			return nil
		}
		request := &terminalv1.WatchRequest{}
		if tab == processesHere {
			request.SessionId = shown
		}
		list := processesHeld{scope: scope}
		return client.FollowProcesses(ctx, request, func(event *terminalv1.WatchResponse) {
			list = processesApply(list, event)
			each(list)
		}, icebath.FollowOptions{}).Stop
	}, tab, shown)
	if held.scope != scope {
		held, ready = processesHeld{}, false
	}
	resolved := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*terminalv1.Process, error) {
		if asked.pick == "" {
			return nil, nil
		}
		told, err := terminalv1connect.NewProcessServiceClient(conn).List(ctx, &terminalv1.ListRequest{Id: asked.pick})
		if err != nil || len(told.GetProcesses()) == 0 {
			return nil, err
		}
		return told.GetProcesses()[0], nil
	}, nil, asked.pick)
	output := processesFollowOutput(c, watching)

	rows := processesOrder(held.rows, tab == processesEvery, shown)
	find := func(id string) processesRow {
		for _, row := range held.rows {
			if row.proc.GetId() == id {
				return row
			}
		}
		return processesRow{}
	}
	kill := func(row processesRow) {
		id := row.proc.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop this process?"), Detail: kit.OneLine(row.proc.GetCommand()), Action: w.T("Stop"),
				About: w.T("The process is killed at once, and the work it did not finish is lost."), Danger: true, Close: close,
				Run: func(ctx context.Context) error {
					told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*terminalv1.KillResponse, error) {
						return terminalv1connect.NewProcessServiceClient(conn).Kill(ctx, &terminalv1.KillRequest{Id: id, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					switch told.GetStatus() {
					case "killed", "already_exited":
						return nil
					}
					return errors.New(cmp.Or(told.GetError(), w.T("The process could not be stopped.")))
				}})
		})
	}

	once := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if once.Current || asked.pick == "" || !ready || !resolved.Ready {
			return nil
		}
		once.Current = true
		id := resolved.Value.GetId()
		if id == "" {
			app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Background processes"), Text: w.T("No background process matches %s.", asked.pick),
				Key: "processes"})
			return nil
		}
		setPicked(id)
		if find(id).proc == nil && tab == processesHere {
			setTab(processesEvery)
		}
		if asked.kill {
			kill(processesRow{proc: resolved.Value})
			return nil
		}
		setWatching(id)
		return nil
	}, ready, resolved.Ready)

	if watching != "" {
		row := find(watching)
		proc := row.proc
		if proc == nil && resolved.Value.GetId() == watching {
			proc = resolved.Value
		}
		running := proc.GetStatus() == "running" && output.closed == nil
		note := processesNote(w, processesRow{proc: proc, began: row.began, ended: row.ended})
		if output.closed != nil {
			note = processesNote(w, processesRow{proc: output.closed, ended: time.Now()})
		}
		// A process started with a terminal reads what the user types, so its page opens on a line to type on.
		typing := running && proc.GetInteractive()
		lines := processesVisible(output.lines)
		var body m.Node
		switch {
		case output.problem != "":
			body = kit.Empty(kit.EmptyProps{Problem: output.problem})
		case !output.started:
			body = kit.Empty(kit.EmptyProps{Loading: true})
		case len(lines) == 0:
			body = kit.Empty(kit.EmptyProps{Title: w.T("No output yet"), About: w.T("The process wrote nothing so far. Its output shows here the moment it arrives.")})
		default:
			body = m.Stream(m.StreamProps{ID: processesOutput, Lines: lines, ANSI: true, SoftWrap: true, Searchable: true, AutoFocus: !typing,
				Style: kit.Fill()})
		}
		parts := []m.Node{m.Text(kit.Clean(cmp.Or(proc.GetCommand(), watching)), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapWord))}
		if output.hidden != nil {
			parts = append(parts, kit.Quiet(th, w.T("The agent asked to stop showing this output. The process keeps running.")))
		}
		parts = append(parts, m.Col(m.Props{Style: m.NewStyle().WPct(100).Flex(1).MinH(0)}, body))
		if typing {
			parts = append(parts, processesType(processesTypeProps{id: watching}).Key("type:"+watching))
		}
		actions := []kit.Action{}
		if running {
			actions = append(actions,
				// The line to type on sits under the output with its own hints, so this key only brings focus back to it from the output.
				kit.Action{Key: "enter", Title: w.T("type"), Quiet: true, Run: func() { handle.SetFocus(processesTyping) },
					Off: off(!typing, w.T("This process takes no input, because it was started without a terminal."))},
				kit.Action{Key: "x", Title: w.T("stop"), Danger: true, Run: func() { kill(processesRow{proc: proc}) }})
		}
		actions = append(actions,
			kit.Action{Key: "c", Title: w.T("copy output"), Off: off(len(lines) == 0, w.T("The process wrote nothing so far.")),
				Run: func() { clip.Copy(safetext.CleanText(strings.Join(lines, "\n"))) }},
			kit.Action{Key: "/", Title: w.T("search")},
			kit.Action{Key: "y", Title: w.T("copy selection")},
			kit.Action{Title: w.T("copy command"), Run: func() { clip.Copy(proc.GetCommand()) }})
		if session := proc.GetSessionId(); session != "" && session != shown {
			actions = append(actions, kit.Action{Title: w.T("open its session"), Run: func() { nav.Session(session) }})
		}
		return kit.Page(kit.PageProps{Title: w.T("Process output"), Note: note, Close: func() { setWatching("") }, Actions: actions},
			m.Col(m.Props{Style: kit.Fill().GapAll(1)}, parts...))
	}

	running := 0
	for _, row := range rows {
		if row.proc.GetStatus() == "running" {
			running++
		}
	}
	stopAll := func() {
		every := tab == processesEvery
		about := w.T("Every running background process in this session and in its subagents is killed at once.")
		if every {
			about = w.T("Every running background process in every session in this profile is killed at once.")
		}
		targets := make([]string, 0, running)
		for _, row := range rows {
			if row.proc.GetStatus() == "running" {
				targets = append(targets, row.proc.GetId())
			}
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop every running process?"), About: about, Action: w.T("Stop all"), Danger: true,
				Detail: w.N(len(targets), "%d running process", "%d running processes", len(targets)), Close: close,
				Run: func(ctx context.Context) error {
					killed := 0
					if !every {
						told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*terminalv1.StopResponse, error) {
							return terminalv1connect.NewProcessServiceClient(conn).Stop(ctx, &terminalv1.StopRequest{SessionId: shown,
								RequestId: uuid.NewString()})
						})
						if err != nil {
							return err
						}
						killed = int(told.GetKilled())
					} else {
						for _, id := range targets {
							told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*terminalv1.KillResponse, error) {
								return terminalv1connect.NewProcessServiceClient(conn).Kill(ctx, &terminalv1.KillRequest{Id: id, RequestId: uuid.NewString()})
							})
							if err != nil {
								return err
							}
							if told.GetStatus() == "killed" {
								killed++
							}
						}
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Background processes"), Key: "processes",
						Text: w.N(killed, "Stopped %d process.", "Stopped %d processes.", killed)})
					return nil
				}})
		})
	}
	titles := agentsTitles(sessions)
	page := kit.PageProps{
		Title: w.T("Background processes"), Close: open.Close, Tab: tab, OnTab: setTab, Busy: run.Busy,
		Tabs: []kit.Tab{{ID: processesHere, Title: w.T("This session")}, {ID: processesEvery, Title: w.T("Every session")}},
		Actions: []kit.Action{
			{Key: "X", Title: w.T("stop all"), Danger: true, Off: off(running == 0, w.T("No process is running right now.")), Run: stopAll},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("terminal") }},
		},
	}
	if running > 0 {
		page.Note = w.N(running, "%d process running", "%d processes running", running)
	}
	if tab == processesHere && shown == "" {
		page.Note, page.Actions = "", page.Actions[1:]
		return kit.Page(page, kit.Empty(kit.EmptyProps{Title: w.T("No session is open"),
			About:  w.T("A session's processes show here once the window shows a session. Every session lists the whole profile's processes."),
			Action: &kit.Action{Title: w.T("Show every session"), Run: func() { setTab(processesEvery) }}}))
	}
	if !ready || (asked.pick != "" && !resolved.Ready && resolved.Problem == "") {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
	}
	empty := kit.EmptyProps{Title: w.T("No background processes"),
		About:  w.T("When the agent starts a command that keeps running, such as a server or a watcher, it shows here with its output."),
		Action: &kit.Action{Title: w.T("Show every session"), Run: func() { setTab(processesEvery) }}}
	if tab == processesEvery {
		empty.About = w.T("No session in this profile is running a background command. When one starts, it appears here with its output.")
		empty.Action = nil
	}
	return m.Box(m.Props{Key: tab, Style: kit.Fill()}, kit.Browse(kit.BrowseProps[processesRow]{
		Page: page, ID: "processes-" + tab, Items: rows, Choose: picked, Empty: empty,
		Chosen: func(row processesRow) { setPicked(row.proc.GetId()) },
		Row: func(row processesRow) kit.Row {
			proc := row.proc
			word, tone, live := processesState(w, proc)
			// The heading says whether a process in this session runs, and the badge how long it ran or since when it ended, so the
			// note only says that a process was stopped, failed or exited with an error, or how it does in the list of every session.
			group, note := w.T("Ended"), word
			switch {
			case live:
				group, note = w.T("Running"), ""
			case word == w.T("ended"):
				note = ""
			}
			if tab == processesEvery {
				group, note = processesSession(w, titles, proc.GetSessionId(), shown), word
			}
			badge := ""
			switch {
			case live && !row.began.IsZero():
				badge = kit.Took(time.Since(row.began))
			case !live:
				badge = kit.Since(w, row.ended)
			}
			return kit.Row{Key: proc.GetId(), Title: kit.OneLine(proc.GetCommand()), Note: note, Badge: badge, Tone: tone,
				Busy: live, Group: group, Find: proc.GetId() + " " + proc.GetCwd(), Dim: !live}
		},
		Detail: func(row processesRow) m.Node {
			proc := row.proc
			word, tone, live := processesState(w, proc)
			// Omit exit code if already shown in state or if a signal stopped it.
			exit := ""
			if proc.GetHasExitCode() && proc.GetCompletionReason() != "killed" &&
				(proc.GetExitCode() == 0 || word != w.T("ended with exit code %d", proc.GetExitCode())) {
				exit = w.Number(proc.GetExitCode())
			}
			ran := ""
			if seconds := proc.GetUptimeSeconds(); seconds > 0 || live {
				ran = kit.Took(time.Duration(seconds) * time.Second)
				if live && !row.began.IsZero() {
					ran = kit.Took(time.Since(row.began))
				}
			}
			pid := ""
			if proc.GetPid() > 0 {
				pid = strconv.Itoa(int(proc.GetPid()))
			}
			var out m.Node
			if row.hidden {
				out = m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Quiet(th, w.T("The agent asked to stop showing the live output of this process. It keeps running.")),
					kit.Block(th, strings.TrimRight(proc.GetOutputTail(), "\n")))
			} else {
				out = processesTail(processesTailProps{id: proc.GetId()}).Key(proc.GetId())
			}
			session := ""
			if id := proc.GetSessionId(); id != "" {
				session = processesSession(w, titles, id, "")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(proc.GetCommand()), kit.Tilde(proc.GetCwd())),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: word, Tone: tone},
					{Name: w.T("Exit code"), Value: exit, Tone: processesExitTone(proc)},
					{Name: w.T("Ran for"), Value: ran},
					{Name: w.T("Ended"), Value: kit.Since(w, row.ended)},
					{Name: w.T("Process ID"), Value: pid, Code: true},
					{Name: w.T("Session"), Value: session},
					{Name: w.T("ID"), Value: proc.GetId(), Code: true},
				}),
				kit.Part(th, w.T("Output"), out),
			)
		},
		Actions: func(row processesRow) []kit.Action {
			proc := row.proc
			id, session := proc.GetId(), proc.GetSessionId()
			_, _, live := processesState(w, proc)
			acts := []kit.Action{
				{Key: "enter", Also: []string{"o"}, Title: w.T("output"), Main: true, Run: func() { setWatching(id) }},
				{Key: "x", Title: w.T("stop"), Danger: true, Off: off(!live, w.T("The process has already ended.")), Run: func() { kill(row) }},
				{Key: "c", Title: w.T("copy command"), Run: func() { clip.Copy(proc.GetCommand()) }},
			}
			if session != "" && session != shown {
				acts = append(acts, kit.Action{Title: w.T("open its session"), Run: func() { nav.Session(session) }})
			}
			return acts
		},
	}))
})

// processesTailProps configure the live output beside the list.
type processesTailProps struct {
	// id is the process to show
	id string
}

// processesTail draws the live output of one process beside the list, its newest lines at the bottom.
var processesTail = m.Component(func(c *m.Ctx, p processesTailProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	output := processesFollowOutput(c, p.id)
	lines := processesVisible(output.lines)
	switch {
	case output.problem != "":
		return m.Text(output.problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case !output.started:
		return m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	case len(lines) == 0:
		return kit.Quiet(th, w.T("The process wrote nothing so far."))
	}
	return m.Stream(m.StreamProps{ID: "processes-tail", Lines: lines, ANSI: true, SoftWrap: true,
		Style: m.NewStyle().WPct(100).H(max(3, min(len(lines)+1, 16)))})
})

// The focus IDs on a process page: its output, and the line the user types into the process.
const (
	processesOutput = "processes-output"
	processesTyping = "processes-type"
)

// processesTypeProps is the process the user types into.
type processesTypeProps struct {
	// id is the process the text goes to
	id string
}

// processesType draws the line the user types into a process started with a terminal, and sends what they type in the order they
// typed it. Enter sends the line, alt+enter sends the text without Enter, ctrl+d on an empty line ends the process's
// input, tab moves to the output, and esc clears the line or, on an empty line, goes back as it does everywhere.
var processesType = m.Component(func(c *m.Ctx, p processesTypeProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	text, setText := m.UseState(c, "")
	problem, setProblem := m.UseState(c, "")
	// One sender takes the requests in turn, so two lines typed fast reach the process in their order.
	queue := m.UseRef(c, (chan *terminalv1.InputRequest)(nil))
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		asked := make(chan *terminalv1.InputRequest, 64)
		queue.Current = asked
		go func() {
			for {
				var request *terminalv1.InputRequest
				select {
				case <-ctx.Done():
					return
				case request = <-asked:
				}
				told, err := core.Call(app, func(_ context.Context, conn core.Conn) (*terminalv1.InputResponse, error) {
					return terminalv1connect.NewProcessServiceClient(conn).Input(ctx, request)
				})
				switch {
				case ctx.Err() != nil:
					return
				case err != nil:
					setProblem(app.Say(err))
				case told.GetStatus() != "ok":
					setProblem(cmp.Or(told.GetError(), app.Words.Get().T("The text did not reach the process.")))
				default:
					setProblem("")
				}
			}
		}()
		return cancel
	}, p.id)
	send := func(typed string, enter, end bool) {
		request := &terminalv1.InputRequest{Id: p.id, Text: typed, Enter: enter, End: end, RequestId: uuid.NewString()}
		select {
		case queue.Current <- request:
			setText("")
		default:
			setProblem(w.T("The process is still reading earlier input. Send this again in a moment."))
		}
	}
	keys := func(ev *m.KeyEvent) {
		switch {
		case ev.Matches("alt+enter"):
			if text != "" {
				send(text, false, false)
			}
		case ev.Matches("ctrl+d") && text == "":
			send("", false, true)
		case ev.Key == m.KeyEscape && text != "":
			setText("")
		default:
			return
		}
		ev.StopPropagation()
		ev.PreventDefault()
	}
	under := kit.Hints(th, kit.Hint{Key: "enter", Does: w.T("send the line")}, kit.Hint{Key: "alt+enter", Does: w.T("send without Enter")},
		kit.Hint{Key: "ctrl+d", Does: w.T("end the input")}, kit.Hint{Key: "tab", Does: w.T("to the output")})
	if problem != "" {
		under = m.Text(problem, kit.Line().FGColor(th.Error))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).Fixed()},
		m.Input(m.InputProps{ID: processesTyping, AutoFocus: true, Value: &text, Placeholder: w.T("Type to the process"), Style: m.NewStyle().WPct(100),
			OnChange: func(next string) { setText(next); setProblem("") }, OnSubmit: func(typed string) { send(typed, true, false) },
			OnKeyDown: keys}),
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().PadXY(1, 0)}, under),
	)
})

// processesFollowOutput follows the output that process id writes while the calling component shows. An empty id follows nothing.
// It starts over when the client reaches another server.
func processesFollowOutput(c *m.Ctx, id string) processesShown {
	app := kit.UseApp(c)
	link := kit.UseLink(c)
	w := kit.UseWords(c)
	held, setHeld := m.UseUpdater(c, processesShown{})
	gone := w.T("Earlier output is no longer kept.")
	m.UseEffect(c, func() m.Cleanup {
		setHeld(func(processesShown) processesShown { return processesShown{} })
		client := app.Client()
		if id == "" || client == nil || link.Phase != core.Connected {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		follower := client.FollowProcess(ctx, &terminalv1.FollowRequest{Id: id}, func(piece icebath.ProcessOutput) {
			setHeld(func(s processesShown) processesShown { return processesAdd(s, piece, gone) })
		}, icebath.FollowOptions{})
		go func() {
			<-follower.Done()
			err := follower.Err()
			if ctx.Err() != nil {
				return
			}
			setHeld(func(s processesShown) processesShown {
				s.started = true
				if err != nil {
					s.problem = app.Say(err)
				}
				return s
			})
		}()
		return func() {
			cancel()
			go follower.Stop()
		}
	}, id, link.Epoch, link.Phase)
	return held
}

// processesAdd returns the output s with one more piece added. Writing over a line, the way a progress bar does, keeps only the last
// text on it.
func processesAdd(s processesShown, piece icebath.ProcessOutput, gone string) processesShown {
	lines := slices.Clone(s.lines)
	if piece.Over {
		lines = nil
	}
	if piece.Truncated && len(lines) == 0 {
		lines = append(lines, "\x1b[2m"+gone+"\x1b[0m", "")
	}
	if piece.Text != "" {
		if len(lines) == 0 {
			lines = append(lines, "")
		}
		text := strings.ReplaceAll(piece.Text, "\r\n", "\n")
		for n, part := range strings.Split(text, "\n") {
			if n > 0 {
				lines = append(lines, "")
			}
			last := lines[len(lines)-1] + part
			if over := strings.Split(last, "\r"); len(over) > 2 {
				last = over[len(over)-2] + "\r" + over[len(over)-1]
			}
			lines[len(lines)-1] = processesSafe(last)
		}
	}
	if len(lines) > processesKept {
		lines = lines[len(lines)-processesKept:]
	}
	s.lines, s.started = lines, true
	if piece.Closed != nil {
		s.closed = piece.Closed
	}
	if piece.Hidden != nil {
		s.hidden = piece.Hidden
	}
	return s
}

// processesVisible returns the output lines to draw: each line in its final form after any writing over it, and without an empty
// last line.
func processesVisible(lines []string) []string {
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	out := make([]string, len(lines))
	for n, line := range lines {
		out[n] = processesLine(line)
	}
	return out
}

// processesLine returns one output line in its final form: the text written after the last return to the line start, or the text
// before it while that is still empty.
func processesLine(line string) string {
	if !strings.ContainsRune(line, '\r') {
		return line
	}
	over := strings.Split(line, "\r")
	for n := len(over) - 1; n >= 0; n-- {
		if over[n] != "" {
			return over[n]
		}
	}
	return ""
}

// processesSafe returns a line of output without the characters that hide or reorder text, and keeps its color sequences for the
// view to draw.
func processesSafe(line string) string {
	line = safetext.StripTags(line)
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) || r == 0x200b || r == 0x2060 || r == 0xfeff {
			return -1
		}
		return r
	}, line)
}

// processesApply returns the list after one more stream event.
func processesApply(list processesHeld, event *terminalv1.WatchResponse) processesHeld {
	rows := slices.Clone(list.rows)
	at := func(id string) int {
		return slices.IndexFunc(rows, func(row processesRow) bool { return row.proc.GetId() == id })
	}
	put := func(proc *terminalv1.Process, hidden bool) {
		now := time.Now()
		row := processesRow{proc: proc, hidden: hidden}
		if proc.GetStatus() == "running" {
			row.began = now.Add(-time.Duration(proc.GetUptimeSeconds()) * time.Second)
		} else {
			row.ended = now.Add(-time.Duration(proc.GetSinceExitSeconds()) * time.Second)
			row.began = row.ended.Add(-time.Duration(proc.GetUptimeSeconds()) * time.Second)
		}
		if n := at(proc.GetId()); n >= 0 {
			rows[n] = row
			return
		}
		rows = append(rows, row)
	}
	switch {
	case event.GetStarted() != nil:
		put(event.GetStarted(), false)
	case event.GetEnded() != nil:
		hidden := false
		if n := at(event.GetEnded().GetId()); n >= 0 {
			hidden = rows[n].hidden
		}
		put(event.GetEnded(), hidden)
	case event.GetHidden() != nil:
		put(event.GetHidden(), true)
	case event.GetMoved() != nil:
		hidden := false
		if n := at(event.GetMoved().GetId()); n >= 0 {
			hidden = rows[n].hidden
		}
		put(event.GetMoved(), hidden)
	case event.GetRemoved() != nil:
		if n := at(event.GetRemoved().GetId()); n >= 0 {
			rows = slices.Delete(rows, n, n+1)
		}
	case event.GetListed():
		list.listed = true
	}
	list.rows = rows
	return list
}

// processesOrder returns the processes in the order the view lists them: those that run first, oldest first, then those that ended,
// newest first. By session, the shown session's processes come first, then the others in the order they joined.
func processesOrder(rows []processesRow, bySession bool, shown string) []processesRow {
	out := slices.Clone(rows)
	rank := map[string]int{}
	if bySession {
		rank[shown] = 0
		for _, row := range rows {
			if _, ok := rank[row.proc.GetSessionId()]; !ok {
				rank[row.proc.GetSessionId()] = len(rank) + 1
			}
		}
	}
	slices.SortStableFunc(out, func(a, b processesRow) int {
		if bySession {
			if d := rank[a.proc.GetSessionId()] - rank[b.proc.GetSessionId()]; d != 0 {
				return d
			}
		}
		ra, rb := a.proc.GetStatus() == "running", b.proc.GetStatus() == "running"
		switch {
		case ra && !rb:
			return -1
		case rb && !ra:
			return 1
		case ra:
			return a.began.Compare(b.began)
		}
		return b.ended.Compare(a.ended)
	})
	return out
}

// processesState says how a process does: a few words, its mark's tone, and whether it runs.
func processesState(w *lang.Language, proc *terminalv1.Process) (string, core.Tone, bool) {
	if proc.GetStatus() == "running" {
		return w.T("running"), core.ToneInfo, true
	}
	switch proc.GetCompletionReason() {
	case "killed":
		return w.T("stopped"), core.ToneWarn, false
	case "lost":
		return w.T("lost"), core.ToneError, false
	case "failed_start":
		return w.T("failed to start"), core.ToneError, false
	}
	if proc.GetHasExitCode() && proc.GetExitCode() != 0 {
		return w.T("ended with exit code %d", proc.GetExitCode()), core.ToneError, false
	}
	return w.T("ended"), core.ToneGood, false
}

// processesNote says in one line how a process does and since when.
func processesNote(w *lang.Language, row processesRow) string {
	word, _, live := processesState(w, row.proc)
	if row.proc == nil {
		return ""
	}
	if live && !row.began.IsZero() {
		return w.T("%s, started %s", word, kit.Since(w, row.began))
	}
	if !live && !row.ended.IsZero() {
		return w.T("%s, %s", word, kit.Since(w, row.ended))
	}
	return word
}

// processesExitTone returns an exit code's tone: good for success, an error for anything else.
func processesExitTone(proc *terminalv1.Process) core.Tone {
	switch {
	case !proc.GetHasExitCode():
		return core.ToneInfo
	case proc.GetExitCode() == 0:
		return core.ToneGood
	}
	return core.ToneError
}

// processesSession returns how a session reads as the heading above its processes: this session, its title, or that a process
// runs outside any session.
func processesSession(w *lang.Language, titles map[string]string, id, shown string) string {
	switch {
	case id == "":
		return w.T("Outside a session")
	case id == shown:
		return w.T("This session")
	case titles[id] != "":
		return titles[id]
	}
	return w.T("Session %s", id[:min(len(id), 8)])
}
