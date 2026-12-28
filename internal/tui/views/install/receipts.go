package install

import (
	"context"
	"strings"

	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// historyTab lists past updates, newest first. Its argument is a count that changes when there is news about updates.
var historyTab = component.New(func(c *state.Ctx, turns int) element.Node {
	env := kit.Use(c)
	history := kit.UseQuery(c, func(ctx context.Context) (*updatev1.HistoryResponse, error) {
		return updater(env).History(ctx, &updatev1.HistoryRequest{})
	}, turns)
	return kit.Body(kit.BodyProps{Plain: true},
		toolbar([]kit.Action{
			{Label: kit.T("Find an update by its ID"), Key: "i", Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Find an update"), Label: kit.T("ID"), Hint: kit.T("The start of the ID is enough."), Yes: kit.T("Find"),
					Submit: func(ctx context.Context, id string) error {
						answer, err := updater(env).Receipt(ctx, &updatev1.ReceiptRequest{Id: strings.TrimSpace(id)})
						if err == nil {
							openReceipt(env, answer.GetReceipt())
						}
						return err
					},
				})
			}},
			{Label: kit.T("Reload"), Key: "r", Do: history.Reload},
		}),
		kit.Load(history, func(r *updatev1.HistoryResponse) element.Node {
			return lead(kit.Table(kit.TableProps[*updatev1.Receipt]{
				Label: kit.T("Updates"), Items: r.GetReceipts(), NoSort: true, Empty: kit.T("icebath has not been updated yet."),
				Key: func(r *updatev1.Receipt) string { return r.GetId() },
				Columns: []kit.Column[*updatev1.Receipt]{
					{Title: kit.T("Started"), Width: 18, Text: func(r *updatev1.Receipt) string { return kit.Short(local(r.GetStarted())) }},
					{Title: kit.T("Outcome"), Width: 18, Text: func(r *updatev1.Receipt) string { words, _ := outcome(r.GetOutcome()); return words },
						Tone: func(r *updatev1.Receipt) style.Tone { _, tone := outcome(r.GetOutcome()); return tone }},
					{Title: kit.T("Details"), Width: style.Fr(1), Text: func(r *updatev1.Receipt) string {
						return kit.Or(moved(r), r.GetReason())
					}},
					{Title: kit.T("ID"), Width: 14, Quiet: true, Text: func(r *updatev1.Receipt) string { return r.GetId() }},
				},
				OnOpen: func(r *updatev1.Receipt) { openReceipt(env, r) },
			}))
		}),
	)
})

// openReceipt opens an update's page.
func openReceipt(env *kit.Env, r *updatev1.Receipt) {
	env.Push(kit.T("Update %s", kit.Short(local(r.GetStarted()))), receiptPage(r.GetId()))
}

// receiptPage shows the full record for an update. Its argument is the update's ID or the start of the ID.
var receiptPage = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	receipt := kit.UseQuery(c, func(ctx context.Context) (*updatev1.ReceiptResponse, error) {
		return updater(env).Receipt(ctx, &updatev1.ReceiptRequest{Id: id})
	}, id)
	return kit.Body(kit.BodyProps{}, kit.Load(receipt, func(answer *updatev1.ReceiptResponse) element.Node {
		return receiptDetails(answer.GetReceipt())
	}))
})

