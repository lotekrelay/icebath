package shell

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// ask returns what a request asks, on one line.
func ask(r link.Request) string {
	text := ""
	switch {
	case r.Approval != nil:
		text = "Allow " + cmp.Or(r.Approval.GetTitle(), r.Approval.GetCommand(), r.Approval.GetReason())
	case r.Questions != nil:
		text = "Answer " + cmp.Or(r.Questions.GetFrom(), "the agent")
		if all := r.Questions.GetQuestions(); len(all) > 0 {
			text += ": " + all[0].GetText()
		}
	case r.Account != nil:
		text = r.Account.GetProviderTitle() + " account ran out"
	case r.Sudo != nil:
		text = "Password for sudo: " + r.Sudo.GetCommand()
	case r.Secret != nil:
		text = r.Secret.GetSkill() + " needs " + r.Secret.GetVariable()
	case r.Code != nil:
		text = "One-time code from " + r.Code.GetSite()
	case r.Connection != nil:
		text = "Connect " + strings.Join(names(r.Connection.GetTargets()), ", ")
	case r.Device != nil:
		text = "Use this computer: " + r.Device.Summary
	}
	return strings.Join(strings.Fields(text), " ")
}

func names(targets []*mcpv1.Target) []string {
	all := make([]string, len(targets))
	for i, target := range targets {
		all[i] = target.GetName()
	}
	return all
}

// ask opens a request over the page, or moves on to the next one while one is open. Only the person opens it: a request that arrives
// changes the header and nothing else.
func (w *window) ask(key string) {
	var keys []string
	for _, a := range w.program.Read(w.link.Asked()) {
		if a.Late {
			keys = append(keys, questionKey(a))
		}
	}
	for _, r := range w.program.Read(w.link.Waiting()) {
		keys = append(keys, r.Key)
	}
	if len(keys) == 0 {
		w.link.Tell(link.Notice{ID: "requests", Tone: link.Note, Title: "Nothing waits for you"})
		return
	}
	if key == "" {
		key = keys[(slices.Index(keys, w.open.Get().request)+1)%len(keys)]
	}
	w.open.Set(overlays{request: key})
}

// requests shows the request that is open. Once it is settled the next one takes its place, and the dialog closes after the last.
var requests = component.New(func(c *state.Ctx, w *window) element.Node {
	waiting := state.Use(c, w.link.Waiting())
	open := state.Use(c, w.open).request
	at := slices.IndexFunc(waiting, func(r link.Request) bool { return r.Key == open })
	gone := open != "" && at < 0 && !strings.HasPrefix(open, "question:")
	state.UseLayoutEffect(c, func() state.Cleanup {
		if gone {
			next := ""
			if len(waiting) > 0 {
				next = waiting[0].Key
			}
			w.open.Update(func(o overlays) overlays { o.request = next; return o })
		}
		return nil
	}, state.On(gone, len(waiting)))
	if at < 0 {
		return nil
	}
	r := waiting[at]
	title := title(r)
	if len(waiting) > 1 {
		title = fmt.Sprintf("%s (%d of %d, %s for the next)", title, at+1, len(waiting), "Alt+R")
	}
	var chat element.Node
	if r.Session != "" && w.registry.console != nil {
		chat = component.Row(component.Props{Padding: style.Edges{Top: 1}}, ui.Button(ui.Can("Open the chat", "", func() { Nav{w}.Chat(r.Profile, r.Session) }), false))
	}
	return ui.Dialog(component.DialogProps{Key: "request", Title: title, Width: style.Clamp(40, style.Full-4, 100), Footer: chat,
		Open: state.Bind(true, func(bool) { w.open.Set(overlays{}) })}, holder(r))
})

// holder has the focus while a decision shows, so Enter answers nothing until the person moves to a button or presses its letter. A
// request that asks for text gives the focus to its field.
func holder(r link.Request) element.Node {
	decides := r.Approval != nil || r.Device != nil || r.Sudo != nil
	return component.Col(component.Props{Key: r.Key, Label: title(r), Role: "group", Focusable: decides, AutoFocus: decides, TabIndex: -1, MinHeight: style.Zero}, element.Provide(inDialog, true, Request(r)))
}

