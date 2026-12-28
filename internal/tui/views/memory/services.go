package memory

import (
	"context"
	"strings"

	"github.com/google/uuid"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// servicesTab shows the installed memory services and the services that can be added.
var servicesTab = component.New(func(c *state.Ctx, props memoryProps) element.Node {
	env := kit.Use(c)
	r := props.state
	standing := kit.Banner(style.Neutral, kit.T("The agent only uses its own notes. A memory service can remember more alongside them."))
	if r.GetService() != "" {
		standing = kit.Banner(style.Primary, kit.T("The agent uses %s alongside its own notes.", serviceTitle(r, r.GetService())))
	}
	var offers element.Node
	if len(r.GetOffers()) > 0 {
		offers = kit.Section(kit.T("More services"), kit.Table(kit.TableProps[*memoryv1.Offer]{
			Label: kit.T("More services"), Items: r.GetOffers(), Key: (*memoryv1.Offer).GetName, Rows: 5, NoSort: true,
			Columns: []kit.Column[*memoryv1.Offer]{
				{Title: kit.T("Service"), Width: style.Fr(1), Text: func(o *memoryv1.Offer) string { return kit.Or(o.GetTitle(), o.GetName()) }},
				{Title: kit.T("State"), Width: 16, Text: func(o *memoryv1.Offer) string {
					if o.GetOff() {
						return kit.T("Turned off")
					}
					return kit.T("Not installed")
				}},
				{Title: kit.T("Command"), Width: style.Fr(2), Quiet: true, Text: (*memoryv1.Offer).GetInstall},
			},
			OnOpen:  func(o *memoryv1.Offer) { env.Run(offerAction(env, o, props.reload)) },
			Actions: func(o *memoryv1.Offer) []kit.Action { return []kit.Action{offerAction(env, o, props.reload)} },
		}))
	}
	selected := ""
	if props.at.tab == tabServices {
		selected = props.at.ref
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Memory services"), Actions: []kit.Action{
		{Label: kit.T("Use only the notes"), Key: "o", Hidden: r.GetService() == "",
			Confirm: kit.T("Stop using %s? The agent keeps its own notes. Data stored in the service stays there, and its settings are kept.",
				serviceTitle(r, r.GetService())),
			Run: func(ctx context.Context) error {
				answer, err := notes(env).Setup(ctx, &memoryv1.SetupRequest{RequestId: uuid.NewString()})
				if err == nil {
					told(env, kit.T("Memory service"), answer.GetMessage())
					props.reload()
				}
				return err
			}},
	}},
		standing,
		fitting(func(wide bool) element.Node {
			return kit.Table(kit.TableProps[*memoryv1.Service]{
				Label: kit.T("Memory services"), Items: r.GetServices(), Key: (*memoryv1.Service).GetName, Selected: state.Default(selected),
				Empty: kit.T("No memory service is installed."),
				Columns: columns(wide, []kit.Column[*memoryv1.Service]{
					{Title: kit.T("Service"), Width: 16, Text: (*memoryv1.Service).GetTitle},
					{Title: kit.T("State"), Width: 14, Text: func(s *memoryv1.Service) string { said, _ := standingOf(s); return said },
						Tone: func(s *memoryv1.Service) style.Tone { _, tone := standingOf(s); return tone }},
					{Title: kit.T("About"), Width: style.Fr(2), Text: (*memoryv1.Service).GetAbout},
					{Title: kit.T("Setup"), Width: 22, Quiet: true, Text: (*memoryv1.Service).GetHint},
				}, kit.T("Setup")),
				OnOpen: func(s *memoryv1.Service) {
					env.Push(s.GetTitle(), servicePage(serviceProps{name: s.GetName(), changed: props.reload}))
				},
				Actions: func(s *memoryv1.Service) []kit.Action { return serviceActions(env, s, props.reload) },
			})
		}),
		offers,
	)
})

// serviceTitle returns a memory service's title.
func serviceTitle(r *memoryv1.StateResponse, name string) string {
	for _, s := range r.GetServices() {
		if s.GetName() == name {
			return s.GetTitle()
		}
	}
	return name
}

// standingOf returns a memory service's state and its color.
func standingOf(s *memoryv1.Service) (string, style.Tone) {
	switch {
	case s.GetActive() && s.GetLacks() != "":
		return kit.T("Not ready"), style.Danger
	case s.GetActive():
		return kit.T("In use"), style.Success
	case s.GetLacks() != "" || !s.GetInstalled():
		return kit.T("Needs setup"), style.Neutral
	}
	return kit.T("Ready"), style.Neutral
}

