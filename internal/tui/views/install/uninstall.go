package install

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	uninstallv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1/uninstallv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// uninstaller returns a client for the uninstall service.
func uninstaller(env *kit.Env) uninstallv1connect.UninstallServiceClient {
	return uninstallv1connect.NewUninstallServiceClient(env.Conn())
}

// Uninstall modes.
const (
	modeProgram    = "program"
	modeEverything = "everything"
	modeData       = "data"
)

// uninstallModes lists the modes in display order.
var uninstallModes = []string{modeProgram, modeEverything, modeData}

// modeWords returns a mode's name and a description of the things it removes.
func modeWords(mode string) (string, string) {
	switch mode {
	case modeEverything:
		return kit.T("Program and data"), kit.T("Removes icebath and profile data")
	case modeData:
		return kit.T("Data only"), kit.T("Removes profile data and keeps icebath installed")
	}
	return kit.T("Program only"), kit.T("Removes icebath and keeps all profile data")
}

// parseUninstall parses the /uninstall argument: a mode, and the profiles to remove data from. Without a profile, the uninstall
// covers all profiles.
func parseUninstall(arg string) *uninstallv1.Scope {
	scope := &uninstallv1.Scope{Mode: modeProgram}
	for _, word := range strings.Fields(arg) {
		if mode := strings.ToLower(word); slices.Contains(uninstallModes, mode) {
			scope.Mode = mode
		} else if name, ok := strings.CutPrefix(word, "@"); ok && name != "" {
			scope.Profiles = append(scope.Profiles, name)
		}
	}
	scope.EveryProfile = scope.GetMode() != modeProgram && len(scope.GetProfiles()) == 0
	return scope
}

// caller returns this process's ID and start time if the window is connected by address to a server on this computer, so that the
// uninstall leaves the process running. In all other cases it returns zeros, because the server does not need them.
func caller(env *kit.Env) (id, start int64) {
	at := env.Client.Reach()
	if at.Server == "" || at.Local || !icebath.SameComputer(at.Server) {
		return 0, 0
	}
	began, ok := proc.StartTime(os.Getpid())
	if !ok {
		return 0, 0
	}
	return int64(os.Getpid()), began
}

// uninstallView is the uninstall view. It shows the plan for the chosen scope and does not remove anything until the user types the
// confirmation word.
var uninstallView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	first := state.UseMemo(c, func() *uninstallv1.Scope { return parseUninstall(arg) }, state.On(arg))
	scope, setScope := state.UseState(c, first)
	plan := kit.UseQuery(c, func(ctx context.Context) (*uninstallv1.PlanResponse, error) {
		id, start := caller(env)
		return uninstaller(env).Plan(ctx, &uninstallv1.PlanRequest{Scope: scope, Pid: id, Start: start})
	}, scope)
	p := plan.Value
	current := plan.Loaded && plan.Err == nil && !plan.Pending
	return kit.Body(kit.BodyProps{
		About: kit.T("See what an uninstall stops, removes and keeps. Nothing is removed until you type a word to confirm."),
	},
		toolbar([]kit.Action{
			{Label: kit.T("What to remove"), Key: "m", Primary: true, Do: func() { chooseMode(env, scope, setScope) }},
			{Label: kit.T("Profiles"), Key: "p", Disabled: scope.GetMode() == modeProgram || !plan.Loaded,
				Do: func() { chooseProfiles(env, p.GetProfiles(), scope, setScope) }},
			{Label: kit.T("Uninstall"), Key: "u", Tone: style.Danger, Disabled: !current, Do: func() { confirmUninstall(env, p, plan.Reload) }},
			{Label: kit.T("Reload"), Key: "r", Do: plan.Reload},
		}),
		kit.Load(plan, func(p *uninstallv1.PlanResponse) element.Node { return uninstallPlan(env, p) }),
	)
})

