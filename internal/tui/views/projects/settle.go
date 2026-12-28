package projects

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// ownedProps are ownedTab's props.
type ownedProps struct {
	repo  repository
	owned kit.Query[*worktreesv1.OwnedResponse]
}

// ownedTab lists the worktrees that the chat's session owns.
var ownedTab = component.New(func(c *state.Ctx, props ownedProps) element.Node {
	r := props.repo
	if r.session.ID == "" {
		return noSession(r.env, kit.T("The chat has no session yet. Worktrees show here when the session owns them."))
	}
	trees := props.owned.Value.GetTrees()
	gone := slices.ContainsFunc(trees, func(t *worktreesv1.OwnedTree) bool { return !t.GetPresent() })
	return kit.Body(kit.BodyProps{
		Plain: true, Group: kit.T("This session"),
		About: kit.T("When the session ends, worktrees with unsaved work stay and all others are removed. You can settle them sooner."),
		Actions: []kit.Action{
			{Label: kit.T("Settle all"), Key: "w", Disabled: len(trees) == 0, Do: func() { r.finish(trees, "", "") }},
			{Label: kit.T("Recreate removed worktree"), Key: "c", Disabled: !gone, Run: r.recreate},
		},
	}, kit.Load(props.owned, func(o *worktreesv1.OwnedResponse) element.Node {
		return kit.Table(kit.TableProps[*worktreesv1.OwnedTree]{
			Label: kit.T("This session's worktrees"), Items: o.GetTrees(),
			Key:    func(t *worktreesv1.OwnedTree) string { return t.GetTree().GetPath() },
			Empty:  kit.T("This session does not own any worktrees. Use \"New worktree\" to create a worktree for the session."),
			OnOpen: func(t *worktreesv1.OwnedTree) { r.open(t.GetTree(), ownedFacts(t)...) },
			Columns: []kit.Column[*worktreesv1.OwnedTree]{
				{Title: kit.T("Worktree"), Width: style.Fr(2), Text: func(t *worktreesv1.OwnedTree) string { return baseOf(t.GetTree().GetPath()) }},
				{Title: kit.T("Branch"), Width: style.Fr(2), Text: func(t *worktreesv1.OwnedTree) string { return t.GetTree().GetBranch() }},
				{Title: kit.T("State"), Width: 20, Text: func(t *worktreesv1.OwnedTree) string { said, _ := ownedState(t); return said },
					Tone: func(t *worktreesv1.OwnedTree) style.Tone { _, tone := ownedState(t); return tone }},
				{Title: kit.T("Created"), Width: 17, Text: func(t *worktreesv1.OwnedTree) string { return kit.Short(at(t.GetMade())) }},
				{Title: kit.T("Last settled"), Width: style.Fr(2), Quiet: true, Text: func(t *worktreesv1.OwnedTree) string { return settledSaid(t.GetSettled()) }},
			},
			Actions: func(t *worktreesv1.OwnedTree) []kit.Action {
				if !t.GetPresent() {
					return nil
				}
				return r.treeActions(t.GetTree(), r.session.ID)
			},
		})
	}))
})

// ownedState returns the state and color for a session's worktree, which can be removed already.
func ownedState(t *worktreesv1.OwnedTree) (string, style.Tone) {
	if !t.GetPresent() {
		return kit.T("Removed"), style.Neutral
	}
	return treeState(t.GetState())
}

// ownedFacts returns the session's details about a worktree that it owns.
func ownedFacts(t *worktreesv1.OwnedTree) []kit.Fact {
	how := kit.T("Created for the session later")
	if t.GetStarted() {
		how = kit.T("The session started here")
	}
	return []kit.Fact{
		{Label: kit.T("In this session"), Value: how},
		{Label: kit.T("Branched from"), Value: t.GetBase()},
		{Label: kit.T("Created"), Value: kit.When(at(t.GetMade()))},
		{Label: kit.T("Last settled"), Value: joined(settledSaid(t.GetSettled()), settledWhen(t.GetSettled()))},
		{Label: kit.T("Archive"), Value: t.GetSettled().GetArchive()},
	}
}

// settledSaid describes the last result of settling a worktree. It is empty if the worktree was never settled.
func settledSaid(s *worktreesv1.Settled) string {
	if s == nil {
		return ""
	}
	said := kit.Humanize(s.GetOutcome())
	switch s.GetOutcome() {
	case "kept":
		said = kit.T("Kept")
	case "removed":
		said = kit.T("Removed")
	case "archived":
		said = kit.T("Archived")
	case "discarded":
		said = kit.T("Discarded")
	}
	if s.GetReason() != "" {
		said += ", " + s.GetReason()
	}
	return said
}

