package web

import (
	"strings"
	"testing"
	"time"

	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
)

// TestSafetyStop pauses everything while a reply runs, and resumes. The key works on every page of the place, in a field too, and what the page says
// is never older than what the server says.
func TestSafetyStop(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	defer close(hold)
	m.On("a long story", say{Text: "Once upon a time ", Until: hold})
	r := open(t, options{Path: "approvals?tab=rules", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("401", "503", "ERR_CONNECTION_REFUSED", "WebSocket", "404")
	r.Press("Escape")
	stops := func() []*pausev1.Stop {
		return ask(r, pausev1connect.NewPauseServiceClient(r.Conn).Get, &pausev1.GetRequest{}).GetStops()
	}
	agent := agentv1connect.NewAgentServiceClient(r.Conn)
	busy := func() bool {
		for _, s := range ask(r, agent.Live, &agentv1.LiveRequest{}).GetSessions() {
			if s.GetBusy() {
				return true
			}
		}
		return false
	}
	r.See("Not paused")
	session := begin(r, "Tell me a long story.")
	watch(r, session)
	r.Eventually("the reply to run", busy)

	r.Eval(`document.querySelector('.page:not([hidden]) .tester input').focus()`, nil)
	r.Press("Alt+.")
	r.Until("the dialog", `document.querySelector('.dialog h2')?.innerText === 'Emergency stop' && document.activeElement.innerText.startsWith('Pause now')`)
	r.Shot("stop-dialog")
	if len(stops()) != 0 {
		t.Fatal("The key alone paused.")
	}
	r.Press("Enter")
	r.Eventually("the stop", func() bool { return len(stops()) == 1 && stops()[0].GetProfile() == "" })
	r.Eventually("the reply to end", func() bool { return !busy() })
	r.Until("the stop on the page", safetyShows(`$.querySelector('.stopline [data-paused]')?.innerText.includes('is paused')`))
	r.Gone("Not paused")
	r.Shot("stop-paused")
	r.Eval(`document.querySelector('.page:not([hidden]) .stopline summary').focus()`, nil)
	r.Press("Enter")
	r.See("Scheduled jobs")
	r.Shot("stop-held")
	for _, page := range []string{"sandbox", "security", "egress", "secrets"} {
		r.Visit(page)
		r.Until("the stop on "+page, safetyShows(`$.dataset.page === `+quoted(page)+` && $.querySelector('.stopline [data-paused]')`))
	}

	// Resuming starts what was held, so it asks, and Enter alone answers no.
	r.Reach("Resume")
	r.Press("Enter")
	r.safetyAsks("Resume icebath?", "Resume")
	r.Shot("stop-resume")
	r.Press("Enter")
	r.Until("the question gone", `!document.querySelector('.dialog')`)
	if len(stops()) != 1 {
		t.Fatal("Enter alone resumed.")
	}
	r.Reach("Resume")
	r.Press("Enter")
	r.safetyAsks("Resume icebath?", "Resume")
	r.safetyAnswer("Resume")
	r.Eventually("no stop", func() bool { return len(stops()) == 0 })
	r.See("Not paused")
	// What was stopped goes on, and so does everything else.
	hello := begin(r, "Hello, are you there?")
	r.Eventually("a reply in another conversation", func() bool { return strings.Contains(strings.Join(m.Asked(), " "), "are you there") })
	m.On("go on", say{Text: "And they lived happily."})
	begin(r, "Please go on.", session)
	for end := time.Now().Add(patience); !strings.Contains(strings.Join(m.Asked(), " "), "go on"); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			live := ask(r, agent.Live, &agentv1.LiveRequest{})
			queue := ask(r, agent.ListQueue, &agentv1.ListQueueRequest{SessionId: session})
			t.Fatalf("The stopped conversation did not go on.\nIt was %s and the other %s.\nLive: %v\nQueue: %v\nAsked: %q", session, hello, live, queue, m.Asked())
		}
	}

	// Another client pauses, and the page says so without being asked.
	ask(r, pausev1connect.NewPauseServiceClient(r.Conn).Pause, &pausev1.PauseRequest{Everything: true, Reason: "the demo"})
	r.See("the demo")
	ask(r, pausev1connect.NewPauseServiceClient(r.Conn).Unpause, &pausev1.UnpauseRequest{Everything: true})
	r.See("Not paused")

	// Without the server nothing is known, and the page does not say that icebath runs.
	address := r.Address
	r.stop()
	r.See("It is not known whether icebath is paused.")
	r.Until("no word that it runs", safetyShows(`!$.querySelector('.stopline').innerText.includes('Not paused')`))
	r.Shot("stop-unknown")
	r.start(t, address)
	r.attach(t, terminal)
}

