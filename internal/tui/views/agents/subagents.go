package agents

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the subagents view.
const (
	tabRunning   = "running"
	tabReply     = "reply"
	tabSaved     = "saved"
	tabWorktrees = "worktrees"
)

// subagentsAt is the user's place in the subagents view.
type subagentsAt struct {
	*desk
	saved *savedAt
	tree  *state.Store[treeRef] // The saved subagents to show instead of the tabs
}

// newSubagentsAt reads the /agents argument, or the /replay argument after the word replay. The latter is a reply's position
// counted back from the last, "last", "list", "all", or "load" with a saved file's path.
func newSubagentsAt(arg string) *subagentsAt {
	at := &subagentsAt{desk: newDesk(tabRunning), saved: newSavedAt(), tree: state.NewStore(treeRef{})}
	words := strings.TrimSpace(arg)
	verb, rest, _ := strings.Cut(words, " ")
	rest = strings.TrimSpace(rest)
	if !strings.EqualFold(verb, "replay") {
		return at
	}
	at.tab.Set(tabSaved)
	lower := strings.ToLower(rest)
	switch {
	case lower == "list" || lower == "ls":
	case lower == "all" || lower == "list all" || lower == "ls all":
		at.saved.every.Set(true)
	case lower == "load" || strings.HasPrefix(lower, "load "):
		if path := strings.TrimSpace(rest[len("load"):]); path != "" {
			at.tree.Set(treeRef{path: path})
		}
	default:
		place, err := strconv.Atoi(rest)
		if err != nil {
			place = 1
		}
		at.tree.Set(treeRef{place: place})
	}
	return at
}

// useSubagents returns a session's subagents and keeps them current.
func useSubagents(c *state.Ctx, s kit.Session, mark int64) kit.Query[*agentv1.SubagentsResponse] {
	env := kit.Use(c)
	return kit.UseQuery(c, func(ctx context.Context) (*agentv1.SubagentsResponse, error) {
		if s.ID == "" {
			return nil, nil
		}
		return service(env).Subagents(ctx, &agentv1.SubagentsRequest{SessionId: s.ID, Profile: s.Profile})
	}, s.ID, s.Profile, mark)
}

// subagents is the view for subagents. Its tabs show the running subagents, the latest reply's subagents, the subagents saved from
// earlier replies, and the worktrees.
var subagents = component.New(func(c *state.Ctx, at *subagentsAt) element.Node {
	env, s := kit.Use(c), kit.UseSession(c)
	beat := usePulse(c, s)
	listed := useSubagents(c, s, beat.agents)
	if tree := state.Use(c, at.tree); tree != (treeRef{}) {
		return treePage(treeProps{session: s, ref: tree, back: func() { at.tree.Set(treeRef{}) }})
	}
	if s.ID == "" {
		return kit.Body(kit.BodyProps{Actions: []kit.Action{loadAction(env, s)}}, nobody(env))
	}
	r := listed.Value
	return kit.Body(kit.BodyProps{}, tabs(tabsProps{at: at.tab, all: []kit.Tab{
		{ID: tabRunning, Label: kit.T("Running"), Badge: count(len(r.GetSubagents()) + len(r.GetWaiting())),
			Content: running(runningProps{at: at.desk, session: s, listed: listed})},
		{ID: tabReply, Label: kit.T("Latest reply"), Badge: count(len(r.GetCurrent().GetSubagents())),
			Content: latestReply(runningProps{at: at.desk, session: s, listed: listed})},
		{ID: tabSaved, Label: kit.T("Earlier replies"), Content: saved(savedProps{at: at, session: s, mark: beat.agents})},
		{ID: tabWorktrees, Label: kit.T("Worktrees"), Content: worktrees(worktreesProps{at: at.desk, session: s, mark: beat.agents})},
	}}))
})

// runningProps are the props for the tabs that show the session's current subagents.
type runningProps struct {
	at      *desk
	session kit.Session
	listed  kit.Query[*agentv1.SubagentsResponse]
}

