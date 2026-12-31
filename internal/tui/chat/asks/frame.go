package asks

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// reveal writes hidden and deceiving characters as escapes, so the person sees everything they answer.
func reveal(text string) string { return safetext.Reveal(text) }

// asking is a request with how the person is looking at it.
type asking struct {
	item
	still  bool       // Answers count.
	count  int        // How many requests stand here, this one included.
	inside bool       // The person went into the request.
	over   bool       // It shows over the page rather than above the message field.
	enter  func(bool) // Goes into the request, or back to the message field.
	fell   *state.RefObject[bool]
	give   link.Doing[reply, struct{}]
}

// reply is an answer: the call that gives it.
type reply func(ctx context.Context, conn link.Conn) (link.Outcome, error)

// done reports whether the answer was given and the request is about to go. A connection and an account that ran out take more answers.
func (a asking) done() bool {
	out, over := a.give.Outcome()
	ends := a.Approval != nil || a.Questions != nil || a.Sudo != nil || a.Secret != nil || a.Code != nil
	return ends && over && out.OK() && out.Text() == ""
}

// choice is something the person can answer.
type choice struct {
	label  string
	about  string // What it does, in a sentence.
	run    func()
	grants bool // It allows something, so it waits until all of it was shown.
	off    bool // It cannot be chosen yet.
	here   bool // It changes this window alone, so it works for a conversation another window holds.
	pick   bool // It is one of several that can be chosen together.
	picked bool
}

// face is what a kind of request puts into its frame.
type face struct {
	asking
	mark    ui.State
	title   string
	named   bool                          // The title holds words from elsewhere, which can be long.
	quiet   string                        // What else the first line says.
	body    []element.Node                // What has to be seen before anything is allowed.
	about   string                        // Names what the body allows, when that can change. What was on screen before a change does not count after it.
	whole   []element.Node                // The same in full, for the view over the page. Without it the body is all there is.
	extra   func(first bool) element.Node // What the view over the page adds below. It takes the focus when first is set.
	read    bool                          // The view over the page has more to read than what stands above the message field.
	field   element.Node                  // What takes text, once the person went into the request.
	secret  func(auto bool) element.Node  // In place of field: what takes a password. It is not there until all of the body was on screen.
	unread  string                        // The same while some of the body has not been on screen.
	into    string                        // What Alt+G does, empty for nothing.
	choices []choice
	rows    bool    // The choices stand one per line.
	fold    bool    // Rows become buttons in a window with few rows.
	send    *choice // Sends what was chosen or typed.
	no      *choice // Alt+0.
}

// request draws one request.
var request = component.New(func(c *state.Ctx, a asking) element.Node {
	a.give = link.Do(c, link.Act[reply]{Name: "Answer", Inline: true, Call: func(ctx context.Context, conn link.Conn, answer reply) (link.Outcome, error) {
		return answer(ctx, conn)
	}})
	switch {
	case a.Approval != nil:
		return approval(a)
	case a.Questions != nil:
		return question(a)
	case a.Account != nil:
		return account(a)
	case a.Connection != nil:
		return connection(a)
	case a.Device != nil:
		return device(a)
	}
	return typed(a)
})

// settled is the outcome of an answer. gone says that the request ended before the answer came.
func settled(gone bool) link.Outcome {
	if gone {
		return link.Outcome{Tone: link.Warned, Said: "It stopped waiting before your answer came, so the answer changed nothing."}
	}
	return link.Outcome{}
}

// listening has the commands of a request work where it stands.
var listening = component.New(func(c *state.Ctx, all []ui.Command) element.Node {
	ui.UseCommands(c, all...)
	return nil
})

