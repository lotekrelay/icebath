package extensions

import (
	"context"

	"github.com/google/uuid"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// updatesTab lists the extensions with an update, checks for more updates, and installs one or all of them.
var updatesTab = component.New(func(c *state.Ctx, props installedProps) element.Node {
	d := props.desk
	trouble, setTrouble := state.UseState(c, "")
	checked, setChecked := state.UseState(c, false)
	var waiting []*extensionsv1.Extension
	for _, e := range props.now.Value.GetExtensions() {
		if e.GetUpdate() != nil {
			waiting = append(waiting, e)
		}
	}
	empty := kit.T("No updates found yet. Check for updates to look for new versions.")
	if checked {
		empty = kit.T("Every extension is up to date.")
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Updates"), Actions: []kit.Action{
		{Label: kit.T("Check for updates"), Key: "c", Primary: len(waiting) == 0, Run: func(ctx context.Context) error {
			answer, err := d.api().CheckUpdates(ctx, &extensionsv1.CheckUpdatesRequest{Profile: d.profile})
			if err != nil {
				return err
			}
			setTrouble(answer.GetError())
			setChecked(true)
			n := len(answer.GetUpdates())
			if n == 0 {
				d.env.Done(kit.T("No updates found"))
			} else {
				d.env.Done(kit.N(n, "%d update found", "%d updates found", n))
			}
			return props.now.again(ctx)
		}},
		{Label: kit.T("Update all"), Key: "u", Primary: len(waiting) > 0, Do: func() {
			d.env.Push(kit.T("Update all"), planPage(d))
		}},
	}},
		banner(style.Warning, trouble),
		kit.Table(kit.TableProps[*extensionsv1.Extension]{
			Label: kit.T("Available updates"), Items: waiting, Key: (*extensionsv1.Extension).GetName, Empty: empty,
			Columns: []kit.Column[*extensionsv1.Extension]{
				{Title: kit.T("Extension"), Width: style.Fr(2), Text: (*extensionsv1.Extension).GetTitle},
				{Title: kit.T("Update"), Width: style.Fr(2), Text: func(e *extensionsv1.Extension) string {
					return fromTo(e.GetUpdate().GetFrom(), e.GetUpdate().GetTo())
				}},
				{Title: kit.T("Source"), Width: style.Fr(2), Quiet: true,
					Text: func(e *extensionsv1.Extension) string { return sourceWords(e.GetSource()) }},
				{Title: kit.T("Checked"), Width: 16, Quiet: true,
					Text: func(e *extensionsv1.Extension) string { return short(e.GetUpdate().GetChecked()) }},
			},
			OnOpen: func(e *extensionsv1.Extension) { reviewUpdate(d, e.GetName()) },
			Actions: func(e *extensionsv1.Extension) []kit.Action {
				return []kit.Action{{Label: kit.T("Review the update"), Key: "e", Do: func() { reviewUpdate(d, e.GetName()) }}}
			},
		}))
})