func title(r link.Request) string {
	switch {
	case r.Approval != nil:
		return cmp.Or(r.Approval.GetTitle(), "Allow this?")
	case r.Questions != nil:
		return cmp.Or(r.Questions.GetFrom(), "The agent") + " asks"
	case r.Account != nil:
		return r.Account.GetProviderTitle() + " account ran out"
	case r.Sudo != nil:
		return "Password for sudo"
	case r.Secret != nil:
		return "A value for " + r.Secret.GetSkill()
	case r.Code != nil:
		return "One-time code from " + r.Code.GetSite()
	case r.Connection != nil:
		return "Connect for the agent"
	}
	return "Allow this on your computer?"
}

// reply is an answer to a request: the call that gives it.
type reply func(ctx context.Context, conn link.Conn) (link.Outcome, error)

// Request draws a request that waits for the person with everything they need to answer it. The window shows it in a dialog, and the
// conversation can show it in place. It never takes the focus by itself.
func Request(r link.Request) element.Node { return card(r).Key(r.Key) }

var card = component.New(func(c *state.Ctx, r link.Request) element.Node {
	give := link.Do(c, link.Act[reply]{Name: title(r), Inline: true, Call: func(ctx context.Context, conn link.Conn, answer reply) (link.Outcome, error) {
		return answer(ctx, conn)
	}})
	var body element.Node
	switch {
	case r.Approval != nil:
		body = approval(answering[*agentv1.Approval]{r, r.Approval, give})
	case r.Questions != nil:
		body = questions(answering[*agentv1.Questions]{r, r.Questions, give})
	case r.Account != nil:
		body = account(answering[*agentv1.AccountExhausted]{r, r.Account, give})
	case r.Sudo != nil:
		body = password(answering[*terminalv1.SudoAsk]{r, r.Sudo, give})
	case r.Secret != nil:
		body = secret(secretProps{give: give, label: r.Secret.GetVariable(), yes: "Save", no: "Skip",
			about: []string{r.Secret.GetPrompt(), r.Secret.GetRequiredFor(), r.Secret.GetHelp()}, answer: func(value string) reply { return keep(r, value) }})
	case r.Code != nil:
		body = secret(secretProps{give: give, label: "Code", yes: "Send", shown: true,
			about: []string{r.Code.GetHint()}, answer: func(value string) reply { return passcode(r, value) }})
	case r.Connection != nil:
		body = connection(answering[*mcpv1.Operation]{r, r.Connection, give})
	case r.Device != nil:
		body = device(answering[*link.Device]{r, r.Device, give})
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, left(r), body, ui.Outcome(give))
})

// left counts down to when a request stops waiting.
func left(r link.Request) element.Node {
	if r.Deadline.IsZero() {
		return nil
	}
	return countdown(r.Deadline)
}

var countdown = component.New(func(c *state.Ctx, at time.Time) element.Node {
	now, tick := state.UseState(c, time.Now())
	state.UseInterval(c, time.Second, func() { tick(time.Now()) })
	words := link.Words(c)
	return ui.Quiet("Waits " + words.Span(max(at.Sub(now), 0).Round(time.Second)) + " more")
})

type answering[T any] struct {
	link.Request
	it   T
	give link.Doing[reply, struct{}]
}

// scopes are what the choices of an approval grant, with their keys.
var scopes = map[string]struct {
	scope agentv1.ApprovalScope
	key   string
}{
	"once":    {agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE, "y"},
	"session": {agentv1.ApprovalScope_APPROVAL_SCOPE_SESSION, "s"},
	"always":  {agentv1.ApprovalScope_APPROVAL_SCOPE_ALWAYS, "a"},
}