// frame draws what every request shares: its first line with the time it has left, its content, and what the person can answer. It owns
// the keys.
var frame = component.New(func(c *state.Ctx, f face) element.Node {
	nav, chat, words := state.Use(c, shell.Current), state.Use(c, thread.Current), link.Words(c)
	holder := thread.UseHolder(c)
	host, panel := state.UseRef[*element.Host](c, nil), state.UseRef[*element.Host](c, nil)
	body, whole := state.UseRef[*element.Host](c, nil), state.UseRef[*element.Host](c, nil)
	slip, full := ui.UseSeen(c, body, f.about), ui.UseSeen(c, whole, f.about)
	pressed, press := state.UseState(c, false) // The person tried to allow what they have not seen.
	shown := slip.Done() || full.Done()

	// The keys reach this request while the focus is on its page or in its own view, and not while another dialog is over it.
	reached := state.Use(c, state.Select(app.ActiveElement, func(at *element.Host) bool {
		return at == nil || panel.Current.Contains(at) || !f.over && top(host.Current).Contains(at)
	}))
	leave := state.UseEffectEvent(c, func() {
		if f.inside || host.Current.State()&(style.Focused|style.FocusWithin) != 0 {
			f.fell.Current = true
			f.enter(false)
		}
	})
	state.UseLayoutEffect(c, func() state.Cleanup { return leave }, state.OnMount)

	if all := longer(f.choices); len(all) > 0 {
		f.body = append(slices.Clip(f.body), all...)
		if f.whole != nil {
			f.whole = append(slices.Clip(f.whole), all...)
		}
	}
	// A password is for what the person read. So the field for it comes with the end of the text, and takes the keyboard only when nothing had
	// to be read on with a key, whose next press would land in it.
	reading, read := state.UseState(c, false) // The person went in before they saw all of it, so they stay in the view over the page.
	long, found := state.UseState(c, "")      // What did not fit on screen at once.
	came := state.UseRef(c, f.about)          // What it was about at first. What is typed when that changes was meant for the first.
	hides := f.secret != nil && (f.over || reading) && full.Hidden() > 0
	state.UseLayoutEffect(c, func() state.Cleanup {
		read(f.inside && (reading || f.secret != nil && !shown))
		if hides {
			found(f.about)
		}
		return nil
	}, state.On(f.inside, shown, hides, f.about))
	if f.secret != nil && f.inside && shown {
		f.field = component.Col(component.Props{Key: f.about}, f.secret(came.Current == f.about && (long != f.about || !f.over && !reading)))
	}
	dialog := f.over || f.inside && (f.field == nil || reading)
	state.UseEffect(c, func() state.Cleanup {
		if f.secret != nil && dialog && came.Current != f.about && whole.Current != nil { // The field is gone, and with it the keyboard.
			whole.Current.Focus()
		}
		return nil
	}, state.On(f.about))
	// What does not fit on its one line shows in full below it.
	fits := 44
	if dialog {
		fits = longest
	}
	if text, cut := short(f.title, fits); f.named && cut {
		all := component.Text(f.title, inFull)
		f.title, f.body = text, append([]element.Node{all}, f.body...)
		if f.whole != nil {
			f.whole = append([]element.Node{all}, f.whole...)
		}
	}
	act := func(k choice) func() {
		return func() {
			switch {
			case !f.still || f.held && !k.here || k.off || f.give.Pending() || f.done():
			case k.grants && !shown:
				press(true)
			default:
				k.run()
			}
		}
	}
	command := func(k choice, key string) ui.Command {
		label, _ := short(k.label, longest)
		if k.pick {
			label = strings.TrimSpace(box(k.picked) + " " + label)
		}
		one := ui.Can(label, key, act(k))
		one.Description, one.Group = k.about, "What waits for you"
		return one
	}
	most := 9
	if f.send != nil {
		most = 8
	}
	keys := func(i int) string {
		if i >= most {
			return ""
		}
		return "alt+" + strconv.Itoa(i+1)
	}
	var answers, more []ui.Command
	for i, k := range f.choices {
		answers = append(answers, command(k, keys(i)))
	}
	if f.send != nil {
		more = append(more, command(*f.send, "alt+"+strconv.Itoa(min(len(f.choices), most)+1)))
	}
	if f.no != nil {
		more = append(more, command(*f.no, "alt+0"))
	}
	if f.unread != "" && slip.Hidden() > 0 {
		f.into = f.unread
	}
	into := ui.Can(f.into, "alt+g", func() { press(false); f.enter(true) })
	into.Group = "What waits for you"
	if f.into != "" && !f.over && !f.inside {
		more = append(more, into)
	}
	bound := slices.Concat(answers, more)
	keyed := make([]ui.Command, 0, len(bound))
	for _, k := range bound {
		if len(k.Keys) > 0 {
			k.Global, k.Disabled = true, !reached
			keyed = append(keyed, k)
		}
	}
	listens := listening(keyed) // Opened over the page, a request has its keys in the dialog, since the page behind it takes none.

	for i := range answers {
		answers[i].Disabled = f.held || f.choices[i].off || f.choices[i].grants && !shown
		answers[i].Busy = f.give.Pending()
	}
	for i := range more {
		if more[i].Label != into.Label {
			more[i].Disabled, more[i].Busy = f.held && !(f.no != nil && f.no.here && more[i].Label == f.no.label) || f.send != nil && i == 0 && f.send.off, f.give.Pending()
		}
	}

	notes := func(s ui.Seen) element.Node {
		allows := slices.ContainsFunc(f.choices, func(k choice) bool { return k.grants })
		switch {
		case f.held:
			if f.over || holder == "" {
				return ui.Status(ui.Attention, "Another window has this conversation open, so it is answered there.")
			}
			return ui.Status(ui.Attention, holder+" has this conversation open, so it is answered there. "+event.KeyName("alt+enter")+" goes on here in a clone of it.")
		case f.done():
			return ui.Status(ui.Working, "Your answer is on its way.")
		case s.Hidden() == 0 || shown:
			return nil
		case f.secret != nil:
			n := words.Number(s.Hidden())
			if dialog {
				return ui.Status(ui.Attention, words.N(s.Hidden(), "%s more line below. Then you can answer.", "%s more lines below. Then you can answer.", n))
			}
			return ui.Status(ui.Attention, words.N(s.Hidden(), "%s more line. %s shows it, and then you can answer.", "%s more lines. %s shows them, and then you can answer.", n, event.KeyName("alt+g")))
		case !allows:
			return ui.Quiet(words.N(s.Hidden(), "%s more line below.", "%s more lines below.", words.Number(s.Hidden())))
		}
		n, key := words.Number(s.Hidden()), event.KeyName("alt+g")
		text := words.N(s.Hidden(), "%s more line. %s shows it, and then it can be allowed.", "%s more lines. %s shows them, and then it can be allowed.", n, key)
		if dialog || f.into == "" {
			text = words.N(s.Hidden(), "%s more line below. It can be allowed once you saw it.", "%s more lines below. It can be allowed once you saw them.", n)
		}
		if pressed {
			return ui.Status(ui.Failed, "Nothing was allowed. "+text)
		}
		return ui.Status(ui.Attention, text)
	}
	tall := 9
	switch {
	case dialog:
		tall = 14
	case chat.Low && f.field != nil:
		tall = 2
	case chat.Low:
		tall = 4
	}
	list := func() element.Node {
		return component.List(component.ListProps[int]{Label: f.title, Items: upTo(len(f.choices)), ItemKey: strconv.Itoa, ItemText: func(i int) string { return f.choices[i].label },
			OnActivate: func(e component.Entry[int]) { act(f.choices[e.Item])() },
			FlexShrink: style.Off, MaxHeight: style.Cells(tall),
			Render: func(e component.Entry[int]) element.Node {
				k := f.choices[e.Item]
				var about, mark element.Node
				text, _ := short(k.label, longest)
				label := style.Style{TextWrap: style.WrapWord, MinWidth: style.Zero, FlexGrow: 1, FlexBasis: style.Zero}
				if k.about != "" {
					label = style.Style{TextWrap: style.WrapWord, MinWidth: style.Zero}
					about = ui.Quiet(k.about, style.Style{TextWrap: style.WrapWord, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero})
				}
				if k.pick {
					mark = component.Text(box(k.picked), style.Style{FlexShrink: style.Off})
				}
				return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero},
					ui.Quiet(keyName(keys(e.Item)), style.Style{Width: 5, FlexShrink: style.Off}), mark, component.Text(text, label), about)
			}})
	}
	var offer element.Node
	switch {
	case !f.rows || f.fold && chat.Low:
		offer = component.Col(component.Props{}, f.field, buttons(chat.Low, !dialog || f.field != nil, append(answers, more...)))
	default:
		var further element.Node
		if n := len(f.choices) - tall; n > 0 {
			further = ui.Quiet(words.N(n, "%s more choice further down the list.", "%s more choices further down the list.", words.Number(n)))
		}
		offer = component.Col(component.Props{}, list(), further, f.field, buttons(chat.Low, !dialog || f.field != nil, more))
	}

	if dialog {
		gap := style.Cells(1)
		if chat.Low {
			gap = style.Zero
		}
		reads := (f.field == nil || f.secret != nil) && (f.over || f.read || f.extra == nil || slip.Hidden() > 0)
		var extra element.Node
		if f.extra != nil {
			extra = f.extra(!reads)
		}
		content := f.whole
		if content == nil {
			content = f.body
		}
		var foot element.Node
		if f.over && f.Session != "" {
			foot = component.Row(component.Props{Padding: style.Edges{Top: 1}}, ui.Button(ui.Can("Open the conversation", "", func() { f.enter(false); nav.Chat(f.Profile, f.Session) }), false))
		}
		title := f.title
		if f.where != "" {
			title += " (" + reveal(f.where) + ")"
		}
		sheet := ui.Dialog(component.DialogProps{Key: "whole", Ref: panel, Label: title, Width: style.Clamp(40, style.Full-4, 120),
			Title: title, Footer: foot, Open: state.Bind(true, func(bool) { f.enter(false) })},
			component.Col(component.Props{Gap: gap, MinHeight: style.Zero}, listens, left(f.Request),
				component.ScrollView(component.ScrollViewProps{Ref: whole, Label: "What it is about", AutoFocus: reads,
					MinHeight: 3, FlexShrink: style.On}, content...),
				notes(full), extra, offer, ui.Outcome(f.give)))
		if f.over {
			return sheet
		}
		// What stands above the message field stays as it was, without a second set of controls.
		return element.Fragment(component.Row(component.Props{Ref: host, Gap: 1}, ui.Mark(f.mark), component.Text(f.title, ui.Line)), sheet)
	}

	// The transcript keeps 8 rows, and the message field with what belongs to it takes about 6. The first line, the note and the answers
	// take 4 here, and the choices in rows as many as there are.
	room := chat.Rows - 8 - 6 - 4
	if f.rows && !(f.fold && chat.Low) {
		room -= min(len(f.choices), tall)
	}
	room = min(max(room, 3), 12)
	count := ""
	if f.count > 1 {
		count = fmt.Sprintf("1 of %d", f.count)
	}
	var first, mark element.Node
	if f.title == "" {
		mark = ui.Mark(f.mark)
	} else {
		first = component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Mark(f.mark), ui.Title(f.title, ui.Line, style.Style{FlexShrink: style.On, MinWidth: style.Zero}),
			ui.Quiet(strings.Join(slices.DeleteFunc([]string{f.quiet, reveal(f.where), count}, func(s string) bool { return s == "" }), ", "), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}),
			left(f.Request))
	}
	inset := style.Edges{Left: 2}
	if f.title == "" {
		inset = style.Edges{}
	}
	return component.Col(component.Props{Ref: host, Role: "group", Label: f.title, FlexShrink: style.Off, OnKeyDown: func(ev *event.KeyEvent) {
		if ev.Matches("esc") && !ev.DefaultPrevented() {
			ev.PreventDefault()
			ev.StopPropagation()
			f.enter(false)
		}
	}},
		listens, first,
		component.Row(component.Props{Gap: 1, Padding: inset, FlexShrink: style.Off}, mark,
			component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				component.ScrollView(component.ScrollViewProps{Ref: body, Label: "What it is about", MaxHeight: style.Cells(room), FlexShrink: style.Off}, f.body...),
				notes(slip), offer, ui.Outcome(f.give))))
})

