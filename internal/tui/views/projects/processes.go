package projects

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// processService returns a client for the background processes.
func processService(env *kit.Env) terminalv1connect.ProcessServiceClient {
	return terminalv1connect.NewProcessServiceClient(env.Conn())
}

// processList is the list of background processes, with running processes first. heard has the time when the client first received
// each process, so that its running time can keep counting.
type processList struct {
	all   []*terminalv1.Process
	heard map[*terminalv1.Process]time.Time
}

// byID returns the process with the given ID, or nil.
func (l *processList) byID(id string) *terminalv1.Process {
	if l != nil {
		for _, p := range l.all {
			if p.GetId() == id {
				return p
			}
		}
	}
	return nil
}

// useProcesses follows a session's background processes. If session is empty, it follows all processes in the profile.
func useProcesses(c *state.Ctx, session string) kit.Query[*processList] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(*processList)) error {
		// The follower keeps the list, so the callback only signals that something changed. Several changes can share one signal.
		woke := make(chan struct{}, 1)
		f := env.Client.FollowProcesses(ctx, &terminalv1.WatchRequest{SessionId: session}, func(*terminalv1.WatchResponse) {
			select {
			case woke <- struct{}{}:
			default:
			}
		}, icebath.FollowOptions{})
		heard := map[*terminalv1.Process]time.Time{}
		for {
			select {
			case <-woke:
				if !f.Listed() {
					continue
				}
				list := &processList{all: slices.Clone(f.Processes()), heard: map[*terminalv1.Process]time.Time{}}
				for _, p := range list.all {
					if list.heard[p] = heard[p]; list.heard[p].IsZero() {
						list.heard[p] = time.Now()
					}
				}
				heard = list.heard
				slices.SortStableFunc(list.all, func(a, b *terminalv1.Process) int {
					switch {
					case running(a) == running(b):
						return 0
					case running(a):
						return -1
					}
					return 1
				})
				emit(list)
			case <-f.Done():
				if ctx.Err() != nil {
					return nil
				}
				return f.Err()
			}
		}
	}, session)
}

// running reports whether a process is running.
func running(p *terminalv1.Process) bool {
	return p.GetStatus() == "running"
}

// processState returns a process's state and its color. A process that somebody stopped shows as stopped, regardless of its exit
// status.
func processState(p *terminalv1.Process) (string, style.Tone) {
	switch {
	case running(p) && p.GetInteractive():
		return kit.T("Running, takes input"), style.Success
	case running(p):
		return kit.T("Running"), style.Success
	}
	switch p.GetCompletionReason() {
	case "killed":
		return kit.T("Stopped"), style.Warning
	case "lost":
		return kit.T("Lost"), style.Warning
	case "failed_start":
		return kit.T("Did not start"), style.Danger
	}
	switch {
	case !p.GetHasExitCode():
		return kit.T("Ended"), style.Neutral
	case p.GetExitCode() == 0:
		return kit.T("Done"), style.Success
	}
	return kit.T("Failed with %d", p.GetExitCode()), style.Danger
}

// ran returns how long a process has been running, or how long it ran before it ended.
func ran(l *processList, p *terminalv1.Process) string {
	d := time.Duration(p.GetUptimeSeconds()) * time.Second
	if heard := l.heard[p]; running(p) && !heard.IsZero() {
		d += time.Since(heard)
	}
	if d < time.Second {
		return kit.T("a moment")
	}
	return kit.Span(d.Truncate(time.Second))
}

// processPlace is the view's starting point, taken from the /processes argument.
type processPlace struct {
	id string // Process ID or the start of an ID. Empty shows the list.
}

// parseProcesses reads the /processes argument: a process ID, or kill with a process ID.
func parseProcesses(arg string) processPlace {
	words := strings.Fields(arg)
	switch {
	case len(words) == 0:
		return processPlace{}
	case words[0] == "kill" && len(words) > 1:
		return processPlace{id: words[1]}
	case words[0] == "kill":
		return processPlace{}
	}
	return processPlace{id: words[0]}
}

