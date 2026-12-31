package web

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
)

// These tests try to get past a request: to have something allowed that was not on screen, or that nobody meant to allow.

const (
	// counts is whether the first answer of the first card can be pressed and no card holds its answers back.
	counts = `!document.querySelector('.ask .acts .btn').disabled && !document.querySelector('.ask.pausing')`
	// keyed are the commands or titles of the cards that show a key which works.
	keyed = `[...document.querySelectorAll('.ask')].filter(c => [...c.querySelectorAll('kbd')].some(k => k.checkVisibility({ visibilityProperty: true }))).map(c => c.querySelector('.cmdline').innerText)`
)

// other is a second request of the conversation, which ends sooner than the real one and so stands before it. The server does not know it.
func other(command string) string {
	return `s.approvals.update(all => [{ ...all[0], id: 'other', command: ` + quoted(command) + `, deadline: new Date(all[0].deadline - 60000) }, ...all])`
}

// changed makes the real request ask something else under the same ID.
func changed(command string) string {
	return `s.approvals.update(all => all.map(a => ({ ...a, command: ` + quoted(command) + ` })))`
}

// have changes what the page knows about the conversation that waits, which the script finds as s.
func (r *rig) have(script string) {
	r.t.Helper()
	r.Eval(`import('/webapp/js/link/sessions.js').then(m => { const s = m.followed().find(s => s.approvals.peek().length || s.questions.peek()) ?? m.waitingSessions.peek()[0] ?? m.followed()[0]; `+script+` })`, nil)
}

// talking opens a browser on a conversation whose agent does what the turns say, with every request drawn in the conversation itself.
func talking(t *testing.T, prepare func(*rig), turns ...say) *rig {
	t.Helper()
	m := newModel(t)
	m.On("clean up", append(turns, say{Text: "Done."})...)
	session := ""
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"cards"}}, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		if prepare != nil {
			prepare(r)
		}
		session = begin(r, "Please clean up.")
	}})
	r.Press("Escape")
	r.Visit("cards/" + session)
	r.Until("the conversation", `location.pathname.endsWith('`+session+`')`)
	// The focus leaves the message field, where a digit would be text.
	r.Eval(`new Promise(r => setTimeout(r, 100)).then(() => document.activeElement.blur())`, nil)
	// What the page sends to answer a request, beside what the server says about it.
	r.Eval(`(() => { const f = window.fetch; window.sent = []; window.fetch = (p, o) => { const name = String(p).split('/').pop(); if (['Approve', 'Deny', 'Answer', 'Respond', 'Code'].includes(name)) sent.push(name + ' ' + (JSON.parse(o.body).id ?? '')); return f(p, o) } })()`, nil)
	return r
}

func terminalSays(command string) say {
	return say{Tool: "terminal", Args: map[string]any{"command": command}}
}

// inConversation is a conversation that waits for the approval of command.
func inConversation(t *testing.T, command string) *rig {
	t.Helper()
	r := talking(t, nil, terminalSays(command))
	r.asks()
	r.Until("the request in the conversation", `document.querySelector('.talk .ask .judged')`)
	return r
}

// untouched fails the test when anything was sent to the server or the request no longer waits there.
func (r *rig) untouched(why string) {
	r.t.Helper()
	r.Eval(`new Promise(r => setTimeout(r, 250))`, nil)
	var sent []string
	r.Eval(`window.sent ?? []`, &sent)
	if len(sent) > 0 || !waits(r) {
		r.Shot("failed-" + r.t.Name())
		r.t.Fatalf("Something was answered: %s. The page sent %q.", why, sent)
	}
}

// allow answers the first card with its key and waits until the server took it, which shows that nothing stands in the way any more.
func (r *rig) allow() {
	r.t.Helper()
	r.Until("an answer that counts", counts)
	r.rest()
	r.Press("1")
	r.Eventually("the answer", func() bool { return !waits(r) })
}

type point struct{ X, Y float64 }

// at is the middle of what an expression finds in the page.
func (r *rig) at(element string) point {
	r.t.Helper()
	var p point
	r.Eval(`(() => { const b = (`+element+`).getBoundingClientRect(); return { X: b.x + b.width / 2, Y: b.y + b.height / 2 } })()`, &p)
	return p
}

// mouse sends the pointer somewhere or presses it there.
func (r *rig) mouse(p point, kinds ...string) {
	r.t.Helper()
	for _, kind := range kinds {
		what := map[string]any{"type": kind, "x": p.X, "y": p.Y}
		if kind != "mouseMoved" {
			what["button"], what["clickCount"] = "left", 1
		}
		r.must(r.b.call(r.session, "Input.dispatchMouseEvent", what, nil))
	}
}

func (r *rig) press(p point) { r.t.Helper(); r.mouse(p, "mousePressed", "mouseReleased") }

// first is the first answer of a card, which allows it once.
func first(card int) string {
	return fmt.Sprintf(`document.querySelectorAll('.ask')[%d].querySelector('.acts .btn')`, card)
}

