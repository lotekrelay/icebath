package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/pkg/fsx"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	packagesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// skillsDiffed is how a built-in skill differs from its shipped copy, file by file.
type skillsDiffed struct {
	name  string
	files []*skillsv1.FileDiff
}

// skillsInstalledTab lists the skills the profile loads, by category, showing where each skill is on, where it came from and what it
// needs, and turns skills on and off, updates, removes and resets them.
var skillsInstalledTab = m.Component(func(c *m.Ctx, f skillsFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	link := kit.UseLink(c)
	remote := !link.Reach.Local && link.Reach.Server != ""
	chosen, setChosen := m.UseState(c, f.choose)
	asked := m.UseDebounce(c, chosen, 120*time.Millisecond)
	listed := f.listed.Value
	var picked *skillsv1.Skill
	for _, skill := range listed.GetSkills() {
		if skill.GetName() == asked {
			picked = skill
		}
	}
	modified := picked.GetModified()
	shown := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*skillsv1.ShowResponse, error) {
		if asked == "" {
			return nil, nil
		}
		return skillsv1connect.NewSkillsServiceClient(conn).Show(ctx, &skillsv1.ShowRequest{Scope: f.scope, Name: asked, Surface: icebath.KindTUI})
	}, []string{"skills"}, asked, f.asked.profile)
	diffs := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (skillsDiffed, error) {
		if asked == "" || !modified {
			return skillsDiffed{}, nil
		}
		answer, err := skillsv1connect.NewSkillsServiceClient(conn).Diff(ctx, &skillsv1.DiffRequest{Scope: f.scope, Name: asked})
		return skillsDiffed{name: asked, files: answer.GetFiles()}, err
	}, []string{"skills"}, asked, modified, f.asked.profile)
	settings := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.ListResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).List(ctx, &configv1.ListRequest{Profile: f.asked.profile, Bare: true})
	}, []string{"skills"}, f.asked.profile)

	categories := map[string]*skillsv1.Category{}
	order := map[string]int{}
	for n, category := range listed.GetCategories() {
		categories[category.GetName()], order[category.GetName()] = category, n
	}
	rank := func(name string) int {
		if n, ok := order[name]; ok {
			return n
		}
		return len(order)
	}
	surfaces := map[string]string{}
	for _, surface := range listed.GetSurfaces() {
		surfaces[surface.GetName()] = cmp.Or(surface.GetTitle(), surface.GetName())
	}
	skills := slices.Clone(listed.GetSkills())
	slices.SortStableFunc(skills, func(a, b *skillsv1.Skill) int {
		return cmp.Or(cmp.Compare(rank(a.GetCategory()), rank(b.GetCategory())), cmp.Compare(a.GetName(), b.GetName()))
	})
	on := 0
	for _, skill := range skills {
		if skillsOn(skill) {
			on++
		}
	}
	// A category heading says how many of its skills are on only when some of them are off.
	group := func(skill *skillsv1.Skill) string {
		title := cmp.Or(skill.GetCategoryTitle(), w.T("Other"))
		category := categories[skill.GetCategory()]
		if category == nil {
			return title
		}
		title = cmp.Or(category.GetTitle(), title)
		if category.GetOn() < category.GetTotal() {
			title = strings.TrimSpace(title + "  " + category.GetState())
		}
		return title
	}
	owned := func(name string) []*configv1.Setting {
		var own []*configv1.Setting
		for _, setting := range settings.Value.GetSettings() {
			if skillsOwns(name, setting.GetSkill()) {
				own = append(own, setting)
			}
		}
		return own
	}
	reload := func() {
		f.listed.Reload()
		shown.Reload()
	}

	page := f.page
	page.Busy = run.Busy || f.listed.Loading && f.listed.Ready
	if f.listed.Ready {
		page.Note = w.N(len(skills), "%d skill, %d on", "%d skills, %d on", len(skills), on)
	}
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("install a skill"), Run: func() { skillsAskInstall(nav, w, f, f.asked.install, f.asked.name, f.asked.category) }},
		{Key: "p", Title: w.T("project folders"), Run: func() { skillsProjects(app, nav, w, f) }},
		{Key: "m", Title: w.T("manage"), Run: func() { skillsMore(app, nav, run, w, f, session, clip.Copy, remote) }},
		{Key: "R", Title: w.T("refresh"), Run: func() {
			reload()
			f.waiting.Reload()
			diffs.Reload()
			settings.Reload()
		}},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("skills") }},
	}

	return kit.Browse(kit.BrowseProps[*skillsv1.Skill]{
		Page: page, ID: "skills-installed", Items: skills, Choose: f.choose, Chosen: func(skill *skillsv1.Skill) { setChosen(skill.GetName()) },
		Empty: kit.EmptyProps{Loading: !f.listed.Ready && f.listed.Problem == "", Problem: f.listed.Problem, Title: w.T("No skills yet"),
			About:  w.T("A skill is a set of instructions the agent loads for one kind of task. Install skills from the hub, or ask the agent to learn one with /learn."),
			Action: &kit.Action{Title: w.T("Open the hub"), Run: func() { f.show(skillsTabHub, "") }}},
		Row: func(skill *skillsv1.Skill) kit.Row {
			lit := skillsOn(skill)
			row := kit.Row{Key: skill.GetName(), Title: skill.GetName(), Note: kit.OneLine(skill.GetDescription()), Tone: core.ToneGood,
				Plain: !lit, Dim: !lit, Group: group(skill),
				Find: strings.Join([]string{skill.GetCategoryTitle(), skill.GetSource(), skill.GetTrust(), skill.GetCommand()}, " ")}
			switch {
			case !lit || skill.GetEssential():
				row.Badge = kit.OneLine(skill.GetShown())
			case skill.GetState() == "stale":
				row.Tone, row.Badge = core.ToneWarn, w.T("stale")
			case skill.GetCommandNote() != "":
				row.Tone, row.Badge = core.ToneWarn, w.T("no command")
			case skill.GetModified():
				row.Badge = w.T("edited")
			}
			return row
		},
		Detail: func(skill *skillsv1.Skill) m.Node {
			full := shown.Value
			if full.GetSkill().GetName() != skill.GetName() {
				full = nil
			}
			var changed []*skillsv1.FileDiff
			if diffs.Value.name == skill.GetName() {
				changed = diffs.Value.files
			}
			return skillsDetail(th, w, skillsDetailProps{skill: skill, full: full, changed: changed, own: owned(skill.GetName()),
				category: categories[skill.GetCategory()], surfaces: surfaces, remote: listed.GetRemote(),
				loading: shown.Loading && full == nil})
		},
		Actions: func(skill *skillsv1.Skill) []kit.Action {
			return skillsSkillActions(skillsSkillProps{app: app, nav: nav, run: run, w: w, f: f, skill: skill, surfaces: listed.GetSurfaces(),
				own: owned(skill.GetName()), full: shown.Value, reload: reload, clip: clip.Copy})
		},
	})
})

