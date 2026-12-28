package skills

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Filters for the list of installed skills. A source such as hub is also a filter, and a category follows onlyCategory.
const (
	onlyOn       = "on"
	onlyOff      = "off"
	onlyEdited   = "edited"
	onlyCategory = "category:"
)

// installedProps are the props of installedTab.
type installedProps struct {
	listed  *skillsv1.ListResponse
	only    string // Current filter, or empty for all skills
	setOnly func(string)
}

// installedTab is the table of skills that the agent can load.
var installedTab = component.New(func(c *state.Ctx, props installedProps) element.Node {
	env := kit.Use(c)
	r := props.listed
	shown := slices.DeleteFunc(slices.Clone(r.GetSkills()), func(s *skillsv1.Skill) bool { return !within(s, props.only) })
	open := func(s *skillsv1.Skill) { env.Push(s.GetName(), pushedSkill(s.GetName())) }
	narrowed := ""
	if props.only != "" {
		narrowed = kit.T("Showing %s: %s.", kit.N(len(shown), "%d skill", "%d skills", len(shown)), onlyWords(r, props.only))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Learn a skill"), Key: "n", Do: func() { learn(env) }},
		{Label: kit.T("Show only"), Key: "f", Do: func() {
			env.Choose(kit.Choosing{Title: kit.T("Show only"), Options: onlyChoices(r), Pick: func(_ context.Context, only string) error {
				props.setOnly(only)
				return nil
			}})
		}},
		{Label: kit.T("Toggle a category"), Key: "c", Do: func() { toggleCategory(env, r) }},
		{Label: kit.T("Reload"), Key: "r", Run: func(ctx context.Context) error { return reload(ctx, env) }},
	}},
		notes(r),
		kit.Quiet(narrowed),
		component.Responsive(component.Props{Key: "skills", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*skillsv1.Skill]{
				{Title: kit.T("State"), Width: 9, Text: func(s *skillsv1.Skill) string { return first(standing(s)) },
					Tone: func(s *skillsv1.Skill) style.Tone { return second(standing(s)) }},
				{Title: kit.T("Skill"), Width: style.Fr(2), Text: (*skillsv1.Skill).GetName},
				{Title: kit.T("Category"), Width: 16, Quiet: true, Text: (*skillsv1.Skill).GetCategoryTitle},
				{Title: kit.T("From"), Width: 10, Text: func(s *skillsv1.Skill) string { return sourceWords(s.GetSource()) }},
				{Title: kit.T("Marks"), Width: 12, Text: marks, Tone: func(*skillsv1.Skill) style.Tone { return style.Warning }},
			}
			if size.W >= 100 {
				columns = append(columns, kit.Column[*skillsv1.Skill]{Title: kit.T("Description"), Width: style.Fr(3), Quiet: true,
					Text: (*skillsv1.Skill).GetDescription})
			}
			return kit.Table(kit.TableProps[*skillsv1.Skill]{
				Label: kit.T("Installed skills"), Items: shown, Key: (*skillsv1.Skill).GetName, Filter: true, Columns: columns, OnOpen: open,
				Empty:   kit.T("There are no skills here. Open \"Hub\" to install some."),
				Actions: func(s *skillsv1.Skill) []kit.Action { return skillActions(env, s, r.GetSurfaces(), false, nil) },
			})
		}),
	)
})

