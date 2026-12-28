package network

import (
	"context"
	"slices"
	"strings"

	nemorelayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// nemoPluginsProps are the props of nemoPlugins.
type nemoPluginsProps struct {
	standing *nemorelayv1.Standing
	start    string // Name of the plugin to select first
}

// pluginMarks returns a text that changes whenever the plugins change, so that the plugins file is checked again.
func pluginMarks(s *nemorelayv1.Standing) string {
	var b strings.Builder
	b.WriteString(s.GetPluginsFile())
	if s.GetOn() {
		b.WriteString("\non")
	}
	if s.GetRestartNeeded() {
		b.WriteString("\nrestart")
	}
	for _, p := range s.GetPlugins() {
		b.WriteString("\n" + p.GetName() + " " + p.GetState() + " " + strings.Join(p.GetKeptBy(), ","))
	}
	return b.String()
}

// nemoPlugins shows the result of checking the plugins file. Below that, a table lists the plugins and the settings that disable them.
var nemoPlugins = component.New(func(c *state.Ctx, props nemoPluginsProps) element.Node {
	env := kit.Use(c)
	checked := kit.UseQuery(c, func(ctx context.Context) (*nemorelayv1.PluginsResponse, error) {
		return nemo(env).Plugins(ctx, &nemorelayv1.ProfileRequest{})
	}, pluginMarks(props.standing))
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Edit the plugins file"), Key: "e", Primary: true, Do: func() { env.Push(kit.T("Plugins file"), pluginsFile()) }},
		{Label: kit.T("Disable a plugin"), Key: "a", Do: func() { askKeepOut(env) }},
		{Label: kit.T("Check again"), Key: "v", Do: checked.Reload},
	}}, kit.Load(checked, func(r *nemorelayv1.PluginsResponse) element.Node {
		plugins := r.GetPlugins()
		if r.GetFailure() != "" {
			// Without an answer from the runtime, show the plugins from the latest status.
			plugins = props.standing.GetPlugins()
		}
		return column(findings(r), lead(pluginTable(pluginTableProps{plugins: plugins, warning: props.standing.GetWarning(), start: props.start})))
	}))
})

// findings shows the result of checking the plugins file, including every problem that was found.
func findings(r *nemorelayv1.PluginsResponse) element.Node {
	tone := style.Success
	switch {
	case r.GetFailure() != "":
		tone = style.Danger
	case slices.ContainsFunc(r.GetDiagnostics(), func(d *nemorelayv1.Diagnostic) bool { return d.GetLevel() == "error" }):
		tone = style.Danger
	case len(r.GetDiagnostics()) > 0:
		tone = style.Warning
	case !r.GetManaged():
		tone = style.Neutral
	}
	lines := []element.Node{kit.Banner(tone, kit.Or(r.GetMessage(), r.GetFailure()))}
	for _, d := range r.GetDiagnostics() {
		tone, said := style.Warning, d.GetMessage()
		if d.GetLevel() == "error" {
			tone = style.Danger
		}
		if where := strings.Trim(d.GetComponent()+"."+d.GetField(), "."); where != "" {
			said = where + ": " + said
		}
		lines = append(lines, kit.Toned(said, tone))
	}
	return stack(lines...)
}

// pluginTableProps are the props of pluginTable.
type pluginTableProps struct {
	plugins []*nemorelayv1.Plugin
	warning string // The server's warning about running plugins
	start   string
}

// pluginTable shows the plugins, with actions to disable or enable each plugin in this profile.
var pluginTable = component.New(func(c *state.Ctx, props pluginTableProps) element.Node {
	env := kit.Use(c)
	return kit.Table(kit.TableProps[*nemorelayv1.Plugin]{
		Label: kit.T("Plugins"), Items: props.plugins, Key: (*nemorelayv1.Plugin).GetName, Filter: len(props.plugins) > 8,
		Selected: useRow(c, props.plugins, (*nemorelayv1.Plugin).GetName, props.start),
		Empty:    kit.T("There are no plugins yet. Add the plugins you want to run to the plugins file."),
		Columns: []kit.Column[*nemorelayv1.Plugin]{
			{Title: kit.T("Plugin"), Width: style.Fr(2), Text: func(p *nemorelayv1.Plugin) string { return kit.Or(p.GetTitle(), p.GetName()) }},
			{Title: kit.T("State"), Width: style.Fr(3), Text: (*nemorelayv1.Plugin).GetSaid, Tone: pluginTone},
			{Title: kit.T("Disabled by"), Width: style.Fr(2), Quiet: true, Text: func(p *nemorelayv1.Plugin) string {
				return kit.Or(strings.Join(p.GetKeptBy(), ", "), "-")
			}},
		},
		OnOpen: func(p *nemorelayv1.Plugin) { env.Show(kit.Or(p.GetTitle(), p.GetName()), pluginDetail(p)) },
		Actions: func(p *nemorelayv1.Plugin) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Disable"), Key: "k", Hidden: p.GetKeptOff(), Run: func(ctx context.Context) error {
					return keepOut(ctx, env, p.GetName())
				}},
				{Label: kit.T("Enable"), Key: "k", Hidden: !p.GetKeptOff(), Tone: style.Warning,
					Confirm: kit.T("%s Enable %s?", props.warning, p.GetName()),
					Run:     func(ctx context.Context) error { return letRun(ctx, env, p) }},
			}
		},
	})
})

// pluginTone returns the tone for a plugin's state.
func pluginTone(p *nemorelayv1.Plugin) style.Tone {
	switch p.GetState() {
	case "loaded":
		return style.Success
	case "refused", "failed":
		return style.Danger
	}
	return style.Neutral
}

