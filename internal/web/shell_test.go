package web

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
)

// field is the message field of the conversation.
const field = `document.querySelector('.page:not([hidden]) textarea[aria-label=Message]')`

// begin sends a message from the terminal, in a new conversation or in the one given, and returns its session.
func begin(r *rig, text string, in ...string) string {
	return ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Send, &agentv1.SendRequest{Text: text, SessionId: strings.Join(in, "")}).GetSessionId()
}

// watch has the terminal show a conversation until the returned function runs.
func watch(r *rig, session string) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := agentv1connect.NewAgentServiceClient(r.Conn).Watch(ctx, &agentv1.WatchRequest{SessionId: session})
	if err != nil {
		r.t.Fatal(err)
	}
	stop = sync.OnceFunc(func() { cancel(); _ = stream.Close() })
	r.t.Cleanup(stop)
	return stop
}

// password reads the server's password, which a browser on another computer signs in with.
func password(r *rig) string {
	return strings.Trim(ask(r, configv1connect.NewConfigServiceClient(r.Conn).Value, &configv1.ValueRequest{Key: "server.token", Raw: true}).GetJson(), `"`)
}

// TestArrival opens the browser from a terminal in the middle of a conversation, and goes on with it there.
func TestArrival(t *testing.T) {
	m := newModel(t)
	m.On("clean up", say{Tool: "terminal", Args: map[string]any{"command": "rm -rf ./captures"}}, say{Text: "Done."})
	var session string
	r := open(t, options{Fixtures: true, Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	watch(r, session)
	link := r.LaunchURL(url.Values{"to": {"chat"}, "session": {session}, "draft": {"and mention the ping timer in the"}, "terminal": {"atlas"}})
	ticket := strings.TrimPrefix(strings.SplitN(strings.SplitN(link, "#", 2)[1], "&", 2)[0], "ticket=")
	r.Go(link)
	r.See("Your terminal signed you in.")
	r.See("Terminal on atlas")
	r.See("still attached")
	r.See("Type in either window.")
	r.See("Understood.")
	r.Until("the draft", field+`.value === 'and mention the ping timer in the'`)
	r.Until("the focus in the message field", `document.activeElement === `+field)
	r.Eval(field+`.setSelectionRange(99, 99)`, nil)
	r.Type(" client")
	r.Until("the typed text", field+`.value === 'and mention the ping timer in the client'`)
	r.Shot("arrival")

	var address string
	r.Eval("location.href", &address)
	if strings.Contains(address, ticket) || strings.Contains(address, "#") || !strings.HasSuffix(address, "/webapp/chat/"+session) {
		t.Errorf("The address is %s after the arrival.", address)
	}
	var entries struct {
		Entries []struct{ URL string }
	}
	r.must(r.b.call(r.session, "Page.getNavigationHistory", nil, &entries))
	for _, entry := range entries.Entries {
		if strings.Contains(entry.URL, ticket) {
			t.Errorf("The history still holds the ticket: %s", entry.URL)
		}
	}
	// Esc closes the panel and leaves the draft and the page.
	r.Press("Escape")
	r.Gone("Your terminal signed you in.")
	r.Until("the draft after Esc", field+`.value.endsWith('client') && location.pathname.endsWith('`+session+`')`)

	// Enter sends it in the terminal's own conversation, and the field is empty once the server took it.
	r.Press("Enter")
	r.Until("the empty field", field+`.value === ''`)
	r.Eventually("the message in the terminal's conversation", func() bool {
		page := ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Page, &sessionsv1.PageRequest{Id: session})
		return strings.Contains(page.String(), "and mention the ping timer in the client")
	})
	// A request of the terminal's work is answered from here.
	begin(r, "Please clean up.", session)
	r.raised()
	r.Press("Alt+R")
	r.See("rm -rf ./captures")
	// A card that came takes no answer for a moment.
	r.rest()
	r.Press("4")
	r.Gone("1 waiting")
	r.Eventually("the request answered", func() bool { return !waits(r) })
	r.Until("the server and its windows", `document.querySelector('.top .chip')`)
	r.Reach(neutral)
	r.Press("Enter")
	r.See("Who holds each conversation")
	r.See("the terminal")
	r.Shot("windows-terminal")
	r.Press("Escape")

	// The same link does not sign another browser in.
	other := newTab(t)
	other.Allow("401")
	other.Size(1440, 900)
	other.Go(link)
	other.See("This link was used already")
	other.Shot("signin-spent-link")
}

// waits reports whether any conversation waits for the person.
func waits(r *rig) bool {
	for _, s := range ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Live, &agentv1.LiveRequest{}).GetSessions() {
		if s.GetWaiting() {
			return true
		}
	}
	return false
}

