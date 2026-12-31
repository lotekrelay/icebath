package web

import "testing"

// TestAQuestionKnowsWhatItComesOf sends forms with Enter from their field and looks where the question of each goes.
func TestAQuestionKnowsWhatItComesOf(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "asking"})
	field := func(label string) {
		r.Reach(label)
		r.Until("the field", `document.activeElement.matches('input')`)
	}
	const waiting = `document.querySelector('.toasts.later .toast')`
	opens := func(title string) {
		r.Until("the question "+title, inDialog+`?.innerText.includes('`+title+`') && document.activeElement.innerText.startsWith('Cancel')`)
	}
	// Answers are held back until let() is called.
	r.Eval(`(() => {
		const real = window.fetch
		window.waits = []; window.hold = false
		window.let = () => { window.hold = false; for (const go of window.waits.splice(0)) go() }
		window.fetch = async (url, init) => { const answer = await real(url, init); if (window.hold && String(url).endsWith('ConfigService/Get')) await new Promise(go => window.waits.push(go)); return answer }
	})()`, nil)

	field("Asks at once")
	r.Type("abc")
	r.Press("Enter")
	opens("Send it?")
	r.Press("Escape")
	r.Until("the field again", `document.activeElement.matches('input') && !`+inDialog)

	// The server takes its time, and the person waits for it.
	field("Asks later")
	r.Eval(`window.hold = true`, nil)
	r.Press("Enter")
	r.Until("the call on its way", `window.waits.length === 1`)
	r.Eval(`new Promise(go => setTimeout(go, 2000))`, nil)
	r.Eval(`window.let()`, nil)
	opens("Check it as well?")
	r.Press("Escape")

	// The person goes on to type, so the question waits and takes no key.
	r.Visit("board")
	r.See("The board is here.")
	r.Visit("asking")
	r.Eval(`location.reload()`, nil)
	r.fresh = true
	r.Until("the page once more", `document.readyState === 'complete' && document.querySelector('.page:not([hidden]) form')`)
	r.Eval(`(() => {
		const real = window.fetch
		window.waits = []; window.hold = true
		window.let = () => { window.hold = false; for (const go of window.waits.splice(0)) go() }
		window.fetch = async (url, init) => { const answer = await real(url, init); if (window.hold && String(url).endsWith('ConfigService/Get')) await new Promise(go => window.waits.push(go)); return answer }
	})()`, nil)
	field("Asks later")
	r.Press("Enter")
	r.Type("d")
	r.Until("the call on its way", `window.waits.length === 1`)
	r.Eval(`window.let()`, nil)
	r.Until("the question that waits", waiting+`?.innerText.includes('Check it as well?')`)
	r.Type("ef")
	r.Until("everything typed in the field", `document.activeElement.value.endsWith('def') && !`+inDialog)
	r.Shot("question-waits")

	// Something that runs by itself never takes the keyboard, not even from a person who does nothing.
	r.Reach("Clean up in a moment")
	r.Press("Enter")
	r.Until("the question that waits", `[...document.querySelectorAll('.toasts.later .toast')].some(t => t.innerText.includes('Clean up now?'))`)
	r.still()
	if r.Has("[role=dialog]") {
		t.Error("A question nobody set off opened as a dialog.")
	}
	r.Reach("Answer")
	r.Press("Enter")
	r.Until("the question once it is answered", inDialog)
}
