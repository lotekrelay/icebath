package asks

import (
	"context"
	"crypto/rand"
	"maps"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// broken is why the last reply did not work out. Its message is the same one until the next reply starts.
type broken struct {
	message  any
	words    string
	remedies []*agentv1.Remedy
}

// happened returns what went wrong, told once: an account that ran out and a refused sign-in say more than the failure they cause.
func happened(chat thread.Chat) broken {
	now, has := chat.Now()
	if !has {
		return broken{}
	}
	if out := now.Exhausted(); out != nil {
		return broken{out, out.GetWords(), out.GetRemedies()}
	}
	if in := now.SignIn(); in != nil {
		return broken{in, in.GetWords(), in.GetRemedies()}
	}
	if failure := now.Failure(); failure != nil {
		return broken{failure, failure.GetMessage(), failure.GetRemedies()}
	}
	return broken{}
}

// Trouble shows why the last reply failed and what the person can do about it.
func Trouble() element.Node { return troubleView() }

var troubleView = component.View(func(c *state.Ctx) element.Node {
	chat, all := state.Use(c, thread.Current), useWaiting(c)
	hidden, hide := state.UseState[any](c, nil)
	fell := state.UseRef(c, false)
	armed, arm := useWait(c, chat.ID)
	is := happened(chat)
	if is.message == nil && !armed.IsZero() { // The server tells why a reply failed only to the windows that saw it.
		is = broken{message: armed, words: "The last reply failed."}
	}
	replies := chat.Busy()
	state.UseEffect(c, func() state.Cleanup {
		if replies && !armed.IsZero() { // What the message waited for is over.
			arm(time.Time{})
		}
		return nil
	}, state.On(replies))
	shows := is.message != nil && is.message != hidden
	waits := len(all) > 0 && all[0].here // A request comes first, and has the numbers.
	meaning := ""
	if shows && !waits {
		meaning = chat.ID + "\n" + is.words + "\n" + armed.String()
	}
	still := useStill(c, meaning)
	if !shows {
		return nil
	}
	if waits {
		return component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Mark(ui.Failed), ui.Quiet(reveal(is.words), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}))
	}
	return remedies(remediesProps{broken: is, armed: armed, arm: arm, dismiss: func() { hide(is.message) }, asking: asking{still: still, count: 1, fell: fell,
		enter: func(in bool) {
			if !in {
				chat.Field.Current.Focus()
			}
		}, item: item{Request: link.Request{Session: chat.ID, Profile: chat.Profile}, held: !chat.Mine()}}}).Key(is.words)
})

type remediesProps struct {
	broken
	asking
	armed   time.Time // When the last message goes out again, zero when nothing waits for that.
	arm     func(time.Time)
	dismiss func()
}

// remedies offers everything that helps.
var remedies = component.New(func(c *state.Ctx, p remediesProps) element.Node {
	chat, nav := state.Use(c, thread.Current), state.Use(c, shell.Current)
	p.give = link.Do(c, link.Act[reply]{Name: "Help with the reply", Inline: true, Call: func(ctx context.Context, conn link.Conn, do reply) (link.Outcome, error) { return do(ctx, conn) }})
	f := face{asking: p.asking, mark: ui.Failed, rows: true, fold: true, no: &choice{label: "Dismiss", run: p.dismiss, here: true},
		body: []element.Node{component.Text(reveal(p.words), ui.Prose)}}
	open, sheet, then := useSigning(c, p.asking)
	waits, stop := waiting(p.asking, link.Words(c), p.armed, p.arm)
	f.body = append(f.body, waits...)
	for _, r := range p.remedies {
		if !p.armed.IsZero() && later(r) {
			continue
		}
		one := choice{label: r.GetLabel(), about: r.GetAbout()}
		switch do := remedy(p.item, r, p.arm); {
		case do != nil:
			one.run = func() { p.give.Run(do) }
		case signs(r):
			one.run = func() { open(r) }
		case r.GetLine() != "":
			one.run = func() { chat.Say(r.GetLine()) }
		default:
			one.run = func() { nav.Open("providers", r.GetProvider()) }
		}
		f.choices = append(f.choices, one)
	}
	f.choices = append(append(f.choices, stop...), then...)
	return element.Fragment(frame(f), sheet)
})