// approval shows everything an action does before it is allowed: the command, why it needs an approval, and each file it changes.
var approval = component.New(func(c *state.Ctx, p answering[*agentv1.Approval]) element.Node {
	why, explain := state.UseState(c, "")
	explaining, setExplaining := state.UseState(c, false)
	deny := func(reason string) {
		p.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).Deny(ctx, &agentv1.DenyRequest{SessionId: p.Session, Profile: p.Profile, Id: p.it.GetId(), Reason: reason})
			return settled(done.GetCount() == 0), err
		})
	}
	var commands []ui.Command
	grants := map[string]bool{}
	for _, choice := range p.it.GetChoices() {
		if choice.GetValue() == "deny" {
			commands = append(commands, ui.Can(choice.GetLabel(), "n", func() { deny("") }), ui.Can("Say why not", "e", func() { setExplaining(true) }))
			continue
		}
		grant, known := scopes[choice.GetValue()]
		if !known {
			continue
		}
		grants[grant.key] = true
		commands = append(commands, ui.Can(choice.GetLabel(), grant.key, func() {
			p.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
				done, err := agentv1connect.NewAgentServiceClient(conn).Approve(ctx, &agentv1.ApproveRequest{SessionId: p.Session, Profile: p.Profile, Id: p.it.GetId(), Scope: grant.scope})
				return settled(done.GetCount() == 0), err
			})
		}))
	}
	for i := range commands {
		commands[i].Busy = p.give.Pending()
	}

	var reason, danger, files, lasting element.Node
	if p.it.GetReason() != "" {
		reason = component.Text(p.it.GetReason(), ui.Prose)
	}
	if p.it.GetSmartDenied() {
		danger = ui.Status(ui.Failed, "The reviewer flagged this as dangerous.")
	}
	if len(p.it.GetEdits()) > 0 {
		files = edits(p.it.GetEdits())
	}
	if keys := p.it.GetKeys(); len(keys) > 0 {
		lasting = ui.Quiet("A lasting answer covers: "+strings.Join(keys, ", "), ui.Prose)
	}
	var command element.Node
	if p.it.GetCommand() != "" {
		command = CommandWhole(p.it.GetCommand())
	}
	var field func(ui.Seen) element.Node
	if explaining {
		field = func(ui.Seen) element.Node {
			return component.Input(component.InputProps{Label: "Tell the agent why not", AutoFocus: true, Value: state.Bind(why, explain), OnSubmit: deny})
		}
	}
	about := []string{p.Key, p.it.GetId(), p.it.GetCommand(), p.it.GetReason(), strings.Join(p.it.GetKeys(), "\n")}
	for _, edit := range p.it.GetEdits() {
		about = append(about, edit.GetPath(), edit.GetBefore(), edit.GetAfter())
	}
	return judged(judgedProps{about: strings.Join(about, "\x00"), body: []element.Node{danger, reason, command, files, lasting}, field: field, commands: commands, grants: grants})
})

// Judged is something a person allows or refuses that is no [link.Request], such as an approval a room asks for.
type Judged struct {
	// About names what is judged: the key of what asks, and every text Body shows, joined. What was on screen counts for this alone, so it
	// changes whenever Body does. Without it a card that shows something new would pass for one that was read, so [Judge] panics.
	About    string
	Body     []element.Node  // What has to be on screen, to its end, before anything is allowed. A command goes in as [CommandWhole].
	Commands []ui.Command    // The answers, each with a key or a label.
	Grants   map[string]bool // Those that allow something, by key or by label. They do nothing before all of Body was on screen.
}

// Judge draws a decision the way the window draws an approval.
func Judge(j Judged) element.Node {
	if strings.TrimSpace(j.About) == "" {
		panic("shell: a decision does not say what it is about")
	}
	for name := range j.Grants {
		if !slices.ContainsFunc(j.Commands, func(k ui.Command) bool { return k.Label == name || len(k.Keys) > 0 && k.Keys[0] == name }) {
			panic("shell: no answer of a decision is called " + name)
		}
	}
	return judged(judgedProps{about: j.About, body: j.Body, commands: j.Commands, grants: j.Grants})
}

// CommandWhole shows a command that a person decides on: all of it, with a warning where characters hide in it and those written as escapes.
func CommandWhole(command string) element.Node {
	return element.Fragment(hidden(command), code(command))
}

type judgedProps struct {
	about    string                     // What is judged: the request with all it shows. What was seen of anything else does not count.
	body     []element.Node             // What has to be seen before anything is allowed.
	field    func(ui.Seen) element.Node // What the person fills in, under the body.
	commands []ui.Command
	grants   map[string]bool // The commands that allow something, by key or by label.
	once     string          // What seeing all of it opens, "It can be allowed once you saw it." when empty.
	begins   bool            // The commands begin with what goes ahead.
}

