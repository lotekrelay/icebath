package web

import (
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// TestChatFirstMessage starts a conversation with its first message and goes on in it.
func TestChatFirstMessage(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Say("Say hello.")
	session := r.Session()
	r.See("Understood.")
	r.Say("And once more.")
	r.Eventually("both messages in one conversation", func() bool {
		return strings.Contains(r.all(session), "Say hello.") && strings.Contains(r.all(session), "And once more.")
	})
	if again := r.Session(); again != session {
		t.Errorf("The second message went to %s, not to %s.", again, session)
	}
	r.Shot("first-message")
}

// TestChatMessagesGoInOrder writes three messages before the first has started the conversation. All of them go to the one it starts.
func TestChatMessagesGoInOrder(t *testing.T) {
	r := talk(t, newModel(t), options{})
	for _, text := range []string{"The first", "The second", "The third"} {
		r.Type(text)
		r.Press("Enter")
	}
	session := r.Session()
	r.Eventually("all three in one conversation, in order", func() bool {
		all := r.all(session)
		one, two, three := strings.Index(all, "The first"), strings.Index(all, "The second"), strings.Index(all, "The third")
		return one >= 0 && one < two && two < three
	})
}

// TestChatRefusedMessageComesBack sends a message no model can answer. It is in the field again with the reason.
func TestChatRefusedMessageComesBack(t *testing.T) {
	r := talk(t, nil, options{})
	r.Allow("400", "412")
	r.Type("Please answer")
	r.Press("Enter")
	r.See("Choose a model first")
	r.Reach("Cancel")
	r.Press("Enter")
	r.Until("the message in the field", message+`.value === 'Please answer'`)
	r.Until("the reason", `JSON.parse(sessionStorage.getItem('icebath.draft.message more ')).why.length > 10`)
	// Loading the page again keeps it.
	r.Go("http://" + r.Address + "/webapp/chat")
	r.Until("the message after loading again", message+`.value === 'Please answer'`)
}

// TestChatEscape opens a panel and goes back with Esc. A reply that runs goes on.
func TestChatEscape(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	defer close(hold)
	m.On("Take your time", say{Until: hold, Text: "Never said."})
	r := talk(t, m, options{})
	r.Say("Take your time")
	session := r.Session()
	r.Eventually("the reply", func() bool { return r.busy(session) })
	r.Press("Alt+H")
	r.Until("the panel", `document.querySelector('.panel') && location.search.includes('panel=history')`)
	r.Press("Escape")
	r.Until("the panel to go and the field to have the focus", `!document.querySelector('.panel') && document.activeElement === `+message)
	if !r.busy(session) {
		t.Fatal("Closing the panel stopped the reply.")
	}
	r.Eval(`(() => { window.stops = []; const f = window.fetch; window.fetch = async (u, o) => { const a = await f(u, o); if (String(u).endsWith('/Stop')) window.stops.push(o.body + ' -> ' + await a.clone().text()); return a } })()`, nil)
	r.Press("Escape")
	r.Until("the page to ask for the stop", `window.stops.length === 1`)
	var stops []string
	r.Eval(`window.stops`, &stops)
	t.Log(stops)
	r.Eventually("the reply to stop", func() bool { return !r.busy(session) })
}

// TestChatSideBySide shows two conversations beside each other. What is typed goes to the one with the focus.
func TestChatSideBySide(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Say("In the first one")
	first := r.Session()
	r.Idle(first)
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+message)
	r.Say("In the second one")
	second := r.Session()
	r.Idle(second)
	r.Visit("chat/" + first + "?beside=" + second)
	r.Until("both", `document.querySelectorAll('.pane').length === 2 && document.querySelector('.panes').innerText.includes('In the first one') && document.querySelector('.panes').innerText.includes('In the second one')`)
	r.Shot("side-by-side")
	r.Eval(`document.querySelectorAll('.pane textarea')[1].focus()`, nil)
	r.Until("the second to be active", `document.querySelectorAll('.pane')[1].classList.contains('active')`)
	r.Say("Only for the second")
	r.Eventually("the message in the second", func() bool { return strings.Contains(r.all(second), "Only for the second") })
	if strings.Contains(r.all(first), "Only for the second") {
		t.Error("The message went to the first one too.")
	}
}

