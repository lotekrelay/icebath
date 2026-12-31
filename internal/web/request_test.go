package web

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
)

// long is a command of 46 lines, each just as wide as the card in a wide window. The server refuses to ask about one much longer than this: its
// guard cannot read it.
func long() string {
	var b strings.Builder
	b.WriteString("rm -rf ./captures")
	for i := range 45 {
		fmt.Fprintf(&b, "\necho 'The old captures of run number-%03d are gone, and new ones follow'", i)
	}
	return b.String()
}

// asking opens a browser while a conversation of the terminal waits for the approval of command.
func asking(t *testing.T, command string) *rig {
	t.Helper()
	m := newModel(t)
	m.On("clean up", say{Tool: "terminal", Args: map[string]any{"command": command}}, say{Text: "Done."})
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"chat"}}, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		begin(r, "Please clean up.")
	}})
	r.Press("Escape")
	r.raised()
	return r
}

// asks waits until something waits for the person. The agent takes a turn to get there, which has nothing to do with the page: on a computer with much to
// do it takes a while. So this follows the server and not the clock.
func (r *rig) asks() {
	r.t.Helper()
	start := time.Now()
	for !waits(r) {
		if time.Since(start) > 5*time.Minute {
			r.t.Fatal("The agent never asked for anything.")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if took := time.Since(start); took > patience {
		r.t.Logf("The agent took %s to ask.", took.Round(time.Second))
	}
}

// raised waits until something waits for the person, and then gives the page its usual time to say so.
func (r *rig) raised() {
	r.t.Helper()
	r.asks()
	r.See("1 waiting")
}

// card opens the dialog of the requests.
func (r *rig) card() {
	r.t.Helper()
	r.Press("Alt+R")
	r.Until("the request", `document.querySelector('[role=dialog] .ask .judged')`)
}

const (
	// allows is whether the first answer of the open request can be pressed.
	allows = `!document.querySelector('.ask .acts .btn').disabled`
	// left is what the card says about the lines that were not shown.
	left = `(document.querySelector('.ask .unread:not([hidden]) .st')?.innerText ?? '')`
	// lines is their number.
	lines = `(parseInt(` + left + `.replace(/^\D*/, '')) || 0)`
)

func (r *rig) lines() int {
	r.t.Helper()
	var n int
	r.Eval(lines, &n)
	return n
}

// rest gives the page longer than a line has to be on screen to count.
func (r *rig) rest() {
	r.t.Helper()
	r.Eval(`new Promise(r => setTimeout(r, 700))`, nil)
}

// refuses presses what allows the request, and fails the test when that did.
func (r *rig) refuses(why string) {
	r.t.Helper()
	r.Until(why, `!(`+allows+`)`)
	r.Press("1", "Ctrl+Alt+1")
	r.Until("the word that nothing was allowed", left+`.startsWith('Nothing was allowed.')`)
	if !waits(r) {
		r.t.Fatalf("The request was allowed: %s.", why)
	}
}

// read reads on with the key the card offers until nothing is left.
func (r *rig) read() {
	r.t.Helper()
	for range 40 {
		n := r.lines()
		if n == 0 {
			r.Until("the answer that allows it", allows)
			return
		}
		r.Press("Space")
		r.Until("fewer lines that were not shown", fmt.Sprintf(`%s < %d`, lines, n))
	}
	r.t.Fatal("Reading on never came to the end.")
}

// TestNothingIsAllowedUnseen approves a command that is longer than the card. The answers that allow it work once its end was on screen, and a
// jump to the end does not count for what was jumped over.
func TestNothingIsAllowedUnseen(t *testing.T) {
	r := asking(t, long())
	r.card()
	r.Until("the count of what is not shown", left+`.includes('more lines. It can be allowed once you saw them.')`)
	r.refuses("most of it was not shown")
	r.Shot("request-long")
	r.rest()
	before := r.lines()

	r.Reach("What it does")
	r.Press("End")
	r.Until("the end on screen", `(e => e.scrollTop > 100 && e.scrollTop + e.clientHeight >= e.scrollHeight - 1)(document.querySelector('.judged'))`)
	r.rest()
	if after := r.lines(); after != before {
		t.Errorf("After a jump to the end %d lines were not shown, and %d before.", after, before)
	}
	r.refuses("it was jumped over")

	// Reading on leads back up to the first line that was not shown.
	r.read()
	r.Shot("request-read")
	r.Press("1")
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// TestShortRequestIsAllowedAtOnce approves a command that fits.
func TestShortRequestIsAllowedAtOnce(t *testing.T) {
	r := asking(t, "rm -rf ./captures")
	r.card()
	r.Until("the answer that allows it", allows)
	if n := r.lines(); n != 0 {
		t.Errorf("%d lines of a short command were not shown.", n)
	}
	r.Press("Ctrl+Alt+1")
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// TestUnmeasuredRequestAllowsNothing opens a card that is not laid out.
func TestUnmeasuredRequestAllowsNothing(t *testing.T) {
	r := asking(t, "rm -rf ./captures")
	r.Eval(`(() => { window.sheet = new CSSStyleSheet(); sheet.replaceSync('.judged { display: none }'); document.adoptedStyleSheets.push(sheet) })()`, nil)
	r.card()
	r.rest()
	r.Until("no answer that allows it", `!(`+allows+`)`)
	r.Press("1", "Ctrl+Alt+1")
	r.rest()
	if !waits(r) {
		t.Fatal("A card nobody could see was allowed.")
	}
	r.Eval(`sheet.replaceSync('')`, nil)
	r.Until("the answer that allows it", allows)
}

// TestAnotherMeaningStartsOver changes what a request asks after all of it was seen. What was seen does not count for what it asks now.
func TestAnotherMeaningStartsOver(t *testing.T) {
	r := asking(t, "rm -rf ./captures")
	r.card()
	r.Until("the answer that allows it", allows)
	r.Eval(`import('/webapp/js/link/sessions.js').then(m => { m.waitingSessions.peek()[0].approvals.update(all => all.map(a => ({ ...a, command: `+quoted(long())+` }))) })`, nil)
	r.See("number-000")
	// The card that takes the place of the other one takes no answer for a moment.
	r.rest()
	r.refuses("it asks something else now")
}

// TestAnotherWidthStartsOver makes the window narrower in the middle of a request, and wider after all of it was seen.
func TestAnotherWidthStartsOver(t *testing.T) {
	r := asking(t, long())
	r.card()
	r.Until("the count of what is not shown", left+`.includes('more lines')`)
	r.rest()
	first := r.lines()
	r.Press("Space")
	r.Until("fewer lines that were not shown", fmt.Sprintf(`%s < %d`, lines, first))
	r.rest()
	half := r.lines()
	r.Size(720, 900)
	r.Until("more that was not shown than before", fmt.Sprintf(`%s > %d`, lines, half))
	r.refuses("its lines break in other places")
	r.read()
	r.Size(1000, 900)
	r.rest()
	r.Until("the answer that allows it, since all of it was seen", allows)
}

// TestDoublePressAnswersOnce presses the key of an answer twice while two requests wait.
func TestDoublePressAnswersOnce(t *testing.T) {
	m := newModel(t)
	m.On("clean up", say{Tool: "terminal", Args: map[string]any{"command": "rm -rf ./captures"}}, say{Text: "Done."})
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"chat"}}, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		begin(r, "Please clean up.")
		begin(r, "Please clean up again.")
	}})
	r.Press("Escape")
	r.See("2 waiting")
	r.card()
	r.Until("the answer that allows it", allows)
	r.Press("1", "1")
	r.raised()
	r.rest()
	r.raised()
	if !waits(r) {
		t.Fatal("The second press answered the second request.")
	}
	r.Press("Ctrl+Alt+0")
	r.Eventually("the second answer", func() bool { return !waits(r) })
}

