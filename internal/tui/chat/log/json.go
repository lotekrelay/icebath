package log

import (
	"encoding/json"
	"strings"

	"google.golang.org/protobuf/types/known/structpb"
)

// structured reports whether text is the start of a JSON object or list, whole or cut off.
func structured(text string) bool {
	text = strings.TrimSpace(text)
	return len(text) > 1 && (text[0] == '{' && strings.ContainsRune(`"}`, rune(strings.TrimSpace(text[1:] + " }")[0])) ||
		text[0] == '[' && strings.ContainsRune(`{["]`, rune(strings.TrimSpace(text[1:] + " ]")[0])))
}

// parsed reads a JSON object or list, and returns nil for any other text.
func parsed(s string) *structpb.Value {
	if s = strings.TrimSpace(s); !structured(s) {
		return nil
	}
	var value any
	if json.Unmarshal([]byte(s), &value) != nil {
		return nil
	}
	v, err := structpb.NewValue(value)
	if err != nil {
		return nil
	}
	return v
}

// begun reads the start of a JSON object or list that was cut off: everything up to the cut, with the string it cuts through as far as it
// goes. It returns nil when not even one value is there.
func begun(s string) *structpb.Value {
	s = strings.TrimSpace(s)
	if !structured(s) {
		return nil
	}
	var open []byte // What closes the objects and lists that are open, the innermost last.
	inside, escaped := false, 0
	last, closes := -1, "" // The last place between two values, and what closes the text there.
	ends := func() string {
		var all strings.Builder
		for i := len(open) - 1; i >= 0; i-- {
			all.WriteByte(open[i])
		}
		return all.String()
	}
	for i := range len(s) {
		switch ch := s[i]; {
		case escaped > 0:
			if escaped--; escaped == 0 && ch == 'u' && s[i-1] == '\\' {
				escaped = 4
			}
		case inside && ch == '\\':
			escaped = 1
		case ch == '"':
			inside = !inside
		case inside:
		case ch == '{':
			open = append(open, '}')
		case ch == '[':
			open = append(open, ']')
		case (ch == '}' || ch == ']') && len(open) > 0:
			open = open[:len(open)-1]
		case ch == ',':
			last, closes = i, ends()
		}
	}
	if inside {
		cut := s
		if escaped > 0 {
			cut = s[:strings.LastIndexByte(s, '\\')]
		}
		if v := parsed(strings.ToValidUTF8(cut, "") + `"` + ends()); v != nil {
			return v
		}
	} else if v := parsed(s + ends()); v != nil {
		return v
	}
	if last < 0 {
		return nil
	}
	return parsed(s[:last] + closes)
}