// judged shows what an answer allows and the answers. None that allows anything works before all of the body was on screen, so nothing is
// allowed whose end the person could not see.
var judged = component.New(func(c *state.Ctx, p judgedProps) element.Node {
	view, words := state.UseRef[*element.Host](c, nil), link.Words(c)
	seen := ui.UseSeen(c, view, p.about)
	commands := slices.Clone(p.commands)
	var note element.Node
	if n := seen.Hidden(); !seen.Done() {
		for i, k := range commands {
			// What the caller switched off stays off: an answer can be off for a reason of its own, such as a value that is missing.
			commands[i].Disabled = k.Disabled || len(k.Keys) > 0 && p.grants[k.Keys[0]] || p.grants[k.Label]
		}
		if n > 0 {
			on := ui.Can("Read on", "space", func() { view.Current.ScrollTo(style.Point{Y: seen.Next()}) })
			commands = append([]ui.Command{on}, commands...)
			once := p.once
			if once == "" {
				once = words.N(n, "It can be allowed once you saw it.", "It can be allowed once you saw them.")
			}
			note = ui.Status(ui.Attention, words.N(n, "%s more line below.", "%s more lines below.", words.Number(n))+" "+once)
		}
	}
	var field element.Node
	if p.field != nil {
		field = p.field(seen)
	}
	ui.UseCommands(c, commands...)
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		component.ScrollView(component.ScrollViewProps{Ref: view, Label: "What it does", FlexShrink: style.On, MinHeight: 3}, component.Col(component.Props{Gap: 1}, p.body...)),
		note, field, ui.Buttons(p.begins && seen.Done(), commands...))
})

// code shows a command whole, with what hides in it written out.
func code(command string) element.Node {
	return component.CodeBlock(component.CodeBlockProps{Code: safetext.Reveal(command), Language: "bash", Header: ui.Quiet("Command"), TextWrap: style.WrapChar})
}

// hidden warns of characters that a person would not see in what they decide on. The server writes most of them out itself.
func hidden(texts ...string) element.Node {
	if slices.ContainsFunc(texts, func(text string) bool { return safetext.Reveal(text) != text }) {
		return ui.Status(ui.Failed, "It holds hidden characters, which show here as escapes.")
	}
	return nil
}

// edits shows each file an action changes, one below the other, so none is passed over.
func edits(all []*agentv1.Edit) element.Node {
	files := make([]element.Node, len(all))
	for i, edit := range all {
		about := "Changes"
		switch {
		case edit.Before == nil:
			about = "Creates"
		case edit.After == nil:
			about = "Deletes"
		}
		files[i] = component.Col(component.Props{Key: strconv.Itoa(i)}, component.Text(about+" "+safetext.Reveal(edit.GetPath()), style.Style{TextWrap: style.WrapChar}),
			hidden(edit.GetPath(), edit.GetBefore(), edit.GetAfter()),
			component.DiffView(component.DiffViewProps{Old: safetext.Reveal(edit.GetBefore()), New: safetext.Reveal(edit.GetAfter()), FileName: safetext.Reveal(edit.GetPath()), WordDiff: true, ContextLines: 3}))
	}
	return component.Col(component.Props{Gap: 1}, append([]element.Node{ui.Heading(fmt.Sprintf("%d files", len(all)))}, files...)...)
}

// settled is the outcome of an answer. gone says that the request ended before the answer came.
func settled(gone bool) link.Outcome {
	if gone {
		return link.Outcome{Tone: link.Warned, Said: "It stopped waiting before your answer came, so the answer changed nothing."}
	}
	return link.Outcome{}
}

// questions asks the questions of a batch one at a time.
var questions = component.New(func(c *state.Ctx, p answering[*agentv1.Questions]) element.Node {
	all := p.it.GetQuestions()
	at := slices.IndexFunc(all, func(q *agentv1.Question) bool { _, done := p.it.GetAnswers()[q.GetId()]; return !done })
	dismiss := ui.Can("Answer none", "", func() {
		p.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			_, err := agentv1connect.NewAgentServiceClient(conn).Dismiss(ctx, &agentv1.DismissRequest{SessionId: p.Session, Profile: p.Profile, Id: p.it.GetId()})
			return link.Outcome{}, err
		})
	})
	if at < 0 {
		return ui.Status(ui.Working, "The agent has your answers.")
	}
	q := all[at]
	answer := func(values []string) {
		p.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).Answer(ctx, &agentv1.AnswerRequest{SessionId: p.Session, Profile: p.Profile, Id: p.it.GetId(),
				QuestionId: q.GetId(), Answer: &agentv1.Answer{Values: values}})
			return settled(done.GetExpired()), err
		})
	}
	var step element.Node
	if len(all) > 1 {
		step = ui.Quiet(fmt.Sprintf("Question %d of %d", at+1, len(all)))
	}
	return component.Col(component.Props{Gap: 1}, step, component.Text(q.GetText(), ui.Prose),
		one(oneProps{q: q, answer: answer, busy: p.give.Pending()}).Key(q.GetId()), ui.Buttons(false, dismiss))
})

