package profiles

import (
	"context"

	"github.com/google/uuid"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// listProps are the props for listTab.
type listProps struct {
	listed kit.Query[*profilev1.ListResponse]
	reload func()
}

// listTab is the table of profiles.
var listTab = component.New(func(c *state.Ctx, props listProps) element.Node {
	env := kit.Use(c)
	open := func(name, tab string) {
		env.Push(name, profilePage(pageProps{name: name, tab: tab, leave: func() { env.Back() }}))
	}
	arrived := func(name string) {
		env.Back()
		open(name, tabOverview)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("New profile"), Key: "a", Primary: true, Do: func() {
			env.Push(kit.T("New profile"), creator(creatorProps{done: arrived}))
		}},
		{Label: kit.T("Install"), Key: "t", Do: func() {
			env.Push(kit.T("Install a distribution"), installer(installerProps{done: arrived}))
		}},
		{Label: kit.T("Import"), Key: "i", Do: func() {
			env.Push(kit.T("Import a profile"), importer(importerProps{done: arrived}))
		}},
		{Label: kit.T("Describe all"), Key: "g",
			Confirm: kit.T("Let the helper model describe every profile that you have not described yourself? This replaces generated descriptions."),
			Do:      func() { describeAll(env, props.reload) }},
		{Label: kit.T("Save a long text"), Key: "v", Do: func() { keepText(env) }},
		{Label: kit.T("Reload"), Key: "r", Do: props.reload},
	}}, kit.Load(props.listed, func(r *profilev1.ListResponse) element.Node {
		return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*profilev1.Profile]{
				{Title: kit.T("Profile"), Width: style.Fr(2), Text: title},
				{Title: kit.T("State"), Width: 14, Text: func(p *profilev1.Profile) string { said, _ := standing(p); return said },
					Tone: func(p *profilev1.Profile) style.Tone { _, tone := standing(p); return tone }},
				{Title: kit.T("Start"), Width: 14, Text: func(p *profilev1.Profile) string {
					if p.GetSticky() || p.GetName() == r.GetOpeningProfile() {
						return kit.T("Yes")
					}
					return ""
				}},
				{Title: kit.T("Model"), Width: style.Fr(2), Text: (*profilev1.Profile).GetModel},
			}
			if size.W >= 90 {
				columns = append(columns,
					kit.Column[*profilev1.Profile]{Title: kit.T("Skills"), Width: 9, Align: style.End,
						Text: func(p *profilev1.Profile) string { return kit.Number(p.GetSkills()) }},
					kit.Column[*profilev1.Profile]{Title: kit.T("Description"), Width: style.Fr(3), Quiet: true,
						Text: (*profilev1.Profile).GetDescription})
			}
			return kit.Table(kit.TableProps[*profilev1.Profile]{
				Label: kit.T("Profiles"), Items: r.GetProfiles(), Key: (*profilev1.Profile).GetName, Columns: columns,
				Filter: len(r.GetProfiles()) > 8, OnOpen: func(p *profilev1.Profile) { open(p.GetName(), tabOverview) },
				Actions: func(p *profilev1.Profile) []kit.Action {
					return append(profileActions(env, p, props.reload, func(string) { props.reload() }, props.reload),
						kit.Action{Label: kit.T("Export"), Key: "x", Do: func() { open(p.GetName(), tabExport) }})
				},
			})
		})
	}))
})

// title returns a profile's name, together with its display name if that is different.
func title(p *profilev1.Profile) string {
	if shown := kit.Or(p.GetDisplayName(), p.GetBotTitle()); shown != "" && shown != p.GetName() {
		return kit.T("%s (%s)", shown, p.GetName())
	}
	return p.GetName()
}

// standing returns a profile's most important status in a word or two, and its tone.
func standing(p *profilev1.Profile) (string, style.Tone) {
	switch {
	case p.GetUnusable() != "":
		return kit.T("Not usable"), style.Danger
	case p.GetActive():
		return kit.T("This window"), style.Primary
	case p.GetElsewhere() != "":
		return kit.T("Runs elsewhere"), style.Warning
	case len(p.GetUnsettled()) > 0:
		return kit.T("Needs cleanup"), style.Warning
	case p.GetWindows() > 0:
		return kit.N(p.GetWindows(), "%d window", "%d windows", p.GetWindows()), style.Neutral
	case p.GetServed():
		return kit.T("Running"), style.Success
	}
	return "-", style.Neutral
}

