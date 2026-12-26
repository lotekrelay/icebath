package views

import (
	"cmp"
	"context"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/firstrun"
	setupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// setupWayKey begins each way row key, and setupRunKey keys the row for the whole run. Neither can be a step ID.
const (
	setupWayKey = ":way:"
	setupRunKey = ":run"
)

// The dialogs a /setup argument opens once the plan was read.
const (
	setupDoModes  = "modes"
	setupDoBlank  = "blank"
	setupDoSkip   = "skip"
	setupDoFinish = "finish"
	setupDoAgain  = "again"
	setupDoReset  = "reset"
)

// setupItem is a row in the setup view: a way to set up, a step, or the whole run when both are nil.
type setupItem struct {
	// way is the way the row offers
	way *setupv1.Way
	// step is the step the row shows
	step *setupv1.Step
}

// setupAway is a step the user left the setup view to take.
type setupAway struct {
	// profile is the profile the step belongs to, and step is its ID
	profile, step string
}

// setupWith returns a copy of held with id marked when on is set, and without it otherwise.
func setupWith(held map[string]bool, id string, on bool) map[string]bool {
	next := make(map[string]bool, len(held)+1)
	for key, value := range held {
		next[key] = value
	}
	if on {
		next[id] = true
	} else {
		delete(next, id)
	}
	return next
}

// setupStep returns the plan's step called id, and nil when the plan lacks it.
func setupStep(plan *setupv1.PlanResponse, id string) *setupv1.Step {
	for _, step := range plan.GetSteps() {
		if step.GetId() == id {
			return step
		}
	}
	return nil
}

// setupLeft counts the steps the run shows that still wait for the user.
func setupLeft(plan *setupv1.PlanResponse) int {
	left := 0
	for _, step := range plan.GetSteps() {
		if step.GetState() == setupv1.StepState_STEP_STATE_DUE {
			left++
		}
	}
	return left
}

// setupWayTitle returns the title the server gives the way the user chose, and nothing while no way was chosen.
func setupWayTitle(plan *setupv1.PlanResponse) string {
	if plan.GetProgress().GetWay() == "" {
		return ""
	}
	for _, way := range plan.GetWays() {
		if way.GetId() == plan.GetWay() {
			return cmp.Or(way.GetTitle(), way.GetId())
		}
	}
	return plan.GetWay()
}

// setupStanding says in a word or two how far a step got in the run, and the tone its mark takes: done, waiting, skipped, or in need
// of the user.
func setupStanding(w *lang.Language, step *setupv1.Step, check *setupv1.ProveResponse) (string, core.Tone) {
	failed := check != nil && !check.GetWorked() && !step.GetProved()
	switch step.GetState() {
	case setupv1.StepState_STEP_STATE_DONE, setupv1.StepState_STEP_STATE_GONE:
		switch {
		case step.GetProved():
			return w.T("verified"), core.ToneGood
		case failed:
			return w.T("check failed"), core.ToneError
		case step.GetProves():
			return w.T("untested"), core.ToneWarn
		case step.GetState() == setupv1.StepState_STEP_STATE_GONE:
			return w.T("reviewed"), core.ToneGood
		}
		return w.T("done"), core.ToneGood
	case setupv1.StepState_STEP_STATE_SKIPPED:
		return w.T("skipped"), core.ToneInfo
	}
	switch {
	case step.GetNeeded():
		return w.T("needed"), core.ToneWarn
	case step.GetFound().GetLacks():
		return w.T("incomplete"), core.ToneWarn
	}
	return w.T("to do"), core.ToneInfo
}

// setupWhere says where a step is set up: its slash command, its settings section, its setting, or this view.
func setupWhere(w *lang.Language, step *setupv1.Step) string {
	switch {
	case step.GetSlash() != "":
		return step.GetSlash()
	case step.GetArea() != "":
		return w.T("Settings section %s", step.GetArea())
	case step.GetSetting() != "":
		return w.T("Setting %s", step.GetSetting())
	case step.GetId() == firstrun.Blank:
		return w.T("Here")
	}
	return w.T("Mark done when complete")
}

// setupStepDetail draws a step: what it sets up, what was found, where it is set up, and how its check went.
func setupStepDetail(th m.Theme, w *lang.Language, step *setupv1.Step, check *setupv1.ProveResponse) m.Node {
	word, tone := setupStanding(w, step, check)
	found := step.GetFound()
	host := ""
	if step.GetScope() == setupv1.StepScope_STEP_SCOPE_HOST {
		host = w.T("The computer that runs the server")
	}
	proof, proofTone := "", core.ToneInfo
	switch {
	case !step.GetProves():
	case step.GetProved():
		proof, proofTone = w.T("Passed"), core.ToneGood
	case check != nil && !check.GetWorked():
		proof, proofTone = w.T("Failed"), core.ToneError
	default:
		proof = w.T("Not run yet")
	}
	var needs []string
	if step.GetState() == setupv1.StepState_STEP_STATE_DUE {
		if step.GetNeeded() {
			needs = append(needs, w.T("The agent cannot reply until this step is set up."))
		}
		if found.GetLacks() {
			needs = append(needs, w.T("The feature is on, but it still misses something it needs."))
		}
	}
	set := step.GetState() == setupv1.StepState_STEP_STATE_DONE || step.GetState() == setupv1.StepState_STEP_STATE_GONE
	if step.GetProves() && !step.GetProved() && set {
		needs = append(needs, w.T("Run the check to verify it works."))
	}
	parts := []m.Node{
		kit.Heading(th, cmp.Or(step.GetTitle(), step.GetId()), step.GetAbout()),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: word, Tone: tone},
			{Name: w.T("Found"), Value: found.GetSaid()},
			{Name: w.T("Detected"), Value: w.List(found.GetOffers()...)},
			{Name: w.T("Set up in"), Value: setupWhere(w, step), Code: step.GetSlash() != "" || step.GetArea() != "" || step.GetSetting() != ""},
			{Name: w.T("Applies to"), Value: host},
			{Name: w.As("noun", "Check"), Value: proof, Tone: proofTone},
		}),
	}
	if len(needs) > 0 {
		parts = append(parts, kit.Items(th, core.ToneWarn, needs...))
	}
	if check != nil {
		parts = append(parts, kit.Part(th, w.T("Last check"), kit.Quiet(th, check.GetSaid())))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
}

