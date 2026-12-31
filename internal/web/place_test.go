package web

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
)

// inDialog is a condition on the dialog that is open.
const inDialog = `document.querySelector('[role=dialog]')`

func TestProfiles(t *testing.T) {
	r := open(t, options{Door: true, Path: "profiles"})
	r.Allow("400", "401", "409")
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	client := profilev1connect.NewProfileServiceClient(r.Conn)
	profile := func(name string) *profilev1.Profile {
		for _, p := range ask(r, client.List, &profilev1.ListRequest{}).GetProfiles() {
			if p.GetName() == name {
				return p
			}
		}
		return nil
	}
	r.Until("the profiles", `shown('.dh h2')`)

	// A name the server refuses keeps the dialog open with everything in it.
	r.Press("n")
	r.Until("the name field", inDialog+` && document.activeElement.matches('input.in')`)
	r.Type("Not a name!")
	r.Press("Enter")
	r.Until("the refusal", inDialog+`?.querySelector('.outcome.bad, .e')?.innerText.length > 5`)
	r.Until("what was typed", inDialog+`?.querySelector('input.in').value === 'Not a name!'`)
	r.Shot("profiles-refused")
	r.ReachBack("Name")
	r.Clear()
	r.Type("work")
	r.Reach("What it is good at")
	r.Type("Reviews of pull requests")
	r.Press("Enter")
	r.Eventually("the profile", func() bool { return profile("work").GetDescription() == "Reviews of pull requests" })
	r.Until("the new profile on the page", `!`+inDialog+` && location.pathname === '/webapp/profiles/work' && shown('.dh h2').innerText === 'work'`)
	r.Shot("profiles")

	// Its description, its switches and its persona.
	r.Reach("What it is good at")
	r.Clear()
	r.Type("Everything about releases")
	r.Reach("Save")
	r.Press("Enter")
	r.Eventually("the description", func() bool { return profile("work").GetDescription() == "Everything about releases" })
	was := profile("work").GetBundled()
	r.Reach("All bundled skills")
	r.Press("Space")
	r.Eventually("the switch", func() bool { return profile("work").GetBundled() != was })
	r.Until("the focus still on it", `document.activeElement.getAttribute('aria-label') === 'All bundled skills' && !document.activeElement.hasAttribute('aria-disabled')`)
	r.Reach("About")
	r.Press("ArrowRight", "Space")
	r.Reach("Who the agent is in this profile")
	r.Clear()
	r.Type("You are brief.")
	r.Reach("Save")
	r.Press("Enter")
	r.Eventually("the persona", func() bool {
		return strings.TrimSpace(ask(r, client.Persona, &profilev1.PersonaRequest{Name: "work"}).GetText()) == "You are brief."
	})

	// The window moves to it, and everything after that is about it.
	r.ReachBack("work")
	r.Press("u")
	r.Until("the profile of the window", `document.querySelector('.top .chip').innerText.includes('@work')`)
	r.Until("the server's view of it", `(await import('/webapp/js/link/here.js')).here.profile.value === 'work'`)

	// Another name, asked for once more because this window works in it.
	r.Reach("More for this profile")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Rename'`)
	r.Press("Enter")
	r.Until("the field", inDialog+` && document.activeElement.value === 'work'`)
	r.Clear()
	r.Type("releases")
	r.despiteBackups("the new name", func() bool { return profile("releases") != nil && profile("work") == nil }, func() { r.Press("Enter") })
	r.Until("the window under the new name", `document.querySelector('.top .chip').innerText.includes('@releases') && !`+inDialog)

	// Deleting asks first, with the harmless button in reach of Enter.
	r.Until("the renamed profile", `shown('.dh h2').innerText === 'releases'`)
	r.Reach("More for this profile")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Rename'`)
	r.Press("ArrowDown", "Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Delete releases?') && document.activeElement.innerText === 'Cancel'`)
	r.Press("Enter")
	r.Until("the question to go", `!`+inDialog)
	if profile("releases") == nil {
		t.Fatal("Enter on the question deleted the profile.")
	}
	r.despiteBackups("no profile", func() bool { return profile("releases") == nil }, func() {
		r.Reach("More for this profile")
		r.Press("Enter")
		r.Until("the menu", `document.activeElement.innerText === 'Rename'`)
		r.Press("ArrowDown", "Enter")
		r.Until("the question", inDialog)
		r.ReachBack("Delete")
		r.Press("Enter")
	})
	r.Until("the window in the default profile", `document.querySelector('.top .chip').innerText.includes('@default')`)
}

// TestLinkBrowserCreatesAProfile opens the browser from a terminal that reaches the whole settings folder. The browser has that standing too, so
// it creates a profile without a password.
func TestLinkBrowserCreatesAProfile(t *testing.T) {
	r := open(t, options{Path: "profiles"})
	client := profilev1connect.NewProfileServiceClient(r.Conn)
	r.Until("the profiles", `shown('.dh h2')`)
	r.Press("Escape", "n")
	r.Until("the name field", inDialog+` && document.activeElement.matches('input.in')`)
	r.Type("work")
	r.Press("Enter")
	r.Eventually("the profile", func() bool { return hasProfile(r, client, "work") })
	r.Until("the profile on the page", `!`+inDialog+` && shown('.dh h2').innerText === 'work'`)
}

// despiteBackups does something the server refuses while a backup runs. It starts backups by itself and says to try again once they finish, so
// this does that, the way a person does.
func (r *rig) despiteBackups(what string, done func() bool, try func()) {
	r.t.Helper()
	const busy = `document.body.innerText.includes('Try again once it finishes.')`
	for end := time.Now().Add(time.Minute); time.Now().Before(end); {
		try()
		for wait := time.Now().Add(patience); time.Now().Before(wait); time.Sleep(50 * time.Millisecond) {
			if done() {
				return
			}
			var again bool
			if r.Eval(busy, &again); again {
				break
			}
		}
		if !r.Shows("Try again once it finishes.") {
			break
		}
		time.Sleep(time.Second)
	}
	r.t.Fatalf("The server never had %s. The page shows:\n%s", what, r.text())
}

func hasProfile(r *rig, client profilev1connect.ProfileServiceClient, name string) bool {
	r.t.Helper()
	return slices.ContainsFunc(ask(r, client.List, &profilev1.ListRequest{}).GetProfiles(), func(p *profilev1.Profile) bool { return p.GetName() == name })
}

// TestRefusedBrowserGoesOnWithThePassword opens the browser from a client that is held to one profile, which may not create another one. The
// page says so, takes the password, and comes back to the dialog with what was typed.
func TestRefusedBrowserGoesOnWithThePassword(t *testing.T) {
	r := open(t, options{Path: "profiles"})
	r.Allow("401", "403", "WebSocket")
	client := profilev1connect.NewProfileServiceClient(r.Conn)
	// A client held to one profile may not turn the web client on, and a password signs in only while it is on.
	ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Turn, &webappv1.TurnRequest{On: true})
	r.Eval(`localStorage.clear(); sessionStorage.clear()`, nil)
	r.Go("about:blank")
	r.Go(r.heldLink("default") + "&to=profiles")
	r.Until("the profiles", `shown('.dh h2')`)
	r.Press("Escape", "n")
	r.Until("the name field", inDialog+` && document.activeElement.matches('input.in')`)
	r.Type("work")
	r.Press("Enter")
	r.Until("the refusal and the way to do it", inDialog+`?.querySelector('.outcome.bad') && `+inDialog+`.innerText.includes('A browser the terminal opened may not do this.')`)
	r.Until("what was typed", inDialog+`.querySelector('.form input.in').value === 'work'`)
	if hasProfile(r, client, "work") {
		t.Fatal("A browser held to one profile created another one.")
	}
	r.Shot("profiles-refused-link")
	r.ReachBack("Sign in with the password")
	r.Press("Enter")
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	r.See("Sign in with the server's password to go on with this.")
	r.Until("nothing over the door", `!`+inDialog)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the dialog with what was typed", `location.pathname.startsWith('/webapp/profiles') && `+inDialog+`?.querySelector('.form input.in').value === 'work'`)
	r.Reach("Create it")
	r.Press("Enter")
	r.Eventually("the profile", func() bool { return hasProfile(r, client, "work") })
}