// later reports whether a remedy waits for a time to come.
func later(r *agentv1.Remedy) bool {
	return r.GetKind() == agentv1.RemedyKind_REMEDY_KIND_WAIT_RESET || r.GetKind() == agentv1.RemedyKind_REMEDY_KIND_RETRY_AT
}

// waiting says that the last message goes out again by itself, and offers to end that.
func waiting(a asking, words *lang.Language, armed time.Time, arm func(time.Time)) ([]element.Node, []choice) {
	if armed.IsZero() {
		return nil, nil
	}
	return []element.Node{ui.Status(ui.Working, "Your last message goes out again at "+words.Clock(armed.Local())+".")},
		[]choice{{label: "Do not wait", about: "Your message stays unsent until you send it again.", run: func() {
			a.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
				_, err := agentv1connect.NewAgentServiceClient(conn).WaitAccount(ctx, &agentv1.WaitAccountRequest{SessionId: a.Session, Profile: a.Profile, Cancel: true, RequestId: rand.Text()})
				if err == nil {
					arm(time.Time{})
				}
				return link.Outcome{}, err
			})
		}}}
}

// useWait is a hook that keeps when the last message of a session goes out again. The server keeps the wait through a restart and tells it
// only in the answer that starts it, so this computer remembers it.
func useWait(c *state.Ctx, session string) (time.Time, func(time.Time)) {
	kept := link.Keep(c, "chat.waits", map[string]time.Time{})
	armed := kept.Get()[session]
	if time.Since(armed) > time.Minute {
		armed = time.Time{}
	}
	return armed, func(at time.Time) {
		next := maps.Clone(kept.Get())
		maps.DeleteFunc(next, func(_ string, at time.Time) bool { return time.Since(at) > time.Minute })
		if delete(next, session); !at.IsZero() {
			next[session] = at
		}
		kept.Set(next)
	}
}

// signs reports whether a remedy is a sign-in.
func signs(r *agentv1.Remedy) bool {
	return r.GetKind() == agentv1.RemedyKind_REMEDY_KIND_SIGN_IN || r.GetKind() == agentv1.RemedyKind_REMEDY_KIND_ADD_ACCOUNT
}

// signing is the sign-in a remedy leads to.
type signing struct {
	remedy *agentv1.Remedy // What the person chose, nil while no sign-in is open.
	done   bool            // One worked, so the last message can go out again.
}

// useSigning is a hook for the remedies that sign in. It returns what opens the sign-in of one, the dialog while one is open, and what the
// person can do once one worked: no remedy says that it sends the message again, so that is a choice of its own at the end.
func useSigning(c *state.Ctx, a asking) (open func(*agentv1.Remedy), sheet element.Node, then []choice) {
	at, set := state.UseState(c, signing{})
	if r := at.remedy; r != nil {
		sheet = signin.Dialog(signin.DialogProps{Title: r.GetLabel(), Close: func() { set(signing{done: at.done}) },
			Props: signin.Props{Profile: a.Profile, Subject: icebath.SignInSubject{Kind: icebath.SignInProvider, Name: r.GetProvider(), Account: r.GetAccount()},
				Done: func(*icebath.SignedIn) { set(signing{done: true}) }}})
	}
	if at.done {
		then = []choice{{label: "Send it again", about: "You are signed in. Your last message goes out again.", run: func() {
			a.give.Run(remedy(a.item, &agentv1.Remedy{Kind: agentv1.RemedyKind_REMEDY_KIND_RETRY_NOW}, nil))
		}}}
	}
	return func(r *agentv1.Remedy) { set(signing{remedy: r, done: at.done}) }, sheet, then
}