// running lists the running and queued subagents, the interrupted subagents that the server will resume, and the subagents that
// failed in the background.
var running = component.New(func(c *state.Ctx, props runningProps) element.Node {
	env, s := kit.Use(c), props.session
	r := props.listed.Value
	pause := func(on bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := service(env).Pause(ctx, &agentv1.PauseRequest{SessionId: s.ID, Profile: s.Profile, Paused: on})
			if err != nil {
				return err
			}
			props.listed.Reload()
			if answer.GetPaused() {
				env.Notify(style.Warning, kit.T("New subagents are paused"), kit.T("Running subagents continue. New subagents start when you allow them again."))
			} else {
				env.Done(kit.T("New subagents start again"))
			}
			return nil
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Pause new subagents"), Key: "p", Hidden: r.GetPaused(), Disabled: r == nil, Run: pause(true)},
		{Label: kit.T("Allow new subagents"), Key: "p", Primary: true, Hidden: !r.GetPaused(), Run: pause(false)},
		{Label: kit.T("Steer everyone"), Key: "m", Do: func() { steer(env, s, "", "") }},
		{Label: kit.T("Reload"), Key: "r", Do: props.listed.Reload},
	}}, kit.Load(props.listed, func(r *agentv1.SubagentsResponse) element.Node {
		standing := kit.Quiet(kit.T("New subagents may start. Up to %s can run at a time, nested up to %s levels deep.",
			kit.Number(r.GetMaxConcurrentChildren()), kit.Number(r.GetMaxSpawnDepth())))
		if r.GetPaused() {
			standing = kit.Banner(style.Warning, kit.T("New subagents are paused until you allow them again."))
		}
		return column(standing,
			focused(liveTable(liveProps{at: props.at, session: s, live: r.GetSubagents()})),
			waitingTable(waitingProps{at: props.at, session: s, waiting: r.GetWaiting(), reload: props.listed.Reload}),
			failedTable(failedProps{at: props.at, failed: r.GetFailed()}),
		)
	}))
})

// liveProps are the props for liveTable.
type liveProps struct {
	at      *desk
	session kit.Session
	live    []*agentv1.LiveSubagent
}

// liveTable shows the running and queued subagents.
var liveTable = component.New(func(c *state.Ctx, props liveProps) element.Node {
	env := kit.Use(c)
	// The elapsed times in the table have to update even when nothing else changes.
	_, tick := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	state.UseInterval(c, 5*time.Second, func() { tick(struct{}{}) })
	selected := useRow(c, props.at.row(tabRunning), keysOf(props.live, (*agentv1.LiveSubagent).GetId))
	open := func(a *agentv1.LiveSubagent) {
		env.Push(kit.Or(line(a.GetGoal()), kit.T("Subagent")), subagentPage(subagentProps{session: props.session, id: a.GetId()}))
	}
	return component.Responsive(component.Props{Key: "live", Style: kit.Fill}, func(size style.Size) element.Node {
		columns := []kit.Column[*agentv1.LiveSubagent]{
			{Title: kit.T("Goal"), Width: style.Fr(3), Text: func(a *agentv1.LiveSubagent) string {
				return strings.Repeat("  ", int(a.GetDepth())) + line(a.GetGoal())
			}},
			{Title: kit.T("State"), Width: 17, Text: func(a *agentv1.LiveSubagent) string { said, _ := statusOf(a.GetStatus()); return said },
				Tone: func(a *agentv1.LiveSubagent) style.Tone { _, tone := statusOf(a.GetStatus()); return tone }},
			{Title: kit.T("Activity"), Width: style.Fr(2), Quiet: true, Text: (*agentv1.LiveSubagent).GetLastTool},
			{Title: kit.T("Tools"), Width: 6, Align: style.End, Text: func(a *agentv1.LiveSubagent) string { return kit.Number(a.GetToolCount()) }},
			{Title: kit.T("Started"), Width: 16, Quiet: true, Text: func(a *agentv1.LiveSubagent) string { return ago(a.GetStarted()) }},
		}
		if size.W >= 110 {
			columns = append(columns, kit.Column[*agentv1.LiveSubagent]{Title: kit.T("Model"), Width: style.Fr(1), Quiet: true,
				Text: (*agentv1.LiveSubagent).GetModel})
		}
		return kit.Table(kit.TableProps[*agentv1.LiveSubagent]{
			Label: kit.T("Running subagents"), Items: props.live, Key: (*agentv1.LiveSubagent).GetId, Selected: selected, NoSort: true,
			Empty: kit.T("No subagents are running. The agent starts subagents to delegate parts of its work."), Columns: columns, OnOpen: open,
			Actions: func(a *agentv1.LiveSubagent) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Watch"), Key: "w", Do: func() { open(a) }},
					{Label: kit.T("Steer"), Key: "s", Disabled: !a.GetSteering(), Do: func() { steer(env, props.session, a.GetId(), a.GetGoal()) }},
					stopAction(env, props.session, a.GetId(), a.GetGoal(), nil),
				}
			},
		})
	})
})