// inFull shows all of a text at a width that reads well, however long its words are.
var inFull = style.Style{TextWrap: style.WrapWord, MaxWidth: 88}

// longest is how many characters of a choice its button or its row shows. What is longer is in the body too.
const longest = 60

// short cuts a text to most characters, and reports whether it did.
func short(text string, most int) (string, bool) {
	all := []rune(text)
	if len(all) <= most {
		return text, false
	}
	return string(all[:most-3]) + "...", true
}

// longer returns the choices whose rows and buttons cut them, in full and with their numbers.
func longer(all []choice) []element.Node {
	var nodes []element.Node
	for i, k := range all {
		if _, long := short(k.label, longest); long {
			nodes = append(nodes, component.Text(fmt.Sprintf("%d. %s", i+1, k.label), inFull))
		}
	}
	return nodes
}

func upTo(n int) []int {
	all := make([]int, n)
	for i := range all {
		all[i] = i
	}
	return all
}

func box(on bool) string {
	if on {
		return "[x]"
	}
	return "[ ]"
}

func keyName(key string) string {
	if key == "" {
		return ""
	}
	return event.KeyName(key)
}

// buttons shows commands in rows that wrap. In a window with few rows every row counts, so they stand without room between them and without
// a surface, which would run into that of the row below. Elsewhere air sets them off from what stands above.
func buttons(low, air bool, all []ui.Command) element.Node {
	if len(all) == 0 {
		return nil
	}
	if low {
		return component.Row(component.Props{ColumnGap: 3, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off},
			element.Each(all, func(k ui.Command) string { return strings.Join(k.Keys, " ") + k.Label }, func(_ int, k ui.Command) element.Node { return plain(k) }))
	}
	above := style.Edges{}
	if air {
		above.Top = 1
	}
	return component.Row(component.Props{Gap: 1, FlexWrap: style.On, FlexShrink: style.Off, Padding: above},
		element.Each(all, func(k ui.Command) string { return strings.Join(k.Keys, " ") + k.Label }, func(_ int, k ui.Command) element.Node { return ui.Button(k, false) }))
}