// planPage shows the plan for updating all extensions, runs it, and shows the result for each extension.
var planPage = component.New(func(c *state.Ctx, d desk) element.Node {
	plan := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.UpdateAllResponse, error) {
		return d.api().UpdateAll(ctx, &extensionsv1.UpdateAllRequest{Profile: d.profile, RequestId: uuid.NewString()})
	}, d.profile)
	outcomes, setOutcomes := state.UseState(c, []*extensionsv1.UpdateOutcome(nil))
	apply := func() {
		d.env.Task(kit.Task{Title: kit.T("Update all extensions"), Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Updating the extensions one by one"), 0, 0)
			answer, err := d.api().UpdateAll(ctx, &extensionsv1.UpdateAllRequest{Profile: d.profile, Apply: true,
				RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			if answer.GetError() != "" {
				log.Say(style.Warning, answer.GetError())
			}
			for _, o := range answer.GetOutcomes() {
				words, tone := outcomeWords(o.GetStatus())
				log.Say(tone, kit.T("%s: %s. %s", o.GetName(), words, o.GetDetail()))
				for _, l := range activated(o.GetActivation()) {
					log.Say(l.tone, "  "+l.said)
				}
			}
			if len(answer.GetOutcomes()) == 0 {
				log.Line(kit.T("Everything was already up to date."))
			}
			setOutcomes(answer.GetOutcomes())
			plan.Reload()
			return nil
		}})
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Updates that request more permissions than the installed version are left for you to review."),
		Actions: []kit.Action{
			{Label: kit.T("Update extensions"), Key: "u", Primary: true, Disabled: len(plan.Value.GetMovable()) == 0, Do: apply,
				Confirm: kit.T("Update every extension in the list? The new version replaces each extension's files.")},
			{Label: kit.T("Refresh the plan"), Key: "r", Do: plan.Reload},
		},
	}, kit.Load(plan, func(r *extensionsv1.UpdateAllResponse) element.Node {
		var skipped, done element.Node
		if len(r.GetSkipped()) > 0 {
			skipped = kit.Section(kit.T("Skipped"), kit.Table(kit.TableProps[*extensionsv1.SkippedUpdate]{
				Label: kit.T("Skipped"), Items: r.GetSkipped(), Key: (*extensionsv1.SkippedUpdate).GetName, Rows: 5,
				Columns: []kit.Column[*extensionsv1.SkippedUpdate]{
					{Title: kit.T("Extension"), Width: style.Fr(1), Text: (*extensionsv1.SkippedUpdate).GetName},
					{Title: kit.T("Why"), Width: style.Fr(3), Text: (*extensionsv1.SkippedUpdate).GetReason},
				},
				OnOpen: func(s *extensionsv1.SkippedUpdate) { reviewUpdate(d, s.GetName()) },
				Actions: func(s *extensionsv1.SkippedUpdate) []kit.Action {
					return []kit.Action{{Label: kit.T("Review the update"), Key: "e", Do: func() { reviewUpdate(d, s.GetName()) }}}
				},
			}))
		}
		if len(outcomes) > 0 {
			facts := make([]kit.Fact, len(outcomes))
			for i, o := range outcomes {
				words, tone := outcomeWords(o.GetStatus())
				facts[i] = kit.Fact{Label: o.GetName(), Value: words + ". " + o.GetDetail(), Tone: tone}
			}
			done = kit.Section(kit.T("Last update"), kit.Facts(facts...))
		}
		return column(
			banner(style.Warning, r.GetError()),
			kit.Quiet(kit.N(r.GetCurrent(), "%d extension is up to date.", "%d extensions are up to date.", r.GetCurrent())),
			done,
			kit.Table(kit.TableProps[*extensionsv1.PlannedUpdate]{
				Label: kit.T("Planned updates"), Items: r.GetMovable(), Key: (*extensionsv1.PlannedUpdate).GetName,
				Empty: kit.T("Nothing to update."),
				Columns: []kit.Column[*extensionsv1.PlannedUpdate]{
					{Title: kit.T("Extension"), Width: style.Fr(2), Text: (*extensionsv1.PlannedUpdate).GetName},
					{Title: kit.T("Update"), Width: style.Fr(2),
						Text: func(p *extensionsv1.PlannedUpdate) string { return fromTo(p.GetFrom(), p.GetTo()) }},
					{Title: kit.T("Source"), Width: style.Fr(2), Quiet: true,
						Text: func(p *extensionsv1.PlannedUpdate) string { return sourceWords(p.GetSource()) }},
				},
			}),
			skipped)
	}))
})

// outcomeWords returns an update's result in words, and its tone.
func outcomeWords(status string) (string, style.Tone) {
	switch status {
	case "updated":
		return kit.T("Updated"), style.Success
	case "current":
		return kit.T("Up to date"), style.Neutral
	case "review":
		return kit.T("Needs your review"), style.Warning
	case "failed":
		return kit.T("Failed"), style.Danger
	}
	return kit.Humanize(status), style.Neutral
}
