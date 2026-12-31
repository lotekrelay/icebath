package knobs

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type pickerProps struct {
	knob    knob
	facts   facts
	changer changer
	close   func()
}

// picker is the dialog that changes one knob: type to filter, the value in force marked, how far the choice goes below.
func picker(p pickerProps) element.Node {
	if p.knob == "" {
		return nil
	}
	title, _ := p.facts.title(p.knob)
	return ui.Dialog(component.DialogProps{Key: string(p.knob), Title: title, NoClose: true, Width: style.Clamp(40, style.Full-6, 92),
		Open: state.Bind(true, func(bool) { p.close() })}, inside(p))
}

// standing says what holds for a knob and why.
func (f facts) standing(k knob) string {
	said := f.words(k, f.now(k)) + ", " + f.source(k) + "."
	switch {
	case k == model && f.knobs.GetModelOnce() != "":
		said = f.knobs.GetModelOnce() + " for the next reply only, then " + f.knobs.GetModel() + "."
	case k == model && f.knobs.GetModel() == "":
		said = cmp.Or(f.knobs.GetUnready(), "No model is chosen.")
	case k == speed && f.pace() != "":
		said += " " + f.pace()
	case k == approvals:
		if f.rule.GetLaunched() {
			said = "icebath was started without approval requests, so no conversation asks."
		} else if f.rule.GetPinnedMode() != "" {
			said += " Your administrator allows nothing that asks less than " + titled(f.setting(k), f.rule.GetPinnedMode()) + "."
		}
	}
	return said
}

// pace says what the chosen speed comes to right now, and nothing for normal speed or a faster tier in use.
func (f facts) pace() string {
	speed, tier, until := f.knobs.GetSpeed(), f.knobs.GetTier(), f.knobs.GetFastUntil()
	if s := f.chat.State(); s != nil {
		until = s.GetFastUntil() // A message opens the window, which the followed session says at once.
	}
	switch {
	case time.Until(until.AsTime()) > 0:
		return "It answers fast until " + f.clock(until.AsTime().Local()) + "."
	case speed == "" || speed == "normal":
		return ""
	case tier == "":
		return "This model has no faster tier, so it answers at normal speed."
	case speed == "auto" || speed == "cold":
		return "It answers at normal speed outside the fast window."
	}
	return ""
}