// skillsDetailProps describe an installed skill's detail.
type skillsDetailProps struct {
	// skill is the listed skill, and full is the skill in the form the agent loads, nil until it was read
	skill *skillsv1.Skill
	full  *skillsv1.ShowResponse
	// loading says the full skill is still being read
	loading bool
	// changed are the files the user edited in a built-in skill, and own the settings the skill declared
	changed []*skillsv1.FileDiff
	own     []*configv1.Setting
	// category is the skill's category, surfaces the titles of the apps by their names, and remote where commands run when they run
	// on another computer
	category *skillsv1.Category
	surfaces map[string]string
	remote   string
}

// skillsDetail draws what an installed skill is, where it is on, where it came from and what it needs.
func skillsDetail(th m.Theme, w *lang.Language, p skillsDetailProps) m.Node {
	skill, full := p.skill, p.full
	state := kit.OneLine(skill.GetShown())
	tone := core.ToneGood
	if !skillsOn(skill) {
		tone = core.ToneInfo
	}
	var offIn []string
	for _, name := range skill.GetDisabledOn() {
		offIn = append(offIn, cmp.Or(p.surfaces[name], name))
	}
	uses := skillsActivity(w, skill.GetUseCount(), skill.GetViewCount(), skill.GetPatchCount())
	var kept []string
	if skill.GetPinned() {
		kept = append(kept, w.T("pinned"))
	}
	if skill.GetLocked() {
		kept = append(kept, w.T("locked against the agent's edits"))
	}
	command := ""
	if skill.GetCommand() != "" {
		command = "/" + skill.GetCommand()
	}
	// Only a hub skill has a separate trust level: for every other skill the server sends the source again as the trust.
	trust := ""
	if skill.GetSource() == "hub" {
		trust = skill.GetTrust()
	}
	lifecycle, lifecycleTone := "", core.ToneInfo
	if state := skill.GetState(); state != "" && state != "active" {
		lifecycle, _ = curatorState(w, state)
		lifecycleTone = core.ToneWarn
	}
	ready, readyTone := "", core.ToneInfo
	switch full.GetReadiness() {
	case "setup_needed":
		ready, readyTone = w.T("Needs setup"), core.ToneWarn
	case "unsupported":
		ready, readyTone = w.T("Not supported on this computer"), core.ToneError
	}
	nodes := []m.Node{
		kit.Heading(th, skill.GetName(), skill.GetDescription()),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: state, Tone: tone},
			{Name: w.T("Off in"), Value: w.List(offIn...)},
			{Name: w.T("Ready"), Value: ready, Tone: readyTone},
			{Name: w.T("Needs"), Value: full.GetSetupNote(), Tone: core.ToneWarn},
			{Name: w.T("Command"), Value: command, Code: true},
			{Name: w.T("Command off"), Value: skill.GetCommandNote(), Tone: core.ToneWarn},
			{Name: w.T("Category"), Value: cmp.Or(p.category.GetTitle(), skill.GetCategoryTitle())},
			{Name: w.T("Comes from"), Value: skillsSource(w, skill.GetSource())},
			{Name: w.T("Trust"), Value: trust},
			{Name: w.T("Activity"), Value: uses},
			{Name: w.T("Last used"), Value: kit.Since(w, skillsAt(skill.GetLastActivity()))},
			{Name: w.T("Lifecycle"), Value: lifecycle, Tone: lifecycleTone},
			{Name: w.T("Kept"), Value: w.List(kept...)},
			{Name: w.T("Edited"), Value: skillsYes(w, skill.GetModified()), Tone: core.ToneWarn},
			{Name: w.T("Folder"), Value: kit.Tilde(cmp.Or(full.GetDir(), skillsFolder(skill.GetPath()))), Code: true},
		}),
	}
	if p.loading {
		nodes = append(nodes, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Reading the skill")}))
	}
	var errs, warns []string
	for _, finding := range full.GetFindings() {
		text := strings.TrimSpace(finding.GetMessage() + " (" + finding.GetRule() + ")")
		if finding.GetSeverity() == "error" {
			errs = append(errs, text)
		} else {
			warns = append(warns, text)
		}
	}
	nodes = append(nodes, kit.Part(th, w.T("Findings"), kit.Items(th, core.ToneError, errs...), kit.Items(th, core.ToneWarn, warns...)))
	if about := p.category.GetAbout(); about != "" {
		nodes = append(nodes, kit.Part(th, w.T("Category"), kit.Quiet(th, about)))
	}
	var sets []kit.Fact
	for _, set := range skill.GetPythonSets() {
		fact := kit.Fact{Name: cmp.Or(set.GetTitle(), set.GetName()), Value: w.T("Installed"), Tone: core.ToneGood}
		switch {
		case set.GetUnsupported() != "":
			fact.Value, fact.Tone = set.GetUnsupported(), core.ToneError
		case !set.GetInstalled():
			fact.Value, fact.Tone = w.T("Not installed"), core.ToneWarn
		}
		sets = append(sets, fact)
	}
	if len(sets) > 0 {
		var where m.Node
		if p.remote != "" {
			where = kit.Quiet(th, w.T("Commands run in %s, which these Python sets do not reach.", p.remote))
		}
		nodes = append(nodes, kit.Part(th, w.T("Python"), kit.Facts(sets), where))
	}
	if blueprint := full.GetBlueprint(); blueprint != nil || full.GetBlueprintError() != "" {
		model := strings.TrimSpace(blueprint.GetProvider() + " " + blueprint.GetModel())
		runs := ""
		if blueprint.GetNoAgent() {
			runs = w.T("Its script, without the agent")
		}
		nodes = append(nodes, kit.Part(th, w.T("Scheduled job"), kit.Facts([]kit.Fact{
			{Name: w.T("Schedule"), Value: blueprint.GetSchedule(), Code: true},
			{Name: w.T("Delivers to"), Value: blueprint.GetDeliver()},
			{Name: w.As("verb", "Runs"), Value: runs},
			{Name: w.T("Model"), Value: model},
			{Name: w.T("Toolsets"), Value: w.List(blueprint.GetToolsets()...)},
			{Name: w.T("Prompt"), Value: blueprint.GetPrompt()},
			{Name: w.T("Problem"), Value: full.GetBlueprintError(), Tone: core.ToneError},
		})))
	}
	var values []kit.Fact
	for _, setting := range p.own {
		fact := kit.Fact{Name: cmp.Or(setting.GetTitle(), setting.GetKey())}
		switch {
		case setting.GetSecret() && setting.GetValue() != "":
			fact.Value, fact.Tone = w.T("Saved"), core.ToneGood
		case setting.GetSecret():
			fact.Value, fact.Tone = w.T("Not saved yet"), core.ToneWarn
		default:
			fact.Value = cmp.Or(setting.GetShown(), setting.GetValue(), w.T("Not chosen yet"))
		}
		values = append(values, fact)
	}
	if len(values) > 0 {
		nodes = append(nodes, kit.Part(th, w.T("Settings"), kit.Facts(values)))
	}
	if len(p.changed) > 0 {
		var files []m.Node
		for _, file := range p.changed {
			files = append(files, m.Text(file.GetPath()+"  "+file.GetStatus(), kit.Line().FGColor(th.FGSecondary)).Key("path:"+file.GetPath()))
			if file.GetDiff() != "" {
				files = append(files, m.DiffView(m.DiffViewProps{Unified: file.GetDiff(), FileName: file.GetPath(), WordDiff: true,
					Style: m.NewStyle().WPct(100)}).Key("diff:"+file.GetPath()))
			}
		}
		nodes = append(nodes, kit.Part(th, w.T("Your edits to the shipped copy"), files...))
	}
	nodes = append(nodes,
		kit.Part(th, w.T("Files"), kit.Items(th, core.ToneInfo, full.GetFiles()...)),
		kit.Part(th, w.T("Tags"), kit.Quiet(th, strings.Join(full.GetTags(), ", "))),
		kit.Part(th, w.T("Related skills"), kit.Quiet(th, strings.Join(full.GetRelated(), ", "))))
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
}