// profileActions returns the most common actions for a profile. They call reload after a change, renamed with the profile's new name
// after a rename, and gone after a deletion.
func profileActions(env *kit.Env, p *profilev1.Profile, reload func(), renamed func(name string), gone func()) []kit.Action {
	name := p.GetName()
	written := p.GetDescription() != "" && !p.GetDescriptionAuto()
	generate := kit.Action{Label: kit.T("Generate description"), Key: "w", Do: func() { describe(env, name, written, reload) }}
	if written {
		generate.Confirm = kit.T("Let the helper model replace your description for %s?", name)
	}
	start := kit.Action{Label: kit.T("Make start profile"), Key: "o", Disabled: p.GetSticky() || p.GetUnusable() != "",
		Confirm: kit.T("Make %s the start profile? The server starts on it and uses it for calls that do not specify a profile.", name),
		Run: func(ctx context.Context) error {
			if _, err := service(env).SetOpening(ctx, &profilev1.SetOpeningRequest{Name: name}); err != nil {
				return err
			}
			env.Done(kit.T("%s is the start profile", name))
			reload()
			return nil
		}}
	if p.GetSticky() && !p.GetDefault() {
		start = kit.Action{Label: kit.T("Reset start profile"), Key: "o",
			Confirm: kit.T("Make the default profile the start profile again?"),
			Run: func(ctx context.Context) error {
				answer, err := service(env).SetOpening(ctx, &profilev1.SetOpeningRequest{})
				if err != nil {
					return err
				}
				env.Done(kit.T("%s is the start profile", answer.GetProfile().GetName()))
				reload()
				return nil
			}}
	}
	return []kit.Action{
		{Label: kit.T("Switch to it"), Key: "s", Primary: true, Disabled: p.GetActive() || p.GetUnusable() != "",
			Run: func(ctx context.Context) error {
				if err := switchTo(ctx, env, name); err != nil {
					return err
				}
				reload()
				return nil
			}},
		{Label: kit.T("Description"), Key: "e", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Describe %s", name), Label: kit.T("Description"), Value: p.GetDescription(), Lines: true, Optional: true,
				Hint: kit.T("Describe the profile's strengths. Agents that assign work to profiles read this. Leave it empty to remove the description."),
				Yes:  kit.T("Save"),
				Submit: func(ctx context.Context, text string) error {
					_, err := service(env).Describe(ctx, &profilev1.DescribeRequest{
						Name: name, Text: text, Clear: joined(text) == "", RequestId: uuid.NewString(),
					})
					if err == nil {
						reload()
					}
					return err
				},
			})
		}},
		generate,
		{Label: kit.T("Rename"), Key: "n", Do: func() {
			about, label := kit.T("Its launchers and all other references to it are updated."), kit.T("New name")
			value := name
			if p.GetDefault() {
				about, label = kit.T("The default profile keeps its name. This only changes how it is shown."), kit.T("Display name")
				value = p.GetDisplayName()
			}
			env.Prompt(kit.Prompt{Title: kit.T("Rename %s", name), Label: label, Hint: about, Value: value, Yes: kit.T("Rename"),
				Submit: func(ctx context.Context, next string) error { return rename(ctx, env, p, next, false, renamed) }})
		}},
		start,
		{Label: kit.T("Delete"), Key: "d", Tone: style.Danger, Hidden: p.GetDefault(),
			Confirm: kit.T("Delete the profile %s? This permanently deletes its settings, keys, sessions, skills and everything else in %s.",
				name, p.GetPath()),
			Run: func(ctx context.Context) error { return remove(ctx, env, p, false, gone) }},
	}
}

// switchTo switches the window to a profile. It asks the server first, which returns an error if windows cannot use the profile.
func switchTo(ctx context.Context, env *kit.Env, name string) error {
	if _, err := service(env).Switch(ctx, &profilev1.SwitchRequest{Name: name}); err != nil {
		return err
	}
	if err := env.SwitchProfile(ctx, name); err != nil {
		return err
	}
	env.Done(kit.T("This window uses the profile %s", name))
	return nil
}

