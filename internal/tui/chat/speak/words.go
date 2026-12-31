package speak

import (
	"html"
	"regexp"
	"strings"
)

// The marks of Markdown that are not words.
var (
	image   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	anchor  = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	note    = regexp.MustCompile(`\[\^[^\]\s]+\]:?`)
	address = regexp.MustCompile(`<?https?://[^\s>]+>?`)
	tag     = regexp.MustCompile(`</?[A-Za-z][^<>]*>`)
	heading = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)\s*#*$`)
	leading = regexp.MustCompile(`^\s*(?:>\s?|[-*+]\s+(?:\[[ xX]\]\s+)?|\d+[.)]\s+)+`)
	ruler   = regexp.MustCompile(`^\s*(?:(?:[-*_=]\s*){3,}|\|?[\s:|-]*-{3,}[\s:|-]*)$`)
	strong  = regexp.MustCompile(`\*\*(.+?)\*\*|\b__(.+?)__\b|~~(.+?)~~`)
	slanted = regexp.MustCompile(`\*(\S(?:[^*]*\S)?)\*|(^|\W)_(\S(?:[^_]*\S)?)_(\W|$)`)
	code    = regexp.MustCompile("`+([^`]+)`+")
	spaces  = regexp.MustCompile(`[ \t]+`)
)

// spoken returns the words of a Markdown text for a voice to read. Blocks of code, addresses and the marks are left out, and each line
// that is a heading, an item or a row of a table ends like a sentence.
func spoken(markdown string) string {
	var all []string
	fence := ""
	for line := range strings.Lines(markdown) {
		line = strings.TrimRight(line, "\r\n")
		bare := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(bare, fence) && strings.Trim(bare, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(bare, "```") || strings.HasPrefix(bare, "~~~") {
			fence = bare[:len(bare)-len(strings.TrimLeft(bare, bare[:1]))]
			continue
		}
		if bare == "" || ruler.MatchString(line) {
			all = append(all, "")
			continue
		}
		whole := false
		if found := heading.FindStringSubmatch(line); found != nil {
			line, whole = found[1], true
		} else if mark := leading.FindString(line); mark != "" {
			line, whole = line[len(mark):], strings.Trim(mark, "> \t") != ""
		} else if strings.HasPrefix(bare, "|") {
			cells := strings.Split(strings.Trim(bare, "|"), "|")
			for i, cell := range cells {
				cells[i] = strings.TrimSpace(cell)
			}
			line, whole = strings.Join(cells, ", "), true
		}
		if line = plain(line); line == "" {
			continue
		}
		if whole && !strings.ContainsAny(line[len(line)-1:], ".!?:,;") {
			line += "."
		}
		all = append(all, line)
	}
	return strings.TrimSpace(blank.ReplaceAllString(strings.Join(all, "\n"), "\n\n"))
}

var blank = regexp.MustCompile(`\n{3,}`)

// plain takes the marks out of one line. What stands in code marks is read as it is.
func plain(line string) string {
	var kept []string
	line = code.ReplaceAllStringFunc(line, func(found string) string {
		kept = append(kept, strings.Trim(found, "`"))
		return "\x00"
	})
	for _, step := range []struct {
		mark *regexp.Regexp
		to   string
	}{{image, "$1"}, {anchor, "$1"}, {note, ""}, {address, ""}, {tag, ""}, {strong, "$1$2$3"}, {slanted, "$1$2$3$4"}} {
		line = step.mark.ReplaceAllString(line, step.to)
	}
	line = html.UnescapeString(line)
	for _, words := range kept {
		line = strings.Replace(line, "\x00", words, 1)
	}
	return strings.TrimSpace(spaces.ReplaceAllString(line, " "))
}