// TestTerminalGoes closes the terminal while the browser goes on. The server keeps the conversation for the terminal for a minute, during
// which the browser writes beside it, and says when it is the browser's.
func TestTerminalGoes(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Fixtures: true, Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	stop := watch(r, session)
	r.Go(r.LaunchURL(url.Values{"to": {"chat"}, "session": {session}, "terminal": {"atlas"}}))
	r.See("still attached")
	r.Press("Escape")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	stop()
	r.detach()
	r.Type("In the first minute")
	r.Press("Enter")
	r.Until("the empty field", field+`.value === ''`)
	r.Type("half")
	r.Within(100*time.Second, "the terminal to be gone", `document.body.innerText.includes('The terminal that opened this page has closed.')`)
	r.Shot("arrival-terminal-gone")
	r.Type(" and half")
	r.Until("the text typed meanwhile", `document.activeElement === `+field+` && `+field+`.value === 'half and half'`)
	r.Press("Enter")
	r.Until("the empty field", field+`.value === ''`)
	r.Eventually("both messages", func() bool {
		all := strings.Join(m.Asked(), " ")
		return strings.Contains(all, "In the first minute") && strings.Contains(all, "half and half")
	})
	r.Reach("Dismiss")
	r.Press("Enter")
	r.Gone("The terminal that opened this page has closed.")
}

// standing reads who holds a conversation, as the server tells the window behind conn.
func standing(r *rig, conn *connect.Client, session string) (found, mine, shared bool, holder string) {
	r.t.Helper()
	for _, s := range ask(r, agentv1connect.NewAgentServiceClient(conn).Live, &agentv1.LiveRequest{}).GetSessions() {
		if s.GetSessionId() == session {
			return true, s.GetMine(), s.GetShared(), s.GetHolder()
		}
	}
	return false, false, false, ""
}

// TestBrowserHoldsAfterRestart restarts the server while the terminal is away. The browser is back first and holds the conversation it shows, the
// terminal is refused, and the page says so.
func TestBrowserHoldsAfterRestart(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Fixtures: true, Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	r.Allow("401", "403", "404", "503", "WebSocket", "ERR_CONNECTION_REFUSED")
	turnOn(r)
	watch(r, session)
	r.Go(r.LaunchURL(url.Values{"to": {"chat"}, "session": {session}, "terminal": {"atlas"}}))
	r.See("Type in either window.")
	if found, mine, _, _ := standing(r, r.Conn, session); !found || !mine {
		t.Fatal("The terminal does not hold the conversation it began.")
	}
	r.Press("Escape")
	address := r.Address
	r.stop()
	r.See("This window connects again by itself.")
	r.start(t, address)
	r.Gone("This window connects again by itself.")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	r.Type("Now from here")
	r.Press("Enter")
	r.Until("the empty field", field+`.value === ''`)
	r.Eventually("the message", func() bool { return strings.Contains(strings.Join(m.Asked(), " "), "Now from here") })
	r.attach(t, terminal)
	watch(r, session)
	if _, mine, _, holder := standing(r, r.Conn, session); mine || holder == "" {
		t.Errorf("The terminal that came back may write (%v), and the holder is %q.", mine, holder)
	}
	_, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(t.Context(), &agentv1.SendRequest{SessionId: session, Text: "Me too"})
	if err == nil {
		t.Error("The terminal wrote in the conversation the browser holds.")
	}
	r.See("This browser holds the conversation now.")
	r.Shot("arrival-browser-holds")
}

