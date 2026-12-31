package running

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// process is a background process with when it started, or when it ended once it did.
type process struct {
	*terminalv1.Process
	at time.Time
}

func (p process) running() bool { return p.GetStatus() == "running" }

// age is how long a process has run, or ran.
func (p process) age() time.Duration {
	if p.running() {
		return time.Since(p.at)
	}
	return time.Duration(p.GetUptimeSeconds()) * time.Second
}

// watched is the follower of the process list with what it handed over last. The server tells how long a process has run only when
// something about it changes, so the start is worked out as the news arrives.
type watched struct {
	*icebath.ProcessesFollower
	last []process
}

// read returns the processes as the list shows them.
func (w *watched) read() []process {
	w.last = arrange(w.last, w.Processes(), time.Now())
	return w.last
}

// arrange returns the processes the server told of, each chat's together. At first the chats with something running come first, and in
// each chat what runs comes before what ended. From then on every process keeps its place, so the one a person looks at stays where it is
// when it ends, and a new one goes to the end of its chat.
func arrange(last []process, told []*terminalv1.Process, now time.Time) []process {
	var all []process
	for _, t := range told {
		at := slices.IndexFunc(last, func(p process) bool { return p.GetId() == t.GetId() })
		if at >= 0 && last[at].Process == t {
			all = append(all, last[at])
			continue
		}
		p := process{t, now.Add(-time.Duration(t.GetUptimeSeconds()) * time.Second)}
		if !p.running() {
			p.at = now.Add(-time.Duration(t.GetSinceExitSeconds()) * time.Second)
		}
		all = append(all, p)
	}
	place := func(p process) int {
		if at := slices.IndexFunc(last, func(q process) bool { return q.GetId() == p.GetId() }); at >= 0 {
			return at
		}
		return len(last)
	}
	slices.SortStableFunc(all, func(a, b process) int {
		if at := cmp.Compare(place(a), place(b)); at != 0 {
			return at
		}
		switch {
		case a.running() != b.running() && a.running():
			return -1
		case a.running() != b.running():
			return 1
		case a.running():
			return a.at.Compare(b.at)
		}
		return b.at.Compare(a.at)
	})
	var chats []string
	for _, p := range all {
		if !slices.Contains(chats, p.GetSessionId()) {
			chats = append(chats, p.GetSessionId())
		}
	}
	slices.SortStableFunc(all, func(a, b process) int {
		return slices.Index(chats, a.GetSessionId()) - slices.Index(chats, b.GetSessionId())
	})
	return all
}

const nameMost = 160

// nameOf is the command of a process on one line.
func nameOf(p *terminalv1.Process) string {
	return text.Truncate(strings.Join(strings.Fields(safetext.CleanText(p.GetCommand())), " "), nameMost, "...")
}

// row says how a process is doing. One that was killed reads as stopped, whatever its exit status.
func (p process) row(words *lang.Language) ui.Row {
	r := ui.Row{Name: nameOf(p.Process), State: ui.Off}
	switch {
	case p.running():
		r.State, r.Status = ui.Good, "running "+span(words, p.age())
	case p.GetCompletionReason() == "killed":
		r.Status = "stopped"
	case p.GetCompletionReason() == "lost":
		r.State, r.Status = ui.Attention, "lost"
	case p.GetCompletionReason() == "failed_start":
		r.State, r.Status = ui.Failed, "did not start"
	case p.GetHasExitCode() && p.GetExitCode() != 0:
		r.State, r.Status = ui.Failed, fmt.Sprintf("exit code %d", p.GetExitCode())
	default:
		r.Status = "ended"
	}
	return r
}

const outside = "Outside any chat"

// chatsOf names the chat of each process. Chats with the same title get their IDs added, so their processes stay apart.
func chatsOf(all []process, titles map[string]string) map[string]string {
	names, holds := map[string]string{"": outside}, map[string]string{}
	for _, p := range all {
		id := p.GetSessionId()
		if names[id] != "" {
			continue
		}
		name := cmp.Or(titles[id], id)
		if other, taken := holds[name]; taken && other != id {
			name += " (" + id + ")"
		}
		names[id], holds[name] = name, id
	}
	return names
}

// one is what stopping a single process works on.
type one struct{ id, profile, name string }

// many is what stopping several processes works on: those of a chat, or every one.
type many struct {
	chat string
	all  bool
}

