package signin

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// Props configures a [Panel].
type Props struct {
	Profile string                // The profile that signs in, empty for the one around the panel ([In]), which is the window's at first.
	Subject icebath.SignInSubject // What to sign in to. With an account it is that account that is signed in to again.
	Done    func(signed *icebath.SignedIn)

	Kinds    []signinv1.MethodKind // Only ways of these kinds, such as keys alone. Empty offers every way.
	Settings map[string]string     // Settings of the sign-in by name, such as the address of a server a provider is added for.
	Draft    string                // The subject's settings that are not saved yet, as a JSON object, for a subject that takes them.
	Back     func()                // Leaves the sign-in, for a panel that is one step of something larger. Nil shows no way back.
	Instead  []ui.Command          // What the person can do in place of signing in, listed above the ways.
}

// Panel is a whole sign-in where it is put. The sign-in stops when the panel leaves the screen.
func Panel(p Props) element.Node {
	if p.Profile != "" {
		return In(p.Profile, panel(p))
	}
	return panel(p)
}

var panel = component.New(func(c *state.Ctx, p Props) element.Node {
	profile := Within(c)
	return Steady(profile+"/"+p.Subject.Kind+"/"+p.Subject.Name+"/"+p.Subject.Account, Load(c, profile, p.Subject, false), func(s *signinv1.SignIn) element.Node { return signing(signingProps{p, s}) })
})

type signingProps struct {
	Props
	what *signinv1.SignIn
}

// signing is the sign-in to one subject: choosing a way, then the way itself.
var signing = component.New(func(c *state.Ctx, p signingProps) element.Node {
	l := state.Use(c, link.Current)
	f := state.UseMemo(c, func() *flow { return newFlow(l.Browse) }, state.On(l))
	picked, pick := state.UseState[*signinv1.Method](c, nil)
	profile := Within(c)
	last, keep := state.UseState(c, attempt{})
	run := link.Task(c, link.Job[attempt, struct{}]{Name: "Sign-in", Inline: true,
		Run: func(ctx context.Context, w *icebath.Client, a attempt, _ func(struct{})) (link.Outcome, error) {
			return f.run(ctx, w, a, p.Done)
		}})
	state.UseEffect(c, func() state.Cleanup { return run.Cancel }, state.OnMount)
	start := func(a attempt) { keep(a); run.Run(a) }

	ways := make([]*signinv1.Method, 0, len(p.what.GetMethods()))
	for _, m := range p.what.GetMethods() {
		if len(p.Kinds) == 0 || slices.Contains(p.Kinds, m.GetKind()) {
			ways = append(ways, m)
		}
	}
	first := func(m *signinv1.Method, title string) attempt {
		return attempt{profile: profile, subject: p.Subject, method: m.GetName(), title: title, settings: maps.Clone(p.Settings), draft: p.Draft}
	}
	leave := func() {
		run.Cancel()
		f.now.Set(view{})
		pick(nil)
	}
	switch now := state.Use(c, f.now); {
	case picked == nil:
		return choosing(choosingProps{signingProps: p, ways: ways, pick: func(m *signinv1.Method) {
			if pick(m); !m.GetNeedsName() {
				start(first(m, ""))
			}
		}})
	case picked.GetNeedsName() && last.method == "":
		return naming(namingProps{way: picked, back: leave, name: func(title string) { start(first(picked, title)) }})
	default:
		return running(runningProps{view: now, way: picked, pending: run.Pending(), more: len(ways)+len(p.Instead) > 1, last: last, start: start, back: func() {
			keep(attempt{})
			if leave(); len(ways)+len(p.Instead) == 1 && p.Back != nil {
				p.Back()
			}
		}})
	}
})

type choosingProps struct {
	signingProps
	ways []*signinv1.Method
	pick func(*signinv1.Method)
}