// skillsYes returns the word for a flag that is on, and nothing when the flag is off.
func skillsYes(w *lang.Language, on bool) string {
	if on {
		return w.T("Yes")
	}
	return ""
}

// skillsActivity words how often the agent used, read and changed a skill. It returns an empty string when the agent never touched
// the skill.
func skillsActivity(w *lang.Language, used, read, changed int64) string {
	var parts []string
	if used > 0 {
		parts = append(parts, w.N(used, "used once", "used %s times", w.Number(used)))
	}
	if read > 0 {
		parts = append(parts, w.N(read, "read once", "read %s times", w.Number(read)))
	}
	if changed > 0 {
		parts = append(parts, w.N(changed, "changed once", "changed %s times", w.Number(changed)))
	}
	if len(parts) == 0 {
		return ""
	}
	return w.T("%s by the agent", w.Capital(w.List(parts...)))
}

// skillsSource words where a skill comes from, by the source the server names.
func skillsSource(w *lang.Language, source string) string {
	switch source {
	case "builtin":
		return w.T("Built into icebath")
	case "hub":
		return w.T("Installed from the skills hub")
	case "local":
		return w.T("This profile's skills folder")
	case "project":
		return w.T("This project's skills folder")
	case "create_dir":
		return w.T("The folder for new skills")
	case "external":
		return w.T("A folder the external skill folders setting lists")
	case "plugin":
		return w.T("A plugin")
	}
	return source
}

// skillsFolder returns the folder that has a skill's file. It returns an empty string when the skill has no file.
func skillsFolder(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Dir(path)
}

// skillsSkillProps are what the actions on one installed skill are made from.
type skillsSkillProps struct {
	app *core.App
	nav kit.Nav
	run kit.Run
	w   *lang.Language
	f   skillsFrame
	// skill is the skill, full is its loaded form when it was read, and own are the settings it declared
	skill *skillsv1.Skill
	full  *skillsv1.ShowResponse
	own   []*configv1.Setting
	// surfaces are the apps a skill can be turned off in on their own
	surfaces []*skillsv1.Surface
	// reload reads the skills again, and clip puts text on the clipboard
	reload func()
	clip   func(text string)
}

