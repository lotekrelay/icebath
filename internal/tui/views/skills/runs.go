package skills

import (
	"context"
	"strings"

	"github.com/google/uuid"

	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// runsProps are the props of runsTab.
type runsProps struct {
	state *curatorv1.StateResponse
	ref   string // Run to select first
}

// runsTab lists the curator's runs next to the selected run's details.
var runsTab = component.New(func(c *state.Ctx, props runsProps) element.Node {
	env := kit.Use(c)
	runs := props.state.GetHistory()
	selected, current := useRow(c, runs, (*curatorv1.Run).GetId, props.ref)
	table := kit.Table(kit.TableProps[*curatorv1.Run]{
		Label: kit.T("Curator runs"), Items: runs, Key: (*curatorv1.Run).GetId, Selected: selected,
		Empty: kit.T("The curator has not run yet. \"Preview\" shows what a run would do."),
		Columns: []kit.Column[*curatorv1.Run]{
			{Title: kit.T("When"), Width: 14, Text: func(r *curatorv1.Run) string { return kit.Short(local(r.GetStarted())) }},
			{Title: kit.T("Kind"), Width: 9, Text: func(r *curatorv1.Run) string { return first(runKind(r)) },
				Tone: func(r *curatorv1.Run) style.Tone { return second(runKind(r)) }},
			{Title: kit.T("Result"), Width: style.Fr(1), Text: func(r *curatorv1.Run) string { return kit.Or(r.GetFailure(), r.GetSummary()) }},
		},
		OnOpen: func(r *curatorv1.Run) { env.Push(kit.T("Curator run"), runDetail(r)) },
		Actions: func(r *curatorv1.Run) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Undo the run"), Key: "u", Tone: style.Danger, Hidden: r.GetPreview() || r.GetUndone(),
					Confirm: kit.T("Undo every change from this run? Later changes to the same skills can be lost."),
					Run: func(ctx context.Context) error {
						return done(env, kit.T("Undo the run"))(curating(env).Undo(ctx, &curatorv1.UndoRequest{Id: r.GetId(), RequestId: uuid.NewString()}))
					}},
				{Label: kit.T("Compare with snapshot"), Key: "c", Hidden: r.GetSnapshot() == "", Do: func() {
					env.Push(kit.T("Snapshot %s", r.GetSnapshot()), comparePage(r.GetSnapshot()))
				}},
			}
		},
	})
	if current == nil {
		return table
	}
	return kit.Split("curator-runs", 0.5, table, runDetail(current))
})

// runKind returns a run's kind or outcome, and its tone.
func runKind(r *curatorv1.Run) (string, style.Tone) {
	switch {
	case r.GetFailure() != "":
		return kit.T("Failed"), style.Danger
	case r.GetUndone():
		return kit.T("Undone"), style.Warning
	case r.GetPreview():
		return kit.T("Preview"), style.Neutral
	}
	return kit.T("Done"), style.Success
}

// runDetail shows a run's results and the affected skills.
func runDetail(r *curatorv1.Run) element.Node {
	merges := make([]string, len(r.GetMerges()))
	for i, m := range r.GetMerges() {
		merges[i] = kit.T("%s into %s", m.GetFrom(), m.GetInto())
	}
	took := ""
	if r.GetStarted() != nil && r.GetEnded() != nil {
		took = kit.Span(r.GetEnded().AsTime().Sub(r.GetStarted().AsTime()))
	}
	var words element.Node
	if r.GetWords() != "" {
		words = kit.Section(kit.T("Report"), component.Markdown(component.MarkdownProps{Content: r.GetWords()}))
	}
	return scroll(
		component.Text(r.GetSummary()),
		kit.Facts(
			kit.Fact{Label: kit.T("Error"), Value: r.GetFailure(), Tone: style.Danger},
			kit.Fact{Label: kit.T("Started"), Value: when(r.GetStarted())},
			kit.Fact{Label: kit.T("Duration"), Value: took},
			kit.Fact{Label: kit.T("Newly unused"), Value: names(r.GetStale())},
			kit.Fact{Label: kit.T("In use again"), Value: names(r.GetRevived())},
			kit.Fact{Label: kit.T("Archived"), Value: names(r.GetArchived())},
			kit.Fact{Label: kit.T("Deleted"), Value: names(r.GetDeleted())},
			kit.Fact{Label: kit.T("Merged"), Value: strings.Join(merges, "\n")},
			kit.Fact{Label: kit.T("Created"), Value: names(r.GetCreated())},
			kit.Fact{Label: kit.T("Changed"), Value: names(r.GetChanged())},
			kit.Fact{Label: kit.T("Snapshot"), Value: r.GetSnapshot()},
			kit.Fact{Label: kit.T("ID"), Value: r.GetId()},
		), words)
}

// ledgerProps are the props of ledgerTab.
type ledgerProps struct {
	logged bool   // Whether changes are recorded
	skill  string // Skill to list changes for, or empty for all skills
	ref    string // Change to select first
}