// heldLink returns a link made by a client that is held to one profile. Such a client asks the control channel of the settings folder for a
// ticket of that profile, spends it on a connection of its own and asks for the link there (sections 1.2 and 1.14 of the client contract).
func (r *rig) heldLink(profile string) string {
	r.t.Helper()
	channel := func(verb string, params, out any) {
		r.t.Helper()
		path := filepath.Join(r.Dir, "server.sock")
		if other, err := os.ReadFile(path + ".path"); err == nil {
			path = strings.TrimSpace(string(other))
		}
		conn, err := net.Dial("unix", path)
		if err != nil {
			r.t.Fatal(err)
		}
		defer conn.Close()
		request := map[string]any{"protocol": 1, "verb": verb, "id": 1}
		if params != nil {
			request["params"] = params
		}
		if err := json.NewEncoder(conn).Encode(request); err != nil {
			r.t.Fatal(err)
		}
		var answer struct {
			OK     bool
			Error  string
			Result json.RawMessage
		}
		if err := json.NewDecoder(conn).Decode(&answer); err != nil || !answer.OK {
			r.t.Fatalf("The control channel refused %s: %s (%v)", verb, answer.Error, err)
		}
		if err := json.Unmarshal(answer.Result, out); err != nil {
			r.t.Fatal(err)
		}
	}
	var server struct{ Instance string }
	var minted struct{ Ticket string }
	channel("identify", nil, &server)
	channel("ticket", map[string]any{"profile": profile, "instance": server.Instance, "purpose": "interactive", "scope": "profile"}, &minted)

	// The ticket is good for one connection.
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequest(http.MethodPost, "http://"+r.Address+webappv1connect.WebappServiceLaunchProcedure, strings.NewReader(`{}`))
	if err != nil {
		r.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Icebath-Ticket", minted.Ticket)
	request.Header.Set("Icebath-Window", strings.Repeat("0123456789abcdef", 2))
	answer, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		r.t.Fatal(err)
	}
	defer answer.Body.Close()
	var launched struct{ URL, Message string }
	if err := json.NewDecoder(answer.Body).Decode(&launched); err != nil || launched.URL == "" {
		r.t.Fatalf("The server gave no link to a client held to one profile: %s %s (%v)", answer.Status, launched.Message, err)
	}
	return launched.URL
}

