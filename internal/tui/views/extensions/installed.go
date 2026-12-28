package extensions

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type installedProps struct {
	desk
	now installed
}

// installedTab shows the profile's extensions in a table, with their state on the server.
var installedTab = component.New(func(c *state.Ctx, props installedProps) element.Node {
	d, r := props.desk, props.now.Value
	var safe element.Node
	if r.GetSafe() {
		safe = kit.Banner(style.Warning, kit.T("This profile runs in safe mode, so extensions are not loaded."))
	}
	open := func(e *extensionsv1.Extension) { d.push(e.GetTitle(), e.GetName(), tabOverview) }
	return kit.Body(kit.BodyProps{Plain: true, Actions: append(sourceActions(d),
		kit.Action{Label: kit.T("Validate"), Key: "v", Do: func() {
			d.env.Push(kit.T("Validate"), validatePage(validateProps{desk: d}))
		}},
		kit.Action{Label: kit.T("Find problems"), Key: "p", Do: func() { d.open("doctor", "extensions") }},
		kit.Action{Label: kit.T("Reload"), Key: "r", Run: props.now.again},
	)},
		safe,
		component.Responsive(component.Props{Key: "table", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*extensionsv1.Extension]{
				{Title: kit.T("State"), Width: 15, Text: standing,
					Tone: func(e *extensionsv1.Extension) style.Tone { return severity(e.GetSeverity()) }},
				{Title: kit.T("Extension"), Width: style.Fr(2), Text: (*extensionsv1.Extension).GetTitle},
				{Title: kit.T("Version"), Width: 10, Text: (*extensionsv1.Extension).GetVersion},
				{Title: kit.T("Adds"), Width: style.Fr(3), Quiet: true,
					Text: func(e *extensionsv1.Extension) string { return addsText(e.GetAdds()) }},
			}
			if size.W >= 95 {
				columns = append(columns, kit.Column[*extensionsv1.Extension]{Title: kit.T("Needs attention"), Width: style.Fr(3),
					Text: attention})
			}
			return kit.Table(kit.TableProps[*extensionsv1.Extension]{
				Label: kit.T("Installed extensions"), Items: r.GetExtensions(), Key: (*extensionsv1.Extension).GetName,
				Filter: len(r.GetExtensions()) > 8,
				Empty:  kit.T("No extensions are installed. Pick an extension in the catalog, or install from a source."), Columns: columns,
				OnOpen:  open,
				Actions: func(e *extensionsv1.Extension) []kit.Action { return extensionActions(d, e, false, nil) },
			})
		}),
	)
})

// attention returns the action that an extension needs from the user, if any.
func attention(e *extensionsv1.Extension) string {
	switch {
	case e.GetProblem() != "":
		return e.GetProblem()
	case e.GetFailed() != "":
		return e.GetFailed()
	case len(e.GetMissing()) > 0:
		return kit.T("Set %s.", list(e.GetMissing()))
	case e.GetUpdate() != nil:
		return kit.T("Update: %s", fromTo(e.GetUpdate().GetFrom(), e.GetUpdate().GetTo()))
	}
	return ""
}

// push opens an extension's page above the current one.
func (d desk) push(title, name, tab string) {
	d.env.Push(title, extensionPage(extensionProps{desk: d, name: name, tab: tab, leave: func() { d.env.Back() }}))
}

// sourceActions returns the actions that install an extension from outside the catalog.
func sourceActions(d desk) []kit.Action {
	review := func(source, ref string) {
		d.env.Push(kit.T("Review"), reviewPage(reviewProps{desk: d, load: inspecting(d, source, ref), leave: func() { d.env.Back() }}))
	}
	return []kit.Action{
		{Label: kit.T("Install from a source"), Key: "a", Do: func() {
			d.env.Ask(kit.T("Install from a source"), kit.FormProps{
				Message: &extensionsv1.InspectRequest{}, Only: []string{"source", "ref"}, Yes: kit.T("Review"),
				Labels: map[string]string{"source": kit.T("Source"), "ref": kit.T("Version")},
				Hints: map[string]string{
					"source": kit.T("A catalog name, owner/repo on GitHub, a Git address, or a folder on the server's " +
						"computer. Nothing is installed until you have reviewed its permissions."),
					"ref": kit.T("A branch, a tag or a commit. Leave it empty to get the newest version."),
				},
				OnSubmit: func(_ context.Context, m proto.Message) error {
					r := m.(*extensionsv1.InspectRequest)
					review(r.GetSource(), r.GetRef())
					return nil
				},
			})
		}},
		{Label: kit.T("Install from a folder"), Key: "f", Hidden: !icebath.SameComputer(d.env.Client.Reach().Server), Do: func() {
			d.env.PickFile(kit.FilePick{Title: kit.T("Extension folder"), Folder: true,
				Pick: func(_ context.Context, path string) error {
					review(path, "")
					return nil
				}})
		}},
	}
}