// ledgerMost is how many changes the list requests at first, and ledgerAll is how many it requests after "Show more".
const (
	ledgerMost = 200
	ledgerAll  = 2000
)

// ledgerTab lists the changes to the skills and who made them. The user can undo a single change.
var ledgerTab = component.New(func(c *state.Ctx, props ledgerProps) element.Node {
	env := kit.Use(c)
	skill, setSkill := state.UseState(c, props.skill)
	most, setMost := state.UseState(c, int32(ledgerMost))
	listed := useAsk(c, func(ctx context.Context) (*curatorv1.ChangesResponse, error) {
		return curating(env).Changes(ctx, &curatorv1.ChangesRequest{Skill: skill, Limit: most})
	}, skill, most)
	all := listed.Value.GetChanges()
	selected, _ := useRow(c, all, (*curatorv1.Change).GetId, props.ref)
	about := kit.T("All changes to skills, latest first.")
	if skill != "" {
		about = kit.T("Changes to %s, latest first.", skill)
	}
	if !props.logged {
		about += " " + kit.T("Recording is turned off in the settings, so new changes are not listed.")
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: kit.T("Show one skill"), Key: "f", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Show one skill"), Label: kit.T("Skill"), Value: skill, Optional: true, Yes: kit.T("Show"),
				Hint: kit.T("Its full name. Leave it empty to show the changes to all skills."),
				Submit: func(_ context.Context, name string) error {
					setSkill(strings.TrimSpace(name))
					return nil
				},
			})
		}},
		{Label: kit.T("Show more"), Key: "m", Hidden: len(all) < ledgerMost || most == ledgerAll, Do: func() { setMost(ledgerAll) }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, component.Col(component.Props{Key: "changes", Style: kit.Fill}, kit.Load(listed, func(*curatorv1.ChangesResponse) element.Node {
		return kit.Table(kit.TableProps[*curatorv1.Change]{
			Label: kit.T("Changes"), Items: all, Key: (*curatorv1.Change).GetId, Selected: selected, Empty: kit.T("No changes are recorded."),
			Columns: []kit.Column[*curatorv1.Change]{
				{Title: kit.T("When"), Width: 14, Text: func(k *curatorv1.Change) string { return kit.Short(local(k.GetWhen())) }},
				{Title: kit.T("By"), Width: 9, Text: func(k *curatorv1.Change) string { return originWords(k.GetActor()) }},
				{Title: kit.T("Change"), Width: style.Fr(1), Text: changeWords},
				{Title: kit.T("Skill"), Width: style.Fr(2), Text: (*curatorv1.Change).GetSkill},
				{Title: kit.T("Files"), Width: 8, Align: style.End, Quiet: true, Text: func(k *curatorv1.Change) string {
					return kit.Number(k.GetBefore()) + " > " + kit.Number(k.GetAfter())
				}},
			},
			OnOpen: func(k *curatorv1.Change) {
				env.Show(k.GetSkill(), kit.Facts(
					kit.Fact{Label: kit.T("When"), Value: when(k.GetWhen())},
					kit.Fact{Label: kit.T("By"), Value: originWords(k.GetActor())},
					kit.Fact{Label: kit.T("Change"), Value: changeWords(k)},
					kit.Fact{Label: kit.T("Files before"), Value: kit.Number(k.GetBefore())},
					kit.Fact{Label: kit.T("Files after"), Value: kit.Number(k.GetAfter())},
					kit.Fact{Label: kit.T("ID"), Value: k.GetId()},
				))
			},
			Actions: func(k *curatorv1.Change) []kit.Action {
				return []kit.Action{{Label: kit.T("Undo this change"), Key: "z", Tone: style.Danger,
					Confirm: kit.T("Restore %s to how it was before this change? Later changes to the same files are lost.", k.GetSkill()),
					Run: func(ctx context.Context) error {
						return done(env, k.GetSkill())(curating(env).Revert(ctx, &curatorv1.RevertRequest{Id: k.GetId(), RequestId: uuid.NewString()}))
					}}}
			},
		})
	})))
})

// changeWords describes a change in a few words.
func changeWords(k *curatorv1.Change) string {
	if k.GetInto() != "" {
		return kit.T("Merged into %s", k.GetInto())
	}
	switch strings.ReplaceAll(k.GetAction(), "-", "_") {
	case "create":
		return kit.T("Created")
	case "edit":
		return kit.T("Rewritten")
	case "patch":
		return kit.T("Changed")
	case "write_file":
		return kit.T("File written")
	case "remove_file":
		return kit.T("File removed")
	case "delete":
		return kit.T("Deleted")
	case "archive":
		return kit.T("Archived")
	case "restore", "restored":
		return kit.T("Restored")
	case "purge":
		return kit.T("Deleted for good")
	case "rollback":
		return kit.T("Rolled back")
	case "pre_rollback":
		return kit.T("Saved before rollback")
	}
	return kit.Humanize(k.GetAction())
}
