package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// talk is a sign-in dialog for work that waits for the sign-in. It is used while a server is being added, and to sign in for a profile
// other than the window's profile. The work itself reports the result.
type talk struct {
	env *kit.Env
	now *state.Store[talking]
}

// talking is the dialog's current state.
type talking struct {
	said     []string
	link     string
	code     string
	doing    string
	question *question
}

// question is a question from the sign-in, which waits for the answer.
type question struct {
	icebath.SignInQuestion
	paste   bool   // Asks for the final address in the browser
	refused string // Why the previous address was rejected
	answer  chan string
}

// newTalk returns a sign-in with an empty dialog.
func newTalk(env *kit.Env) *talk {
	return &talk{env: env, now: state.NewStore(talking{})}
}

// change updates the dialog's state.
func (t *talk) change(fn func(*talking)) {
	t.now.Update(func(prev talking) talking {
		prev.said = slices.Clone(prev.said)
		fn(&prev)
		return prev
	})
}

// ask shows a question in the dialog and waits for the answer, or until the sign-in no longer needs it.
func (t *talk) ask(ctx context.Context, q question) (string, error) {
	q.answer = make(chan string, 1)
	t.change(func(n *talking) { n.question = &q })
	defer t.change(func(n *talking) {
		if n.question != nil && n.question.answer == q.answer {
			n.question = nil
		}
	})
	select {
	case answer := <-q.answer:
		return answer, nil
	case <-ctx.Done():
		return "", context.Cause(ctx)
	}
}

// options returns the client's sign-in options, which show every message and question in the dialog.
func (t *talk) options() icebath.SignInOptions {
	return icebath.SignInOptions{
		Say:  func(line string) { t.change(func(n *talking) { n.said = append(n.said, line) }) },
		Show: func(link, code string) { t.change(func(n *talking) { n.link, n.code = link, code }) },
		Open: func(_ context.Context, link string) error {
			if p := t.env.Program(); p != nil {
				return p.Open(link)
			}
			return errors.New(kit.T("No browser is available to open the link."))
		},
		Ask: func(ctx context.Context, q icebath.SignInQuestion) (string, error) {
			return t.ask(ctx, question{SignInQuestion: q})
		},
		Paste: func(ctx context.Context, p icebath.SignInPaste) (string, error) {
			text := kit.T("Paste the address your browser ended up at, even if the page did not load.")
			if !p.Needed {
				text = kit.T("If the last page in your browser did not load, paste its address here.")
			}
			return t.ask(ctx, question{SignInQuestion: icebath.SignInQuestion{Text: text}, paste: true, refused: p.Refused})
		},
		Progress: func(p icebath.SignInProgress) {
			said := ""
			switch p.Stage {
			case icebath.SignInOpened:
				said = kit.T("The link is open in your browser.")
			case icebath.SignInOpenFailed:
				said = kit.T("The link did not open. Open it yourself.")
			case icebath.SignInListening:
				said = kit.T("Waiting for you to finish in the browser.")
			case icebath.SignInListenFailed, icebath.SignInListenEnded:
				said = kit.T("This program cannot detect when you finish in the browser.")
			case icebath.SignInReturned:
				if p.Accepted {
					said = kit.T("The browser step is done.")
				}
			case icebath.SignInPasted:
				said = kit.T("The address was accepted.")
			}
			if said != "" {
				t.change(func(n *talking) { n.doing = said })
			}
		},
	}
}

// show opens the dialog and returns the function that closes it. If the user closes the dialog instead, left is called to cancel the
// sign-in.
func (t *talk) show(title string, left func()) (shut func()) {
	var over atomic.Bool
	closing := t.env.Dialog(kit.Dialog{Title: kit.T("Sign in to %s", title), Width: 84, Body: func(cancel func()) element.Node {
		return watched(watchedProps{node: talkBody(talkProps{talk: t, cancel: cancel}), gone: func() {
			if !over.Load() {
				left()
			}
		}})
	}})
	return func() {
		over.Store(true)
		closing()
	}
}