// extensionActions returns the actions for an extension. The table shows the common ones, and the extension's page shows all of
// them. It calls leave after the extension is removed.
func extensionActions(d desk, e *extensionsv1.Extension, all bool, leave func()) []kit.Action {
	name, title := e.GetName(), e.GetTitle()
	turn := func(on bool, done string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := d.api().Turn(ctx, &extensionsv1.TurnRequest{Profile: d.profile, Name: name, On: on, RequestId: uuid.NewString()})
			if err == nil {
				d.tell(done, answer.GetActivation())
			}
			return err
		}
	}
	return []kit.Action{
		{Label: kit.T("Turn on"), Key: "t", Primary: all, Hidden: e.GetOn(), Run: turn(true, kit.T("%s is on", title))},
		{Label: kit.T("Turn off"), Key: "t", Hidden: !e.GetOn(), Run: turn(false, kit.T("%s is off", title))},
		{Label: kit.T("Update"), Key: "u", Primary: e.GetUpdate() != nil, Hidden: !all && e.GetUpdate() == nil,
			Do: func() { reviewUpdate(d, name) }},
		{Label: kit.T("Settings"), Key: "s", Hidden: e.GetSettings() == "", Do: func() { d.open(kit.SettingsView, e.GetSettings()) }},
		{Label: kit.T("Set missing values"), Key: "m", Hidden: len(e.GetMissing()) == 0,
			Do: func() { d.open(kit.SettingsView, "variables") }},
		{Label: kit.T("Restart"), Key: "x", Hidden: !all || e.GetRuntime() == "", Run: func(ctx context.Context) error {
			_, err := d.api().Restart(ctx, &extensionsv1.RestartRequest{Profile: d.profile, Name: name, RequestId: uuid.NewString()})
			if err == nil {
				d.env.Done(kit.T("%s was restarted", title))
			}
			return err
		}},
		{Label: kit.T("Verify files"), Key: "v", Hidden: !all, Run: func(ctx context.Context) error {
			answer, err := d.api().Verify(ctx, &extensionsv1.VerifyRequest{Profile: d.profile, Name: name})
			switch {
			case err != nil:
				return err
			case answer.GetOk():
				d.env.Notify(style.Success, title, kit.T("The files have not changed since the install."))
			default:
				d.env.Notify(style.Warning, title, kit.Or(answer.GetReason(), kit.T("The files have changed since the install.")))
			}
			return nil
		}},
		{Label: kit.T("Home page"), Key: "h", Hidden: !all || e.GetHomepage() == "", Do: func() { d.env.OpenLink(e.GetHomepage()) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Do: func() {
			d.env.Ask(kit.T("Remove %s", title), kit.FormProps{
				Message: &extensionsv1.RemoveRequest{Profile: d.profile, Name: name}, Only: []string{"purge"}, Yes: kit.T("Remove"),
				Tone:   style.Danger,
				Labels: map[string]string{"purge": kit.T("Also delete its data and settings")},
				Hints: map[string]string{"purge": kit.T("The extension's features are removed from this profile right away. Its data and " +
					"settings are kept for a later install unless you turn this on.")},
				OnSubmit: func(ctx context.Context, m proto.Message) error {
					_, err := d.api().Remove(ctx, m.(*extensionsv1.RemoveRequest))
					if err == nil {
						d.env.Done(kit.T("%s was removed", title))
						if leave != nil {
							leave()
						}
					}
					return err
				},
			})
		}},
	}
}

// reviewUpdate opens the review of an installed extension's newest version.
func reviewUpdate(d desk, name string) {
	d.env.Push(kit.T("Review"), reviewPage(reviewProps{desk: d, leave: func() { d.env.Back() },
		load: func(ctx context.Context) (*extensionsv1.Review, error) {
			return d.api().Update(ctx, &extensionsv1.UpdateRequest{Profile: d.profile, Name: name, RequestId: uuid.NewString()})
		}}))
}

type extensionProps struct {
	desk
	name   string
	tab    string // Tab to start on
	leave  func() // Called after the extension is removed
	source func() // Looks up the name as a source to install when no such extension is installed. Optional.
}

