// Package signin signs the person in to anything the server has a sign-in for: a model provider, an MCP server, an extension, a tool's
// account or a program's own account. It is one engine for every place. The subjects, the ways to sign in, the questions and every
// sentence come from the server, and nothing here knows a provider by name.
//
// # Showing a sign-in
//
// [Panel] is the whole sign-in for one subject, drawn where it is put: the ways to sign in, then what the chosen way shows and asks,
// then why it failed with what the person typed still there. Done runs once the subject is signed in to:
//
//	signin.Panel(signin.Props{
//		Subject: icebath.SignInSubject{Kind: icebath.SignInMCP, Name: "linear"},
//		Done:    func(signed *icebath.SignedIn) { closeIt() },
//	})
//
// [Dialog] is the same in a dialog of its own, for a button on a page. Keep the subject in the page's state and show the dialog while
// it is set.
//
// # Another profile
//
// A sign-in goes to the window's profile. A conversation of another profile gives [Props.Profile], and the hooks take the profile as their
// first argument. [In] does the same for a whole dialog, such as [Connect] or setup.Model. An action that needs a sign-in in another
// profile says which one in link.Outcome.Of.
//
// # When an action needs a sign-in first
//
// An action that fails because a sign-in is missing opens [Needed], which a place hands to the window in shell.Place.Sheets for
// link.NeedSignIn. It asks the server which subjects need a sign-in. When it settles, the window runs the action again.
//
// # What a sign-in saved
//
// [Load] reads a subject with the state of its sign-in, and [State] and [Facts] draw it. [UseSignOut] and [UseRenew] remove and renew
// what was saved. They show the server's own sentence.
//
// # A sign-in other work began
//
// McpService.Add signs in to a new server while its own stream runs. [Follow] does this client's part of such a sign-in for the newest
// step that stream sent, and stops when it is taken off the screen.
package signin

import (
	"cmp"
	"context"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// whose is the profile a sign-in is for, which everything inside [In] signs in to.
var whose = state.NewContext("")

// In has every sign-in inside body go to a profile, for a dialog about another profile than the window's. An empty profile is the window's.
func In(profile string, body element.Node) element.Node { return element.Provide(whose, profile, body) }

// Within is a hook that returns the profile everything here is for, empty for the window's.
func Within(c *state.Ctx) string { return state.Use(c, whose) }

// Load is a hook that reads a subject with the state of its sign-in and the ways to sign in. look also asks a program that alone knows
// its own account, which starts it and takes seconds.
func Load(c *state.Ctx, profile string, subject icebath.SignInSubject, look bool) link.Data[*signinv1.SignIn] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (*signinv1.SignIn, error) {
		listed, err := signinv1connect.NewSignInServiceClient(conn).List(ctx, &signinv1.ListRequest{Profile: profile, Subject: subjectOf(subject), Look: look})
		if err != nil {
			return nil, err
		}
		if len(listed.GetSignIns()) == 0 {
			return nil, link.Outcome{Tone: link.Broke, Said: "The server has no sign-in for " + subject.Name + "."}
		}
		return listed.GetSignIns()[0], nil
	}, profile, subject, look)
}

// List is a hook that reads every subject of a kind, or every subject when kind is empty.
func List(c *state.Ctx, profile, kind string) link.Data[[]*signinv1.SignIn] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) ([]*signinv1.SignIn, error) {
		listed, err := signinv1connect.NewSignInServiceClient(conn).List(ctx, &signinv1.ListRequest{Profile: profile, Subject: &signinv1.Subject{Kind: kind}})
		return listed.GetSignIns(), err
	}, profile, kind)
}

// UseSignOut is a hook for removing what a sign-in saved. title names the subject in the question it asks first.
func UseSignOut(c *state.Ctx, profile, title string, done func()) link.Doing[icebath.SignInSubject, struct{}] {
	return link.Do(c, link.Act[icebath.SignInSubject]{Name: "Sign out",
		Ask: func(icebath.SignInSubject) *link.Question {
			return &link.Question{Title: "Sign out of " + title + "?", Text: "The server deletes what the sign-in saved. You sign in again to use it.", Yes: "Sign out", Danger: true}
		},
		Done: func(icebath.SignInSubject, link.Outcome) { done() },
		Call: func(ctx context.Context, conn link.Conn, subject icebath.SignInSubject) (link.Outcome, error) {
			out, err := signinv1connect.NewSignInServiceClient(conn).SignOut(ctx, &signinv1.SignOutRequest{Profile: profile, Subject: subjectOf(subject)})
			return link.Did(out.GetSaid()), err
		}})
}