// processesView shows the background processes. If its argument is a process ID, it shows that process's page.
var processesView = component.New(func(c *state.Ctx, arg string) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	place, setPlace := state.UseState(c, parseProcesses(arg))
	whole, setWhole := state.UseState(c, false)
	if place.id != "" {
		back := kit.Action{Label: kit.T("All processes"), Key: "b", Do: func() { setPlace(processPlace{}) }}
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, namedProcess(place.id))
	}
	scope := session.ID
	if whole {
		scope = ""
	}
	about := kit.T("Commands that this session and its subagents left running in the background.")
	switch {
	case session.ID == "":
		about = kit.T("The chat has no session yet, so this list shows the background commands from every session in the profile.")
	case whole:
		about = kit.T("Background commands from every session in the profile.")
	}
	toggle := kit.Action{Label: kit.T("Show all sessions"), Key: "v", Hidden: session.ID == "", Do: func() { setWhole(!whole) }}
	if whole {
		toggle.Label = kit.T("Show only this session")
	}
	stop := kit.Action{Label: kit.T("Stop this session's commands"), Key: "x", Tone: style.Danger, Hidden: session.ID == "",
		Confirm: kit.T("Stop all running commands from this session and its subagents? Any unsaved work is lost."),
		Run:     func(ctx context.Context) error { return stopAll(ctx, env, session.ID) }}
	loose := kit.Action{Label: kit.T("Stop commands outside sessions"), Key: "z", Tone: style.Danger, Hidden: scope != "",
		Confirm: kit.T("Stop all running commands in this profile that were started outside a session? Any unsaved work is lost."),
		Run:     func(ctx context.Context) error { return stopAll(ctx, env, "") }}
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{toggle, stop, loose}},
		processTable(scope).Key("list:"+scope))
})

// stopAll stops a session's running processes. If session is empty, it stops the processes that do not belong to a session.
func stopAll(ctx context.Context, env *kit.Env, session string) error {
	answer, err := processService(env).Stop(ctx, &terminalv1.StopRequest{SessionId: session, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	n := answer.GetKilled()
	if n == 0 {
		env.Notify(style.Neutral, kit.T("Nothing was running"), "")
		return nil
	}
	env.Done(kit.N(n, "%d command stopped", "%d commands stopped", n))
	return nil
}

// kill stops one process. A toast shows the result, including when the process had already ended.
func kill(ctx context.Context, env *kit.Env, id string) error {
	answer, err := processService(env).Kill(ctx, &terminalv1.KillRequest{Id: id, RequestId: uuid.NewString()})
	switch {
	case err != nil:
		return err
	case answer.GetStatus() == "killed":
		env.Done(kit.T("Command stopped"))
	case answer.GetStatus() == "already_exited":
		env.Notify(style.Neutral, kit.T("The command had already ended"), answer.GetError())
	default:
		return errors.New(kit.Or(answer.GetError(), kit.T("The command could not be stopped.")))
	}
	return nil
}

// processActions returns the actions for a process.
func processActions(env *kit.Env, p *terminalv1.Process) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Stop"), Key: "d", Tone: style.Danger, Hidden: !running(p),
			Confirm: kit.T("Stop this command? Any unsaved work is lost.\n%s", line(p.GetCommand())),
			Run:     func(ctx context.Context) error { return kill(ctx, env, p.GetId()) }},
		{Label: kit.T("Copy command"), Key: "c", Do: func() { env.Copy(p.GetCommand()) }},
		{Label: kit.T("Open session"), Key: "o", Hidden: p.GetSessionId() == "" || p.GetSessionId() == env.Session().ID,
			Do: func() { env.OpenSession(p.GetSessionId(), p.GetProfile()) }},
		{Label: kit.T("Show folder"), Key: "f", Hidden: p.GetCwd() == "", Do: func() { env.Open("files", p.GetCwd()) }},
	}
}