type processesProps struct{ services func() }

// processes is the part with the processes the agent started, and the output of the one that is selected.
var processes = component.New(func(c *state.Ctx, p processesProps) element.Node {
	words, nav, here, program := link.Words(c), state.Use(c, shell.Current), state.Use(c, ui.Here), state.Use(c, app.Current)
	list := link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *watched {
		return &watched{w.FollowProcesses(ctx, &terminalv1.WatchRequest{}, func(*terminalv1.WatchResponse) { changed() }, opts), nil}
	}, (*watched).read)
	all, _ := list.Value()

	// The running sessions carry their titles, and the server is asked for the rest.
	live := state.Use(c, state.Use(c, link.Current).Ongoing())
	titles := map[string]string{}
	for _, s := range live {
		titles[s.GetSessionId()] = s.GetTitle()
	}
	var unknown []string
	for _, p := range all {
		if id := p.GetSessionId(); id != "" && titles[id] == "" && !slices.Contains(unknown, id) {
			unknown = append(unknown, id)
		}
	}
	slices.Sort(unknown)
	stored := link.Load(c, func(ctx context.Context, conn link.Conn) (map[string]string, error) {
		found := map[string]string{}
		for _, id := range unknown {
			// A chat that was deleted keeps its processes, which then stand under its ID.
			answer, err := sessionsv1connect.NewSessionServiceClient(conn).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: id})
			if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
				return nil, err
			}
			found[id] = answer.GetSession().GetTitle()
		}
		return found, nil
	}, strings.Join(unknown, " ")).On(c, link.TopicSessions)
	known, _ := stored.Value()
	for id, title := range known {
		titles[id] = cmp.Or(titles[id], title)
	}
	chats := chatsOf(all, titles)

	// within returns the running processes that a stop of several is about.
	within := func(m many) []process {
		var some []process
		for _, p := range all {
			if p.running() && (m.all || p.GetSessionId() == m.chat) {
				some = append(some, p)
			}
		}
		return some
	}
	kill := link.Do(c, link.Act[one]{Name: "Stop the process",
		Ask: func(p one) *link.Question {
			return &link.Question{Title: "Stop this process?", Text: p.name + "\nIt ends at once, with everything it started.", Yes: "Stop it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, p one) (link.Outcome, error) {
			done, err := terminalv1connect.NewProcessServiceClient(conn).Kill(ctx, &terminalv1.KillRequest{Id: p.id, Profile: p.profile, RequestId: rand.Text()})
			switch done.GetStatus() {
			case "killed":
				return link.Outcome{}, err
			case "already_exited":
				return link.Outcome{Tone: link.Note, Said: "It had ended already."}, err
			}
			return link.Judge(false, done.GetError(), ""), err
		}})
	copied := link.Do(c, link.Act[string]{Name: "Copy the command", Call: func(_ context.Context, _ link.Conn, command string) (link.Outcome, error) {
		if err := program.Clipboard().Write(command); err != nil {
			return link.Outcome{Tone: link.Warned, Said: "The terminal does not let programs use the clipboard, so the command stays inside this window."}, nil
		}
		return link.Did("The whole command is on the clipboard."), nil
	}})
	var halt link.Doing[many, int]
	halt = link.Task(c, link.Job[many, int]{Name: "Stop processes",
		Done: func(many, link.Outcome) { halt.Clear() }, // The next run counts from nothing.
		Ask: func(m many) *link.Question {
			some := within(m)
			names := make([]string, len(some))
			for i, p := range some {
				names[i] = text.Truncate(p.GetCommand(), 60, "...")
			}
			q := link.Question{Title: words.N(len(some), "Stop the one process that runs?", "Stop all %d processes?", len(some)), Text: listing(names), Yes: "Stop them", Danger: true}
			if !m.all {
				q.Title = words.N(len(some), "Stop the process of this chat?", "Stop the %d processes of this chat?", len(some))
				q.Text += "\nProcesses of the chat's subagents stop with them."
			}
			return &q
		},
		Run: func(ctx context.Context, w *icebath.Client, m many, tell func(int)) (link.Outcome, error) {
			return stop(ctx, link.ConnOf(ctx, w), words, within(m), tell)
		}})

	drafts, listed := state.UseRef(c, map[string]string{}), state.UseRef[*element.Host](c, nil)
	side, full := grip{state.UseRef(c, component.TextHandle{}), state.UseRef[*element.Host](c, nil)}, grip{state.UseRef(c, component.TextHandle{}), state.UseRef[*element.Host](c, nil)}
	was := state.UseRef(c, "")
	state.UseEffect(c, func() state.Cleanup {
		if here.Item == "" && was.Current != "" {
			listed.Current.Focus() // The person comes back from a process that had the page to itself.
		}
		was.Current = here.Item
		return nil
	}, state.On(here.Item))
	youngest := time.Duration(-1)
	for _, p := range all {
		if p.running() && (youngest < 0 || p.age() < youngest) {
			youngest = p.age()
		}
	}
	useClock(c, youngest)

	running := within(many{all: true})
	stopAll := ui.Do("Stop all", "a", halt, many{all: true})
	var bar []element.Node
	if len(all) > 0 {
		said := words.N(len(running), "1 process runs", "%d processes run", len(running))
		if ended := len(all) - len(running); ended > 0 {
			said += words.N(ended, ", 1 ended", ", %d ended", ended)
		}
		bar = append(bar, ui.Quiet(said))
	}
	var pageCommands []ui.Command
	if len(running) > 0 {
		pageCommands = append(pageCommands, stopAll)
		bar = append(bar, ui.Button(stopAll, false))
	}
	if halt.Pending() && halt.State() > 0 {
		bar = append(bar, component.Spinner(component.SpinnerProps{Label: words.N(halt.State(), "1 stopped", "%d stopped", halt.State())}))
	}
	var trouble element.Node
	if err := stored.Err(); err != nil {
		trouble = ui.Status(ui.Attention, "The titles of the chats could not be read, so their IDs show. "+link.Sentence(err))
	}

	// commands are what a process takes, where g holds the pane that shows it. Beside the list, the pane can take the whole page.
	commands := func(p process, g grip, beside bool) []ui.Command {
		reach := func(input bool) func() {
			return func() {
				if !g.focus(input) {
					here.Open(p.GetId(), nameOf(p.Process))
				}
			}
		}
		var some []ui.Command
		if p.running() && p.GetInteractive() {
			some = append(some, ui.Can("Type", "i", reach(true)))
		}
		some = append(some, ui.Can("Output", "o", reach(false)))
		if beside {
			some = append(some, ui.Can("Full width", "w", func() { here.Open(p.GetId(), nameOf(p.Process)) }))
		}
		if p.running() {
			some = append(some, ui.Do("Stop", "x", kill, one{p.GetId(), p.GetProfile(), nameOf(p.Process)}))
			if mine := within(many{chat: p.GetSessionId()}); p.GetSessionId() != "" && len(mine) > 1 {
				some = append(some, ui.Do("Stop this chat's", "shift+x", halt, many{chat: p.GetSessionId()}))
			}
		}
		if whole := safetext.CleanText(p.GetCommand()); whole != nameOf(p.Process) {
			some = append(some, ui.Do("Copy the command", "y", copied, whole)) // The page shows it on one line, cut when it is long.
		}
		if p.GetSessionId() != "" && hasChat(nav.Registry()) {
			some = append(some, ui.Can("Open the chat", "c", func() { nav.Chat(p.GetProfile(), p.GetSessionId()) }))
		}
		return some
	}
	if slices.ContainsFunc(all, func(p process) bool { return p.GetId() == here.Item }) {
		bar = nil // The page is about one process.
	}
	browse := ui.Show(list, func(all []process) element.Node {
		var opened element.Node
		if at := slices.IndexFunc(all, func(p process) bool { return p.GetId() == here.Item }); at >= 0 {
			p := all[at]
			opened = whole(wholeProps{process: p, row: p.row(words), commands: commands(p, full, false), page: pageCommands,
				pane: paneProps{Process: p.Process, words: words, grip: full, drafts: drafts, whole: true}})
		}
		return component.Col(component.Props{Style: ui.Fill}, opened, element.Activity(opened == nil, ui.Browse(ui.Browser[process]{
			Label: "Processes", Items: all, Page: pageCommands,
			Key:      func(p process) string { return p.GetId() },
			Row:      func(p process) ui.Row { return p.row(words) },
			Text:     func(p process) string { return p.GetId() + " " + p.GetCommand() + " " + chats[p.GetSessionId()] },
			Group:    func(p process) string { return chats[p.GetSessionId()] },
			Commands: func(p process) []ui.Command { return commands(p, side, true) },
			Detail: func(p process) element.Node {
				return pane(paneProps{Process: p.Process, words: words, grip: side, drafts: drafts, list: listed})
			},
			Empty: ui.Empty("No background processes", "Commands that the agent leaves running, such as a development server, show here with their output.",
				ui.Can("Show the server's own services", "v", func() { here.Come(); p.services() }))})))
	})
	return component.Col(ui.Filling(component.Props{OnFocus: func(ev *event.FocusEvent) {
		if ev.Target.Role() == "listbox" {
			listed.Current = ev.Target
		}
	}}), ui.Page(bar, trouble, browse))
})

