package web

import (
	"net/url"
	"testing"
)

// holding presses a key and keeps it down for a while, as the system tells it: one press and then the same again and again.
func (p *tab) holding(name string, times int) {
	p.t.Helper()
	k, ok := namedKeys[name]
	if !ok {
		k = key{key: name, code: "Key" + string(name[0]-'a'+'A'), text: name, number: int(name[0] - 'a' + 'A')}
	}
	for i := range times {
		p.must(p.b.call(p.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": k.key, "code": k.code, "text": k.text, "windowsVirtualKeyCode": k.number, "autoRepeat": i > 0}, nil))
		p.Eval(`new Promise(r => setTimeout(r, 30))`, nil)
	}
	p.must(p.b.call(p.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": k.key, "code": k.code, "windowsVirtualKeyCode": k.number}, nil))
}

// still gives the page a moment, to show that something does not happen.
func (p *tab) still() {
	p.t.Helper()
	p.Eval(`new Promise(r => setTimeout(r, 500))`, nil)
}

// TestKeysOfAHiddenPageRest presses the key of a page that was left. Both pages are of one place.
func TestKeysOfAHiddenPageRest(t *testing.T) {
	r := open(t, options{Path: "profiles"})
	r.Until("the profiles", `shown('.dh h2')`)
	r.Press("Escape")
	r.Visit("setup")
	r.See("The agent cannot reply yet")
	r.Press("n")
	r.still()
	if r.Has("[role=dialog]") {
		t.Fatal("The key of a page that does not show opened its dialog.")
	}
	r.Press("?")
	r.Until("the keys", inDialog)
	if r.Shows("New profile") {
		t.Error("The list of keys has the key of a page that does not show.")
	}
	r.Press("Escape")

	// Its keys are back with it.
	r.Press("Escape")
	r.Until("the profiles again", `location.pathname.startsWith('/webapp/profiles')`)
	r.Press("n")
	r.Until("its dialog", inDialog+`?.innerText.includes('New profile')`)

	// The dialog goes with its page, however the person leaves it.
	r.Eval(`history.back()`, nil)
	r.Until("another page", `!location.pathname.startsWith('/webapp/profiles')`)
	r.Until("no dialog of the page before", `!`+inDialog+` && !document.querySelector('.app').inert`)
}

// TestKeysThatWorkEverywhere presses the keys of the window and of a place from the page of another one.
func TestKeysThatWorkEverywhere(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	// The place it goes through has a page that reads something the server does not have.
	r.Allow("404")
	r.See("The board is here.")
	r.Press("Escape", "Alt+J")
	r.See("Heard from everywhere.")
	r.Press("Alt+T")
	r.Until("the light theme", `document.documentElement.dataset.theme === 'light'`)
	r.Press("Ctrl+K")
	r.Until("the palette", `document.querySelector('.pal')`)
	r.Press("Escape")
	r.Press("g", "a")
	r.Until("the place", `location.pathname === '/webapp/runs'`)
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+field)
}

// TestAHeldKeyRunsOnce holds a key down while it changes the page. The page that comes has the same key, and nobody pressed it there.
func TestAHeldKeyRunsOnce(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "first"})
	r.See("First is here.")
	r.Press("Escape")
	r.holding("x", 8)
	r.See("Second counted")
	r.still()
	r.See("Second counted 0.")
	r.Press("x")
	r.See("Second counted 1.")
	// A key that reads on goes on while it is held.
	r.holding("j", 5)
	r.See("Second counted 6.")

	// A dialog of a page that was left takes its keys along.
	r.Press("o")
	r.Until("the dialog", inDialog)
	r.Press("y")
	r.Until("the count from the dialog", `document.querySelector('.page[data-page=second]').innerText.includes('counted 7')`)
	r.Visit("board")
	r.See("The board is here.")
	r.Press("y", "x", "o", "j")
	r.still()
	r.Until("a count that stands", `document.querySelector('.page[data-page=second]').textContent.includes('counted 7.') && !`+inDialog)
	// Esc held down closes one thing and goes no further.
	r.Press("Ctrl+K")
	r.Until("the palette", `document.querySelector('.pal')`)
	r.holding("Escape", 6)
	r.still()
	r.Until("the page that was there", `location.pathname === '/webapp/board' && !document.querySelector('.pal')`)
}

// TestAHiddenPageDoesNothing leaves a page that asks the server again and again and gets a field with the focus later.
func TestAHiddenPageDoesNothing(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"chat"}}, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	r.Press("Escape")
	r.Eval(`(() => { const f = window.fetch; window.told = []; window.asked = 0; window.fetch = (p, o) => { if (String(p).endsWith('ConfigService/Get')) asked++; if (String(p).endsWith('/Activity')) told.push(JSON.parse(o.body).sessions ?? []); return f(p, o) } })()`, nil)
	r.Visit("chat/" + session)
	r.Until("the server told that the person sees the conversation", `told.at(-1)?.includes('`+session+`')`)
	r.Visit("second")
	r.See("polled")
	r.Until("a page that asks again and again", "asked > 3")
	r.Until("the server told that nobody sees it any more", `told.length > 1 && told.at(-1).length === 0`)
	r.Visit("chat")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	r.Until("the server told that nobody sees the other conversation", `told.at(-1).length === 0`)
	r.Type("I go on typ")
	var before, after int
	r.still()
	r.Eval("asked", &before)
	r.Until("the late field on the hidden page", `document.querySelector('.page[data-page=second] input[data-focus]')`)
	r.still()
	r.Eval("asked", &after)
	if after != before {
		t.Errorf("A page that does not show asked the server %d times.", after-before)
	}
	r.Type("ing")
	r.Until("the text where the person typed it", `document.activeElement === `+field+` && `+field+`.value === 'I go on typing'`)
}

// TestKeysBelongToWhereTheyWereDrawn draws a button on the page while a dialog lies over it, and closes the lower one of two dialogs first.
func TestKeysBelongToWhereTheyWereDrawn(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "second"})
	r.See("Second counted 0.")
	r.Press("Escape", "o")
	r.Until("the dialog", inDialog)
	r.Press("w")
	r.Until("the button behind it", `shownAll('button').some(b => b.innerText.startsWith('Behind'))`)
	r.Press("b")
	r.still()
	r.Until("a page that heard nothing", `shown('.help.pad').textContent === 'Second counted 0.'`)
	r.Press("y")
	r.Until("the key of the dialog", `shown('.help.pad').textContent === 'Second counted 1.'`)
	r.Press("Escape")
	r.Until("no dialog", `!`+inDialog)
	r.Press("b")
	r.See("Second counted 101.")

	r.Press("o")
	r.Until("the dialog", inDialog)
	r.Press("z")
	r.Until("another one over it", `document.querySelectorAll('[role=dialog]').length === 2`)
	r.Eval(`import('/webapp/js/ui/overlay.js').then(m => { m.overlays.peek()[0].close() })`, nil)
	r.Until("the upper one alone", `document.querySelectorAll('[role=dialog]').length === 1 && `+inDialog+`.innerText.includes('Another dialog')`)
	r.Press("v")
	r.Until("its key", `shown('.help.pad').textContent === 'Second counted 102.'`)
	r.Press("Escape")
	r.Until("no dialog", `!`+inDialog)
	r.Press("b")
	r.See("Second counted 202.")
}