// TestHiddenCharacters shows what hides in a text, the way the server does it for a command.
func TestHiddenCharacters(t *testing.T) {
	r := open(t, options{Fixtures: true})
	all := []string{"plain\ttext\n", "a\u202eb", "a\u2066b", "a\u200bb", "\ufeffhi", "a\u00a0b", "a\u3000b", "a\u2028b", "a\u2800b", "a\u00adb", "a\rb", "\x1b[2K", "\u009d0;t\u009c", "a\x7fb", "a\u200db", "\u200d\U0001F4BB",
		"\U0001F469\u200d\U0001F4BB", "\U0001F469\u200d\u200d\U0001F4BB", "\U0001F3F3\uFE0F\u200D\U0001F308", "1\uFE0F\u20E3", "a\ufe0f", "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645", "cafe\u0301", "é ü ß 漢字",
		"\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "\U0001F3F4\U000E0067\U000E0062", "a\U000E0041\U000E0042b", "a\ue000b", "a\u0378b"}
	given, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	r.Eval(`import('/webapp/js/ui/reveal.js').then(m => `+string(given)+`.map(m.reveal))`, &got)
	for i, text := range all {
		if want := safetext.Reveal(text); got[i] != want {
			t.Errorf("%+q shows as %+q, and the server writes %+q.", text, got[i], want)
		}
	}
}

// TestAltDigitIsTheBrowsers presses Alt with a digit on Linux, where Firefox and Chromium go to another tab with it. The page leaves it alone, and the
// request waits until Control goes with it.
func TestAltDigitIsTheBrowsers(t *testing.T) {
	r := asking(t, "rm -rf ./captures")
	r.card()
	r.Until("the answer that allows it", `document.querySelector('.ask .acts .btn') && `+allows)
	for _, digit := range "0123456789" {
		var taken bool
		r.Eval(`!document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: '`+string(digit)+`', code: 'Digit`+string(digit)+`', altKey: true, bubbles: true, cancelable: true }))`, &taken)
		if taken {
			t.Errorf("Alt+%c was taken from the browser.", digit)
		}
	}
	r.Press("Alt+1", "Alt+0")
	time.Sleep(time.Second)
	if !waits(r) {
		t.Fatal("Alt with a digit answered the request.")
	}
	r.Press("Ctrl+Alt+1")
	r.Eventually("the answer", func() bool { return !waits(r) })
}

// TestKeysThatTypeText holds the commands to keys that type nothing. The physical keys that count with Alt are the letters KeyA to KeyZ, the
// digits Digit0 to Digit9 and Period, whatever character the keyboard gives with them. AltGr and, on a Mac, Option type characters into a
// field, and those stay text: a Mac has the commands on Control and Option there, and on Option alone while nobody types.
func TestKeysThatTypeText(t *testing.T) {
	r := asking(t, "rm -rf ./captures")
	r.Until("the focus in the message field", `document.activeElement === `+field)
	// AltGr with a letter and with a digit, as Windows tells it (with Control and Alt) and as Linux does.
	for _, key := range []string{`key: '®', code: 'KeyR'`, `key: '@', code: 'KeyC'`, `key: '[', code: 'Digit1'`} {
		for _, held := range []string{`ctrlKey: true, altKey: true,`, `altKey: true,`, ``} {
			var taken bool
			r.Eval(`!`+field+`.dispatchEvent(new KeyboardEvent('keydown', { `+key+`, `+held+` modifierAltGraph: true, bubbles: true, cancelable: true }))`, &taken)
			if taken {
				t.Errorf("AltGr with %s (%s) was taken from the text.", key, held)
			}
		}
	}
	if r.Has("[role=dialog]") {
		t.Fatal("A character opened the requests.")
	}

	r.must(r.b.call(r.session, "Emulation.setUserAgentOverride", map[string]any{"userAgent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", "platform": "MacIntel"}, nil))
	r.Go("http://" + r.Address + "/webapp/chat")
	r.raised()
	r.Until("the focus in the message field", `document.activeElement === `+field)
	press := func(modifiers int, key, code, text string) {
		t.Helper()
		down := map[string]any{"type": "keyDown", "key": key, "code": code, "modifiers": modifiers}
		if text != "" {
			down["text"] = text
		}
		r.must(r.b.call(r.session, "Input.dispatchKeyEvent", down, nil))
		r.must(r.b.call(r.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": key, "code": code, "modifiers": modifiers}, nil))
	}
	const option, control = 1, 2
	press(option, "®", "KeyR", "®")
	press(option, "[", "Digit5", "[")
	r.Until("both characters in the text", field+`.value === '®['`)
	press(option|control, "†", "KeyT", "")
	r.Until("the other theme", `document.documentElement.dataset.theme === 'light'`)
	press(option|control, "®", "KeyR", "")
	// In the dialog nobody types, so Option alone is enough. The digit counts by its key.
	r.Until("the answer that allows it", `document.querySelector('.ask .acts .btn') && `+allows)
	press(option, "¡", "Digit1", "")
	r.Eventually("the answer", func() bool { return !waits(r) })
	r.Until("the focus in the message field", `document.activeElement === `+field)
	press(option|control, "ç", "KeyC", "")
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
}