// skillsSkillActions returns what the user can do with one installed skill. Actions that never apply to the skill are left out.
func skillsSkillActions(p skillsSkillProps) []kit.Action {
	app, nav, run, w, f, skill := p.app, p.nav, p.run, p.w, p.f, p.skill
	name := skill.GetName()
	full := p.full
	if full.GetSkill().GetName() != name {
		full = nil
	}
	hub := skill.GetSource() == "hub"
	client := func(conn core.Conn) skillsv1connect.SkillsServiceClient {
		return skillsv1connect.NewSkillsServiceClient(conn)
	}

	read := func() {
		if full != nil {
			skillsRead(nav, name, full.GetContent())
			return
		}
		run.Do(w.T("Skills"), func(ctx context.Context, conn core.Conn) error {
			answer, err := client(conn).Show(ctx, &skillsv1.ShowRequest{Scope: f.scope, Name: name, Surface: icebath.KindTUI})
			if err == nil {
				skillsRead(nav, name, cmp.Or(answer.GetContent(), w.T("This skill has no instructions.")))
			}
			return err
		})
	}
	toggle := func(enabled bool, surface string) {
		run.Do(w.T("Skills"), func(ctx context.Context, conn core.Conn) error {
			answer, err := client(conn).Toggle(ctx, &skillsv1.ToggleRequest{Scope: f.scope, Names: []string{name}, Enabled: enabled, Surface: surface})
			if err == nil {
				skillsTell(app, core.ToneGood, answer.GetSaid())
			}
			return err
		}, p.reload)
	}
	turn := kit.Action{Key: "space", Title: w.T("turn off"), Run: func() { toggle(false, "") }}
	switch {
	case skill.GetEssential():
		turn.Off = w.T("The system prompt needs this skill, so it stays on.")
	case !skill.GetEnabled():
		turn = kit.Action{Key: "space", Title: w.T("turn on"), Run: func() { toggle(true, "") }}
	case !skillsOn(skill):
		turn = kit.Action{Key: "space", Title: w.T("turn on here"), Run: func() { toggle(true, icebath.KindTUI) }}
	}
	acts := []kit.Action{{Key: "enter", Title: w.T("read"), Main: true, Run: read}, turn}
	if !skill.GetEssential() && len(p.surfaces) > 0 {
		acts = append(acts, kit.Action{Key: "a", Title: w.T("apps"), Run: func() { skillsApps(app, nav, w, f, skill, p.surfaces, p.reload) }})
	}
	if skill.GetCommand() != "" {
		acts = append(acts, kit.Action{Key: "o", Title: w.T("use"), Off: skill.GetCommandNote(),
			Run: func() { nav.Compose("/" + skill.GetCommand() + " ") }})
	}
	if hub {
		acts = append(acts,
			kit.Action{Key: "u", Title: w.T("update"), Run: func() { skillsUpdate(nav, w, f, name, false) }},
			kit.Action{Key: "t", Title: w.T("check"), Run: func() { skillsCheck(app, nav, run, w, f, name) }})
	}
	var missing []string
	for _, set := range skill.GetPythonSets() {
		if !set.GetInstalled() && set.GetUnsupported() == "" {
			missing = append(missing, set.GetName())
		}
	}
	if len(missing) > 0 {
		acts = append(acts, kit.Action{Key: "i", Title: w.T("install Python"), Run: func() { skillsPython(nav, w, f, name, missing, p.reload) }})
	}
	if len(p.own) > 0 {
		key := p.own[0].GetKey()
		acts = append(acts, kit.Action{Key: "e", Title: w.T("skill settings"), Run: func() { nav.Setting(key) }})
	}
	if skill.GetPath() != "" {
		acts = append(acts, kit.Action{Key: "c", Title: w.T("copy path"), Run: func() {
			p.clip(skill.GetPath())
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Skills"), Text: w.T("Copied path to clipboard."), Key: "skills-copy"})
		}})
	}
	if hub {
		acts = append(acts, kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { skillsRemove(app, nav, w, f, name, p.reload) }},
			kit.Action{Title: w.T("audit"), Run: func() { skillsAudit(nav, w, f, name) }})
	}
	if skill.GetModified() {
		acts = append(acts, kit.Action{Title: w.T("reset"), Run: func() { skillsReset(app, nav, w, f, name, p.reload) }})
	}
	switch skill.GetSource() {
	case "local", "project", "create_dir", "external":
		folder := cmp.Or(full.GetDir(), filepath.Dir(skill.GetPath()))
		acts = append(acts, kit.Action{Title: w.T("publish"), Run: func() { skillsPublish(nav, w, f, name, folder) }})
	}
	if full.GetBlueprint() != nil {
		acts = append(acts, kit.Action{Title: w.T("scheduled jobs"), Run: func() { nav.Open("cron", "") }})
	}
	return acts
}

// skillsApps asks in which apps a skill is on, and turns it on or off in each app the user changed.
func skillsApps(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, skill *skillsv1.Skill, surfaces []*skillsv1.Surface, done func()) {
	options := make([]kit.Option, 0, len(surfaces))
	var lit []string
	for _, surface := range surfaces {
		options = append(options, kit.Option{Value: surface.GetName(), Title: cmp.Or(surface.GetTitle(), surface.GetName())})
		if !slices.Contains(skill.GetDisabledOn(), surface.GetName()) {
			lit = append(lit, surface.GetName())
		}
	}
	about := w.T("The skill is on in the apps you mark, and off in the rest.")
	if !skill.GetEnabled() {
		about = w.T("The skill is off everywhere right now, so it stays off until you turn it on. The apps you mark here will get it then.")
	}
	name := skill.GetName()
	nav.Ask(func(close func()) m.Node {
		return kit.Many(kit.ManyProps{Title: w.T("Apps that load %s", name), About: about, Options: options, Chosen: lit, Action: w.T("Save"),
			Close: close,
			Submit: func(ctx context.Context, values []string) error {
				client := func(conn core.Conn) skillsv1connect.SkillsServiceClient {
					return skillsv1connect.NewSkillsServiceClient(conn)
				}
				for _, surface := range surfaces {
					was, wants := slices.Contains(lit, surface.GetName()), slices.Contains(values, surface.GetName())
					if was == wants {
						continue
					}
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.ToggleResponse, error) {
						return client(conn).Toggle(ctx, &skillsv1.ToggleRequest{Scope: f.scope, Names: []string{name}, Enabled: wants,
							Surface: surface.GetName()})
					})
					if err != nil {
						return err
					}
					skillsTell(app, core.ToneGood, answer.GetSaid())
				}
				done()
				return nil
			},
		})
	})
}

// skillsUpdate shows the task that updates one hub skill, or every hub skill with an update when name is empty.
func skillsUpdate(nav kit.Nav, w *lang.Language, f skillsFrame, name string, force bool) {
	title := w.T("Update hub skills")
	if name != "" {
		title = w.T("Update %s", name)
	}
	nav.Ask(func(close func()) m.Node {
		return skillsTask(skillsTaskProps{title: title, scope: f.scope, close: close, done: f.listed.Reload,
			run: func(ctx context.Context, conn core.Conn, tell func(*skillsv1.Line), _ string, _ bool) (skillsEnd, error) {
				stream, err := skillsv1connect.NewSkillsServiceClient(conn).Update(ctx, &skillsv1.UpdateRequest{Scope: f.scope, Name: name, Force: force})
				if err != nil {
					return skillsEnd{}, err
				}
				defer stream.Close()
				last, err := skillsReceive(stream.Receive, tell, skillsCut(w))
				if err != nil {
					return skillsEnd{}, err
				}
				if !last.GetOk() {
					return skillsEnd{said: w.T("Some updates did not install. The lines above say why.")}, nil
				}
				return skillsEnd{good: true, said: w.T("Done. New sessions load the updated skills.")}, nil
			}})
	})
}

