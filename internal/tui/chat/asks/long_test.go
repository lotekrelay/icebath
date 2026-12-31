package asks

import (
	"fmt"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// waits is a made-up request, since a server sends no text of any length for each of these fields. The other tests raise the kinds for
// real, apart from a question that takes only its choices: the server asks those in chat apps alone ("Picks reports whether the command
// running in ctx came from a chat app that shows a question as choices to tap").
type waits struct {
	name    string
	request link.Request
	broken  *broken // A failure instead of a request.
}

// fields returns a request for each place that shows a text from elsewhere, with text in that place.
func fields(text string) []waits {
	approval := func(a *agentv1.Approval) link.Request {
		a.Id, a.Choices = "a", []*agentv1.Choice{{Value: "once", Label: "Allow once"}, {Value: "always", Label: "Always allow"}, {Value: "deny", Label: "Deny"}}
		return link.Request{Approval: a}
	}
	question := func(from string, q *agentv1.Question) link.Request {
		q.Id = "q"
		return link.Request{Questions: &agentv1.Questions{Id: "b", From: from, Questions: []*agentv1.Question{q}}}
	}
	target := func(t *mcpv1.Target) link.Request {
		t.State, t.Name = "pending", strings.TrimSpace(t.GetName()+" ")
		if t.Name == "" {
			t.Name = "glacier"
		}
		return link.Request{Connection: &mcpv1.Operation{Id: "c", Targets: []*mcpv1.Target{t}}}
	}
	runs := func(l *mcpv1.Launch) link.Request { return target(&mcpv1.Target{Launch: l}) }
	was, now := "before\n", text+"\n"
	return []waits{
		{name: "command", request: approval(&agentv1.Approval{Command: text})},
		{name: "reason", request: approval(&agentv1.Approval{Command: "ls", Reason: text})},
		{name: "pattern", request: approval(&agentv1.Approval{Command: "ls", Keys: []string{"one", text}})},
		{name: "title", request: approval(&agentv1.Approval{Title: text, Command: "ls"})},
		{name: "path", request: approval(&agentv1.Approval{Edits: []*agentv1.Edit{{Path: text, Before: &was, After: &now}}})},
		{name: "change", request: approval(&agentv1.Approval{Edits: []*agentv1.Edit{{Path: "notes", Before: &was, After: &now}}})},
		{name: "question", request: question("", &agentv1.Question{Text: text, Choices: []string{"Yes", "No"}, Closed: true})},
		{name: "asker", request: question(text, &agentv1.Question{Text: "Which?"})},
		{name: "choice", request: question("", &agentv1.Question{Text: "Which?", Choices: []string{"One", text}, Closed: true})},
		{name: "choices", request: question("", &agentv1.Question{Text: "Which?", Choices: []string{text, "Two"}, MultiSelect: true})},
		{name: "sudo", request: link.Request{Sudo: &terminalv1.SudoAsk{Id: "s", Command: text}}},
		{name: "skill", request: link.Request{Secret: &skillsv1.SecretAsk{Id: "s", Skill: text, Variable: "KEY"}}},
		{name: "variable", request: link.Request{Secret: &skillsv1.SecretAsk{Id: "s", Skill: "ice", Variable: text}}},
		{name: "prompt", request: link.Request{Secret: &skillsv1.SecretAsk{Id: "s", Skill: "ice", Variable: "KEY", Prompt: text}}},
		{name: "help", request: link.Request{Secret: &skillsv1.SecretAsk{Id: "s", Skill: "ice", Variable: "KEY", Help: text}}},
		{name: "need", request: link.Request{Secret: &skillsv1.SecretAsk{Id: "s", Skill: "ice", Variable: "KEY", RequiredFor: text}}},
		{name: "site", request: link.Request{Code: &browserv1.CodeAsk{Id: "o", Site: text}}},
		{name: "hint", request: link.Request{Code: &browserv1.CodeAsk{Id: "o", Site: "example.com", Hint: text}}},
		{name: "program", request: runs(&mcpv1.Launch{Kind: "stdio", Target: text})},
		{name: "address", request: runs(&mcpv1.Launch{Kind: "remote", Target: text})},
		{name: "folder", request: runs(&mcpv1.Launch{Kind: "stdio", Target: "ice", Cwd: text})},
		{name: "variables", request: runs(&mcpv1.Launch{Kind: "stdio", Target: "ice", Env: []string{"A", text}})},
		{name: "server", request: target(&mcpv1.Target{Name: text, Launch: &mcpv1.Launch{Kind: "stdio", Target: "ice"}})},
		{name: "detail", request: target(&mcpv1.Target{Detail: text})},
		{name: "instructions", request: target(&mcpv1.Target{Instructions: text})},
		{name: "sign-in", request: target(&mcpv1.Target{ConnectUrl: text})},
		{name: "value", request: target(&mcpv1.Target{Required: []*mcpv1.EnvSpec{{Name: "KEY", Prompt: text}}})},
		{name: "default", request: target(&mcpv1.Target{Required: []*mcpv1.EnvSpec{{Name: "KEY", Default: text}}})},
		{name: "offer", request: link.Request{Connection: &mcpv1.Operation{Id: "c", Display: &mcpv1.Display{Suggested: []string{text}}}}},
		{name: "device", request: link.Request{Device: &link.Device{DeviceConsent: icebath.DeviceConsent{Profile: "default", Tool: "terminal", Summary: "Run a command", Detail: text}}}},
		{name: "device summary", request: link.Request{Device: &link.Device{DeviceConsent: icebath.DeviceConsent{Profile: "default", Tool: "terminal", Summary: text}}}},
		{name: "device profile", request: link.Request{Device: &link.Device{DeviceConsent: icebath.DeviceConsent{Profile: text, Tool: "terminal", Summary: "Run", Detail: "ls"}}}},
		{name: "account", request: link.Request{Account: &agentv1.AccountExhausted{ProviderTitle: "Local", Words: text}}},
		{name: "remedy", request: link.Request{Account: &agentv1.AccountExhausted{ProviderTitle: "Local", Words: "It ran out.",
			Remedies: []*agentv1.Remedy{{Kind: agentv1.RemedyKind_REMEDY_KIND_RETRY_NOW, Label: text, About: "Try again."}}}}},
		{name: "failure", broken: &broken{words: text}},
	}
}

// TestNothingIsCut shows a long text in every place that shows one. Its end is on screen or comes there by scrolling, and until it was
// there the slip counts what is not shown and allows nothing.
func TestNothingIsCut(t *testing.T) {
	words := strings.TrimSpace(strings.Repeat("cold water ", 37)) + " ENDS"
	letters := strings.Repeat("0123456789", 40) + "ENDS"
	show := state.NewStore(waits{})
	inside := state.NewStore(false)
	draw := component.View(func(c *state.Ctx) element.Node {
		chat, now, in := state.Use(c, thread.Current), state.Use(c, show), state.Use(c, inside)
		var slip element.Node
		a := asking{item: item{Request: now.request, id: now.name, here: true}, still: true, count: 1, inside: in, fell: &state.RefObject[bool]{}, enter: func(in bool) { inside.Set(in) }}
		switch {
		case now.broken != nil:
			slip = remedies(remediesProps{broken: *now.broken, asking: a, dismiss: func() {}, arm: func(time.Time) {}}).Key(now.name)
		case now.name != "":
			slip = request(a).Key(now.name)
		}
		return component.Col(component.Props{FlexGrow: 1, MinHeight: style.Zero}, component.Spacer(), slip,
			component.TextArea(component.TextAreaProps{Label: "Message", AutoFocus: true, Ref: chat.Field, Rows: 1}))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return draw() }) }}}}}})
	ends := func() bool {
		return strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(r.Text(), "\n", "")), ""), "ENDS")
	}
	r.Act(func() {
		show.Set(waits{name: "many choices", request: link.Request{Questions: &agentv1.Questions{Id: "b", Questions: []*agentv1.Question{{Id: "q", Text: "Which?", Choices: strings.Fields("a b c d e f g h")}}}}})
	})
	r.Advance(600 * time.Millisecond)
	if !strings.Contains(r.Text(), "4 more choices further down the list.") {
		t.Errorf("Nothing says that there are more choices.\n%s", r.Text())
	}
	for _, size := range []style.Size{harness.Small, harness.Wide} {
		r.Resize(size)
		for kind, text := range map[string]string{"words": words, "one word": letters} {
			for _, one := range fields(text) {
				name := fmt.Sprintf("%s of %s at %d columns", one.name, kind, size.W)
				r.Act(func() { inside.Set(false); show.Set(waits{}) })
				r.Advance(50 * time.Millisecond)
				r.Act(func() { show.Set(one) })
				r.Advance(600 * time.Millisecond)
				if ends() {
					continue
				}
				if !strings.Contains(r.Text(), "more line") && !strings.Contains(r.Text(), "Fill in what it needs") && !strings.Contains(r.Text(), "See everything") && !strings.Contains(r.Text(), "Paste where") && !strings.Contains(r.Text(), "See the changes") {
					t.Errorf("The %s is cut without a word about it.\n%s", name, r.Text())
					continue
				}
				if grants := one.request.Approval != nil || one.request.Device != nil || one.request.Connection.GetTargets() != nil; grants && strings.Contains(r.Text(), "more line") {
					r.Keys("alt+1")
					if !strings.Contains(r.Text(), "Nothing was allowed.") {
						t.Errorf("The %s was allowed before all of it was shown.\n%s", name, r.Text())
					}
				}
				r.Keys("alt+g")
				if !strings.Contains(r.Text(), "✕\n") {
					r.Keys("esc") // It took a field. The slip itself scrolls.
				}
				for range 25 {
					if strings.HasSuffix(r.Focus(), "What it is about") {
						break
					}
					r.Keys("shift+tab")
				}
				for range 25 {
					if ends() {
						break
					}
					r.Keys("pgdown")
				}
				if !ends() {
					t.Errorf("The end of the %s does not come on screen. The keyboard is at %s.\n%s", name, r.Focus(), r.Text())
				}
			}
		}
	}
}

