package link

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

// Tone says what an outcome or a notice means to the person.
type Tone uint8

const (
	Good   Tone = iota // It worked.
	Note               // Worth knowing.
	Warned             // It worked in part, or needs attention.
	Broke              // It failed.
)

// Need is something the person has to do before an action can work.
type Need uint8

const (
	NeedNone   Need = iota
	NeedSignIn      // The provider or account needs a sign-in.
	NeedModel       // No model is chosen, or no provider can serve one.
)

// Outcome is how an action went. Its sentences are the server's own wherever the server gives them. The zero Outcome is a success the
// screen shows by itself, because what it lists changed.
type Outcome struct {
	Tone   Tone
	Said   string    // What happened, in a sentence.
	Detail string    // More about it, such as each step, a path or an address. It may have several lines.
	Next   string    // What the person does about it.
	Field  string    // The field of a form the outcome is about.
	Ask    *Question // The server wants the person's word first: the action asks, and runs again with [Consented] true.
	Need   Need      // What the person has to do before the action can work.
	Of     string    // The profile Need is about, when it is not the window's.
	Err    error     // The error of a call that failed.
}

// OK reports whether the action worked, in full or in part.
func (o Outcome) OK() bool { return o.Tone != Broke }

// Text returns everything the outcome says, one part per line.
func (o Outcome) Text() string {
	var parts []string
	for _, part := range []string{o.Said, o.Detail, o.Next} {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "\n")
}

// Error makes a failed outcome an error, which a form shows until the person tries again.
func (o Outcome) Error() string { return o.Text() }

// Unwrap returns the error of the call that failed.
func (o Outcome) Unwrap() error { return o.Err }

// Did returns the outcome of a call that worked, with what the server said about it.
func Did(said string) Outcome { return Outcome{Said: said} }

// Judge returns the outcome of a response that carries its own verdict: ok says whether it worked, said is the server's sentence, and
// next is what the server says to do about a failure.
func Judge(ok bool, said, next string) Outcome {
	if ok {
		return Outcome{Said: said}
	}
	if said == "" {
		said = "The server did not say why."
	}
	return Outcome{Tone: Broke, Said: said, Next: next}
}

// Question asks the person before something happens. Its words are the server's where the server describes the consequence.
type Question struct {
	Title  string // What is about to happen, as a question.
	Text   string // What it means, in the server's words.
	Yes    string // The label of the answer that goes ahead, a verb such as "Delete".
	Danger bool   // It destroys something or widens what the agent may do.
}

type consentKey struct{}

// Consented reports whether the person confirmed the action's question, which a call passes on in its request.
func Consented(ctx context.Context) bool { return ctx.Value(consentKey{}) != nil }

// sentence returns what went wrong in err without the code and the wrapping a program reads.
func sentence(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, icebath.ErrMoved):
		return "The window moved to another server before this finished."
	case errors.Is(err, icebath.ErrClosed):
		return "The window is closing."
	}
	if cut(err) {
		return cutShort
	}
	if refusal, ok := icebath.RefusalOf(err); ok && refusal.Message != "" {
		return refusal.Message
	}
	if failed, ok := errors.AsType[*connect.Error](err); ok && failed.Message() != "" {
		return failed.Message()
	}
	return err.Error()
}

// Sentence returns what went wrong in err as the person reads it.
func Sentence(err error) string { return sentence(err) }

// broke returns why a stream broke, which is never nil.
func broke(err error) error {
	if err == nil {
		return errors.New("The server closed the stream. The window opens it again shortly.")
	}
	return err
}

// refused turns an error into an outcome, mapping each typed refusal to what the person can do about it. ask returns the question for
// a change that needs the person's consent, and is nil once the person answered one.
func refused(err error, ask func(said string) *Question) Outcome {
	if out, ok := errors.AsType[Outcome](err); ok {
		return out
	}
	out := Outcome{Tone: Broke, Said: sentence(err), Err: err}
	if errors.Is(err, context.Canceled) || connect.CodeOf(err) == connect.CodeCanceled {
		return Outcome{Tone: Note, Said: "Stopped.", Err: err}
	}
	refusal, ok := icebath.RefusalOf(err)
	if !ok {
		return out
	}
	switch {
	case refusal.Marked(icebath.DetailConfigConsent) && ask != nil:
		out.Ask = ask(refusal.Message)
	case refusal.Marked(icebath.DetailAgentProviderSignIn), refusal.Code == connect.CodeUnauthenticated:
		out.Need = NeedSignIn
	case refusal.Marked(icebath.DetailAgentNeedsModel), refusal.Marked(icebath.DetailAgentProviderNotConfigured):
		out.Need = NeedModel
	}
	return out
}