// notes shows warnings and hints about the profile's skills.
func notes(r *skillsv1.ListResponse) element.Node {
	var all []element.Node
	if r.GetProject() != "" && r.GetProjectSkills() > 0 && !r.GetProjectTrusted() {
		all = append(all, kit.Banner(style.Warning, kit.N(r.GetProjectSkills(),
			"The project %s has %d skill that does not load, because you have not trusted its folder. Open \"Sources\" to trust it.",
			"The project %s has %d skills that do not load, because you have not trusted its folder. Open \"Sources\" to trust it.",
			r.GetProject(), r.GetProjectSkills())))
	}
	if r.GetWaiting() > 0 {
		all = append(all, kit.Banner(style.Primary, kit.N(r.GetWaiting(),
			"The agent wants to make %d change to its skills. Open \"Waiting\" to review it.",
			"The agent wants to make %d changes to its skills. Open \"Waiting\" to review them.", r.GetWaiting())))
	}
	if r.GetRemote() != "" {
		all = append(all, kit.Quiet(kit.T("Commands run in %s, so they cannot use the Python sets on the server's computer.", r.GetRemote())))
	}
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// within reports whether a skill matches a filter.
func within(s *skillsv1.Skill, only string) bool {
	if category, ok := strings.CutPrefix(only, onlyCategory); ok {
		return s.GetCategory() == category
	}
	on := s.GetEssential() || s.GetEnabled() && !offIn(s, kit.Surface)
	switch only {
	case "":
		return true
	case onlyOn:
		return on
	case onlyOff:
		return !on
	case onlyEdited:
		return s.GetModified()
	}
	return s.GetSource() == only
}

// onlyChoices returns the filters for the list.
func onlyChoices(r *skillsv1.ListResponse) []kit.Choice {
	how := kit.T("State")
	all := []kit.Choice{
		{Value: "", Label: kit.T("All skills"), Group: how}, {Value: onlyOn, Label: kit.T("Skills that are on"), Group: how},
		{Value: onlyOff, Label: kit.T("Skills that are off"), Group: how},
		{Value: onlyEdited, Label: kit.T("Edited built-in skills"), Group: how},
	}
	var sources []string
	for _, s := range r.GetSkills() {
		if !slices.Contains(sources, s.GetSource()) {
			sources = append(sources, s.GetSource())
		}
	}
	slices.Sort(sources)
	for _, source := range sources {
		all = append(all, kit.Choice{Value: source, Label: sourceWords(source), Group: kit.T("From")})
	}
	for _, g := range r.GetCategories() {
		all = append(all, kit.Choice{Value: onlyCategory + g.GetName(), Label: g.GetTitle(), Badge: g.GetState(),
			Group: kit.T("Category")})
	}
	return all
}

// onlyWords returns a filter's label.
func onlyWords(r *skillsv1.ListResponse, only string) string {
	for _, o := range onlyChoices(r) {
		if o.Value == only {
			return o.Label
		}
	}
	return sourceWords(only)
}

// learn asks for a source for a new skill, and tells the agent in the chat to write the skill from it.
func learn(env *kit.Env) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Learn a skill"), Label: kit.T("Source"), Lines: true, Yes: kit.T("Learn"),
		Hint: kit.T("A folder, a web address, or something done in this chat. The agent reads it and writes a skill."),
		Submit: func(_ context.Context, what string) error {
			env.Home()
			env.Send("/learn " + strings.TrimSpace(what))
			return nil
		},
	})
}

// reload makes the server look for skills again, and shows which commands were added or removed.
func reload(ctx context.Context, env *kit.Env) error {
	r, err := service(env).Reload(ctx, &skillsv1.ReloadRequest{Scope: scopeOf(env)})
	if err != nil {
		return err
	}
	touch()
	said := kit.N(r.GetTotal(), "There is %d command from skills and bundles.", "There are %d commands from skills and bundles.", r.GetTotal())
	commands := func(all []*skillsv1.Command) string {
		out := make([]string, len(all))
		for i, k := range all {
			out[i] = "/" + k.GetName()
		}
		return names(out)
	}
	if len(r.GetAdded()) > 0 {
		said += " " + kit.T("New: %s.", commands(r.GetAdded()))
	}
	if len(r.GetRemoved()) > 0 {
		said += " " + kit.T("Removed: %s.", commands(r.GetRemoved()))
	}
	env.Notify(style.Success, kit.T("Skills reloaded"), said)
	return nil
}

// toggle turns skills on or off, either in every app or in the given app.
func toggle(ctx context.Context, env *kit.Env, skills []string, on bool, surface string) error {
	r, err := service(env).Toggle(ctx, &skillsv1.ToggleRequest{Scope: scopeOf(env), Names: skills, Enabled: on, Surface: surface})
	if err != nil {
		return err
	}
	touch()
	env.Notify(style.Success, r.GetSaid(), kit.T("New sessions have %s on and %s off.", kit.Number(r.GetEnabled()), kit.Number(r.GetDisabled())))
	return nil
}