type oneProps struct {
	q      *agentv1.Question
	answer func([]string)
	busy   bool
}

// one takes the answer to one question: a choice, several choices, or text.
var one = component.New(func(c *state.Ctx, p oneProps) element.Node {
	text, setText := state.UseState(c, "")
	picked, pick := state.UseState(c, []string{})
	choices := component.Choices[string]{}
	for _, choice := range p.q.GetChoices() {
		choices.Options = append(choices.Options, component.Choice[string]{Item: component.Item{Label: choice}, Value: choice})
	}
	send := ui.Can("Answer", "", func() {
		values := slices.Clone(picked)
		if text != "" {
			values = append(values, text)
		}
		p.answer(values)
	})
	send.Busy, send.Disabled = p.busy, len(picked) == 0 && text == ""
	var list, field element.Node
	switch {
	case len(choices.Options) == 0:
	case p.q.GetMultiSelect():
		list = component.MultiSelect(component.MultiSelectProps[string]{Field: component.Field[[]string]{Value: state.Bind(picked, pick)}, Choices: choices})
	default:
		list = component.RadioGroup(component.RadioGroupProps[string]{Choices: choices, Field: component.Field[string]{Value: state.Bind(strings.Join(picked, ""), func(v string) { pick([]string{v}) })}})
	}
	if !p.q.GetClosed() || len(choices.Options) == 0 {
		label := "Your answer"
		if len(choices.Options) > 0 {
			label = "Or in your own words"
		}
		input := component.InputProps{Label: label, Value: state.Bind(text, setText), OnSubmit: func(string) { send.Run() }}
		if p.q.GetSecret() {
			input.Mask = '•'
		}
		field = component.Input(input)
	}
	return component.Col(component.Props{Gap: 1}, list, field, ui.Buttons(true, send))
})

// account offers what helps when a provider account ran out, in the server's words.
var account = component.New(func(c *state.Ctx, p answering[*agentv1.AccountExhausted]) element.Node {
	nav := state.Use(c, Current)
	rows := make([]element.Node, 0, len(p.it.GetRemedies()))
	for _, remedy := range p.it.GetRemedies() {
		k := ui.Can(remedy.GetLabel(), "", func() {
			if do := p.remedy(remedy); do != nil {
				p.give.Run(do)
			} else if remedy.GetLine() != "" {
				nav.Say(remedy.GetLine())
			} else {
				nav.Open("providers", remedy.GetProvider())
			}
		})
		k.Busy = p.give.Pending()
		rows = append(rows, component.Row(component.Props{Gap: 2}, ui.Button(k, false), ui.Quiet(remedy.GetAbout(), ui.Prose)))
	}
	return component.Col(component.Props{Gap: 1}, component.Text(p.it.GetWords(), ui.Prose), component.Col(component.Props{}, rows...))
})

