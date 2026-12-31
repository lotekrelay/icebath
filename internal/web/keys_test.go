package web

import (
	"encoding/json"
	"testing"
)

// on loads the page again as a browser on another system: Win32, MacIntel or Linux x86_64.
func (r *rig) on(platform string) {
	r.t.Helper()
	var agent string
	r.Eval(`navigator.userAgent`, &agent)
	r.must(r.b.call(r.session, "Emulation.setUserAgentOverride", map[string]any{"userAgent": agent, "platform": platform}, nil))
	r.Eval(`window.before = true`, nil)
	r.must(r.b.call(r.session, "Page.reload", nil, nil))
	r.fresh = true
	r.Until("the window on "+platform, `!window.before && navigator.platform === '`+platform+`' && document.querySelector('.app .page:not([hidden])')`)
}

// stroke is a key as a browser tells it.
type stroke struct {
	Key  string `json:"key"`
	Code string `json:"code"`
	Ctrl bool   `json:"ctrlKey"`
	Alt  bool   `json:"altKey"`
	Shft bool   `json:"shiftKey"`
	Meta bool   `json:"metaKey"`
	GrAl bool   `json:"modifierAltGraph"`
}

// TestKeysOfEveryKeyboard reads keys the way keyboards and systems tell them. name is the command key each one is.
func TestKeysOfEveryKeyboard(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	const windows, mac, linux = "Win32", "MacIntel", "Linux x86_64"
	for _, system := range []struct {
		platform string
		keys     []struct {
			what   string
			stroke stroke
			name   string
		}
	}{
		{windows, []struct {
			what   string
			stroke stroke
			name   string
		}{
			{"Alt+R", stroke{Key: "r", Code: "KeyR", Alt: true}, "Alt+R"},
			{"Ctrl+K", stroke{Key: "k", Code: "KeyK", Ctrl: true}, "Ctrl+K"},
			{"Ctrl+Shift+K is another key", stroke{Key: "K", Code: "KeyK", Ctrl: true, Shft: true}, "Ctrl+Shift+K"},
			{"Alt+Shift+R is another key", stroke{Key: "R", Code: "KeyR", Alt: true, Shft: true}, "Alt+Shift+R"},
			{"the Windows key is no Ctrl", stroke{Key: "k", Code: "KeyK", Meta: true}, "Meta+k"},
			{"@ on a German keyboard", stroke{Key: "@", Code: "KeyQ", Ctrl: true, Alt: true, GrAl: true}, "@"},
			{"] on a German keyboard", stroke{Key: "]", Code: "Digit9", Ctrl: true, Alt: true, GrAl: true}, "]"},
			{"Z where Y is printed on a German keyboard", stroke{Key: "z", Code: "KeyY", Alt: true}, "Alt+Z"},
			{"A on a French keyboard", stroke{Key: "a", Code: "KeyQ", Alt: true}, "Alt+A"},
			{"1 on a French keyboard", stroke{Key: "&", Code: "Digit1"}, "1"},
			{"Alt+1 on a French keyboard", stroke{Key: "&", Code: "Digit1", Alt: true}, "Alt+1"},
			{"2 on a Czech keyboard", stroke{Key: "ě", Code: "Digit2"}, "2"},
			{"R on a Dvorak keyboard", stroke{Key: "r", Code: "KeyO", Alt: true}, "Alt+R"},
			{"n on a Russian keyboard", stroke{Key: "т", Code: "KeyN"}, "n"},
			{"Ctrl+K on a Russian keyboard", stroke{Key: "л", Code: "KeyK", Ctrl: true}, "Ctrl+K"},
			{"? stays what it is", stroke{Key: "?", Code: "Slash", Shft: true}, "?"},
			{"( is no digit", stroke{Key: "(", Code: "Digit9", Shft: true}, "("},
		}},
		{mac, []struct {
			what   string
			stroke stroke
			name   string
		}{
			{"Cmd+K", stroke{Key: "k", Code: "KeyK", Meta: true}, "Ctrl+K"},
			{"Control+K cuts the line in a field", stroke{Key: "k", Code: "KeyK", Ctrl: true}, "Meta+k"},
			{"Option+R", stroke{Key: "®", Code: "KeyR", Alt: true}, "Alt+R"},
			{"Control+Option+R", stroke{Key: "®", Code: "KeyR", Ctrl: true, Alt: true}, "Alt+R"},
			{"Control+Option+1", stroke{Key: "¡", Code: "Digit1", Ctrl: true, Alt: true}, "Alt+1"},
			{"Option+N, a dead key", stroke{Key: "Dead", Code: "KeyN", Alt: true}, "Alt+N"},
		}},
		{linux, []struct {
			what   string
			stroke stroke
			name   string
		}{
			{"@ on a German keyboard", stroke{Key: "@", Code: "KeyQ", GrAl: true}, "@"},
			{"Alt+R", stroke{Key: "r", Code: "KeyR", Alt: true}, "Alt+R"},
			{"Alt+1 goes to a tab of the browser", stroke{Key: "1", Code: "Digit1", Alt: true}, ""},
			{"Control+Alt+1", stroke{Key: "1", Code: "Digit1", Ctrl: true, Alt: true}, "Alt+1"},
		}},
	} {
		r.on(system.platform)
		for _, k := range system.keys {
			text, _ := json.Marshal(k.stroke)
			var name string
			if r.Eval(`import('/webapp/js/core/keys.js').then(m => m.nameOf(new KeyboardEvent('keydown', `+string(text)+`)))`, &name); name != k.name {
				t.Errorf("%s: %s is read as %q, and it is %q.", system.platform, k.what, name, k.name)
			}
		}

		// Every key that is shown is one that works when it is pressed as it is written.
		var wrong []string
		r.Eval(`import('/webapp/js/core/keys.js').then(({ commands, nameOf, shownKey }) => {
			const all = [...new Set([...commands().map(c => c.key).filter(Boolean), 'Ctrl+K', 'Ctrl+Enter', 'Alt+R', 'Alt+ArrowUp', 'Escape', 'n', 'Alt+1', 'Alt+0'])]
			const long = { Esc: 'Escape', Del: 'Delete', '↑': 'ArrowUp', '↓': 'ArrowDown', '←': 'ArrowLeft', '→': 'ArrowRight' }
			return all.filter(key => {
				const words = shownKey(key).split(' '), last = words.pop(), held = (w) => words.includes(w)
				return key !== nameOf(new KeyboardEvent('keydown', { code: /^\d$/.test(last) ? 'Digit' + last : '', key: long[last] ?? (last.length === 1 && words.length ? last.toLowerCase() : last), ctrlKey: held('Ctrl'), altKey: held('Alt') || held('Option'), metaKey: held('Cmd'), shiftKey: held('Shift') }))
			}).map(key => key + ' is shown as ' + shownKey(key))
		})`, &wrong)
		for _, w := range wrong {
			t.Errorf("%s: %s, which does not work.", system.platform, w)
		}
	}
}