// extensionPage is an installed extension's page, which updates when the extension changes.
var extensionPage = component.New(func(c *state.Ctx, props extensionProps) element.Node {
	d := props.desk
	now := useInstalled(c, d)
	names, setNames := state.UseState(c, props.name+".")
	heard := useEvents(c, d, names)
	return kit.Load(now.Query, func(r *extensionsv1.ListResponse) element.Node {
		e := now.find(props.name)
		if e == nil {
			var look []kit.Action
			if props.source != nil {
				look = append(look, kit.Action{Label: kit.T("Review it as a source"), Do: props.source})
			}
			return kit.Empty(kit.T("No extension named \"%s\" is installed.", props.name), look...)
		}
		about := aboutProps{desk: d, extension: e.GetName(), marks: marksOf(r)}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0), Gap: 1})},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.Strong(e.GetTitle()), kit.Badge(standing(e), severity(e.GetSeverity())), kit.Quiet(e.GetVersion())),
			kit.Tabs(props.tab,
				kit.Tab{ID: tabOverview, Label: kit.T("Overview"), Content: overview(overviewProps{desk: d, extension: e,
					leave: props.leave})},
				kit.Tab{ID: tabIdle, Label: kit.T("Idle tasks"), Content: idleTab(about)},
				kit.Tab{ID: tabSignIns, Label: kit.T("Sign-ins"), Content: signInsTab(about)},
				kit.Tab{ID: tabEvents, Label: kit.T("Events"), Content: eventsTab(eventsProps{heard: heard, names: names,
					setNames: setNames})},
			))
	})
})

type overviewProps struct {
	desk
	extension *extensionsv1.Extension
	leave     func()
}

// overview shows an extension's state, features and permissions, with all of its actions.
var overview = component.New(func(c *state.Ctx, props overviewProps) element.Node {
	e := props.extension
	var about, trouble element.Node
	if e.GetDescription() != "" {
		about = component.Text(e.GetDescription())
	}
	switch {
	case e.GetProblem() != "":
		trouble = kit.Banner(style.Danger, e.GetProblem())
	case e.GetFailed() != "":
		trouble = kit.Banner(style.Danger, e.GetFailed())
	case len(e.GetMissing()) > 0:
		trouble = kit.Banner(style.Warning, kit.T("These variables are not set: %s. The extension needs them.", list(e.GetMissing())))
	}
	adds := make([]kit.Fact, len(e.GetAdds()))
	for i, a := range e.GetAdds() {
		names := a.GetNames()
		if a.GetSlash() {
			names = make([]string, len(a.GetNames()))
			for j, name := range a.GetNames() {
				names[j] = "/" + name
			}
		}
		adds[i] = kit.Fact{Label: kit.Humanize(a.GetNoun()), Value: list(names)}
	}
	update := ""
	if u := e.GetUpdate(); u != nil {
		update = fromTo(u.GetFrom(), u.GetTo())
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This extension"), Actions: extensionActions(props.desk, e, true, props.leave)},
		scroll(trouble, about,
			sectionOf(kit.T("Added features"), kit.Facts(adds...)),
			sectionOf(kit.T("Granted permissions"), bullets(e.GetGrants())),
			kit.Section(kit.T("Details"), kit.Facts(
				kit.Fact{Label: kit.T("Update"), Value: update, Tone: style.Warning, Hint: when(e.GetUpdate().GetChecked())},
				kit.Fact{Label: kit.T("Runs as"), Value: runtimeWords(e.GetRuntime())},
				kit.Fact{Label: kit.T("Running"), Value: yes(e.GetRunning())},
				kit.Fact{Label: kit.T("Source"), Value: sourceWords(e.GetSource())},
				kit.Fact{Label: kit.T("Address"), Value: e.GetUrl()},
				kit.Fact{Label: kit.T("Requested version"), Value: e.GetRef()},
				kit.Fact{Label: kit.T("Commit"), Value: e.GetCommit()},
				kit.Fact{Label: kit.T("Installed"), Value: when(e.GetInstalled())},
				kit.Fact{Label: kit.T("Updated"), Value: when(e.GetUpdated())},
				kit.Fact{Label: kit.T("Author"), Value: e.GetAuthor()},
				kit.Fact{Label: kit.T("License"), Value: e.GetLicense()},
				kit.Fact{Label: kit.T("Home page"), Value: e.GetHomepage()},
				kit.Fact{Label: kit.T("Tags"), Value: list(e.GetTags())},
				kit.Fact{Label: kit.T("Works well with"), Value: list(e.GetWorks())},
				kit.Fact{Label: kit.T("Included in packs"), Value: list(e.GetPacks())},
				kit.Fact{Label: kit.T("Agent Plugins format"), Value: yes(e.GetPortable())},
				kit.Fact{Label: kit.T("Name"), Value: e.GetName()},
			))))
})
