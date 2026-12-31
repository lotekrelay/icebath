package main

import (
	"fmt"
	"strings"
	"unicode"
)

// comments returns the comment above every declaration of a proto file, by the full name of what it declares: a service, a method, a
// message, a field, a oneof, an enum or an enum value. An enum value goes under its enum's name rather than beside it.
//
// The descriptors compiled into the server hold everything about the API but these comments, which protoc leaves out of them, so only
// the comments are read from the text.
func comments(source string) (map[string]string, error) {
	all := map[string]string{}
	var (
		words   []string // The statement read so far.
		above   []string // The comment lines above it.
		path    []string // The names of the blocks around it. A block without a name of its own, such as an option's value, has "".
		pkg     string
		newline = true // Nothing but space was read since the last line break.
		blank   bool   // The last line was empty.
	)
	record := func(name string) {
		if len(above) > 0 && name != "" {
			all[strings.Join(append(append([]string{pkg}, named(path)...), name), ".")] = strings.Join(above, "\n")
		}
		above = nil
	}
	for i := 0; i < len(source); {
		c := source[i]
		switch {
		case c == '\n':
			if newline {
				blank = true
			}
			newline = true
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(source[i:], "//"):
			end := strings.IndexByte(source[i:], '\n')
			if end < 0 {
				end = len(source) - i
			}
			if blank {
				above = nil
			}
			if newline && len(words) == 0 {
				above = append(above, strings.TrimPrefix(strings.TrimRight(source[i+2:i+end], " \r"), " "))
			}
			newline, blank = false, false
			i += end
		case strings.HasPrefix(source[i:], "/*"):
			end := strings.Index(source[i:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("a comment does not end")
			}
			i += end + 2
		case c == '"' || c == '\'':
			end := i + 1
			for end < len(source) && source[end] != c {
				if source[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(source) {
				return nil, fmt.Errorf("a string does not end")
			}
			words, i, newline = append(words, source[i:end+1]), end+1, false
		case c == ';':
			if len(words) > 1 && words[0] == "package" {
				pkg = words[1]
			}
			record(declared(words))
			words, newline, blank = nil, false, false
			i++
		case c == '{':
			name := ""
			if len(words) > 1 && !strings.Contains(strings.Join(words, " "), "=") {
				switch words[0] {
				case "message", "enum", "service", "rpc", "oneof":
					name = words[1]
				}
			}
			record(name)
			if words != nil && words[0] == "oneof" {
				name = "" // The fields of a oneof belong to the message around it.
			}
			path, words, newline, blank = append(path, name), nil, false, false
			i++
		case c == '}':
			if len(path) == 0 {
				return nil, fmt.Errorf("a block ends that did not begin")
			}
			path, words, above, newline, blank = path[:len(path)-1], nil, nil, false, false
			i++
		default:
			end := i
			for end < len(source) && (source[end] == '_' || source[end] == '.' || unicode.IsLetter(rune(source[end])) || unicode.IsDigit(rune(source[end]))) {
				end++
			}
			if end == i {
				end++
			}
			words, i, newline, blank = append(words, source[i:end]), end, false, false
		}
	}
	if len(path) != 0 {
		return nil, fmt.Errorf("a block does not end")
	}
	return all, nil
}

// declared returns the name a statement without a block declares: a method, a field or an enum value.
func declared(words []string) string {
	if len(words) < 2 {
		return ""
	}
	switch words[0] {
	case "option", "import", "package", "syntax", "reserved":
		return ""
	case "rpc":
		return words[1]
	}
	for i, word := range words {
		if word == "=" && i > 0 {
			return words[i-1]
		}
	}
	return ""
}

func named(path []string) []string {
	var names []string
	for _, name := range path {
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}
