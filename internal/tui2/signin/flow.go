package signin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
)

// attempt is one try to sign in: the way, and what the person said before it started.
type attempt struct {
	profile  string
	subject  icebath.SignInSubject
	method   string
	title    string            // The title of the new account.
	settings map[string]string // Settings of the way, such as the address of a server.
	draft    string
	away     bool    // The person's browser is on another computer than this one, whatever the client finds.
	replay   []reply // Answers given before, which are given again to the same questions.
}

// reply is an answer the person gave to a question of a sign-in. It is kept only while the sign-in is on screen.
type reply struct{ question, text string }

// view is what a sign-in shows now.
type view struct {
	began      time.Time
	lines      []string // What the sign-in says, in order.
	link, code string
	opened     string // What became of the link: that the browser opened it, or why it did not.
	unopened   bool   // The link did not open here.
	returned   bool   // The browser came back, and the sign-in finishes.

	asked  *asked   // The question that waits, or the one answered last while nothing came after it.
	paste  *pasting // The offer to paste the address the browser ended on.
	given  []reply  // Every answer of this attempt.
	failed *failure
}

// asked is a question of a sign-in. answer is nil once the person answered it or it closed.
type asked struct {
	icebath.SignInQuestion
	answer func(string)
}

// pasting is an offer to paste an address.
type pasting struct {
	icebath.SignInPaste
	busy   bool
	answer func(string)
}

// failure is how a sign-in ended without signing in.
type failure struct {
	link.Outcome
	kind signinv1.Failure
}

// flow runs one attempt after another and keeps what they show. The SDK drives the sign-in and calls the methods below from goroutines
// of its own.
type flow struct {
	browse func(ctx context.Context, address string) error // Opens a link on this computer.
	now    *state.Store[view]
	replay *state.Store[[]reply]
}

func newFlow(browse func(ctx context.Context, address string) error) *flow {
	return &flow{browse: browse, now: state.NewStore(view{}), replay: state.NewStore[[]reply](nil)}
}

func (f *flow) change(do func(*view)) {
	f.now.Update(func(v view) view { do(&v); return v })
}

// options returns the callbacks for the SDK.
func (f *flow) options(away bool) icebath.SignInOptions {
	opts := icebath.SignInOptions{Open: f.browse, Ask: f.ask, File: f.file, Paste: f.paste, Progress: f.progress,
		Say: func(line string) { f.change(func(v *view) { v.lines = append(slices.Clip(v.lines), line) }) },
		Show: func(link, code string) {
			f.change(func(v *view) {
				if v.link != link {
					v.opened, v.unopened = "", false
				} else if code == "" {
					code = v.code // A step that opens the link leaves out the code an earlier one gave for it.
				}
				v.link, v.code, v.asked = link, code, open(v.asked)
			})
		}}
	if away {
		opts.Browser = icebath.BrowserAway
	}
	return opts
}

// open returns q while it still waits for an answer.
func open(q *asked) *asked {
	if q == nil || q.answer == nil {
		return nil
	}
	return q
}

// run signs in once.
func (f *flow) run(ctx context.Context, w *icebath.Client, a attempt, done func(*icebath.SignedIn)) (link.Outcome, error) {
	f.replay.Set(a.replay)
	f.change(func(v *view) {
		// The question of an attempt that is tried again stays in view until this attempt has something else to show.
		was := v.asked
		*v = view{began: time.Now()}
		if len(a.replay) > 0 {
			v.asked = was
		}
	})
	opts := f.options(a.away)
	opts.Profile = link.In(ctx, a.profile)
	opts.Subject, opts.Method, opts.Title, opts.Settings, opts.Draft = a.subject, a.method, a.title, a.settings, a.draft
	signed, err := w.SignIn(ctx, opts)
	f.change(func(v *view) { v.paste = nil })
	if err == nil {
		done(signed)
		return ended(signed), nil
	}
	if ctx.Err() != nil {
		f.now.Set(view{})
		return link.Outcome{Tone: link.Note, Err: context.Canceled}, nil
	}
	failed := failure{Outcome: link.Outcome{Tone: link.Broke, Said: link.Sentence(err), Err: err}}
	if refused, ok := errors.AsType[*icebath.SignInError](err); ok {
		failed.kind = refused.Failure
		failed.Said, failed.Next = advice(refused)
	}
	f.change(func(v *view) { v.failed = &failed })
	return failed.Outcome, nil
}