var inside = component.New(func(c *state.Ctx, p pickerProps) element.Node {
	f := p.facts
	query, ask := state.UseState(c, "")
	to, reachTo := state.UseState(c, here)
	anew, renew := state.UseState(c, false)
	source := f.profile

	models := link.Load(c, func(ctx context.Context, conn link.Conn) (shelf, error) {
		switch p.knob {
		case model:
			return readModels(ctx, conn, source, anew)
		case account, limit:
			return readAccounts(ctx, conn, source, f.provider(), p.knob)
		}
		return shelf{}, nil
	}, p.knob, source, f.provider(), anew)
	shortcuts := link.Load(c, func(ctx context.Context, conn link.Conn) ([]choice, error) {
		if p.knob != model {
			return nil, nil
		}
		return readShortcuts(ctx, conn, source, f.provider())
	}, p.knob, source, f.provider())

	if p.changer.warned != nil {
		return warned(p, func() { ask(""); p.changer.clear() })
	}
	scopes := f.scopes(p.knob)
	listed, _ := models.Value()
	all := slices.Clone(listed.choices)
	switch p.knob {
	case model:
		names, _ := shortcuts.Value()
		// The provider in force comes first, then the shortcuts.
		slices.SortStableFunc(all, func(a, b choice) int {
			return first(b.pick.provider == f.provider()) - first(a.pick.provider == f.provider())
		})
		all = append(slices.Clone(names), all...)
	case account, limit:
	default:
		all = f.choices(p.knob, to)
	}
	words := strings.Fields(strings.ToLower(query))
	all = slices.DeleteFunc(all, func(one choice) bool { return !one.holds(words) })
	if back, has := f.clearing(p.knob, to); has && back.holds(words) {
		all = append(all, back)
	}
	if name := strings.TrimSpace(query); p.knob == model && name != "" && !strings.Contains(name, " ") && f.provider() != "" &&
		!slices.ContainsFunc(all, func(one choice) bool { return one.title == name }) {
		all = append(all, choice{group: "Not in a list", title: name, about: "Try it on " + f.knobs.GetProviderTitle(), pick: pick{knob: model, provider: f.provider(), value: name}})
	}

	inForce := func(one choice) bool {
		return !one.pick.clear && one.group != "Shortcuts" && one.pick.value == f.held(p.knob, to) &&
			(p.knob != model || to == once || one.pick.provider == f.provider())
	}
	choose := func(one choice) {
		if one.pick.reach = to; one.pick.clear && to != always {
			one.pick.reach = here
		}
		p.changer.run(one.pick)
	}

	var body element.Node
	reads := p.knob == model || p.knob == account || p.knob == limit
	switch {
	case reads && (models.Phase() == link.Loading || models.Err() != nil):
		body = ui.Show(models, func(shelf) element.Node { return nil })
	case !reads && f.setting(p.knob) == nil:
		body = ui.Show(f.settings, func(map[string]*configv1.Setting) element.Node { return nil })
	case p.knob == approvals && f.rule == nil:
		body = ui.Show(f.rules, func(*approvalsv1.ListResponse) element.Node { return nil })
	}

	var reaches element.Node
	if len(scopes) > 1 {
		options := make([]component.Choice[reach], len(scopes))
		for i, s := range scopes {
			options[i] = component.Choice[reach]{Item: component.Item{Label: s.title}, Value: s.reach}
		}
		reaches = component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, ui.Quiet("Applies to", style.Style{FlexShrink: style.Off}),
			component.RadioGroup(component.RadioGroupProps[reach]{FlexDirection: style.Row, Options: options, Value: state.Bind(to, reachTo)}))
	}
	var more []element.Node
	for _, trouble := range listed.troubles {
		more = append(more, ui.Status(ui.Attention, trouble))
	}
	if p.knob == model {
		connect := ui.Can("Connect a provider", "", func() { p.close(); p.changer.link.Run(struct{}{}) })
		again := ui.Can("Read the lists again", "", func() { renew(true); models.Reload() })
		buttons := ui.Buttons(false, again, connect)
		if models.Err() != nil { // What stands in place of the list reads it again.
			buttons = ui.Buttons(false, connect)
		}
		more = append(more, buttons)
	}
	if out, bad := p.changer.trouble(); bad {
		more = append(more, ui.Status(ui.StateOf(out.Tone), out.Text()))
	}
	hint := "Type to filter. Enter chooses."
	if reaches != nil {
		hint += " Tab goes to how far it goes."
	}
	if on, going := p.changer.set.On(); going && on.ask == "" {
		hint = "The server is making the change. Esc leaves, and it goes on."
	}
	if shortcuts.Err() != nil {
		more = append(more, ui.Status(ui.Failed, "The shortcuts could not be read. "+link.Sentence(shortcuts.Err())))
	}
	var tail element.Node
	if len(more) > 0 {
		tail = component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, more...)
	}
	empty := nothing(p.knob)
	if len(listed.troubles) > 0 {
		empty = "No model could be listed."
	}
	said := ""
	if body == nil || reads {
		said = f.standing(p.knob)
	}
	return chooser(chooserProps{said: said, query: state.Bind(query, ask), items: all, on: inForce, choose: choose, busy: p.changer.pending(), body: body,
		empty: empty, models: p.knob == model},
		reaches, tail, ui.Quiet(hint, style.Style{FlexShrink: style.Off}))
})

type chooserProps struct {
	said   string // What holds now.
	query  state.Binding[string]
	items  []choice // What the filter leaves.
	on     func(choice) bool
	choose func(choice)
	busy   bool
	body   element.Node // Stands in place of the list, such as while it loads.
	empty  string       // Why there is nothing to choose.
	models bool
}

