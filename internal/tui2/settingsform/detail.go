package settingsform

import (
	"cmp"
	"context"
	"errors"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

type detailProps struct {
	desk
	item
	commands []ui.Command
	back     func() // Gives the keyboard back to the list, nil when there is none.
}

// detail is one setting: what it does, its editor, and everything the server says about it.
var detail = component.New(func(c *state.Ctx, p detailProps) element.Node {
	if p.hit != nil {
		return component.Col(ui.Filling(component.Props{Key: p.key(), Gap: 1, FlexGrow: 5}), ui.Title(p.hit.GetTitle()),
			component.Text(p.hit.GetDescription(), ui.Prose), ui.Quiet("Enter opens it on the page "+p.other+".", ui.Prose))
	}
	x := p.Setting
	n := state.Use(c, p.book.Store)
	d, typed := n.drafts[x.GetKey()]
	_, going := n.saving(x.GetKey())
	leave := func(ev *event.KeyEvent) {
		undo := typed && !going
		if !ev.Matches("esc") || !undo && (!p.wide || p.back == nil) {
			return
		}
		ev.PreventDefault()
		ev.StopPropagation()
		if undo {
			p.book.drop(x.GetKey())
		} else {
			p.back()
		}
	}
	var trouble []element.Node
	add := func(at ui.State, text string) { trouble = append(trouble, ui.Status(at, text)) }
	if x.GetInvalid() {
		add(ui.Failed, "The settings file or the environment holds a value the server cannot use, so the default applies.")
	}
	if missing := x.GetVariable(); missing != "" && x.GetSource() != configv1.Source_SOURCE_ENVIRONMENT {
		add(ui.Attention, "The value names "+missing+", which nothing sets.")
	}
	if typed && !going && d.was != x.GetValue() {
		now := "The setting changed elsewhere while you typed."
		if !x.GetSecret() {
			now = "The setting changed elsewhere while you typed. It is " + shown(x) + " now."
		}
		add(ui.Attention, now+" Saving replaces that.")
	}
	var help element.Node
	if x.GetHelp() != "" {
		help = ui.Quiet(x.GetHelp(), ui.Prose)
	}
	buttons := ui.Buttons(false, p.commands...)
	return component.Col(ui.Filling(component.Props{Key: x.GetKey(), FlexGrow: 5, OnKeyDown: leave}),
		component.ScrollView(component.ScrollViewProps{Label: x.GetTitle(), Style: ui.Fill, TabIndex: -1},
			component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
				component.Col(component.Props{FlexShrink: style.Off}, ui.Title(x.GetTitle()), component.Text(x.GetDescription(), ui.Prose)),
				element.Fragment(trouble...),
				editor(editorProps{desk: p.desk, x: x, n: n}),
				buttons, help, ui.Sheet(p.facts(x)...))))
})

// facts returns what the server says about a setting beside its value.
func (d desk) facts(x *configv1.Setting) []ui.Fact {
	var all []ui.Fact
	add := func(label, value string, notes ...string) {
		if value != "" {
			all = append(all, ui.Fact{Label: label, Value: value, Notes: notes})
		}
	}
	if !x.GetSecret() {
		add("Default", strings.ReplaceAll(x.GetDefaultShown(), "\n", " "))
	}
	if from := x.GetFrom(); from != "" {
		if from == "computer" {
			add("When not set", "Follows this computer")
		} else {
			add("When not set", "Follows "+cmp.Or(d.sections[from].GetTitle(), from))
		}
	}
	add("Takes", x.GetBounds())
	apply := map[configv1.Apply]string{configv1.Apply_APPLY_NEXT_MESSAGE: "From the next message", configv1.Apply_APPLY_NEW_SESSIONS: "In new sessions",
		configv1.Apply_APPLY_RESTART: "After icebath restarts"}[x.GetApply()]
	add("Applies", cmp.Or(apply, "At once"))
	for _, scope := range d.list.GetScopes() {
		if scope.GetScope() == x.GetScope() {
			add("Reaches", scope.GetTitle())
		}
	}
	switch x.GetSource() {
	case configv1.Source_SOURCE_ENVIRONMENT:
		add("Set by", x.GetVariable(), "The variable wins over the settings file.")
	case configv1.Source_SOURCE_MANAGED:
		add("Set by", "Your administrator")
	default:
		add("Variable", strings.Join(x.GetEnv(), ", "))
	}
	if x.GetSlash() != "" {
		add("Command", "/"+x.GetSlash())
	}
	if x.GetSkill() != "" {
		add("Skill", x.GetSkill())
	}
	add("Key", x.GetKey())
	return all
}

type editorProps struct {
	desk
	x *configv1.Setting
	n notes
}

