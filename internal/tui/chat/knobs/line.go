package knobs

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// gap is the space between two parts of the line.
const gap = 2

// meter is how wide the bar of the context window is.
const meter = 8

// ink says how a part of the line is written.
type ink uint8

const (
	plain ink = iota
	quiet
	needs // Needs the person: the warning color, always with words.
)

// form is one way to write a part of the line, with how much it matters that the part is no shorter than this.
type form struct {
	text   string
	meter  bool // The bar of the context window stands before the text.
	weight int
}

func (f form) width() int {
	if f.meter {
		return text.Width(f.text) + meter + 1
	}
	return text.Width(f.text)
}

// part is a fact of the line, with its forms from the longest to the shortest. An empty form leaves the part out.
type part struct {
	name  string // What the part is, for the tooltip and for a screen reader.
	key   string
	about string
	run   func() // Opens the control. A part without one is a fact.
	ink   ink
	right bool
	forms []form
}

// fit shortens the parts until they stand in width cells. The form that matters least gives way first, a whole form at a time, so no
// word is ever cut. What then fits in the room that is left comes back, the form that matters most first.
func fit(parts []part, width int) []part {
	at := make([]int, len(parts)) // The form each part shows, past the last for none.
	total := func() int {
		sum := -gap
		for i, p := range parts {
			if at[i] < len(p.forms) {
				sum += p.forms[at[i]].width() + gap
			}
		}
		return sum
	}
	for total() > width {
		least := -1
		for i, p := range parts {
			if at[i] < len(p.forms) && p.forms[at[i]].weight < never && (least < 0 || p.forms[at[i]].weight < parts[least].forms[at[least]].weight) {
				least = i
			}
		}
		if least < 0 {
			break
		}
		at[least]++
	}
	for left := make(map[int]bool); ; {
		most := -1
		for i, p := range parts {
			if at[i] > 0 && !left[i] && (most < 0 || p.forms[at[i]-1].weight > parts[most].forms[at[most]-1].weight) {
				most = i
			}
		}
		if most < 0 {
			break
		}
		if at[most]--; total() > width {
			at[most]++
			left[most] = true
		}
	}
	fitted := make([]part, len(parts))
	for i, p := range parts {
		p.forms = p.forms[at[i]:]
		fitted[i] = p
	}
	return fitted
}

// never is the weight of a form that does not give way.
const never = 100

type lineProps struct {
	facts facts
	open  func(knob)
}

// line is the row under the message field: what holds for the next message, and what Enter and Esc do now.
var line = component.New(func(c *state.Ctx, p lineProps) element.Node {
	enter, esc := thread.EnterDoes(c), thread.EscDoes(c)
	share := 0.0
	if s := p.facts.chat.State(); s.GetContextMax() > 0 {
		share = min(float64(s.GetContextUsed())/float64(s.GetContextMax()), 1)
	}
	return component.Responsive(component.Props{Height: 1, FlexShrink: style.Off, MinWidth: style.Zero, Label: "Status", Role: "toolbar"}, func(size style.Size) element.Node {
		var left, right []element.Node
		for _, one := range fit(p.parts(enter, esc, share), size.W) {
			if len(one.forms) == 0 {
				continue
			}
			node := segment(segmentProps{one, share})
			if one.right {
				right = append(right, node)
			} else {
				left = append(left, node)
			}
		}
		return component.Row(component.Props{Width: style.Full, Gap: gap},
			component.Row(component.Props{Gap: gap, FlexGrow: 1, MinWidth: style.Zero}, left...), component.Row(component.Props{Gap: gap, FlexShrink: style.Off}, right...))
	})
})