// rename changes a profile's name. If other windows are using the profile, it asks the user first.
func rename(ctx context.Context, env *kit.Env, p *profilev1.Profile, next string, others bool, renamed func(string)) error {
	r, err := service(env).Rename(ctx, &profilev1.RenameRequest{Old: p.GetName(), New: next, Others: others, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	if r.GetWindows() > 0 && !others {
		env.Confirm(kit.Confirmation{
			Title: kit.T("Rename %s", p.GetName()), Yes: kit.T("Rename"), Tone: style.Warning,
			Body: kit.N(r.GetWindows(), "%d other window is using this profile. Rename it and move that window to the new name?",
				"%d other windows are using this profile. Rename it and move those windows to the new name?", r.GetWindows()),
			Run: func(ctx context.Context) error { return rename(ctx, env, p, next, true, renamed) },
		})
		return nil
	}
	told(env, kit.T("%s is renamed to %s", p.GetName(), r.GetName()), r.GetDone(), r.GetFailed())
	name := r.GetName()
	if p.GetDefault() {
		name = p.GetName()
	}
	renamed(name)
	return nil
}

// remove deletes a profile. If other windows are using the profile, it asks the user first.
func remove(ctx context.Context, env *kit.Env, p *profilev1.Profile, others bool, gone func()) error {
	r, err := service(env).Delete(ctx, &profilev1.DeleteRequest{Name: p.GetName(), Others: others, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	if r.GetWindows() > 0 && !others {
		env.Confirm(kit.Confirmation{
			Title: kit.T("Delete %s", p.GetName()), Yes: kit.T("Delete"), Tone: style.Danger,
			Body: kit.N(r.GetWindows(), "%d other window is using this profile. Delete it and move that window to the default profile?",
				"%d other windows are using this profile. Delete it and move those windows to the default profile?", r.GetWindows()),
			Run: func(ctx context.Context) error { return remove(ctx, env, p, true, gone) },
		})
		return nil
	}
	failed := r.GetFailed()
	title := kit.T("%s is deleted", p.GetName())
	if r.GetFailure() != "" {
		failed = append([]string{r.GetFailure()}, failed...)
		title = kit.T("%s could not be deleted completely", p.GetName())
	}
	told(env, title, r.GetDone(), failed)
	gone()
	return nil
}

// described writes each profile's new description, or the reason it has not changed, to a log.
func described(log *kit.Log, all []*profilev1.Described) {
	if len(all) == 0 {
		log.Line(kit.T("You have described every profile yourself, so there was nothing to do."))
	}
	for _, d := range all {
		if d.GetOk() {
			log.Say(style.Success, d.GetName())
			log.Line("  " + d.GetDescription())
			continue
		}
		log.Say(style.Warning, d.GetName())
		log.Line("  " + d.GetReason())
	}
}

// describe asks the helper model to write a profile's description.
func describe(env *kit.Env, name string, overwrite bool, done func()) {
	env.Task(kit.Task{Title: kit.T("Describe %s", name), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("The helper model is writing the description"), 0, 0)
		r, err := service(env).Describe(ctx, &profilev1.DescribeRequest{
			Name: name, Auto: true, Overwrite: overwrite, RequestId: uuid.NewString(),
		})
		if err == nil {
			described(log, r.GetProfiles())
		}
		return err
	}, Done: func(error) { done() }})
}

// describeAll asks the helper model to describe every profile that the user has not described.
func describeAll(env *kit.Env, done func()) {
	env.Task(kit.Task{Title: kit.T("Describe all profiles"), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("The helper model is writing the descriptions"), 0, 0)
		r, err := service(env).Describe(ctx, &profilev1.DescribeRequest{Auto: true, All: true, RequestId: uuid.NewString()})
		if err == nil {
			described(log, r.GetProfiles())
		}
		return err
	}, Done: func(error) { done() }})
}

// keepText saves a long text in the profile's folder and shows the line that represents it in a message.
func keepText(env *kit.Env) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Save a long text"), Label: kit.T("Text"), Lines: true, Yes: kit.T("Save"),
		Hint: kit.T("The text is saved in this window's profile folder. Your message then refers to the file instead of including the text."),
		Submit: func(ctx context.Context, text string) error {
			r, err := service(env).CollapsePaste(ctx, &profilev1.CollapsePasteRequest{Text: text, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			env.Dialog(kit.Dialog{Title: kit.T("The text is saved"), Width: 84, Body: func(shut func()) element.Node {
				return component.Col(component.Props{Gap: 1},
					kit.Quiet(kit.T("Put this line in a message, and the agent reads the text from the file.")),
					component.Text(r.GetPlaceholder()),
					kit.Facts(kit.Fact{Label: kit.T("File"), Value: r.GetPath()},
						kit.Fact{Label: kit.T("Lines"), Value: kit.Number(r.GetLines())}),
					kit.Buttons(
						kit.Action{Label: kit.T("Copy the line"), Primary: true, Do: func() { env.Copy(r.GetPlaceholder()) }},
						kit.Action{Label: kit.T("Send it to the chat"), Do: func() {
							shut()
							env.Send(r.GetPlaceholder())
						}},
						kit.Action{Label: kit.T("Close"), Do: shut}),
				)
			}})
			return nil
		},
	})
}