// advice returns why a sign-in failed and what to do about it, saying each thing once.
func advice(e *icebath.SignInError) (said, next string) {
	lines := strings.Split(strings.Join(e.Advice, "\n"), "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })
	if reason := strings.TrimSuffix(e.Reason, "."); reason != "" {
		lines = slices.DeleteFunc(lines, func(line string) bool { return strings.Contains(line, reason) })
		lines = append([]string{e.Reason}, lines...)
	}
	if len(lines) == 0 {
		return e.Error(), ""
	}
	for _, line := range lines[1:] {
		if next != "" {
			next += "\n"
		}
		next += line
	}
	return lines[0], next
}

// ended says that a sign-in worked, for a person who went on to something else meanwhile.
func ended(s *icebath.SignedIn) link.Outcome {
	out := link.Outcome{Said: "You are signed in to " + s.SignIn.GetTitle() + "."}
	if s.Identity != "" {
		out.Said = "You are signed in to " + s.SignIn.GetTitle() + " as " + s.Identity + "."
	}
	if s.ToolsError != "" {
		out.Tone, out.Detail = link.Warned, s.ToolsError
	}
	return out
}

// ask puts a question in front of the person and waits for the answer. A question an earlier attempt answered gets the same answer.
func (f *flow) ask(ctx context.Context, q icebath.SignInQuestion) (string, error) {
	kept, again := "", false
	f.replay.Update(func(all []reply) []reply {
		again = len(all) > 0 && all[0].question == q.Text
		if again {
			kept = all[0].text
			return all[1:]
		}
		return nil
	})
	if again {
		f.change(func(v *view) {
			v.asked, v.given = &asked{SignInQuestion: q}, append(slices.Clip(v.given), reply{q.Text, kept})
		})
		return kept, nil
	}
	answer := make(chan string, 1)
	waiting := &asked{SignInQuestion: q, answer: func(text string) {
		select {
		case answer <- text:
		default:
		}
	}}
	f.change(func(v *view) { v.asked = waiting })
	select {
	case text := <-answer:
		f.change(func(v *view) {
			v.given = append(slices.Clip(v.given), reply{q.Text, text})
			if v.asked == waiting {
				v.asked = &asked{SignInQuestion: q}
			}
		})
		return text, nil
	case <-ctx.Done():
		f.change(func(v *view) {
			if v.asked == waiting {
				v.asked = nil
			}
		})
		return "", context.Cause(ctx)
	}
}

// file asks for a file and returns its path on this computer. Any other answer, such as a path on the server's computer, goes to the
// server as it is.
func (f *flow) file(ctx context.Context, q icebath.SignInQuestion) (string, error) {
	text, err := f.ask(ctx, q)
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, rest)
		}
	}
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	f.replay.Update(func(all []reply) []reply { return append([]reply{{q.Text, text}}, all...) })
	f.change(func(v *view) { v.given = v.given[:len(v.given)-1] })
	return "", nil
}

// paste offers to paste the address the browser ended on and waits for it.
func (f *flow) paste(ctx context.Context, p icebath.SignInPaste) (string, error) {
	answer := make(chan string, 1)
	f.change(func(v *view) {
		v.paste = &pasting{SignInPaste: p, answer: func(text string) {
			select {
			case answer <- text:
				f.change(func(v *view) {
					if v.paste != nil {
						v.paste = &pasting{SignInPaste: v.paste.SignInPaste, busy: true}
					}
				})
			default:
			}
		}}
	})
	select {
	case text := <-answer:
		return text, nil
	case <-ctx.Done():
		f.change(func(v *view) { v.paste = nil })
		return "", context.Cause(ctx)
	}
}

// progress keeps what this client did on its own computer.
func (f *flow) progress(p icebath.SignInProgress) {
	f.change(func(v *view) {
		switch p.Stage {
		case icebath.SignInOpened:
			v.opened, v.unopened = "Your browser opened the page. Finish there.", false
		case icebath.SignInOpenFailed:
			why := ""
			if p.Err != nil {
				why = link.Sentence(p.Err) + " "
			}
			v.opened, v.unopened = "The page did not open by itself. "+why+"Open the link in a browser.", true
		case icebath.SignInListenFailed, icebath.SignInListenEnded:
			if p.Err != nil {
				v.lines = append(slices.Clip(v.lines), link.Sentence(p.Err))
			}
		case icebath.SignInReturned:
			v.returned = p.Accepted
		case icebath.SignInPasted:
			v.returned, v.paste = true, nil
		}
	})
}