// talkProps are the props of talkBody.
type talkProps struct {
	talk   *talk
	cancel func()
}

// talkBody shows the sign-in's messages, its link and its code, and then its question or its progress.
var talkBody = component.New(func(c *state.Ctx, props talkProps) element.Node {
	env := props.talk.env
	now := state.Use(c, props.talk.now)
	said := make([]element.Node, len(now.said))
	for i, line := range now.said {
		said[i] = component.Text(line)
	}
	var link, code, below element.Node
	if at := now.link; at != "" {
		link = component.Col(component.Props{},
			kit.Quiet(kit.T("Open this link to sign in:")),
			component.Text(at, style.Style{Ink: style.Ink{Link: at, Underline: style.UnderlineSingle}, TextWrap: style.WrapChar}),
			component.Row(component.Props{Gap: 1},
				button(kit.T("Open in the browser"), style.ToneAuto, func() { env.OpenLink(at) }),
				button(kit.T("Copy the link"), style.ToneAuto, func() { env.Copy(at) }),
			),
		)
	}
	if typed := now.code; typed != "" {
		code = component.Row(component.Props{Gap: 2}, kit.Quiet(kit.T("Enter this code there:")), kit.Strong(typed),
			button(kit.T("Copy"), style.ToneAuto, func() { env.Copy(typed) }))
	}
	if now.question != nil {
		below = component.Box(component.Props{Key: now.question.Text}, talkQuestion(now.question))
	} else {
		below = component.Spinner(component.SpinnerProps{Props: component.Props{
			Label: kit.Or(now.doing, kit.T("Waiting for the sign-in")),
		}})
	}
	return component.Col(component.Props{Gap: 1}, component.Col(component.Props{}, said...), link, code, below,
		component.Row(component.Props{JustifyContent: style.End}, button(kit.T("Cancel"), style.ToneAuto, props.cancel)))
})

// talkQuestion is the control for answering a question from the sign-in.
var talkQuestion = component.New(func(c *state.Ctx, q *question) element.Node {
	typed, setTyped := state.UseState(c, "")
	answer := func(value string) {
		select {
		case q.answer <- value:
		default:
		}
	}
	if q.Confirm {
		return component.Col(component.Props{Gap: 1}, component.Text(q.Text), button(kit.T("Done"), style.Primary, func() { answer("") }))
	}
	var refusal, choices, input element.Node
	if q.refused != "" {
		refusal = kit.Banner(style.Warning, q.refused)
	}
	if len(q.Choices) > 0 {
		choices = component.List(component.ListProps[icebath.SignInChoice]{
			Collection: component.Collection[icebath.SignInChoice]{
				Props: component.Props{Label: q.Text, AutoFocus: true, Style: style.Style{MaxHeight: 10}}, Items: q.Choices,
				ItemKey:    func(o icebath.SignInChoice) string { return o.Value },
				ItemText:   func(o icebath.SignInChoice) string { return strings.TrimSpace(o.Title + "  " + o.About) },
				OnActivate: func(e component.Entry[icebath.SignInChoice]) { answer(e.Item.Value) },
			},
		})
	}
	if len(q.Choices) == 0 || q.Other {
		in := component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Your answer"), AutoFocus: len(q.Choices) == 0, Style: kit.Fill},
				Value: state.Bind(typed, setTyped),
			},
			OnSubmit: answer,
		}}
		switch {
		case q.Secret:
			in.Mask = '•'
		case q.File:
			in.Hint = kit.T("The file's contents, or its path on the server's computer.")
		case q.paste:
			in.Hint = kit.T("Leave it empty to stop asking.")
		}
		input = component.Row(component.Props{Gap: 1, AlignItems: style.End}, component.Input(in),
			button(kit.T("Answer"), style.Primary, func() { answer(typed) }))
	}
	return component.Col(component.Props{Gap: 1}, component.Text(q.Text), refusal, choices, input)
})

