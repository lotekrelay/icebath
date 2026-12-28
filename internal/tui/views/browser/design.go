package browser

import (
	"context"
	"errors"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	designv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/design/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/design/v1/designv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Design skill settings that the view changes.
const (
	designSection   = "skills.design"
	checksSetting   = "skills.design.impeccable_hooks"
	lintSetting     = "skills.design.hallmark_lint"
	projectsSetting = "skills.design.hallmark_lint_projects"
	engineSetting   = "skills.design.impeccable_engine"
)

// designView shows the design skill packs, the Impeccable engine, and the checks that the packs run. Its argument is a pack or a /design
// verb.
var designView = component.New(func(c *state.Ctx, to aim) element.Node {
	env := kit.Use(c)
	d := desk{env: env, profile: to.profile}
	client := designv1connect.NewDesignServiceClient(env.Conn())
	status := kit.UseQuery(c, func(ctx context.Context) (*designv1.StatusResponse, error) {
		return client.Status(ctx, &designv1.StatusRequest{Profile: d.profile})
	}, d.profile)
	set := useSettings(c, d, designSection, checksSetting)
	useChanged(c, set.stamp(), status.Reload)
	start, pack := "packs", to.verb()
	switch to.verb() {
	case "engine":
		start = "engine"
	case "lint", "checks":
		start = "checks"
	case "on", "off":
		pack = strings.ToLower(to.word(1))
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("The packs teach the agent to design pages and review documents."),
		Actions: []kit.Action{
			{Label: kit.T("Settings"), Key: "e", Do: func() { d.settings(designSection) }},
			{Label: kit.T("Reload"), Key: "r", Do: status.Reload},
		},
	},
		about(d.profile),
		kit.Load(status, func(r *designv1.StatusResponse) element.Node {
			p := designProps{desk: d, status: r, set: set, start: pack, reload: status.Reload}
			return kit.Tabs(start,
				kit.Tab{ID: "packs", Label: kit.T("Skill packs"), Content: packsTab(p)},
				kit.Tab{ID: "engine", Label: kit.T("Engine"), Content: engineTab(p)},
				kit.Tab{ID: "checks", Label: kit.T("Checks"), Content: checksTab(p)},
			)
		}),
	)
})

// designProps are the props for every part of the view.
type designProps struct {
	desk
	status *designv1.StatusResponse
	set    values
	start  string // Pack to select at first
	reload func()
}

// flip saves a toggle's opposite value.
func (p designProps) flip(title, key string, on bool) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		return p.save(ctx, title, p.reload, icebath.SettingValue{Key: key, Value: !on})
	}
}

// packsTab is the table for turning the packs on and off.
var packsTab = component.New(func(c *state.Ctx, props designProps) element.Node {
	env, packs := props.env, props.status.GetPacks()
	selected, row := useRow(c, packs, (*designv1.Pack).GetName, props.start)
	var detail element.Node
	if row != nil {
		p := *row
		commands := make([]string, len(p.GetSkills()))
		for i, skill := range p.GetSkills() {
			commands[i] = "/" + strings.TrimPrefix(skill, "/")
		}
		detail = kit.Panel(p.GetTitle(), scroll(
			component.Text(p.GetAbout()),
			kit.Facts(
				kit.Fact{Label: kit.T("State"), Value: onOff(p.GetOn()), Tone: inUse(p.GetOn())},
				kit.Fact{Label: kit.T("Version"), Value: p.GetVersion()},
				kit.Fact{Label: kit.T("Author"), Value: p.GetAuthor()},
				kit.Fact{Label: kit.T("License"), Value: p.GetLicense()},
				kit.Fact{Label: kit.T("Home page"), Value: p.GetHomepage()},
				kit.Fact{Label: kit.T("Skills"), Value: strings.Join(commands, ", ")},
				kit.Fact{Label: kit.T("Setting"), Value: p.GetSetting()},
			),
		))
	}
	return kit.Split("design-packs", 0.5, kit.Table(kit.TableProps[*designv1.Pack]{
		Label: kit.T("Skill packs"), Items: packs, Key: (*designv1.Pack).GetName, Selected: selected,
		Empty: kit.T("The server has no design skill packs."),
		Columns: []kit.Column[*designv1.Pack]{
			{Title: kit.T("State"), Width: 8, Text: func(p *designv1.Pack) string { return onOff(p.GetOn()) },
				Tone: func(p *designv1.Pack) style.Tone { return inUse(p.GetOn()) }},
			{Title: kit.T("Pack"), Width: style.Fr(2), Text: (*designv1.Pack).GetTitle},
			{Title: kit.T("Version"), Width: 10, Text: (*designv1.Pack).GetVersion},
			{Title: kit.T("Skills"), Width: 9, Align: style.End, Text: func(p *designv1.Pack) string { return kit.Number(len(p.GetSkills())) }},
		},
		Actions: func(p *designv1.Pack) []kit.Action {
			label := kit.T("Turn it on")
			if p.GetOn() {
				label = kit.T("Turn it off")
			}
			return []kit.Action{
				{Label: label, Key: "t", Primary: !p.GetOn(), Run: props.flip(p.GetTitle(), p.GetSetting(), p.GetOn())},
				{Label: kit.T("Open the home page"), Key: "o", Hidden: p.GetHomepage() == "", Do: func() { env.OpenLink(p.GetHomepage()) }},
			}
		},
	}), detail)
})