// choosing lists the ways to sign in, in the server's order and words.
var choosing = component.New(func(c *state.Ctx, p choosingProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	profile := Within(c)
	far := state.Use(c, state.Use(c, link.Current).Server()).Remote()
	outside, tell := state.UseState[*signinv1.Method](c, nil)
	stop := link.Do(c, link.Act[string]{Name: "Stop the other sign-in", Inline: true, Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		_, err := signinv1connect.NewSignInServiceClient(conn).Cancel(ctx, &signinv1.CancelRequest{Profile: profile, Id: id})
		return link.Did("The other sign-in is stopped."), err
	}})

	type row struct {
		way     *signinv1.Method
		instead int
	}
	var rows []row
	for i := range p.Instead {
		rows = append(rows, row{instead: i})
	}
	for _, m := range p.ways {
		rows = append(rows, row{way: m})
	}
	keyOf := func(r row) string {
		if r.way == nil {
			return "instead:" + p.Instead[r.instead].Label
		}
		return r.way.GetName()
	}
	ui.UseArrival(c, func() ui.Target { return list.Current })

	var notes []element.Node
	if here := state.Use(c, state.Use(c, link.Current).Server()); profile != "" && profile != here.Profile {
		notes = append(notes, ui.Quiet("This signs in the profile "+profile+", not the one this window shows.", ui.Prose))
	}
	if p.what.GetUnready() != "" {
		notes = append(notes, ui.Status(ui.Attention, p.what.GetUnready()))
	}
	switch p.what.GetState() {
	case signinv1.State_STATE_REVOKED, signinv1.State_STATE_CHANGED:
		mark, word := State(p.what)
		notes = append(notes, ui.Status(mark, strings.TrimSpace(word+". "+p.what.GetDetail())))
	case signinv1.State_STATE_SIGNED_IN:
		if p.what.GetIdentity() != "" {
			notes = append(notes, ui.Status(ui.Good, "Signed in as "+p.what.GetIdentity()))
		}
	}
	if out, over := stop.Outcome(); p.what.GetFlow() != "" && !(over && out.OK()) {
		notes = append(notes, component.Row(component.Props{Gap: 2}, ui.Status(ui.Working, "Another sign-in to this runs. Starting one here ends it."),
			ui.Button(ui.Do("Stop it", "x", stop, p.what.GetFlow()), false)))
	}
	if outside != nil {
		notes = append(notes, component.Col(component.Props{}, ui.Heading(outside.GetTitle()), component.Text(outside.GetElsewhere(), ui.Prose)))
	}
	if len(rows) == 0 {
		notes = append(notes, ui.Status(ui.Attention, "The server offers no way to sign in to "+p.what.GetTitle()+"."))
	}
	var ways element.Node
	if len(rows) > 0 {
		ways = component.List(component.ListProps[row]{Collection: component.Collection[row]{
			Props: component.Props{Label: "Ways to sign in", MinHeight: style.Cells(min(len(rows)*2, 6))},
			Ref:   list, Items: rows, Selected: state.Default(keyOf(rows[0])), ItemKey: keyOf,
			ItemText: func(r row) string {
				if r.way == nil {
					return p.Instead[r.instead].Label
				}
				return r.way.GetTitle()
			},
			OnActivate: func(e component.Entry[row]) {
				switch {
				case e.Item.way == nil:
					p.Instead[e.Item.instead].Run()
				case e.Item.way.GetOutside():
					tell(e.Item.way)
				case p.what.GetUnready() == "":
					p.pick(e.Item.way)
				}
			}},
			RowHeight: func(row, int) int { return 2 },
			Render: func(e component.Entry[row]) element.Node {
				if e.Item.way == nil {
					k := p.Instead[e.Item.instead]
					if k.Busy {
						return ui.Status(ui.Working, k.Label)
					}
					return way(k.Label, k.Description)
				}
				return way(e.Item.way.GetTitle(), about(e.Item.way, far))
			}})
	}
	var above element.Node
	if len(notes) > 0 {
		above = component.Col(component.Props{FlexShrink: style.Off}, notes...)
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, above, ways, ui.Outcome(stop), back(p.Back))
})

// way draws one way to sign in: its title, and what it does under it.
func way(title, about string) element.Node {
	var under element.Node
	if about != "" {
		under = ui.Quiet(about, ui.Line)
	}
	return component.Col(component.Props{MinWidth: style.Zero, FlexGrow: 1}, component.Text(title, ui.Line), under)
}

// about describes a way in the server's words, with what a person has to know before they start it.
func about(m *signinv1.Method, far bool) string {
	parts := []string{strings.TrimSuffix(m.GetAbout(), ".")}
	if m.GetReadsComputer() && far {
		parts = append(parts, "It uses the server's computer, not this one")
	}
	if m.GetOutside() {
		parts = append(parts, "You do this outside icebath")
	}
	for _, name := range slices.Sorted(maps.Keys(m.GetShared())) {
		parts = append(parts, name+" is "+m.GetShared()[name])
	}
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	return strings.Join(parts, ". ")
}