// TestSudoIsReadFirst asks for the password of a command that is longer than its slip. No password is taken before the end of the command
// was on screen, and another command under the same request starts over. The request is made up, since the server asks for it only with a
// command of its own, and an answer to it ends with the server's word that nothing waits.
func TestSudoIsReadFirst(t *testing.T) {
	lines := func(end string) string {
		var all strings.Builder
		for i := range 60 {
			fmt.Fprintf(&all, "echo step %d\n", i)
		}
		return all.String() + end
	}
	asks := state.NewStore(link.Request{Key: "sudo:one", Sudo: &terminalv1.SudoAsk{Id: "one", Command: lines("rm -rf /first\u202e")}})
	inside := state.NewStore(false)
	draw := component.View(func(c *state.Ctx) element.Node {
		chat, now, in := state.Use(c, thread.Current), state.Use(c, asks), state.Use(c, inside)
		return component.Col(component.Props{FlexGrow: 1, MinHeight: style.Zero}, component.Spacer(),
			request(asking{item: item{Request: now, id: now.Key, here: true}, still: true, count: 1, inside: in, fell: &state.RefObject[bool]{}, enter: func(in bool) {
				if inside.Set(in); !in {
					chat.Field.Current.Focus()
				}
			}}).Key(now.Key),
			component.TextArea(component.TextAreaProps{Label: "Message", AutoFocus: true, Ref: chat.Field, Rows: 1}))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return draw() }) }}}}}})
	const sent = "It stopped waiting"
	closed := func(when string) {
		t.Helper()
		r.Type("frost")
		r.Paste("frost")
		r.Keys("enter")
		r.Advance(500 * time.Millisecond)
		if r.Shows("Password\n") || r.Shows("•") || r.Shows("frost") || r.Shows(sent) {
			t.Fatalf("A password was taken %s.\n%s", when, r.Text())
		}
	}
	read := func(end string) {
		t.Helper()
		r.Keys("home")
		for range 20 {
			r.Keys("pgdown")
		}
		r.See(end)
		r.See("Password")
		if strings.HasPrefix(r.Focus(), "textbox") {
			t.Fatal("The key that scrolls would go on in the password.")
		}
		r.TabTo("textbox", "Password")
	}
	pictures := func(name string) {
		r.Shot(name + "-80")
		r.Resize(harness.Wide)
		r.Shot(name + "-144")
		r.Keys("alt+t")
		r.Shot(name + "-light")
		r.Keys("alt+t")
		r.Resize(harness.Small)
		r.Advance(200 * time.Millisecond)
	}

	r.See("more lines. Alt G")
	pictures("sudo-long")
	r.Keys("alt+g")
	r.See("more lines below. Then you can answer.")
	pictures("sudo-long-open")
	closed("before the end was shown")
	r.Keys("end")
	r.See("rm -rf /first\\u202e")
	closed("after a jump to the end")
	read("rm -rf /first\\u202e")
	r.Type("frost")
	r.See("•••••")
	pictures("sudo-long-read")

	r.Act(func() {
		asks.Set(link.Request{Key: "sudo:one", Sudo: &terminalv1.SudoAsk{Id: "one", Command: lines("rm -rf /second")}})
	})
	r.Gone("•")
	closed("for another command")
	read("rm -rf /second")
	if r.Shows("•") {
		t.Fatal("What was typed for the first command is there for the second.")
	}
	r.Type("frost")
	r.Keys("enter")
	r.See(sent)

	// A command that shows whole takes the password at once, and declining needs nothing.
	r.Act(func() {
		inside.Set(false)
		asks.Set(link.Request{Key: "sudo:two", Sudo: &terminalv1.SudoAsk{Id: "two", Command: "ls"}})
	})
	r.Gone(sent)
	r.Keys("alt+g")
	r.Until("the field", func() bool { return r.Focus() == "textbox Password" })
	r.Act(func() {
		inside.Set(false)
		asks.Set(link.Request{Key: "sudo:three", Sudo: &terminalv1.SudoAsk{Id: "three", Command: lines("ls")}})
	})
	r.See("more lines. Alt G")
	r.Keys("alt+0")
	r.See(sent)
}

