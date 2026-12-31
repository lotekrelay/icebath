package settings

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// profiles shows the separate sets of settings, providers, keys and sessions this server keeps, and everything done with one.
var profiles = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "profiles")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) && v.Argument != "profiles" {
			show(settingsform.ID)
		} else {
			show("profiles")
		}
	})
	return ui.Parts("Profiles", state.Bind(at, show), ui.Part{ID: "profiles", Label: "Profiles", Content: roster()}, settingsform.Part("profiles", v))
})

// member is a line of the list: a profile, the cleanup a deleted one left, or a launcher of a profile that is gone.
type member struct {
	*profilev1.Profile
	unfinished *profilev1.Unfinished
	launcher   *profilev1.ShellAlias
}

func (m member) key() string {
	switch {
	case m.unfinished != nil:
		return "unfinished " + m.unfinished.GetName()
	case m.launcher != nil:
		return "launcher " + m.launcher.GetAlias()
	}
	return m.GetName()
}

// known is everything the page reads at once.
type known struct {
	*profilev1.ListResponse
	launchers *profilev1.AliasesResponse
}

// flip turns something of a profile on or off.
type flip struct {
	profile string
	on      bool
}

// launcher is a launcher to write for a profile, or to remove.
type launcher struct {
	profile, name string
	remove        bool
}

// open says which dialog is open, and for which profile.
type open struct{ form, profile string }