// TestChatSwitchingNeverHangs goes from one conversation to another over and over while a reply streams in one of them.
func TestChatSwitchingNeverHangs(t *testing.T) {
	m := newModel(t)
	m.On("Talk a lot", say{Text: strings.Repeat("word after word and ", 4000)})
	r := talk(t, m, options{})
	r.Say("Short")
	first := r.Session()
	r.Idle(first)
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+message)
	r.Say("Talk a lot")
	second := r.Session()
	for range 15 {
		r.Visit("chat/" + first)
		r.Until("the first", `document.querySelector('.pane').innerText.includes('Short')`)
		r.Visit("chat/" + second)
		r.Until("the second", `document.querySelector('.pane').innerText.includes('Talk a lot')`)
	}
	r.Type("still here")
	r.Until("the typed text", message+`.value === 'still here'`)
}

// TestChatTranscript applies events one by one the way the client contract says a transcript is built.
func TestChatTranscript(t *testing.T) {
	r := talk(t, nil, options{})
	var wrong []string
	r.Eval(`(async () => {
  const { Transcript } = await import('/webapp/js/chat/transcript.js')
  const { labelOf, fold, unfold } = await import('/webapp/js/chat/pasted.js')
  const { AgentService } = await import('/webapp/js/gen/plugins_agent.js')
  const wrong = [], is = (what, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) wrong.push(what + ': ' + JSON.stringify(got) + ', not ' + JSON.stringify(want)) }
  // The events are read the way the stream reads them.
  const ev = (json) => AgentService.Watch({}).method.output.decode(json)
  const t = new Transcript(), take = (...all) => { let last; for (const e of all) last = t.apply(ev(e)); return last }
  const label = { name: 'todo', latestOnly: true }
  take({ cursor: { epoch: 'a' } }, { state: { model: 'm', cost: 2, project: 'p', directory: '/d' } },
    { message: { role: 'ROLE_USER', text: 'one', id: '1', uid: 'u1' } },
    { message: { role: 'ROLE_ASSISTANT', id: '2', uid: 'u2', toolCalls: [{ id: 'c', name: 'todo', labels: [label] }, { id: 'c', name: 'todo', labels: [label] }] } },
    { message: { role: 'ROLE_TOOL', id: '3', uid: 'u3', toolCallId: 'c', text: 'first' } }, { message: { role: 'ROLE_TOOL', id: '4', uid: 'u4', toolCallId: 'c', text: 'second' } })
  is('unsettled', t.settled, false)
  take({ snapshotEnd: { busy: true, live: true } })
  is('settled', [t.settled, t.busy, t.live], [true, true, true])
  is('pairs, first in first out', t.entries[1].results.map((m) => m.text), ['first', 'second'])
  is('only the newest counts', t.entries[1].stale, [true, false])
  is('answered', t.entries.map((e) => e.answered), [false, false, true, true])
  const before = t.entries
  take({ sequence: '1', delta: { text: 'he' } }, { sequence: '2', delta: { text: 'llo', reasoning: 'why' } })
  is('the draft', [t.text, t.reasoning], ['hello', 'why'])
  is('a delta changes no entry', t.entries === before, true)
  take({ delta: { restart: true, text: 'new' } })
  is('a restart', t.text, 'new')
  take({ message: { role: 'ROLE_ASSISTANT', text: 'done', id: '5', uid: 'u5' } })
  is('a message ends the draft', [t.text, t.entries.length], ['', 5])
  take({ noted: { kind: 'NOTICE_KIND_WARNING', text: 'heed' } }, { turnStarted: { turnId: 'x' } }, { turn: { turnId: 'x', userRow: '1', summary: '3s' } })
  is('the turn is on the message of the person', [t.entries[0].turn?.summary, t.turn], ['3s', ''])
  take({ changed: { role: 'ROLE_TOOL', id: '4', uid: 'u4', toolCallId: 'c', text: 'edited' } })
  is('an edited result', t.entries[1].results[1].text, 'edited')
  take({ state: { cost: 1 } })
  is('the state keeps what is left out', [t.state.model, t.state.cost, t.state.project], ['m', 2, 'p'])
  take({ subagent: { kind: 'progress', id: 's9' } }, { subagent: { kind: 'spawn_requested', id: 's1', taskIndex: 1 } }, { subagent: { kind: 'start', id: 's0', goal: 'g' } }, { subagent: { kind: 'complete', id: 's0', status: 'FAILED', summary: 'no' } }, { subagent: { kind: 'progress', id: 's0', text: 'late' } })
  is('the fan-out', t.agents.map((a) => [a.id, a.status, a.goal]), [['s0', 'failed', 'g'], ['s1', 'queued', '']])
  take({ extensionEvent: { extension: 'x', name: 'x.message', event: 'message', payload: { id: 'p', text: 'hi' } } })
  const keys = t.entries.map((e) => e.key)
  // The stream starts over: the extension's message stays, since no snapshot sends it, and every message has the key it had.
  take({ cursor: { epoch: 'b' } }, { message: { role: 'ROLE_USER', text: 'one', id: '1', uid: 'u1' } }, { message: { role: 'ROLE_ASSISTANT', text: 'done', id: '5', uid: 'u5' } }, { notice: 'heed' }, { snapshotEnd: { busy: false } })
  is('after starting over', t.entries.map((e) => e.message?.text || e.notice || e.posted?.text), ['one', 'done', 'heed', 'hi'])
  is('the keys stay', keys.includes(t.entries[0].key) && keys.includes(t.entries[1].key), true)
  is('nothing waits', [t.busy, t.agents.length, t.text], [false, 0, ''])
  const did = take({ rewind: { messages: 0 } })
  is('a rewind keeps the notices and gives the text back', [did.taken, t.entries.map((e) => e.notice || e.posted?.text)], ['one', ['heed', 'hi']])
  is('the next session', take({ continued: 'next' }), { session: 'next' })
  is('no two keys are the same', new Set(t.entries.map((e) => e.key)).size, t.entries.length)
  // The labels are those of the server's package pkg/pasted.
  const five = 'The quick brown fox jumps over\nthe lazy dog again and again\nline three\nline four\nthe very last line of it'
  is('labels', [five, 'one\ntwo\nthree\nfour\nfive', 'a single long line', '\n\n', ' ', 'x]]y\nb\nc\nd\ne', 'row\n'.repeat(1499) + 'row'].map((s) => labelOf(s)),
    ['[[ [5 lines · 105 characters] ]]', '[[ one two three four five [5 lines] ]]', '[[ a single long line [1 line] ]]', '[[ [3 lines · 2 characters] ]]', '[[ [1 line · 1 character] ]]', '[[ x] ]y b c d e [5 lines] ]]', '[[ [1.5k lines · 5999 characters] ]]'])
  const a = fold(five, []), b = fold(five.toUpperCase(), [a])
  is('two that read alike', a.label === b.label, false)
  is('unfolding once', unfold('x ' + b.label + ' y ' + a.label, [a, b]), 'x ' + b.text + ' y ' + a.text)
  is('a label in a paste stays', unfold('q', [{ label: 'q', text: 'q q' }]), 'q q')
  return wrong
})()`, &wrong)
	for _, w := range wrong {
		t.Error(w)
	}
}

