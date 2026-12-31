package web

import (
	"fmt"
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// safetyPause is how long a test waits before it answers a request that just came: a card takes no answer in its first half second.
const safetyPause = 700 * time.Millisecond

// safetyRisky has the agent ask to run a command, and returns the conversation it waits in.
func safetyRisky(r *rig, m *model, words, command string, in ...string) string {
	r.t.Helper()
	m.On(words, say{Tool: "terminal", Args: map[string]any{"command": command}}, say{Text: "Done."})
	id := begin(r, "Please "+words+".", in...)
	watch(r, id)
	return id
}

// TestSafetyApprovals answers a waiting request from the page. The server records the answer, and the page lists it.
func TestSafetyApprovals(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "approvals", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Press("Escape")
	r.See("Nothing waits for you")
	r.Shot("approvals-empty")
	session := safetyRisky(r, m, "clean up", "rm -rf ./captures")
	r.See("rm -rf ./captures")
	r.Eventually("the request", func() bool { return waits(r) })
	r.Shot("approvals-waiting")

	// A request that came by itself has no focus, and no key answers it.
	before := safetyGuards(r, session)
	r.Press("Enter", "Space", "1", "2", "y")
	r.safetyStill("A key pressed while the request came", before, session)
	if !waits(r) {
		t.Fatal("A stray key answered the request.")
	}
	r.Reach("Request in")
	r.Reach("Allow once")
	r.Press("Enter")
	r.Eventually("the answer", func() bool { return !waits(r) })
	r.Eventually("the command's result", func() bool { return strings.Contains(strings.Join(m.Told(), " "), "was approved by the user") })
	r.See("Nothing waits for you")

	// One that is denied is in the record too, with the whole command.
	safetyRisky(r, m, "sweep up", "rm -rf ./leftovers")
	r.See("rm -rf ./leftovers")
	time.Sleep(safetyPause)
	r.Reach("Request in")
	r.Reach("Deny")
	r.Press("Enter")
	r.Eventually("the denial", func() bool { return !waits(r) })
	r.safetyTab("Record")
	r.Until("both decisions", safetyShows(`$.querySelectorAll('.record tbody tr[data-row]').length === 2 && $.innerText.includes('Allowed') && $.innerText.includes('Refused')`))
	r.Shot("approvals-record")
	hits := ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Search, &sessionsv1.SearchRequest{Query: `"required approval"`, Roles: []string{"tool"}})
	if len(hits.GetHits()) != 1 || hits.GetHits()[0].GetSessionId() != session {
		t.Fatalf("The server's record has %v.", hits)
	}
	r.Eval(`document.querySelector('.page:not([hidden]) .record tbody tr[data-row]').focus()`, nil)
	r.Press("Enter")
	r.Until("the whole decision", inDialog+`?.innerText.includes('rm -rf ./leftovers')`)
	r.Shot("approvals-record-one")
}

