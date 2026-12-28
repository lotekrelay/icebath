package browser

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lotekrelay/matrix/event"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// X Window System symbols for the modifier keys.
const (
	symShift = 0xffe1
	symCtrl  = 0xffe3
	symAlt   = 0xffe9
	symSuper = 0xffeb
	symF1    = 0xffbe // The other function keys follow it
)

// symbols are the X Window System symbols for keys that are not characters.
var symbols = map[event.Key]uint32{
	event.KeyEnter: 0xff0d, event.KeyTab: 0xff09, event.KeyBackTab: 0xff09, event.KeyBackspace: 0xff08, event.KeyEscape: 0xff1b,
	event.KeySpace: 0x20, event.KeyUp: 0xff52, event.KeyDown: 0xff54, event.KeyLeft: 0xff51, event.KeyRight: 0xff53, event.KeyHome: 0xff50,
	event.KeyEnd: 0xff57, event.KeyPageUp: 0xff55, event.KeyPageDown: 0xff56, event.KeyInsert: 0xff63, event.KeyDelete: 0xffff,
	event.KeyMenu: 0xff67,
}

// named are the key names that a combination can use, besides characters and the function keys.
var named = map[string]uint32{
	"enter": 0xff0d, "tab": 0xff09, "backspace": 0xff08, "esc": 0xff1b, "space": 0x20, "up": 0xff52, "down": 0xff54, "left": 0xff51,
	"right": 0xff53, "home": 0xff50, "end": 0xff57, "pgup": 0xff55, "pgdn": 0xff56, "insert": 0xff63, "delete": 0xffff, "menu": 0xff67,
	"print": 0xff61, "super": symSuper,
}

// symbolOf returns a character's symbol: the character code itself in Latin-1, and a number derived from it for all other characters.
func symbolOf(r rune) uint32 {
	switch {
	case r == '\n' || r == '\r':
		return 0xff0d
	case r == '\t':
		return 0xff09
	case r >= 0x20 && r <= 0x7e, r >= 0xa0 && r <= 0xff:
		return uint32(r)
	}
	return 0x01000000 | uint32(r)
}

// chord is a key press with its modifier keys, as symbols.
type chord struct {
	held []uint32
	keys []uint32 // Pressed one after the other. A single key can enter several characters.
}

// messages returns the messages that press and release the chord.
func (k chord) messages() []byte {
	var out []byte
	for _, s := range k.held {
		out = append(out, keyMessage(s, true)...)
	}
	for _, s := range k.keys {
		out = append(out, keyMessage(s, true)...)
		out = append(out, keyMessage(s, false)...)
	}
	for i := len(k.held) - 1; i >= 0; i-- {
		out = append(out, keyMessage(k.held[i], false)...)
	}
	return out
}

// chordOf converts a key press in the terminal into a chord for the desktop. A typed character is sent as that character, because the
// desktop finds the keys for it in its own layout. Shift is sent only with a key that is not a character, or together with another modifier
// key.
func chordOf(ev *event.KeyEvent) (chord, bool) {
	var k chord
	command := ev.Mod&(event.ModCtrl|event.ModAlt|event.ModSuper) != 0
	if symbol, ok := symbols[ev.Key]; ok {
		k.keys = []uint32{symbol}
	} else if ev.Key >= event.KeyF1 && ev.Key <= event.KeyF24 {
		k.keys = []uint32{symF1 + uint32(ev.Key-event.KeyF1)}
	} else if ev.Key == event.KeyRune {
		switch {
		case !command && ev.Text != "":
			for _, r := range ev.Text {
				k.keys = append(k.keys, symbolOf(r))
			}
		case ev.Mod.Has(event.ModShift) && ev.ShiftedRune != 0:
			k.keys = []uint32{symbolOf(ev.ShiftedRune)}
		case ev.Mod.Has(event.ModShift):
			k.keys = []uint32{symbolOf(unicode.ToUpper(ev.Rune))}
		default:
			k.keys = []uint32{symbolOf(ev.Rune)}
		}
	}
	if len(k.keys) == 0 {
		return chord{}, false
	}
	shift := ev.Mod.Has(event.ModShift) && (command || ev.Key != event.KeyRune) || ev.Key == event.KeyBackTab
	k.held = heldOf(ev.Mod, shift)
	return k, true
}