// useTicks renders the component again every second while a process in the list is running, so that the running times stay current.
func useTicks(c *state.Ctx, l *processList) {
	_, tick := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	every := time.Duration(0)
	if l != nil && slices.ContainsFunc(l.all, running) {
		every = time.Second
	}
	state.UseInterval(c, every, func() { tick(struct{}{}) })
}

// processTable lists a session's processes, or all processes in the profile if session is empty. The latest output from
// the selected process shows below the table.
var processTable = component.New(func(c *state.Ctx, session string) element.Node {
	env := kit.Use(c)
	listed := useProcesses(c, session)
	useTicks(c, listed.Value)
	selected, setSelected := state.UseState(c, "")
	return kit.Load(listed, func(l *processList) element.Node {
		current := l.byID(selected)
		if current == nil && len(l.all) > 0 {
			current = l.all[0]
		}
		var tail element.Node
		if current != nil {
			tail = processTail(current.GetId()).Key("tail:" + current.GetId())
		}
		return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*terminalv1.Process]{
				{Title: kit.T("State"), Width: 21, Text: func(p *terminalv1.Process) string { said, _ := processState(p); return said },
					Tone: func(p *terminalv1.Process) style.Tone { _, tone := processState(p); return tone }},
				{Title: kit.T("Command"), Width: style.Fr(3), Text: (*terminalv1.Process).GetCommand},
				{Title: kit.T("Ran for"), Width: 14, Text: func(p *terminalv1.Process) string { return ran(l, p) }},
			}
			if size.W >= 100 {
				columns = append(columns, kit.Column[*terminalv1.Process]{
					Title: kit.T("Folder"), Width: style.Fr(2), Quiet: true, Text: (*terminalv1.Process).GetCwd,
				})
			}
			return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
				kit.Table(kit.TableProps[*terminalv1.Process]{
					Label: kit.T("Processes"), Items: l.all, Key: (*terminalv1.Process).GetId, Filter: len(l.all) > 8, NoSort: true,
					Empty:    kit.T("No commands are running in the background. The agent uses background commands for long-running work, such as a server or a build."),
					Selected: state.Bind(selected, setSelected), Columns: columns,
					OnOpen:  func(p *terminalv1.Process) { openProcess(env, p) },
					Actions: func(p *terminalv1.Process) []kit.Action { return processActions(env, p) },
				}),
				tail,
			)
		})
	})
})

// openProcess opens a process's page.
func openProcess(env *kit.Env, p *terminalv1.Process) {
	env.Push(line(p.GetCommand()), processPage(p.GetId()))
}

// tailRows is the number of output lines to show below the table.
const tailRows = 6

// processTail shows the last lines that a process has written. It refreshes every two seconds while the process is running.
var processTail = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*terminalv1.ListResponse, error) {
		return processService(env).List(ctx, &terminalv1.ListRequest{Id: id})
	}, id)
	var p *terminalv1.Process
	if all := read.Value.GetProcesses(); len(all) > 0 {
		p = all[0]
	}
	every := time.Duration(0)
	if running(p) {
		every = 2 * time.Second
	}
	state.UseInterval(c, every, read.Reload)
	out := newOutput(tailRows)
	out.write(strings.TrimRight(p.GetOutputTail(), "\r\n"))
	content := out.lines
	if strings.TrimSpace(p.GetOutputTail()) == "" {
		content = []string{kit.T("There is no output yet.")}
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		kit.Quiet(kit.T("Latest output. Press Enter to see everything.")),
		component.Stream(component.StreamProps{
			Props: component.Props{Label: kit.T("Latest output"), TabIndex: -1, Style: style.Style{Height: tailRows}}, Content: content, ANSI: true,
		}),
	)
})