// steer asks for a message that a subagent reads at its next step. Without a subagent ID, the agent and all its running subagents
// read it.
func steer(env *kit.Env, s kit.Session, id, goal string) {
	title, hint := kit.T("Steer everyone"), kit.T("The agent and each of its running subagents read this at their next step.")
	if id != "" {
		title, hint = kit.T("Steer the subagent"), kit.T("The subagent working on \"%s\" reads this at its next step.", line(goal))
	}
	env.Prompt(kit.Prompt{
		Title: title, Label: kit.T("Message"), Hint: hint, Lines: true, Yes: kit.T("Steer"),
		Submit: func(ctx context.Context, text string) error {
			answer, err := service(env).Steer(ctx, &agentv1.SteerRequest{
				SessionId: s.ID, Profile: s.Profile, SubagentId: id, Text: text, RequestId: newRequest(),
			})
			if err != nil {
				return err
			}
			if !answer.GetQueued() {
				return errors.New(kit.Or(answer.GetReason(), kit.T("The agent and its subagents are not running, so the message was not sent.")))
			}
			env.Notify(style.Success, kit.T("Message accepted"), kit.T("It is read at the next step. The queue shows it until then."))
			return nil
		},
	})
}

// stopAction stops a running subagent, or prevents an interrupted subagent from being resumed.
func stopAction(env *kit.Env, s kit.Session, id, goal string, after func()) kit.Action {
	return kit.Action{
		Label: kit.T("Stop"), Key: "x", Tone: style.Danger,
		Confirm: kit.T("Stop the subagent working on \"%s\"? Its running tools are canceled, and any unreported work is lost.", line(goal)),
		Run: func(ctx context.Context) error {
			answer, err := service(env).Interrupt(ctx, &agentv1.InterruptRequest{
				SessionId: s.ID, Profile: s.Profile, SubagentId: id, RequestId: newRequest(),
			})
			if err != nil {
				return err
			}
			if after != nil {
				after()
			}
			switch answer.GetOutcome() {
			case "interrupt_requested":
				env.Notify(style.Success, kit.T("Stopping the subagent"), kit.T("It ends at its next step."))
			case "dismissed":
				env.Notify(style.Success, kit.T("The subagent stays stopped"), kit.T("It is not resumed."))
			case "stop_recorded":
				env.Notify(style.Success, kit.T("The stop is recorded"), kit.T("The subagent was about to resume and ends right away."))
			default:
				env.Notify(style.Warning, kit.T("Nothing to stop"), kit.T("This subagent has already ended."))
			}
			return nil
		},
	}
}

// waitingProps are the props for waitingTable.
type waitingProps struct {
	at      *desk
	session kit.Session
	waiting []*agentv1.WaitingSubagent
	reload  func()
}

// waitingTable lists the interrupted subagents that the server will resume. It is hidden when the list is empty.
var waitingTable = component.New(func(c *state.Ctx, props waitingProps) element.Node {
	env := kit.Use(c)
	selected := useRow(c, props.at.row("waiting"), keysOf(props.waiting, (*agentv1.WaitingSubagent).GetId))
	if len(props.waiting) == 0 {
		return nil
	}
	return kit.Section(kit.T("Waiting to be resumed"), kit.Table(kit.TableProps[*agentv1.WaitingSubagent]{
		Label: kit.T("Subagents waiting to be resumed"), Items: props.waiting, Key: (*agentv1.WaitingSubagent).GetId, Rows: 3, Selected: selected,
		NoSort: true, OnOpen: func(w *agentv1.WaitingSubagent) {
			env.Push(line(w.GetGoal()), kit.Body(kit.BodyProps{Scroll: true}, waitingFacts(w)))
		},
		Actions: func(w *agentv1.WaitingSubagent) []kit.Action {
			stop := stopAction(env, props.session, w.GetId(), w.GetGoal(), props.reload)
			stop.Label, stop.Key = kit.T("Do not resume"), "n"
			stop.Confirm = kit.T("Give up on the subagent working on \"%s\"? Its work stays unfinished.", line(w.GetGoal()))
			return []kit.Action{stop}
		},
		Columns: []kit.Column[*agentv1.WaitingSubagent]{
			{Title: kit.T("Goal"), Width: style.Fr(2), Text: (*agentv1.WaitingSubagent).GetGoal},
			{Title: kit.T("Next try"), Width: 14, Text: func(w *agentv1.WaitingSubagent) string { return short(w.GetNextAttempt()) }},
			{Title: kit.T("Tries"), Width: 6, Align: style.End, Text: func(w *agentv1.WaitingSubagent) string { return kit.Number(w.GetAttempts()) }},
			{Title: kit.T("Why it is waiting"), Width: style.Fr(2), Quiet: true, Text: (*agentv1.WaitingSubagent).GetNote},
		},
	}))
})