// TestSafetyLongCommand has a command whose end is out of sight. Nothing that allows it works before its end was on screen.
func TestSafetyLongCommand(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "approvals", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Press("Escape")
	command := strings.Repeat("echo working on it\n", 90)
	safetyRisky(r, m, "do it all", command+"rm -rf ./at-the-very-end")
	r.Until("the request", safetyShows(`$.querySelector('.ask')?.innerText.includes('at-the-very-end')`))
	r.Reach("Request in")
	r.Shot("approvals-long")
	r.Press("1", "Ctrl+Alt+1")
	r.Eval(safetyShows(`[...$.querySelectorAll('.ask .btn')].filter((b) => b.innerText.startsWith('Allow')).forEach((b) => b.click()) || true`), nil)
	time.Sleep(400 * time.Millisecond)
	if !waits(r) {
		t.Fatal("The command was allowed before its end was on screen.")
	}
	// The button reads on, and so does its key while the focus is in the card.
	n := r.lines()
	r.Reach("Read on")
	r.Press("Enter")
	r.Until("fewer lines that were not shown", fmt.Sprintf(`%s < %d`, lines, n))
	r.read()
	r.Reach("Allow once")
	r.Press("Enter")
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// TestSafetyModes turns approvals off for one conversation and on again. Every step is what the server says it is.
func TestSafetyModes(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Path: "approvals?tab=modes", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Tell me about ice.")
	}})
	r.Press("Escape")
	rules := approvalsv1connect.NewApprovalsServiceClient(r.Conn)
	mode := func() *approvalsv1.ListResponse {
		return ask(r, rules.List, &approvalsv1.ListRequest{Session: session})
	}
	r.Until("the conversation in the list", safetyShows(`$.querySelectorAll('.modes .srv').length === 2`))
	r.Shot("modes")
	r.Eval(`document.querySelectorAll('.page:not([hidden]) .modes .srv')[1].focus()`, nil)
	r.Until("its detail", safetyShows(`$.querySelector('.d .modelist') && $.querySelector('.d .facts').innerText.includes('The profile')`))

	// The stricter ones stand first. The last one never asks.
	pick := func(title string) {
		t.Helper()
		r.Reach("Same as profile")
		r.Press("Home")
		for range 6 {
			if strings.HasPrefix(r.Focused(), title) {
				r.Press("Space")
				return
			}
			r.Press("ArrowDown")
		}
		t.Fatalf("There is no mode %q.", title)
	}
	focusModes := func() {
		t.Helper()
		r.Until("the modes at rest", safetyShows(`!$.querySelector('.modelist[aria-busy]')`))
		r.Eval(`document.querySelector('.page:not([hidden]) .modelist [data-row]').focus()`, nil)
	}
	focusModes()
	r.Press("Home")
	pick("Never")
	r.safetyAsks("act without asking", "Turn approvals off")
	r.See("Skip approval requests in this session")
	r.Shot("modes-off-question")
	before := safetyGuards(r, session)
	r.Press("Enter")
	r.Until("the question gone", `!document.querySelector('.dialog')`)
	r.safetyStill("Enter on the question", before, session)

	focusModes()
	pick("Never")
	r.safetyAsks("act without asking", "Turn approvals off")
	r.safetyAnswer("Turn approvals off")
	r.Eventually("the mode", func() bool { return mode().GetEffectiveMode() == "off" && mode().GetSkipped() })
	r.See("The agent acts without asking you in this conversation.")
	r.See("This session now runs commands without asking.")
	r.See("1 conversation acts without asking")
	r.See("Chosen for this conversation.")
	r.Shot("modes-off")
	if got := ask(r, rules.List, &approvalsv1.ListRequest{}).GetEffectiveMode(); got != "manual" {
		t.Fatalf("The profile's mode is %q now.", got)
	}
	r.Eventually("the record", func() bool {
		return ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Get, &sessionsv1.GetRequest{Id: session}).GetSession().GetApprovalMode() == "off"
	})

	focusModes()
	pick("Same as profile")
	r.safetyAsks("Change who is asked", "")
	r.safetyAnswer("Change it")
	r.Eventually("asking again", func() bool { return mode().GetEffectiveMode() == "manual" && mode().GetSessionMode() == "" })
	r.Gone("The agent acts without asking you in this conversation.")

	// The profile: every page of the place says it.
	r.Eval(`document.querySelectorAll('.page:not([hidden]) .modes .srv')[0].focus()`, nil)
	r.Until("the profile", safetyShows(`$.querySelector('.d h2').innerText.startsWith('Profile')`))
	focusModes()
	r.Press("End", "Space")
	r.safetyAsks("Let this profile act without asking?", "Turn approvals off")
	r.Shot("modes-profile-question")
	r.safetyAnswer("Turn approvals off")
	r.Eventually("the profile's mode", func() bool { return ask(r, rules.List, &approvalsv1.ListRequest{}).GetEffectiveMode() == "off" })
	r.See("The agent acts without asking you in this profile.")
	r.Until("every line to say it", safetyShows(`[...$.querySelectorAll('.modes .srv')].every((e) => e.innerText.includes('acts unasked'))`))
	r.See("1 conversation acts without asking")
	r.Shot("modes-profile-off")
	for _, page := range []string{"sandbox", "security", "egress", "secrets"} {
		r.Visit(page)
		r.Until("the warning on "+page, safetyShows(`$.dataset.page === `+quoted(page)+` && $.querySelector('.stopline [data-unasked]')`))
	}
}

// TestSafetyPin has an administrator ask before every risky command. The page says so, and the server's refusal is what the person reads.
func TestSafetyPin(t *testing.T) {
	safetyPinned(t, "approvals:\n  mode: manual\n")
	m := newModel(t)
	var session string
	r := open(t, options{Path: "approvals?tab=modes", Prepare: func(r *rig) { session = begin(r, "Hello.") }})
	_ = m
	r.Allow("400", "403", "412", "409")
	r.Press("Escape")
	rules := approvalsv1connect.NewApprovalsServiceClient(r.Conn)
	r.Until("where the mode comes from", safetyShows(`$.querySelector('.d .facts')?.innerText.includes('Your administrator overrides Mode')`))
	r.Shot("modes-pinned")
	if session == "" {
		t.Fatal("There is no conversation.")
	}
	r.Until("the conversation", safetyShows(`$.querySelectorAll('.modes .srv').length === 2`))
	r.Eval(`document.querySelectorAll('.page:not([hidden]) .modes .srv')[1].focus()`, nil)
	r.Until("the modes below the pin", safetyShows(`$.querySelector('.d .modelist')?.innerText.includes('It asks less than the administrator allows.')`))
	before := safetyGuards(r, session)
	r.Eval(`document.querySelector('.page:not([hidden]) .modelist [data-row]').focus()`, nil)
	r.Press("End", "Space")
	r.safetyAsks("act without asking", "Turn approvals off")
	r.safetyAnswer("Turn approvals off")
	r.Until("the refusal", safetyShows(`$.querySelector('.d .outcome.bad')?.innerText.includes('Your administrator pins Mode to Always')`))
	r.Shot("modes-pinned-refused")
	r.safetyStill("The refused mode", before, session)
	if got := ask(r, rules.List, &approvalsv1.ListRequest{Session: session}).GetEffectiveMode(); got != "manual" {
		t.Fatalf("The conversation asks %q.", got)
	}
}