// skillsStatus words the update state of a hub skill.
func skillsStatus(w *lang.Language, status string) (string, core.Tone) {
	switch status {
	case "up_to_date":
		return w.T("Up to date"), core.ToneGood
	case "update_available":
		return w.T("An update is available"), core.ToneWarn
	case "unavailable":
		return w.T("Its source cannot be reached"), core.ToneWarn
	case "orphaned":
		return w.T("Its install record points to a folder that is missing or replaced. Remove the skill to drop the record."), core.ToneError
	case "invalid_install":
		return w.T("Its install is broken. Reinstall it."), core.ToneError
	}
	return status, core.ToneInfo
}

// skillsCheck checks a hub skill for an update, and offers to install the update when there is one.
func skillsCheck(app *core.App, nav kit.Nav, run kit.Run, w *lang.Language, f skillsFrame, name string) {
	run.Do(w.T("Skills"), func(ctx context.Context, conn core.Conn) error {
		answer, err := skillsv1connect.NewSkillsServiceClient(conn).Check(ctx, &skillsv1.CheckRequest{Scope: f.scope, Name: name})
		if err != nil {
			return err
		}
		for _, check := range answer.GetSkills() {
			said, tone := skillsStatus(w, check.GetStatus())
			if check.GetStatus() != "update_available" {
				skillsTell(app, tone, check.GetName()+": "+said)
				continue
			}
			updated := check.GetName()
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Update %s?", updated), Detail: check.GetIdentifier(),
					About:  w.T("A newer version is available from %s. Your own edits to the skill stay.", cmp.Or(check.GetSource(), w.T("the hub"))),
					Action: w.T("Update"), Close: close,
					Run: func(context.Context) error {
						skillsUpdate(nav, w, f, updated, false)
						return nil
					}})
			})
		}
		if len(answer.GetSkills()) == 0 {
			skillsTell(app, core.ToneInfo, w.T("There is no hub skill named %s to check.", name))
		}
		return nil
	})
}

// skillsPython shows the task that installs the Python sets a skill's scripts need.
func skillsPython(nav kit.Nav, w *lang.Language, f skillsFrame, name string, sets []string, done func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: w.T("Install Python for %s", name), Close: close, Done: done,
			Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
				stream, err := packagesv1connect.NewPackageServiceClient(conn).Install(ctx, &packagesv1.InstallRequest{Profile: f.asked.profile, Names: sets})
				if err != nil {
					return "", err
				}
				defer stream.Close()
				for {
					event, err := stream.Receive()
					if errors.Is(err, io.EOF) {
						return "", errors.New(skillsCut(w))
					}
					if err != nil {
						return "", err
					}
					switch {
					case event.GetLine() != nil:
						tell(event.GetLine().GetText())
					case event.GetStep() != nil:
						step := event.GetStep()
						tell(strings.TrimSpace(step.GetName() + ": " + step.GetDetail()))
						if !step.GetOk() && step.GetLogTail() != "" {
							tell(step.GetLogTail())
						}
					case event.GetWarning() != "":
						tell(event.GetWarning())
					case event.GetRefusal() != "":
						tell(event.GetRefusal())
					case event.GetDone() != nil:
						finished := event.GetDone()
						if finished.GetOk() {
							return w.T("Installed. The skill's scripts can run now."), nil
						}
						return "", errors.New(cmp.Or(finished.GetError(), w.T("The install failed. The lines above say why.")))
					}
				}
			}})
	})
}

// skillsRemove asks before it uninstalls a hub skill.
func skillsRemove(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, name string, done func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the skill %s?", name), Danger: true, Action: w.T("Remove"), Close: close,
			About: w.T("Its files are deleted and the agent stops loading it. New sessions start without it."),
			Run: func(ctx context.Context) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.UninstallResponse, error) {
					return skillsv1connect.NewSkillsServiceClient(conn).Uninstall(ctx, &skillsv1.UninstallRequest{Scope: f.scope, Name: name,
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				if !answer.GetOk() {
					return errors.New(cmp.Or(answer.GetMessage(), w.T("The skill was not removed.")))
				}
				skillsTell(app, core.ToneGood, answer.GetMessage())
				done()
				return nil
			}})
	})
}

// skillsAudit asks how deep to scan a hub skill, or every hub skill when name is empty, and shows the scan.
func skillsAudit(nav kit.Nav, w *lang.Language, f skillsFrame, name string) {
	title := w.T("Scan hub skills")
	if name != "" {
		title = w.T("Scan %s", name)
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, Action: w.T("Scan"), Close: close,
			About: w.T("The scan looks for security and policy problems again, in the form the skills have now."),
			Fields: []kit.Field{{Key: "deep", Kind: kit.FieldToggle, Value: "false",
				Label: w.T("Also look for dynamic imports and code that Python scripts build while they run")}},
			Submit: func(_ context.Context, values map[string]string) error {
				deep := values["deep"] == "true"
				nav.Ask(func(close func()) m.Node {
					return skillsTask(skillsTaskProps{title: title, scope: f.scope, close: close,
						run: func(ctx context.Context, conn core.Conn, tell func(*skillsv1.Line), _ string, _ bool) (skillsEnd, error) {
							stream, err := skillsv1connect.NewSkillsServiceClient(conn).Audit(ctx, &skillsv1.AuditRequest{Scope: f.scope, Name: name, Deep: deep})
							if err != nil {
								return skillsEnd{}, err
							}
							defer stream.Close()
							last, err := skillsReceive(stream.Receive, tell, skillsCut(w))
							if err != nil {
								return skillsEnd{}, err
							}
							if !last.GetOk() {
								return skillsEnd{said: w.T("The scan did not run. The lines above say why.")}, nil
							}
							return skillsEnd{good: true, said: w.T("The scan is done. The lines above say what it found.")}, nil
						}})
				})
				return nil
			}})
	})
}