// offerAction returns the action that installs a memory service, or turns it on if it is installed but off.
func offerAction(env *kit.Env, o *memoryv1.Offer, done func()) kit.Action {
	title := kit.Or(o.GetTitle(), o.GetName())
	label, question := kit.T("Install"), kit.T("Install %s? It is an extension that runs with the same permissions as icebath.", title)
	if o.GetOff() {
		label, question = kit.T("Turn on"), kit.T("Turn on %s? It is an extension that runs with the same permissions as icebath.", title)
	}
	return kit.Action{Label: label, Key: "i", Hidden: o.GetInstall() == "", Confirm: question, Run: func(ctx context.Context) error {
		answer, err := env.Command(ctx, o.GetInstall())
		if err != nil {
			return err
		}
		if said := strings.TrimSpace(answer.GetOutput()); said != "" {
			env.Show(title, component.Markdown(component.MarkdownProps{Content: said}))
		}
		done()
		return nil
	}}
}

// serviceActions returns a memory service's actions.
func serviceActions(env *kit.Env, s *memoryv1.Service, done func()) []kit.Action {
	label := kit.T("Set up and use")
	if s.GetActive() {
		label = kit.T("Change settings")
	}
	return []kit.Action{
		{Label: label, Key: "u", Primary: !s.GetActive(), Do: func() { setUp(env, s, done) }},
		{Label: kit.T("Open website"), Key: "w", Hidden: s.GetSite() == "", Do: func() { env.OpenLink(s.GetSite()) }},
	}
}

// serviceProps are the props of servicePage.
type serviceProps struct {
	name    string
	changed func() // Called after a change
}

// servicePage shows a memory service's description, missing requirements and settings.
var servicePage = component.New(func(c *state.Ctx, props serviceProps) element.Node {
	env := kit.Use(c)
	held := kit.UseQuery(c, func(ctx context.Context) (*memoryv1.StateResponse, error) {
		return notes(env).State(ctx, &memoryv1.StateRequest{})
	}, props.name)
	done := func() {
		held.Reload()
		props.changed()
	}
	return kit.Load(held, func(r *memoryv1.StateResponse) element.Node {
		var s *memoryv1.Service
		for _, one := range r.GetServices() {
			if one.GetName() == props.name {
				s = one
			}
		}
		if s == nil {
			return kit.Empty(kit.T("This memory service is not installed anymore."))
		}
		said, tone := standingOf(s)
		program := ""
		if s.GetProgram() != "" {
			program = kit.T("%s, installed", s.GetProgram())
			if !s.GetInstalled() {
				program = kit.T("%s, installed during setup", s.GetProgram())
			}
		}
		fields := make([]kit.Fact, 0, len(s.GetFields()))
		for _, f := range s.GetFields() {
			value := kit.Or(f.GetValue(), kit.T("Not set"))
			if f.GetSecret() && f.GetSet() {
				value = kit.T("Saved but not shown")
			}
			fields = append(fields, kit.Fact{Label: f.GetTitle(), Value: value, Hint: f.GetAbout()})
		}
		var settings element.Node
		if len(fields) > 0 {
			settings = kit.Section(kit.T("Settings"), kit.Facts(fields...))
		}
		return kit.Body(kit.BodyProps{About: s.GetAbout(), Group: s.GetTitle(), Actions: serviceActions(env, s, done), Scroll: true},
			kit.Facts(
				kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
				kit.Fact{Label: kit.T("Still needs"), Value: s.GetLacks(), Tone: style.Warning},
				kit.Fact{Label: kit.T("Setup"), Value: s.GetHint()},
				kit.Fact{Label: kit.T("Program"), Value: program},
				kit.Fact{Label: kit.T("Agent tools"), Value: strings.Join(s.GetTools(), ", ")},
				kit.Fact{Label: kit.T("Website"), Value: s.GetSite()},
			),
			settings,
		)
	})
})

// setUp asks for a memory service's settings and switches the agent to the service.
func setUp(env *kit.Env, s *memoryv1.Service, done func()) {
	env.Dialog(kit.Dialog{Title: kit.T("Set up %s", s.GetTitle()), Width: 84, Body: func(shut func()) element.Node {
		return setupForm(setupProps{service: s, shut: shut, done: done})
	}})
}

// setupProps are the props of setupForm.
type setupProps struct {
	service *memoryv1.Service
	shut    func()
	done    func()
}