var roster = component.View(func(c *state.Ctx) element.Node {
	l, words := state.Use(c, link.Current), link.Words(c)
	here := state.Use(c, l.Server())
	opened, show := state.UseState(c, open{})
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (known, error) {
		service := profilev1connect.NewProfileServiceClient(conn)
		all, err := service.List(ctx, &profilev1.ListRequest{})
		if err != nil {
			return known{}, err
		}
		launchers, err := service.Aliases(ctx, &profilev1.AliasesRequest{})
		return known{all, launchers}, err
	})
	again := listed.Reload

	// Another profile brings the list anew. It gets the keyboard then, unless the person is writing, so the keys they press next reach it.
	at, program := state.Use(c, ui.Here), state.Use(c, app.Current)
	was := state.UseRef(c, here.Profile)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if was.Current != here.Profile && at.Heir != nil {
			if on := program.Read(app.ActiveElement); on == nil || on.Role() != "textbox" || ui.InDialog(on) {
				at.Heir()
			}
		}
		was.Current = here.Profile
		return nil
	}, state.On(here.Profile))
	changed := func(string, link.Outcome) { again() }
	flipped := func(flip, link.Outcome) { again() }

	move := link.Do(c, link.Act[string]{Name: "Switch profile", Done: changed, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		if _, err := profilev1connect.NewProfileServiceClient(conn).Switch(ctx, &profilev1.SwitchRequest{Name: name}); err != nil {
			return link.Outcome{}, err
		}
		return link.Did("This window works in the profile " + name + "."), l.Switch(ctx, name)
	}})
	start := link.Do(c, link.Act[string]{Name: "Set the start profile", Done: changed, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		done, err := profilev1connect.NewProfileServiceClient(conn).SetOpening(ctx, &profilev1.SetOpeningRequest{Name: name})
		return link.Did("The server starts on the profile " + done.GetProfile().GetName() + ", and calls that name no profile use it."), err
	}})
	remove := link.Do(c, link.Act[string]{Name: "Delete the profile", Done: changed, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		return removeProfile(ctx, conn, l, name)
	}})
	settle := link.Do(c, link.Act[string]{Name: "Finish the cleanup", Done: changed, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		done, err := profilev1connect.NewProfileServiceClient(conn).Settle(ctx, &profilev1.SettleRequest{Name: name, RequestId: rand.Text()})
		if done.GetNothing() {
			return link.Did("Nothing is left to clean up for " + name + "."), err
		}
		return ended("The cleanup is finished.", done.GetDone(), done.GetFailed(), ""), err
	}})
	launch := link.Do(c, link.Act[launcher]{Name: "Change the launcher", Done: func(launcher, link.Outcome) { again() },
		Call: func(ctx context.Context, conn link.Conn, a launcher) (link.Outcome, error) {
			done, err := profilev1connect.NewProfileServiceClient(conn).Alias(ctx, &profilev1.AliasRequest{Name: a.profile, Alias: a.name, Remove: a.remove, RequestId: rand.Text()})
			return link.Outcome{Said: done.GetNote(), Detail: done.GetPath()}, err
		}})
	skills := link.Do(c, link.Act[flip]{Name: "Change the bundled skills", Done: flipped, Call: func(ctx context.Context, conn link.Conn, f flip) (link.Outcome, error) {
		done, err := profilev1connect.NewProfileServiceClient(conn).Bundled(ctx, &profilev1.BundledRequest{Name: f.profile, On: f.on})
		return link.Did(done.GetNote()), err
	}})
	sync := link.Do(c, link.Act[flip]{Name: "Change the import sync", Done: flipped, Call: func(ctx context.Context, conn link.Conn, f flip) (link.Outcome, error) {
		done, err := profilev1connect.NewProfileServiceClient(conn).SyncImports(ctx, &profilev1.SyncImportsRequest{Name: f.profile, On: f.on})
		return link.Did(done.GetNote()), err
	}})
	describe := link.Do(c, link.Act[string]{Name: "Write a description", Done: changed, Call: describeProfile})
	update := link.Do(c, link.Act[string]{Name: "Update the distribution", Done: changed,
		Ask: func(name string) *link.Question {
			return &link.Question{Title: "Update " + name + "?", Text: "The server fetches the distribution again from where it was installed from. The profile keeps its own data and its settings.", Yes: "Update"}
		},
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			done, err := profilev1connect.NewProfileServiceClient(conn).Update(ctx, &profilev1.UpdateRequest{Name: name, RequestId: rand.Text()})
			return link.Outcome{Said: name + " has version " + cmp.Or(done.GetPlan().GetManifest().GetVersion(), "unknown") + " now.", Detail: done.GetPlan().GetProvenance()}, err
		}})
	export := link.Task(c, link.Job[string, icebath.Transfer]{Name: "Export the profile", Inline: true, Run: func(ctx context.Context, w *icebath.Client, name string, tell func(icebath.Transfer)) (link.Outcome, error) {
		saved, err := w.SaveExport(ctx, name, icebath.SaveOptions{Progress: tell})
		return link.Outcome{Said: "The archive of " + name + " is on this computer. It holds no keys and no sign-ins.", Detail: saved.Path + "\n" + words.Size(float64(saved.Size))}, err
	}})

	about := aboutProps{profile: opened.profile, close: func() { show(open{}) }, done: again}
	var form element.Node
	switch opened.form {
	case "new":
		form = newProfile(newProfileProps{aboutProps: about, known: listed})
	case "rename":
		form = renameProfile(about)
	case "description":
		form = describing(about)
	case "persona":
		form = persona(about)
	case "import":
		form = importing(about)
	case "install":
		form = installing(about)
	}
	going := ui.Outcome(export)
	if name, busy := export.On(); busy {
		going = component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, component.Spinner(component.SpinnerProps{Label: "Exporting " + name + ", " + words.Size(float64(export.State().Bytes))}),
			ui.Button(ui.Can("Stop", "", export.Cancel), false))
	}

	// further is what a person does with a profile now and then. It stands in a dialog of its own, so the facts have the pane.
	further := func(m *profilev1.Profile) []ui.Command {
		turn := func(on bool, off, label string) string {
			if on {
				return label
			}
			return off
		}
		name := m.GetName()
		commands := []ui.Command{ui.Do("Have the server write a description", "w", describe, name)}
		if !m.GetSticky() {
			commands = append(commands, ui.Do("Start the server on it", "s", start, name))
		}
		commands = append(commands, ui.Do(turn(m.GetAlias() != "", "Make a launcher", "Remove the launcher"), "l", launch, launcher{name, m.GetAlias(), m.GetAlias() != ""}),
			ui.Do(turn(m.GetBundled(), "Take all bundled skills", "Take only the essential skills"), "b", skills, flip{name, !m.GetBundled()}),
			ui.Do(turn(m.GetSyncImports(), "Sync the imported agent settings", "Stop syncing the imported agent settings"), "y", sync, flip{name, !m.GetSyncImports()}))
		if m.GetDistribution() != "" {
			commands = append(commands, ui.Do("Update the distribution", "u", update, name))
		}
		if len(m.GetUnsettled()) > 0 {
			commands = append(commands, ui.Do("Finish the cleanup", "f", settle, name))
		}
		return commands
	}
	if now, _ := listed.Value(); opened.form == "more" {
		for _, one := range now.GetProfiles() {
			if one.GetName() == opened.profile {
				form = more(moreProps{one.GetName(), further(one), about.close})
			}
		}
	}

	return component.Col(ui.Filling(component.Props{Gap: 1}), going, ui.Show(listed, func(all known) element.Node {
		var items []member
		for _, p := range all.GetProfiles() {
			items = append(items, member{Profile: p})
		}
		for _, u := range all.GetUnfinished() {
			items = append(items, member{unfinished: u})
		}
		for _, a := range all.launchers.GetAliases() {
			if a.GetOrphan() {
				items = append(items, member{launcher: a})
			}
		}
		can := func(label, key, form, name string) ui.Command {
			return ui.Can(label, key, func() { show(open{form, name}) })
		}
		return ui.Browse(ui.Browser[member]{Label: "profiles", Items: items, Key: member.key, Group: member.group,
			Row:    func(m member) ui.Row { return m.row(here.Profile, all.GetOpeningProfile()) },
			Detail: func(m member) element.Node { return m.detail(all) },
			Page: []ui.Command{can("New profile", "n", "new", ""), can("Import an archive", "i", "import", ""), can("Install a distribution", "t", "install", ""),
				ui.Do("Describe every profile", "shift+w", describe, "")},
			Commands: func(m member) []ui.Command {
				switch {
				case m.unfinished != nil:
					return []ui.Command{ui.Do("Finish the cleanup", "u", settle, m.unfinished.GetName())}
				case m.launcher != nil:
					return []ui.Command{ui.Do("Remove the launcher", "l", launch, launcher{m.launcher.GetProfile(), m.launcher.GetAlias(), true})}
				}
				name := m.GetName()
				var commands []ui.Command
				if name != here.Profile {
					use := ui.Do("Switch to it", "", move, name)
					use.Disabled = use.Disabled || m.GetUnusable() != ""
					commands = append(commands, use)
				}
				commands = append(commands, can("Rename", "e", "rename", name), can("Copy", "c", "new", name), can("Persona", "p", "persona", name), can("Description", "d", "description", name),
					ui.Do("Export", "x", export, name), can("More", "m", "more", name))
				if !m.GetDefault() {
					commands = append(commands, ui.Do("Delete", "delete", remove, name))
				}
				return commands
			}})
	}), form)
})