func back(do func()) element.Node {
	if do == nil {
		return nil
	}
	return ui.Buttons(false, ui.Can("Back", "", do))
}

type namingProps struct {
	way  *signinv1.Method
	name func(string)
	back func()
}

// naming asks what to call another account of a subject that has one connected this way already.
var naming = component.New(func(c *state.Ctx, p namingProps) element.Node {
	title, set := state.UseState(c, "")
	return component.Col(component.Props{Gap: 1}, ui.Heading(p.way.GetTitle()),
		field(fieldProps{label: "Name for the new account", hint: "You have an account connected this way. Leave it empty and the server names this one.",
			value: state.Bind(title, set), send: func() { p.name(strings.TrimSpace(title)) }}),
		ui.Buttons(false, ui.Can("Go on", "", func() { p.name(strings.TrimSpace(title)) }), ui.Can("Back", "", p.back)))
})

type runningProps struct {
	view
	way     *signinv1.Method
	pending bool
	more    bool // There are other ways to go back to.
	last    attempt
	start   func(attempt)
	back    func()
}

// running shows what a sign-in says and asks, and how it failed.
var running = component.New(func(c *state.Ctx, p runningProps) element.Node {
	again := p.last
	again.replay = nil
	retry := ui.Can("Try again", "", func() { p.start(again) })
	leave := ui.Can(map[bool]string{true: "Another way", false: "Back"}[p.more], "", p.back)
	if p.failed == nil {
		elsewhere := again
		elsewhere.away = true
		var commands []ui.Command
		if p.link != "" && p.code == "" && !p.last.away && !icebath.RemoteShell() {
			commands = append(commands, ui.Can("My browser is on another computer", "", func() { p.back(); p.start(elsewhere) }))
		}
		leave.Label = "Cancel"
		return moment(p.way, bodyProps{view: p.view, more: append(commands, leave)})
	}
	// A question the person just answered comes back with why the answer did not do and with what they typed.
	if p.asked != nil && len(p.given) > 0 && p.kind() != signinv1.Failure_FAILURE_REPLACED {
		asked, failed := *p.asked, *p.failed
		asked.answer = func(text string) {
			a := again
			a.replay = append(slices.Clone(p.given[:len(p.given)-1]), reply{asked.Text, text})
			p.start(a)
		}
		shown := p.view
		shown.asked = &asked
		return moment(p.way, bodyProps{view: shown, refused: &failed, more: []ui.Command{leave}})
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Heading(p.way.GetTitle()),
		over(overProps{outcome: p.failed.Outcome, word: endings[p.kind()], commands: []ui.Command{retry, leave}}))
})

func (v view) kind() signinv1.Failure { return v.failed.kind }

// endings head a failure whose reason alone does not say what kind of end it was.
var endings = map[signinv1.Failure]string{
	signinv1.Failure_FAILURE_EXPIRED:     "It took too long",
	signinv1.Failure_FAILURE_UNREACHABLE: "The sign-in service did not answer",
	signinv1.Failure_FAILURE_REPLACED:    "Another sign-in took over",
	signinv1.Failure_FAILURE_UNSAVED:     "The sign-in worked, but the server could not save it",
	signinv1.Failure_FAILURE_EMPTY:       "The sign-in ended without an account",
	signinv1.Failure_FAILURE_CANCELLED:   "The sign-in was cancelled",
}

type overProps struct {
	outcome  link.Outcome
	word     string
	commands []ui.Command
}

// over shows why a sign-in ended and what to do next, with the keyboard on trying again.
var over = component.New(func(c *state.Ctx, p overProps) element.Node {
	said := p.outcome.Said
	if p.word != "" {
		said = p.word + ". " + said
	}
	var next element.Node
	if p.outcome.Next != "" {
		next = component.Text(p.outcome.Next, ui.Prose)
	}
	return component.Col(component.Props{Gap: 1, Role: "alert"}, ui.Status(ui.Failed, said), next,
		Buttons(false, p.commands...))
})

type bodyProps struct {
	view
	refused *failure     // Why the answer to the question was not taken.
	more    []ui.Command // What the person can do besides.
}

