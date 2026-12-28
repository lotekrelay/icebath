package kit

import (
	"context"
	"errors"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// SignIn is a sign-in for the user to complete: to a model provider, an MCP server, an extension's OAuth client, or an account for
// a tool or a program.
type SignIn struct {
	Title    string                         // The service's name, for the heading
	Subject  icebath.SignInSubject          // The target to sign in to
	Profile  string                         // Profile that signs in. Empty means the window's profile.
	Method   string                         // Sign-in method from the server's list. Empty means the first method.
	Account  string                         // Title for a new account, if the method needs a title
	Into     string                         // Subject that stores the sign-in, for a method that saves to another subject
	Draft    string                         // Unsaved settings to sign in with, as a JSON object
	Settings map[string]string              // Sign-in settings and options, by name
	Done     func(signed *icebath.SignedIn) // Called after a successful sign-in
}

// signing is a sign-in's progress, for its dialog.
type signing struct {
	said     []string
	link     string
	code     string
	doing    string
	question *asking
	ended    bool
	failed   string
	advice   []string
	signed   *icebath.SignedIn
}

// asking is a pending question from a sign-in.
type asking struct {
	icebath.SignInQuestion
	paste   bool
	refused string
	answer  chan string
}

// SignIn guides the user through a sign-in in a dialog. It shows the link and the code, opens the browser, asks the sign-in's
// questions, and shows the result. Closing the dialog cancels the sign-in.
func (e *Env) SignIn(s SignIn) {
	ctx, cancel := context.WithCancel(e.life)
	now := state.NewStore(signing{})
	update := func(fn func(*signing)) {
		now.Update(func(prev signing) signing {
			prev.said = slices.Clone(prev.said)
			fn(&prev)
			return prev
		})
	}
	ask := func(ctx context.Context, q asking) (string, error) {
		q.answer = make(chan string, 1)
		update(func(n *signing) { n.question = &q })
		defer update(func(n *signing) {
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
	opts := icebath.SignInOptions{
		Profile: s.Profile, Subject: s.Subject, Method: s.Method, Title: s.Account, Into: s.Into, Draft: s.Draft, Settings: s.Settings,
		Say:  func(line string) { update(func(n *signing) { n.said = append(n.said, line) }) },
		Show: func(link, code string) { update(func(n *signing) { n.link, n.code = link, code }) },
		Ask: func(ctx context.Context, q icebath.SignInQuestion) (string, error) {
			return ask(ctx, asking{SignInQuestion: q})
		},
		Paste: func(ctx context.Context, p icebath.SignInPaste) (string, error) {
			text := T("Paste the address your browser ended up at, even if the page did not load.")
			if !p.Needed {
				text = T("If the last page in your browser did not load, paste its address here.")
			}
			return ask(ctx, asking{SignInQuestion: icebath.SignInQuestion{Text: text}, paste: true, refused: p.Refused})
		},
		Progress: func(p icebath.SignInProgress) {
			said := ""
			switch p.Stage {
			case icebath.SignInOpened:
				said = T("The link is open in your browser.")
			case icebath.SignInOpenFailed:
				said = T("The link did not open. Open it yourself.")
			case icebath.SignInListening:
				said = T("Waiting for you to finish in the browser.")
			case icebath.SignInListenFailed, icebath.SignInListenEnded:
				said = T("This program cannot detect when you finish in the browser.")
			case icebath.SignInReturned:
				if p.Accepted {
					said = T("The browser step is done.")
				}
			case icebath.SignInPasted:
				said = T("The address was accepted.")
			}
			if said != "" {
				update(func(n *signing) { n.doing = said })
			}
		},
	}
	go func() {
		signed, err := e.Client.SignIn(ctx, opts)
		update(func(n *signing) {
			n.ended, n.question, n.doing = true, nil, ""
			switch failure, typed := errors.AsType[*icebath.SignInError](err); {
			case err == nil:
				n.signed = signed
			case typed:
				n.failed, n.advice = failure.Reason, failure.Advice
				if n.failed == "" {
					n.failed = failure.Error()
				}
			default:
				n.failed = Said(err)
			}
		})
		cancel()
		if err == nil {
			e.Changed()
			if s.Done != nil {
				s.Done(signed)
			}
		}
	}()
	title := T("Sign in")
	if s.Title != "" {
		title = T("Sign in to %s", s.Title)
	}
	var shut func()
	shut = e.Dialog(Dialog{Title: title, Width: 84, Body: func(func()) element.Node {
		return signInBody(signInProps{env: e, now: now, cancel: cancel, shut: func() { shut() }})
	}})
}

type signInProps struct {
	env    *Env
	now    *state.Store[signing]
	cancel context.CancelFunc
	shut   func()
}

var signInBody = component.New(func(c *state.Ctx, props signInProps) element.Node {
	now := state.Use(c, props.now)
	// The sign-in ends with the dialog, regardless of how the dialog is closed.
	state.UseEffect(c, func() state.Cleanup { return func() { props.cancel() } }, state.OnMount)

	var rows []element.Node
	for _, line := range now.said {
		rows = append(rows, component.Text(line))
	}
	if now.link != "" {
		link := now.link
		rows = append(rows, component.Col(component.Props{},
			Quiet(T("Open this link to sign in:")),
			component.Text(link, style.Style{Ink: style.Ink{Link: link, Underline: style.UnderlineSingle}, TextWrap: style.WrapChar}),
			component.Row(component.Props{Gap: 1},
				component.Button(component.ButtonProps{Props: component.Props{
					Label: T("Open in the browser"), Style: style.Style{Height: 1},
					Listeners: listen(func() { props.env.OpenLink(link) }),
				}}),
				component.Button(component.ButtonProps{Props: component.Props{
					Label: T("Copy the link"), Style: style.Style{Height: 1},
					Listeners: listen(func() { props.env.Copy(link) }),
				}}),
			),
		))
	}
	if now.code != "" {
		code := now.code
		rows = append(rows, component.Row(component.Props{Gap: 2, AlignItems: style.Center},
			Quiet(T("Enter this code there:")),
			Strong(code),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: T("Copy"), Style: style.Style{Height: 1}, Listeners: listen(func() { props.env.Copy(code) }),
			}}),
		))
	}
	switch {
	case now.question != nil:
		rows = append(rows, signInQuestion(signInAsk{asking: now.question}).Key(now.question.Text))
	case !now.ended:
		rows = append(rows, component.Spinner(component.SpinnerProps{Props: component.Props{
			Label: or(now.doing, T("Waiting for the sign-in")),
		}}))
	case now.signed != nil:
		said := T("You are signed in.")
		if now.signed.Identity != "" {
			said = T("You are signed in as %s.", now.signed.Identity)
		}
		rows = append(rows, Banner(style.Success, said))
		if now.signed.ToolsError != "" {
			rows = append(rows, Banner(style.Warning, now.signed.ToolsError))
		}
		if n := len(now.signed.Tools); n > 0 {
			rows = append(rows, Quiet(N(n, "It offers %d tool.", "It offers %d tools.", n)))
		}
	default:
		rows = append(rows, Banner(style.Danger, or(now.failed, T("The sign-in failed."))))
		for _, line := range now.advice {
			rows = append(rows, component.Text(line))
		}
	}
	label := T("Cancel")
	if now.ended {
		label = T("Close")
	}
	rows = append(rows, component.Row(component.Props{JustifyContent: style.End},
		component.Button(component.ButtonProps{Props: component.Props{
			Label: label, Style: style.Style{Height: 1}, Listeners: listen(props.shut),
		}}),
	))
	return component.Col(component.Props{Gap: 1}, rows...)
})

type signInAsk struct {
	asking *asking
}

// signInQuestion is the input for answering a question from a sign-in.
var signInQuestion = component.New(func(c *state.Ctx, props signInAsk) element.Node {
	q := props.asking
	typed, setTyped := state.UseState(c, "")
	answer := func(value string) {
		select {
		case q.answer <- value:
		default:
		}
	}
	var refused element.Node
	if q.refused != "" {
		refused = Banner(style.Warning, q.refused)
	}
	if q.Confirm {
		return component.Col(component.Props{Gap: 1},
			component.Text(q.Text),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: T("Done"), AutoFocus: true, Listeners: listen(func() { answer("") }),
				Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
			}}),
		)
	}
	var choices element.Node
	if len(q.Choices) > 0 {
		choices = component.List(component.ListProps[icebath.SignInChoice]{
			Collection: component.Collection[icebath.SignInChoice]{
				Props:      component.Props{Label: q.Text, AutoFocus: true, Style: style.Style{MaxHeight: 10}},
				Items:      q.Choices,
				ItemKey:    func(o icebath.SignInChoice) string { return o.Value },
				ItemText:   func(o icebath.SignInChoice) string { return strings.TrimSpace(o.Title + "  " + o.About) },
				OnActivate: func(e component.Entry[icebath.SignInChoice]) { answer(e.Item.Value) },
			},
		})
	}
	var input element.Node
	if len(q.Choices) == 0 || q.Other {
		in := component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: T("Your answer"), AutoFocus: len(q.Choices) == 0},
				Value: state.Bind(typed, setTyped),
			},
			OnSubmit: answer,
		}}
		if q.Secret {
			in.Mask = '•'
		}
		if q.File {
			in.Hint = T("The contents of the file, or its path on the server's computer.")
		}
		if q.paste {
			in.Hint = T("Leave it empty to stop asking.")
		}
		input = component.Row(component.Props{Gap: 1, AlignItems: style.End},
			component.Box(component.Props{Style: Fill}, component.Input(in)),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: T("Answer"), Listeners: listen(func() { answer(typed) }),
				Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
			}}),
		)
	}
	return component.Col(component.Props{Gap: 1}, component.Text(q.Text), refused, choices, input)
})