func TestSetup(t *testing.T) {
	r := open(t, options{Path: "setup"})
	client := setupv1connect.NewSetupServiceClient(r.Conn)
	plan := func() *setupv1.PlanResponse { return ask(r, client.Plan, &setupv1.PlanRequest{}) }
	r.Until("the steps", `shownAll('.setupstep').length > 1`)
	r.Press("Escape")
	if !r.Shows("The agent cannot reply yet") {
		t.Error("The page does not say that the agent cannot reply.")
	}
	r.Shot("setup")

	// Another way to go about it.
	r.Reach(plan().GetWays()[0].GetTitle())
	r.Press("ArrowRight", "Space")
	r.Eventually("the way", func() bool { return plan().GetWay() == plan().GetWays()[1].GetId() })

	// A step that is skipped, and taken back.
	var step string
	for _, s := range plan().GetSteps() {
		if s.GetState() == setupv1.StepState_STEP_STATE_DUE && !s.GetNeeded() {
			step = s.GetId()
			break
		}
	}
	state := func() setupv1.StepState {
		i := slices.IndexFunc(plan().GetSteps(), func(s *setupv1.Step) bool { return s.GetId() == step })
		return plan().GetSteps()[i].GetState()
	}
	if step == "" {
		t.Fatalf("No optional step waits: %v", plan().GetSteps())
	}
	i := slices.IndexFunc(plan().GetSteps(), func(s *setupv1.Step) bool { return s.GetId() == step })
	title := plan().GetSteps()[i].GetTitle()
	r.Until("the step", `[...shownAll('.steprow')].some(e => e.innerText.startsWith(`+quoted(title)+`))`)
	openStep := func() {
		t.Helper()
		r.Eval(`[...shownAll('.steprow')].find(e => e.innerText.startsWith(`+quoted(title)+`)).focus()`, nil)
		var isOpen bool
		r.Eval(`document.activeElement.getAttribute('aria-expanded') === 'true'`, &isOpen)
		if !isOpen {
			r.Press("Enter")
		}
		r.Until("the open step", `document.activeElement.getAttribute('aria-expanded') === 'true'`)
	}
	openStep()
	r.Reach("Skip this")
	r.Press("Enter")
	r.Eventually("the skipped step", func() bool { return state() == setupv1.StepState_STEP_STATE_SKIPPED })
	openStep()
	r.Until("nothing at work", `!shownAll('.setupstep button').some(b => b.innerText.startsWith('Working'))`)
	r.Reach("Do it after all")
	r.Press("Enter")
	r.Eventually("the step again", func() bool { return state() != setupv1.StepState_STEP_STATE_SKIPPED })

	// Every setting back to its default, after a question.
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "agent.goals.max_turns", Value: "44"})
	r.Reach("Reset every setting")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Put every setting of this profile back?')`)
	r.ReachBack("Reset the settings")
	r.Press("Enter")
	r.has("agent.goals.max_turns", "20")
}

func TestLanguages(t *testing.T) {
	r := open(t, options{Path: "language"})
	r.Until("the languages", `shownAll('.grid tbody tr').length > 1`)
	r.Press("Escape")
	// The language of this browser alone: the server writes to this window in it, and the profile stays as it is.
	r.Reach("This browser")
	r.Type("Deutsch")
	r.Until("the language of the window", `(await import('/webapp/js/link/here.js')).here.language.value === 'de' && document.documentElement.lang === 'de'`)
	if got := value(r, "language.use"); strings.Contains(got, "de") {
		t.Errorf("The language of the browser changed the profile's to %s.", got)
	}
	r.Shot("languages")
	r.See("The server writes to you in German.")
}
