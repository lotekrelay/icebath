package settings

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// row is a line in a list of settings: a setting, or a link to another section.
type row struct {
	key     string
	heading string
	setting *configv1.Setting
	branch  *branch
}

type rowsProps struct {
	desk
	all      *catalog
	label    string
	rows     []row
	empty    string
	note     string // Text below the rows, for example that some are hidden
	selected state.Binding[string]
	ref      state.Ref[component.ListHandle]
	open     func(*branch) // Goes to a section
	reload   func()
	focus    bool // Takes the focus when it mounts
}

// settingRows shows settings with their values, the selected setting's details, and its actions.
var settingRows = component.New(func(c *state.Ctx, props rowsProps) element.Node {
	at := row{}
	for i, r := range props.rows {
		if r.key == props.selected.Get() || i == 0 {
			at = r
		}
	}
	actions := props.actions(at)
	kit.UseActions(c, props.label, actions...)
	if len(props.rows) == 0 {
		return component.Col(column, kit.Empty(kit.Or(props.empty, kit.T("There are no settings here."))), kit.Quiet(props.note))
	}
	activate := func(e component.Entry[row]) {
		if e.Item.branch != nil {
			props.open(e.Item.branch)
			return
		}
		props.openSetting(props.all, e.Item.setting, props.reload)
	}
	return component.Responsive(column, func(size style.Size) element.Node {
		name := min(max(size.W*2/5, 16), 34)
		return component.Col(column,
			component.List(component.ListProps[row]{
				Collection: component.Collection[row]{
					Props: component.Props{Label: props.label, AutoFocus: props.focus, Style: kit.Fill},
					Ref:   props.ref, Items: props.rows, ItemKey: func(r row) string { return r.key },
					ItemText: func(r row) string { return r.key }, Selected: props.selected, ScrollMargin: 1, OnActivate: activate,
				},
				Group:  func(r row) string { return r.heading },
				Render: func(e component.Entry[row]) element.Node { return line(e.Item, name, size.W) },
			}),
			kit.Quiet(props.note),
			about(at, size),
			kit.Buttons(shownActions(actions, size.H)...),
		)
	})
})

// shownActions returns the actions that get a button. A low window shows buttons for only the first few, and the others are available
// by key.
func shownActions(actions []kit.Action, high int) []kit.Action {
	var shown []kit.Action
	most := 6
	if high < 16 {
		most = 3
	}
	for _, a := range actions {
		if !a.Hidden && !a.Disabled && len(shown) < most {
			shown = append(shown, a)
		}
	}
	return shown
}

// line draws a row: the title in as many cells as name says, the value, and a mark for the value's source.
func line(r row, name, wide int) element.Node {
	cell := func(said string, cells int) element.Node {
		return component.Text(text.Truncate(said, cells, "..."), style.Style{Width: style.Cells(cells), FlexShrink: style.Off, TextWrap: style.WrapNone})
	}
	if r.branch != nil {
		return component.Row(component.Props{Gap: 1}, cell("> "+r.branch.title, name), kit.Quiet(counts(r.branch.section)))
	}
	mark, tone := sourceMark(r.setting)
	mark = text.Truncate(mark, max(wide/4, 9), "...")
	return component.Row(component.Props{Gap: 1},
		cell(r.setting.GetTitle(), name),
		component.Text(strings.Join(strings.Fields(r.setting.GetShown()), " "), style.Style{
			FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate,
		}),
		kit.Badge(mark, tone),
	)
}

// counts says how many settings a section has and how many of them are changed.
func counts(s *configv1.Section) string {
	said := kit.N(s.GetTotal(), "%d setting", "%d settings", s.GetTotal())
	if s.GetChanged() > 0 {
		said += ", " + kit.N(s.GetChanged(), "%d changed", "%d changed", s.GetChanged())
	}
	return said
}

// about describes the selected row, in only a few lines if the window is low.
func about(r row, size style.Size) element.Node {
	said, facts := "", ""
	switch {
	case r.branch != nil:
		said = sentence(r.branch.section.GetDescription())
	case r.setting != nil:
		said = kit.Or(r.setting.GetLocked(), joined(r.setting.GetDescription(), r.setting.GetHelp()))
		facts = kit.T("%s. Set by: %s. Changes apply: %s.", r.setting.GetKey(), lower(sourceText(r.setting)), lower(applyText(r.setting)))
		if skill := r.setting.GetSkill(); skill != "" {
			facts += " " + kit.T("From the skill %s.", skill)
		}
	}
	lines := 2
	if size.H < 14 {
		lines, facts = 1, ""
	}
	wrapped := text.Wrap(said, max(size.W-2, 10), style.WrapWord)
	if len(wrapped) > lines {
		wrapped = wrapped[:lines]
		wrapped[lines-1] = text.Truncate(wrapped[lines-1]+" ...", max(size.W-2, 10), "...")
	}
	return component.Col(component.Props{FlexShrink: style.Off, Padding: style.Edges{Top: 1}},
		component.Text(strings.Join(wrapped, "\n")),
		kit.Quiet(facts),
	)
}