// setupForm shows a field for each memory service setting.
var setupForm = component.New(func(c *state.Ctx, props setupProps) element.Node {
	env, s := kit.Use(c), props.service
	typed := state.UseBinding(c, state.Default(map[string]string{}))
	cleared := state.UseBinding(c, state.Default(map[string]bool{}))
	sent := useSending(c)
	send := func() {
		values := settingsToSend(s.GetFields(), typed.Get(), cleared.Get())
		request := &memoryv1.SetupRequest{Service: s.GetName(), Values: values, RequestId: uuid.NewString()}
		if s.GetProgram() == "" || s.GetInstalled() {
			sent.run(func(ctx context.Context) error {
				r, err := notes(env).Setup(ctx, request)
				if err != nil {
					return err
				}
				props.shut()
				props.done()
				tone := style.Success
				if len(r.GetMissing()) > 0 {
					tone = style.Warning
				}
				env.Notify(tone, s.GetTitle(), r.GetMessage())
				return nil
			})
			return
		}
		// An install takes minutes, so it shows its progress in a separate log.
		props.shut()
		env.Task(kit.Task{Title: kit.T("Set up %s", s.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Installing %s", s.GetProgram()), 0, 0)
			r, err := notes(env).Setup(ctx, request)
			if err != nil {
				return err
			}
			if r.GetInstalled() != "" {
				log.Say(style.Success, kit.T("%s is installed.", r.GetInstalled()))
			}
			for _, title := range r.GetMissing() {
				log.Say(style.Warning, kit.T("%s is still missing.", title))
			}
			log.Line(r.GetMessage())
			return nil
		}, Done: func(error) { props.done() }})
	}

	fields := make([]element.Node, 0, len(s.GetFields()))
	for i, f := range s.GetFields() {
		fields = append(fields, settingField(f, typed, cleared, i == 0, send))
	}
	var program element.Node
	if s.GetProgram() != "" && !s.GetInstalled() {
		program = kit.Toned(kit.T("This installs the program %s on the server's computer, which can take a few minutes.", s.GetProgram()),
			style.Warning)
	}
	var form element.Node
	if len(fields) > 0 {
		form = component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: 16, MinHeight: 3}}},
			component.Col(component.Props{Gap: 1}, fields...))
	}
	return component.Col(component.Props{Gap: 1},
		kit.Quiet(kit.T("The agent saves what it learns to this service and asks it for relevant memories. New sessions use it.")),
		program,
		form,
		sent.footer(
			kit.Action{Label: kit.T("Cancel"), Do: props.shut},
			kit.Action{Label: kit.T("Save and use"), Primary: true, Do: send},
		),
	)
})

// settingField returns the control for a memory service setting.
func settingField(f *memoryv1.Field, typed state.Binding[map[string]string], cleared state.Binding[map[string]bool], first bool,
	send func(),
) element.Node {
	key := f.GetKey()
	value, changed := typed.Get()[key]
	if !changed {
		value = f.GetValue()
	}
	set := func(next string) {
		typed.Update(func(all map[string]string) map[string]string { return with(all, key, next) })
	}
	props := component.Props{Key: key, Label: f.GetTitle(), AutoFocus: first}
	if !f.GetSecret() && (f.GetValue() == "true" || f.GetValue() == "false") {
		return component.Switch(component.ToggleProps{Field: component.Field[bool]{Props: props, Hint: f.GetAbout(),
			Value: state.Bind(value == "true", func(on bool) {
				if on {
					set("true")
				} else {
					set("false")
				}
			})}})
	}
	input := component.InputProps{TextField: component.TextField{
		Field:    component.Field[string]{Props: props, Hint: f.GetAbout(), Value: state.Bind(value, set)},
		OnSubmit: func(string) { send() },
	}}
	if !f.GetSecret() {
		return component.Input(input)
	}
	input.Mask = '•'
	if !f.GetSet() {
		return component.Input(input)
	}
	input.Placeholder = kit.T("Saved. Type to replace it.")
	return component.Col(component.Props{Key: key},
		component.Input(input),
		component.Checkbox(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: kit.T("Remove the saved value")},
			Value: state.Bind(cleared.Get()[key], func(on bool) {
				cleared.Update(func(all map[string]bool) map[string]bool { return with(all, key, on) })
			}),
		}}),
	)
}

// with returns a copy of a map with an entry added or replaced.
func with[V any](all map[string]V, key string, value V) map[string]V {
	next := make(map[string]V, len(all)+1)
	for k, v := range all {
		next[k] = v
	}
	next[key] = value
	return next
}

// settingsToSend returns the settings that the user has changed. A saved secret is only sent if the user typed a new value or chose to
// remove it.
func settingsToSend(fields []*memoryv1.Field, typed map[string]string, cleared map[string]bool) map[string]string {
	values := map[string]string{}
	for _, f := range fields {
		value, changed := typed[f.GetKey()]
		switch {
		case f.GetSecret() && value != "":
			values[f.GetKey()] = value
		case f.GetSecret() && f.GetSet() && cleared[f.GetKey()]:
			values[f.GetKey()] = ""
		case !f.GetSecret() && changed && value != f.GetValue():
			values[f.GetKey()] = value
		}
	}
	return values
}