// engineTab shows the program behind the Impeccable checks, and leads to its installation.
var engineTab = component.New(func(c *state.Ctx, props designProps) element.Node {
	env, e := props.env, props.status.GetEngine()
	found := e.GetProgram() != "" && e.GetError() == ""
	label := kit.T("Install the engine")
	if found {
		label = kit.T("Manage the engine")
	}
	line := kit.Banner(style.Success, kit.T("The Impeccable engine is ready."))
	if !found {
		line = kit.Banner(style.Warning, kit.Or(e.GetError(), kit.T("The Impeccable engine is not installed.")))
	}
	var passed element.Node
	if len(e.GetPassed()) > 0 {
		passed = kit.Section(kit.T("Skipped programs"), steps(e.GetPassed()))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Engine"), Actions: []kit.Action{
		{Label: label, Key: "i", Primary: !found, Do: func() { env.Open("programs", "impeccable") }},
		{Label: kit.T("Use another program"), Key: "p", Do: func() { props.settings(engineSetting) }},
	}},
		line,
		scroll(
			kit.Facts(
				kit.Fact{Label: kit.T("Program"), Value: e.GetProgram()},
				kit.Fact{Label: kit.T("Version"), Value: e.GetVersion()},
				kit.Fact{Label: kit.T("Found"), Value: engineSource(e.GetSource())},
				kit.Fact{Label: kit.T("Version the skill needs"), Value: e.GetPinned()},
				kit.Fact{Label: kit.T("Release file"), Value: e.GetAsset()},
				kit.Fact{Label: kit.T("Launcher cache"), Value: e.GetCache()},
				kit.Fact{Label: kit.T("Node.js"), Value: kit.Or(props.status.GetNode(), kit.T("Not found"))},
				kit.Fact{Label: kit.T("Pack folder"), Value: props.status.GetFolder()},
			),
			passed,
		),
	)
})

// engineSource returns where the engine was found.
func engineSource(source string) string {
	switch source {
	case "named":
		return kit.T("At the path in the settings")
	case "home":
		return kit.T("In your home folder, where its own installer puts it")
	case "cached":
		return kit.T("Among the verified downloads from its own launcher")
	case "managed":
		return kit.T("Among the programs that icebath installed")
	case "path":
		return kit.T("On the server's PATH")
	}
	return source
}

