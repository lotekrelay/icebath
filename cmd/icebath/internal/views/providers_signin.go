package views

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// providersSignInProps describe a sign-in dialog.
type providersSignInProps struct {
	// target is what the sign-in saves its account to, and method the way it signs in
	target providersTarget
	method *providerv1.SignInMethod
	// browser signs in by code in the browser instead, and title is the title of the account the sign-in adds, or empty so that the
	// account is named after the signed-in identity
	browser bool
	title   string
	// close closes the dialog
	close func()
}

// providersLine is one line a sign-in dialog shows: what the sign-in said, or what the client did for it.
type providersLine struct {
	// text is the line, and tone how it is meant
	text string
	tone core.Tone
	// own marks the client's own words, which are drawn quiet
	own bool
}

// providersShown is the link a sign-in shows and the code the user enters there.
type providersShown struct {
	// link is the address to open, and code the code to enter there, either of which may be missing
	link, code string
}

// providersQuestion is what a sign-in waits for the user to answer: a question, a file, or the address the browser ended on.
type providersQuestion struct {
	// seq tells the question from the ones before it
	seq int64
	// text is the question
	text string
	// secret masks the answer, file asks for a file, and pick asks for a local file by its path
	secret, file, pick bool
	// paste asks for the address the browser ended on, and needed says the sign-in finishes only with it
	paste, needed bool
	// refused says why the address pasted last was not taken, and redirect is the address the browser comes back to
	refused, redirect string
	// reply takes the answer
	reply chan string
}

// providersEnd is how a sign-in ended.
type providersEnd struct {
	// over says it ended
	over bool
	// signed is the account it saved, nil when it saved none
	signed *icebath.SignedIn
	// failed says why it saved none, advice what to do about it, and cancelled that the user stopped it
	failed    string
	advice    []string
	cancelled bool
}