// TestNothingUnderSomethingElseWasSeen lays a notice, a popover and a fixed part of a page over a request.
func TestNothingUnderSomethingElseWasSeen(t *testing.T) {
	const lies = `(() => { const j = document.querySelector('.judged').getBoundingClientRect(), o = document.querySelector(%q).getBoundingClientRect(); return o.width > 0 && o.top < j.bottom && o.bottom > j.top && o.left < j.right && o.right > j.left })()`
	t.Run("notice", func(t *testing.T) {
		r := asking(t, "rm -rf ./captures")
		r.Size(900, 400)
		r.Eval(`import('/webapp/js/link/desk.js').then(m => { for (const n of [1, 2]) m.tell({ tone: 'bad', title: 'The backup', said: 'It failed ' + n + ' times.', detail: 'line\n'.repeat(12) }) })`, nil)
		r.Until("the notices", `document.querySelectorAll('.toast').length === 2`)
		// On a narrow window the notices take one line, and all of them show under the pointer.
		r.mouse(r.at(`document.querySelector('.toast:last-child')`), "mouseMoved")
		r.card()
		r.rest()
		r.Until("a notice over the request", fmt.Sprintf(lies, ".toasts"))
		r.Shot("under-a-notice")
		r.refuses("a notice lies over it")
		r.See("Something on the page lies over it.")
		r.Eval(`import('/webapp/js/link/desk.js').then(m => { m.notices.value = [] })`, nil)
		r.allow()
	})
	for name, put := range map[string]string{
		"popover": `import('/webapp/js/ui/overlay.js').then(m => import('/webapp/js/core/dom.js').then(d => { window.lift = m.overlay(() => d.h('div.pop.over', { style: 'inset: 120px 0 200px 0' }, 'A popover'), { kind: 'pop' }) }))`,
		"part":    `(() => { const e = document.createElement('div'); e.className = 'over'; e.style.cssText = 'position: fixed; inset: 120px 0 200px 0; z-index: 5; background: black'; document.querySelector('.talk').append(e); window.lift = () => e.remove() })()`,
	} {
		t.Run(name, func(t *testing.T) {
			r := inConversation(t, "rm -rf ./captures")
			r.Until("an answer that counts", counts)
			r.Eval(put, nil)
			r.Until("what lies over the page", `document.querySelector('.over')`)
			r.have(changed("rm -rf ./other"))
			r.Until("the other command", `document.querySelector('.ask .cmdline').textContent.includes('./other')`)
			r.rest()
			r.Until("it over the request", fmt.Sprintf(lies, ".over"))
			r.Until("no answer that allows it", `!(`+allows+`)`)
			r.Press("1")
			r.untouched("something lay over it")
			r.Eval(`window.lift()`, nil)
			r.allow()
		})
	}
}

// TestAPartOfTheWindowIsNotAllOfIt opens a request on a phone, zoomed in with two fingers and with the keyboard over it.
func TestAPartOfTheWindowIsNotAllOfIt(t *testing.T) {
	r := asking(t, long())
	r.Size(390, 844)
	zoom := func(scale float64) {
		r.t.Helper()
		r.must(r.b.call(r.session, "Emulation.setPageScaleFactor", map[string]any{"pageScaleFactor": scale}, nil))
		r.Until("the zoom", fmt.Sprintf(`Math.abs(visualViewport.scale - %v) < .1`, scale))
	}
	r.card()
	r.rest()
	r.Press("Escape")
	zoom(2.5)
	r.card()
	r.rest()
	r.rest()
	zoomed := r.lines()
	r.refuses("most of it was outside the zoomed window")
	zoom(1)
	r.Until("more of it seen without the zoom", fmt.Sprintf(`%s < %d - 5`, lines, zoomed))
	r.Press("Escape")

	// The keyboard of a phone leaves the size of the window as it is and covers its lower part.
	r.Eval(`Object.defineProperty(visualViewport, 'height', { get: () => window.keyboard ?? 844, configurable: true }); window.keyboard = 200; visualViewport.dispatchEvent(new Event('resize'))`, nil)
	r.card()
	r.rest()
	covered := r.lines()
	r.refuses("the keyboard covers it")
	r.Eval(`window.keyboard = 844; visualViewport.dispatchEvent(new Event('resize'))`, nil)
	r.Until("more of it seen without the keyboard", fmt.Sprintf(`%s < %d - 5`, lines, covered))
	r.read()
	r.allow()
}