func step(v view) element.Node { return body(bodyProps{view: v}) }

// typed reports whether the sign-in waits for something the person types.
func (v view) typed() bool { return v.asked != nil && !v.asked.Confirm && len(v.asked.Choices) == 0 }

// moment is a moment of a sign-in under the title of its way. A small window scrolls it, and what the person can do stays in view.
func moment(way *signinv1.Method, p bodyProps) element.Node {
	var title, below element.Node
	if p.asked == nil || p.asked.Text != way.GetTitle() {
		title = ui.Heading(way.GetTitle(), style.Style{FlexShrink: style.Off})
	}
	if !p.typed() {
		below = ui.Buttons(false, p.more...)
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, title,
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Label: way.GetTitle(), MinHeight: style.Zero}}, body(p)), below)
}

// body shows one moment of a sign-in: what it says, its link and code, its question, and the paste when the browser cannot come back.
var body = component.New(func(c *state.Ctx, p bodyProps) element.Node {
	var parts []element.Node
	if len(p.lines) > 0 {
		lines := make([]element.Node, len(p.lines))
		for i, line := range p.lines {
			lines[i] = component.Text(line, ui.Prose)
		}
		parts = append(parts, component.Col(component.Props{FlexShrink: style.Off}, lines...))
	}
	if p.link != "" || p.code != "" {
		parts = append(parts, address(p.view))
	}
	if p.asked != nil {
		parts = append(parts, question(questionProps{asked: *p.asked, refused: p.refused, more: p.more}).Key(p.asked.Text))
	}
	if p.paste != nil && !p.returned {
		parts = append(parts, paste(*p.paste))
	}
	if p.refused == nil && open(p.asked) == nil {
		waiting := "Starting the sign-in"
		switch {
		case p.asked != nil:
			waiting = "Checking your answer"
		case p.returned:
			waiting = "Finishing the sign-in"
		case p.link != "":
			waiting = "Waiting for you to finish in the browser"
		}
		parts = append(parts, component.Row(component.Props{Gap: 2}, ui.Status(ui.Working, waiting), waited(p.began)))
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, parts...)
})

// address shows the link to open and the code to enter there.
var address = component.New(func(c *state.Ctx, v view) element.Node {
	theme, program, l := state.Use(c, app.Theme), state.Use(c, app.Current), state.Use(c, link.Current)
	copying := func(what, text string) func() {
		return func() {
			if err := program.Clipboard().Write(text); err != nil {
				l.Tell(link.Notice{ID: "copy", Tone: link.Warned, Title: "Not copied", Body: "The terminal does not let programs use the clipboard. Select the text instead."})
				return
			}
			l.Tell(link.Notice{ID: "copy", Title: "Copied", Body: "The " + what + " is on the clipboard."})
		}
	}
	var commands []ui.Command
	var code, where, opened element.Node
	if v.code != "" {
		code = component.Row(component.Props{Gap: 2, AlignItems: style.Center}, ui.Quiet("Enter this code there"),
			component.Text(v.code, style.Style{FG: theme.Primary, Attrs: style.Bold}))
		commands = append(commands, ui.Can("Copy the code", "c", copying("code", v.code)))
	}
	if v.link != "" {
		where = component.RichText(component.Props{TextWrap: style.WrapChar, Label: "Sign-in link"}, text.Span{Text: v.link, Ink: style.Ink{FG: theme.Primary, Underline: style.UnderlineSingle, Link: v.link}})
		commands = append(commands, ui.Can("Copy the link", "y", copying("link", v.link)))
	}
	switch {
	case v.unopened:
		opened = ui.Status(ui.Attention, v.opened)
	case v.opened != "":
		opened = ui.Status(ui.Good, v.opened)
	case v.link != "":
		opened = ui.Quiet("Open this link in a browser")
	}
	ui.UseCommands(c, commands...)
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, component.Col(component.Props{}, opened, where), code, Buttons(false, commands...))
})

// longest is the longest question that fits the label of a field in the smallest window.
const longest = 60

type questionProps struct {
	asked
	refused *failure
	more    []ui.Command
}

