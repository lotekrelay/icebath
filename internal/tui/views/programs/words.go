package programs

import (
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// split splits an argument into words. A quoted word may have spaces.
func split(arg string) []string {
	var words []string
	var word strings.Builder
	var quote rune
	started := false
	for _, r := range arg {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote, started = r, true
		case quote == 0 && (r == ' ' || r == '\t' || r == '\n'):
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(r)
			started = true
		}
	}
	if started {
		words = append(words, word.String())
	}
	return words
}

// aim splits an argument into its leading @profile and the words after it. The profile is empty if the argument does not start with
// an @.
func aim(arg string) (profile string, words []string) {
	words = split(arg)
	if len(words) > 0 && len(words[0]) > 1 && words[0][0] == '@' {
		return words[0][1:], words[1:]
	}
	return "", words
}

// profileNote returns a note that the view shows the given profile. It returns nil if profile is empty, which means the window's
// profile.
func profileNote(profile string) element.Node {
	if profile == "" {
		return nil
	}
	return kit.Banner(style.Secondary, kit.T("Showing the profile %s.", profile))
}

// clean removes control sequences from a program's output, so that it cannot move the cursor, change colors or hide text.
func clean(said string) string {
	lines := strings.Split(strings.ReplaceAll(said, "\r\n", "\n"), "\n")
	for i, line := range lines {
		// A program redraws a line by writing a carriage return and the new text. Only the last version is kept.
		line = strings.TrimRight(line, "\r")
		if at := strings.LastIndexByte(line, '\r'); at >= 0 {
			line = line[at+1:]
		}
		lines[i] = text.Strip(strings.ReplaceAll(line, "\t", "    "))
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// at converts a server timestamp to this computer's time zone. It returns the zero time if t is nil.
func at(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime().Local()
}

// seconds formats a duration that the server sends in seconds.
func seconds(s float64) string {
	d := time.Duration(s * float64(time.Second))
	if d < time.Second {
		return kit.T("less than a second")
	}
	return kit.Span(d.Round(time.Second))
}

// list joins names with commas.
func list(names []string) string {
	return clean(strings.Join(names, ", "))
}

// yes returns the word for yes if holds is true, and an empty string otherwise.
func yes(holds bool) string {
	if holds {
		return kit.T("Yes")
	}
	return ""
}

// first returns the text from a pair of text and tone.
func first(words string, _ style.Tone) string { return words }

// second returns the tone from a pair of text and tone.
func second(_ string, tone style.Tone) style.Tone { return tone }

// scroll stacks children vertically in the remaining space, and scrolls if they need more.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// fill stacks children vertically in the remaining space, for content such as a table or a log that scrolls on its own.
func fill(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// output shows a program's output line by line, with a search field.
func output(label, said string) element.Node {
	said = clean(said)
	if strings.TrimSpace(said) == "" {
		return kit.Empty(kit.T("There is no output."))
	}
	return component.Stream(component.StreamProps{
		Props:   component.Props{Label: label, Style: kit.Fill},
		Content: strings.Split(said, "\n"), Search: component.Filter{Show: true},
	})
}