// UseRenew is a hook for renewing what a sign-in saved, or checking it again where nothing is renewed.
func UseRenew(c *state.Ctx, profile string, done func()) link.Doing[icebath.SignInSubject, struct{}] {
	return link.Do(c, link.Act[icebath.SignInSubject]{Name: "Renew the sign-in",
		Done: func(icebath.SignInSubject, link.Outcome) { done() },
		Call: func(ctx context.Context, conn link.Conn, subject icebath.SignInSubject) (link.Outcome, error) {
			out, err := signinv1connect.NewSignInServiceClient(conn).Renew(ctx, &signinv1.RenewRequest{Profile: profile, Subject: subjectOf(subject)})
			tone := link.Good
			if state, _ := State(out.GetSignIn()); err == nil && state != ui.Good {
				tone = link.Warned
			}
			return link.Outcome{Tone: tone, Said: out.GetSaid()}, err
		}})
}

// State says how a subject's sign-in stands, as a mark and its word.
func State(s *signinv1.SignIn) (ui.State, string) {
	switch s.GetState() {
	case signinv1.State_STATE_SIGNED_IN:
		return ui.Good, "Signed in"
	case signinv1.State_STATE_SIGNED_OUT:
		return ui.Off, "Not signed in"
	case signinv1.State_STATE_REVOKED:
		return ui.Failed, "Sign in again"
	case signinv1.State_STATE_CHANGED:
		return ui.Attention, "Changed, sign in again"
	case signinv1.State_STATE_UNNEEDED:
		return ui.Good, "Needs no sign-in"
	}
	return ui.Plain, "Not asked yet"
}

// Facts returns what the server says about a subject's sign-in.
func Facts(words *lang.Language, s *signinv1.SignIn) []ui.Fact {
	mark, word := State(s)
	first := ui.Fact{Label: "Sign-in", Value: word, State: mark}
	for _, note := range []string{s.GetDetail(), s.GetUnready()} {
		if note != "" {
			first.Notes = append(first.Notes, note)
		}
	}
	facts := []ui.Fact{first}
	if s.GetIdentity() != "" {
		facts = append(facts, ui.Fact{Label: "Signed in as", Value: s.GetIdentity()})
	}
	if s.GetExpires() != nil {
		expires := ui.Fact{Label: "Runs out", Value: words.When(s.GetExpires().AsTime().Local())}
		if s.GetRenews() {
			expires.Notes = []string{"The server renews it by itself."}
		}
		facts = append(facts, expires)
	}
	for _, d := range s.GetDetails() {
		if d.GetValue() != "" {
			facts = append(facts, ui.Fact{Label: d.GetName(), Value: d.GetValue()})
		}
	}
	for _, missing := range s.GetMissingScopes() {
		facts = append(facts, ui.Fact{Label: "Permission missing", Value: missing, State: ui.Attention})
	}
	return facts
}

func subjectOf(s icebath.SignInSubject) *signinv1.Subject {
	return &signinv1.Subject{Kind: s.Kind, Name: s.Name, Account: s.Account}
}

// DialogProps configures a [Dialog].
type DialogProps struct {
	Props
	Title string // What the dialog is for, such as "Connect Acme". Empty says "Sign in".
	Close func() // Runs when the person closes the dialog.
}

// Dialog is a [Panel] in a dialog of its own. It closes by itself once the sign-in worked.
func Dialog(p DialogProps) element.Node {
	done := p.Done
	p.Done = func(signed *icebath.SignedIn) {
		p.Close()
		if done != nil {
			done(signed)
		}
	}
	return Frame(cmp.Or(p.Title, "Sign in"), p.Close, Panel(p.Props))
}

// Frame is the dialog every step of connecting something shows in. What is in it takes the keyboard as it changes, since nothing behind
// the dialog can have it.
func Frame(title string, shut func(), body element.Node) element.Node {
	return ui.Dialog(component.DialogProps{Title: title, Width: style.Clamp(40, style.Full-6, 88),
		Open: state.Bind(true, func(bool) { shut() })}, Holding(body))
}

// Holding gives the keyboard to each part of body as it comes on screen. It is for content that alone has the keyboard, such as a
// dialog's.
func Holding(body element.Node) element.Node {
	return element.Provide(ui.Here, ui.Trail{Open: func(string, string) {}, Back: func() {}, Come: func() {}, Take: func() bool { return true }}, body)
}

// waited says how long something has gone on, once that is worth saying.
var waited = component.New(func(c *state.Ctx, since time.Time) element.Node {
	now, tick := state.UseState(c, time.Now())
	state.UseInterval(c, time.Second, func() { tick(time.Now()) })
	words := link.Words(c)
	if gone := now.Sub(since); !since.IsZero() && gone >= 5*time.Second {
		return ui.Quiet(words.Span(gone.Round(time.Second)), ui.Line, style.Style{FlexShrink: style.Off})
	}
	return nil
})
