package messaging

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type setUpProps struct {
	entry
	sections []string // The settings sections of every chat app.
	drafts   *state.Store[map[string]string]
	turn     link.Doing[turning, struct{}]
}

// setUp takes a chat app from nothing to connected: what the server says it lacks, the values it needs, and turning it on.
var setUp = component.New(func(c *state.Ctx, p setUpProps) element.Node {
	nav, here := state.Use(c, shell.Current), state.Use(c, ui.Here)
	app, title, l := p.app, p.app.GetTitle(), state.Use(c, link.Current)
	all := useSettings(c)
	state.UseEffect(c, func() state.Cleanup { all.Reload(); return nil }, state.On(p.setup.GetReady(), p.setup.GetMissing()))

	var commands []ui.Command
	if p.setup.GetMaterial() {
		commands = append(commands, ui.Can("How to make its bot", "b", func() { enter(here, "bot", app.GetName(), "The bot in "+title) }))
	}
	commands = append(commands, ui.Can("All its settings", "s", func() { nav.Setting(app.GetSection()) }))
	if can(app, gatewayv1.AppAction_APP_ACTION_TURN_ON) {
		on := ui.Do("Turn on "+title, "o", p.turn, turning{app.GetName(), title, app.GetSection(), true})
		on.Disabled = !p.setup.GetReady() && !p.setup.GetLinks()
		commands = append(commands, on)
	}
	ui.UseCommands(c, commands...)

	parts := []element.Node{component.Row(component.Props{ColumnGap: 2, FlexWrap: style.On}, ui.Status(markOf(app), app.GetStanding()), ui.Buttons(false, commands...))}
	if p.setup.GetMissing() != "" {
		parts = append(parts, ui.Status(ui.Attention, p.setup.GetMissing()))
	}
	if app.GetNote() != "" {
		parts = append(parts, ui.Status(ui.Attention, clean(app.GetNote())))
	}
	if app.GetProblem() != "" {
		parts = append(parts, ui.Status(ui.Failed, clean(app.GetProblem())))
	}
	form := ui.Show(all, func(all []*configv1.Setting) element.Node {
		mine := own(all, app.GetSection(), p.sections)
		if len(mine) == 0 {
			return ui.Quiet(title+" needs no value of its own.", ui.Prose)
		}
		return values(valuesProps{settings: mine, need: lacking(p.setup), drafts: p.drafts, saved: func(said string) {
			l.Tell(link.Notice{ID: "setup", Tone: link.Good, Title: title + ": " + said})
		}})
	})
	// How the app stands stays in view while the person is at a field further down.
	return component.Col(ui.Filling(component.Props{Gap: 1}), component.Col(component.Props{FlexShrink: off}, parts...),
		component.ScrollView(component.ScrollViewProps{Label: "Set up " + title, Style: ui.Fill, TabIndex: -1}, column(form)))
})

type vendorProps struct{ app, title string }

// asked are the options of a chat app's material as the person chose them, by key.
type asked struct{ options map[string]string }

