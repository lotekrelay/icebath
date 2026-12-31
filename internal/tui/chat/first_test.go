package chat_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
)

// models stands in for the Models place, which brings the sheets for a missing model and a missing sign-in.
func models() shell.Place {
	return shell.Place{ID: "models", Title: "Models", Letter: "m", Sheets: map[link.Need]shell.Sheet{link.NeedSignIn: signin.Needed, link.NeedModel: setup.Needed},
		Pages: []shell.Page{{ID: "providers", Title: "Providers", View: func(shell.Visit) element.Node { return component.Text("The page of providers") }}}}
}

// TestFromNothingToAFirstReply is the way of a new person: an empty server, a question typed before anything can answer it, the steps that
// connect a model, and the reply. It is all in the conversation and all by keyboard.
func TestFromNothingToAFirstReply(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			m := harness.NewModel(t)
			m.On("glacier", harness.Say{Text: "About as thick as a hill is tall."})
			o.Places = []shell.Place{chat.Place(speak.Sound{}), models()}
			r := harness.Start(t, o)
			keys, typed := 0, 0
			press := func(all ...string) { r.Keys(all...); keys += len(all) }
			write := func(text string) { r.Type(text); typed += len(text) }

			// The steps stand where conversations are listed later, and have the keyboard. The field stays below.
			r.See("Set up icebath")
			r.See("English")
			r.Until("the keyboard in the steps", func() bool { at := r.Focus(); return at != "nothing" && at != "textbox Message" })
			step := r.Focus()
			if r.Shows("Write what you want done.") || !r.Shows("Message") {
				t.Fatalf("The steps stand beside the empty state, or without the field:\n%s", r.Text())
			}
			r.Shot("first-1-steps-" + name)

			// A question asked before a model is there waits for one.
			for r.Focus() != "textbox Message" {
				if press("tab"); keys > 40 {
					t.Fatalf("Tab does not reach the field:\n%s", r.Text())
				}
			}
			tabs := keys
			write("How thick is a glacier?")
			r.See("Enter keeps it until a model answers")
			press("enter")
			r.Until("the message to be kept", func() bool {
				return !r.Shows("› How thick is a glacier?") && len(sessions(t, r)) == 0 && r.Shows("Set up icebath")
			})
			r.Shot("first-2-kept-" + name)

			// The keyboard is back in the open step by itself, and leads through the rest.
			r.Until("the keyboard back in the step", func() bool { return r.Focus() == step })
			press("enter")
			r.See("Runs on the icebath")
			press("/")
			write("custom")
			press("enter", "enter")
			r.See("Server address")
			write(m.URL)
			press("enter")
			r.See("Connect without a key")
			press("enter")
			r.See("model-b")
			r.Shot("first-3-models-" + name)
			press("enter")

			// The kept question goes out by itself, once, and the field has the keyboard.
			r.See("About as thick as a hill is tall.")
			inField(r)
			idle(r)
			if got := said(t, r, only(t, r)); len(got) != 1 || got[0] != "How thick is a glacier?" {
				t.Fatalf("The conversation holds %q.", got)
			}
			r.Shot("first-4-reply-" + name)
			t.Logf("%s: %d keys, %d of them to reach the field early, and %d characters typed", name, keys, tabs, typed)

			// Setup is over, so a new conversation starts with the ordinary empty state.
			r.Keys("alt+c")
			r.Until("the ordinary empty state", func() bool { return !r.Shows("Set up icebath") && r.Shows("How thick is a glacier?") })
			inField(r)
			if strings.Contains(r.Text(), "No provider is ready") {
				t.Fatalf("It still asks for a model:\n%s", r.Text())
			}
			r.Shot("first-5-after-" + name)
		})
	}
}

// TestTheFirstWordsAreNotLost writes the moment the window is there, before the server said whether setup is due. Every letter is in the field, and
// the steps that come then leave the keyboard where the person writes.
func TestTheFirstWordsAreNotLost(t *testing.T) {
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{chat.Place(speak.Sound{}), models()}})
	for _, word := range []string{"How ", "thick ", "is ", "a ", "glacier?"} {
		r.Type(word)
	}
	r.See("Set up icebath")
	r.See("English")
	r.Type(" Tell me.")
	r.See("How thick is a glacier? Tell me.")
	if at := r.Focus(); at != "textbox Message" {
		t.Fatalf("The steps took the keyboard from a person who writes: it is on %s.", at)
	}
}

// TestAKeptMessageOutlivesTheWindow closes the window while a message waits for a model. The next window has it in the message field.
func TestAKeptMessageOutlivesTheWindow(t *testing.T) {
	var kept []byte
	t.Run("first", func(t *testing.T) {
		r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{chat.Place(speak.Sound{}), models()}})
		r.See("Set up icebath")
		r.TabTo("textbox", "Message")
		r.Type("How thick is a glacier?")
		r.Keys("enter")
		from, err := link.File()
		if err != nil {
			t.Fatal(err)
		}
		r.Until("the message on disk", func() bool {
			kept, _ = os.ReadFile(from)
			return strings.Contains(string(kept), "How thick is a glacier?")
		})
	})
	t.Run("next", func(t *testing.T) {
		r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{chat.Place(speak.Sound{}), models()}, Prepare: func(string, link.Conn) {
			to, err := link.File()
			if err == nil {
				err = os.MkdirAll(filepath.Dir(to), 0o700)
			}
			if err == nil {
				err = os.WriteFile(to, kept, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}})
		r.See("How thick is a glacier?")
		r.See("This message waited for a model when the window closed.")
		r.Shot("first-reopened-small")
	})
}