type moreProps struct {
	title    string
	commands []ui.Command
	close    func()
}

// more lists commands in a dialog, which closes as one of them runs.
var more = component.New(func(c *state.Ctx, p moreProps) element.Node {
	return ui.Dialog(component.DialogProps{Title: p.title, Width: style.Clamp(40, style.Full-6, 56), Open: state.Bind(true, func(bool) { p.close() })}, moreKeys(p))
})

// moreKeys has the keys of the commands work while the dialog is open.
var moreKeys = component.New(func(c *state.Ctx, p moreProps) element.Node {
	commands := slices.Clone(p.commands)
	for i, one := range commands {
		commands[i].Run = func() { p.close(); one.Run() }
	}
	ui.UseCommands(c, commands...)
	return component.Col(component.Props{AlignItems: style.Start}, element.Each(commands, func(k ui.Command) string { return k.Label }, func(_ int, k ui.Command) element.Node { return ui.Button(k, false) }))
})

// ended says how a change with several steps went, in the server's lines. A step that failed leaves a warning, and failure makes it one.
func ended(said string, done, failed []string, failure string) link.Outcome {
	out := link.Outcome{Said: said, Detail: strings.Join(slices.Concat(done, failed), "\n")}
	if len(failed) > 0 {
		out.Tone, out.Next = link.Warned, "The server tries the unfinished steps again. Settings > Profiles can finish them now."
	}
	if failure != "" {
		out.Tone, out.Said = link.Broke, failure
	}
	return out
}

func count(n int32, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprint(n) + " " + many
}