// TestSignInAgain follows the remedy of a refused sign-in: the sign-in shows in place, and once it worked the last message can go out
// again. The conversation is one of another profile than the window's. The remedy is made up, since the server offers it only for a provider that signs in through a browser: "case s.Auth == authSignIn"
// in failure/words.go. The session is made up with it, so sending again ends with the server's refusal.
func TestSignInAgain(t *testing.T) {
	model := harness.NewModel(t)
	const profile = "work"
	provider := ""
	held, dismissed := state.NewStore(false), state.NewStore(false)
	draw := component.View(func(c *state.Ctx) element.Node {
		chat := state.Use(c, thread.Current)
		if state.Use(c, dismissed) {
			return component.Text("Dismissed")
		}
		return component.Col(component.Props{FlexGrow: 1}, remedies(remediesProps{broken: broken{words: "Local needs you to sign in again.", remedies: []*agentv1.Remedy{
			{Kind: agentv1.RemedyKind_REMEDY_KIND_SIGN_IN, Label: "Sign in to Local", About: "Sign in to Local again so it accepts the account.", Line: "/providers local", Provider: provider}}},
			asking: asking{still: true, count: 1, fell: &state.RefObject[bool]{}, item: item{Request: link.Request{Session: "gone", Profile: profile}, held: state.Use(c, held)}, enter: func(bool) {}}, dismiss: func() { dismissed.Set(true) }, arm: func(time.Time) {}}),
			component.TextArea(component.TextAreaProps{Label: "Message", AutoFocus: true, Ref: chat.Field, Rows: 1}))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		model.Connect(t, conn)
		if _, err := profilev1connect.NewProfileServiceClient(conn).Create(t.Context(), &profilev1.CreateRequest{Name: profile}); err != nil {
			t.Fatal(err)
		}
		added, err := providerv1connect.NewProviderServiceClient(conn).Connect(t.Context(), &providerv1.ConnectRequest{Profile: profile, Spec: "custom", BaseUrl: model.URL,
			Fields: map[string]string{"api_key": "sk-test-first-4444444444444444444444"}})
		if err != nil {
			t.Fatal(err)
		}
		provider = added.GetProvider().GetName()
	}, Places: []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return draw() }) }}}}}})
	r.Keys("alt+1")
	r.See("Paste a key from")
	r.Keys("enter")
	r.Until("a field", func() bool { return strings.HasPrefix(r.Focus(), "textbox") && r.Focus() != "textbox Message" })
	if strings.Contains(r.Text(), "Name for the new account") {
		r.Keys("enter")
		r.Gone("Name for the new account")
		r.Until("the question for the key", func() bool { return strings.HasPrefix(r.Focus(), "textbox") && r.Focus() != "textbox Message" })
	}
	r.Type("sk-test-again-5555555555555555555555")
	r.Keys("enter")
	r.See("Send it again")
	r.Until("the keyboard to be back", func() bool { return r.Focus() == "textbox Message" })
	for name, want := range map[string]int{profile: 2, "default": 1} { // The profile of the conversation was signed in, and not that of the window.
		listed, err := providerv1connect.NewProviderServiceClient(r.Conn).List(t.Context(), &providerv1.ListRequest{Profile: name})
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, p := range listed.GetProviders() {
			got += len(p.GetAccounts())
		}
		if got != want {
			t.Errorf("The profile %s has %d accounts.", name, got)
		}
	}
	r.Keys("alt+2")
	r.See("Session not found")

	// When another window has the conversation, the failure can still be dismissed here.
	r.Act(func() { held.Set(true) })
	r.See("Another window has this conversation open")
	r.Keys("alt+1")
	r.Advance(500 * time.Millisecond)
	if strings.Contains(r.Text(), "Paste a key from") {
		t.Error("A remedy ran in a conversation another window has.")
	}
	r.Keys("alt+0")
	r.See("Dismissed")
}
