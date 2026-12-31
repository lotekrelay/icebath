package knobs

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Settings is the panel with everything that holds for this conversation, the shortcuts of the profile, and the checks.
func Settings() element.Node { return settingsView() }

var settingsView = component.View(func(c *state.Ctx) element.Node {
	chat, here := state.Use(c, thread.Current), state.Use(c, ui.Here)
	asked := "holds"
	if chat.About == "shortcuts" || chat.About == "checks" {
		asked = chat.About
	}
	at, show := state.UseState(c, asked)
	// Who opens the panel can ask for a tab, also while it is open. The keyboard goes along.
	turn := state.UseEffectEvent(c, func() {
		if asked != at {
			here.Come()
			show(asked)
		}
	})
	state.UseEffect(c, func() state.Cleanup { turn(); return nil }, state.On(chat.About, chat.Visit.Seq))
	return ui.Parts("This conversation", state.Bind(at, show), ui.Part{ID: "holds", Label: "In force", Content: inForce()},
		ui.Part{ID: "shortcuts", Label: "Shortcuts", Content: shortcutsView()}, ui.Part{ID: "checks", Label: "Checks", Content: checksView()})
})

// entry is a line of a list in the panel, with what the lines under the list say about it and what can be done with it.
type entry struct {
	key, group string
	name       string
	value      string
	tag        string // Where the value comes from.
	state      ui.State
	about      string
	commands   []ui.Command // The first one also runs for Enter.
}

type entriesProps struct {
	label string
	items []entry
	page  []ui.Command // What can be done without an entry.
	over  element.Node // The dialog that is open.
	note  element.Node
	old   []element.Node // The lines that say what may be out of date.
}

// entries is a list with the selected line explained under it, which fits the width of a panel.
var entries = component.New(func(c *state.Ctx, p entriesProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	marked, mark := state.UseState(c, "")
	at := max(slices.IndexFunc(p.items, func(e entry) bool { return e.key == marked }), 0)
	var now entry
	if len(p.items) > 0 {
		now = p.items[at]
	}
	ui.UseCommands(c, slices.Concat(now.commands, p.page)...)
	act := slices.Clone(now.commands)
	if len(act) > 0 && len(act[0].Keys) == 0 {
		act[0].Keys = []string{"enter"}
	}
	var under element.Node
	if now.key != "" {
		under = component.Col(component.Props{Key: now.key, Gap: 1, FlexShrink: style.Off, Role: "group", Label: now.name}, ui.Quiet(now.about, ui.Prose), ui.Buttons(false, act...))
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}), element.Fragment(p.old...),
		component.List(component.ListProps[entry]{Ref: list, Label: p.label, Items: p.items, ItemKey: func(e entry) string { return e.key }, Style: ui.Fill, ScrollMargin: 1,
			Group: func(e entry) string { return e.group }, ItemText: func(e entry) string { return e.name }, Selected: state.Bind(now.key, mark),
			OnActivate: func(e component.Entry[entry]) {
				if all := e.Item.commands; len(all) > 0 && !all[0].Off() && all[0].Run != nil {
					all[0].Run()
				}
			},
			Render: func(e component.Entry[entry]) element.Node { return entryRow(e.Item) }}),
		p.note, under, ui.Buttons(false, p.page...), p.over)
})

// old says when a value that shows could not be read again, with the way to try once more.
func old[T any](d link.Data[T]) element.Node {
	if _, has := d.Value(); !has || d.Err() == nil {
		return nil
	}
	return ui.Show(d, func(T) element.Node { return nil })
}

func entryRow(e entry) element.Node {
	var mark element.Node
	if e.state != ui.Plain {
		mark = ui.Mark(e.state)
	}
	return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, component.Text(e.name, ui.Line, style.Style{Width: 20, FlexShrink: style.Off}), mark,
		component.Text(e.value, ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}), ui.Quiet(e.tag, ui.Line, style.Style{FlexShrink: style.Off}))
}