// heldOf returns the symbols for modifier keys. It includes Shift only if shift is true.
func heldOf(mod event.ModMask, shift bool) []uint32 {
	var held []uint32
	if mod.Has(event.ModCtrl) {
		held = append(held, symCtrl)
	}
	if mod.Has(event.ModAlt) {
		held = append(held, symAlt)
	}
	if mod.Has(event.ModSuper) {
		held = append(held, symSuper)
	}
	if shift {
		held = append(held, symShift)
	}
	return held
}

// chordNamed parses a written combination, such as "ctrl+alt+delete", "alt+f4" or "super".
func chordNamed(text string) (chord, bool) {
	var k chord
	text = strings.TrimSpace(text)
	parts := strings.Split(text, "+")
	if strings.HasSuffix(text, "+") {
		// The last key is the plus sign itself.
		parts = append(strings.Split(strings.TrimRight(text, "+"), "+"), "+")
	}
	for i, part := range parts {
		name := strings.ToLower(strings.TrimSpace(part))
		if i < len(parts)-1 {
			modifier := map[string]uint32{"ctrl": symCtrl, "alt": symAlt, "shift": symShift, "super": symSuper}[name]
			if modifier == 0 {
				if name == "" && i == 0 {
					continue
				}
				return chord{}, false
			}
			k.held = append(k.held, modifier)
			continue
		}
		symbol, ok := named[name]
		if number, found := strings.CutPrefix(name, "f"); !ok && found {
			symbol, ok = functionKey(number)
		}
		if r, size := utf8.DecodeRuneInString(name); !ok && size > 0 && size == len(name) {
			symbol, ok = symbolOf(r), true
		}
		if !ok {
			return chord{}, false
		}
		k.keys = []uint32{symbol}
	}
	return k, len(k.keys) > 0
}

// functionKey returns the symbol for a function key number from 1 to 24.
func functionKey(number string) (uint32, bool) {
	n := 0
	for _, r := range number {
		if r < '0' || r > '9' || n > 24 {
			return 0, false
		}
		n = 10*n + int(r-'0')
	}
	if n < 1 || n > 24 {
		return 0, false
	}
	return symF1 + uint32(n-1), true
}

// typed returns the messages that type a text.
func typed(text string) []byte {
	var k chord
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, r := range text {
		if r == '\n' || r == '\t' || unicode.IsPrint(r) {
			k.keys = append(k.keys, symbolOf(r))
		}
	}
	return k.messages()
}

// combinations are the key combinations that this program, the terminal or this computer's system often intercepts, so they reach the
// desktop only from a list.
func combinations() []kit.Choice {
	return []kit.Choice{
		{Value: "ctrl+c", About: kit.T("Copy, or stop a command")},
		{Value: "ctrl+alt+delete", About: kit.T("Open the session menu")},
		{Value: "alt+tab", About: kit.T("Go to the next window")},
		{Value: "alt+f4", About: kit.T("Close the window")},
		{Value: "super", About: kit.T("Open the menu")},
		{Value: "print", About: kit.T("Take a screenshot on the desktop")},
		{Value: "ctrl+k"}, {Value: "ctrl+l", About: kit.T("Go to the address bar")}, {Value: "ctrl+n", About: kit.T("New window")},
		{Value: "ctrl+q", About: kit.T("Quit the program")}, {Value: "ctrl+r", About: kit.T("Reload the page")},
		{Value: "ctrl+t", About: kit.T("New tab")}, {Value: "ctrl+w", About: kit.T("Close the tab")},
		{Value: "ctrl+]"}, {Value: "f11", About: kit.T("Full screen")},
	}
}
