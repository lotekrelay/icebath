package skills

import (
	"context"
	"errors"
	"slices"

	"google.golang.org/protobuf/proto"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// installFrom asks for a skill's name or address and for its install options.
func installFrom(env *kit.Env, start *skillsv1.StageRequest) {
	env.Ask(kit.T("Install a skill"), kit.FormProps{
		Message: start, Only: []string{"identifier", "category", "name", "source", "reinstall", "yes", "force"}, Yes: kit.T("Install"),
		Labels: map[string]string{
			"identifier": kit.T("Skill"), "category": kit.T("Category"), "name": kit.T("Name"), "source": kit.T("Registry"),
			"reinstall": kit.T("Replace the installed copy"), "yes": kit.T("Install without asking again"),
			"force": kit.T("Install despite warnings"),
		},
		Hints: map[string]string{
			"identifier": kit.T("Its name in the hub, such as official/research/arxiv, or a web address that points to a SKILL.md file."),
			"category":   kit.T("The folder to install it in. If you leave it empty, the hub decides."),
			"name":       kit.T("Only needed for a web address when the file does not contain the skill's name."),
			"source":     kit.T("Leave it empty to search every registry."),
			"reinstall":  kit.T("The scan still decides whether it is safe."),
			"yes":        kit.T("Otherwise you see the scan results first and then decide."),
			"force":      kit.T("Replaces the installed copy without asking. Skills rated dangerous by the scan are still refused."),
		},
		Choices: map[string][]kit.Choice{"source": registries()},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*skillsv1.StageRequest)
			if request.GetIdentifier() == "" {
				return errors.New(kit.T("Enter the skill to install."))
			}
			stage(env, request)
			return nil
		},
	})
}

// stage downloads and scans a skill as a task. Depending on the outcome, it then asks whether to install the skill, asks for a
// missing name, or offers another try.
func stage(env *kit.Env, request *skillsv1.StageRequest) {
	request = proto.CloneOf(request)
	request.Scope = scopeOf(env)
	var end *skillsv1.StageResponse
	var log *kit.Log
	env.Task(kit.Task{
		Title: kit.T("Download %s", request.GetIdentifier()),
		Run: func(ctx context.Context, l *kit.Log) error {
			log = l
			log.Progress(kit.T("Downloading and scanning"), 0, 0)
			stream, err := service(env).Stage(ctx, request)
			if err != nil {
				return err
			}
			err = kit.Each(stream, func(r *skillsv1.StageResponse) {
				say(log, r.GetLine())
				if r.GetDone() {
					end = r
				}
			})
			if err != nil {
				return err
			}
			return ended(log, end.GetDone(), end.GetOutcome())
		},
		Done: func(error) {
			switch end.GetOutcome() {
			case skillsv1.Outcome_OUTCOME_INSTALLED:
				touch()
			case skillsv1.Outcome_OUTCOME_STAGED:
				review(env, log, []*skillsv1.Pending{end.GetPending()})
			case skillsv1.Outcome_OUTCOME_NEEDS_NAME:
				nameIt(env, request)
			default:
				again(env, request, end)
			}
		},
	})
}

// ended writes an install's outcome to the log, and returns an error if the install failed.
func ended(log *kit.Log, done bool, outcome skillsv1.Outcome) error {
	if !done {
		return errCut()
	}
	switch outcome {
	case skillsv1.Outcome_OUTCOME_INSTALLED:
		log.Say(style.Success, kit.T("The skill is installed. New sessions can use it."))
	case skillsv1.Outcome_OUTCOME_STAGED:
		log.Say(style.Primary, kit.T("The skill is ready to install and needs your approval."))
	case skillsv1.Outcome_OUTCOME_NEEDS_NAME:
		log.Say(style.Primary, kit.T("The file does not contain the skill's name, so you need to enter it."))
	case skillsv1.Outcome_OUTCOME_FAILED:
		return errors.New(kit.T("The skill was not installed. See the log for the reason."))
	default:
		log.Quiet(kit.T("Nothing was changed."))
	}
	return nil
}

// nameIt asks for a skill's name when its file does not contain it, and installs the skill with that name.
func nameIt(env *kit.Env, request *skillsv1.StageRequest) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Enter the skill's name"), Label: kit.T("Name"), Yes: kit.T("Continue"),
		Hint: kit.T("The file at %s does not contain the skill's name. Use lowercase letters and hyphens.", request.GetIdentifier()),
		Submit: func(_ context.Context, name string) error {
			next := proto.CloneOf(request)
			next.Name = name
			stage(env, next)
			return nil
		},
	})
}

