package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// asksPress sends a click of the pointer to an element at the moment condition holds, before anything else can happen.
func asksPress(r *rig, element, condition string) {
	r.t.Helper()
	r.Eval(`(() => {
		window.pressed = 0
		const press = () => { const e = `+element+`; if (e && (`+condition+`)) { seen.disconnect(); window.pressed++; e.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1 })) } }
		const seen = new MutationObserver(press)
		seen.observe(document, { childList: true, subtree: true, attributes: true, characterData: true })
	})()`, nil)
}

// asksUntouched fails the test when the command ran or the request no longer waits.
func asksUntouched(r *rig, dir, why string) {
	r.t.Helper()
	time.Sleep(400 * time.Millisecond) // Long enough for an answer to have an effect.
	if asksGone(dir) || asksWaiting(r) != 1 {
		r.Shot("failed-" + r.t.Name())
		r.t.Fatal("Something was answered: ", why)
	}
}

// TestChatAsksGateOverAndInPlace lies something over the lines of the request in the conversation, and has the request ask something else under the same
// ID. Neither a key nor the pointer answers then.
func TestChatAsksGateOverAndInPlace(t *testing.T) {
	m := newModel(t)
	dir, command := asksVictim(t)
	m.On("RISK", asksRun(command), say{Text: "It is over."})
	r := talk(t, m, options{})
	r.Say("RISK please")
	asksReady(r, "rm -rf")

	r.Eval(`(() => { const e = document.createElement('div'); e.className = 'over'; e.style.cssText = 'position: fixed; inset: 60px 0 0 0; z-index: 5; background: black'; document.body.append(e) })()`, nil)
	r.have(changed("rm -rf ./other"))
	r.Until("what it asks now", askCard+`.querySelector('.cmdline').textContent.includes('./other')`)
	r.Until("a settled request", asksStill)
	r.Press("Ctrl+Alt+1", "Ctrl+Alt+2", "Ctrl+Alt+3")
	asksUntouched(r, dir, "something lay over it")
	r.Eval(`document.querySelector('.over').remove()`, nil)
	asksReady(r, "./other")

	// The answers of the card before are pressed at the moment the request changes.
	asksPress(r, askCard+`?.querySelector('.acts .btn')`, askCard+`.querySelector('.cmdline')?.textContent.includes('./third')`)
	r.have(changed("rm -rf ./third"))
	r.Press("Ctrl+Alt+1")
	r.Until("the click", `window.pressed === 1`)
	asksUntouched(r, dir, "it had just changed")
	asksFocused(r)
	asksReady(r, "./third")
	r.Press("Ctrl+Alt+1")
	r.Eventually("the folder gone", func() bool { return asksGone(dir) }) // The server runs what it asked about.
}

// TestChatAsksGateAsItComes presses the first answer at the moment the card appears, in place of what was there.
func TestChatAsksGateAsItComes(t *testing.T) {
	m := newModel(t)
	dir, command := asksVictim(t)
	m.On("RISK", asksRun(command), say{Text: "It is over."})
	r := talk(t, m, options{})
	asksPress(r, askCard+`?.querySelector('.acts .btn')`, "true")
	r.Say("RISK please")
	r.Until("the click", `window.pressed === 1`)
	asksUntouched(r, dir, "it had just come")
	asksReady(r, "rm -rf")
	r.Press("Ctrl+Alt+0")
	r.See("It is over.")
	if asksGone(dir) {
		t.Fatal("The denied command ran.")
	}
}