// waitingFacts shows everything known about a subagent that is waiting to be resumed.
func waitingFacts(w *agentv1.WaitingSubagent) element.Node {
	return kit.Facts(
		kit.Fact{Label: kit.T("Goal"), Value: w.GetGoal()},
		kit.Fact{Label: kit.T("Why it is waiting"), Value: w.GetNote()},
		kit.Fact{Label: kit.T("Next try"), Value: cmp.Or(when(w.GetNextAttempt()), kit.T("After the server restarts"))},
		kit.Fact{Label: kit.T("Tries so far"), Value: kit.Number(w.GetAttempts())},
		kit.Fact{Label: kit.T("Gives up"), Value: when(w.GetGivesUp())},
		kit.Fact{Label: kit.T("Model"), Value: w.GetModel()},
		kit.Fact{Label: kit.T("ID"), Value: w.GetId()},
	)
}

// failedProps are the props for failedTable.
type failedProps struct {
	at     *desk
	failed []*agentv1.FailedDelegation
}

// failedTable lists the background work that failed. It is hidden when the list is empty.
var failedTable = component.New(func(c *state.Ctx, props failedProps) element.Node {
	env := kit.Use(c)
	key := func(f *agentv1.FailedDelegation) string {
		return f.GetDelegationId() + ":" + strconv.Itoa(int(f.GetTaskIndex()))
	}
	selected := useRow(c, props.at.row("failed"), keysOf(props.failed, key))
	if len(props.failed) == 0 {
		return nil
	}
	status := func(f *agentv1.FailedDelegation) string { said, _ := statusOf(f.GetStatus()); return said }
	return kit.Section(kit.T("Failed in the background"), kit.Table(kit.TableProps[*agentv1.FailedDelegation]{
		Label: kit.T("Subagents that failed in the background"), Items: props.failed, Key: key, Rows: 3, Selected: selected, NoSort: true,
		OnOpen: func(f *agentv1.FailedDelegation) {
			env.Show(kit.Or(line(f.GetGoal()), kit.T("Subagent")), kit.Facts(
				kit.Fact{Label: kit.T("Goal"), Value: f.GetGoal()},
				kit.Fact{Label: kit.T("State"), Value: status(f), Tone: style.Danger},
				kit.Fact{Label: kit.T("Error"), Value: f.GetError()},
				kit.Fact{Label: kit.T("Started"), Value: when(f.GetDispatched())},
				kit.Fact{Label: kit.T("Ended"), Value: when(f.GetCompleted())},
				kit.Fact{Label: kit.T("Delegation"), Value: f.GetDelegationId()},
			))
		},
		Columns: []kit.Column[*agentv1.FailedDelegation]{
			{Title: kit.T("Goal"), Width: style.Fr(2), Text: (*agentv1.FailedDelegation).GetGoal},
			{Title: kit.T("State"), Width: 17, Text: status, Tone: func(*agentv1.FailedDelegation) style.Tone { return style.Danger }},
			{Title: kit.T("Error"), Width: style.Fr(3), Quiet: true, Text: (*agentv1.FailedDelegation).GetError},
			{Title: kit.T("Ended"), Width: 14, Quiet: true, Text: func(f *agentv1.FailedDelegation) string { return short(f.GetCompleted()) }},
		},
	}))
})

// latestReply shows all subagents from the session's latest reply, including the finished subagents, until the server saves them.
var latestReply = component.New(func(c *state.Ctx, props runningProps) element.Node {
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Reload"), Key: "r", Do: props.listed.Reload},
	}}, kit.Load(props.listed, func(r *agentv1.SubagentsResponse) element.Node {
		tree := r.GetCurrent()
		if tree == nil {
			return kit.Empty(kit.T("There are no subagents in the latest reply, or the reply has ended and its subagents were saved. Look for saved subagents under \"Earlier replies\"."))
		}
		return column(treeSummary(tree), focused(fan(fanProps{selected: props.at.row(tabReply), session: props.session, tree: tree, live: true})))
	}))
})

// statusOf describes a subagent's status.
func statusOf(status string) (string, style.Tone) {
	switch status {
	case "running":
		return kit.T("Working"), style.Primary
	case "queued":
		return kit.T("Waiting to start"), style.Neutral
	case "completed":
		return kit.T("Done"), style.Success
	case "failed", "error":
		return kit.T("Failed"), style.Danger
	case "timeout":
		return kit.T("Ran out of time"), style.Danger
	case "interrupted":
		return kit.T("Stopped"), style.Warning
	case "waiting":
		return kit.T("Waiting to resume"), style.Warning
	}
	return kit.Humanize(status), style.Neutral
}