// checksTab shows the checks that the packs run on the agent's work: how often they ran, whether they are on, and which projects they
// cover.
var checksTab = component.New(func(c *state.Ctx, props designProps) element.Node {
	env, r := props.env, props.status
	checks, everywhere := props.set.on(checksSetting), r.GetLintEverywhere()
	projects := r.GetLintProjects()
	var overrides element.Node
	if len(r.GetOverrides()) > 0 {
		overrides = kit.Banner(style.Warning, kit.T("These server variables override settings: %s.", strings.Join(r.GetOverrides(), ", ")))
	}
	checksLabel, lintLabel := kit.T("Turn the Impeccable checks on"), kit.T("Lint every project with Hallmark")
	if checks {
		checksLabel = kit.T("Turn the Impeccable checks off")
	}
	if everywhere {
		lintLabel = kit.T("Lint only the listed projects")
	}
	keep := func(ctx context.Context, title string, next []string) error {
		return props.save(ctx, title, props.reload, icebath.SettingValue{Key: projectsSetting, Value: next})
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Checks"), Actions: []kit.Action{
		{Label: checksLabel, Key: "c", Run: props.flip(kit.T("Impeccable checks"), checksSetting, checks)},
		{Label: lintLabel, Key: "l", Run: props.flip(kit.T("Hallmark lint"), lintSetting, everywhere)},
		{Label: kit.T("Add a project to lint"), Key: "a", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Add a project to lint"), Label: kit.T("Project folder"), Yes: kit.T("Add"), Value: env.Session().Folder,
				Hint: kit.T("A folder on the server's computer."),
				Submit: func(ctx context.Context, folder string) error {
					folder = strings.TrimSpace(folder)
					if slices.Contains(projects, folder) {
						return errors.New(kit.T("The project is already on the list."))
					}
					return keep(ctx, kit.T("Hallmark lint"), append(slices.Clone(projects), folder))
				},
			})
		}},
	}},
		overrides,
		kit.Facts(
			kit.Fact{Label: kit.T("Impeccable checks"), Value: impeccable(r.GetChecks(), checks), Tone: inUse(r.GetChecks())},
			kit.Fact{Label: kit.T("Hallmark lint"), Value: linted(everywhere, len(projects))},
		),
		kit.Section(kit.T("Projects that Hallmark lints"), kit.Table(kit.TableProps[string]{
			Label: kit.T("Projects"), Items: projects, Key: func(folder string) string { return folder }, Rows: 5,
			Empty:   kit.T("No projects are listed."),
			Columns: []kit.Column[string]{{Title: kit.T("Folder"), Width: style.Fr(1), Text: func(folder string) string { return folder }}},
			Actions: func(folder string) []kit.Action {
				return []kit.Action{{Label: kit.T("Remove from the list"), Key: "d", Tone: style.Danger,
					Confirm: kit.T("Stop linting the project %s? Its files do not change.", folder),
					Run: func(ctx context.Context) error {
						return keep(ctx, kit.T("Hallmark lint"), slices.DeleteFunc(slices.Clone(projects), func(p string) bool { return p == folder }))
					}}}
			},
		})),
		kit.Section(kit.T("Check results"), kit.Table(kit.TableProps[*designv1.Tally]{
			Label: kit.T("Check results"), Items: r.GetTallies(), Rows: 6, Empty: kit.T("No checks have run since the server started."),
			Key: func(t *designv1.Tally) string { return t.GetCheck() + "/" + t.GetOutcome() },
			Columns: []kit.Column[*designv1.Tally]{
				{Title: kit.T("Check"), Width: 24, Text: func(t *designv1.Tally) string { return checkName(t.GetCheck()) }},
				{Title: kit.T("Outcome"), Width: 18, Text: func(t *designv1.Tally) string { return outcome(t.GetOutcome()) }},
				{Title: kit.T("Times"), Width: 8, Align: style.End, Text: func(t *designv1.Tally) string { return kit.Number(t.GetCount()) }},
				{Title: kit.T("Summary"), Width: style.Fr(1), Quiet: true, Text: (*designv1.Tally).GetSaid},
			},
		})),
	)
})

// impeccable returns whether the Impeccable checks run, and the reason if they are on but do not run.
func impeccable(run, on bool) string {
	switch {
	case run:
		return kit.T("Run after page edits and before a reply ends")
	case on:
		return kit.T("On, but not running because the pack is off or a server variable turns them off")
	}
	return kit.T("Off")
}

// linted returns where Hallmark lints.
func linted(everywhere bool, projects int) string {
	switch {
	case everywhere:
		return kit.T("In every project")
	case projects > 0:
		return kit.N(projects, "In %d project", "In %d projects", projects)
	}
	return kit.T("Off")
}

// checkName returns a check's display name.
func checkName(check string) string {
	switch check {
	case "impeccable_edit":
		return kit.T("Impeccable after an edit")
	case "impeccable_stop":
		return kit.T("Impeccable at the end")
	case "hallmark_lint":
		return kit.T("Hallmark lint")
	}
	return kit.Humanize(check)
}

// outcome returns a check's result in words.
func outcome(o string) string {
	switch o {
	case "found":
		return kit.T("Found problems")
	case "clean":
		return kit.T("Found nothing")
	case "held":
		return kit.T("Held the reply back")
	case "failed":
		return kit.T("Could not run")
	}
	return kit.Humanize(o)
}