// settledWhen returns the time when a worktree was last settled, or an empty string.
func settledWhen(s *worktreesv1.Settled) string {
	if s.GetAt() == nil {
		return ""
	}
	return kit.When(at(s.GetAt()))
}

// create asks for a new worktree. The session can move into it, own it without moving, or leave it without an owner.
func (r repository) create(name string) {
	if r.session.ID == "" {
		r.make(name, "")
		return
	}
	options := []kit.Choice{
		{Value: "open", Label: kit.T("Move the session into it"), About: kit.T("Its next commands and changes happen there.")},
	}
	if r.root != "" {
		options = append(options,
			kit.Choice{Value: "own", Label: kit.T("Give it to the session"), About: kit.T("The session does not move. It settles the worktree when it ends.")},
			kit.Choice{Value: "free", Label: kit.T("Leave it without an owner"), About: kit.T("It stays until a session works in it.")},
		)
	}
	r.env.Choose(kit.Choosing{Title: kit.T("New worktree"), Options: options, Pick: func(_ context.Context, value string) error {
		switch value {
		case "own":
			r.make(name, r.session.ID)
		case "free":
			r.make(name, "")
		default:
			r.openNew(name)
		}
		return nil
	}})
}

// nameHint is the help text for a worktree name field.
func nameHint() string {
	return kit.T("Sets the folder and branch name. Leave it empty to get a name automatically.")
}