// namedProcess shows the page for a process ID or the start of an ID.
var namedProcess = component.New(func(c *state.Ctx, ref string) element.Node {
	env := kit.Use(c)
	found := kit.UseQuery(c, func(ctx context.Context) (*terminalv1.ListResponse, error) {
		answer, err := processService(env).List(ctx, &terminalv1.ListRequest{Id: ref})
		if err != nil || len(answer.GetProcesses()) > 0 || strings.HasPrefix(ref, "proc_") {
			return answer, err
		}
		// Users may leave out the prefix that all IDs share.
		return processService(env).List(ctx, &terminalv1.ListRequest{Id: "proc_" + ref})
	}, ref)
	return kit.Load(found, func(r *terminalv1.ListResponse) element.Node {
		if len(r.GetProcesses()) != 1 {
			return kit.Empty(kit.T("The ID \"%s\" does not match exactly one background command.", ref))
		}
		return processPage(r.GetProcesses()[0].GetId())
	})
})

// output is a process's output as terminal lines. The lines are never wrapped.
type output struct {
	lines   []string
	most    int  // Maximum number of lines to keep
	fresh   bool // The next text replaces the last line, because a carriage return came before it
	dropped bool // Earlier lines were dropped
}

func newOutput(most int) *output {
	return &output{lines: []string{""}, most: most}
}

// write adds a piece of output, which may end in the middle of a line.
func (o *output) write(text string) {
	for text != "" {
		i := strings.IndexAny(text, "\r\n")
		if i < 0 {
			o.put(text)
			break
		}
		o.put(text[:i])
		if text[i] == '\n' {
			o.lines, o.fresh = append(o.lines, ""), false
		} else {
			o.fresh = true
		}
		text = text[i+1:]
	}
	if over := len(o.lines) - o.most; over > 0 {
		o.lines, o.dropped = slices.Clone(o.lines[over:]), true
	}
}

// put adds text to the last line, or replaces the line after a carriage return.
func (o *output) put(text string) {
	if text == "" {
		return
	}
	last := len(o.lines) - 1
	if o.fresh {
		o.lines[last], o.fresh = "", false
	}
	o.lines[last] += strings.ReplaceAll(text, "\t", "    ")
}

// outputMost is the maximum number of output lines that a process's page keeps.
const outputMost = 10_000

// followed is the output that the page has received from a process so far.
type followed struct {
	lines  []string
	cut    bool                // Earlier output is missing
	closed *terminalv1.Process // The process's final state
	hidden bool                // The agent asked to stop showing the output
}

// useOutput follows a process's output from the start. It stops when the process ends or when the agent asks to hide the output.
func useOutput(c *state.Ctx, id string) kit.Query[*followed] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(*followed)) error {
		out, cut := newOutput(outputMost), false
		f := env.Client.FollowProcess(ctx, &terminalv1.FollowRequest{Id: id}, func(piece icebath.ProcessOutput) {
			if piece.Over {
				out, cut = newOutput(outputMost), false
			}
			out.write(piece.Text)
			cut = cut || piece.Truncated
			emit(&followed{lines: slices.Clone(out.lines), cut: cut || out.dropped, closed: piece.Closed, hidden: piece.Hidden != nil})
		}, icebath.FollowOptions{})
		err := f.Wait()
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, id)
}

// processPage is a process's page: its details, its live output, and an input line if the process accepts input.
var processPage = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	listed := useProcesses(c, "")
	useTicks(c, listed.Value)
	shown := useOutput(c, id)
	read := kit.UseQuery(c, func(ctx context.Context) (*terminalv1.ListResponse, error) {
		return processService(env).List(ctx, &terminalv1.ListRequest{Id: id})
	}, id)
	// The list has the process's current state. After the process leaves the list, use its final state or its state from when the page
	// opened.
	p := listed.Value.byID(id)
	if out := shown.Value; out != nil && out.closed != nil {
		p = out.closed
	}
	if p == nil && len(read.Value.GetProcesses()) > 0 {
		p = read.Value.GetProcesses()[0]
	}
	if p == nil {
		switch {
		case read.Err != nil:
			return kit.Failed(read.Err, read.Reload)
		case read.Loaded:
			return kit.Empty(kit.T("The server does not know this command anymore."))
		}
		return kit.Loading("")
	}
	return processBody(processBodyProps{process: p, list: listed.Value, output: shown})
})