// uninstallPlan shows the plan for an uninstall.
func uninstallPlan(env *kit.Env, p *uninstallv1.PlanResponse) element.Node {
	scope := p.GetScope()
	title, about := modeWords(scope.GetMode())
	computer := kit.Or(p.GetComputer(), kit.T("the server's computer"))
	where := kit.T("This is about %s, the server's computer. It is not the computer you are using.", computer)
	tone := style.Warning
	if p.GetLocal() {
		where, tone = kit.T("This is about %s, the computer you are using.", computer), style.Neutral
	}
	profiles := ""
	switch {
	case scope.GetMode() == modeProgram:
	case scope.GetEveryProfile():
		profiles = kit.T("All profiles and their shared data")
	default:
		profiles = strings.Join(scope.GetProfiles(), ", ")
	}
	client := ""
	if p.GetHere() {
		client = kit.T("The server runs inside this client, so the client ends with it")
	} else if p.GetCaller() > 0 {
		client = kit.T("Process %s keeps running until you close it", pid(p.GetCaller()))
	}
	stops, removes, keeps := 0, 0, 0
	for _, it := range p.GetItems() {
		switch {
		case !it.GetGoes():
			keeps++
		case it.GetRuns():
			stops++
		default:
			removes++
		}
	}
	items := slices.Clone(p.GetItems())
	slices.SortStableFunc(items, func(a, b *uninstallv1.Item) int { return fateOrder(a) - fateOrder(b) })
	return column(
		kit.Banner(tone, where),
		kit.Facts(
			kit.Fact{Label: kit.T("Removes"), Value: kit.T("%s. %s.", title, about)},
			kit.Fact{Label: kit.T("Profiles"), Value: profiles, Tone: style.Danger},
			kit.Fact{Label: kit.T("This client"), Value: client},
			kit.Fact{Label: kit.T("Summary"), Value: kit.T("%d to stop, %d to remove, %d to keep", stops, removes, keeps)},
		),
		lead(kit.Table(kit.TableProps[*uninstallv1.Item]{
			OnOpen: func(it *uninstallv1.Item) { showItem(env, it) },
			Label:  kit.T("Plan"), Items: items, NoSort: true, Empty: kit.T("There is nothing to remove."),
			Key: func(it *uninstallv1.Item) string {
				return it.GetTitle() + "\x00" + it.GetWhere() + "\x00" + it.GetProfile()
			},
			Columns: []kit.Column[*uninstallv1.Item]{
				{Title: kit.T("Action"), Width: 9, Text: func(it *uninstallv1.Item) string { words, _ := fate(it); return words },
					Tone: func(it *uninstallv1.Item) style.Tone { _, tone := fate(it); return tone }},
				{Title: kit.T("Item"), Width: style.Fr(2), Text: func(it *uninstallv1.Item) string { return it.GetTitle() }},
				{Title: kit.T("Where"), Width: style.Fr(3), Text: func(it *uninstallv1.Item) string { return it.GetWhere() }},
				{Title: kit.T("Profile"), Width: 12, Text: func(it *uninstallv1.Item) string { return it.GetProfile() }},
				{Title: kit.T("Why it stays"), Width: style.Fr(2), Quiet: true, Text: func(it *uninstallv1.Item) string { return it.GetKept() }},
			},
		})),
	)
}

// showItem shows a plan item with its full path.
func showItem(env *kit.Env, it *uninstallv1.Item) {
	words, tone := fate(it)
	belongs := kit.T("Profile data")
	switch {
	case it.GetProgram() && it.GetData():
		belongs = kit.T("The program and profile data")
	case it.GetProgram():
		belongs = kit.T("The program")
	}
	env.Show(it.GetTitle(), kit.Facts(
		kit.Fact{Label: kit.T("Action"), Value: words, Tone: tone},
		kit.Fact{Label: kit.T("Where"), Value: it.GetWhere()},
		kit.Fact{Label: kit.T("Profile"), Value: it.GetProfile()},
		kit.Fact{Label: kit.T("Belongs to"), Value: belongs},
		kit.Fact{Label: kit.T("Runs right now"), Value: yes(it.GetRuns())},
		kit.Fact{Label: kit.T("Why it stays"), Value: it.GetKept()},
	))
}

// fate describes an uninstall's action on an item.
func fate(it *uninstallv1.Item) (string, style.Tone) {
	switch {
	case !it.GetGoes():
		return kit.T("Keep"), style.Success
	case it.GetRuns():
		return kit.T("Stop"), style.Warning
	}
	return kit.T("Remove"), style.Danger
}

// fateOrder returns an item's sort position in the plan: items to stop, then items to remove, then items to keep.
func fateOrder(it *uninstallv1.Item) int {
	switch {
	case !it.GetGoes():
		return 2
	case it.GetRuns():
		return 0
	}
	return 1
}

// chooseMode asks what to remove.
func chooseMode(env *kit.Env, now *uninstallv1.Scope, set func(*uninstallv1.Scope)) {
	options := make([]kit.Choice, len(uninstallModes))
	for i, mode := range uninstallModes {
		title, about := modeWords(mode)
		options[i] = kit.Choice{Value: mode, Label: title, About: about}
	}
	env.Choose(kit.Choosing{Title: kit.T("What to remove"), Options: options, Pick: func(_ context.Context, mode string) error {
		next := &uninstallv1.Scope{Mode: mode}
		if mode != modeProgram {
			next.Profiles, next.EveryProfile = now.GetProfiles(), len(now.GetProfiles()) == 0
		}
		set(next)
		return nil
	}})
}

// chooseProfiles opens the dialog for choosing which profiles lose their data.
func chooseProfiles(env *kit.Env, all []string, now *uninstallv1.Scope, set func(*uninstallv1.Scope)) {
	env.Dialog(kit.Dialog{Title: kit.T("Profiles to remove"), Tone: style.Danger, Width: 64, Body: func(shut func()) element.Node {
		return profilesForm(profilesProps{all: all, now: now, shut: shut, set: set})
	}})
}

type profilesProps struct {
	all  []string
	now  *uninstallv1.Scope
	shut func()
	set  func(*uninstallv1.Scope)
}

