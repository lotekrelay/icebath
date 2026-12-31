package web

import (
	"strings"
	"testing"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// TestChatLogLaterAnswers presses what a turn offers and shows another profile or another conversation before the server answered. What
// was pressed stays with the conversation it was pressed in, and nothing of it reaches the one that shows.
func TestChatLogLaterAnswers(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Eval(`Promise.all(['link/call', 'gen/profile'].map(m => import('/webapp/js/' + m + '.js'))).then(([{ send }, { ProfileService }]) => send(ProfileService.Create({ name: 'work' })))`, nil)
	r.Allow("404")
	for _, q := range []string{"First question", "Second question"} {
		r.Say(q)
		r.Idle(r.Session())
		r.Until("the answer to "+q, logLast+`.innerText.includes(`+quoted(q)+`) && `+logLast+`.innerText.includes('Understood.') && !document.querySelector('.going-on')`)
	}
	session := r.Session()
	count := func() int { return len(ask(r, r.sessions().List, &sessionsv1.ListRequest{}).GetSessions()) }
	before := count()
	r.watchCalls()

	// Branch from here is made where it was pressed, and the window that moved to another profile meanwhile is not taken to it.
	r.Press("Alt+J", "ArrowUp")
	r.Eval(`window.hold = 'SessionService/Branch'`, nil)
	r.Press("b")
	r.Until("the branch on its way", `window.waits.length === 1`)
	r.moves("work")
	r.Eval(`window.let()`, nil)
	r.See("This window shows another one by now.")
	var sent []string
	r.Eval(`window.sent.filter(s => s.startsWith('Branch '))`, &sent)
	for _, one := range sent {
		if one != "Branch default" {
			t.Errorf("The branch was asked for as %q.", one)
		}
	}
	r.Eventually("the branch in the profile it was pressed in", func() bool { return count() == before+1 })

	// Edit and send again puts nothing into the field of another conversation.
	r.moves("default")
	r.Visit("chat/" + session)
	r.Until("the conversation again", logLast+`?.innerText.includes('Second question')`)
	r.Eval(logLast+`.focus()`, nil)
	r.Eval(`window.hold = 'SessionService/Prompts'`, nil)
	r.Press("e")
	r.Until("the question on its way", `window.waits.length === 1`)
	r.Visit("chat")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && !document.querySelector('.page:not([hidden]) .tn')`)
	r.Eval(`document.querySelectorAll('.toast button[aria-label=Close]').forEach(b => b.click()); window.let()`, nil)
	r.See("This window shows another conversation by now, so nothing was done.")
	r.Until("an empty field", message+`.value === ''`)

	// Try again goes to the conversation it was pressed in.
	r.Visit("chat/" + session)
	r.Until("the conversation again", logLast+`?.innerText.includes('Second question')`)
	r.Eval(logLast+`.focus()`, nil)
	r.Eval(`window.sent.length = 0; window.hold = 'AgentService/Command'`, nil)
	r.Press("t")
	r.Until("the command on its way", `window.waits.length === 1`)
	r.moves("work")
	r.Eval(`window.let()`, nil)
	r.Eval(`window.sent.filter(s => s.startsWith('Command ') || s.startsWith('Send '))`, &sent)
	if all := strings.Join(sent, ", "); all != "Command default" {
		t.Errorf("Try again went out as %q.", all)
	}
	r.Idle(session)
}