// again offers another try when replacing the installed copy or ignoring the warnings could make the install succeed.
func again(env *kit.Env, request *skillsv1.StageRequest, end *skillsv1.StageResponse) {
	if !end.GetForceable() {
		return
	}
	next := proto.CloneOf(request)
	q := kit.Confirmation{Title: kit.T("Reinstall the skill"),
		Body: kit.T("%s is already installed. Replace that copy? Your changes to it are lost.", request.GetIdentifier())}
	next.Reinstall = true
	if end.GetOutcome() == skillsv1.Outcome_OUTCOME_FAILED {
		next.Force = true
		q = kit.Confirmation{Title: kit.T("Install despite the warnings"), Tone: style.Danger,
			Body: kit.T("The scan found risks in %s. The log lists them. Install it anyway? The agent follows a skill's instructions.",
				request.GetIdentifier())}
	}
	q.Run = func(context.Context) error {
		stage(env, next)
		return nil
	}
	env.Confirm(q)
}

// review shows the scan log and asks whether to install each downloaded skill.
func review(env *kit.Env, log *kit.Log, waiting []*skillsv1.Pending) {
	env.Dialog(kit.Dialog{Title: kit.T("Install the download?"), Width: style.Pct(80), Body: func(shut func()) element.Node {
		return reviewBody(reviewProps{log: log, waiting: waiting, shut: shut, name: func(url string) {
			nameIt(env, &skillsv1.StageRequest{Identifier: url})
		}})
	}})
}

// reviewProps are the props of reviewBody.
type reviewProps struct {
	log     *kit.Log
	waiting []*skillsv1.Pending
	name    func(url string) // Asks for a name for the skill at url, and installs the skill with it
	shut    func()
}

// reviewBody shows each downloaded skill with a button to install it and a button to discard it. Closing the dialog discards the
// remaining skills.
var reviewBody = component.New(func(c *state.Ctx, props reviewProps) element.Node {
	env := kit.Use(c)
	left, setLeft := state.UseState(c, props.waiting)
	open := state.UseRef(c, props.waiting)
	// In a short terminal the log shrinks first, so that the buttons stay visible.
	high := min(max(state.Use(c, app.Viewport).H-20, 3), 12)
	state.UseEffect(c, func() state.Cleanup {
		return func() {
			for _, p := range open.Current {
				env.Go(kit.T("Discard %s", p.GetName()), func(ctx context.Context) error { return discard(ctx, env, p) })
			}
		}
	}, state.OnMount)
	// settle removes a skill from the list, and closes the dialog after the last skill.
	settle := func(p *skillsv1.Pending) {
		open.Current = slices.DeleteFunc(slices.Clone(open.Current), func(o *skillsv1.Pending) bool { return o == p })
		setLeft(open.Current)
		if len(open.Current) == 0 {
			props.shut()
		}
	}
	rows := make([]element.Node, len(left))
	for i, p := range left {
		rows[i] = pendingRow(pendingProps{pending: p, name: props.name, settle: func() { settle(p) }}).Key(kit.Or(p.GetId(), p.GetUrl()))
	}
	return component.Col(component.Props{Gap: 1},
		kit.LogView(kit.LogProps{Log: props.log, Style: style.Style{Height: style.Cells(high)}}),
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: 12, MinHeight: 4}}},
			component.Col(component.Props{Gap: 1}, rows...)),
		kit.Quiet(kit.T("If you close this, the remaining skills are discarded.")),
	)
})

// discard deletes a downloaded skill that was not installed.
func discard(ctx context.Context, env *kit.Env, p *skillsv1.Pending) error {
	if p.GetId() == "" {
		return nil
	}
	_, err := service(env).Discard(ctx, &skillsv1.DiscardRequest{Scope: scopeOf(env), Id: p.GetId()})
	return err
}

// pendingProps are the props of pendingRow.
type pendingProps struct {
	pending *skillsv1.Pending
	name    func(url string)
	settle  func() // Called when the user has decided about the skill
}