// setupRunRow draws the row for the whole run, last in the list: finishing it, or that it is over.
func setupRunRow(w *lang.Language, plan *setupv1.PlanResponse, ended, group string, done, total int) kit.Row {
	over := plan.GetProgress().GetFinished() != nil
	row := kit.Row{Key: setupRunKey, Title: w.T("Finish setup"), Note: w.T("%d of %d done", done, total), Group: group, Find: w.T("finish done")}
	switch {
	case over && ended == "skipped":
		row.Title, row.Tone = w.T("Setup ended"), core.ToneGood
	case over && plan.GetFinished():
		row.Title, row.Tone = w.T("Setup is complete"), core.ToneGood
	case over:
		row.Title, row.Tone = w.T("Setup is finished"), core.ToneGood
	}
	if left := setupLeft(plan); left > 0 && over {
		row.Note = w.N(left, "%d step remaining", "%d steps remaining", left)
	}
	return row
}

// setupRunDetail draws the whole run: how far it got, what the agent still needs, and what ending or starting it over does.
func setupRunDetail(th m.Theme, w *lang.Language, plan *setupv1.PlanResponse, steps map[string]*setupv1.Step, ended, backup, way string,
	done, total int) m.Node {
	progress := plan.GetProgress()
	over := progress.GetFinished() != nil
	title, about := w.T("Finish setup"), w.T("Finish once the steps you want are done. You can come back to setup at any time.")
	switch {
	case over && ended == "skipped":
		title, about = w.T("Setup ended"), w.T("The steps you skipped remain in this list. Start your first session whenever you like.")
	case over && plan.GetFinished():
		title, about = w.T("You're all set"), w.T("Start your first session whenever you like. Setup stays here for anything you want to change.")
	case over:
		title, about = w.T("Setup is finished"), w.T("Some steps remain in this list. Complete them whenever you like.")
	}
	skipped := 0
	for _, step := range plan.GetSteps() {
		if step.GetState() == setupv1.StepState_STEP_STATE_SKIPPED {
			skipped++
		}
	}
	started, finished := "", ""
	if at := progress.GetStarted(); at != nil {
		started = kit.Since(w, kit.At(at))
	}
	if at := progress.GetFinished(); at != nil {
		finished = kit.Since(w, kit.At(at))
	}
	agent, agentTone := w.T("Can reply"), core.ToneGood
	if !plan.GetReady() {
		agent, agentTone = w.T("Cannot reply yet"), core.ToneWarn
	}
	skips := ""
	if skipped > 0 {
		skips = w.Number(skipped)
	}
	var needs []string
	for _, id := range plan.GetNeeds() {
		needs = append(needs, cmp.Or(steps[id].GetTitle(), id))
	}
	parts := []m.Node{
		kit.Heading(th, title, about),
		kit.Facts([]kit.Fact{
			{Name: w.T("Mode"), Value: way},
			{Name: w.As("progress", "Done"), Value: w.T("%d of %d", done, total)},
			{Name: w.T("Skipped"), Value: skips},
			{Name: w.T("Started"), Value: started},
			{Name: w.T("Finished"), Value: finished},
			{Name: w.T("Agent"), Value: agent, Tone: agentTone},
			{Name: w.T("Settings copy"), Value: kit.Tilde(backup), Code: true},
		}),
	}
	if len(needs) > 0 {
		parts = append(parts, kit.Part(th, w.T("Needed before the agent can reply"), kit.Items(th, core.ToneWarn, needs...)))
	}
	if !plan.GetHere() {
		parts = append(parts, kit.Quiet(th, w.T("Steps for the server's host are skipped because this window is on another computer.")))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
}

// setupBlankProps configure the blank slate dialog.
type setupBlankProps struct {
	// close closes the dialog
	close func()
	// done hears what turning the features off answered
	done func(*setupv1.BlankResponse)
}

// setupBlank shows what the blank slate turns off, and which features are off already, then turns them off once the user agrees.
var setupBlank = m.Component(func(c *m.Ctx, p setupBlankProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	mountCtx := viewMountContext(c)
	preview := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*setupv1.BlankResponse, error) {
		return setupv1connect.NewSetupServiceClient(conn).PreviewBlank(ctx, &setupv1.PreviewBlankRequest{})
	}, nil)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	var change, kept []string
	for _, blank := range preview.Value.GetBlanks() {
		line := kit.OneLine(cmp.Or(blank.GetTitle(), blank.GetId()))
		if said := kit.OneLine(blank.GetSaid()); said != "" {
			line = w.T("%s, %s", line, said)
		}
		if blank.GetAlready() {
			kept = append(kept, line)
		} else {
			change = append(change, line)
		}
	}
	apply := func() {
		if busy || len(change) == 0 {
			return
		}
		ctx := mountCtx()
		setBusy(true)
		setProblem("")
		go func() {
			conn, err := app.Conn()
			var answer *setupv1.BlankResponse
			if err == nil {
				answer, err = setupv1connect.NewSetupServiceClient(conn).ApplyBlank(ctx, &setupv1.ApplyBlankRequest{RequestId: uuid.NewString()})
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.close()
			p.done(answer)
		}()
	}
	rows := make([]m.Node, 0, 4)
	switch {
	case !preview.Ready && preview.Problem == "":
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	case preview.Problem != "":
		rows = append(rows, m.Text(preview.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case len(change) == 0 && len(kept) == 0:
		rows = append(rows, kit.Quiet(th, w.T("This profile has no optional features to turn off.")))
	default:
		rows = append(rows, kit.Quiet(th, w.T("The blank slate turns off optional features, so you turn on only what you want. The settings file is "+
			"copied first, and each feature can be turned on again in its own settings.")))
		if len(change) > 0 {
			rows = append(rows, kit.Part(th, w.T("Turns off"), kit.Items(th, core.ToneWarn, change...)))
		}
		if len(kept) > 0 {
			rows = append(rows, kit.Part(th, w.T("Already off"), kit.Items(th, core.ToneGood, kept...)))
		}
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Blank slate"), Width: kit.DialogWidth(win.W, 76), Role: m.RoleDanger, OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "setup-blank-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, AutoFocus: true, OnClick: p.close}),
			m.Button(m.ButtonProps{ID: "setup-blank-yes", Label: w.T("Turn them off"), Variant: m.ButtonSolid, Role: m.RoleDanger, Compact: true,
				Loading: busy, Disabled: !preview.Ready || len(change) == 0, OnClick: apply}),
		),
	}, m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})