// TestCopiedTabIsAnotherWindow loads a page again, which stays the window it was, and copies the tab, which makes another one. A copy gets what the
// first tab keeps for itself, as browsers do it.
func TestCopiedTabIsAnotherWindow(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	const window = `(await import('/webapp/js/link/here.js')).here.window`
	name := func(expression string) string {
		t.Helper()
		var text string
		r.Eval(`(async () => `+expression+`)()`, &text)
		return text
	}
	first := name(window)
	r.must(r.b.call(r.session, "Page.reload", nil, nil))
	r.Until("the page after loading it again", `performance.getEntriesByType('navigation')[0].type === 'reload' && document.querySelector('.app .page:not([hidden])')`)
	if again := name(window); again != first {
		t.Errorf("The page loaded again is the window %s, and it was %s.", again, first)
	}
	r.Eval(`sessionStorage.setItem('mark', 'copied'); window.copy = window.open(location.href); null`, nil)
	r.Until("the copy", `window.copy?.document.querySelector('.app .page:not([hidden])')`)
	if mark := name(`window.copy.sessionStorage.getItem('mark')`); mark != "copied" {
		t.Fatal("The tab was not copied with what it keeps, so this would show nothing.")
	}
	copied := name(`new Promise((done) => { const s = window.copy.document.createElement('script'); s.type = 'module'; s.src = '/webapp/js/fixtures/window.js'; window.copy.addEventListener('named', (e) => done(e.detail)); window.copy.document.head.append(s) })`)
	if copied == first || len(copied) != len(first) {
		t.Errorf("The copied tab is the window %q, and the first is %q.", copied, first)
	}
	// The first tab is still the window it was after the copy went.
	r.Eval(`window.copy.close()`, nil)
	r.must(r.b.call(r.session, "Page.reload", nil, nil))
	r.Until("the first page after loading it again", `!window.copy && document.querySelector('.app .page:not([hidden])')`)
	if again := name(window); again != first {
		t.Errorf("The first tab is the window %s after its copy went, and it was %s.", again, first)
	}
}

// TestEndedConversationTakesMessages opens a conversation that ended, as most of yesterday's have, and goes on in it.
func TestEndedConversationTakesMessages(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Fixtures: true, Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
		r.Eventually("the reply", func() bool {
			return strings.Contains(ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Page, &sessionsv1.PageRequest{Id: session}).String(), "Understood.")
		})
		ask(r, agentv1connect.NewAgentServiceClient(r.Conn).End, &agentv1.EndRequest{SessionId: session})
	}})
	r.Until("the password field with the focus", `document.activeElement.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the message field", field)
	r.Visit("chat/" + session)
	r.See("Understood.")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	r.Type("Are you still there?")
	r.Until("the text typed", field+`.value === 'Are you still there?'`)
	r.Press("Enter")
	r.Until("the empty field", field+`.value === ''`)
	r.Eventually("the message in the same conversation", func() bool {
		return strings.Contains(ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Page, &sessionsv1.PageRequest{Id: session}).String(), "Are you still there?")
	})
}

// TestHeldConversation signs in with the password and opens a conversation the terminal holds. The page offers no field that would be refused.
func TestHeldConversation(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Fixtures: true, Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	stop := watch(r, session)
	r.Until("the password field with the focus", `document.activeElement.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	r.Visit("chat/" + session)
	r.See("holds this conversation")
	r.See("Understood.")
	r.Until("no message field", "!"+field)
	r.Shot("held")
	r.Reach("Clone it and go on here")
	r.Press("Enter")
	r.Until("the clone", `location.pathname !== '/webapp/chat/`+session+`' && document.activeElement === `+field)
	r.Type("Mine now")
	r.Press("Enter")
	r.Until("the empty field", field+`.value === ''`)
	r.Eventually("the message in the clone", func() bool { return strings.Contains(strings.Join(m.Asked(), " "), "Mine now") })

	// Once the terminal is gone for good the first conversation is free.
	r.Press("Escape")
	r.Until("the first conversation", `location.pathname === '/webapp/chat/`+session+`'`)
	r.See("holds this conversation")
	stop()
	r.detach()
	// The server keeps it for that window for its grace period, and names it as the holder until then.
	r.Within(100*time.Second, "the message field", field)
}

