package asks

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// asked returns the question of a batch that comes next: the first one without an answer. It is nil once every one has one.
func asked(q *agentv1.Questions) *agentv1.Question {
	for _, one := range q.GetQuestions() {
		if _, has := q.GetAnswers()[one.GetId()]; !has {
			return one
		}
	}
	return nil
}

// heading says who asks.
func heading(q *agentv1.Questions) string { return cmp.Or(reveal(q.GetFrom()), "The agent") + " asks" }

// question takes the answer to the next question of a batch: a choice, several, or text.
var question = component.New(func(c *state.Ctx, a asking) element.Node {
	picked, pick := state.UseState(c, []string(nil))
	text, write := state.UseState(c, "")
	batch, q := a.Questions, asked(a.Questions)
	f := face{asking: a, mark: ui.Attention, title: heading(batch), named: true, rows: true, no: &choice{label: "Answer none", run: func() {
		a.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			_, err := agentv1connect.NewAgentServiceClient(conn).Dismiss(ctx, &agentv1.DismissRequest{SessionId: a.Session, Profile: a.Profile, Id: batch.GetId(), RequestId: rand.Text()})
			return link.Outcome{}, err
		})
	}}}
	if n := len(batch.GetQuestions()); n > 1 {
		f.quiet = fmt.Sprintf("question %d of %d", min(len(batch.GetAnswers())+1, n), n)
		if len(batch.GetAnswers()) > 0 {
			f.no.label = "Answer no more"
		}
	}
	if q == nil {
		f.no, f.body = nil, []element.Node{ui.Quiet("The agent has your answers.")}
		return frame(f)
	}
	answer := func(values ...string) {
		a.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).Answer(ctx, &agentv1.AnswerRequest{SessionId: a.Session, Profile: a.Profile, Id: batch.GetId(),
				QuestionId: q.GetId(), Answer: &agentv1.Answer{Values: values}, RequestId: rand.Text()})
			return settled(done.GetExpired()), err
		})
	}
	f.body = []element.Node{component.Text(reveal(q.GetText()), ui.Prose)}
	for _, k := range q.GetChoices() {
		one := choice{label: reveal(k), run: func() { answer(k) }}
		if q.GetMultiSelect() {
			one.pick, one.picked = true, slices.Contains(picked, k)
			one.run = func() {
				if one.picked {
					pick(slices.DeleteFunc(slices.Clone(picked), func(o string) bool { return o == k }))
				} else {
					pick(append(slices.Clip(picked), k))
				}
			}
		}
		f.choices = append(f.choices, one)
	}
	send := func() {
		var values []string
		for _, k := range q.GetChoices() { // In the order they were offered.
			if slices.Contains(picked, k) {
				values = append(values, k)
			}
		}
		if strings.TrimSpace(text) != "" {
			values = append(values, text)
		}
		if a.still && !a.held && len(values) > 0 {
			answer(values...)
		}
	}
	open := !q.GetClosed() || len(q.GetChoices()) == 0
	if q.GetMultiSelect() {
		f.send = &choice{label: fmt.Sprintf("Send %d chosen", len(picked)), run: send, off: len(picked) == 0 && strings.TrimSpace(text) == ""}
	}
	if open {
		label := "Your answer"
		if f.into = "Answer"; len(q.GetChoices()) > 0 {
			label, f.into = "In your own words", "In your own words"
		}
		field := func(auto bool) element.Node {
			return entry(entryProps{label: label, hint: "Enter sends it", mask: q.GetSecret(), quiet: !auto, text: state.Bind(text, write), send: func(string) { send() }})
		}
		if q.GetSecret() { // The password for a command of the agent is asked this way.
			f.secret, f.about, f.unread = field, q.GetText(), "See all of it"
		} else if a.inside {
			f.field = field(true)
		}
	}
	return frame(f)
})

