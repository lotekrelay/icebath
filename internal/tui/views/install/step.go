package install

import (
	"context"
	"strings"

	"github.com/google/uuid"

	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// placeOf describes where to configure a step. It returns an empty string if the step cannot be configured anywhere.
func placeOf(st *setupv1.Step) string {
	switch {
	case st.GetSlash() != "":
		return st.GetSlash()
	case st.GetArea() != "":
		return kit.T("The settings under %s", st.GetArea())
	case st.GetSetting() != "":
		return kit.T("The setting %s", st.GetSetting())
	}
	return ""
}

// configure opens the view or the settings for a step. The step counts as reviewed when the user returns.
func (s *setup) configure(ctx context.Context, st *setupv1.Step) error {
	id := st.GetId()
	if err := s.mark(ctx, setupv1.MarkAction_MARK_ACTION_VIEW, id); err != nil {
		return err
	}
	if id == blankStep {
		s.env.Push(kit.T("Blank slate"), blankPage(s))
		return nil
	}
	target, arg := kit.SettingsView, kit.Or(st.GetArea(), st.GetSetting())
	if st.GetSlash() != "" {
		target, arg, _ = strings.Cut(strings.TrimPrefix(st.GetSlash(), "/"), " ")
	}
	s.visited.Store(&id)
	if s.env.Open(target, arg) {
		return nil
	}
	s.visited.Store(nil)
	if st.GetSlash() == "" {
		return serverSaid(kit.T("This client does not have a view for %s.", arg))
	}
	// If the command does not have a view, run it. Its answer has the necessary information.
	s.env.RunCommand(st.GetSlash())
	return s.mark(ctx, setupv1.MarkAction_MARK_ACTION_GONE, id)
}

// prove runs a step's check and shows the result.
func (s *setup) prove(ctx context.Context, st *setupv1.Step) error {
	s.env.Notify(style.Neutral, st.GetTitle(), kit.T("The check is running."))
	answer, err := s.client.Prove(ctx, &setupv1.ProveRequest{Step: st.GetId(), RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	said, tone := kit.T("The check passed."), style.Success
	if !answer.GetWorked() {
		said, tone = kit.T("The check failed."), style.Danger
	}
	s.env.Show(st.GetTitle(), component.Col(component.Props{Gap: 1}, kit.Banner(tone, said), hinted(answer.GetSaid())))
	return nil
}

type stepProps struct {
	setup *setup
	id    string
}

// stepPage is the page for one setup step. It updates when the step changes.
func stepPage(props stepProps) element.Node {
	return element.New(renderStep, props)
}

func renderStep(c *state.Ctx, props stepProps) element.Node {
	s := props.setup
	followed := s.useStanding(c, false)
	plan := s.usePlan(c, followed.Value.GetRevision())
	s.useReturn(c, plan.Reload)
	once(c, func() {
		// Setup resumes at the last opened step.
		s.env.Go(kit.T("Setup"), s.marks(setupv1.MarkAction_MARK_ACTION_VIEW, props.id, plan.Reload))
	})
	next := kit.Action{Label: kit.T("Next step"), Key: "n", Run: func(ctx context.Context) error { return s.next(ctx, props.id) }}
	return kit.Load(plan, func(p *setupv1.PlanResponse) element.Node {
		for _, st := range p.GetSteps() {
			if st.GetId() == props.id {
				words, tone := stepState(st)
				return kit.Body(kit.BodyProps{},
					toolbar(append(s.stepActions(st, plan.Reload), next)),
					component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(st.GetTitle()), kit.Badge(words, tone)),
					scroll(
						hinted(st.GetAbout()),
						kit.Facts(stepFacts(st)...),
						section(kit.T("Found on the server's computer"), bullets(st.GetFound().GetOffers())),
					),
				)
			}
		}
		return kit.Empty(kit.T("Setup does not have a step with the ID \"%s\" for this window.", props.id), next)
	})
}

// stepFacts lists a step's details.
func stepFacts(st *setupv1.Step) []kit.Fact {
	found := st.GetFound()
	tone := style.Neutral
	switch {
	case found.GetDone():
		tone = style.Success
	case found.GetLacks():
		tone = style.Warning
	}
	needed := kit.T("No, it can be skipped")
	if st.GetNeeded() {
		needed = kit.T("Yes, the agent cannot reply without it")
	}
	scope := kit.T("This profile")
	if st.GetScope() == setupv1.StepScope_STEP_SCOPE_HOST {
		scope = kit.T("The server's computer")
	}
	check := ""
	switch {
	case st.GetProved():
		check = kit.T("It passed with the current setup")
	case st.GetProves():
		check = kit.T("It has not passed with the current setup")
	}
	absent := ""
	if found.GetAbsent() {
		absent = kit.T("This step does not apply to the server's computer.")
	}
	return []kit.Fact{
		{Label: kit.T("Found"), Value: found.GetSaid(), Tone: tone},
		{Label: kit.T("Does not apply"), Value: absent},
		{Label: kit.T("Needed"), Value: needed},
		{Label: kit.T("Set up in"), Value: kit.Or(placeOf(st), kit.T("There is nothing to set up. Mark it as reviewed after you read it."))},
		{Label: kit.T("Check"), Value: check},
		{Label: kit.T("Applies to"), Value: scope},
		{Label: kit.T("ID"), Value: st.GetId()},
	}
}