// TestTypingRunsNoCommand types characters that need AltGr, Option or a dead key into a field, while a command has the same key.
func TestTypingRunsNoCommand(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	for _, k := range []struct{ platform, init string }{
		{"Win32", `{ key: 'ĵ', code: 'KeyJ', ctrlKey: true, altKey: true, modifierAltGraph: true }`},
		{"Win32", `{ key: 'Dead', code: 'KeyJ', ctrlKey: true, altKey: true, modifierAltGraph: true }`},
		{"MacIntel", `{ key: '∆', code: 'KeyJ', altKey: true }`},
		{"MacIntel", `{ key: 'Dead', code: 'KeyJ', altKey: true }`},
		{"Linux x86_64", `{ key: 'ĵ', code: 'KeyJ', modifierAltGraph: true }`},
	} {
		r.on(k.platform)
		r.See("The board is here.")
		var typed bool
		r.Eval(`(() => {
			const field = document.createElement('input')
			document.querySelector('.page:not([hidden])').append(field)
			field.focus()
			return field.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...`+k.init+` }))
		})()`, &typed)
		if !typed {
			t.Errorf("%s: the field did not get %s.", k.platform, k.init)
		}
		if r.Shows("Heard from everywhere.") {
			t.Errorf("%s: %s ran a command.", k.platform, k.init)
		}
	}
	// The same key does run it where it types nothing.
	r.on("MacIntel")
	r.See("The board is here.")
	r.Eval(`document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, key: '∆', code: 'KeyJ', altKey: true, ctrlKey: true }))`, nil)
	r.See("Heard from everywhere.")
}

// TestThePaletteHasTheCommandsOfThePage runs a command of the page from the palette.
func TestThePaletteHasTheCommandsOfThePage(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "first"})
	r.See("First is here.")
	r.Press("Escape", "Ctrl+K")
	r.Type("go on")
	r.Until("the command", `document.querySelector('.pi[aria-selected=true]')?.innerText.includes('Go on')`)
	r.Press("Enter")
	r.See("Second counted 0.")
}