// skillsReset asks whether to put the shipped copy back, and resets a built-in skill the user edited.
func skillsReset(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, name string, done func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Reset %s", name), Action: w.T("Reset"), Close: close,
			About: w.T("The skill stops being marked as edited, so built-in skill updates replace it again."),
			Fields: []kit.Field{{Key: "restore", Kind: kit.FieldToggle, Value: "false",
				Label: w.T("Put the shipped copy back now, which drops your edits")}},
			Submit: func(ctx context.Context, values map[string]string) error {
				restore := values["restore"] == "true"
				if !restore {
					return skillsResetRun(ctx, app, nav, w, f, name, false, done)
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: w.T("Drop your edits to %s?", name), Danger: true, Action: w.T("Drop my edits"), Close: close,
						About: w.T("The shipped copy of the skill replaces yours, and your edits are lost."),
						Run:   func(ctx context.Context) error { return skillsResetRun(ctx, app, nav, w, f, name, true, done) }})
				})
				return nil
			}})
	})
}

// skillsResetRun resets a built-in skill the user edited, putting the shipped copy back when restore is set, and says what the sync
// that came with it did.
func skillsResetRun(ctx context.Context, app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, name string, restore bool,
	done func()) error {
	answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.ResetResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).Reset(ctx, &skillsv1.ResetRequest{Scope: f.scope, Name: name, Restore: restore})
	})
	if err != nil {
		return err
	}
	done()
	if lines := skillsSynced(w, answer.GetSynced()); len(lines) > 0 {
		skillsRead(nav, w.T("Reset %s", name), strings.Join(append([]string{answer.GetMessage(), ""}, lines...), "\n"))
		return nil
	}
	skillsTell(app, core.ToneGood, answer.GetMessage())
	return nil
}

// skillsPublish asks where to publish a local skill, and shows the publishing.
func skillsPublish(nav kit.Nav, w *lang.Language, f skillsFrame, name, folder string) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Publish %s", name), Action: w.T("Publish"), Close: close,
			About: w.T("The skill in %s goes out to a registry, or as a pull request to a GitHub repository.", kit.Tilde(folder)),
			Fields: []kit.Field{
				{Key: "to", Label: w.T("Publish to"), Kind: kit.FieldChoice, Value: "github",
					Options: []kit.Option{{Value: "github"}, {Value: "clawhub"}}},
				{Key: "repo", Label: w.T("Repository"), Hint: "owner/name", Help: w.T("The GitHub repository that gets the pull request.")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				to, repo := values["to"], strings.TrimSpace(values["repo"])
				nav.Ask(func(close func()) m.Node {
					return skillsTask(skillsTaskProps{title: w.T("Publish %s", name), scope: f.scope, close: close,
						run: func(ctx context.Context, conn core.Conn, tell func(*skillsv1.Line), _ string, _ bool) (skillsEnd, error) {
							stream, err := skillsv1connect.NewSkillsServiceClient(conn).Publish(ctx, &skillsv1.PublishRequest{Scope: f.scope,
								Path: folder, To: to, Repo: repo})
							if err != nil {
								return skillsEnd{}, err
							}
							defer stream.Close()
							last, err := skillsReceive(stream.Receive, tell, skillsCut(w))
							if err != nil {
								return skillsEnd{}, err
							}
							if !last.GetOk() {
								return skillsEnd{said: w.T("The skill was not published. The lines above say why.")}, nil
							}
							return skillsEnd{good: true, said: w.T("Published.")}, nil
						}})
				})
				return nil
			}})
	})
}

// skillsProjects lists the project folders the profile loads skills from, and trusts or untrusts the folder the user picks.
func skillsProjects(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame) {
	listed := f.listed.Value
	trusted := listed.GetTrusted()
	var options []kit.Option
	if project := listed.GetProject(); project != "" {
		option := kit.Option{Value: project, Title: kit.Tilde(project), Group: w.T("This project"),
			About: w.N(listed.GetProjectSkills(), "%d skill", "%d skills", listed.GetProjectSkills())}
		if listed.GetProjectTrusted() {
			option.Badge = w.T("trusted")
		} else {
			option.Badge = w.T("not trusted")
		}
		options = append(options, option)
	}
	for _, folder := range trusted {
		if folder == listed.GetProject() {
			continue
		}
		options = append(options, kit.Option{Value: folder, Title: kit.Tilde(folder), Badge: w.T("trusted"), Group: w.T("Trusted folders")})
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Trusted project folders"), Options: options, Custom: true, Close: close,
			About: w.T("The skills in a project folder load once you trust the folder. Pick a folder to trust it or to stop trusting it, or type another folder's path."),
			Submit: func(ctx context.Context, folder string) error {
				untrust := slices.Contains(trusted, folder) || folder == listed.GetProject() && listed.GetProjectTrusted()
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.TrustResponse, error) {
					return skillsv1connect.NewSkillsServiceClient(conn).Trust(ctx, &skillsv1.TrustRequest{Scope: f.scope, Path: folder, Untrust: untrust})
				})
				if err != nil {
					return err
				}
				if !answer.GetOk() {
					return errors.New(cmp.Or(answer.GetSaid(), w.T("The folder was not changed.")))
				}
				skillsTell(app, core.ToneGood, answer.GetSaid())
				f.listed.Reload()
				return nil
			}})
	})
}