// profilesForm is the form inside the chooseProfiles dialog.
var profilesForm = component.New(func(c *state.Ctx, props profilesProps) element.Node {
	start := props.now.GetProfiles()
	if props.now.GetEveryProfile() {
		start = props.all
	}
	chosen, setChosen := state.UseState(c, start)
	options := make([]component.Choice[string], len(props.all))
	for i, name := range props.all {
		options[i] = component.Choice[string]{Item: component.Item{Label: name}, Value: name}
	}
	return component.Col(component.Props{Gap: 1},
		component.MultiSelect(component.MultiSelectProps[string]{
			Field: component.Field[[]string]{
				Props: component.Props{Label: kit.T("Profiles"), AutoFocus: true, Style: style.Style{MaxHeight: 12}},
				Hint:  kit.T("These profiles lose their data. If you choose all of them, their shared data is removed too."),
				Value: state.Bind(chosen, setChosen),
			},
			Choices: component.Choices[string]{Options: options},
		}),
		kit.Buttons(
			kit.Action{Label: kit.T("Show the plan"), Primary: true, Disabled: len(chosen) == 0, Do: func() {
				next := &uninstallv1.Scope{Mode: props.now.GetMode(), EveryProfile: len(chosen) == len(props.all)}
				if !next.GetEveryProfile() {
					next.Profiles = chosen
				}
				props.set(next)
				props.shut()
			}},
			kit.Action{Label: kit.T("Cancel"), Do: props.shut},
		),
	)
})

// confirmUninstall asks for the plan's confirmation word and then runs the uninstall.
func confirmUninstall(env *kit.Env, p *uninstallv1.PlanResponse, reload func()) {
	title, _ := modeWords(p.GetScope().GetMode())
	env.Prompt(kit.Prompt{
		Title: kit.T("Uninstall: %s", title), Label: kit.T("Type %s to confirm", p.GetConfirm()), Yes: kit.T("Uninstall permanently"),
		Hint: kit.T("This stops and removes what the plan lists on %s. It cannot be undone.",
			kit.Or(p.GetComputer(), kit.T("the server's computer"))),
		Submit: func(_ context.Context, word string) error {
			if strings.TrimSpace(word) != p.GetConfirm() {
				return errors.New(kit.T("The word is %s. Nothing was removed.", p.GetConfirm()))
			}
			runUninstall(env, p, reload)
			return nil
		},
	})
}

// runUninstall runs the planned uninstall as a task.
func runUninstall(env *kit.Env, p *uninstallv1.PlanResponse, reload func()) {
	env.Task(kit.Task{Title: kit.T("Uninstall"), Done: func(error) { reload() }, Run: func(ctx context.Context, log *kit.Log) error {
		id, start := caller(env)
		stream, err := uninstaller(env).Run(ctx, &uninstallv1.RunRequest{
			Scope: p.GetScope(), Confirm: p.GetConfirm(), Pid: id, Start: start, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		ended := false
		err = kit.Each(stream, func(e *uninstallv1.Event) {
			switch {
			case e.GetDone() != nil:
				words, tone := uninstalled(e.GetDone())
				log.Say(tone, words)
			case e.GetAccount() != nil:
				ended = true
				logAccount(log, e.GetAccount())
			case e.GetStep() != "":
				log.Progress(e.GetStep(), 0, 0)
			}
		})
		if ended {
			// If the uninstall stops the server, the connection can close before the stream ends.
			return nil
		}
		return err
	}})
}

// uninstalled describes the result for an item.
func uninstalled(d *uninstallv1.Done) (string, style.Tone) {
	name := d.GetTitle()
	if d.GetWhere() != "" {
		name += " (" + d.GetWhere() + ")"
	}
	var said string
	tone := style.Success
	switch d.GetOutcome() {
	case "stopped":
		said = kit.T("Stopped: %s.", name)
	case "removed":
		said = kit.T("Removed: %s.", name)
	case "later":
		said, tone = kit.T("Will be removed after icebath stops: %s.", name), style.Warning
	case "kept":
		said, tone = kit.T("Kept: %s.", name), style.Neutral
	case "failed":
		said, tone = kit.T("Failed: %s.", name), style.Danger
	default:
		said, tone = kit.Humanize(d.GetOutcome())+": "+name+".", style.Neutral
	}
	return strings.TrimSpace(said + " " + d.GetWhy()), tone
}

// logAccount writes an uninstall's result to the log.
func logAccount(log *kit.Log, a *uninstallv1.Account) {
	failed := 0
	for _, d := range a.GetDone() {
		if d.GetOutcome() == "failed" {
			failed++
		}
	}
	if failed > 0 {
		log.Say(style.Danger, kit.N(failed, "%d item could not be removed.", "%d items could not be removed.", failed))
	} else {
		log.Say(style.Success, kit.T("The uninstall is done."))
	}
	if a.GetLater() != "" {
		log.Line(kit.T("The remaining items are removed after icebath stops. You can find the log in %s.", a.GetLater()))
	}
	for _, note := range a.GetNotes() {
		log.Line(note)
	}
	switch {
	case a.GetEnds() && a.GetHere():
		log.Say(style.Warning, kit.T("The server stops right away, and this client ends with it."))
	case a.GetEnds():
		log.Say(style.Warning, kit.T("The server stops right away."))
	}
}