// remedy returns the call that performs a remedy, nil for one that leads to a page or a command.
func (p answering[T]) remedy(r *agentv1.Remedy) reply {
	wait := func(now bool) reply {
		return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			_, err := agentv1connect.NewAgentServiceClient(conn).WaitAccount(ctx, &agentv1.WaitAccountRequest{SessionId: p.Session, Profile: p.Profile, Provider: r.GetProvider(), Now: now})
			return link.Outcome{}, err
		}
	}
	set := func(account, policy string) reply {
		return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).SetAccount(ctx, &agentv1.SetAccountRequest{SessionId: p.Session, Profile: p.Profile,
				Provider: r.GetProvider(), Account: account, OnExhausted: policy, Retry: true})
			out := link.Did(done.GetSaid())
			if done.GetWarning() != "" {
				out.Tone, out.Detail = link.Warned, done.GetWarning()
			}
			return out, err
		}
	}
	switch r.GetKind() {
	case agentv1.RemedyKind_REMEDY_KIND_WAIT_RESET, agentv1.RemedyKind_REMEDY_KIND_RETRY_AT:
		return wait(false)
	case agentv1.RemedyKind_REMEDY_KIND_RETRY_NOW:
		return wait(true)
	case agentv1.RemedyKind_REMEDY_KIND_SWITCH_ACCOUNT:
		return set(r.GetAccount(), "")
	case agentv1.RemedyKind_REMEDY_KIND_ROTATE_SESSION:
		return set("", "rotate")
	case agentv1.RemedyKind_REMEDY_KIND_ROTATE_ALWAYS:
		return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			if _, err := providerv1connect.NewProviderServiceClient(conn).SetOnExhausted(ctx, &providerv1.SetOnExhaustedRequest{Profile: p.Profile, Provider: r.GetProvider(), Policy: "rotate"}); err != nil {
				return link.Outcome{}, err
			}
			return wait(true)(ctx, conn)
		}
	}
	return nil
}

type secretProps struct {
	give    link.Doing[reply, struct{}]
	label   string
	about   []string
	yes, no string // The buttons. An empty no offers no way to decline.
	shown   bool   // The value may be seen while it is typed.
	answer  func(value string) reply
}

// secret takes one value that is neither kept nor shown.
var secret = component.New(func(c *state.Ctx, p secretProps) element.Node {
	value, set := state.UseState(c, "")
	send := ui.Can(p.yes, "", func() {
		if value != "" {
			p.give.Run(p.answer(value))
			set("")
		}
	})
	send.Busy, send.Disabled = p.give.Pending(), value == ""
	commands := []ui.Command{send}
	if p.no != "" {
		commands = append(commands, ui.Can(p.no, "", func() { p.give.Run(p.answer("")) }))
	}
	var about []element.Node
	for _, line := range p.about {
		if line != "" {
			about = append(about, component.Text(line, ui.Prose))
		}
	}
	input := component.InputProps{Label: p.label, Value: state.Bind(value, set), OnSubmit: func(string) { send.Run() }}
	if !p.shown {
		input.Mask = '•'
	}
	return component.Col(component.Props{Gap: 1}, component.Col(component.Props{}, about...), component.Input(input), ui.Buttons(true, commands...))
})

// password takes the password for a command. Until the end of the command was on screen it takes and sends nothing.
var password = component.New(func(c *state.Ctx, p answering[*terminalv1.SudoAsk]) element.Node {
	about := strings.Join([]string{p.Key, p.it.GetId(), p.it.GetCommand()}, "\x00")
	typed, set := state.UseState(c, [2]string{about})
	value := typed[1]
	if typed[0] != about { // It was typed for another command.
		value = ""
	}
	asked, long := state.Use(c, inDialog), state.UseRef(c, false)
	run := ui.Can("Run it", "", func() {
		if value != "" {
			p.give.Run(sudo(p.Request, value))
			set([2]string{about})
		}
	})
	run.Busy = p.give.Pending()
	return judged(judgedProps{about: about, once: "The password field opens once you saw it.", grants: map[string]bool{run.Label: true}, begins: true,
		body:     []element.Node{CommandWhole(p.it.GetCommand())},
		commands: []ui.Command{run, ui.Can("Do not run it", "", func() { p.give.Run(sudo(p.Request, "")) })},
		field: func(seen ui.Seen) element.Node {
			var wrong element.Node
			if p.it.GetAgain() {
				wrong = ui.Status(ui.Failed, "The last password was wrong.")
			}
			return element.Fragment(wrong, readsOn(readsOnProps{long, seen.Hidden() > 0}), component.Input(component.InputProps{Key: fmt.Sprint("password ", seen.Done()), Label: "Password", AutoFocus: asked && seen.Done() && !long.Current,
				Mask: '•', Disabled: !seen.Done(), Value: state.Bind(value, func(next string) {
					if seen.Done() {
						set([2]string{about, next})
					}
				}), OnSubmit: func(string) {
					if seen.Done() {
						run.Run()
					}
				}}))
		}})
})

// inDialog tells a request that the window's dialog shows it, where the field takes the focus as it opens. In the conversation it never does.
var inDialog = state.NewContext(false)