type wholeProps struct {
	process
	row      ui.Row
	commands []ui.Command // What the process takes.
	page     []ui.Command // What all of them take, as keys alone.
	pane     paneProps
}

// whole is a process on the whole page, which Esc closes.
var whole = component.New(func(c *state.Ctx, p wholeProps) element.Node {
	ui.UseCommands(c, slices.Concat(p.commands, p.page)...)
	return component.Col(ui.Filling(component.Props{Key: p.GetId(), Gap: 1}),
		component.Row(component.Props{ColumnGap: 2, FlexShrink: style.Off, FlexWrap: style.On}, ui.Title(p.row.Name), ui.Status(p.row.State, p.row.Status)),
		ui.Buttons(false, p.commands...), pane(p.pane))
})

func hasChat(r *shell.Registry) bool {
	return slices.ContainsFunc(r.Places(), func(p shell.Place) bool {
		return slices.ContainsFunc(p.Pages, func(page shell.Page) bool { return page.Console })
	})
}

// listing writes the first few names one a line, and how many more there are.
func listing(names []string) string {
	const most = 6
	if len(names) > most {
		names = append(slices.Clone(names[:most]), fmt.Sprintf("and %d more", len(names)-most))
	}
	return strings.Join(names, "\n")
}

// stop stops processes: those of each chat with one call, and those outside any chat one by one. It then asks for each process by itself,
// which finds the ones that still run, and names them.
func stop(ctx context.Context, conn link.Conn, words *lang.Language, some []process, tell func(int)) (link.Outcome, error) {
	client := terminalv1connect.NewProcessServiceClient(conn)
	stopped, asked := 0, map[string]bool{"": true}
	var failed []string
	for _, p := range some {
		if asked[p.GetSessionId()] {
			continue
		}
		asked[p.GetSessionId()] = true
		done, err := client.Stop(ctx, &terminalv1.StopRequest{SessionId: p.GetSessionId(), Profile: p.GetProfile(), RequestId: rand.Text()})
		if err != nil {
			failed = append(failed, link.Sentence(err))
			continue
		}
		stopped += int(done.GetKilled())
		tell(stopped)
	}
	for _, p := range some {
		done, err := client.Kill(ctx, &terminalv1.KillRequest{Id: p.GetId(), Profile: p.GetProfile(), RequestId: rand.Text()})
		switch {
		case err != nil:
			failed = append(failed, nameOf(p.Process)+": "+link.Sentence(err))
		case done.GetStatus() == "killed":
			stopped++
			tell(stopped)
		case done.GetStatus() == "error":
			failed = append(failed, nameOf(p.Process)+": "+done.GetError())
		}
	}
	said := words.N(stopped, "Stopped 1 process.", "Stopped %d processes.", stopped)
	switch {
	case len(failed) == 0:
		return link.Did(said), nil
	case stopped == 0:
		return link.Outcome{Tone: link.Broke, Said: "Nothing was stopped.", Detail: strings.Join(failed, "\n")}, nil
	}
	return link.Outcome{Tone: link.Warned, Said: said + " These could not be stopped:", Detail: strings.Join(failed, "\n")}, nil
}

// about is the short line of facts over the output of a process.
func about(words *lang.Language, p *terminalv1.Process) string {
	parts := []string{safetext.CleanText(p.GetCwd()), fmt.Sprintf("process %d", p.GetPid())}
	if p.GetStatus() != "running" {
		parts = append(parts, "ran for "+span(words, time.Duration(p.GetUptimeSeconds())*time.Second))
	}
	if p.GetInteractive() {
		parts = append(parts, "shown as plain text")
	}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" || s == "process 0" }), ", ")
}

var line = style.Merge(ui.Line, style.Style{FlexShrink: style.Off})