// providersSignIn runs one provider sign-in on the server and shows its progress: the lines it says, the link to open and the code to
// enter there, each question when it arrives, the address the browser ended on when the sign-in needs it, and how it ended and what to
// do next. Closing the dialog or cancelling stops the sign-in.
var providersSignIn = m.Component(func(c *m.Ctx, p providersSignInProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	lines, setLines := m.UseUpdater(c, []providersLine(nil))
	shown, setShown := m.UseState(c, providersShown{})
	asked, setAsked := m.UseUpdater(c, []providersQuestion(nil))
	stage, setStage := m.UseState(c, "")
	end, setEnd := m.UseState(c, providersEnd{})
	away, setAway := m.UseState(c, false)
	stop := m.UseRef[context.CancelFunc](c, nil)
	target, method := p.target, p.method
	label := cmp.Or(target.label, method.GetSpec())

	m.UseEffect(c, func() m.Cleanup {
		life, leave := context.WithCancel(app.Context())
		ctx, cancel := context.WithCancel(life)
		stop.Current = cancel
		var counter atomic.Int64
		say := func(text string, tone core.Tone, own bool) {
			if text = strings.TrimSpace(kit.Clean(text)); text == "" {
				return
			}
			setLines(func(held []providersLine) []providersLine {
				return append(append(make([]providersLine, 0, len(held)+1), held...), providersLine{text: text, tone: tone, own: own})
			})
		}
		reason := func(err error) string {
			if err == nil {
				return ""
			}
			return app.Say(err)
		}
		wait := func(ctx context.Context, question providersQuestion) (string, error) {
			question.seq = counter.Add(1)
			question.reply = make(chan string, 1)
			setAsked(func(held []providersQuestion) []providersQuestion { return append(slices.Clone(held), question) })
			defer setAsked(func(held []providersQuestion) []providersQuestion {
				return slices.DeleteFunc(slices.Clone(held), func(open providersQuestion) bool { return open.seq == question.seq })
			})
			select {
			case text := <-question.reply:
				return text, nil
			case <-ctx.Done():
				return "", context.Cause(ctx)
			}
		}
		go func() {
			client := app.Client()
			if client == nil {
				setEnd(providersEnd{over: true, failed: app.Say(core.ErrOffline)})
				return
			}
			if method.GetReadsComputer() && client.BrowserElsewhere(life) {
				setAway(true)
			}
			settings := map[string]string{}
			if target.provider == "" && target.address != "" {
				settings["base_url"] = target.address
			}
			if p.browser {
				settings["browser"] = "true"
			}
			signed, err := client.SignIn(ctx, icebath.SignInOptions{
				Profile: target.profile, Provider: target.provider, Spec: cmp.Or(method.GetSpec(), target.kind),
				Method: cmp.Or(method.GetName(), method.GetType(), method.GetTitle()), Account: target.account, Title: p.title,
				Settings: settings,
				Say:      func(line string) { say(line, core.ToneInfo, false) },
				Show:     func(link, code string) { setShown(providersShown{link: link, code: code}) },
				Progress: func(progress icebath.SignInProgress) {
					switch progress.Stage {
					case icebath.SignInStarted:
						setStage(w.T("Waiting for the sign-in"))
					case icebath.SignInOpened:
						setStage(w.T("Waiting for you to finish in your browser"))
					case icebath.SignInOpenFailed:
						say(w.T("The link did not open in a browser here, so open it yourself. %s", reason(progress.Err)), core.ToneWarn, true)
					case icebath.SignInListening:
						setStage(w.T("Waiting for your browser to come back"))
					case icebath.SignInListenFailed:
						say(w.T("Your icebath client cannot wait here for the browser to come back, so paste the address it ends on below. %s",
							reason(progress.Err)), core.ToneWarn, true)
					case icebath.SignInListenEnded:
						say(w.T("Your icebath client stopped waiting for the browser to come back. Paste the address it ended on below."),
							core.ToneWarn, true)
					case icebath.SignInReturned:
						switch {
						case progress.Err != nil:
							say(w.T("Your browser came back, and its return could not reach the sign-in. %s", reason(progress.Err)), core.ToneWarn, true)
						case progress.Accepted:
							setStage(w.T("Finishing the sign-in"))
						default:
							say(w.T("Your browser came back from another sign-in. This one still waits for its own."), core.ToneWarn, true)
						}
					case icebath.SignInPasted:
						setStage(w.T("Finishing the sign-in"))
					}
				},
				Ask: func(ctx context.Context, question icebath.SignInQuestion) (string, error) {
					return wait(ctx, providersQuestion{text: question.Text, secret: question.Secret || question.File, file: question.File})
				},
				File: func(ctx context.Context, question icebath.SignInQuestion) (string, error) {
					return wait(ctx, providersQuestion{text: question.Text, file: true, pick: true})
				},
				Paste: func(ctx context.Context, paste icebath.SignInPaste) (string, error) {
					return wait(ctx, providersQuestion{paste: true, needed: paste.Needed, refused: paste.Refused, redirect: paste.Redirect})
				},
			})
			if life.Err() != nil {
				return
			}
			setEnd(providersEnded(app, w, signed, err))
			if signed != nil && target.done != nil {
				target.done(signed.Provider.GetName())
			}
		}()
		return leave
	}, m.OnMount)

	cancel := func() {
		if stop.Current != nil {
			stop.Current()
		}
	}
	closing := func() {
		cancel()
		p.close()
	}
	openLink := func() {
		if shown.link != "" {
			nav.Link(shown.link)
		}
	}
	copyLink := func() { providersCopied(app, clip, w, w.T("link"), shown.link) }
	copyCode := func() { providersCopied(app, clip, w, w.T("code"), shown.code) }
	linkKey := "c"
	if shown.code != "" {
		linkKey = "C"
	}
	keys := func(ev *m.KeyEvent) {
		if ev.PropagationStopped() || ev.DefaultPrevented() {
			return
		}
		took := true
		switch {
		case ev.Matches("o") && shown.link != "":
			openLink()
		case ev.Matches("c") && shown.code != "":
			copyCode()
		case ev.Matches(linkKey) && shown.link != "":
			copyLink()
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	said := make([]m.Node, 0, len(lines)+3)
	said = append(said, providersNodes(kit.Quiet(th, method.GetAbout()))...)
	if away {
		said = append(said, m.Text(w.T("This method uses the sign-ins, programs, and credential files on the server host, not your local machine."),
			m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	if method.GetExclusive() {
		said = append(said, kit.Quiet(th, w.T("Signing in with an identity ends its earlier sign-ins, so a second account for the same identity adds nothing.")))
	}
	for n, line := range lines {
		ink := th.FG
		switch {
		case line.tone != core.ToneInfo:
			ink = kit.Tone(th, line.tone)
		case line.own:
			ink = th.FGSecondary
		}
		said = append(said, m.Text(line.text, m.NewStyle().FGColor(ink).WrapMode(m.WrapWord)).Key("line-"+strconv.Itoa(n)))
	}
	body := []m.Node{
		m.ScrollView(m.ScrollViewProps{ID: "signin-said", FollowEnd: true, Style: m.NewStyle().WPct(100).MaxH(max(4, win.H-22))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, said...)),
	}
	if shown.link != "" {
		body = append(body, m.Col(m.Props{Key: "link", Style: m.NewStyle().WPct(100)},
			kit.Title(th, w.T("Open this link")),
			m.Text(kit.Clean(shown.link), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapChar).Link(shown.link)),
			kit.Buttons("signin-link",
				kit.Action{Key: "o", Title: w.T("open link"), Main: true, Run: openLink},
				kit.Action{Key: linkKey, Title: w.T("copy link"), Run: copyLink}),
		))
	}
	if shown.code != "" {
		body = append(body, m.Col(m.Props{Key: "code", Style: m.NewStyle().WPct(100)},
			kit.Title(th, w.T("Enter this code there")),
			m.Text(kit.Clean(shown.code), m.NewStyle().Bold().FGColor(th.Primary).WrapMode(m.WrapChar)),
			kit.Buttons("signin-code", kit.Action{Key: "c", Title: w.T("copy code"), Run: copyCode}),
		))
	}
	for n, question := range asked {
		body = append(body, providersAnswer(providersAnswerProps{question: question, first: n == len(asked)-1}).Key("ask-"+
			strconv.FormatInt(question.seq, 10)))
	}
	var foot m.Node
	if end.over {
		body = append(body, providersOutcome(th, w, end, label))
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "signin-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true, OnClick: p.close}))
	} else {
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: cmp.Or(stage, w.T("Starting the sign-in"))}),
			m.Spacer(),
			m.Button(m.ButtonProps{ID: "signin-cancel", Label: w.T("Cancel"), Variant: m.ButtonFlat, Role: m.RoleDanger, Compact: true,
				AutoFocus: len(asked) == 0, OnClick: cancel}))
	}
	body = append(body, foot)
	title := w.T("Connect %s", label)
	if target.account != "" {
		title = w.T("Sign in to %s again", cmp.Or(target.accountTitle, target.account))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: title, Subtitle: kit.OneLine(cmp.Or(method.GetTitle(), method.GetName())),
		Width: kit.DialogWidth(win.W, 88), OnClose: closing, HideClose: true},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1), OnKeyDown: keys}, body...))
})

