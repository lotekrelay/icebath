package engines

import (
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// RunningDialogProps configures the running sessions dialog.
type RunningDialogProps struct {
	Runtime       *rt.Runtime
	OnClose       func()
	OnOpenSession func(id string)
}

type runningRow struct {
	ID         string
	Title      string
	Live       *agentv1.LiveSession
	Subagents  int32
	Background int32
	Tasks      []*agentv1.RosterTask
}

// RunningDialog lists the sessions with a reply, a prompt, subagents or background commands still running.
var RunningDialog = component.New(func(c *state.Ctx, p RunningDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)

	state.UseEffect(c, func() state.Cleanup {
		go p.Runtime.RefreshRoster()
		return nil
	}, state.On(p.Runtime))

	var nodes []element.Node
	for _, r := range runningRows(shell.Live, shell.Roster) {
		row := r
		var meta []string
		dot := t.Primary
		switch {
		case row.Live.GetWaiting():
			dot = t.Warning
			meta = append(meta, waitingLabel(row.Live.GetWaitingOn()))
		case row.Live.GetBusy():
			meta = append(meta, "replying")
			if act := strings.TrimSpace(row.Live.GetActivity()); act != "" {
				meta = append(meta, act)
			}
		}
		if row.Subagents > 0 {
			meta = append(meta, kit.Plural(int(row.Subagents), "subagent", "subagents"))
		}
		if row.Background > 0 {
			meta = append(meta, kit.Plural(int(row.Background), "background command", "background commands"))
		}
		var goals []string
		for _, task := range row.Tasks {
			if g := strings.TrimSpace(task.GetGoal()); g != "" {
				goals = append(goals, g)
			}
		}
		var right []element.Node
		if row.ID == sess.SessionID {
			right = append(right, component.Text("Open now", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}))
		} else {
			right = append(right, kit.SecondaryBtn("running-open-"+row.ID, "Open", style.Primary, func() {
				if p.OnClose != nil {
					p.OnClose()
				}
				if p.OnOpenSession != nil {
					p.OnOpenSession(row.ID)
				}
			}))
		}
		nodes = append(nodes, kit.DotListRow(t, dot, row.Title, strings.Join(meta, " · "), strings.Join(goals, " · "), right...))
	}

	var body element.Node = kit.EmptyState(t, "Nothing running", "", nil)
	if len(nodes) > 0 {
		body = kit.GroupCard(t, "", "", nil, nodes...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "running-dialog",
		Title:    "Running sessions",
		MaxWidth: 80,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.SecondaryBtn("running-close", "Close", style.ToneAuto, p.OnClose)},
	}, body)
})

// runningRows joins the live sessions that are working or waiting with the roster of background work.
func runningRows(live []*agentv1.LiveSession, roster []*agentv1.RosterSession) []runningRow {
	var out []runningRow
	at := map[string]int{}
	for _, s := range live {
		if s.GetSubagentId() != "" || (!s.GetBusy() && !s.GetWaiting()) {
			continue
		}
		at[s.GetSessionId()] = len(out)
		out = append(out, runningRow{ID: s.GetSessionId(), Title: s.GetTitle(), Live: s})
	}
	for _, s := range roster {
		i, ok := at[s.GetSessionId()]
		if !ok {
			i = len(out)
			out = append(out, runningRow{ID: s.GetSessionId(), Title: s.GetTitle()})
		}
		out[i].Subagents, out[i].Background, out[i].Tasks = s.GetSubagents(), s.GetBackground(), s.GetTasks()
	}
	for i := range out {
		if out[i].Title == "" {
			out[i].Title = out[i].ID
		}
	}
	return out
}

func waitingLabel(on string) string {
	switch on {
	case "approval":
		return "needs approval"
	case "questions":
		return "waiting for answer"
	case "account":
		return "account limit reached"
	}
	return "waiting"
}