// lower returns a phrase with a lowercase first letter, for use inside a sentence.
func lower(phrase string) string {
	runes := []rune(phrase)
	if len(runes) > 1 && !strings.HasPrefix(phrase, "I ") {
		return strings.ToLower(string(runes[:1])) + string(runes[1:])
	}
	return phrase
}

// actions returns a row's actions.
func (p rowsProps) actions(r row) []kit.Action {
	if r.branch != nil {
		return []kit.Action{{Label: kit.T("Go to %s", r.branch.title), Key: "e", Primary: true, Do: func() { p.open(r.branch) }}}
	}
	s := r.setting
	if s == nil {
		return nil
	}
	fixed := s.GetCustom() || s.GetLocked() != ""
	on := icebath.ValueText(s.GetValue()) == "true"
	turn := kit.T("Turn on")
	if on {
		turn = kit.T("Turn off")
	}
	change := kit.T("Change")
	switch {
	case s.GetKind() == configv1.Kind_KIND_TABLE:
		change = kit.T("Show entries")
	case fixed:
		change = kit.T("Details")
	}
	return []kit.Action{
		{
			Label: turn, Key: "t", Primary: true, Hidden: fixed || s.GetKind() != configv1.Kind_KIND_TOGGLE,
			Run: func(ctx context.Context) error {
				return p.save(ctx, s.GetTitle(), s.GetConsent(), []icebath.SettingValue{{Key: s.GetKey(), Value: !on}}, p.reload)
			},
		},
		{
			Label: change, Key: "e", Primary: s.GetKind() != configv1.Kind_KIND_TOGGLE,
			Do: func() { p.openSetting(p.all, s, p.reload) },
		},
		p.resetAction(s, p.all, p.reload),
		p.feature(s.GetDomain(), s.GetSlash()),
		{
			Label: kit.T("Edit as YAML"), Key: "y", Hidden: fixed,
			Do: func() { p.edit(p.all, s, true, p.reload) },
		},
		{Label: kit.T("Value in use"), Key: "u", Do: func() { p.showValue(s.GetKey()) }},
	}
}

// resetAction returns the action that sets a setting back to its default, or that removes a value inside a table.
func (d desk) resetAction(s *configv1.Setting, all *catalog, done func()) kit.Action {
	inside := s.GetEntryOf() != "" && all.setting(s.GetKey()) == nil
	act := kit.Action{
		Label: kit.T("Reset"), Key: "x", Tone: style.Warning, Hidden: s.GetCustom() || s.GetLocked() != "",
		Disabled: !s.GetChanged() && s.GetSource() != configv1.Source_SOURCE_FILE,
		Confirm:  kit.T("Set %s back to its default?", s.GetTitle()),
		Run: func(ctx context.Context) error {
			return d.save(ctx, s.GetTitle(), "", resetting(s), done)
		},
	}
	if s.GetDefaultShown() != "" {
		act.Confirm = kit.T("Set %s back to its default, \"%s\"?", s.GetTitle(), s.GetDefaultShown())
	}
	var beside []string
	for _, key := range s.GetPicker().GetBeside() {
		beside = append(beside, all.titleOf(key))
	}
	if len(beside) > 0 {
		act.Confirm += " " + kit.T("This resets %s as well.", kit.Language().List(beside...))
	}
	if s.GetKind() == configv1.Kind_KIND_TABLE {
		act.Tone = style.Danger
		act.Confirm = kit.T("Remove every entry from %s?", s.GetTitle())
	}
	if inside {
		act.Label, act.Tone = kit.T("Remove"), style.Danger
		act.Confirm = kit.T("Remove %s from %s?", s.GetTitle(), all.titleOf(s.GetEntryOf()))
		act.Run = func(ctx context.Context) error { return d.unset(ctx, s.GetTitle(), s.GetKey(), done) }
	}
	return act
}

// quietLine is subdued text on a single line. It fills the remaining room in a row and is cut off if there is not enough.
func quietLine(said string) element.Node {
	return quietText(said)
}

var quietText = component.New(func(c *state.Ctx, said string) element.Node {
	return component.Text(said, style.Style{
		Ink: style.Ink{FG: state.Use(c, app.Theme).FGSecondary}, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero,
		TextWrap: style.WrapTruncate,
	})
})
