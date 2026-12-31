package log

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// proseWidth is the width prose wraps at. Code and tables take all the room there is.
const proseWidth = 88

type proseProps struct {
	text   string
	live   bool // The text still grows.
	indent int
}

// prose draws Markdown with its paragraphs at a width that reads well, and code and tables at full width.
var prose = component.Memo(component.New(func(c *state.Ctx, p proseProps) element.Node {
	l := state.Use(c, link.Current)
	parts := state.UseMemo(c, func() []part { return partsOf(p.text) }, state.On(p.text))
	return component.Col(component.Props{Gap: 1, MinWidth: style.Zero, Padding: style.Edges{Left: style.Cells(p.indent)}},
		element.Each(parts, func(part) string { return "" }, func(i int, at part) element.Node {
			props := component.MarkdownProps{Content: at.text, Streaming: p.live && i == len(parts)-1, OnLinkClick: func(address string) { link.Once(l, follows(l), address) }}
			props.Key = strconv.Itoa(i)
			if props.MinWidth = style.Zero; !at.wide {
				props.MaxWidth = proseWidth
			}
			return component.Markdown(props)
		}))
}))

// part is a stretch of Markdown that takes one width.
type part struct {
	text string
	wide bool
}

var (
	reference = regexp.MustCompile(`(?m)^ {0,3}\[[^\]]+\]:`)
	dashes    = regexp.MustCompile(`^ {0,3}\|?[ \t]*:?-+:?[ \t]*(\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
)

// partsOf splits Markdown into prose, and the code and the tables between it. A text whose parts refer to each other stays whole.
func partsOf(text string) []part {
	if !strings.Contains(text, "```") && !strings.Contains(text, "~~~") && !strings.Contains(text, "|") || reference.MatchString(text) {
		return []part{{text: text}}
	}
	var all []part
	var now []string
	wide := false
	end := func(next bool) {
		if strings.TrimSpace(strings.Join(now, "\n")) != "" {
			all = append(all, part{strings.Join(now, "\n"), wide})
		}
		now, wide = nil, next
	}
	fence := ""
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		mark := fenceOf(line)
		switch {
		case fence != "":
			now = append(now, line)
			if mark != "" && strings.HasPrefix(mark, fence) && strings.TrimSpace(line) == mark {
				fence = ""
				end(false)
			}
			continue
		case mark != "":
			end(true)
			fence = mark
		case wide && !strings.Contains(line, "|"): // The table is over.
			end(false)
		case !wide && strings.Contains(line, "|") && i+1 < len(lines) && strings.Contains(lines[i+1], "|") && dashes.MatchString(lines[i+1]):
			end(true)
		}
		now = append(now, line)
	}
	end(false)
	return all
}

// fenceOf returns the marks that open or close a block of code on a line, empty when it has none.
func fenceOf(line string) string {
	if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
		return ""
	}
	line = strings.TrimLeft(line, " ")
	for _, mark := range []string{"`", "~"} {
		if n := len(line) - len(strings.TrimLeft(line, mark)); n >= 3 {
			if mark == "`" && strings.Contains(line[n:], "`") {
				return "" // Code within a line.
			}
			return line[:n]
		}
	}
	return ""
}