// TestRefusedSendKeepsTheDraft types a message no model can answer.
func TestRefusedSendKeepsTheDraft(t *testing.T) {
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"chat"}}})
	r.Allow("400")
	r.Press("Escape")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	r.Type("Please answer")
	r.Press("Enter")
	r.See("Choose a model first")
	r.Shot("needs-model")
	r.Reach("Cancel")
	r.Press("Enter")
	r.Until("the draft and the reason", `document.activeElement === `+field+` && `+field+`.value === 'Please answer' && shown('.composer .why[role=alert]')`)
	r.Shot("refused-send")
}

func TestRequestsWaitForThePerson(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("clean up", say{Until: hold, Tool: "terminal", Args: map[string]any{"command": "rm -rf ./captures"}}, say{Text: "Done."})
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"chat"}}, Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Press("Escape")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	r.Type("Please clean up.")
	r.Press("Enter")
	r.Until("the conversation", `location.pathname.startsWith('/webapp/chat/') && document.activeElement === `+field)
	r.Type("I am typ")
	close(hold)
	r.raised()
	r.Type("ing")
	r.Until("the text typed while the request came", `document.activeElement === `+field+` && `+field+`.value === 'I am typing'`)
	r.Shot("waiting")
	if r.Has("[role=dialog]") {
		t.Fatal("A dialog opened by itself.")
	}
	// The dialog opens when the person asks for it. Enter in it answers nothing.
	r.Press("Alt+R")
	r.See("rm -rf ./captures")
	r.Shot("request")
	r.Press("Enter", "Enter", "Space")
	time.Sleep(300 * time.Millisecond)
	r.raised()
	live := ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Live, &agentv1.LiveRequest{})
	if len(live.GetSessions()) == 0 || !live.GetSessions()[0].GetWaiting() {
		t.Fatalf("Enter answered the request: %v", live)
	}
	// Going there is a choice of the person too, and denying it reaches the server.
	r.Reach("Deny")
	r.Press("Enter")
	r.Gone("1 waiting")
	r.Until("the dialog to go", `!document.querySelector('[role=dialog]')`)
	r.Until("the focus back in the message field", `document.activeElement === `+field+` && `+field+`.value === 'I am typing'`)
	r.Eventually("the request answered", func() bool { return !waits(r) })
}

func TestPrimitivesTellTheTruth(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "runs"})
	r.Allow("404")
	r.Until("the broken read", `shown('#broken').innerText.includes('This could not be read')`)
	r.Until("the fine read", `shown('#fine').innerText.startsWith('on ')`)
	r.Until("the followed state", `shown('#pause').innerText === '0 stops'`)
	r.Reach("Fail quietly")
	r.Press("Enter")
	r.Until("the failure as a notice", `document.querySelector('.toast.bad')?.innerText.includes('Read nothing')`)
	r.Reach("End early")
	r.Press("Enter")
	r.Until("the early end", `shown('#early').innerText.includes('It ended early')`)
	r.Reach("Pass over a problem")
	r.Press("Enter")
	r.Until("the problem that was passed over", `shown('#unread .outcome.bad') && !shown('#unread').innerText.includes('All good')`)
	r.Reach("Pause it")
	r.Press("Enter")
	r.Until("the stream to tell the change", `shown('#pause').innerText === '1 stops'`)
	r.Shot("primitives")
}