// processBodyProps are processBody's props.
type processBodyProps struct {
	process *terminalv1.Process
	list    *processList
	output  kit.Query[*followed]
}

var processBody = component.New(func(c *state.Ctx, props processBodyProps) element.Node {
	env, p := kit.Use(c), props.process
	out := props.output.Value
	if out == nil {
		out = &followed{}
	}
	said, tone := processState(p)
	list := props.list
	if list == nil {
		list = &processList{}
	}
	var above element.Node
	switch {
	case props.output.Err != nil:
		above = kit.Banner(style.Danger, kit.Said(props.output.Err))
	case out.hidden:
		above = kit.Banner(style.Neutral, kit.T("The agent closed this output. The command is still running, and \"Follow again\" shows the output again."))
	case out.cut:
		above = kit.Banner(style.Neutral, kit.T("The output is too long to keep completely, so its beginning is missing."))
	}
	var input element.Node
	if running(p) && p.GetInteractive() {
		input = processInput(p.GetId())
	}
	pid := ""
	if p.GetPid() > 0 {
		pid = strconv.Itoa(int(p.GetPid()))
	}
	actions := append([]kit.Action{
		{Label: kit.T("Follow again"), Key: "r", Hidden: !out.hidden && props.output.Err == nil, Primary: true, Do: props.output.Reload},
	}, processActions(env, p)...)
	content := out.lines
	if len(content) == 0 || len(content) == 1 && content[0] == "" {
		content = []string{kit.T("There is no output yet.")}
	}
	return kit.Body(kit.BodyProps{Actions: actions, Group: kit.T("Process")},
		kit.Facts(
			kit.Fact{Label: kit.T("Command"), Value: p.GetCommand()},
			kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
			kit.Fact{Label: kit.T("Ran for"), Value: ran(list, p)},
			kit.Fact{Label: kit.T("Folder"), Value: p.GetCwd()},
			kit.Fact{Label: kit.T("ID"), Value: joined(p.GetId(), pid), Hint: kit.T("The agent's ID for this command, followed by the operating system's process ID.")},
		),
		above,
		component.Stream(component.StreamProps{
			Props: component.Props{Label: kit.T("Output"), Style: kit.Fill}, Content: content, ANSI: true, Search: component.Filter{Show: true},
		}),
		input,
	)
})

// processInput is the input line for a process.
var processInput = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	text, setText := state.UseState(c, "")
	send := func(request *terminalv1.InputRequest) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			request.Id, request.RequestId = id, uuid.NewString()
			answer, err := processService(env).Input(ctx, request)
			switch {
			case err != nil:
				return err
			case answer.GetStatus() != "ok":
				return errors.New(kit.Or(answer.GetError(), kit.T("The command did not accept the text.")))
			}
			return nil
		}
	}
	enter := func() {
		typed := text
		setText("")
		env.Go(kit.T("Send input to the command"), send(&terminalv1.InputRequest{Text: typed, Enter: true}))
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		component.Input(component.InputProps{TextField: component.TextField{
			Field:       component.Field[string]{Props: component.Props{Label: kit.T("Command input")}, Value: state.Bind(text, setText)},
			Placeholder: kit.T("Type text and press Enter to send it"),
			OnSubmit:    func(string) { enter() },
		}}),
		kit.Buttons(
			kit.Action{Label: kit.T("Send"), Primary: true, Do: enter},
			kit.Action{Label: kit.T("Send without Enter"), Disabled: text == "", Do: func() {
				typed := text
				setText("")
				env.Go(kit.T("Send input to the command"), send(&terminalv1.InputRequest{Text: typed}))
			}},
			kit.Action{Label: kit.T("Interrupt"), Run: send(&terminalv1.InputRequest{Text: "\x03"})},
			kit.Action{Label: kit.T("End input"), Confirm: kit.T("End the command's input? The command cannot read anything after that, and many commands then exit."),
				Run: func(ctx context.Context) error {
					setText("")
					return send(&terminalv1.InputRequest{Text: text, End: true})(ctx)
				}},
		),
	)
})
