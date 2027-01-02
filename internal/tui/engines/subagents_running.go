package engines

import (
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
)

type runningRow struct {
	ID         string
	Title      string
	Live       *agentv1.LiveSession
	Subagents  int32
	Background int32
	Tasks      []*agentv1.RosterTask
}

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