func TestServerRestarts(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "runs"})
	r.Allow("401", "503", "ERR_CONNECTION_REFUSED", "WebSocket", "404")
	ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Turn, &webappv1.TurnRequest{On: true})
	r.Until("the followed state", `shown('#pause').innerText === '0 stops'`)
	const reads = `performance.getEntriesByType('resource').filter(e => e.name.endsWith('ConfigService/Files')).length`
	var before string
	var count int
	r.Eval(reads, &count)
	r.Eval("import('/webapp/js/link/here.js').then(m => m.here.run.value)", &before)
	address := r.Address
	r.stop()
	r.See("This window connects again by itself.")
	r.Shot("lost")
	r.start(t, address)
	r.Gone("This window connects again by itself.")
	r.Until("another run of the server", `(await import('/webapp/js/link/here.js')).here.run.value !== '`+before+`'`)
	r.Until("what is shown to be read again", reads+" > "+strconv.Itoa(count))
	r.Until("the streams to be back", `shown('#pause').innerText === '0 stops'`)
	r.attach(t, terminal)
	seen := ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Get, &webappv1.GetRequest{})
	if len(seen.GetBrowsers()) != 1 || !seen.GetBrowsers()[0].GetConnected() {
		t.Fatalf("The server knows the browsers %v after the restart.", seen.GetBrowsers())
	}
}

func TestHistory(t *testing.T) {
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"chat"}}})
	r.Press("Escape")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	r.Type("half a thought")
	// A letter in a field is a letter. With Shift+Tab out of the field, g and a letter go to a place.
	r.Press("Shift+Tab")
	r.Press("g", "t")
	r.See("The board is here.")
	r.Press("g", "b")
	r.See("Item 0")
	r.Press("ArrowDown", "ArrowDown", "r")
	r.See("Item 2 again")
	r.Until("the item in the address", `location.pathname === '/webapp/tools/item-2'`)
	// A link to another item while the list shows goes there, and the focus with it.
	r.Visit("tools/item-9")
	r.Until("the item of the link", `document.activeElement.innerText.startsWith('Item 9') && shown('.dh h2, .d h2').innerText === 'Item 9'`)
	r.Press("Escape")
	r.Until("the item before", `location.pathname === '/webapp/tools/item-2'`)
	r.Reach("Note")
	r.Type("kept")
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+field)
	r.Press("Escape")
	r.Until("the list with what was typed", `location.pathname === '/webapp/tools/item-2' && document.querySelector('.page:not([hidden]) input.in').value === 'kept'`)
	r.See("Item 2 again")
	r.Press("Escape")
	r.See("The board is here.")
	r.Press("Escape")
	r.Until("the draft", `location.pathname === '/webapp/chat' && `+field+`.value === 'half a thought'`)
	r.Press("Escape", "Escape")
	r.Until("the first step", `location.pathname === '/webapp/chat' && `+field+`.value === 'half a thought'`)
}