// receiptDetails shows an update's outcome, the remaining work and each step.
func receiptDetails(r *updatev1.Receipt) element.Node {
	words, tone := outcome(r.GetOutcome())
	var steps, processes []kit.Fact
	for _, s := range r.GetSteps() {
		tone := style.Success
		if !s.GetOk() {
			tone = style.Danger
		}
		steps = append(steps, kit.Fact{Label: kit.Humanize(s.GetName()), Value: kit.Or(s.GetDetail(), kit.T("Done.")), Tone: tone,
			Hint: when(s.GetAt())})
	}
	for _, p := range r.GetProcesses() {
		processes = append(processes, kit.Fact{Label: kit.T("%s %s", role(p.GetPurpose()), pid(p.GetPid())), Value: processSaid(p)})
	}
	return scroll(
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Badge(words, tone), component.Text(moved(r))),
		hinted(r.GetReason()),
		kit.Facts(
			kit.Fact{Label: kit.T("Started"), Value: when(r.GetStarted())},
			kit.Fact{Label: kit.T("Finished"), Value: when(r.GetFinished())},
			kit.Fact{Label: kit.T("Completed"), Value: when(r.GetCompleted()),
				Hint: kit.T("When the new version first ran and finished the remaining work.")},
			kit.Fact{Label: kit.T("Requested by"), Value: askedBy(r.GetBy())},
			kit.Fact{Label: kit.T("Profile"), Value: r.GetProfile()},
			kit.Fact{Label: kit.T("Method"), Value: route(r.GetRoute())},
			kit.Fact{Label: kit.T("Channel"), Value: r.GetChannel()},
			kit.Fact{Label: kit.T("From"), Value: kit.Or(r.GetFrom().GetLine(), r.GetFrom().GetShown())},
			kit.Fact{Label: kit.T("To"), Value: kit.Or(r.GetTo().GetLine(), r.GetTo().GetShown(), r.GetTarget())},
			kit.Fact{Label: kit.T("Verified by"), Value: r.GetChecked()},
			kit.Fact{Label: kit.T("Snapshot"), Value: r.GetBackupSnapshot()},
			kit.Fact{Label: kit.T("Backup"), Value: r.GetBackupArchive()},
			kit.Fact{Label: kit.T("Backup problems"), Value: strings.Join(r.GetBackupProblems(), "\n"), Tone: style.Danger},
			kit.Fact{Label: kit.T("ID"), Value: r.GetId()},
		),
		section(kit.T("Your next steps"), bullets(followups(r.GetActions()))),
		section(kit.T("Left to do"), bullets(followups(r.GetFollowups()))),
		section(kit.T("Steps"), kit.Facts(steps...)),
		section(kit.T("Other icebath processes"), kit.Facts(processes...)),
	)
}

// outcome describes how an update ended.
func outcome(name string) (string, style.Tone) {
	switch name {
	case "running":
		return kit.T("Running"), style.Primary
	case "success":
		return kit.T("Updated"), style.Success
	case "partial":
		return kit.T("Partly done"), style.Warning
	case "failed":
		return kit.T("Failed"), style.Danger
	case "refused":
		return kit.T("Refused"), style.Warning
	case "interrupted":
		return kit.T("Interrupted"), style.Danger
	case "held":
		return kit.T("Held back"), style.Warning
	case "current":
		return kit.T("Already up to date"), style.Success
	}
	return kit.Humanize(name), style.Neutral
}

// moved returns a sentence with the versions before and after an update.
func moved(r *updatev1.Receipt) string {
	from, to := r.GetFrom().GetShown(), r.GetTo().GetShown()
	if to == "" {
		return ""
	}
	return kit.T("From %s to %s.", from, to)
}

// askedBy describes who requested an update.
func askedBy(by string) string {
	switch by {
	case "client":
		return kit.T("A client")
	case "slash":
		return kit.T("A slash command")
	case "chat":
		return kit.T("Someone in a chat")
	case "service":
		return kit.T("The automatic update")
	}
	return kit.Humanize(by)
}

// followups returns a description for each step that an update left unfinished.
func followups(all []*updatev1.Followup) []string {
	said := make([]string, len(all))
	for i, f := range all {
		said[i] = followup(f)
	}
	return said
}

// followup explains why a step is unfinished and how to finish it.
func followup(f *updatev1.Followup) string {
	return kit.Or(strings.TrimSpace(f.GetReason()+" "+f.GetRetry()), kit.Humanize(f.GetStep()))
}

// role returns the name for an icebath process's role.
func role(purpose string) string {
	switch purpose {
	case "server":
		return kit.T("Server")
	case "embedded":
		return kit.T("Embedded server")
	}
	return kit.Humanize(purpose)
}

// processSaid describes what an update asked another process to do and the result.
func processSaid(p *updatev1.Process) string {
	want := ""
	switch p.GetWant() {
	case "end":
		want = kit.T("It was asked to stop.")
	case "notice":
		want = kit.T("It was notified about the update.")
	case "spare":
		want = kit.T("It was left alone.")
	default:
		want = kit.Humanize(p.GetWant())
	}
	var said []string
	if p.GetProfile() != "" {
		said = append(said, kit.T("Profile %s.", p.GetProfile()))
	}
	if p.GetSupervisor() != "" {
		said = append(said, kit.T("Run by %s.", p.GetSupervisor()))
	}
	for _, s := range []string{want, p.GetAnswer(), p.GetOutcome()} {
		if s != "" {
			said = append(said, s)
		}
	}
	return strings.Join(said, " ")
}