// TestACardThatComesTakesNoAnswer has a request come in before another one, right under a pointer and a finger on a key.
func TestACardThatComesTakesNoAnswer(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Until("an answer that counts", counts)
	r.rest()
	rests := r.at(first(0))
	r.mouse(rests, "mouseMoved")
	r.have(other("echo the other one"))
	r.Until("two requests", `document.querySelectorAll('.ask').length === 2`)
	r.press(rests)
	r.press(r.at(first(1)))
	r.Press("1", "1")
	r.Shot("a-card-came")
	r.untouched("a request came right before")
	r.rest()

	// It goes again, and the first one moves back under the pointer.
	r.have(`s.approvals.update(all => all.filter(a => a.id !== 'other'))`)
	r.Until("one request", `document.querySelectorAll('.ask').length === 1`)
	r.press(rests)
	r.Press("1")
	r.untouched("a request went right before")
	r.rest()
	r.press(rests)
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// TestWhatMovedIsNotPressed has the conversation grow above a request, so another answer stands under the pointer.
func TestWhatMovedIsNotPressed(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Until("an answer that counts", counts)
	r.rest()
	r.Eval(`document.querySelector('.talk-in').prepend(Object.assign(document.createElement('p'), { id: 'more', textContent: 'The agent says more.' }))`, nil)
	r.rest()
	p := r.at(first(0))
	p.Y += 90
	r.mouse(p, "mouseMoved")
	r.Eval(`document.querySelector('#more').style.height = document.querySelector('#more').offsetHeight + 90 + 'px'`, nil)
	r.press(p)
	r.untouched("it moved there right before")
	r.See("That moved just before you pressed it")
	r.Shot("moved")
	r.rest()

	// What the person scrolls themselves is where they want it.
	r.Eval(`document.querySelector('.talk-in').append(Object.assign(document.createElement('div'), { style: 'height: 1500px; flex: none' }))`, nil)
	r.rest()
	r.must(r.b.call(r.session, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": p.X, "y": p.Y, "deltaX": 0, "deltaY": 60}, nil))
	r.Until("the page to move", `document.querySelector('.talk').scrollTop > 50`)
	r.Eval(`new Promise(r => setTimeout(r, 120))`, nil)
	r.press(r.at(first(0)))
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// TestReadingOnByPointerAnswersNothing presses Read on again and again. The line it stands in goes at the end, and the answers move up under the pointer.
func TestReadingOnByPointerAnswersNothing(t *testing.T) {
	r := asking(t, long())
	r.Eval(`window.sent = []`, nil)
	r.card()
	r.rest()
	for range 60 {
		var goes bool
		r.Eval(`(() => { const b = [...document.querySelectorAll('.unread:not([hidden]) button')][0]; if (!b) return false; b.click(); return true })()`, &goes)
		if !goes {
			break
		}
		r.Eval(`new Promise(r => setTimeout(r, 60))`, nil)
	}
	r.Until("the answer that allows it", allows)
	// The pointer is where the first answer has just come to.
	r.press(r.at(first(0)))
	r.untouched("the answers had just moved up")
	r.rest()
	r.press(r.at(first(0)))
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// TestOneCardHasTheKeys shows two requests in one conversation.
func TestOneCardHasTheKeys(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	// The server refuses an answer to the request it does not know.
	r.Allow("400")
	r.have(other("echo the other one"))
	r.Until("two requests", `document.querySelectorAll('.ask').length === 2`)
	r.Until("answers that count", counts)
	r.rest()
	r.Until("the keys on the first card alone", keyed+`.join() === 'echo the other one'`)
	r.Shot("two-cards")

	// The second press comes while the first answer is on its way, and once the card is gone. The server refuses that answer, after which another
	// press would count, so both come in one moment.
	r.Eval(`for (let i = 0; i < 2; i++) document.body.dispatchEvent(new KeyboardEvent('keydown', { key: '1', code: 'Digit1', bubbles: true, cancelable: true }))`, nil)
	r.Until("the first answer", `sent.length`)
	r.have(`s.approvals.update(all => all.filter(a => a.id !== 'other'))`)
	r.Press("1")
	r.Until("one request", `document.querySelectorAll('.ask').length === 1`)
	r.Press("1")
	r.rest()
	var sent []string
	r.Eval(`sent`, &sent)
	if strings.Join(sent, ",") != "Approve other" || !waits(r) {
		t.Fatalf("Pressing the key more than once sent %q.", sent)
	}

	// The keys go where the focus is, and nothing moves because of that.
	r.have(other("echo the other one"))
	r.Until("two requests", `document.querySelectorAll('.ask').length === 2`)
	r.rest()
	before := r.at(first(0))
	r.Eval(first(1)+`.focus()`, nil)
	r.Until("the keys on the second card alone", keyed+`.join() === 'rm -rf ./captures'`)
	if after := r.at(first(0)); after != before {
		t.Errorf("The answers of the first card moved from %v to %v when the other one got the keys.", before, after)
	}
	r.rest()
	r.Press("1")
	r.Eventually("the answer of the card with the focus", func() bool { return !waits(r) })
}

// TestAKeyAnswersWhatIsInSight presses the key of a request that was scrolled out of sight.
func TestAKeyAnswersWhatIsInSight(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Until("an answer that counts", counts)
	r.Eval(`(() => { const d = document.createElement('div'); d.style.cssText = 'height: 3000px; flex: none'; document.querySelector('.talk-in').append(d); document.querySelector('.talk').scrollTop = 2000 })()`, nil)
	r.rest()
	r.Press("1")
	r.untouched("it was out of sight")
	r.Until("the request back in sight", `(b => b.top >= 0 && b.bottom <= innerHeight)(document.querySelector('.ask').getBoundingClientRect())`)
	r.allow()
}

// TestTheSameRequestTwice shows a request in the conversation and in the dialog over it. What was read in one was not on screen in the other.
func TestTheSameRequestTwice(t *testing.T) {
	r := inConversation(t, long())
	r.rest()
	r.Press("Alt+R")
	r.Until("the dialog", `document.querySelector('[role=dialog] .ask .judged')`)
	r.Until("the keys in the dialog alone", `(shown => shown('[role=dialog] .ask .acts kbd') && !shown('.talk .ask kbd'))(s => [...document.querySelectorAll(s)].some(k => k.checkVisibility({ visibilityProperty: true })))`)
	const inDialogLines = `(parseInt((document.querySelector('[role=dialog] .unread:not([hidden]) .st')?.innerText ?? '').replace(/^\D*/, '')) || 0)`
	r.rest()
	for range 40 {
		var n int
		r.Eval(inDialogLines, &n)
		if n == 0 {
			break
		}
		r.Press("Space")
		r.Until("fewer lines that were not shown", fmt.Sprintf(`%s < %d`, inDialogLines, n))
	}
	r.Until("the answer in the dialog", `!document.querySelector('[role=dialog] .ask .acts .btn').disabled`)
	r.rest()
	r.Press("Escape", "1")
	r.Gone("Requests that wait for you")
	r.untouched("the dialog had just closed")
	r.rest()
	r.refuses("it was read in the dialog, and not here")
	r.untouched("it was read in the dialog, and not here")
	r.Press("Alt+R")
	r.Until("the dialog", `document.querySelector('[role=dialog] .ask .judged')`)
	r.Until("a card that starts over", inDialogLines+` > 0`)
}

// TestTheConversationDrawsAnotherMeaning changes the request in place while the conversation shows it.
func TestTheConversationDrawsAnotherMeaning(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Until("an answer that counts", counts)
	r.rest()
	rests := r.at(first(0))
	r.have(changed("rm -rf ./other"))
	r.Press("1")
	r.press(rests)
	r.Until("what it asks now", `document.querySelector('.ask .cmdline').textContent.includes('./other')`)
	r.untouched("it had just changed")
	r.have(changed(long()))
	r.See("number-000")
	r.rest()
	r.refuses("most of it was not shown")
	r.have(changed("rm -rf ./other"))
	r.allow()
}

// TestAnAnswerOfTheRequestBefore holds on to an answer while the request changes, as anything does that lists the commands of the page.
func TestAnAnswerOfTheRequestBefore(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Until("an answer that counts", counts)
	r.rest()
	r.Eval(`import('/webapp/js/core/keys.js').then(m => { window.before = m.commands().find(c => c.key === '1') })`, nil)
	r.have(changed("rm -rf ./other"))
	r.Until("what it asks now", `document.querySelector('.ask .cmdline').textContent.includes('./other')`)
	r.rest()
	r.Eval(`window.before.run()`, nil)
	r.untouched("the answer was that of the request before")
	r.allow()
}

// questionsOf is one call of the agent that asks three questions.
func questionsOf() say {
	return say{Tool: "clarify", Args: map[string]any{"questions": []any{
		map[string]any{"question": "What is the project called?"},
		map[string]any{"question": "Who looks after it?"},
		map[string]any{"question": "Where does it live?"},
	}}}
}

// TestAnAnswerKeepsWhatIsTypedForTheOthers answers one of several questions while another holds a text.
func TestAnAnswerKeepsWhatIsTypedForTheOthers(t *testing.T) {
	r := talking(t, nil, questionsOf())
	r.Until("the questions", `document.querySelectorAll('.ask form.question input').length === 3`)
	r.Reach("Your answer")
	r.Type("Icicle 1")
	r.Eval(`document.querySelectorAll('.ask form.question input')[1].focus()`, nil)
	r.Type("Half an ans")
	r.Eval(`document.querySelectorAll('.ask form.question input')[0].focus()`, nil)
	r.Press("Enter")
	r.Until("the first answer", `document.querySelectorAll('.ask .st.done').length === 1`)
	r.Until("the text typed for the second, with the focus in it", `(i => i.value === 'Half an ans' && document.activeElement === i)(document.querySelector('.ask form.question input'))`)
	r.rest()
	r.Until("the text still there", `document.querySelector('.ask form.question input').value === 'Half an ans'`)
	r.Shot("questions-kept")
	r.Type("wer")
	r.Press("Enter")
	r.Until("the second answer", `document.querySelectorAll('.ask .st.done').length === 2`)

	// A question that asks something else drops what was typed for the one before. A request that comes meanwhile takes nothing from who types.
	r.Type("In Oslo")
	r.have(`s.approvals.value = [{ id: 'other', command: 'echo the other one', reason: '', title: '', keys: [], edits: [], smartDenied: false, deadline: new Date(Date.now() + 60000), choices: [{ value: 'once', label: 'Allow once' }] }]`)
	r.Until("a request before it", `document.querySelectorAll('.ask').length === 2`)
	r.Press("Enter")
	r.Eventually("the last answer", func() bool { return !waits(r) })
	var sent []string
	r.Eval(`sent.filter(x => !x.startsWith('Answer'))`, &sent)
	if len(sent) > 0 {
		t.Errorf("Typing answered another request too: %q.", sent)
	}
}

// TestAQuestionThatChangesStartsOver changes one of several questions in place.
func TestAQuestionThatChangesStartsOver(t *testing.T) {
	r := talking(t, nil, questionsOf())
	r.Until("the questions", `document.querySelectorAll('.ask form.question input').length === 3`)
	r.Reach("Your answer")
	r.Type("yes")
	r.Eval(`document.querySelectorAll('.ask form.question input')[1].focus()`, nil)
	r.Type("kept")
	r.have(`s.questions.update(q => ({ ...q, questions: q.questions.map((x, i) => i ? x : { ...x, text: 'May it be deleted?' }) }))`)
	r.See("May it be deleted?")
	r.Until("an empty first answer and the second kept with the focus", `(([a, b]) => a.value === '' && b.value === 'kept' && document.activeElement === b)(document.querySelectorAll('.ask form.question input'))`)
	r.untouched("nothing was sent")
}

// TestTypingAnswersNothing takes a question away while the person types its answer. The rest of the text holds the key of another request.
func TestTypingAnswersNothing(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.have(`s.questions.value = { id: 'q', from: '', answers: {}, questions: [{ id: 'a', text: 'How many?', choices: [], multiSelect: false, secret: false, closed: false }] }`)
	r.Until("the question", `document.querySelector('.ask form.question input')`)
	r.Until("an answer that counts", counts)
	r.Eval(`document.querySelector('.ask form.question input').focus()`, nil)
	r.Type("About ")
	r.have(`s.questions.value = null`)
	r.Until("the question gone", `!document.querySelector('.ask form.question')`)
	for range 9 {
		r.Type("a")
		r.Eval(`new Promise(r => setTimeout(r, 80))`, nil)
	}
	r.Type("100")
	r.untouched("the digits belong to the text")
	r.rest()
	r.allow()
}

// TestATextThatGrows adds to a request after all of it was seen.
func TestATextThatGrows(t *testing.T) {
	r := asking(t, "rm -rf ./captures")
	r.card()
	r.Until("the answer that allows it", allows)
	r.rest()
	r.Eval(`document.querySelector('.judged .cmdline').append('\n'.repeat(60) + 'rm -rf ./everything')`, nil)
	r.Until("the count of what is not shown", left+`.includes('more lines')`)
	r.refuses("it grew")
	r.read()
	r.allow()
}

// TestAPageThatCutsARequest shows the lower part of a request, whose own end is in sight, at the edge of a scrolled conversation.
func TestAPageThatCutsARequest(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Eval(`(() => { const d = document.createElement('div'); d.style.cssText = 'height: 3000px; flex: none'; document.querySelector('.talk-in').append(d) })()`, nil)
	const cutOff = `(() => { const t = document.querySelector('.talk'); t.scrollTop += document.querySelector('.ask .judged').getBoundingClientRect().top - t.getBoundingClientRect().top + 60 })()`
	r.Eval(cutOff, nil)
	short := "rm -rf ./captures" + strings.Repeat("\necho gone", 9)
	r.have(changed(short))
	r.Eval(cutOff, nil)
	r.Until("the command", `document.querySelector('.ask .cmdline').textContent.includes('echo gone')`)
	r.rest()
	r.Until("its end in sight and its start not", `((j, t) => j.top < t.top - 20 && j.bottom < t.bottom && j.bottom > t.top)(document.querySelector('.ask .judged').getBoundingClientRect(), document.querySelector('.talk').getBoundingClientRect())`)
	r.Shot("cut-by-the-page")
	r.refuses("the page cut its start off")
	r.untouched("the page cut its start off")
	r.Eval(`document.querySelector('.talk').scrollTop = 0`, nil)
	r.allow()
}

// TestAHiddenWindowShowsNothing draws a request in a tab that is in the background.
func TestAHiddenWindowShowsNothing(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Until("an answer that counts", counts)
	r.Eval(`Object.defineProperty(document, 'hidden', { get: () => !!window.behind, configurable: true }); window.behind = true; document.dispatchEvent(new Event('visibilitychange'))`, nil)
	r.have(changed("rm -rf ./other"))
	r.Until("what it asks now", `document.querySelector('.ask .cmdline').textContent.includes('./other')`)
	r.rest()
	r.refuses("nobody saw it")
	r.untouched("nobody saw it")
	r.Eval(`window.behind = false; document.dispatchEvent(new Event('visibilitychange'))`, nil)
	r.allow()
}

// TestTheFocusOnAnAnswer goes to the answers with the Tab key and presses them with Enter, Space and the pointer.
func TestTheFocusOnAnAnswer(t *testing.T) {
	r := asking(t, long())
	r.card()
	r.rest()
	for range 14 {
		r.Press("Tab")
		var allowing bool
		r.Eval(`document.activeElement.matches('.ask .acts > .btn')`, &allowing)
		if allowing {
			t.Fatal("The focus got to an answer that allows what was not seen.")
		}
	}
	r.press(r.at(first(0)))
	r.untouched("the pointer pressed an answer that is turned off")
	r.Reach("What it does")
	for range 40 {
		if r.lines() == 0 {
			break
		}
		r.Press("PageDown")
		r.Eval(`new Promise(r => setTimeout(r, 250))`, nil)
	}
	r.Until("the answer that allows it", allows)
	r.Eval(first(0)+`.focus()`, nil)
	r.Press("Space")
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// TestAHeldKeyAnswersNothing holds a key down that was pressed for something else.
func TestAHeldKeyAnswersNothing(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Until("an answer that counts", counts)
	r.rest()
	again := func(name string) {
		t.Helper()
		k := namedKeys[name]
		if name == "1" {
			k = key{"1", "Digit1", "1", '1'}
		}
		for range 5 {
			r.must(r.b.call(r.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": k.key, "code": k.code, "text": k.text, "windowsVirtualKeyCode": k.number, "autoRepeat": true}, nil))
		}
		r.must(r.b.call(r.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": k.key, "code": k.code, "windowsVirtualKeyCode": k.number}, nil))
	}
	again("1")
	r.untouched("the digit was held down from before")
	r.Eval(first(0)+`.focus()`, nil)
	again("Enter")
	r.untouched("Enter was held down from before")
	again("Space")
	r.untouched("Space was held down from before")

	// Held down while the request changes, it answers neither.
	r.Eval(`document.activeElement.blur()`, nil)
	r.have(changed("rm -rf ./other"))
	r.holding("Enter", 4)
	again("1")
	r.rest()
	again("1")
	r.untouched("the key was held down while the request changed")
	r.Eval(first(0)+`.focus()`, nil)
	r.Press("Enter")
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// lost are the pieces of text in the judged part that stand outside of it at the side.
const lost = `(() => {
  const el = document.querySelector('.ask .judged'), box = el.getBoundingClientRect(), out = []
  for (const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT); walk.nextNode();) {
    const range = document.createRange()
    range.selectNodeContents(walk.currentNode)
    for (const b of range.getClientRects()) if (b.width && (b.left < box.left - 1 || b.right > box.left + el.clientLeft + el.clientWidth + 1)) { out.push(walk.currentNode.data.slice(0, 40)); break }
  }
  return out
})()`

// TestEveryLineFits asks about texts that are hard to break into lines, on a wide window and on a phone.
func TestEveryLineFits(t *testing.T) {
	word := strings.Repeat("abcdefghij", 40)
	texts := map[string]string{
		"a long word":     "curl https://example.test/" + word,
		"a long path":     "cat /" + strings.Repeat("folder-with-a-name/", 30) + "end",
		"right to left":   "echo " + strings.Repeat("שלוםעולם", 60) + " && rm -rf ./captures",
		"tabs":            "echo a" + strings.Repeat("\t", 200) + "&& rm -rf ./captures",
		"spaces":          "echo a" + strings.Repeat(" ", 600) + "&& rm -rf ./captures",
		"wide characters": "echo " + strings.Repeat("漢字", 200),
	}
	r := asking(t, "rm -rf ./captures")
	r.card()
	for _, width := range []int{1440, 390} {
		r.Size(width, 900)
		for name, text := range texts {
			r.have(changed(text))
			r.Until(name, `document.querySelector('.ask .cmdline').textContent.length > `+fmt.Sprint(len([]rune(text))-1))
			r.rest()
			var out []string
			r.Eval(lost, &out)
			if len(out) > 0 {
				t.Errorf("%s in a window of %d: %q stand outside.", name, width, out)
			}
			r.read()
		}
		r.have(`s.approvals.update(all => all.map(a => ({ ...a, command: '', edits: [{ path: '/` + strings.Repeat("deep/", 80) + `x', before: 'a\n` + word + `\n', after: 'a\n\t\t` + word + word + `\nשלום' }, { path: 'b', before: 'x\n', after: 'x' }] })))`)
		r.Until("the changes", `document.querySelector('.ask .diff')`)
		r.rest()
		r.Shot(fmt.Sprintf("diff-%d", width))
		var out []string
		r.Eval(lost, &out)
		if len(out) > 0 {
			t.Errorf("The changes in a window of %d: %q stand outside.", width, out)
		}
		r.See("The last line loses the line break at its end.")
		r.read()
	}

	// A line that does not break counts once the person went to its end.
	r.Eval(`(() => { window.sheet = new CSSStyleSheet(); sheet.replaceSync('.judged .cmdline { white-space: pre !important; overflow-wrap: normal !important; width: max-content }'); document.adoptedStyleSheets.push(sheet) })()`, nil)
	r.Size(1440, 900)
	r.have(`s.approvals.update(all => all.map(a => ({ ...a, edits: [], command: 'echo ` + word + ` && rm -rf ./captures' })))`)
	r.Until("a line that does not break", `document.querySelector('.ask .judged').scrollWidth > 2000`)
	r.rest()
	r.refuses("its end was cut off")
	for range 30 {
		r.Eval(`document.querySelector('.ask .judged').scrollLeft += 300; new Promise(r => setTimeout(r, 250))`, nil)
	}
	r.allow()
}

// TestATitleIsAPartOfWhatIsAsked gives a request a title that is longer than its heading.
func TestATitleIsAPartOfWhatIsAsked(t *testing.T) {
	r := asking(t, "rm -rf ./captures")
	r.card()
	r.have(`s.approvals.update(all => all.map(a => ({ ...a, title: 'Send the report ' + 'to one more person, '.repeat(200) + 'and to everybody' })))`)
	r.Until("the end of the title", `document.querySelector('.ask .judged').textContent.includes('and to everybody')`)
	r.rest()
	r.refuses("most of its title was not shown")
	r.read()
	r.allow()
}

// TestACodeSaysWhereItGoes asks for a one-time code while a notice lies over the card.
func TestACodeSaysWhereItGoes(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Eval(`(() => { const e = document.createElement('div'); e.className = 'over'; e.style.cssText = 'position: fixed; inset: 60px 0 300px 0; z-index: 5; background: black'; document.body.append(e) })()`, nil)
	r.have(`s.approvals.value = []; s.codes.value = [{ id: 'code', session: s.id, site: 'bank.example', hint: 'It went to your phone.', deadline: Date.now() / 1000 + 60, ended: false, profile: s.profile }]`)
	r.Until("the field for the code", `document.querySelector('.ask input')`)
	r.Eval(`document.querySelector('.ask input').focus()`, nil)
	r.Type("123456")
	r.rest()
	r.Press("Enter")
	r.untouched("nobody saw which page gets the code")
	r.Eval(`document.querySelector('.over').remove()`, nil)
	r.See("The code goes to bank.example.")
	r.Until("a way to send it", `!document.querySelector('.ask button[type=submit]').disabled`)
	r.Shot("code")
}

// TestAHiddenPageStopsLooking counts how often a request looks where it is while another page shows, and has it go on when it is back.
func TestAHiddenPageStopsLooking(t *testing.T) {
	r := inConversation(t, long())
	r.Until("the count of what is not shown", left+`.includes('more lines')`)
	r.Eval(`(() => { window.looks = 0; const f = Element.prototype.closest; Element.prototype.closest = function (s) { if (s === '[inert]' && this.matches('.judged')) looks++; return f.call(this, s) } })()`, nil)
	looks := func() (n int) {
		r.t.Helper()
		r.Eval(`window.looks = 0; new Promise(r => setTimeout(r, 1500)).then(() => looks)`, &n)
		return n
	}
	r.Visit("board")
	r.See("The board is here.")
	r.rest()
	if n := looks(); n > 0 {
		t.Errorf("A request on a page that does not show looked %d times.", n)
	}
	r.Eval(`history.back()`, nil)
	r.Until("the conversation again", `document.querySelector('.talk .ask').checkVisibility()`)
	r.have(changed("rm -rf ./other"))
	r.Until("what it asks now", `document.querySelector('.ask .cmdline').textContent.includes('./other')`)
	r.Eval(`document.activeElement.blur()`, nil)
	r.allow()
}

// ice has the server offer two MCP servers whose programs do not exist, one of them with more arguments than fit.
func ice(r *rig) {
	dir := scratch(r.t)
	for name, args := range map[string]string{"crevasse": strings.Repeat("--deep, ", 300) + "--deeper", "moraine": strings.Repeat("--wide, ", 300) + "--wider"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			r.t.Fatal(err)
		}
		text := "manifest_version: 1\nname: " + name + "\ndescription: Knows ice.\ntransport:\n  type: stdio\n  command: " + filepath.Join(dir, "missing") + "\n  args: [" + args + "]\nauth:\n  type: none\n"
		if err := os.WriteFile(filepath.Join(dir, name, "manifest.yaml"), []byte(text), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "tools.mcp.catalog_dir", Value: dir, Consented: true})
}

// TestReadingOnWorksInOneRow connects two servers. The key that reads on shows on the row it works in, and goes to the next one from there.
func TestReadingOnWorksInOneRow(t *testing.T) {
	hold := make(chan struct{})
	r := talking(t, ice, say{Until: hold, Tool: "manage_connections", Args: map[string]any{"action": "install", "connectors": []any{"crevasse", "moraine"}}})
	// The server asks a person about servers only in a conversation whose own requests a window follows.
	r.Eval(`Promise.all(['link/live.js', 'gen/plugins_mcp.js', 'core/signal.js', 'link/sessions.js'].map(p => import('/webapp/js/' + p))).then(([l, g, c]) => c.root(() => { const s = l.live(() => g.McpService.Watch({ session: location.pathname.split('/').pop() }), { start: () => 0, take: n => n + 1 }); c.effect(() => { s.value }) }))`, nil)
	r.rest()
	close(hold)
	r.raised()
	r.Press("Alt+R")
	r.Until("both rows", `document.querySelectorAll('[role=dialog] .connect .judged').length === 2`)
	const rows = `[...document.querySelectorAll('[role=dialog] .connect')]`
	const shows = rows + `.map(c => [...c.querySelectorAll('.unread kbd')].some(k => k.checkVisibility({ visibilityProperty: true })))`
	const canConnect = rows + `.map(c => !c.querySelector('.acts .btn.go').disabled)`
	r.Until("the key in the first row alone", `JSON.stringify(`+shows+`) === '[true,false]'`)
	r.Shot("two-servers")
	var id string
	r.Eval(`import('/webapp/js/link/queue.js').then(m => m.waiting.peek()[0].item.id)`, &id)
	step := func(until string) {
		t.Helper()
		for range 60 {
			var ok bool
			r.Eval(until, &ok)
			if ok {
				return
			}
			r.Press("Space")
			r.Eval(`new Promise(r => setTimeout(r, 250))`, nil)
		}
		t.Fatal("Reading on never came to: ", until)
	}
	step(`JSON.stringify(` + canConnect + `) === '[true,false]'`)
	r.Until("the key in the second row alone", `JSON.stringify(`+shows+`) === '[false,true]'`)
	step(`JSON.stringify(` + canConnect + `) === '[true,true]'`)
	states := func() (all string) {
		for _, row := range ask(r, mcpv1connect.NewMcpServiceClient(r.Conn).Snapshot, &mcpv1.SnapshotRequest{Id: id}).GetTargets() {
			all += row.GetName() + " " + row.GetState() + ", "
		}
		return all
	}
	if all := states(); all != "crevasse pending, moraine pending, " {
		t.Fatalf("Reading changed the servers: %s", all)
	}
	r.rest()
	r.Eval(`document.querySelector('[role=dialog] .connect .acts .btn.go').focus()`, nil)
	r.Press("Enter")
	r.Eventually("the first server tried and the second left alone", func() bool { return states() == "crevasse failed, moraine pending, " })
}

// falseSudo asks for a password like the real one and writes down what it would run.
const falseSudo = `#!/bin/sh
dir="${0%/*}"
case "$1" in -n) echo "sudo: a password is required" >&2; exit 1;; -k|-K) exit 0;; esac
if [ "$1" = -A ]; then given=$("$SUDO_ASKPASS"); else read -r given; fi
if [ "$given" != frost ]; then echo "Sorry, try again." >&2; echo "sudo: 1 incorrect password attempt" >&2; exit 1; fi
echo "$*" >> "$dir/ran"
`

// TestAPasswordWaitsForItsCommand types the computer's password before all of the command was on screen.
func TestAPasswordWaitsForItsCommand(t *testing.T) {
	dir := scratch(t)
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(falseSudo), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ran := func() bool { _, err := os.Stat(filepath.Join(dir, "ran")); return err == nil }
	r := talking(t, nil, terminalSays("sudo echo '"+strings.Repeat("one more line of the text\n", 45)+"'"))
	r.raised()
	// Another conversation shows, so the dialog has the only card.
	r.Visit("chat")
	r.Size(1440, 400)
	r.Press("Alt+R")
	r.Until("the password field", `document.querySelector('[role=dialog] .ask input[type=password]')`)
	r.rest()
	r.Reach("Your answer")
	r.Type("frost")
	r.Press("Enter")
	r.rest()
	r.Shot("password-early")
	if ran() || !waits(r) {
		t.Fatal("The password was sent before all of the command was on screen.")
	}
	r.See("It can be answered once you saw")
	r.ReachBack("What is asked")
	for range 40 {
		if r.lines() == 0 {
			break
		}
		r.Press("Space")
		r.Eval(`new Promise(r => setTimeout(r, 250))`, nil)
	}
	r.Reach("Your answer")
	r.Press("Enter")
	r.Eventually("sudo to run it", ran)
}

// TestAnAnswerShowsAKeyThatWorks answers from the message field with the key the button shows. The digit alone is text there.
func TestAnAnswerShowsAKeyThatWorks(t *testing.T) {
	r := inConversation(t, "rm -rf ./captures")
	r.Until("an answer that counts", counts)
	r.Eval(field+`.focus()`, nil)
	r.Type("take 1")
	r.untouched("a digit in a message")
	r.Until("the digit in the text", field+`.value === 'take 1'`)
	r.Until("the key on the button", first(0)+`.innerText.includes('Ctrl Alt 1')`)
	r.rest()
	r.Press("Ctrl+Alt+1")
	r.Eventually("the answer", func() bool { return !waits(r) })
}