// pendingRow asks whether to install a downloaded skill.
var pendingRow = component.New(func(c *state.Ctx, props pendingProps) element.Node {
	env := kit.Use(c)
	p := props.pending
	category, setCategory := state.UseState(c, p.GetCategory())
	if p.GetId() == "" {
		return component.Col(component.Props{Gap: 1},
			kit.Banner(style.Warning, kit.T("The file at %s does not contain the skill's name.", p.GetUrl())),
			kit.Buttons(kit.Action{Label: kit.T("Enter a name"), Primary: true, Do: func() {
				props.settle()
				props.name(p.GetUrl())
			}}))
	}
	from := p.GetSource()
	if p.GetOfficial() {
		from = kit.T("icebath itself")
	}
	hint := kit.T("The folder inside %s to install it in.", p.GetSkillsDir())
	if len(p.GetCategories()) > 0 {
		hint += " " + kit.T("Existing folders: %s.", names(p.GetCategories()))
	}
	return component.Col(component.Props{Gap: 1},
		component.Row(component.Props{Gap: 1}, kit.Strong(p.GetName()), kit.Quiet(kit.T("from %s", from))),
		component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: kit.T("Category")}, Hint: hint, Value: state.Bind(category, setCategory),
		}}}),
		kit.Buttons(
			kit.Action{Label: kit.T("Install"), Primary: true, Do: func() {
				props.settle()
				commit(env, p, category)
			}},
			kit.Action{Label: kit.T("Discard"), Tone: style.Danger, Run: func(ctx context.Context) error {
				err := discard(ctx, env, p)
				if err == nil {
					props.settle()
				}
				return err
			}},
		))
})

// commit installs a downloaded and scanned skill as a task.
func commit(env *kit.Env, p *skillsv1.Pending, category string) {
	env.Task(kit.Task{Title: kit.T("Install %s", p.GetName()), Run: func(ctx context.Context, log *kit.Log) error {
		stream, err := service(env).Commit(ctx, &skillsv1.CommitRequest{Scope: scopeOf(env), Id: p.GetId(), Category: category})
		if err != nil {
			return err
		}
		var end *skillsv1.CommitResponse
		err = kit.Each(stream, func(r *skillsv1.CommitResponse) {
			say(log, r.GetLine())
			if r.GetDone() {
				end = r
			}
		})
		touch()
		if err != nil {
			return err
		}
		return ended(log, end.GetDone(), end.GetOutcome())
	}})
}

// update asks whether to overwrite edits, and updates a hub skill as a task. An empty name updates every skill that has an update.
func update(env *kit.Env, name string) {
	title := kit.T("Update all skills")
	if name != "" {
		title = kit.T("Update %s", name)
	}
	env.Ask(title, kit.FormProps{
		Message: &skillsv1.UpdateRequest{Name: name}, Only: []string{"force"}, Yes: kit.T("Update"),
		Labels: map[string]string{"force": kit.T("Overwrite my changes")},
		Hints:  map[string]string{"force": kit.T("Otherwise, skills you have edited are not updated.")},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*skillsv1.UpdateRequest)
			request.Scope = scopeOf(env)
			env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Looking for updates"), 0, 0)
				stream, err := service(env).Update(ctx, request)
				if err != nil {
					return err
				}
				var end *skillsv1.UpdateResponse
				err = kit.Each(stream, func(r *skillsv1.UpdateResponse) {
					say(log, r.GetLine())
					if r.GetDone() {
						end = r
					}
				})
				touch()
				return finished(err, end.GetDone(), end.GetOk(), kit.T("Some skills could not be updated. See the log for the reason."))
			}})
			return nil
		},
	})
}

// audit asks how thoroughly to scan, and scans hub skills again as a task.
func audit(env *kit.Env, name string, installed []string) {
	choices := make([]kit.Choice, len(installed))
	for i, s := range installed {
		choices[i] = kit.Choice{Value: s}
	}
	env.Ask(kit.T("Scan for risks"), kit.FormProps{
		Message: &skillsv1.AuditRequest{Name: name}, Only: []string{"name", "deep"}, Yes: kit.T("Scan"),
		Labels:  map[string]string{"name": kit.T("Skill"), "deep": kit.T("Check Python scripts in depth")},
		Choices: map[string][]kit.Choice{"name": choices},
		Hints: map[string]string{
			"name": kit.T("Leave it empty to scan every skill from the hub."),
			"deep": kit.T("Also finds code that a script loads or generates while it runs."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*skillsv1.AuditRequest)
			request.Scope = scopeOf(env)
			env.Task(kit.Task{Title: kit.T("Scan for risks"), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Scanning"), 0, 0)
				stream, err := service(env).Audit(ctx, request)
				if err != nil {
					return err
				}
				var end *skillsv1.AuditResponse
				err = kit.Each(stream, func(r *skillsv1.AuditResponse) {
					say(log, r.GetLine())
					if r.GetDone() {
						end = r
					}
				})
				return finished(err, end.GetDone(), end.GetOk(), kit.T("The scan did not run. See the log for the reason."))
			}})
			return nil
		},
	})
}

// finished returns a task's error: the stream's error, an error for a stream that ended early, or the text in wrong if the task did
// not succeed.
func finished(err error, done, ok bool, wrong string) error {
	switch {
	case err != nil:
		return err
	case !done:
		return errCut()
	case !ok:
		return errors.New(wrong)
	}
	return nil
}