// readsOn notes that the person had to read on to the end of the command. The next press of that key must not land in the field then.
var readsOn = component.New(func(c *state.Ctx, p readsOnProps) element.Node {
	state.UseLayoutEffect(c, func() state.Cleanup {
		if p.hidden {
			p.long.Current = true
		}
		return nil
	}, state.On(p.hidden))
	return nil
})

type readsOnProps struct {
	long   *state.RefObject[bool]
	hidden bool
}

func sudo(r link.Request, password string) reply {
	return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
		done, err := terminalv1connect.NewSudoServiceClient(conn).Answer(ctx, &terminalv1.AnswerSudoRequest{Id: r.Sudo.GetId(), Profile: r.Profile, Password: password})
		return settled(done.GetGone()), err
	}
}

func keep(r link.Request, value string) reply {
	return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
		done, err := skillsv1connect.NewSkillsServiceClient(conn).AnswerSecret(ctx, &skillsv1.AnswerSecretRequest{Scope: &skillsv1.Scope{Profile: r.Profile}, Id: r.Secret.GetId(), Value: value})
		return settled(done.GetGone()), err
	}
}

func passcode(r link.Request, value string) reply {
	return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
		done, err := browserv1connect.NewBrowserServiceClient(conn).Code(ctx, &browserv1.CodeRequest{Id: r.Code.GetId(), Profile: r.Profile, Code: value})
		return settled(!done.GetAccepted()), err
	}
}

// connection shows each server, extension or skill the agent wants to connect, with what it runs and the values it needs.
var connection = component.New(func(c *state.Ctx, p answering[*mcpv1.Operation]) element.Node {
	nav := state.Use(c, Current)
	values := state.UseBinding(c, state.Default(map[string]map[string]string{}))
	said, say := state.UseState(c, "")
	respond := func(answer *mcpv1.RespondRequest) {
		answer.Id, answer.Session, answer.Profile = p.it.GetId(), p.Session, p.Profile
		p.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			_, err := mcpv1connect.NewMcpServiceClient(conn).Respond(ctx, answer)
			return link.Outcome{}, err
		})
	}
	rows := func(seen bool) []element.Node {
		var rows []element.Node
		for _, t := range p.it.GetTargets() {
			rows = append(rows, target(t, seen, values, respond, func() {
				p.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
					_, err := mcpv1connect.NewMcpServiceClient(conn).Retry(ctx, &mcpv1.RetryRequest{Id: p.it.GetId(), Session: p.Session, Profile: p.Profile, Names: []string{t.GetName()}})
					return link.Outcome{}, err
				})
			}, func() {
				nav.Act(&slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION, Target: icebath.ActionOpen, Argument: t.GetConnectUrl()})
			}))
		}
		if offer := p.it.GetDisplay(); offer != nil {
			for _, name := range offer.GetSuggested() {
				rows = append(rows, ui.Button(ui.Can("Connect "+name, "", func() { respond(&mcpv1.RespondRequest{Said: "Connect " + name}) }), false))
			}
			rows = append(rows, component.Input(component.InputProps{Label: "Or say which one", Value: state.Bind(said, say),
				OnSubmit: func(words string) { respond(&mcpv1.RespondRequest{Said: words}) }}))
		}
		return rows
	}
	on := ui.Can("Go on without the rest", "", func() { respond(&mcpv1.RespondRequest{Settle: true}) })
	about, runs := []string{p.Key}, []element.Node(nil)
	for _, t := range p.it.GetTargets() {
		if text := launched(t); text != "" {
			about, runs = append(about, t.GetName(), text), append(runs, component.Col(component.Props{Key: t.GetName()}, ui.Quiet(t.GetName()+" starts"), CommandWhole(text)))
		}
	}
	if len(runs) == 0 {
		return component.Col(component.Props{Gap: 1}, component.Col(component.Props{Gap: 1}, rows(true)...), ui.Buttons(false, on))
	}
	return judged(judgedProps{about: strings.Join(about, "\x00"), once: "It can be connected once you saw all of it.", body: runs, commands: []ui.Command{on}, field: func(seen ui.Seen) element.Node {
		return component.ScrollView(component.ScrollViewProps{Label: "What to connect", FlexShrink: style.On, MinHeight: 3}, component.Col(component.Props{Gap: 1}, rows(seen.Done())...))
	}})
})

