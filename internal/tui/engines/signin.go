package engines

import (
	"context"
	"fmt"
	"strings"
	"sync"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// SignInRequest opens the universal SignIn dialog for any subject kind
// (provider, provider_kind, mcp, extension, tool, program).
type SignInRequest struct {
	Kind    string
	Name    string
	Account string
	Method  string
	Title   string
}

type signInState struct {
	Rev          uint64
	Running      bool
	Done         bool
	Err          string
	Identity     string
	Lines        []string
	StatusLine   string
	Link         string
	Code         string
	Question     *icebath.SignInQuestion
	AskFile      bool
	AskPaste     bool
	PasteNeeded  bool
	PasteMsg     string
	PasteRefused string
}

type signInFlow struct {
	mu      sync.Mutex
	store   *state.Store[signInState]
	cancel  context.CancelFunc
	askCh   chan string
	pasteCh chan string
	rev     uint64
}

func newSignInFlow() *signInFlow {
	return &signInFlow{
		store: state.NewStore(signInState{}),
	}
}

func (f *signInFlow) update(fn func(*signInState)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur := f.store.Get()
	fn(&cur)
	f.rev++
	cur.Rev = f.rev
	cur.Lines = append([]string(nil), cur.Lines...)
	f.store.Set(cur)
}

func (f *signInFlow) reset() {
	f.stop()
	f.mu.Lock()
	f.rev++
	r := f.rev
	f.askCh = nil
	f.pasteCh = nil
	f.mu.Unlock()
	f.store.Set(signInState{Rev: r})
}

func (f *signInFlow) start(r *rt.Runtime, req SignInRequest) {
	f.stop()
	cli := r.Client()
	if cli == nil {
		f.update(func(s *signInState) {
			*s = signInState{Err: "Disconnected from server"}
		})
		return
	}
	ctx, cancel := context.WithCancel(r.Ctx())
	f.mu.Lock()
	f.cancel = cancel
	f.askCh = nil
	f.pasteCh = nil
	f.mu.Unlock()

	f.update(func(s *signInState) {
		*s = signInState{Running: true}
	})

	go func() {
		res, err := cli.SignIn(ctx, icebath.SignInOptions{
			Subject: icebath.SignInSubject{
				Kind:    req.Kind,
				Name:    req.Name,
				Account: req.Account,
			},
			Method: req.Method,
			Title:  req.Title,
			Say: func(line string) {
				line = strings.TrimSpace(line)
				if line == "" {
					return
				}
				f.update(func(s *signInState) {
					s.Lines = append(s.Lines, line)
				})
			},
			Show: func(link, code string) {
				f.update(func(s *signInState) {
					s.Link = link
					s.Code = code
				})
			},
			Progress: func(pr icebath.SignInProgress) {
				msg := describeSignInProgress(pr)
				if msg == "" {
					return
				}
				f.update(func(s *signInState) {
					s.StatusLine = msg
				})
			},
			Ask: func(qctx context.Context, q icebath.SignInQuestion) (string, error) {
				ch := make(chan string, 1)
				f.mu.Lock()
				f.askCh = ch
				f.mu.Unlock()
				f.update(func(s *signInState) {
					qc := q
					s.Question = &qc
					s.AskFile = false
				})
				ans, waitErr := waitSignInChannel(qctx, ch)
				f.mu.Lock()
				if f.askCh == ch {
					f.askCh = nil
				}
				f.mu.Unlock()
				f.update(func(s *signInState) {
					s.Question = nil
					s.AskFile = false
				})
				return ans, waitErr
			},
			File: func(qctx context.Context, q icebath.SignInQuestion) (string, error) {
				ch := make(chan string, 1)
				f.mu.Lock()
				f.askCh = ch
				f.mu.Unlock()
				f.update(func(s *signInState) {
					qc := q
					s.Question = &qc
					s.AskFile = true
				})
				ans, waitErr := waitSignInChannel(qctx, ch)
				f.mu.Lock()
				if f.askCh == ch {
					f.askCh = nil
				}
				f.mu.Unlock()
				f.update(func(s *signInState) {
					s.Question = nil
					s.AskFile = false
				})
				return ans, waitErr
			},
			Paste: func(qctx context.Context, p icebath.SignInPaste) (string, error) {
				ch := make(chan string, 1)
				f.mu.Lock()
				f.pasteCh = ch
				f.mu.Unlock()
				f.update(func(s *signInState) {
					s.AskPaste = true
					s.PasteNeeded = p.Needed
					s.PasteMsg = p.Redirect
					s.PasteRefused = p.Refused
				})
				ans, waitErr := waitSignInChannel(qctx, ch)
				f.mu.Lock()
				if f.pasteCh == ch {
					f.pasteCh = nil
				}
				f.mu.Unlock()
				f.update(func(s *signInState) {
					s.AskPaste = false
					s.PasteRefused = ""
				})
				return ans, waitErr
			},
		})
		f.update(func(s *signInState) {
			s.Running = false
			s.Question = nil
			s.AskFile = false
			s.AskPaste = false
			s.PasteRefused = ""
			if err != nil {
				if ctx.Err() == nil {
					s.Err = rt.DescribeError(err).Message
				}
				return
			}
			s.Done = true
			s.StatusLine = ""
			if res != nil {
				s.Identity = res.Identity
			}
		})
	}()
}

func waitSignInChannel(ctx context.Context, ch <-chan string) (string, error) {
	select {
	case ans := <-ch:
		return ans, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (f *signInFlow) submitAsk(val string) {
	f.mu.Lock()
	ch := f.askCh
	f.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- val:
	default:
	}
}

func (f *signInFlow) submitPaste(val string) {
	f.mu.Lock()
	ch := f.pasteCh
	f.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- val:
	default:
	}
}

func (f *signInFlow) stop() {
	f.mu.Lock()
	cancel := f.cancel
	f.cancel = nil
	f.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func describeSignInProgress(pr icebath.SignInProgress) string {
	switch pr.Stage {
	case icebath.SignInOpened:
		return "Opened sign-in link in browser"
	case icebath.SignInOpenFailed:
		return "Could not open browser automatically — open or copy the link above"
	case icebath.SignInListening:
		return "Waiting for browser redirect..."
	case icebath.SignInListenFailed, icebath.SignInListenEnded:
		return "Paste the final redirect URL from your browser below"
	case icebath.SignInReturned:
		if pr.Accepted {
			return "Browser sign-in received"
		}
		return "Waiting for matching browser redirect..."
	case icebath.SignInPasted:
		return "Redirect URL accepted"
	default:
		return ""
	}
}

// SignInDialogProps configures the universal SignIn modal dialog.
type SignInDialogProps struct {
	Runtime *rt.Runtime
	Request *SignInRequest
	OnClose func()
	OnDone  func(identity string)
}

const signInOtherSentinel = "__icebath_other__"

// SignInDialog renders the universal SignInService modal for every sign-in subject across the server.
var SignInDialog = component.New(func(c *state.Ctx, p SignInDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	flowRef := state.UseRef(c, newSignInFlow())
	flow := flowRef.Current
	snap := state.Use(c, flow.store)

	choiceVal, setChoiceVal := state.UseState(c, "")
	inputVal, setInputVal := state.UseState(c, "")
	pasteVal, setPasteVal := state.UseState(c, "")
	copiedLabel, setCopiedLabel := state.UseState(c, "")

	reqKey := ""
	if p.Request != nil {
		reqKey = p.Request.Kind + ":" + p.Request.Name + ":" + p.Request.Account + ":" + p.Request.Method
	}
	state.UseEffect(c, func() state.Cleanup {
		if p.Request == nil {
			flow.reset()
			return nil
		}
		setChoiceVal("")
		setInputVal("")
		setPasteVal("")
		setCopiedLabel("")
		flow.start(p.Runtime, *p.Request)
		return func() { flow.reset() }
	}, state.On(reqKey))

	if p.Request == nil {
		return nil
	}

	title := "Sign in"
	if p.Request.Name != "" {
		title = fmt.Sprintf("Sign in · %s", p.Request.Name)
	}

	copyText := func(what, val string) {
		if curApp == nil || val == "" {
			return
		}
		if err := curApp.Clipboard().Write(val); err == nil {
			setCopiedLabel("Copied " + what)
		} else {
			setCopiedLabel("Copied " + what + " in app")
		}
	}

	var body []element.Node

	// Verification link & code rendered cleanly with flat hairline separation (zero bordered card inside modal).
	if snap.Link != "" || snap.Code != "" {
		var linkRows []element.Node
		if snap.Link != "" {
			linkRows = append(linkRows, component.Row(component.Props{
				Width:          style.Full,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				Gap:            2,
			},
				component.Text(snap.Link, style.Style{FG: t.Primary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				kit.SecondaryBtn("signin-copy-link", "Copy link", style.ToneAuto, func() { copyText("link", snap.Link) }),
			))
		}
		if snap.Code != "" {
			linkRows = append(linkRows, component.Row(component.Props{
				Width:          style.Full,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				Gap:            2,
			},
				component.Text("Code: "+snap.Code, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				kit.SecondaryBtn("signin-copy-code", "Copy code", style.ToneAuto, func() { copyText("code", snap.Code) }),
			))
		}
		if copiedLabel != "" {
			linkRows = append(linkRows, component.Text(copiedLabel, style.Style{FG: t.Success}))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1}, linkRows...), kit.Hairline(t, 1))
	}

	for _, line := range snap.Lines {
		body = append(body, component.Text(line, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}

	submitQuestion := func() {
		q := snap.Question
		if q == nil {
			return
		}
		if q.Confirm {
			flow.submitAsk("yes")
			return
		}
		val := inputVal
		if len(q.Choices) > 0 {
			sel := choiceVal
			if sel == "" {
				sel = q.Choices[0].Value
			}
			if !q.Other || sel != signInOtherSentinel {
				val = sel
			}
		}
		flow.submitAsk(val)
		setInputVal("")
		setChoiceVal("")
	}

	if snap.Question != nil {
		q := snap.Question
		body = append(body, component.Text(q.Text, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord}))
		if len(q.Choices) > 0 {
			var opts []component.Choice[string]
			for _, ch := range q.Choices {
				lbl := ch.Title
				if lbl == "" {
					lbl = ch.Value
				}
				if ch.About != "" {
					lbl += " — " + ch.About
				}
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: lbl}, Value: ch.Value})
			}
			if q.Other {
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: "Other (type custom value)"}, Value: signInOtherSentinel})
			}
			curChoice := choiceVal
			if curChoice == "" {
				curChoice = q.Choices[0].Value
			}
			body = append(body, component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "signin-choice",
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
					},
					Value: state.Bind(curChoice, setChoiceVal),
				},
				Choices:     component.Choices[string]{Options: opts},
				Placeholder: "Choose an option",
			}))
			if q.Other && curChoice == signInOtherSentinel {
				var mask rune
				if q.Secret {
					mask = '•'
				}
				body = append(body, component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{
								ID:        "signin-input",
								Width:     style.Full,
								Material:  style.Panel,
								Elevation: style.Flat,
								AutoFocus: true,
							},
							Value: state.Bind(inputVal, setInputVal),
						},
						Placeholder: "Enter custom value...",
						OnSubmit:    func(string) { submitQuestion() },
					},
					Mask: mask,
				}))
			}
		} else if !q.Confirm {
			placeholder := "Enter answer..."
			var mask rune
			if snap.AskFile {
				placeholder = "File path on this computer..."
			} else if q.Secret {
				placeholder = "Secret token or key..."
				mask = '•'
			}
			body = append(body, component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "signin-input",
							Width:     style.Full,
							Material:  style.Panel,
							Elevation: style.Flat,
							AutoFocus: true,
						},
						Value: state.Bind(inputVal, setInputVal),
					},
					Placeholder: placeholder,
					OnSubmit:    func(string) { submitQuestion() },
				},
				Mask: mask,
			}))
		}
	}

	if snap.AskPaste {
		if snap.Question != nil {
			body = append(body, kit.Hairline(t, 1))
		}
		pastePrompt := "If the browser redirect did not complete automatically, paste the URL here:"
		if snap.PasteNeeded {
			pastePrompt = "Paste the browser redirect URL to complete sign-in:"
		}
		placeholder := "http://127.0.0.1:..."
		if snap.PasteMsg != "" {
			placeholder = snap.PasteMsg
		}
		body = append(body, component.Text(pastePrompt, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord}))
		if snap.PasteRefused != "" {
			body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(snap.PasteRefused, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		body = append(body, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "signin-paste",
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: snap.Question == nil,
					},
					Value: state.Bind(pasteVal, setPasteVal),
				},
				Placeholder: placeholder,
				OnSubmit: func(v string) {
					flow.submitPaste(v)
					setPasteVal("")
				},
			},
		}))
	}

	if snap.Running && snap.Question == nil && !snap.AskPaste {
		lbl := snap.StatusLine
		if lbl == "" {
			lbl = "Waiting for sign-in..."
		}
		body = append(body, kit.LoadingRow(t, lbl))
	} else if snap.Running && snap.StatusLine != "" {
		body = append(body, component.Text(snap.StatusLine, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}

	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if snap.Done {
		msg := "Signed in"
		if snap.Identity != "" {
			msg = "Signed in as " + snap.Identity
		}
		body = append(body, kit.TintPanel(t, style.Success, 2, 0,
			component.Text(msg, style.Style{FG: t.Success, Attrs: style.Bold}),
		))
	}

	handleClose := func() {
		flow.stop()
		setInputVal("")
		setChoiceVal("")
		setPasteVal("")
		if snap.Done && p.OnDone != nil {
			p.OnDone(snap.Identity)
		}
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	// Footer order: secondary [ Cancel ] on left, primary [ Submit / Continue / Done ] on right.
	var actions []element.Node
	if snap.Done {
		actions = append(actions, kit.PrimaryBtn("signin-done", "Done", style.Primary, handleClose))
	} else {
		actions = append(actions, kit.SecondaryBtn("signin-cancel", "Cancel", style.ToneAuto, func() {
			flow.stop()
			setInputVal("")
			setChoiceVal("")
			setPasteVal("")
			if p.OnClose != nil {
				p.OnClose()
			}
		}))
		if snap.Question != nil {
			lbl := "Submit"
			if snap.Question.Confirm {
				lbl = "Continue"
			}
			actions = append(actions, kit.PrimaryBtn("signin-submit", lbl, style.Primary, submitQuestion))
		} else if snap.AskPaste {
			actions = append(actions, kit.PrimaryBtn("signin-submit", "Submit", style.Primary, func() {
				flow.submitPaste(pasteVal)
				setPasteVal("")
			}))
		}
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "signin-dialog",
		Title:    title,
		MaxWidth: 68,
		OnClose:  handleClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