// inForce lists what holds, each with its source and its control.
var inForce = component.View(func(c *state.Ctx) element.Node {
	f, words := useFacts(c), link.Words(c)
	open, show := state.UseState(c, knob(""))
	close := func() { show("") }
	changer := useChanger(c, f, false, close)
	if f.knobs == nil {
		return ui.Show(f.chat.Knobs, func(*agentv1.ChatResponse) element.Node { return nil })
	}
	if _, has := f.settings.Value(); !has {
		return ui.Show(f.settings, func(map[string]*configv1.Setting) element.Node { return nil })
	}
	if f.rule == nil {
		return ui.Show(f.rules, func(*approvalsv1.ListResponse) element.Node { return nil })
	}
	var all []entry
	control := func(group string, k knob) {
		title, about := f.title(k)
		e := entry{key: string(k), group: group, name: title, value: f.words(k, f.now(k)), tag: f.tag(k), about: about + "\n" + f.standing(k),
			commands: []ui.Command{ui.Can("Change", "", func() { changer.clear(); show(k) })}}
		if back, has := f.clearing(k, here); has {
			undo := ui.Can("Use the default", "u", func() { changer.run(back.pick) })
			undo.Busy = changer.set.Pending()
			e.commands = append(e.commands, undo)
		}
		if k == approvals && f.unasked() {
			e.state = ui.Attention
		}
		all = append(all, e)
	}
	const answers, allowed = "What answers", "What it may do"
	control(answers, model)
	control(answers, effort)
	control(answers, speed)
	if f.knobs.GetAccounts() > 1 {
		control(answers, account)
		control(answers, limit)
	}
	control(answers, mixture)
	control(answers, personality)
	control(allowed, approvals)
	control(allowed, edits)
	control("While a reply runs", busy)

	fact := func(name, value, about string, panel thread.Panel) {
		e := entry{key: "fact:" + name, group: "So far", name: name, value: value, about: about}
		if panel != "" {
			e.commands = []ui.Command{ui.Can("Open "+panel.Title(), "", func() { f.chat.Show(panel, "") })}
		}
		all = append(all, e)
	}
	if s := f.chat.State(); s != nil {
		if s.GetModel() != "" && s.GetModel() != f.knobs.GetModel() {
			fact("Answering now", s.GetModel(), "The model of the reply under way. "+capital(cmp.Or(s.GetRouteFrom(), "another route"))+" brought it in.", "")
		}
		if s.GetContextMax() > 0 {
			about := fmt.Sprintf("Compressed %s so far.", words.N(s.GetCompressions(), "%d time", "%d times", s.GetCompressions()))
			if s.GetContextEstimated() {
				about = "An estimate until the provider counts it. " + about
			}
			fact("Context", tokens(s.GetContextUsed())+" of "+tokens(s.GetContextMax()), about, thread.Context)
		}
		if s.GetCost() > 0 {
			fact("Cost", money(s.GetCost()), "What the model calls of this conversation cost.", thread.Usage)
		}
		if s.GetCacheHit() > 0 {
			about := "The part of the prompt the provider had read before."
			if at := s.GetPromptCache().GetWarmUntil(); at != nil {
				about += " It keeps it until " + words.Clock(at.AsTime().Local()) + "."
			}
			fact("Prompt cache", fmt.Sprintf("%d%%", s.GetCacheHit()), about, "")
		}
		if s.GetTokensPerSecond() > 0 {
			fact("Pace", fmt.Sprintf("%.0f tokens a second", s.GetTokensPerSecond()), "The first words take "+words.Span(time.Duration(s.GetLatency()*float64(time.Second)))+" on average.", "")
		}
	}
	var note element.Node
	if open == "" {
		note = ui.Outcome(changer.set)
	}
	return entries(entriesProps{label: "What holds here", items: all, over: picker(pickerProps{open, f, changer, close}), note: note, old: []element.Node{old(f.chat.Knobs), old(f.settings), old(f.rules), old(f.record)}})
})