// launched returns what connecting a target runs or reaches, with the folder it runs in and the names of the variables it gets.
func launched(t *mcpv1.Target) string {
	text := t.GetLaunch().GetTarget()
	if text == "" {
		return ""
	}
	if at := t.GetLaunch().GetCwd(); at != "" {
		text += "\n# in " + at
	}
	if env := t.GetLaunch().GetEnv(); len(env) > 0 {
		text += "\n# with " + strings.Join(env, ", ")
	}
	return text
}

// states say how a row of a connection prompt stands.
var states = map[string]ui.State{"pending": ui.Attention, "initiated": ui.Working, "connected": ui.Good, "skipped": ui.Off, "failed": ui.Failed, "not_connected": ui.Off}

// target draws one row. seen says that all it would run was on screen, before which it cannot be connected.
func target(t *mcpv1.Target, seen bool, values state.Binding[map[string]map[string]string], respond func(*mcpv1.RespondRequest), retry, open func()) element.Node {
	var lines []element.Node
	for _, line := range []string{t.GetInstructions(), t.GetDetail(), t.GetDiscoveryError(), t.GetPhase()} {
		if line != "" {
			lines = append(lines, ui.Quiet(line, ui.Prose))
		}
	}
	if !t.GetResolved() {
		for _, need := range t.GetRequired() {
			input := component.InputProps{Label: cmp.Or(need.GetPrompt(), need.GetName()), Required: need.GetRequired(), Placeholder: need.GetDefault(),
				Value: state.Bind(values.Get()[t.GetName()][need.GetName()], func(v string) {
					values.Update(func(all map[string]map[string]string) map[string]map[string]string {
						next := map[string]map[string]string{}
						for name, env := range all {
							next[name] = env
						}
						env := map[string]string{need.GetName(): v}
						for name, value := range all[t.GetName()] {
							if name != need.GetName() {
								env[name] = value
							}
						}
						next[t.GetName()] = env
						return next
					})
				})}
			if need.GetSecret() {
				input.Mask = '•'
			}
			lines = append(lines, component.Input(input))
		}
		answer := func(status string) func() {
			return func() {
				respond(&mcpv1.RespondRequest{Answers: []*mcpv1.TargetAnswer{{Name: t.GetName(), Status: status, Env: values.Get()[t.GetName()]}}})
			}
		}
		var commands []ui.Command
		switch {
		case t.GetConnectUrl() != "":
			commands = append(commands, ui.Can("Open the sign-in page", "", open))
		case t.GetState() == "failed":
			commands = append(commands, ui.Can("Try again", "", retry))
		case t.GetState() == "pending":
			commands = append(commands, ui.Can("Connect", "", answer("approved")))
		}
		for i := range commands {
			commands[i].Disabled = !seen
		}
		lines = append(lines, ui.Buttons(false, append(commands, ui.Can("Skip", "", answer("skipped")))...))
	}
	return component.Col(component.Props{Key: t.GetName()}, ui.Status(states[t.GetState()], t.GetName()+", "+strings.ReplaceAll(t.GetState(), "_", " ")),
		component.Col(component.Props{Padding: style.Edges{Left: 2}}, lines...))
}

// device asks before a server on another computer acts on this one.
var device = component.New(func(c *state.Ctx, p answering[*link.Device]) element.Node {
	commands := []ui.Command{
		ui.Can("Allow once", "y", func() { p.it.Answer(icebath.DeviceAllowOnce) }),
		ui.Can("Allow for this chat", "s", func() { p.it.Answer(icebath.DeviceAllowSession) }),
		ui.Can("Do not allow", "n", func() { p.it.Answer(icebath.DeviceDeny) }),
	}
	var warning element.Node
	if p.it.Hidden {
		warning = ui.Status(ui.Failed, "It holds hidden characters, which show here as escapes.")
	}
	return judged(judgedProps{about: strings.Join([]string{p.Key, p.it.Tool, p.it.Summary, p.it.Profile, p.it.Detail}, "\x00"), body: []element.Node{warning,
		component.Text(p.it.Tool+": "+p.it.Summary, ui.Prose), ui.Quiet("From the profile " + p.it.Profile),
		code(p.it.Detail)},
		commands: commands, grants: map[string]bool{"y": true, "s": true}})
})