// chooser is a filter over a list: the arrows walk the list while the person types, and Enter takes the marked row. What is below it stands
// in reach of Tab.
var chooser = component.New(func(c *state.Ctx, p chooserProps) element.Node {
	marked, mark := state.UseState(c, "")
	query, all := p.query.Get(), p.items
	at := slices.IndexFunc(all, func(one choice) bool { return one.key() == marked })
	if at < 0 && query == "" {
		at = slices.IndexFunc(all, p.on)
	}
	if at < 0 && len(all) > 0 && query != "" {
		at = 0
	}
	key := ""
	if at >= 0 {
		key = all[at].key()
	}
	choose := func(one choice) {
		if one.off == "" && !p.busy {
			p.choose(one)
		}
	}
	// Enter that comes before the list does takes the first row that fits once it is here.
	early, hurry := state.UseState(c, false)
	take := state.UseEffectEvent(c, func() {
		if early && p.body == nil {
			hurry(false)
			if at >= 0 {
				choose(all[at])
			}
		}
	})
	state.UseEffect(c, func() state.Cleanup { take(); return nil }, state.On(early, p.body == nil))
	move := func(by int) {
		if len(all) > 0 {
			mark(all[min(max(at+by, 0), len(all)-1)].key())
		}
	}
	pressed := func(ev *event.KeyEvent) {
		role := ev.Target.Role()
		asks := role == "radio" || role == "radiogroup"
		switch {
		case ev.Matches("enter") && role != "button":
			if !ev.Repeat {
				hurry(true)
			}
		case ev.Matches("up") && !asks:
			move(-1)
		case ev.Matches("down") && !asks:
			move(1)
		case ev.Matches("pageup"):
			move(-10)
		case ev.Matches("pagedown"):
			move(10)
		default:
			return
		}
		ev.PreventDefault()
		ev.StopPropagation()
	}
	body := p.body
	switch {
	case body != nil:
	case len(all) == 0 && query != "":
		body = ui.Quiet("Nothing here is called " + query + ".")
	case len(all) == 0:
		body = ui.Quiet(p.empty, ui.Prose)
	default:
		var group func(choice) string
		if p.models {
			group = func(one choice) string {
				if one.pick.clear {
					return "Default"
				}
				return one.group
			}
		}
		body = component.List(component.ListProps[choice]{Label: "Choices", Items: all, ItemKey: choice.key, Selected: state.Bind(key, mark), TabIndex: -1,
			MaxHeight: 14, MinHeight: 2, ItemText: func(one choice) string { return one.title }, Group: group,
			OnActivate: func(e component.Entry[choice]) { choose(e.Item) },
			Render: func(e component.Entry[choice]) element.Node {
				return row(rowProps{choice: e.Item, on: p.on(e.Item), busy: p.busy && e.Key == key, model: p.models})
			}})
	}
	var said element.Node
	if p.said != "" {
		said = ui.Quiet(p.said, ui.Prose, style.Style{FlexShrink: style.Off})
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero, Capture: event.Handlers{OnKeyDown: pressed}}, append([]element.Node{said,
		component.Input(component.InputProps{Placeholder: "Filter", AutoFocus: true, Value: p.query.OnChange(func(string) { mark("") })}), body}, element.Children(c)...)...)
})

func first(yes bool) int {
	if yes {
		return 1
	}
	return 0
}

// nothing says why a knob has no choices.
func nothing(k knob) string {
	switch k {
	case model:
		return "No connected provider lists a model. Connect a provider first."
	case effort:
		return "This model does not reason, so there is no effort to choose."
	case approvals:
		return "icebath was started without approval requests, so no conversation has a mode of its own until it restarts."
	}
	return "The server offers no choice here."
}

type rowProps struct {
	choice
	on, busy, model bool
}

// row draws a choice: whether it holds, its name, what it does and its facts.
var row = component.New(func(c *state.Ctx, p rowProps) element.Node {
	t := state.Use(c, app.Theme)
	mark := ui.Plain
	switch {
	case p.busy:
		mark = ui.Working
	case p.on:
		mark = ui.Good
	}
	name := style.Style{Width: 18, FlexShrink: style.Off}
	if p.model {
		name = style.Style{MinWidth: 24, MaxWidth: style.Full * 3 / 5, FlexShrink: style.Off}
	}
	if p.off != "" {
		name.FG = t.FGDisabled
	}
	about, wrap := p.about, style.Style{}
	if p.model {
		wrap = ui.Line
	}
	if p.off != "" {
		about = p.off
	}
	return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(mark), component.Text(p.title, ui.Line, name),
		ui.Quiet(about, wrap, style.Style{FlexGrow: 1, FlexBasis: style.Zero}), ui.Quiet(p.end, ui.Line, style.Style{FlexShrink: style.Off}))
})

// warned shows what the server says about a model before it is used, with the answers it takes.
func warned(p pickerProps, other func()) element.Node {
	answer := p.changer.warned.answer
	var buttons []element.Node
	for i, a := range answer.GetAnswers() {
		label, run := "", func() {}
		switch a {
		case providerv1.GuardAnswer_GUARD_ANSWER_ONCE:
			label, run = "Use it", func() { p.changer.confirm(false) }
		case providerv1.GuardAnswer_GUARD_ANSWER_ALWAYS:
			label, run = "Use it and stop asking", func() { p.changer.confirm(true) }
		case providerv1.GuardAnswer_GUARD_ANSWER_OTHER:
			label, run = "Pick another model", other
		default:
			continue
		}
		buttons = append(buttons, component.Button(component.ButtonProps{Key: strconv.Itoa(i), Label: label, FlexShrink: style.Off,
			AutoFocus: a == providerv1.GuardAnswer_GUARD_ANSWER_OTHER, State: style.Busy.If(p.changer.pending()), OnClick: func(*event.MouseEvent) { run() }}))
	}
	var trouble element.Node
	if out, bad := p.changer.trouble(); bad {
		trouble = ui.Status(ui.StateOf(out.Tone), out.Text())
	}
	return component.Col(component.Props{Key: "warned", Gap: 1, Role: "alert"}, ui.Status(ui.Attention, answer.GetTitle()),
		component.Text(answer.GetText(), ui.Prose), trouble, component.Row(component.Props{Gap: 1, FlexWrap: style.On}, buttons...))
}