// skillsMore offers what the user can do with the profile's skills as a whole, under the title Manage skills.
func skillsMore(app *core.App, nav kit.Nav, run kit.Run, w *lang.Language, f skillsFrame, session string, clip func(string), remote bool) {
	listed := f.listed.Value
	seeding := w.T("Stop adding built-in skills")
	seedingAbout := w.T("New built-in skills are added to this profile when icebath ships them.")
	if listed.GetOptedOut() {
		seeding, seedingAbout = w.T("Re-enable built-in skills"), w.T("This profile does not get new built-in skills right now.")
	}
	now := kit.Option{Value: "now", Title: w.T("Use the changes in this session now"), Group: w.T("This profile"),
		About: w.T("The session this window shows rebuilds its system prompt at its next message, which drops its prompt cache.")}
	if session == "" {
		now.Off = true
	}
	options := []kit.Option{
		{Value: "update", Title: w.T("Update hub skills"), About: w.T("Installs the newer versions the hub has."), Group: w.T("Hub skills")},
		{Value: "check", Title: w.T("Check hub skills for updates"), About: w.T("Asks each skill's source for a newer version."), Group: w.T("Hub skills")},
		{Value: "audit", Title: w.T("Scan hub skills"), About: w.T("Looks for security and policy problems again."), Group: w.T("Hub skills")},
		{Value: "export", Title: w.T("Save a snapshot"), About: w.T("Writes your hub skills and taps to a file."), Group: w.T("Snapshots")},
		{Value: "import", Title: w.T("Install from a snapshot"), About: w.T("Adds the taps and installs the skills a snapshot file lists."),
			Group: w.T("Snapshots")},
		{Value: "edited", Title: w.T("Built-in skills you edited"), About: w.T("Updates leave your edited copies alone."), Group: w.T("Built-in skills")},
		{Value: "seeding", Title: seeding, About: seedingAbout, Group: w.T("Built-in skills")},
		{Value: "repair", Title: w.T("Repair official skills"), About: w.T("Records official skills found in the profile as hub installs."),
			Group: w.T("Built-in skills")},
		{Value: "bulk", Title: w.T("Turn several skills on or off"), Group: w.T("This profile")},
		{Value: "rescan", Title: w.T("Rescan skill folders"), About: w.T("Reads %s again and reports new and removed commands.",
			kit.Tilde(listed.GetSkillsDir())), Group: w.T("This profile")},
		now,
		{Value: "learn", Title: w.T("Learn a new skill"), About: w.T("Asks the agent to write a skill from a folder, an address or a session. New skills go to %s.",
			kit.Tilde(listed.GetCreateDir())), Group: w.T("This profile")},
		{Value: "options", Title: w.T("Skill options"), About: w.N(listed.GetValues(), "%d setting that skills declared",
			"%d settings that skills declared", listed.GetValues()), Group: w.T("Settings")},
		{Value: "secrets", Title: w.T("Skill secrets"), About: w.N(listed.GetSecrets(), "%d secret that skills declared",
			"%d secrets that skills declared", listed.GetSecrets()), Group: w.T("Settings")},
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Manage skills"), Options: options, Close: close,
			Submit: func(_ context.Context, value string) error {
				switch value {
				case "update":
					skillsUpdateForm(nav, w, f)
				case "check":
					skillsCheckAll(nav, w, f)
				case "audit":
					skillsAudit(nav, w, f, "")
				case "export":
					skillsExport(app, nav, w, f, clip, remote)
				case "import":
					skillsImport(app, nav, w, f, remote)
				case "edited":
					skillsEdited(app, nav, run, w, f)
				case "seeding":
					skillsSeeding(app, nav, w, f)
				case "repair":
					skillsRepair(app, nav, w, f)
				case "bulk":
					skillsBulk(app, nav, w, f)
				case "rescan":
					skillsRescan(nav, run, w, f)
				case "now":
					run.Do(w.T("Skills"), func(ctx context.Context, conn core.Conn) error {
						_, err := sessionsv1connect.NewSessionServiceClient(conn).RefreshPrompts(ctx, &sessionsv1.RefreshPromptsRequest{
							SessionId: session, Profile: f.asked.profile, RequestId: uuid.NewString()})
						if err == nil {
							skillsTell(app, core.ToneGood, w.T("This session rebuilds its system prompt at its next message, with the current skills."))
						}
						return err
					})
				case "learn":
					nav.Compose("/learn ")
				case "options":
					nav.Setting("skills.config")
				case "secrets":
					nav.Setting("skills.env")
				}
				return nil
			}})
	})
}

// skillsUpdateForm asks which hub skill to update and whether to replace the user's own edits, and shows the update.
func skillsUpdateForm(nav kit.Nav, w *lang.Language, f skillsFrame) {
	options := []kit.Option{{Value: "", Title: w.T("Every hub skill with an update")}}
	for _, skill := range f.listed.Value.GetSkills() {
		if skill.GetSource() == "hub" {
			options = append(options, kit.Option{Value: skill.GetName(), Title: skill.GetName(), About: kit.OneLine(skill.GetDescription())})
		}
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Update hub skills"), Action: w.T("Update"), Close: close,
			Fields: []kit.Field{
				{Key: "name", Label: w.T("Skill"), Kind: kit.FieldChoice, Options: options},
				{Key: "force", Kind: kit.FieldToggle, Value: "false", Label: w.T("Replace your own edits to the skills too")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				name := values["name"]
				if values["force"] != "true" {
					skillsUpdate(nav, w, f, name, false)
					return nil
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: w.T("Replace your edits while updating?"), Danger: true, Action: w.T("Update and replace"),
						Close: close, About: w.T("The newer versions overwrite the hub skills you changed, and your changes are lost."),
						Run: func(context.Context) error {
							skillsUpdate(nav, w, f, name, true)
							return nil
						}})
				})
				return nil
			}})
	})
}

// skillsCheckAll checks every hub skill for an update and lists how each one is doing.
func skillsCheckAll(nav kit.Nav, w *lang.Language, f skillsFrame) {
	nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: w.T("Check hub skills for updates"), Close: close,
			Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
				answer, err := skillsv1connect.NewSkillsServiceClient(conn).Check(ctx, &skillsv1.CheckRequest{Scope: f.scope})
				if err != nil {
					return "", err
				}
				available := 0
				for _, check := range answer.GetSkills() {
					said, _ := skillsStatus(w, check.GetStatus())
					tell(check.GetName() + "  " + cmp.Or(check.GetSource(), check.GetIdentifier()) + "  " + said)
					if check.GetStatus() == "update_available" {
						available++
					}
				}
				if len(answer.GetSkills()) == 0 {
					return w.T("There are no hub skills to check."), nil
				}
				if available > 0 {
					return w.N(available, "%d update is available.", "%d updates are available.", available), nil
				}
				return w.T("Every hub skill is up to date."), nil
			}})
	})
}