// TestChatPhone does a conversation on a phone from the first message to the next one: a command is asked about and answered, the reply is read, a
// panel opens and closes, and another conversation is found in the drawer and opened. Nothing is ever wider than the window.
func TestChatPhone(t *testing.T) {
	m := newModel(t)
	m.On("clean up", say{Tool: "terminal", Args: map[string]any{"command": "rm -rf ./captures"}}, say{Text: "It is clean."})
	r := talk(t, m, options{Phone: true})
	fits := func(where string) {
		t.Helper()
		r.Until("nothing wider than the window "+where, `document.documentElement.scrollWidth <= innerWidth`)
		r.Until("the message field inside the window "+where, `(() => { const b = `+message+`?.getBoundingClientRect(); return !b || b.width === 0 || (b.left >= 0 && b.right <= innerWidth && b.bottom <= innerHeight) })()`)
	}
	r.Say("Say hello.")
	first := r.Session()
	r.See("Understood.")
	fits("after a reply")
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
	r.Say("Please clean up")
	second := r.Session()
	r.See("rm -rf ./captures")
	r.Until("the answers", `[...document.querySelectorAll('.ask .btn')].some(b => b.getBoundingClientRect().bottom <= innerHeight && b.getBoundingClientRect().right <= innerWidth && !b.disabled && b.getAttribute('aria-disabled') !== 'true')`)
	fits("with a request")
	r.Shot("phone-request")
	r.Press("Ctrl+Alt+1")
	r.See("It is clean.")
	r.Idle(second)
	r.Shot("phone-reply")
	r.Press("Alt+U")
	r.Until("the panel", `document.querySelector('.page:not([hidden]) section.panel')?.checkVisibility() && document.querySelector('section.panel').getBoundingClientRect().right <= innerWidth`)
	fits("with a panel")
	r.Press("Escape")
	r.Until("the panel to go", `!document.querySelector('.page:not([hidden]) section.panel')`)
	r.Until("the message field with the focus", `document.activeElement === `+message)
	r.Click(`[aria-label="Places and pages"]`)
	r.Until("the list of conversations", `document.querySelector('.page:not([hidden]) .side .sess')?.checkVisibility()`)
	r.Shot("phone-drawer")
	r.Click(`.page:not([hidden]) .side .sess[href*="` + first + `"]`)
	r.Until("the first conversation", `location.pathname.endsWith(`+quoted(first)+`) && !document.querySelector('.app.side-open')`)
	r.See("Say hello.")
	fits("in the other conversation")
}