// question asks one question of a sign-in. It keeps what the person typed while the server looks at it and after the server refused it.
var question = component.New(func(c *state.Ctx, p questionProps) element.Node {
	typed, set := state.UseState(c, "")
	picked, pick := state.UseState(c, "")
	seen, see := state.UseState[*failure](c, nil) // The refusal the person already typed over.
	busy := p.answer == nil
	send := func(text string) {
		if !busy {
			p.answer(text)
		}
	}
	var refused error
	var next element.Node
	if p.refused != nil && p.refused != seen {
		refused = link.Outcome{Said: p.refused.Said}
		if p.refused.Next != "" {
			next = component.Text(p.refused.Next, ui.Prose)
		}
	}
	change := func(text string) { set(text); see(p.refused) }

	switch {
	case p.Confirm:
		done := ui.Can("Done", "", func() { send("") })
		done.Busy = busy
		return component.Col(component.Props{Gap: 1}, component.Text(p.Text, ui.Prose), problem(refused), next, Buttons(true, done))
	case len(p.Choices) > 0:
		options := make([]component.Choice[string], len(p.Choices))
		for i, choice := range p.Choices {
			options[i] = component.Choice[string]{Item: component.Item{ID: choice.Value, Label: choice.Title, Description: choice.About}, Value: choice.Value}
			if options[i].Label == "" {
				options[i].Label = choice.Value
			}
		}
		var other element.Node
		if p.Other {
			other = field(fieldProps{label: "Or type another answer", secret: p.Secret, value: state.Bind(typed, change), busy: busy, later: true, send: func() { send(typed) }})
		}
		return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, component.Text(p.Text, ui.Prose), problem(refused), next,
			choices(choicesProps{options: options, picked: picked, busy: busy, pick: func(value string) { pick(value); send(value) }}), other)
	}
	hint := ""
	if p.File {
		hint = "The path of a file on this computer or on the server's. Its contents are never shown."
	}
	answer := func() { send(typed) }
	// A label is one line, so a longer question stands above its field.
	label, asks := p.Text, element.Node(nil)
	if len(p.Text) > longest {
		label, asks = map[bool]string{true: "File", false: "Answer"}[p.File], component.Text(p.Text, ui.Prose)
	}
	return component.Col(component.Props{Gap: 1}, asks, field(fieldProps{label: label, hint: hint, secret: p.Secret, value: state.Bind(typed, change), busy: busy, err: refused, send: answer}), next,
		ui.Buttons(true, append([]ui.Command{sending(p, answer)}, p.more...)...))
})

func sending(p questionProps, answer func()) ui.Command {
	k := ui.Can("Go on", "enter", answer)
	k.Busy = p.answer == nil
	return k
}

// problem shows why an answer that is not typed was refused.
func problem(err error) element.Node {
	if err == nil {
		return nil
	}
	return ui.Status(ui.Failed, link.Sentence(err))
}

type choicesProps struct {
	options []component.Choice[string]
	picked  string
	busy    bool
	pick    func(string)
}

// choices lists the answers to pick from. Enter takes the one that is marked.
var choices = component.New(func(c *state.Ctx, p choicesProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	return component.List(component.ListProps[component.Choice[string]]{Collection: component.Collection[component.Choice[string]]{
		Props: component.Props{Label: "Answers", MinHeight: style.Cells(min(len(p.options), 5))}, Ref: list, Items: p.options, Selected: state.Default(p.options[0].ID),
		ItemKey: func(o component.Choice[string]) string { return o.ID }, ItemText: func(o component.Choice[string]) string { return o.Label },
		OnActivate: func(e component.Entry[component.Choice[string]]) {
			if !p.busy {
				p.pick(e.Item.Value)
			}
		}},
		Render: func(e component.Entry[component.Choice[string]]) element.Node {
			if p.busy && p.picked == e.Item.Value {
				return ui.Status(ui.Working, e.Item.Label)
			}
			return way(e.Item.Label, e.Item.Description)
		}})
})

type buttonsProps struct {
	solid    bool
	commands []ui.Command
}

// Buttons is a row of buttons that takes the keyboard as it appears, for a step whose next move is one of them.
func Buttons(solid bool, commands ...ui.Command) element.Node {
	if len(commands) == 0 {
		return nil
	}
	return buttons(buttonsProps{solid, commands})
}