// TestSafetyStopKey presses the key of the emergency stop on a page of another place, on every system, in a field too. It opens the dialog and pauses
// nothing, and Enter after it pauses.
func TestSafetyStopKey(t *testing.T) {
	r := open(t, options{Path: "profiles"})
	// The window has to be on the page before it loads again, or the page it was opened for is lost with the link that named it.
	r.Until("the profiles", `document.querySelector('.page:not([hidden]) .dh h2')`)
	stops := func() int {
		return len(ask(r, pausev1connect.NewPauseServiceClient(r.Conn).Get, &pausev1.GetRequest{}).GetStops())
	}
	for _, k := range []struct{ platform, shown, init string }{
		{"Win32", "Alt .", `{ key: '.', code: 'Period', altKey: true }`},
		{"Linux x86_64", "Alt .", `{ key: '.', code: 'Period', altKey: true }`},
		{"MacIntel", "Ctrl Option .", `{ key: '≥', code: 'Period', altKey: true, ctrlKey: true }`},
	} {
		r.on(k.platform)
		// Nothing is open after a load, and Esc on a page goes back to the one before, so no key is pressed here.
		r.Until("the profiles", `document.querySelector('.page:not([hidden]) .dh h2')`)
		var shown string
		r.Eval(`import('/webapp/js/core/keys.js').then((m) => m.shownKey(m.commands().find((c) => c.title === 'Emergency stop').key))`, &shown)
		if shown != k.shown {
			t.Errorf("%s: the key is shown as %q.", k.platform, shown)
		}
		for _, where := range []string{"nowhere", "in a field"} {
			r.Eval(`(() => {
				document.activeElement?.blur()
				let at = document.body
				if (`+quoted(where)+` === 'in a field') { at = document.createElement('input'); document.querySelector('.page:not([hidden])').append(at); at.focus() }
				at.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...`+k.init+` }))
			})()`, nil)
			r.Until("the dialog on "+k.platform+", "+where, `document.querySelector('.dialog h2')?.innerText === 'Emergency stop' && document.activeElement.innerText.startsWith('Pause now')`)
			time.Sleep(150 * time.Millisecond)
			if n := stops(); n != 0 {
				t.Fatalf("%s: the key alone paused.", k.platform)
			}
			r.Press("Escape")
			r.Until("no dialog", `!document.querySelector('.dialog')`)
		}
	}
	// With the keyboard itself, from the page of another place to a pause, where the key is Alt and the dot.
	r.on("Linux x86_64")
	r.Until("the profiles", `document.querySelector('.page:not([hidden]) .dh h2')`)
	r.Press("Alt+.")
	r.Until("the dialog", `document.activeElement.innerText.startsWith('Pause now')`)
	r.Press("Enter")
	r.Eventually("the stop", func() bool { return stops() == 1 })
}

// TestSafetyStopOverADialog opens the emergency stop while another dialog is open. Whoever has to stop an agent does not close a dialog first.
func TestSafetyStopOverADialog(t *testing.T) {
	r := open(t, options{Path: "profiles"})
	r.Until("the profiles", `document.querySelector('.page:not([hidden]) .dh h2')`)
	r.Press("?")
	r.Until("the keys", `!!document.querySelector('.dialog, [role=dialog]')`)
	r.Press("Alt+.")
	r.Until("the stop over it", `[...document.querySelectorAll('.dialog h2')].some((h) => h.innerText === 'Emergency stop') && document.activeElement.innerText.startsWith('Pause now')`)
	if n := len(ask(r, pausev1connect.NewPauseServiceClient(r.Conn).Get, &pausev1.GetRequest{}).GetStops()); n != 0 {
		t.Fatal("The key alone paused.")
	}
}
