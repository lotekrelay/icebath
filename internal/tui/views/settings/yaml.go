package settings

import (
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

// block returns a decoded value as YAML with one line for each part. Every line starts with indent and ends with a line break.
func block(value any, indent string) string {
	var b strings.Builder
	switch v := value.(type) {
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(v)) {
			b.WriteString(indent + plain(name) + ":" + inside(v[name], indent) + "\n")
		}
	case []any:
		for _, item := range v {
			b.WriteString(indent + "-" + inside(item, indent) + "\n")
		}
	}
	return b.String()
}

// inside returns the text after a name or a dash: a value on the same line, or its parts on the lines below.
func inside(value any, indent string) string {
	empty := true
	switch v := value.(type) {
	case map[string]any:
		empty = len(v) == 0
	case []any:
		empty = len(v) == 0
	}
	if !empty {
		return "\n" + strings.TrimSuffix(block(value, indent+"  "), "\n")
	}
	if text, ok := value.(string); ok {
		return " " + plain(text)
	}
	encoded, err := icebath.EncodeValue(value)
	if err != nil {
		return ""
	}
	return " " + encoded
}

// plain returns text without quotes if YAML reads it back as the same text, and quoted otherwise.
func plain(text string) string {
	if text != "" && !strings.ContainsAny(text, "\n\r\t:#{}[]&*!|>'\"%@`,") && text == strings.TrimSpace(text) && !strings.HasPrefix(text, "-") {
		if back, err := icebath.DecodeValue(text); err == nil && back == any(text) {
			return text
		}
	}
	encoded, err := icebath.EncodeValue(text)
	if err != nil {
		return text
	}
	return encoded
}