// plain is a command as a button that is text alone.
func plain(k ui.Command) element.Node {
	var key element.Node
	if len(k.Keys) > 0 {
		key = component.Text(event.KeyName(k.Keys[0]), style.Style{Attrs: style.Dim, TextWrap: style.WrapNone})
	}
	return component.Button(component.ButtonProps{Props: component.Props{Label: k.Label, Disabled: k.Disabled, State: style.Busy.If(k.Busy), Tooltip: k.Description, FlexShrink: style.Off,
		Padding: style.XY(0, 0), Border: style.Border{Frame: style.FrameNone}, Surface: style.Surface{Material: style.Plain}, OnClick: func(*event.MouseEvent) { k.Run() }}}, key)
}

// top returns the page a host stands on, or the outermost host around it.
func top(host *element.Host) *element.Host {
	for host != nil {
		up := host.Parent()
		if up == nil || strings.HasPrefix(host.ID(), "page-") {
			return host
		}
		host = up
	}
	return nil
}

// left counts down to when a request stops waiting, and says what happens then.
func left(r link.Request) element.Node {
	if r.Deadline.IsZero() {
		return nil
	}
	words := "ends in"
	switch {
	case r.Approval != nil:
		words = "denied in"
	case r.Secret != nil:
		words = "skipped in"
	case r.Connection != nil:
		words = "goes on without it in"
	}
	return countdown(ending{words, r.Deadline})
}

type ending struct {
	words string
	at    time.Time
}

var countdown = component.New(func(c *state.Ctx, e ending) element.Node {
	now, tick := state.UseState(c, time.Now())
	state.UseInterval(c, time.Second, func() { tick(time.Now()) })
	over := max(e.at.Sub(now), 0).Round(time.Second)
	t := state.Use(c, app.Theme)
	look := style.Style{FG: t.FGSecondary, FlexShrink: style.Off, TextWrap: style.WrapNone}
	if over < time.Minute {
		look.FG = t.Warning
	}
	return component.Text(fmt.Sprintf("%s %d:%02d", e.words, int(over.Minutes()), int(over.Seconds())%60), look)
})