// providersEnded returns how a sign-in ended from what it returned.
func providersEnded(app *core.App, w *lang.Language, signed *icebath.SignedIn, err error) providersEnd {
	end := providersEnd{over: true, signed: signed}
	if signed != nil {
		return end
	}
	if err == nil {
		err = icebath.ErrSignInCut
	}
	var failed *icebath.SignInError
	switch {
	case errors.As(err, &failed):
		end.failed, end.advice = failed.Reason, failed.Advice
		end.cancelled = failed.Failure == providerv1.SignInFailure_SIGN_IN_FAILURE_CANCELLED
		if end.failed == "" && len(end.advice) == 0 {
			end.failed = app.Say(failed)
		}
	case errors.Is(err, context.Canceled):
		end.cancelled, end.failed = true, w.T("The sign-in was cancelled.")
	default:
		end.failed = app.Say(err)
	}
	return end
}

// providersOutcome draws how a sign-in ended: the account it saved, or why it saved none and what to do about it.
func providersOutcome(th m.Theme, w *lang.Language, end providersEnd, label string) m.Node {
	if signed := end.signed; signed != nil {
		who := kit.OneLine(cmp.Or(signed.Identity, signed.Account.GetTitle(), signed.Account.GetName()))
		where := label
		if signed.Provider != nil {
			where = providersLabel(signed.Provider)
		}
		text := w.T("Signed in to %s as %s.", where, who)
		switch {
		case signed.Again:
			text = w.T("Signed in to %s again as %s.", where, who)
		case signed.Added:
			text = w.T("Added %s and signed in as %s.", where, who)
		}
		return m.Text(text, m.NewStyle().FGColor(th.Success).WrapMode(m.WrapWord)).Key("outcome")
	}
	ink := th.Error
	if end.cancelled {
		ink = th.FGSecondary
	}
	return m.Col(m.Props{Key: "outcome", Style: m.NewStyle().WPct(100).GapAll(1)}, providersNodes(
		m.Text(kit.Clean(cmp.Or(end.failed, w.T("The sign-in ended without saving an account."))), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord)),
		kit.Items(th, core.ToneWarn, end.advice...),
	)...)
}