// removeProfile deletes a profile once the person read what goes with it, which the server's facts about the profile tell.
func removeProfile(ctx context.Context, conn link.Conn, l *link.Link, name string) (link.Outcome, error) {
	service := profilev1connect.NewProfileServiceClient(conn)
	if !link.Consented(ctx) {
		shown, err := service.Show(ctx, &profilev1.ShowRequest{Name: name})
		if err != nil {
			return link.Outcome{}, err
		}
		p := shown.GetProfile()
		lines := []string{"The folder " + p.GetPath() + " goes with everything in it: its settings, its sessions and " + count(p.GetSkills(), "skill", "skills") + "."}
		if p.GetHasEnv() {
			lines = append(lines, "Its keys go too.")
		}
		if p.GetAlias() != "" {
			lines = append(lines, "Its launcher "+p.GetAlias()+" goes.")
		}
		if p.GetServed() {
			lines = append(lines, "Its schedules and chat apps stop.")
		}
		if p.GetWindows() > 0 {
			lines = append(lines, count(p.GetWindows(), "other window holds it and moves", "other windows hold it and move")+" to the default profile.")
		}
		return link.Outcome{Ask: &link.Question{Title: "Delete the profile " + name + "?", Text: strings.Join(append(lines, "This cannot be undone. Export the profile first to keep a copy."), "\n"), Yes: "Delete", Danger: true}}, nil
	}
	done, err := service.Delete(ctx, &profilev1.DeleteRequest{Name: name, Others: true, RequestId: rand.Text()})
	if err != nil {
		return link.Outcome{}, err
	}
	return follow(ctx, conn, l, name, "", ended("Deleted the profile "+name+".", done.GetDone(), done.GetFailed(), done.GetFailure())), nil
}

// follow moves the window along when the profile it works in is gone from under its name: to the new name, or to the default profile when
// to is empty. The server tells every window of a rename and a deletion but the one that asked for it.
func follow(ctx context.Context, conn link.Conn, l *link.Link, was, to string, out link.Outcome) link.Outcome {
	if l.Here().Profile != was {
		return out
	}
	all, err := profilev1connect.NewProfileServiceClient(conn).List(ctx, &profilev1.ListRequest{})
	if err == nil {
		if slices.ContainsFunc(all.GetProfiles(), func(p *profilev1.Profile) bool { return p.GetName() == was }) {
			return out // The default profile keeps its name.
		}
		err = l.Switch(ctx, cmp.Or(to, all.GetDefaultProfile()))
	}
	if err != nil {
		out.Tone, out.Next = link.Warned, "This window could not move along. Switch it to another profile. "+link.Sentence(err)
	}
	return out
}

// describeProfile has the server write the description of a profile, or of every profile without one when name is empty.
func describeProfile(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
	done, err := profilev1connect.NewProfileServiceClient(conn).Describe(ctx, &profilev1.DescribeRequest{Name: name, Auto: true, All: name == "", Overwrite: name != "", RequestId: rand.Text()})
	if err != nil {
		return link.Outcome{}, err
	}
	out := link.Outcome{Said: "Every profile has a description already."}
	var lines []string
	for _, d := range done.GetProfiles() {
		if d.GetOk() {
			lines = append(lines, d.GetName()+": "+d.GetDescription())
		} else {
			out.Tone = link.Broke
			lines = append(lines, d.GetName()+": "+d.GetReason())
		}
	}
	if len(lines) > 0 {
		out.Said = strings.Join(lines, "\n")
	}
	return out, nil
}

func (m member) group() string {
	switch {
	case m.unfinished != nil:
		return "Deleted, cleanup unfinished"
	case m.launcher != nil:
		return "Launchers without a profile"
	}
	return "Profiles"
}

func (m member) row(here, opening string) ui.Row {
	switch {
	case m.unfinished != nil:
		return ui.Row{State: ui.Attention, Name: m.unfinished.GetName(), About: strings.Join(m.unfinished.GetUnsettled(), " "), Status: "unfinished"}
	case m.launcher != nil:
		return ui.Row{State: ui.Attention, Name: m.launcher.GetAlias(), About: m.launcher.GetPath(), Status: "left over"}
	}
	row := ui.Row{Name: m.GetName(), About: cmp.Or(m.GetDescription(), m.GetDisplayName(), m.GetModel())}
	var words []string
	if m.GetName() == here {
		row.State, words = ui.Good, append(words, "in use here")
	}
	if m.GetName() == opening {
		words = append(words, "starts first")
	}
	if m.GetElsewhere() != "" {
		words = append(words, "runs elsewhere")
	}
	if len(m.GetUnsettled()) > 0 {
		row.State, words = ui.Attention, append(words, "cleanup unfinished")
	}
	if m.GetUnusable() != "" {
		row.State, words = ui.Failed, append(words, "cannot be used")
	}
	row.Status = strings.Join(words, ", ")
	return row
}