// openNew asks for a name, creates a worktree from the session's folder, and moves the session into it.
func (r repository) openNew(name string) {
	r.env.Prompt(kit.Prompt{
		Title: kit.T("New worktree"), Label: kit.T("Name"), Value: name, Hint: nameHint(), Optional: true, Yes: kit.T("Create"),
		Submit: func(ctx context.Context, name string) error {
			answer, err := worktreeService(r.env).Open(ctx, &worktreesv1.OpenRequest{
				SessionId: r.session.ID, Name: strings.TrimSpace(name), RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			r.tell(kit.T("The session moved to its new worktree"), answer.GetLines())
			return nil
		},
	})
}

// make asks for a name and creates a worktree in the repository. If session is empty, the worktree has no owner.
func (r repository) make(name, session string) {
	only := []string{"name"}
	if session != "" {
		only = append(only, "started")
	}
	r.env.Ask(kit.T("New worktree"), kit.FormProps{
		Message: &worktreesv1.CreateRequest{Directory: r.folder, Name: name, SessionId: session}, Only: only, Yes: kit.T("Create"),
		Labels: map[string]string{"name": kit.T("Name"), "started": kit.T("The session starts here")},
		Hints: map[string]string{
			"name":    nameHint(),
			"started": kit.T("The server records it as the session's first worktree, and looks for old worktrees in the repository to clean up."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := worktreeService(r.env).Create(ctx, m.(*worktreesv1.CreateRequest))
			if err != nil {
				return err
			}
			r.tell(kit.T("Worktree created"), answer.GetLines())
			return nil
		},
	})
}

// tell shows the server's report and reloads the view.
func (r repository) tell(title string, lines []string) {
	r.reload()
	if len(lines) < 2 {
		r.env.Notify(style.Success, title, strings.Join(lines, ""))
		return
	}
	r.env.Show(title, component.Text(strings.Join(lines, "\n")))
}

// recreate creates the session's removed worktree again.
func (r repository) recreate(ctx context.Context) error {
	answer, err := worktreeService(r.env).Recreate(ctx, &worktreesv1.RecreateRequest{SessionId: r.session.ID, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	if answer.GetPath() == "" {
		r.env.Notify(style.Neutral, kit.T("Nothing to recreate"), kit.T("The session's folder already exists."))
	} else {
		r.env.Notify(style.Success, kit.T("Worktree recreated"), answer.GetPath())
	}
	r.reload()
	return nil
}

// restore asks where to restore an archived worktree.
func (r repository) restore(name, path string) {
	r.env.Ask(kit.T("Restore %s", name), kit.FormProps{
		Message: &worktreesv1.RestoreRequest{Directory: r.folder, Name: name, Path: path}, Only: []string{"path"}, Yes: kit.T("Restore"),
		Labels: map[string]string{"path": kit.T("Folder")},
		Hints:  map[string]string{"path": kit.T("The full path for the restored folder. Leave it empty to use the original folder.")},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := worktreeService(r.env).Restore(ctx, m.(*worktreesv1.RestoreRequest))
			switch {
			case err != nil:
				return err
			case answer.GetError() != "":
				return errors.New(answer.GetError())
			}
			lines := []string{kit.T("The folder is %s.", answer.GetPath())}
			if answer.GetDetached() {
				lines = append(lines, kit.T("It is not on a branch, because its branch has changed or is in use elsewhere. Its commit is %s.", answer.GetHead()))
			} else {
				lines = append(lines, kit.T("It is on the branch %s.", answer.GetBranch()))
			}
			for _, said := range skipped(answer.GetSkipped()) {
				lines = append(lines, kit.T("The archive does not include %s.", said))
			}
			r.tell(kit.T("Worktree restored"), lines)
			return nil
		},
	})
}

// settleChoices returns the ways to settle a worktree. The first choice is the server's own rule.
func settleChoices() []kit.Choice {
	return []kit.Choice{
		{Value: "", Label: kit.T("Let the server decide"), About: kit.T("It is removed if no work is lost, and stays otherwise.")},
		{Value: "keep", Label: kit.T("Keep it"), About: kit.T("It stays unchanged, with or without unsaved work.")},
		{Value: "archive", Label: kit.T("Archive it"), About: kit.T("Its work is saved, and it is removed. You can restore it later.")},
		{Value: "discard", Label: kit.T("Discard it"), About: kit.T("It is removed with its changes and its branch.")},
	}
}

// settle asks what to do with a worktree and does it. The given session settles the worktree. If session is empty, the owner does.
func (r repository) settle(t *worktreesv1.Tree, session string) {
	run := func(ctx context.Context, choice string) error {
		answer, err := worktreeService(r.env).Settle(ctx, &worktreesv1.SettleRequest{
			Tree: t, Choice: choice, SessionId: session, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		title := kit.T("Worktree kept")
		if answer.GetGone() {
			title = kit.T("Worktree removed")
		}
		lines := answer.GetLines()
		if len(lines) == 0 {
			lines = []string{settledSaid(answer.GetSettled())}
		}
		r.tell(title, lines)
		return nil
	}
	options := settleChoices()
	options[0].Value = "rule" // Every option in the list needs its own value.
	r.env.Choose(kit.Choosing{Title: kit.T("What should happen to %s?", baseOf(t.GetPath())), Options: options,
		Pick: func(ctx context.Context, choice string) error {
			switch choice {
			case "rule":
				return run(ctx, "")
			case "discard":
				r.env.Confirm(kit.Confirmation{
					Title: kit.T("Discard the worktree"), Tone: style.Danger, Yes: kit.T("Discard"),
					Body: kit.T("Remove %s with its uncommitted changes and its branch? You cannot restore this work.", t.GetPath()),
					Run:  func(ctx context.Context) error { return run(ctx, "discard") },
				})
				return nil
			}
			return run(ctx, choice)
		}})
}

// finish asks what to do with each of the session's worktrees, and settles them all. The dialog starts with choice for all worktrees
// and shows the text in why above the choices, if there is any.
func (r repository) finish(trees []*worktreesv1.OwnedTree, choice, why string) {
	r.env.Dialog(kit.Dialog{Title: kit.T("Settle the session's worktrees"), Width: 84, Body: func(shut func()) element.Node {
		return finishBody(finishProps{repo: r, trees: trees, choice: choice, why: why, shut: shut})
	}})
}

// finishProps are finishBody's props.
type finishProps struct {
	repo   repository
	trees  []*worktreesv1.OwnedTree
	choice string
	why    string
	shut   func()
}

// sameChoice means that a worktree uses the choice for all worktrees.
const sameChoice = "same"

// finishBody asks for a choice for all of the session's worktrees, and lets the user override it for each worktree.
func finishBody(props finishProps) element.Node {
	return element.New(renderFinish, props)
}

func renderFinish(c *state.Ctx, props finishProps) element.Node {
	r := props.repo
	all, setAll := state.UseState(c, props.choice)
	own, setOwn := state.UseState(c, map[string]string{})
	pick := func(label, value string, options []kit.Choice, set func(string)) element.Node {
		choices := make([]component.Choice[string], len(options))
		for i, o := range options {
			choices[i] = component.Choice[string]{Item: component.Item{ID: kit.Or(o.Value, "rule"), Label: o.Label, Description: o.About}, Value: o.Value}
		}
		return component.Select(component.SelectProps[string]{
			Field:   component.Field[string]{Props: component.Props{Key: label, Label: label}, Value: state.Bind(value, set)},
			Choices: component.Choices[string]{Options: choices},
		})
	}
	request := &worktreesv1.FinishRequest{SessionId: r.session.ID, Choice: all, Choices: map[string]string{}, RequestId: uuid.NewString()}
	var lost []string
	fields := []element.Node{pick(kit.T("All worktrees"), all, settleChoices(), setAll)}
	each := append([]kit.Choice{{Value: sameChoice, Label: kit.T("Same as all worktrees")}}, settleChoices()[1:]...)
	for _, t := range props.trees {
		path := t.GetTree().GetPath()
		if !t.GetPresent() {
			continue
		}
		choice := kit.Or(own[path], sameChoice)
		if choice != sameChoice {
			request.Choices[path] = choice
		}
		if choice == "discard" || choice == sameChoice && all == "discard" {
			lost = append(lost, path)
		}
		said, _ := treeState(t.GetState())
		fields = append(fields, pick(joined(baseOf(path), said), choice, each, func(next string) {
			changed := map[string]string{path: next}
			for p, was := range own {
				if p != path {
					changed[p] = was
				}
			}
			setOwn(changed)
		}))
	}
	send := func() {
		props.shut()
		if len(lost) == 0 {
			r.env.Go(kit.T("Settle the worktrees"), func(ctx context.Context) error { return r.finished(ctx, request) })
			return
		}
		r.env.Confirm(kit.Confirmation{
			Title: kit.T("Discard worktrees"), Tone: style.Danger, Yes: kit.T("Discard"),
			Body: kit.T("These worktrees are removed with their uncommitted changes and branches. You cannot restore them:\n%s", strings.Join(lost, "\n")),
			Run:  func(ctx context.Context) error { return r.finished(ctx, request) },
		})
	}
	var why element.Node
	if props.why != "" {
		why = kit.Banner(style.Warning, props.why)
	}
	return component.Col(component.Props{Gap: 1},
		why,
		component.Col(component.Props{Gap: 1}, fields...),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End}, kit.Buttons(
			kit.Action{Label: kit.T("Cancel"), Do: props.shut},
			kit.Action{Label: kit.T("Settle"), Primary: true, Do: send},
		)),
	)
}

// finished settles the session's worktrees, and asks again about the worktrees that stay because of unsaved work.
func (r repository) finished(ctx context.Context, request *worktreesv1.FinishRequest) error {
	answer, err := worktreeService(r.env).Finish(ctx, request)
	if err != nil {
		return err
	}
	lines := answer.GetLines()
	var pending []*worktreesv1.OwnedTree
	for _, t := range answer.GetTrees() {
		if t.GetPending() {
			pending = append(pending, t.GetTree())
		}
	}
	if len(pending) > 0 {
		r.reload()
		why := kit.N(len(pending), "%d worktree stays because it has unsaved work. Choose what to do with it, or cancel to keep it.",
			"%d worktrees stay because they have unsaved work. Choose what to do with them, or cancel to keep them.", len(pending))
		r.finish(pending, "", why)
		return nil
	}
	if len(lines) == 0 {
		lines = []string{kit.T("The session's worktrees were already settled.")}
	}
	r.tell(kit.T("Worktrees settled"), lines)
	return nil
}

// prune asks what to clean up, and shows a preview before anything is removed.
func (r repository) prune(start *worktreesv1.PruneRequest) {
	request := proto.CloneOf(start)
	request.Directory = r.folder
	r.env.Ask(kit.T("Clean up"), kit.FormProps{
		Message: request, Only: []string{"older_than", "trees_only", "branches_only", "sweep", "keep"}, Yes: kit.T("Preview"),
		Labels: map[string]string{
			"older_than": kit.T("Unused for this many days"), "trees_only": kit.T("Keep all branches"),
			"branches_only": kit.T("Keep all worktrees"), "sweep": kit.T("Run regular maintenance first"), "keep": kit.T("Worktree to keep"),
		},
		Hints: map[string]string{
			"older_than":    kit.T("Leave it empty to ignore the age."),
			"trees_only":    kit.T("Removes only worktrees."),
			"branches_only": kit.T("Removes only branches, and only if another branch has all their commits."),
			"sweep":         kit.T("Archives unused worktrees with unsaved work, drops old archives according to the settings, and forgets missing folders."),
			"keep":          kit.T("The full path to a worktree that must stay, such as the session's worktree."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*worktreesv1.PruneRequest)
			if request.GetTreesOnly() && request.GetBranchesOnly() {
				return errorSaid(kit.T("You chose to keep all branches and all worktrees, so there is nothing to clean up."))
			}
			plan := proto.CloneOf(request)
			plan.DryRun = true
			answer, err := worktreeService(r.env).Prune(ctx, plan)
			if err != nil {
				return err
			}
			r.env.Push(kit.T("Clean up"), prunePlan(pruneProps{repo: r, request: request, plan: answer}))
			return nil
		},
	})
}

// pruneProps are prunePlan's props.
type pruneProps struct {
	repo    repository
	request *worktreesv1.PruneRequest
	plan    *worktreesv1.PruneResponse
}

// prunePlan shows a cleanup preview, and runs the cleanup when the user confirms it.
var prunePlan = component.New(func(c *state.Ctx, props pruneProps) element.Node {
	r, plan := props.repo, props.plan
	nothing := len(plan.GetActions()) == 0
	carry := kit.Action{Label: kit.T("Clean up now"), Key: "y", Primary: true, Tone: style.Danger, Disabled: nothing,
		Confirm: kit.N(len(plan.GetActions()), "Run %d cleanup step? Removed files are deleted from the disk.",
			"Run %d cleanup steps? Removed files are deleted from the disk.", len(plan.GetActions())),
		Do: func() {
			request := proto.CloneOf(props.request)
			request.RequestId = uuid.NewString()
			r.env.Back()
			r.env.Task(kit.Task{Title: kit.T("Clean up"), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Cleaning up"), 0, 0)
				done, err := worktreeService(r.env).Prune(ctx, request)
				if err != nil {
					return err
				}
				for _, said := range done.GetActions() {
					log.Line(said)
				}
				for _, t := range done.GetPreserved() {
					log.Quiet(kit.T("%s stays: %s", t.GetName(), t.GetReason()))
				}
				if len(done.GetActions()) == 0 {
					log.Say(style.Success, kit.T("There was nothing left to clean up."))
				}
				r.reload()
				return nil
			}})
		}}
	said := kit.T("Nothing to clean up. Every worktree and branch has work in it or is in use.")
	if !nothing {
		said = strings.Join(plan.GetActions(), "\n")
	}
	var sweep, kept element.Node
	if len(plan.GetSweep()) > 0 {
		sweep = kit.Section(kit.T("Regular maintenance"), kit.Table(kit.TableProps[*worktreesv1.Decision]{
			Label: kit.T("Regular maintenance"), Items: plan.GetSweep(), Key: (*worktreesv1.Decision).GetPath, Rows: 8,
			Columns: []kit.Column[*worktreesv1.Decision]{
				{Title: kit.T("Worktree"), Width: style.Fr(1), Text: (*worktreesv1.Decision).GetName},
				{Title: kit.T("Action"), Width: 22, Text: func(d *worktreesv1.Decision) string { said, _ := verdict(d.GetAction()); return said },
					Tone: func(d *worktreesv1.Decision) style.Tone { _, tone := verdict(d.GetAction()); return tone }},
				{Title: kit.T("Unused for"), Width: 14, Text: func(d *worktreesv1.Decision) string { return days(d.GetAgeHours() / 24) }},
				{Title: kit.T("Limit"), Width: 14, Text: func(d *worktreesv1.Decision) string { return limit(d.GetTierHours()) }},
				{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: (*worktreesv1.Decision).GetReason},
			},
		}))
	}
	if len(plan.GetPreserved()) > 0 {
		kept = kit.Section(kit.T("Kept because of unsaved work"), kit.Table(kit.TableProps[*worktreesv1.TreeRecord]{
			Label: kit.T("Kept because of unsaved work"), Items: plan.GetPreserved(), Key: (*worktreesv1.TreeRecord).GetPath, Rows: 8,
			Columns: []kit.Column[*worktreesv1.TreeRecord]{
				{Title: kit.T("Worktree"), Width: style.Fr(1), Text: (*worktreesv1.TreeRecord).GetName},
				{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: (*worktreesv1.TreeRecord).GetReason},
			},
		}))
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Nothing has changed yet. This is a cleanup preview for %s.", plan.GetRepo()), Scroll: true,
		Actions: []kit.Action{carry, {Label: kit.T("Back"), Key: "b", Do: func() { r.env.Back() }}},
	}, kit.Section(kit.T("Steps"), component.Text(said)), sweep, kept)
})

// limit returns how long a worktree must be unused before regular maintenance acts on it, or a dash if the time is not known.
func limit(hours float64) string {
	if hours <= 0 {
		return "-"
	}
	return days(hours / 24)
}