func TestPaletteAndHelp(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	r.See("The board is here.")
	r.Press("Ctrl+K")
	r.See("Places")
	r.Type("reasoning ef")
	r.See("Reasoning effort")
	r.Shot("palette")
	// What the page itself can do is among what is found.
	r.Clear()
	r.Type("new conv")
	r.Until("a command of the page", `[...document.querySelectorAll('.pal .pi')].some(e => e.innerText.includes('New conversation'))`)
	r.Press("Escape")
	r.Press("Ctrl+K")
	r.Type("save model sw")
	r.Until("the setting", `document.querySelector('.pi[aria-selected=true]')?.innerText.includes('Save model switches')`)
	// It leads to the setting and never changes it: Space is typed, and the arrow to the right moves in what was typed.
	r.Press("ArrowDown", "ArrowUp", "Space", "ArrowRight")
	r.still()
	r.Until("the search with the space", `document.activeElement.value === 'save model sw '`)
	r.has("agent.save_model_switches", "false")
	r.Until("the setting still", `document.querySelector('.pi[aria-selected=true]')?.innerText.includes('Save model switches')`)
	r.Press("Enter")
	r.Until("the setting on its page", `location.pathname.startsWith('/webapp/general') && document.activeElement.closest('.set')?.dataset.key.includes('save') !== undefined`)
	r.Press("Escape")
	r.Press("?")
	r.Until("the keys", `document.querySelector('[role=dialog]')?.innerText.includes('Next waiting request')`)
	r.Shot("keys")
	r.Press("Escape")
	r.Until("the keys to go", `!document.querySelector('[role=dialog]')`)
	r.Press("Alt+T")
	r.Until("the light theme", `document.documentElement.dataset.theme === 'light' && localStorage.getItem('icebath.theme') === '"light"'`)
	r.Go("http://" + r.Address + "/webapp/usage")
	r.See("Usage")
	r.Until("the theme after loading again", `document.documentElement.dataset.theme === 'light'`)
	r.Until("the chart", `shown('.chart path')`)
	r.Shot("chart-light")
}

func TestWindows(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	r.Reach(neutral)
	r.Press("Enter")
	r.See("This browser")
	r.See("Attached to this server")
	r.Shot("windows")
	// A link for another browser on this computer, which signs that one in.
	r.Reach("Open in another browser")
	r.Press("Enter")
	r.See("Open this in the other browser")
	r.Shot("windows-link")
	var link string
	r.Eval(`document.querySelector('.link-out code').innerText`, &link)
	other := newTab(t)
	other.Size(1440, 900)
	other.Go(link)
	other.Until("the window of the other browser", `document.querySelector('.app .page:not([hidden])')`)
	r.Eventually("both browsers", func() bool {
		return len(ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Get, &webappv1.GetRequest{}).GetBrowsers()) == 2
	})
	r.Reach("Keep the web client on")
	r.Press("Space")
	r.Eventually("the web client kept on", func() bool {
		return ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Get, &webappv1.GetRequest{}).GetState() == webappv1.State_STATE_ON
	})
	r.Until("the switch", `document.querySelector('.windows .sw').getAttribute('aria-checked') === 'true'`)
	r.Reach("Sign out this browser")
	r.Press("Enter")
	r.See("Password")
	r.Eventually("the other browser alone", func() bool {
		return len(ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Get, &webappv1.GetRequest{}).GetBrowsers()) == 1
	})
}

func TestDoor(t *testing.T) {
	r := open(t, options{Fixtures: true, Door: true, Path: "health"})
	r.Allow("401")
	r.Until("the password field with the focus", `document.activeElement.id === 'door-password'`)
	r.Shot("signin")
	r.Type("wrong password")
	r.Press("Enter")
	r.See("Invalid password.")
	r.Shot("signin-wrong")
	r.Type(password(r))
	r.Press("Enter")
	r.See("Health is here.")
	browsers := ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Get, &webappv1.GetRequest{}).GetBrowsers()
	if len(browsers) != 1 || browsers[0].GetSignIn() != webappv1.SignIn_SIGN_IN_PASSWORD {
		t.Fatalf("The server knows the browsers %v.", browsers)
	}
	// Signed out from the terminal, the window goes back to the door and stays there.
	ask(r, webappv1connect.NewWebappServiceClient(r.Conn).SignOut, &webappv1.SignOutRequest{All: true})
	r.See("This browser was signed out.")
	r.Shot("signin-signed-out")
}