// providersAnswerProps describe one question in a sign-in.
type providersAnswerProps struct {
	// question is the question, and first says the dialog puts the cursor in it
	question providersQuestion
	first    bool
}

// providersAnswer asks one question for a sign-in and passes the answer on: masked when secret, a local file picked or typed by
// path, or the address where the browser ended.
var providersAnswer = m.Component(func(c *m.Ctx, p providersAnswerProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	value, setValue := m.UseState(c, "")
	problem, setProblem := m.UseState(c, "")
	browsing, setBrowsing := m.UseState(c, false)
	q := p.question
	id := "signin-answer-" + strconv.FormatInt(q.seq, 10)
	reply := func(text string) {
		select {
		case q.reply <- text:
		default:
		}
	}
	send := func(text string) {
		if q.pick {
			path, err := providersPicked(w, text)
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			text = path
		}
		reply(text)
	}
	label, hint := kit.Clean(q.text), ""
	switch {
	case q.paste && q.needed:
		label = w.T("Paste the address your browser ended on, even when it did not load.")
	case q.paste:
		label = w.T("If your browser ends on an address that does not load, paste that address here.")
	case q.pick:
		hint = w.T("The file's path on this host")
	case q.file:
		hint = w.T("The file's contents, or its path on the server host")
	}
	if q.paste && q.redirect != "" {
		hint = w.T("An address that starts with %s", q.redirect)
	}
	rows := []m.Node{m.Text(label, m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))}
	if q.refused != "" {
		rows = append(rows, m.Text(kit.Clean(q.refused), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	rows = append(rows, m.Input(m.InputProps{ID: id, AutoFocus: p.first, Value: &value, Placeholder: hint, Password: q.secret, Error: problem,
		OnChange: func(next string) {
			setValue(next)
			setProblem("")
		},
		OnSubmit: send, Style: m.NewStyle().WPct(100)}))
	buttons := []m.Node{m.Button(m.ButtonProps{ID: id + "-send", Label: w.T("Send"), Variant: m.ButtonSolid, Compact: true,
		OnClick: func() { send(value) }})}
	if q.pick {
		browse := w.T("Browse")
		if browsing {
			browse = w.T("Hide the files")
		}
		buttons = append(buttons,
			m.Button(m.ButtonProps{ID: id + "-browse", Label: browse, Variant: m.ButtonFlat, Compact: true, OnClick: func() { setBrowsing(!browsing) }}),
			m.Button(m.ButtonProps{ID: id + "-other", Label: w.T("Answer another way"), Variant: m.ButtonFlat, Compact: true,
				OnClick: func() { reply("") }}))
	}
	if q.paste && !q.needed {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: id + "-skip", Label: w.T("Not needed"), Variant: m.ButtonFlat, Compact: true,
			OnClick: func() { reply("") }}))
	}
	rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).WrapItems()}, buttons...))
	if q.pick && browsing {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			home = "."
		}
		rows = append(rows, m.FilePicker(m.FilePickerProps{DefaultDir: home, ShowSize: true, FileAllowed: true, Height: 10, ID: id + "-files",
			AutoFocus: true, Style: m.NewStyle().WPct(100),
			OnSelect: func(path string) {
				setValue(path)
				setBrowsing(false)
				send(path)
			}}))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)
})

// providersPicked returns the file at path the user gave for a question that asks for one, with "~" read as the user's home folder,
// or why the sign-in cannot take it.
func providersPicked(w *lang.Language, path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New(w.T("Type the file's path, or pick it with Browse."))
	}
	if path == "~" || strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			path = filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", errors.New(w.T("%s does not exist.", path))
	case errors.Is(err, fs.ErrPermission):
		return "", errors.New(w.T("Permission denied reading %s.", path))
	case err != nil:
		return "", errors.New(w.T("%s cannot be read.", path))
	case !info.Mode().IsRegular():
		return "", errors.New(w.T("%s is not a file.", path))
	case info.Size() > icebath.SignInFileMost:
		return "", errors.New(w.T("%s is larger than the %s a sign-in takes.", path, w.Size(float64(icebath.SignInFileMost))))
	}
	return path, nil
}