// vendor shows what makes the bot of a chat app at its vendor: the steps in order, the files to paste there and the bot's commands.
var vendor = component.New(func(c *state.Ctx, p vendorProps) element.Node {
	here, copied := state.Use(c, ui.Here), useCopy(c)
	l := state.Use(c, link.Current)
	chosen, choose := state.UseState(c, asked{})
	changing, change := state.UseState(c, false)
	top := state.UseRef(c, element.FragmentHandle{})
	// Material can depend on settings a step fills in, so it is read again each time the page shows.
	material := link.Load(c, func(ctx context.Context, conn link.Conn) (*setupv1.MaterialResponse, error) {
		return setupv1connect.NewChatAppsServiceClient(conn).Material(ctx, &setupv1.MaterialRequest{App: p.app, Options: chosen.options})
	}, p.app, written(chosen.options))
	use := link.Do(c, link.Act[*asked]{Name: "Use these values", Inline: true, Done: func(a *asked, _ link.Outcome) { choose(*a); change(false) },
		Call: func(ctx context.Context, conn link.Conn, a *asked) (link.Outcome, error) {
			_, err := setupv1connect.NewChatAppsServiceClient(conn).Material(ctx, &setupv1.MaterialRequest{App: p.app, Options: a.options})
			return link.Outcome{}, err
		}})
	save := link.Do(c, link.Act[string]{Name: "Save the files", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ string) (link.Outcome, error) {
		done, err := setupv1connect.NewChatAppsServiceClient(conn).Material(ctx, &setupv1.MaterialRequest{App: p.app, Options: chosen.options, Save: true})
		var paths []string
		for _, f := range done.GetFiles() {
			paths = append(paths, f.GetPath())
		}
		return link.Outcome{Said: "The files are on the server's computer.", Detail: strings.Join(paths, "\n")}, err
	}})
	now, _ := material.Value()
	commands := []ui.Command{ui.Can("Fill in what it gave you", "u", func() { enter(here, "setup", p.app, "Set up "+p.title) })}
	for _, step := range now.GetSteps() {
		if where := addressIn(step); where != "" {
			commands = append(commands, ui.Can("Open the vendor's page", "l", func() { l.Follow(where) }))
			break
		}
	}
	if len(now.GetOptions()) > 0 {
		commands = append(commands, ui.Can("Change what goes into it", "e", func() { use.Clear(); change(true) }))
	}
	if len(now.GetFiles()) > 0 {
		commands = append(commands, ui.Do("Save the files on the server", "w", save, p.app))
	}
	for i, f := range now.GetFiles() {
		if f.GetText() != "" {
			commands = append(commands, ui.Can("Copy "+f.GetName(), map[bool]string{true: "y"}[i == 0], func() { copied(f.GetName(), f.GetText()) }))
		}
	}
	ui.UseCommands(c, commands...)
	ui.UseArrival(c, func() ui.Target { return top.Current })

	var dialog element.Node
	if changing {
		dialog = box("What goes into the bot", func() { change(false) }, optionsForm(optionsProps{options: now.GetOptions(), use: use, shut: func() { change(false) }}))
	}
	return element.Fragment(component.Col(component.Props{FlexShrink: off}, element.FragmentWithRef(top, ui.Buttons(false, commands...))), ui.Outcome(save),
		ui.Show(material, func(m *setupv1.MaterialResponse) element.Node {
			var steps []element.Node
			for i, step := range m.GetSteps() {
				steps = append(steps, component.Row(component.Props{Gap: 1}, ui.Quiet(strconv.Itoa(i+1)+"."), component.Text(step, ui.Prose)))
			}
			parts := []element.Node{section("Steps", steps...)}
			for _, f := range m.GetFiles() {
				var body element.Node = ui.Quiet("It is no text. Save it on the server, and upload it from there.", ui.Prose)
				if f.GetText() != "" {
					body = component.CodeBlock(component.CodeBlockProps{Code: f.GetText(), Language: f.GetName()})
				}
				parts = append(parts, section(f.GetName(), component.Text(f.GetAbout(), ui.Prose), body))
			}
			if len(m.GetCommands()) > 0 {
				all := make([]ui.Fact, len(m.GetCommands()))
				for i, k := range m.GetCommands() {
					all[i] = ui.Fact{Label: strings.TrimSpace("/" + k.GetName() + " " + k.GetUsage()), Value: k.GetDescription()}
				}
				parts = append(parts, section("Its commands", ui.Sheet(all...)))
			}
			if len(m.GetLeftOut()) > 0 {
				all := make([]ui.Fact, len(m.GetLeftOut()))
				for i, k := range m.GetLeftOut() {
					all[i] = ui.Fact{Label: "/" + k.GetName(), Value: k.GetReason()}
				}
				parts = append(parts, section("Commands it does not have", ui.Sheet(all...)))
			}
			return scrolled("How to make the bot", parts...)
		}), dialog)
})

// written tells two sets of options apart.
func written(options map[string]string) string {
	var all []string
	for key, value := range options {
		all = append(all, key+"="+value)
	}
	slices.Sort(all)
	return strings.Join(all, "\n")
}

type optionsProps struct {
	options []*setupv1.MaterialOption
	use     link.Doing[*asked, struct{}]
	shut    func()
}

var optionsForm = component.New(func(c *state.Ctx, p optionsProps) element.Node {
	first := map[string]string{}
	for _, o := range p.options {
		first[o.GetKey()] = o.GetValue()
	}
	return component.Form(component.FormProps[map[string]string]{Field: component.Field[map[string]string]{Value: state.Default(first)},
		Action: func(ctx context.Context, all map[string]string) error { return p.use.Submit(ctx, &asked{all}) },
		Render: func(all state.Binding[map[string]string]) element.Node {
			fields := make([]element.Node, len(p.options))
			for i, o := range p.options {
				value := state.Bind(all.Get()[o.GetKey()], func(next string) {
					all.Update(func(m map[string]string) map[string]string { return put(m, o.GetKey(), next, true) })
				})
				if len(o.GetChoices()) > 0 {
					choices := make([]component.Choice[string], len(o.GetChoices()))
					for j, k := range o.GetChoices() {
						choices[j] = component.Choice[string]{Item: component.Item{Label: k.GetTitle(), Description: k.GetAbout()}, Value: k.GetValue()}
					}
					fields[i] = ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: choices}, Field: component.Field[string]{Props: component.Props{Label: o.GetTitle()}, Hint: o.GetAbout(), Value: value}})
					continue
				}
				input := field(o.GetTitle(), o.GetAbout(), value)
				input.Placeholder, input.MaxLength = o.GetDefaultValue(), int(o.GetMost())
				input.Validate = func(text string) error {
					if n := utf8.RuneCountInString(text); n > 0 && n < int(o.GetLeast()) {
						return errors.New("It needs at least " + strconv.Itoa(int(o.GetLeast())) + " characters.")
					}
					return nil
				}
				if i == 0 {
					fields[i] = arriving(input)
				} else {
					fields[i] = component.Input(input)
				}
			}
			return component.ScrollView(component.ScrollViewProps{Label: "What goes into the bot", TabIndex: -1}, column(append(fields, went(p.use), sends(sendsProps{yes: "Use these", busy: p.use.Pending(), shut: p.shut}))...))
		}})
})