// TestArrivalFromAnotherComputer opens the links of a terminal whose server is on another computer. They hold no ticket, so the person signs in
// with the password, and what the link carried waits for that.
func TestArrivalFromAnotherComputer(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Fixtures: true, Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	const draft = "and mention the ping timer"
	link := func(more url.Values) string { return "http://" + r.Address + "/webapp/launch#" + more.Encode() }
	clean := func(when string) {
		t.Helper()
		var found struct{ Address, Kept string }
		r.Eval(`({ Address: location.href, Kept: JSON.stringify({ ...localStorage, ...sessionStorage }) })`, &found)
		if strings.Contains(found.Address, "#") || strings.Contains(found.Address, "ping") {
			t.Errorf("%s the address still holds the launch: %s", when, found.Address)
		}
		if when == "Before the sign-in" && (strings.Contains(found.Kept, "ping") || strings.Contains(found.Kept, "far-away")) {
			t.Errorf("%s the browser keeps what the launch carried: %s", when, found.Kept)
		}
		var entries struct{ Entries []struct{ URL string } }
		r.must(r.b.call(r.session, "Page.getNavigationHistory", nil, &entries))
		for _, entry := range entries.Entries {
			if strings.Contains(entry.URL, "ping") {
				t.Errorf("%s the history still holds the launch: %s", when, entry.URL)
			}
		}
	}
	carried := url.Values{"to": {"chat"}, "draft": {draft}, "profile": {"default"}, "terminal": {"far-away"}}
	atField := `document.activeElement === ` + field + ` && ` + field + `.value === '` + draft + `'`

	// Signed out: the door first, by keyboard, then the page with the draft and the focus in it.
	r.Go(link(carried))
	r.Until("the password field with the focus", `document.activeElement?.id === 'door-password'`)
	clean("Before the sign-in")
	r.Type("wrong password")
	r.Allow("401", "WebSocket")
	r.Press("Enter")
	r.See("Invalid password.")
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the draft and the focus", atField)
	r.See("You signed in with the server's password.")
	r.See("Terminal on far-away")
	r.See("It is on another computer than the server.")
	if r.Shows("Your terminal signed you in.") {
		t.Error("The panel says the terminal signed this browser in.")
	}
	clean("After the sign-in")
	r.Shot("arrival-password")

	// The same link while signed in goes there at once.
	r.Eval(field+`.value = ''; sessionStorage.clear()`, nil)
	r.Go("about:blank")
	r.Go(link(carried))
	r.Until("the draft and the focus", atField)
	r.See("This browser was signed in already.")
	clean("While signed in")

	// A page with an item and a filter, and the conversation the terminal shows.
	r.Go("about:blank")
	r.Go(link(url.Values{"to": {"tools"}, "arg": {"item-3"}, "filter": {"mine"}, "terminal": {"far-away"}}))
	r.Until("the item and the filter", `location.pathname === '/webapp/tools/item-3' && new URLSearchParams(location.search).get('filter') === 'mine'`)
	r.Go("about:blank")
	r.Go(link(url.Values{"to": {"chat"}, "session": {session}, "draft": {draft}}))
	r.Until("the conversation", `location.pathname === '/webapp/chat/`+session+`'`)

	// Loading the sign-in page again loses what the link carried, and nothing else.
	r.Until("the window", `document.querySelector('.app')`)
	ask(r, webappv1connect.NewWebappServiceClient(r.Conn).SignOut, &webappv1.SignOutRequest{All: true})
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	// What the earlier arrivals put into the field is a draft of this tab, so it goes first.
	r.Eval(`sessionStorage.clear()`, nil)
	r.Go("about:blank")
	r.Go(link(carried))
	r.Until("the door again", `document.activeElement?.id === 'door-password'`)
	r.must(r.b.call(r.session, "Page.reload", nil, nil))
	r.Until("the page after loading it again", `!document.querySelector('.app') && document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("an empty conversation", `location.pathname === '/webapp/chat' && `+field+`.value === ''`)
}

// TestSignedOutByTheServer goes through the ways the server ends a sign-in by itself, and a link it no longer takes. Each time the window
// goes to the door and says why in the server's words.
func TestSignedOutByTheServer(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "health"})
	r.Allow("401", "403", "404", "503", "WebSocket", "ERR_CONNECTION_REFUSED")
	webapp := func() webappv1connect.WebappServiceClient { return webappv1connect.NewWebappServiceClient(r.Conn) }
	const why = `document.querySelector('.why-here')?.innerText.length > 10`
	r.See("Health is here.")

	// Turned off, with the browser signed in.
	ask(r, webapp().Turn, &webappv1.TurnRequest{On: false})
	r.Until("the door and why", why)
	r.See("turned off")
	r.Shot("signin-off")

	// Signed in while the web client was on for this visit alone, and the server starts again: the sign-in is gone, also when it is on by then.
	r.Go(r.LaunchURL(url.Values{"to": {"health"}}))
	r.See("Health is here.")
	if state := ask(r, webapp().Get, &webappv1.GetRequest{}).GetState(); state != webappv1.State_STATE_SESSION {
		t.Fatalf("The web client is %v, so this would show nothing about a sign-in for one visit.", state)
	}
	address := r.Address
	r.stop()
	r.See("This window connects again by itself.")
	r.start(t, address)
	r.attach(t, terminal)
	ask(r, webapp().Turn, &webappv1.TurnRequest{On: true})
	r.Until("the door and why", why)
	r.Until("the password field", `document.querySelector('#door-password')`)
	r.Shot("signin-after-restart")

	// A link that waits while its profile is deleted.
	// A connection with the password may create one, which the terminal's may not.
	owner, err := icebath.Remote(t.Context(), "http://icebath:"+url.QueryEscape(password(r))+"@"+r.Address, icebath.ClientOptions{Label: icebath.Label{Name: "test-owner", Kind: icebath.KindCLI}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	profiles := profilev1connect.NewProfileServiceClient(owner.Conn())
	ask(r, profiles.Create, &profilev1.CreateRequest{Name: "short-lived"})
	launched := ask(r, webapp().Launch, &webappv1.LaunchRequest{Profile: "short-lived"})
	ask(r, profiles.Delete, &profilev1.DeleteRequest{Name: "short-lived"})
	r.Go("about:blank")
	r.Go(launched.GetUrl() + "&to=health")
	r.Until("the door and why", why+` && document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.See("Health is here.")
}

// turnOn keeps the web client on, as the switch in the window does.
func turnOn(r *rig) {
	r.t.Helper()
	ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Turn, &webappv1.TurnRequest{On: true})
}