// follow continues a sign-in from its first step, in a dialog on top of the work that waits for it. The work calls the returned function
// when it knows the result, which ends the sign-in and closes the dialog. If the user closes the dialog, the sign-in is canceled on the
// server.
func (d desk) follow(ctx context.Context, title string, step *signinv1.Step) (end func()) {
	ctx, stop := context.WithCancel(ctx)
	t := newTalk(d.env)
	opts := t.options()
	opts.Profile = d.profile
	shut := t.show(title, func() {
		d.env.Go(kit.T("Cancel the sign-in"), func(ctx context.Context) error {
			_, err := d.signIns().Cancel(ctx, &signinv1.CancelRequest{Profile: d.profile, Id: step.GetId()})
			return err
		})
	})
	go func() {
		if err := d.env.Client.FollowSignIn(ctx, step, opts); err != nil && ctx.Err() == nil {
			d.env.Fail(kit.T("Sign in to %s", title), err)
		}
	}()
	return func() {
		stop()
		shut()
	}
}

// signIn guides the user through signing in to a server. The method is "browser" or "device". An empty method means the server's default
// method.
func (d desk) signIn(name, method string) {
	if d.profile == "" {
		d.env.SignIn(kit.SignIn{Title: name, Subject: icebath.SignInSubject{Kind: icebath.SignInMCP, Name: name}, Method: method})
		return
	}
	// The kit's dialog always signs in for the window's profile.
	d.signInAll([]string{name}, method)
}

// signInAll guides the user through signing in to several servers, one after the other. If a sign-in fails, the next one still starts.
func (d desk) signInAll(names []string, method string) {
	title := kit.T("Sign in to every server")
	if len(names) == 1 {
		title = kit.T("Sign in to %s", names[0])
	}
	d.env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		var failed []string
		for i, name := range names {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			log.Progress(kit.T("Signing in to %s", name), float64(i), float64(len(names)))
			signed, err := d.signInOnce(ctx, name, method)
			if err != nil {
				failed = append(failed, name)
				log.Say(style.Danger, name+": "+kit.Said(err))
				if failure, ok := errors.AsType[*icebath.SignInError](err); ok {
					for _, line := range failure.Advice {
						log.Line(line)
					}
				}
				continue
			}
			log.Say(style.Success, kit.N(len(signed.Tools), "Signed in to %s, which offers %d tool.",
				"Signed in to %s, which offers %d tools.", name, len(signed.Tools)))
			if signed.ToolsError != "" {
				log.Say(style.Warning, signed.ToolsError)
			}
		}
		changed()
		if len(failed) > 0 {
			return errors.New(kit.T("These servers are not signed in: %s.", strings.Join(failed, ", ")))
		}
		return nil
	}})
}

// signInOnce runs a single sign-in in a dialog until it ends.
func (d desk) signInOnce(ctx context.Context, name, method string) (*icebath.SignedIn, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	t := newTalk(d.env)
	opts := t.options()
	opts.Profile, opts.Method = d.profile, method
	opts.Subject = icebath.SignInSubject{Kind: icebath.SignInMCP, Name: name}
	defer t.show(name, stop)()
	return d.env.Client.SignIn(ctx, opts)
}

// signOut removes a server's saved sign-in. An empty name means every server.
func (d desk) signOut(ctx context.Context, name string) error {
	answer, err := d.signIns().SignOut(ctx, &signinv1.SignOutRequest{
		Profile: d.profile, Subject: &signinv1.Subject{Kind: icebath.SignInMCP, Name: name}, All: name == "", RequestId: uuid.NewString(),
	})
	if err == nil {
		changed()
		d.env.Notify(style.Success, kit.T("Signed out"), answer.GetSaid())
	}
	return err
}