var buttons = component.New(func(c *state.Ctx, p buttonsProps) element.Node {
	inside, row := state.UseRef(c, element.FragmentHandle{}), state.UseRef[*element.Host](c, nil)
	ui.UseArrival(c, func() ui.Target { return within{inside.Current, row.Current} })
	return component.Row(component.Props{Ref: row, FlexShrink: style.Off}, element.FragmentWithRef(inside, ui.Buttons(p.solid, p.commands...)))
})

// within puts the focus on the first control inside a row. The row itself still tells that it had the focus once the controls are gone.
type within struct {
	inside element.FragmentHandle
	row    *element.Host
}

func (w within) Focus()             { w.inside.Focus() }
func (w within) State() style.State { return w.row.State() }

type fieldProps struct {
	label, hint string
	secret      bool
	busy        bool
	later       bool // Another control has the keyboard first.
	err         error
	again       bool // What was typed was refused, and the reason stands elsewhere.
	value       state.Binding[string]
	send        func()
}

// field is one line to type an answer in. It takes the keyboard when it appears.
var field = component.New(func(c *state.Ctx, p fieldProps) element.Node {
	input := state.UseRef(c, component.TextHandle{})
	ui.UseArrival(c, func() ui.Target {
		if p.later {
			return nowhere{}
		}
		return input.Current
	})
	// What the server refused is selected, so typing replaces it and an arrow key goes on editing it.
	state.UseEffect(c, func() state.Cleanup {
		if p.err != nil || p.again {
			input.Current.Select(0, len(p.value.Get()))
		}
		return nil
	}, state.On(p.err != nil || p.again))
	props := component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: p.label}, Value: p.value,
		Hint: p.hint, Err: p.err, ReadOnly: p.busy}, Ref: input, OnSubmit: func(string) { p.send() }}}
	if p.secret {
		props.Mask = '•'
	}
	return component.Input(props)
})

// paste takes the address the browser ended on.
var paste = component.New(func(c *state.Ctx, p pasting) element.Node {
	typed, set := state.UseState(c, "")
	label, hint := "Paste the address the browser ended on", "That page may not load. Copy its whole address all the same."
	if !p.Needed {
		label, hint = "If that page did not load, paste its address here", ""
	}
	var refused error
	if p.Refused != "" && !p.busy {
		refused = link.Outcome{Said: p.Refused}
	}
	// The reason stands above the field, which a small window keeps in view.
	return component.Col(component.Props{}, problem(refused), field(fieldProps{label: label, hint: hint, busy: p.busy, later: !p.Needed, again: refused != nil, value: state.Bind(typed, set), send: func() {
		if strings.TrimSpace(typed) != "" && !p.busy {
			p.answer(typed)
		}
	}}))
})

// FollowProps configures a [Follow].
type FollowProps struct {
	Profile string         // The profile the work signs in, empty for the one around it ([In]).
	Step    *signinv1.Step // The newest step of the sign-in, as the work that began it sent it.
}

// Follow does this client's part of a sign-in that other work began: it shows and opens the link, and catches the browser's return or
// takes the address the person pastes. It stops when it leaves the screen, which leaves the sign-in itself as it is.
var Follow = component.New(func(c *state.Ctx, p FollowProps) element.Node {
	profile := cmp.Or(p.Profile, Within(c))
	l := state.Use(c, link.Current)
	f := state.UseMemo(c, func() *flow { return newFlow(l.Browse) }, state.On(l))
	follow := link.Task(c, link.Job[*signinv1.Step, struct{}]{Name: "Sign-in", Inline: true,
		Run: func(ctx context.Context, w *icebath.Client, s *signinv1.Step, _ func(struct{})) (link.Outcome, error) {
			f.change(func(v *view) { v.began = time.Now() })
			opts := f.options(false)
			opts.Profile = link.In(ctx, profile)
			err := w.FollowSignIn(ctx, s, opts)
			if ctx.Err() != nil {
				return link.Outcome{Tone: link.Note, Err: context.Canceled}, nil
			}
			return link.Outcome{}, err
		}})
	state.UseEffect(c, func() state.Cleanup {
		follow.Run(p.Step)
		return follow.Cancel
	}, state.On(p.Step.GetId(), p.Step.GetLink(), p.Step.GetRedirect()))
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, step(state.Use(c, f.now)), ui.Outcome(follow))
})

// nowhere is a target for a field that leaves the keyboard where it is.
type nowhere struct{}

func (nowhere) Focus()             {}
func (nowhere) State() style.State { return 0 }