// TestBrowserNames names the same browsers as the test of the terminal's names.
func TestBrowserNames(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	for agent, want := range map[string]string{
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":                                                        "Firefox on Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0": "Edge on Windows",
		"Mozilla/5.0 (Linux; Android 16) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36":                  "Chrome on Android",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15":         "Safari on macOS",
		"Firefox/140.0": "Firefox", "curl/8.0 (Linux)": "Browser", "": "Browser",
	} {
		var got string
		if r.Eval("import('/webapp/js/shell/windows.js').then(m => m.agent(`"+agent+"`))", &got); got != want {
			t.Errorf("%q is called %q, not %q.", agent, got, want)
		}
	}
}

// TestANoticeOffersTheCommandItNames holds a notice to offering the command its text names as a control, since a person in the browser types no
// commands. Which words are commands is the server's to say, so a path in a text gets none.
func TestANoticeOffersTheCommandItNames(t *testing.T) {
	r := open(t, options{})
	tell := func(said string) {
		r.Eval(`import(new URL('js/link/desk.js', document.baseURI).href).then((m) => { m.tell({ tone: 'warn', said: `+strconv.Quote(said)+` }) })`, nil)
		r.See(said)
	}
	offered := `[...document.querySelectorAll('.toast button')].map((b) => b.innerText.trim()).filter((text) => text.startsWith('/')).join(' ')`
	tell("Open /settings to change it.")
	r.Until("the command as a control", offered+` === '/settings'`)
	tell("It is in /home/someone/notes.txt now.")
	var all string
	r.Eval(offered, &all)
	if all != "/settings" {
		t.Fatalf("The notices offer %q.", all)
	}
}