// parts returns what the line says, from left to right.
func (p lineProps) parts(enter, esc string, share float64) []part {
	f, chat := p.facts, p.facts.chat
	k, s := f.knobs, chat.State()
	open := func(what knob) func() { return func() { p.open(what) } }
	var all []part
	add := func(one part) { all = append(all, one) }
	if k == nil {
		if err := chat.Knobs.Err(); err != nil {
			add(part{name: "Try again", about: link.Sentence(err), run: chat.Knobs.Reload, ink: needs, forms: []form{{"The settings of this conversation could not be read", false, 60}, {"Settings not read", false, never}}})
		} else {
			add(part{name: "Settings", ink: quiet, forms: []form{{"Reading what holds here...", false, 10}}})
		}
	} else {
		all = append(all, p.answering()...)
	}

	switch {
	case f.unasked():
		add(part{name: "Approvals", about: "The agent runs risky commands without asking.", run: open(approvals), ink: needs, forms: []form{{"Approvals are off", false, 72}, {"Approvals off", false, never}}})
	case f.rules.Err() != nil:
		add(part{name: "Approvals", about: link.Sentence(f.rules.Err()), run: f.rules.Reload, ink: needs, forms: []form{{"Approvals unknown", false, 90}}})
	case f.rule != nil && f.setting(approvals) != nil:
		add(part{name: "Approvals", about: "Whether the agent asks before it runs a risky command.", run: open(approvals), ink: quiet,
			forms: []form{{"Ask before commands: " + lower(titled(f.setting(approvals), f.rule.GetEffectiveMode())), false, 45}}})
	}
	if value := f.now(edits); value != "" && f.setting(edits) != nil {
		one := part{name: "File edits", about: "Whether the agent asks before it changes a file.", run: open(edits), ink: quiet, forms: []form{{"Ask before edits: " + lower(titled(f.setting(edits), value)), false, 20}}}
		add(one)
	}
	if s.GetContextMax() > 0 {
		about := fmt.Sprintf("%s of %s tokens in use", tokens(s.GetContextUsed()), tokens(s.GetContextMax()))
		number := percent(share)
		if s.GetContextEstimated() {
			about += ", an estimate"
			if !strings.HasPrefix(number, "<") {
				number = "~" + number
			}
		}
		one := part{name: "Context", about: about, run: func() { chat.Show(thread.Context, "") }, ink: quiet, forms: []form{{number + " of " + tokens(s.GetContextMax()), true, 12}, {number, true, 35}, {number, false, 70}}}
		if share >= 0.85 {
			one.ink = needs
		}
		add(one)
	}
	if s.GetCost() > 0 {
		add(part{name: "Cost", about: "What this conversation cost so far.", run: func() { chat.Show(thread.Usage, "") }, ink: quiet, forms: []form{{money(s.GetCost()), false, 16}}})
	}

	if !chat.Mine() {
		about, forms := "Another window writes to this conversation. Clone it to go on here.", []form{{"Another window holds this conversation", false, 60}, {"Held by another window", false, never}}
		if chat.Free() {
			about, forms = "It belongs to something else than a window. Clone it to go on here.", []form{{"This conversation takes no messages here", false, 60}, {"No messages here", false, never}}
		}
		add(part{name: "Held", about: about, ink: needs, right: true, forms: forms})
		return all
	}
	if enter != "" {
		weight, look := 40, quiet
		switch {
		case k != nil && !k.GetReady():
			weight, look = 95, needs
		case chat.Busy():
			weight = 85
		}
		add(part{name: "Enter", ink: look, right: true, forms: []form{{"Enter " + enter, false, weight}}})
	}
	if esc != "" {
		weight := 30
		if chat.Busy() {
			weight = 75
		}
		add(part{name: "Esc", ink: quiet, right: true, forms: []form{{"Esc " + esc, false, weight}}})
	}
	return all
}