// remedy returns the call that performs a remedy, nil for one that leads to a page or is a command. arm is told when the message goes
// out again.
func remedy(i item, r *agentv1.Remedy, arm func(time.Time)) reply {
	wait := func(now bool) reply {
		return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).WaitAccount(ctx, &agentv1.WaitAccountRequest{SessionId: i.Session, Profile: i.Profile, Provider: r.GetProvider(),
				Now: now, RequestId: rand.Text()})
			switch {
			case err != nil:
			case done.GetState() == "armed":
				arm(done.GetRetryAt().AsTime())
			case done.GetState() == "idle":
				return link.Outcome{Tone: link.Warned, Said: "The server does not know when the account resets, so nothing waits. Send the message again yourself."}, nil
			}
			return link.Outcome{}, err
		}
	}
	set := func(account, policy string) reply {
		return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).SetAccount(ctx, &agentv1.SetAccountRequest{SessionId: i.Session, Profile: i.Profile,
				Provider: r.GetProvider(), Account: account, OnExhausted: policy, Retry: true, RequestId: rand.Text()})
			out := link.Did(done.GetSaid())
			if done.GetWarning() != "" {
				out.Tone, out.Detail = link.Warned, done.GetWarning()
			}
			return out, err
		}
	}
	switch r.GetKind() {
	case agentv1.RemedyKind_REMEDY_KIND_WAIT_RESET, agentv1.RemedyKind_REMEDY_KIND_RETRY_AT:
		return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			return wait(r.GetAt() != nil && !r.GetAt().AsTime().After(time.Now()))(ctx, conn)
		}
	case agentv1.RemedyKind_REMEDY_KIND_RETRY_NOW:
		return wait(true)
	case agentv1.RemedyKind_REMEDY_KIND_SWITCH_ACCOUNT:
		return set(r.GetAccount(), "")
	case agentv1.RemedyKind_REMEDY_KIND_ROTATE_SESSION:
		return set("", "rotate")
	case agentv1.RemedyKind_REMEDY_KIND_ROTATE_ALWAYS:
		return func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			if _, err := providerv1connect.NewProviderServiceClient(conn).SetOnExhausted(ctx, &providerv1.SetOnExhaustedRequest{Profile: i.Profile, Provider: r.GetProvider(), Policy: "rotate"}); err != nil {
				return link.Outcome{}, err
			}
			return wait(true)(ctx, conn)
		}
	}
	return nil
}

// account shows an account that ran out in another conversation, with everything that helps.
var account = component.New(func(c *state.Ctx, a asking) element.Node {
	nav := state.Use(c, shell.Current)
	armed, arm := useWait(c, a.Session)
	a.still = useStill(c, a.id+armed.String()) && a.still
	f := face{asking: a, mark: ui.Attention, title: reveal(a.Account.GetProviderTitle()) + " account ran out", named: true, rows: true,
		body: []element.Node{component.Text(reveal(a.Account.GetWords()), ui.Prose)}}
	open, sheet, then := useSigning(c, a)
	waits, stop := waiting(a, link.Words(c), armed, arm)
	f.body = append(f.body, waits...)
	for _, r := range a.Account.GetRemedies() {
		one := choice{label: r.GetLabel(), about: r.GetAbout()}
		switch do := remedy(a.item, r, arm); {
		case do != nil:
			one.run = func() { a.give.Run(do) }
		case signs(r):
			one.run = func() { open(r) }
		default: // A command belongs to the conversation, which shows the same remedy.
			one.run = func() { nav.Chat(a.Profile, a.Session) }
		}
		if armed.IsZero() || !later(r) {
			f.choices = append(f.choices, one)
		}
	}
	f.choices = append(append(f.choices, stop...), then...)
	return element.Fragment(frame(f), sheet)
})