// editor is the control for a setting, by the shape of its value.
var editor = component.New(func(c *state.Ctx, p editorProps) element.Node {
	x := p.x
	var control element.Node
	switch {
	case x.GetCustom():
		control = component.Col(component.Props{}, component.Text(shown(x)), ui.Quiet(cmp.Or(x.GetDomain().GetLabel(), "Another part of icebath")+" manages this setting.", ui.Prose))
	case x.GetLocked() != "":
		control = component.Col(component.Props{}, component.Text(shown(x)), ui.Status(ui.Attention, x.GetLocked()))
	default:
		if control = shapeOf(x)(p); !chosen(x) {
			control = landing(landingProps{p.desk, x.GetKey(), control})
		}
	}
	v := p.n.verdicts[x.GetKey()]
	var said element.Node
	switch _, going := p.n.saving(x.GetKey()); {
	case going:
		said = component.Spinner(component.SpinnerProps{Label: "Saving"})
	case v.bad && !inField(x):
		said = ui.Status(ui.Failed, v.text)
	case v.text != "" && !v.bad:
		said = ui.Status(ui.Good, v.text)
	}
	return component.Col(component.Props{FlexShrink: style.Off, Role: "group", Label: x.GetTitle()}, control, said)
})

type landingProps struct {
	desk
	key     string
	control element.Node
}

// landing gives the keyboard to the editor of the setting the person opened, as soon as the editor is there.
var landing = component.New(func(c *state.Ctx, p landingProps) element.Node {
	target := state.UseRef(c, element.FragmentHandle{})
	aimed := p.aim == p.key
	state.UseLayoutEffect(c, func() state.Cleanup {
		if aimed {
			p.here.Take()
			target.Current.Focus()
			p.settle()
		}
		return nil
	}, state.On(aimed))
	return element.FragmentWithRef(target, p.control)
})

// inField reports whether the editor of a setting has a text field, which shows what the server refuses.
func inField(x *configv1.Setting) bool {
	switch x.GetKind() {
	case configv1.Kind_KIND_TOGGLE:
		return false
	case configv1.Kind_KIND_TABLE:
		return len(x.GetEntry().GetFields()) == 0
	}
	return x.GetSecret() || !chosen(x)
}

// refused returns why the server refused the last save, nil when it did not.
func (p editorProps) refused() error {
	if v := p.n.verdicts[p.x.GetKey()]; v.bad {
		return wrongWith(v.text)
	}
	return nil
}

// shapeOf returns what edits the values of a setting.
func shapeOf(x *configv1.Setting) func(editorProps) *element.Element {
	some := func(edit component.FC[editorProps]) func(editorProps) *element.Element {
		return func(p editorProps) *element.Element { return edit(p) }
	}
	switch {
	case x.GetKind() == configv1.Kind_KIND_TOGGLE:
		return some(toggle)
	case x.GetKind() == configv1.Kind_KIND_TABLE && len(x.GetEntry().GetFields()) > 0:
		return some(table)
	case x.GetKind() == configv1.Kind_KIND_TABLE, x.GetKind() == configv1.Kind_KIND_LIST && len(x.GetEntry().GetFields()) > 0:
		return some(written)
	case x.GetKind() == configv1.Kind_KIND_LIST:
		return some(list)
	case x.GetSecret():
		return some(secret)
	case chosen(x):
		return some(choice)
	}
	return some(typed)
}

// chosen reports whether the server lists values for a setting.
func chosen(x *configv1.Setting) bool {
	return x.GetKind() == configv1.Kind_KIND_CHOICE || x.GetPicks() != "" || len(x.GetOptions()) > 0 || len(x.GetNames()) > 0
}

// wrongWith returns the problem as the error of a field, nil when there is none.
func wrongWith(problem string) error {
	if problem == "" {
		return nil
	}
	return errors.New(problem)
}

// check is what the server says about a value before it is saved.
type check struct{ problem, shown string }

// useCheck is a hook that asks the server about typed text once the person pauses.
func useCheck(c *state.Ctx, x *configv1.Setting, text, tag string, typed bool) check {
	asked := state.UseDebounce(c, text, typing)
	said := link.Load(c, func(ctx context.Context, conn link.Conn) (check, error) {
		if !typed || asked == "" || x.GetSecret() {
			return check{}, nil
		}
		got, err := configv1connect.NewConfigServiceClient(conn).Validate(ctx, &configv1.ValidateRequest{Key: x.GetKey(), Tag: tag,
			Input: &configv1.ValidateRequest_Text{Text: asked}})
		return check{got.GetProblem(), got.GetShown()}, err
	}, x.GetKey(), asked, tag, typed)
	now, _ := said.Value()
	if !typed || asked != text {
		return check{}
	}
	return now
}