type entryProps struct {
	label, hint string
	mask        bool
	quiet       bool // It does not take the keyboard as it appears.
	text        state.Binding[string]
	send        func(string)
}

// entry takes text once the person went into a request.
func entry(p entryProps) element.Node {
	input := component.InputProps{Placeholder: p.hint, OnSubmit: p.send,
		Label: p.label, AutoFocus: !p.quiet, Value: p.text}
	if p.mask {
		input.Mask = '•'
	}
	return component.Input(input)
}

// typed takes one value a request asks for: a password, a secret of a skill, or a code. Nothing keeps it.
var typed = component.New(func(c *state.Ctx, a asking) element.Node {
	kept, keep := state.UseState(c, [2]string{}) // What was typed, and the command it was typed for.
	about := a.Sudo.GetCommand()
	value, write := kept[1], func(v string) { keep([2]string{about, v}) }
	if kept[0] != about {
		value = ""
	}
	f := face{asking: a, mark: ui.Attention, named: true}
	label := "Code"
	var give func(value string) reply
	say := func(lines ...string) {
		for _, line := range lines {
			if line != "" {
				f.body = append(f.body, component.Text(reveal(line), ui.Prose))
			}
		}
	}
	switch {
	case a.Sudo != nil:
		label, f.title, f.into, f.no = "Password", "Password for sudo", "Enter the password", &choice{label: "Do not run it"}
		if a.Sudo.GetAgain() {
			f.body = append(f.body, ui.Status(ui.Failed, "The last password was wrong."))
		}
		f.body = append(f.body, code(a.Sudo.GetCommand()))
		give = func(value string) reply {
			return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
				done, err := terminalv1connect.NewSudoServiceClient(conn).Answer(ctx, &terminalv1.AnswerSudoRequest{Id: a.Sudo.GetId(), Profile: a.Profile, Password: value, RequestId: rand.Text()})
				return settled(done.GetGone()), err
			}
		}
	case a.Secret != nil:
		label, f.title, f.into, f.no = a.Secret.GetVariable(), reveal(a.Secret.GetSkill()+" needs "+a.Secret.GetVariable()), "Enter the value", &choice{label: "Skip"}
		needed := a.Secret.GetRequiredFor()
		if needed != "" {
			needed = "For " + needed
		}
		say(a.Secret.GetPrompt(), needed, a.Secret.GetHelp())
		give = func(value string) reply {
			return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
				done, err := skillsv1connect.NewSkillsServiceClient(conn).AnswerSecret(ctx, &skillsv1.AnswerSecretRequest{Scope: &skillsv1.Scope{Profile: a.Profile}, Id: a.Secret.GetId(),
					Value: value, RequestId: rand.Text()})
				return settled(done.GetGone()), err
			}
		}
	case a.Code != nil: // The server takes no refusal for a code. The request ends by itself.
		f.title, f.into = "One-time code from "+reveal(a.Code.GetSite()), "Enter the code"
		say(cmp.Or(a.Code.GetHint(), "The site sent you a code by text message, email or app."))
		give = func(value string) reply {
			return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
				done, err := browserv1connect.NewBrowserServiceClient(conn).Code(ctx, &browserv1.CodeRequest{Id: a.Code.GetId(), Profile: a.Profile, Code: value, RequestId: rand.Text()})
				return settled(!done.GetAccepted()), err
			}
		}
	default:
		return nil
	}
	if f.no != nil {
		f.no.run = func() { a.give.Run(give("")) }
	}
	field := func(auto bool) element.Node {
		return entry(entryProps{label: label, hint: "Enter sends it", mask: a.Code == nil, quiet: !auto, text: state.Bind(value, write), send: func(value string) {
			if a.still && value != "" {
				write("")
				a.give.Run(give(value))
			}
		}})
	}
	if a.Sudo != nil {
		f.secret, f.about, f.unread = field, about, "See all of it"
	} else if a.inside {
		f.field = field(true)
	}
	return frame(f)
})