func (m member) detail(all known) element.Node {
	switch {
	case m.unfinished != nil:
		return component.Text(strings.Join(m.unfinished.GetUnsettled(), "\n"), ui.Prose)
	case m.launcher != nil:
		return ui.Sheet(ui.Fact{Label: "Script", Value: m.launcher.GetPath()}, ui.Fact{Label: "Starts the server on", Value: m.launcher.GetProfile(), State: ui.Attention, Notes: []string{"This profile is gone."}})
	}
	var facts []ui.Fact
	add := func(at ui.State, label, value string, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: value, State: at, Notes: slices.DeleteFunc(notes, func(note string) bool { return note == "" })})
		}
	}
	add(ui.Failed, "Cannot be used", m.GetUnusable())
	add(ui.Attention, "Unfinished", strings.Join(m.GetUnsettled(), " "))
	add(ui.Attention, "Runs elsewhere", m.GetElsewhere())
	add(ui.Attention, "Shares a bot", strings.Join(m.GetShared(), ", "), "The default profile signs in to the same one, and a bot can belong to one profile only.")
	by := ""
	if m.GetDescriptionAuto() {
		by = "The server wrote it."
	}
	add(ui.Plain, "Description", m.GetDescription(), by)
	add(ui.Plain, "Shown as", m.GetDisplayName())
	add(ui.Plain, "Model", strings.Trim(m.GetProvider()+" / "+m.GetModel(), " /"))
	yes := map[bool]string{true: "Yes", false: "No"}
	add(ui.Plain, "Skills", fmt.Sprint(m.GetSkills()))
	add(ui.Plain, "Keys of its own", yes[m.GetHasEnv()])
	add(ui.Plain, "Persona", yes[m.GetHasSoul()])
	add(ui.Plain, "Runs its schedules", yes[m.GetServed()])
	if m.GetWindows() > 0 {
		add(ui.Plain, "Other windows on it", fmt.Sprint(m.GetWindows()))
	}
	path := ""
	if !all.launchers.GetOnPath() {
		path = all.launchers.GetFolder() + " is not on your PATH yet."
	}
	add(ui.Plain, "Launcher", m.GetAlias(), m.GetAliasPath(), path)
	add(ui.Plain, "Bot", m.GetBotTitle())
	add(ui.Plain, "Earlier names", strings.Join(m.GetPreviousNames(), ", "))
	add(ui.Plain, "Folder", m.GetPath())
	var made element.Node
	if m.GetDistribution() != "" {
		made = distribution(m.GetName())
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Sheet(facts...), made)
}

// distribution shows what a profile was installed from.
var distribution = component.New(func(c *state.Ctx, name string) element.Node {
	info := link.Load(c, func(ctx context.Context, conn link.Conn) (*profilev1.InfoResponse, error) {
		return profilev1connect.NewProfileServiceClient(conn).Info(ctx, &profilev1.InfoRequest{Name: name})
	}, name)
	words := link.Words(c)
	return component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("Distribution"), ui.Show(info, func(i *profilev1.InfoResponse) element.Node {
		facts := manifest(i.GetManifest())
		if at, err := time.Parse(time.RFC3339, i.GetManifest().GetInstalledAt()); err == nil {
			facts = append(facts, ui.Fact{Label: "Installed", Value: words.When(at.Local())})
		}
		return ui.Sheet(facts...)
	}))
})

// manifest puts the description of a distribution into lines.
func manifest(m *profilev1.Manifest) []ui.Fact {
	facts := slices.DeleteFunc([]ui.Fact{{Label: "Name", Value: m.GetName()}, {Label: "Version", Value: m.GetVersion()}, {Label: "About", Value: m.GetDescription()}, {Label: "Author", Value: m.GetAuthor()},
		{Label: "License", Value: m.GetLicense()}, {Label: "Needs icebath", Value: m.GetRequires()}, {Label: "From", Value: m.GetSource()}},
		func(f ui.Fact) bool { return f.Value == "" })
	for _, need := range m.GetEnv() {
		f := ui.Fact{Label: need.GetName(), Value: need.GetDescription(), State: ui.Good}
		switch {
		case need.GetSet():
		case need.GetRequired():
			f.State, f.Notes = ui.Attention, []string{"It needs this variable, and nothing sets it."}
		default:
			f.State = ui.Off
		}
		facts = append(facts, f)
	}
	return facts
}