// TestChatStaysWithItsProfile sends a message and sets a goal, and moves the window to another profile before the server's answer is there. The work is in
// the profile the person saw as they pressed, nothing of it reaches the other one, and the window stays where they went.
func TestChatStaysWithItsProfile(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: func(r *rig) {
		ask(r, profilev1connect.NewProfileServiceClient(r.Conn).Create, &profilev1.CreateRequest{Name: "work", Clone: true})
	}})
	r.watchCalls()
	in := func(profile string) (all []*sessionsv1.Session) {
		return ask(r, r.sessions().List, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Profile: profile}}).GetSessions()
	}
	r.Eval(`window.hold = 'AgentService/Send'`, nil)
	r.Type("Said in the first profile")
	r.Press("Enter")
	r.Until("the message on its way", `window.waits.length === 1`)
	r.moves("work")
	r.Eval(`window.let()`, nil)
	r.Eventually("the message in the first profile", func() bool {
		for _, s := range in("default") {
			for _, m := range ask(r, r.sessions().Page, &sessionsv1.PageRequest{Id: s.GetId(), Profile: "default", View: "display"}).GetMessages() {
				if m.GetText() == "Said in the first profile" {
					return true
				}
			}
		}
		return false
	})
	time.Sleep(500 * time.Millisecond)
	r.Until("the new conversation of the other profile", `location.pathname === '/webapp/chat' && !location.search.includes('default') && `+message+`.value === ''`)
	if all := in("work"); len(all) != 0 {
		t.Fatalf("The other profile has %v.", all)
	}

	// A goal starts the conversation it needs first. The window moves back while that is made.
	r.Visit("chat?panel=goal")
	r.Reach("Set a goal")
	r.Press("Enter")
	r.Reach("What the agent achieves")
	r.Type("Set in the second profile")
	r.Eval(`window.hold = 'SessionService/Create'`, nil)
	r.Reach("Set the goal")
	r.Press("Enter")
	r.Until("the conversation on its way", `window.waits.length === 1`)
	r.moves("default")
	r.Eval(`window.let()`, nil)
	r.Eventually("the conversation in the second profile", func() bool { return len(in("work")) == 1 })
	time.Sleep(time.Second)
	for _, s := range in("default") {
		if g := ask(r, r.agent().Controls, &agentv1.ControlsRequest{SessionId: s.GetId(), Profile: "default"}).GetControl().GetGoal(); g != nil {
			t.Fatalf("The first profile got the goal %q.", g.GetText())
		}
	}
}