// toggleCategory asks for a category and turns all its skills on or off.
func toggleCategory(env *kit.Env, r *skillsv1.ListResponse) {
	var options []kit.Choice
	for _, g := range r.GetCategories() {
		on, off := kit.T("Turn on"), kit.T("Turn off")
		if g.GetOn() < g.GetTotal() {
			options = append(options, kit.Choice{Value: "on:" + g.GetName(), Label: g.GetTitle(), Badge: g.GetState(), Group: on})
		}
		if g.GetOn() > 0 {
			options = append(options, kit.Choice{Value: "off:" + g.GetName(), Label: g.GetTitle(), Badge: g.GetState(), Group: off})
		}
	}
	slices.SortStableFunc(options, func(a, b kit.Choice) int { return strings.Compare(a.Group, b.Group) })
	env.Choose(kit.Choosing{Title: kit.T("Toggle a category"), Options: options, Pick: func(ctx context.Context, picked string) error {
		way, category, _ := strings.Cut(picked, ":")
		var skills []string
		for _, s := range r.GetSkills() {
			if s.GetCategory() == category && !s.GetEssential() {
				skills = append(skills, s.GetName())
			}
		}
		return toggle(ctx, env, skills, way == "on", "")
	}})
}

// toggleIn asks for an app and turns a skill on or off only in that app.
func toggleIn(env *kit.Env, s *skillsv1.Skill, surfaces []*skillsv1.Surface) {
	options := make([]kit.Choice, len(surfaces))
	for i, app := range surfaces {
		options[i] = kit.Choice{Value: app.GetName(), Label: app.GetTitle(), Badge: kit.T("On"), About: kit.T("Turn it off in this app.")}
		if offIn(s, app.GetName()) {
			options[i].Badge, options[i].About = kit.T("Off"), kit.T("Turn it on in this app.")
		}
	}
	env.Choose(kit.Choosing{Title: kit.T("%s in one app", s.GetName()), Options: options, Pick: func(ctx context.Context, app string) error {
		return toggle(ctx, env, []string{s.GetName()}, offIn(s, app), app)
	}})
}

// skillActions returns the actions for an installed skill. The table shows the common actions, and the skill's page shows all of
// them. After the skill is removed, it calls leave.
func skillActions(env *kit.Env, s *skillsv1.Skill, surfaces []*skillsv1.Surface, all bool, leave func()) []kit.Action {
	name, hub := s.GetName(), s.GetSource() == "hub"
	own := s.GetSource() == "local" || s.GetSource() == "create_dir" || s.GetSource() == "project"
	label := kit.T("Turn on")
	if s.GetEnabled() {
		label = kit.T("Turn off")
	}
	pin, lock := kit.T("Pin"), kit.T("Lock")
	if s.GetPinned() {
		pin = kit.T("Unpin")
	}
	if s.GetLocked() {
		lock = kit.T("Unlock")
	}
	return []kit.Action{
		{Label: kit.T("Use in the chat"), Key: "g", Primary: all, Hidden: !all || s.GetCommand() == "", Do: func() {
			env.Home()
			env.Send("/" + s.GetCommand())
		}},
		{Label: label, Key: "t", Hidden: s.GetEssential(), Run: func(ctx context.Context) error {
			return toggle(ctx, env, []string{name}, !s.GetEnabled(), "")
		}},
		{Label: kit.T("In one app"), Key: "o", Hidden: s.GetEssential(), Do: func() { toggleIn(env, s, surfaces) }},
		{Label: kit.T("Show edits"), Key: "e", Hidden: all || !s.GetModified(), Do: func() { env.Push(name, editsPage(name)) }},
		{Label: kit.T("Reset"), Key: "x", Hidden: !s.GetModified(), Do: func() { reset(env, name) }},
		{Label: pin, Key: "p", Hidden: !all || s.GetSource() == "plugin", Run: func(ctx context.Context) error {
			return pinned(ctx, env, name, !s.GetPinned())
		}},
		{Label: lock, Key: "l", Hidden: !all || s.GetSource() == "plugin", Run: func(ctx context.Context) error {
			return locked(ctx, env, name, !s.GetLocked())
		}},
		{Label: kit.T("Check for an update"), Key: "c", Hidden: !all || !hub, Run: func(ctx context.Context) error {
			return checkOne(ctx, env, name)
		}},
		{Label: kit.T("Update"), Key: "u", Hidden: !all || !hub, Do: func() { update(env, name) }},
		{Label: kit.T("Scan again"), Key: "s", Hidden: !all || !hub, Do: func() { audit(env, name, []string{name}) }},
		{Label: kit.T("Publish"), Key: "h", Hidden: !all || !own, Do: func() {
			env.Push(kit.T("Publish %s", name), publishPage(folderOf(s.GetPath())))
		}},
		{Label: kit.T("Uninstall"), Key: "d", Tone: style.Danger, Hidden: !hub,
			Confirm: kit.T("Uninstall %s? This deletes its folder, including your changes.", name),
			Run: func(ctx context.Context) error {
				err := uninstall(ctx, env, name)
				if err == nil && leave != nil {
					leave()
				}
				return err
			}},
	}
}

