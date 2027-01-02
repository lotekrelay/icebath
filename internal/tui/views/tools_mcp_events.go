package views

import (
	"fmt"
	"strings"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// renderMCPEventRows renders each event subscription and permanent approval with its actions.
func renderMCPEventRows(t style.Theme, ev *mcpv1.EventsResponse, act, confirm func(*mcpv1.EventActionRequest)) []element.Node {
	var rows []element.Node
	for _, s := range ev.GetSubscriptions() {
		sub := s
		dot := t.Success
		switch {
		case sub.GetPaused() == "failures":
			dot = t.Danger
		case sub.GetPaused() != "":
			dot = t.FGDisabled
		case sub.GetProblem() != "":
			dot = t.Warning
		}
		var descParts []string
		if sub.GetProblem() != "" {
			descParts = append(descParts, sub.GetProblem())
		}
		deliv := fmt.Sprintf("%d delivered", sub.GetDeliveries())
		if sub.GetDeliver() != "" {
			deliv += " to " + sub.GetDeliver()
		}
		if last := sub.GetLastDelivery(); last != nil {
			deliv += " · last " + last.AsTime().Local().Format("Jan 2 15:04")
		}
		descParts = append(descParts, deliv)
		if sub.GetFailures() > 0 {
			descParts = append(descParts, kit.Plural(int(sub.GetFailures()), "failure", "failures"))
		}
		if sub.GetTries() > 0 {
			retryTxt := kit.Plural(int(sub.GetTries()), "refresh retry", "refresh retries")
			if retryAt := sub.GetRetryAt(); retryAt != nil {
				retryTxt += " · next " + retryAt.AsTime().Local().Format("Jan 2 15:04")
			}
			descParts = append(descParts, retryTxt)
		}

		var notes []element.Node
		if instr := strings.TrimSpace(sub.GetInstructions()); instr != "" {
			notes = append(notes, component.Text("Instructions: "+firstLine(instr, 140), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if args := strings.TrimSpace(sub.GetArguments()); args != "" && args != "{}" {
			notes = append(notes, component.Text("Arguments: "+firstLine(args, 140), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		var timeParts []string
		if created := sub.GetCreated(); created != nil {
			timeParts = append(timeParts, "Created "+created.AsTime().Local().Format("Jan 2 15:04"))
		}
		if refresh := sub.GetRefreshBefore(); refresh != nil {
			timeParts = append(timeParts, "Refreshes before "+refresh.AsTime().Local().Format("Jan 2 15:04"))
		}
		if len(timeParts) > 0 {
			notes = append(notes, component.Text(strings.Join(timeParts, " · "), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
		}

		lbl, action := "Pause", "pause"
		if sub.GetPaused() != "" {
			lbl, action = "Resume", "resume"
		}
		rows = append(rows, kit.AlignedDotListRow(t, dot, sub.GetEvent(), sub.GetServer()+" · "+sub.GetState(), strings.Join(descParts, " · "), notes, 0,
			kit.SecondaryBtn("mcp-event-"+action+"-"+sub.GetRoute(), lbl, style.ToneAuto, func() {
				act(&mcpv1.EventActionRequest{Route: sub.GetRoute(), Action: action})
			}),
			kit.SecondaryBtn("mcp-event-rm-"+sub.GetRoute(), "Remove", style.ToneAuto, func() {
				confirm(&mcpv1.EventActionRequest{Route: sub.GetRoute(), Action: "remove", Server: sub.GetServer(), Event: sub.GetEvent()})
			}),
		))
	}
	for i, g := range ev.GetGrants() {
		grant := g
		desc := "Always allowed"
		if grant.GetDeliver() != "" {
			desc += " to deliver to " + grant.GetDeliver()
		}
		if approved := grant.GetApprovedAt(); approved != nil {
			desc += " · approved " + approved.AsTime().Local().Format("Jan 2 15:04")
		}
		rows = append(rows, kit.ListRow(t, grant.GetEvent(), grant.GetServer()+" · approval", desc,
			kit.SecondaryBtn(fmt.Sprintf("mcp-grant-rm-%d", i), "Revoke", style.ToneAuto, func() {
				confirm(&mcpv1.EventActionRequest{Action: "forget", Server: grant.GetServer(), Event: grant.GetEvent()})
			}),
		))
	}
	return rows
}

// renderMCPConnections renders the open connection prompts the prompt dock answers, with a re-check and a retry of failed rows.
func renderMCPConnections(t style.Theme, items []rt.PromptItem, onWake func(*mcpv1.Operation), onRetry func(*mcpv1.Operation, string)) []element.Node {
	var cards []element.Node
	for _, it := range items {
		op := it.Connection
		if it.Kind != rt.PromptConnection || op == nil {
			continue
		}
		var rows []element.Node
		for _, tg := range op.GetTargets() {
			target := tg
			dot := t.Warning
			var right []element.Node
			switch target.GetState() {
			case "connected":
				dot = t.Success
			case "skipped":
				dot = t.FGDisabled
			case "failed":
				dot = t.Danger
				right = append(right, kit.SecondaryBtn("mcp-conn-retry-"+op.GetId()+"-"+target.GetName(), "Retry", style.Primary, func() {
					onRetry(op, target.GetName())
				}))
			}
			desc := target.GetDetail()
			if desc == "" {
				desc = target.GetInstructions()
			}
			if desc == "" {
				desc = target.GetDiscoveryError()
			}
			rows = append(rows, kit.DotListRow(t, dot, target.GetName(), target.GetState(), desc, right...))
		}
		if len(rows) == 0 {
			for _, name := range op.GetDisplay().GetSuggested() {
				rows = append(rows, kit.ListRow(t, name, "suggested", ""))
			}
		}
		if len(rows) == 0 {
			rows = append(rows, kit.ListRow(t, op.GetAction(), "", ""))
		}
		if card := kit.GroupCard(t, "Connection request", op.GetAction(),
			kit.SecondaryBtn("mcp-conn-check-"+op.GetId(), "Check now", style.ToneAuto, func() { onWake(op) }), rows...); card != nil {
			cards = append(cards, card)
		}
	}
	return cards
}