// pluginDetail shows a plugin's details, including its failure and the settings that disable it.
func pluginDetail(p *nemorelayv1.Plugin) element.Node {
	sort := kit.T("Component")
	if p.GetDynamic() {
		sort = kit.T("Dynamic plugin")
	}
	loaded := kit.T("No")
	if p.GetOn() {
		loaded = kit.T("Yes")
	}
	kept := ""
	if p.GetKeptOff() {
		kept = kit.T("The list of disabled plugins includes %s. Enable the plugin to run it again.", strings.Join(p.GetKeptBy(), ", "))
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Name"), Value: p.GetName()},
		kit.Fact{Label: kit.T("Kind"), Value: p.GetKind()},
		kit.Fact{Label: kit.T("Type"), Value: sort},
		kit.Fact{Label: kit.T("State"), Value: p.GetSaid(), Tone: pluginTone(p)},
		kit.Fact{Label: kit.T("Loaded"), Value: loaded},
		kit.Fact{Label: kit.T("Disabled"), Value: kept, Tone: style.Warning},
		kit.Fact{Label: kit.T("Failure"), Value: p.GetFailure(), Tone: style.Danger},
	)
}

// askKeepOut asks for the name of a plugin to disable. The plugin does not have to have run before.
func askKeepOut(env *kit.Env) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Disable a plugin"), Label: kit.T("Plugin"), Yes: kit.T("Disable"),
		Hint:   kit.T("Enter a component kind or a dynamic plugin ID. The plugin does not run in this profile, even if the plugins file includes it."),
		Submit: func(ctx context.Context, name string) error { return keepOut(ctx, env, strings.TrimSpace(name)) },
	})
}

// keepOut disables a plugin in the profile. If the runtime is running, it restarts without the plugin.
func keepOut(ctx context.Context, env *kit.Env, name string) error {
	note, err := changeList(ctx, env, nemoOff, func(now []string) []string {
		if name == "" || slices.Contains(now, name) {
			return now
		}
		return append(now, name)
	})
	if err == nil {
		env.Notify(style.Success, name, kit.Or(note, kit.T("The plugin is disabled.")))
	}
	return err
}

// letRun removes the entries that disable a plugin from the setting. If the runtime is running, it restarts with the plugin.
func letRun(ctx context.Context, env *kit.Env, p *nemorelayv1.Plugin) error {
	note, err := changeList(ctx, env, nemoOff, func(now []string) []string {
		return slices.DeleteFunc(now, func(name string) bool { return slices.Contains(p.GetKeptBy(), name) })
	})
	if err == nil {
		env.Notify(style.Success, p.GetName(), kit.Or(note, kit.T("The plugin can run again.")))
	}
	return err
}

// pluginsFile is the page for editing the plugins file.
var pluginsFile = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	// The file is read only once, so that the user's edits survive any change to the runtime.
	read := kit.UseQuery(c, func(ctx context.Context) (*nemorelayv1.PluginsResponse, error) {
		return nemo(env).Plugins(ctx, &nemorelayv1.ProfileRequest{})
	})
	return kit.Load(read, func(r *nemorelayv1.PluginsResponse) element.Node { return pluginsEditor(r) })
})

// pluginsEditor edits the plugins file's text. The server checks and saves it.
var pluginsEditor = component.New(func(c *state.Ctx, file *nemorelayv1.PluginsResponse) element.Node {
	env := kit.Use(c)
	text, setText := state.UseState(c, file.GetText())
	saved, setSaved := state.UseState(c, file.GetText())
	result, setResult := state.UseState(c, file)
	busy, setBusy := state.UseState(c, "")
	relay, _ := useNemo(c)
	send := func(doing string, check bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			setBusy(doing)
			defer setBusy("")
			answer, err := nemo(env).Save(ctx, &nemorelayv1.SaveRequest{Text: text, Check: check})
			if err != nil {
				return err
			}
			setResult(answer)
			if answer.GetSaved() {
				setSaved(text)
				env.Done(kit.T("The plugins file is saved"))
			}
			return nil
		}
	}
	about := kit.T("The plugins file is %s on the server's computer. It uses the TOML format.", file.GetFile())
	if !file.GetExists() {
		about = kit.T("There is no plugins file yet. Saving creates %s on the server's computer. It uses the TOML format.", file.GetFile())
	}
	// The runtime checks the file, so the file cannot be saved while NeMo Relay is off. This action turns it on.
	turnOn := nemoSwitch(env, relay.Value.GetStanding())
	turnOn.Label, turnOn.Key, turnOn.Primary = kit.T("Turn NeMo Relay on"), "", false
	turnOn.Hidden = !relay.Loaded || relay.Value.GetStanding().GetOn()
	var progress element.Node
	switch {
	case busy != "":
		progress = component.Spinner(component.SpinnerProps{Label: busy})
	case text != saved:
		progress = kit.Toned(kit.T("You have unsaved changes."), style.Warning)
	}
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: busy != "", Run: send(kit.T("Saving"), false)},
		{Label: kit.T("Check only"), Key: "ctrl+t", Global: true, Disabled: busy != "", Run: send(kit.T("Checking"), true)},
		turnOn,
	}},
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Plugins file"), AutoFocus: true, Style: kit.Fill}, Value: state.Bind(text, setText),
			}},
			Lines: component.Lines{LineNumbers: true}, ExternalEditor: true,
			OnEditorError: func(err error) { env.Fail(kit.T("Open the editor"), err) },
		}),
		progress,
		findings(result),
	)
})