// uninstall removes a skill that came from the hub.
func uninstall(ctx context.Context, env *kit.Env, name string) error {
	r, err := service(env).Uninstall(ctx, &skillsv1.UninstallRequest{Scope: scopeOf(env), Name: name, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	touch()
	tone := style.Success
	if !r.GetOk() {
		tone = style.Warning
	}
	env.Notify(tone, name, r.GetMessage())
	return nil
}

// checkOne checks one skill for an update.
func checkOne(ctx context.Context, env *kit.Env, name string) error {
	r, err := service(env).Check(ctx, &skillsv1.CheckRequest{Scope: scopeOf(env), Name: name})
	if err != nil {
		return err
	}
	for _, found := range r.GetSkills() {
		words, tone := updateWords(found.GetStatus())
		env.Notify(tone, found.GetName(), words)
	}
	if len(r.GetSkills()) == 0 {
		env.Notify(style.Warning, name, kit.T("The hub does not know this skill."))
	}
	return nil
}

// reset asks how to reset an edited built-in skill.
func reset(env *kit.Env, name string) {
	run := func(ctx context.Context, restore bool) error {
		r, err := service(env).Reset(ctx, &skillsv1.ResetRequest{Scope: scopeOf(env), Name: name, Restore: restore})
		if err != nil {
			return err
		}
		touch()
		told(env, name, r.GetMessage(), syncFacts(r.GetSynced()))
		return nil
	}
	env.Choose(kit.Choosing{Title: kit.T("Reset %s", name), Options: []kit.Choice{
		{Value: "keep", Label: kit.T("Keep my text"), About: kit.T("It no longer counts as edited.")},
		{Value: "restore", Label: kit.T("Restore the original text"), About: kit.T("Your edits are lost.")},
	}, Pick: func(ctx context.Context, how string) error {
		if how == "keep" {
			return run(ctx, false)
		}
		env.Confirm(kit.Confirmation{
			Title: kit.T("Reset %s", name), Tone: style.Danger,
			Body: kit.T("Restore the original text for %s? Your changes to it are lost.", name),
			Run:  func(ctx context.Context) error { return run(ctx, true) },
		})
		return nil
	}})
}

// told shows a result in a toast, or in a dialog when there are details to show.
func told(env *kit.Env, title, said string, facts []kit.Fact) {
	for _, f := range facts {
		if f.Value != "" {
			env.Show(title, component.Col(component.Props{Gap: 1}, component.Text(said), kit.Facts(facts...)))
			return
		}
	}
	env.Notify(style.Success, title, said)
}

// syncFacts describes the changes made by copying the built-in skills into the profile.
func syncFacts(s *skillsv1.Synced) []kit.Fact {
	if s == nil {
		return nil
	}
	return []kit.Fact{
		{Label: kit.T("Copied"), Value: names(s.GetCopied())},
		{Label: kit.T("Updated"), Value: names(s.GetUpdated())},
		{Label: kit.T("Moved"), Value: names(s.GetRelocated())},
		{Label: kit.T("Cleaned up"), Value: names(s.GetCleaned())},
		{Label: kit.T("Added to the hub's list"), Value: names(s.GetBackfilled())},
		{Label: kit.T("Problems"), Value: strings.Join(s.GetProblems(), "\n"), Tone: style.Danger},
	}
}