// answering returns the parts that say what answers the next message.
func (p lineProps) answering() []part {
	f, k := p.facts, p.facts.knobs
	open := func(what knob) func() { return func() { p.open(what) } }
	name := part{name: "Model", key: "alt+m", about: "On " + k.GetProviderTitle() + ", " + f.source(model) + ".", run: open(model)}
	switch at := cmp.Or(k.GetModelOnce(), k.GetModel()); {
	case at == "":
		name.ink, name.about, name.forms = needs, k.GetUnready(), []form{{"Pick a model", false, never}}
	case k.GetModelOnce() != "":
		name.about = "For the next reply only. Then " + k.GetModel() + " again."
		name.forms = []form{{tail(at) + ", next reply only", false, 65}, {tail(at) + ", once", false, never}}
	case tail(at) != at && text.Width(at) <= 45:
		name.forms = []form{{at, false, 18}, {tail(at), false, never}}
	default:
		name.forms = []form{{tail(at), false, never}}
	}
	if k.GetModel() != "" && !k.GetReady() {
		name.ink, name.about = needs, k.GetUnready()
	}
	all := []part{name}
	if len(k.GetEfforts()) > 0 || k.GetEffort() != "" {
		one := part{name: "Effort", key: "alt+e", about: "How much the model thinks before it answers.", run: open(effort), ink: quiet,
			forms: []form{{"Default effort", false, 22}}}
		if k.GetEffort() != "" {
			said := titled(f.setting(effort), k.GetEffort())
			one.forms = []form{{said + " effort", false, 28}, {said, false, 60}}
		}
		all = append(all, one)
	}
	if said := k.GetSpeed(); said != "" {
		one := part{name: "Speed", key: "alt+s", about: "How fast the model answers.", run: open(speed), ink: quiet, forms: []form{{titled(f.setting(speed), said) + " speed", false, 13}}}
		if said != "normal" {
			one.forms = []form{{titled(f.setting(speed), said), false, 55}}
			if said := f.pace(); said != "" {
				one.about = said
			}
		}
		all = append(all, one)
	}
	if k.GetAccounts() > 1 && k.GetAccountTitle() != "" {
		all = append(all, part{name: "Account", about: "The account of " + k.GetProviderTitle() + " in use.", run: open(account), ink: quiet, forms: []form{{k.GetAccountTitle(), false, 50}}})
	}
	if k.GetMixture() != "" {
		all = append(all, part{name: "Mixture", about: "Other models advise before the answer.", run: open(mixture), forms: []form{{"Mixture " + k.GetMixture(), false, 64}, {k.GetMixture(), false, 66}}})
	}
	return all
}

// tail returns the last part of a model's ID, which names the model where the parts before it name its maker.
func tail(id string) string { return id[strings.LastIndexByte(id, '/')+1:] }

// percent writes a share as a whole number, and as less than one while it is not nothing.
func percent(share float64) string {
	if share > 0 && share < 0.01 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", math.Round(share*100))
}

func money(cost float64) string {
	if cost < 0.01 {
		return "under $0.01"
	}
	return fmt.Sprintf("$%.2f", cost)
}

type segmentProps struct {
	part
	share float64
}

// segment draws a part of the line.
var segment = component.New(func(c *state.Ctx, p segmentProps) element.Node {
	t := state.Use(c, app.Theme)
	look := style.Style{FG: map[ink]style.Color{plain: t.FG, quiet: t.FGSecondary, needs: t.Warning}[p.ink]}
	var bar element.Node
	if p.forms[0].meter {
		bar = component.Progress(component.ProgressProps{Value: p.share, Width: meter, FlexShrink: style.Off})
	}
	words := component.Text(p.forms[0].text, look, style.Style{TextWrap: style.WrapNone})
	if p.run == nil {
		return component.Row(component.Props{Gap: 1, FlexShrink: style.Off, Tooltip: p.about, Label: p.forms[0].text, Role: "status"}, words)
	}
	return component.Button(component.ButtonProps{Tooltip: strings.TrimSpace(p.name + ". " + p.about), Shortcut: p.key, Style: style.Style{Padding: style.XY(0, 0), FlexShrink: style.Off, Gap: 1,
		Surface: style.Surface{Material: style.Plain}, Border: style.Border{Frame: style.FrameNone}}, OnClick: func(*event.MouseEvent) { p.run() }}, bar, words)
})