// skillsExport asks where to save a snapshot of the hub skills and taps, and saves it there: on this computer, or on the
// server's computer when the server runs on another one.
func skillsExport(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, clip func(string), remote bool) {
	fields := []kit.Field{
		{Key: "path", Label: w.T("File"), Value: skillsSnapshotPath(app), Needed: true},
		{Key: "copy", Kind: kit.FieldToggle, Value: "false", Label: w.T("Copy the snapshot to the clipboard too")},
	}
	if remote {
		fields = append([]kit.Field{skillsWhere(w, w.T("Save it on"))}, fields...)
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Save a snapshot"), Action: w.T("Save"), Close: close, Fields: fields,
			About: w.T("A snapshot lists your hub skills and taps, so another profile or computer can install them again."),
			Submit: func(ctx context.Context, values map[string]string) error {
				if values["where"] == "server" {
					if values["copy"] == "true" {
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.ExportResponse, error) {
							return skillsv1connect.NewSkillsServiceClient(conn).Export(ctx, &skillsv1.ExportRequest{Scope: f.scope})
						})
						if err != nil {
							return err
						}
						clip(answer.GetSnapshot())
					}
					nav.Command("/skills snapshot export " + skillsQuote(strings.TrimSpace(values["path"])))
					return nil
				}
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.ExportResponse, error) {
					return skillsv1connect.NewSkillsServiceClient(conn).Export(ctx, &skillsv1.ExportRequest{Scope: f.scope})
				})
				if err != nil {
					return err
				}
				path := skillsHome(values["path"], app.Folder, true)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					return errors.New(w.T("The folder for %s cannot be made: %s.", path, skillsWhy(app, err)))
				}
				if err := fsx.Write(path, []byte(strings.TrimRight(answer.GetSnapshot(), "\n")+"\n"), 0o644); err != nil {
					return errors.New(w.T("The snapshot cannot be saved to %s: %s.", path, skillsWhy(app, err)))
				}
				if values["copy"] == "true" {
					clip(answer.GetSnapshot())
				}
				skillsTell(app, core.ToneGood, w.T("Saved a snapshot of %s and %s to %s.", w.N(answer.GetSkills(), "%d skill", "%d skills", answer.GetSkills()),
					w.N(answer.GetTaps(), "%d tap", "%d taps", answer.GetTaps()), kit.Tilde(path)))
				return nil
			}})
	})
}

// skillsWhere is the form field that asks whether a file is on this computer or on the server's computer.
func skillsWhere(w *lang.Language, label string) kit.Field {
	return kit.Field{Key: "where", Label: label, Kind: kit.FieldChoice, Value: "here",
		Help:    w.T("The server runs on another computer. A path on the server's computer is read the way the server reads it."),
		Options: []kit.Option{{Value: "here", Title: w.T("This computer")}, {Value: "server", Title: w.T("The server's computer")}}}
}

// skillsQuote returns a path the way a slash command reads it as one word.
func skillsQuote(path string) string {
	if path != "" && !strings.ContainsAny(path, " \t\"'\\$`") {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// skillsSnapshotPath returns where a snapshot is saved and read from unless the user says otherwise.
func skillsSnapshotPath(app *core.App) string {
	folder := app.Folder
	if folder == "" {
		folder, _ = os.UserHomeDir()
	}
	return kit.Tilde(filepath.Join(folder, "skills-snapshot.json"))
}

// skillsReason returns why a file could not be read or written, without the path the error repeats.
func skillsReason(err error) string {
	var failed *fs.PathError
	if errors.As(err, &failed) {
		return core.Said(failed.Err)
	}
	return core.Said(err)
}

// skillsWhy returns why a local file could not be read or written, in the window's language.
func skillsWhy(app *core.App, err error) string {
	var failed *fs.PathError
	if errors.As(err, &failed) {
		return app.Say(failed.Err)
	}
	return app.Say(err)
}

// skillsImport asks for a snapshot file and how to install from it, and shows the install. The file is on this computer, or on the
// server's computer when the server runs on another one and the user picks that.
func skillsImport(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, remote bool) {
	fields := []kit.Field{
		{Key: "path", Label: w.T("Snapshot file"), Value: skillsSnapshotPath(app), Needed: true},
		{Key: "yes", Kind: kit.FieldToggle, Value: "false", Label: w.T("Install without stopping to confirm")},
		{Key: "force", Kind: kit.FieldToggle, Value: "false", Label: w.T("Install even when the scan advises caution")},
	}
	if remote {
		fields = append([]kit.Field{skillsWhere(w, w.T("The file is on"))}, fields...)
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Install from a snapshot"), Action: w.T("Install"), Close: close, Fields: fields,
			About: w.T("Every skill in the snapshot is scanned before it installs. When the scan has questions about a skill, the skill waits for you to confirm it."),
			Submit: func(_ context.Context, values map[string]string) error {
				if values["where"] == "server" {
					line := "/skills snapshot import " + skillsQuote(strings.TrimSpace(values["path"]))
					if values["force"] == "true" {
						line += " --force"
					}
					nav.Command(line)
					return nil
				}
				path := skillsHome(values["path"], app.Folder, true)
				data, err := os.ReadFile(path)
				if errors.Is(err, fs.ErrNotExist) {
					return errors.New(w.T("There is no file at %s.", path))
				}
				if err != nil {
					return errors.New(w.T("The file %s cannot be read: %s.", path, skillsWhy(app, err)))
				}
				snapshot, yes, forced := string(data), values["yes"] == "true", values["force"] == "true"
				nav.Ask(func(close func()) m.Node {
					return skillsTask(skillsTaskProps{title: w.T("Install from %s", kit.Tilde(path)), scope: f.scope, close: close, done: f.listed.Reload,
						run: func(ctx context.Context, conn core.Conn, tell func(*skillsv1.Line), _ string, force bool) (skillsEnd, error) {
							stream, err := skillsv1connect.NewSkillsServiceClient(conn).Import(ctx, &skillsv1.ImportRequest{Scope: f.scope,
								Snapshot: snapshot, Force: forced || force, Yes: yes})
							if err != nil {
								return skillsEnd{}, err
							}
							defer stream.Close()
							last, err := skillsReceive(stream.Receive, tell, skillsCut(w))
							if err != nil {
								return skillsEnd{}, err
							}
							said := w.T("Installed %s and added %s.", w.N(last.GetInstalled(), "%d skill", "%d skills", last.GetInstalled()),
								w.N(last.GetTaps(), "%d tap", "%d taps", last.GetTaps()))
							ended := skillsEnd{staged: last.GetPending(), good: len(last.GetFailed()) == 0}
							if failed := last.GetFailed(); len(failed) > 0 {
								said += " " + w.T("These did not install: %s.", w.List(failed...))
								ended.forceable = !forced && !force
							}
							ended.said = said
							return ended, nil
						}})
				})
				return nil
			}})
	})
}
