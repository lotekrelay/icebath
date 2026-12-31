package skills

import (
	"strconv"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// piece is a part of what the server says a change does: the diff of one file, or words that stand between two.
type piece struct {
	name  string // The file, empty for words.
	fresh bool   // The file is new.
	lines []string
}

// pieces takes a change apart. Whatever is no diff comes out as words, so nothing of a change is left out of what the person reads.
func pieces(text string) []piece {
	var all []piece
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	words := func(line string) {
		if len(all) == 0 || all[len(all)-1].name != "" {
			all = append(all, piece{})
		}
		all[len(all)-1].lines = append(all[len(all)-1].lines, line)
	}
	for i := 0; i < len(lines); {
		if i+2 >= len(lines) || !strings.HasPrefix(lines[i], "--- ") || !strings.HasPrefix(lines[i+1], "+++ ") || !strings.HasPrefix(lines[i+2], "@@ ") {
			words(lines[i])
			i++
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(lines[i+1], "+++ "), "b/")
		if name == "/dev/null" {
			name = strings.TrimPrefix(strings.TrimPrefix(lines[i], "--- "), "a/")
		}
		p := piece{name: name, fresh: true, lines: lines[i : i+2 : i+2]}
		for i += 2; i < len(lines); {
			old, now, ok := counts(lines[i])
			if !ok {
				break
			}
			p.fresh = p.fresh && old == 0
			for p.lines, i = append(p.lines, lines[i]), i+1; i < len(lines) && (old > 0 || now > 0 || strings.HasPrefix(lines[i], "\\")); i++ {
				switch line := lines[i]; {
				case strings.HasPrefix(line, "-"):
					old--
				case strings.HasPrefix(line, "+"):
					now--
				case !strings.HasPrefix(line, "\\"):
					old, now = old-1, now-1
				}
				p.lines = append(p.lines, lines[i])
			}
		}
		all = append(all, p)
	}
	return all
}

// counts reads how many lines a part of a diff has before and after, and returns false for a line that starts none.
func counts(line string) (old, now int, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 4 || fields[0] != "@@" || fields[3] != "@@" || !strings.HasPrefix(fields[1], "-") || !strings.HasPrefix(fields[2], "+") {
		return 0, 0, false
	}
	count := func(at string) int {
		if _, n, found := strings.Cut(at, ","); found {
			lines, err := strconv.Atoi(n)
			ok = ok && err == nil
			return lines
		}
		return 1
	}
	ok = true
	old, now = count(fields[1]), count(fields[2])
	return old, now, ok
}

// patches draws what a change does, each file under its name.
func patches(text string) []element.Node {
	var parts []element.Node
	for _, p := range pieces(kit.Plain(text)) {
		body := strings.Join(p.lines, "\n")
		if p.name == "" {
			if strings.TrimSpace(body) != "" {
				parts = append(parts, component.Text(strings.Trim(body, "\n"), ui.Prose))
			}
			continue
		}
		name := p.name
		if p.fresh {
			name = "New file " + name
		}
		parts = append(parts, component.DiffView(component.DiffViewProps{Patch: body, Label: name, NoGutter: true, WordDiff: true, TextWrap: style.WrapChar}))
	}
	return parts
}