// TestSafetyRules adds a rule, has the agent run what it matches without asking, and takes it away again.
func TestSafetyRules(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "approvals?tab=rules", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400")
	r.Press("Escape")
	rules := approvalsv1connect.NewApprovalsServiceClient(r.Conn)
	allowed := func() []string { return ask(r, rules.List, &approvalsv1.ListRequest{}).GetAllowed() }
	r.See("No rules yet")

	// The command is tried first.
	r.Eval(`document.querySelector('.page:not([hidden]) .tester input').focus()`, nil)
	r.Type("rm -rf ./captures")
	r.Until("the verdict", safetyShows(`$.querySelector('.verdict')?.innerText.includes('Asks you')`))
	r.Shot("rules-verdict")

	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("n")
	r.Until("the dialog", inDialog+` && document.activeElement.matches('input')`)
	r.Eval(`document.querySelector('.dialog [role=radio]').focus()`, nil)
	r.Press("ArrowRight", "Space")
	r.Until("the field", `document.querySelector('.dialog .btn.no[type=submit]')?.innerText.includes('Let it run')`)
	r.Eval(`document.querySelector('.dialog input.in').focus()`, nil)
	r.Type("rm -rf ./captures")
	r.Press("Enter")
	r.safetyAsks("Let this run without asking?", "Let it run")
	r.Shot("rules-question")
	if len(allowed()) != 0 {
		t.Fatal("The rule was there before the question was answered.")
	}
	r.safetyAnswer("Let it run")
	r.Eventually("the rule", func() bool { return len(allowed()) == 1 && allowed()[0] == "rm -rf ./captures" })
	r.Until("the verdict to follow", safetyShows(`$.querySelector('.verdict')?.innerText.includes('Runs without asking')`))
	r.See("Exact command")
	session := safetyRisky(r, m, "clean up", "rm -rf ./captures")
	r.Eventually("the command to run", func() bool { return len(m.Told()) == 1 })
	if waits(r) || strings.Contains(m.Told()[0], "required approval") {
		t.Fatalf("The rule did not count: %v", m.Told())
	}

	// A blocked command, two of them in an order of the person's own.
	for _, text := range []string{"shutdown*", "git push --force*"} {
		r.Eval(`document.activeElement.blur()`, nil)
		r.Press("n")
		r.Until("the dialog", inDialog+` && document.activeElement.matches('input')`)
		r.Type(text)
		r.Press("Enter")
		r.Until("the dialog gone", `!document.querySelector('.dialog')`)
	}
	r.has("approvals.deny", `[shutdown*, git push --force*]`)
	r.Shot("rules")
	rowOf := func(text string) string {
		return `[...document.querySelectorAll('.page:not([hidden]) .rules tr[data-row]')].find((e) => e.innerText.includes(` + quoted(text) + `))`
	}
	r.Eval(rowOf("git push")+`.focus()`, nil)
	r.Press("Alt+ArrowUp")
	r.has("approvals.deny", `[git push --force*, shutdown*]`)
	r.Until("the focus on what moved", `document.activeElement === `+rowOf("git push"))
	r.Press("Delete")
	r.safetyAsks("Take the block of “git push --force*” away?", "Take it away")
	r.See("Commands the removed entry blocked can run again.")
	r.Press("Enter")
	r.has("approvals.deny", `[git push --force*, shutdown*]`)
	r.Until("the question gone", `!document.querySelector('.dialog')`)
	r.Press("Delete")
	r.safetyAsks("Take the block of “git push --force*” away?", "Take it away")
	r.safetyAnswer("Take it away")
	r.has("approvals.deny", `[shutdown*]`)

	// Without its rule the command asks again.
	r.Until("the rule on the page", rowOf("./captures"))
	r.Eval(rowOf("./captures")+`.focus()`, nil)
	r.Press("Delete")
	r.safetyAsks("Remove this rule?", "")
	r.safetyAnswer("Remove it")
	r.Eventually("the rule gone", func() bool { return len(allowed()) == 0 })
	safetyRisky(r, m, "clean again", "rm -rf ./captures", session)
	r.Eventually("the command to ask again", func() bool { return waits(r) })
}