// TestChatAsksGatePassword has sudo ask for the password as an ordinary question of the conversation, with more of the command than fits. The password
// goes out only once all of the command was on screen.
func TestChatAsksGatePassword(t *testing.T) {
	dir := asksPrograms(t, false, map[string]string{"sudo": asksSudo})
	m := newModel(t)
	m.On("ROOT", asksRun("sudo echo '"+strings.Repeat("one more line of the text\n", 160)+"'"), say{Text: "Sudo is over."})
	r := talk(t, m, options{})
	ran := func() bool { _, err := os.Stat(filepath.Join(dir, "ran")); return err == nil }
	r.Say("ROOT please")
	r.Until("a request", askCard)
	if !r.Has(`.ask input[type=password]`) {
		asksReady(r, "sudo")
		r.Press("Ctrl+Alt+1")
	}
	r.Until("the password request", `document.querySelector('.asks .ask input[type=password]')`)
	r.Until("a settled request", asksStill)
	r.Until("lines that are not shown", `document.querySelector('.asks .ask .unread')?.checkVisibility()`)
	r.Eval(askCard+`.querySelector('input[type=password]').focus({ preventScroll: true })`, nil)
	r.Type("frost")
	r.Press("Enter")
	time.Sleep(400 * time.Millisecond)
	if ran() || !r.Has(`.ask input[type=password]`) {
		t.Fatal("The password was sent before all of the command was on screen.")
	}
	asksShots(r, "password-early")
	asksReady(r, "sudo")
	r.Eval(askCard+`.querySelector('input[type=password]').focus()`, nil)
	r.Clear()
	r.Type("frost")
	r.Press("Enter")
	r.See("Sudo is over.")
	if !ran() {
		t.Fatal("Sudo did not get the password.")
	}
}

// TestChatAsksGateTextInFlight takes a request away in the middle of a word. The rest of the word does not land in the draft, and typing goes on after a
// pause.
func TestChatAsksGateTextInFlight(t *testing.T) {
	m := newModel(t)
	dir, command := asksVictim(t)
	m.On("RISK", asksRun(command), say{Text: "It is over."})
	r := talk(t, m, options{})
	r.Say("RISK please")
	asksReady(r, "rm -rf")
	r.Press("Alt+G")
	r.Until("the reason", `document.activeElement.labels?.[0]?.innerText === 'Tell the agent why not'`)
	var got []any
	r.Eval(`(async () => {
		const { waitingSessions } = await import('/webapp/js/link/sessions.js')
		const key = (name) => { const e = new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true }); document.activeElement.dispatchEvent(e); return e.defaultPrevented }
		key('b')
		waitingSessions.peek()[0].approvals.value = []
		await new Promise(r => setTimeout(r, 50))
		const there = document.activeElement === `+message+`
		const first = key('e'), enter = key('Enter')
		await new Promise(r => setTimeout(r, 1100))
		return [there, first, enter, key('n')]
	})()`, &got)
	if len(got) != 4 || got[0] != true || got[1] != true || got[2] != true || got[3] != false {
		t.Fatalf("The focus came back, the next letter and Enter were held, and a later one was not: %v", got)
	}
	if asksGone(dir) {
		t.Fatal("The command ran.")
	}
}

// TestChatAsksGateFailure presses a remedy at the moment the failure appears, and presses a key twice whose digit means another remedy the second time.
func TestChatAsksGateFailure(t *testing.T) {
	m := newModel(t)
	g := asksGated(t, m)
	r := talk(t, m, options{Prepare: func(r *rig) { asksSet("general.timezone", "Europe/Zurich")(r); asksTwoAccounts(r) }})
	asksPress(r, `document.querySelector('.trouble .remedy .btn')`, "true") // Switch to the other account.
	g.spend(r, "first")
	r.Until("the click", `window.pressed === 1`)
	if g.second.Load() != 0 || !r.Has(".trouble") {
		t.Fatal("A click switched the account as the failure appeared.")
	}
	var key string
	r.Eval(`[...document.querySelectorAll('.trouble .remedy')].find(e => e.innerText.startsWith('Wait until')).querySelector('kbd').innerText.trim().replace(/\s+/g, '+')`, &key)
	before := g.asked.Load()
	r.Press(key)
	r.See("goes out again at")
	r.Press(key) // It is Retry now by now.
	time.Sleep(400 * time.Millisecond)
	if !r.Shows("goes out again at") || g.asked.Load() != before {
		t.Fatal("The second press took another remedy.")
	}
	r.Until("a settled remedy", asksStill)
	asksRemedy(r, "Do not wait")
	r.Gone("goes out again at")
}
