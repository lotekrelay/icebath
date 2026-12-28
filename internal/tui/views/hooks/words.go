package hooks

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// local converts a server time to this computer's time zone. A nil time gives the zero time.
func local(at *timestamppb.Timestamp) time.Time {
	if at == nil {
		return time.Time{}
	}
	return at.AsTime().Local()
}

// when formats a time with its date. A nil time gives an empty string.
func when(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.When(local(at))
}

// ago returns how long ago a time was. A nil time gives an empty string.
func ago(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.Ago(local(at))
}

// seconds returns a number of seconds in words. Zero gives an empty string.
func seconds(n int32) string {
	if n == 0 {
		return ""
	}
	return kit.Span(time.Duration(n) * time.Second)
}

// count formats a number for a tab's badge. Zero gives an empty string, which hides the badge.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// yes returns "Yes" when on is true, and an empty string otherwise.
func yes(on bool) string {
	if on {
		return kit.T("Yes")
	}
	return ""
}

// first returns the words from a pair of words and their tone.
func first(words string, _ style.Tone) string { return words }

// second returns the tone from such a pair.
func second(_ string, tone style.Tone) style.Tone { return tone }

// whole parses a whole number that is not negative. Empty text means zero.
func whole(label, text string) (int32, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil || n < 0 {
		return 0, errors.New(kit.T("%s must be a whole number.", label))
	}
	return int32(n), nil
}

// numberText returns a number as editable text. Zero gives an empty string.
func numberText(n int32) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(int(n))
}

// lines returns the lines in a text, without the empty lines.
func lines(text string) []string {
	var out []string
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// addTo adds an item to a list written as text, unless the list already has it. The mark, such as a comma or a line break, separates
// the items, and gap follows each mark.
func addTo(text, mark, gap, item string) string {
	var all []string
	for each := range strings.SplitSeq(text, mark) {
		if each = strings.TrimSpace(each); each != "" {
			all = append(all, each)
		}
	}
	if !slices.Contains(all, item) {
		all = append(all, item)
	}
	return strings.Join(all, mark+gap)
}

// wordsOf splits an argument at its spaces, except inside quotes. If a closing quote is missing, it splits at every space.
func wordsOf(arg string) []string {
	read, err := strs.Chat(arg)
	if err != nil {
		return strings.Fields(arg)
	}
	out := make([]string, len(read))
	for i, w := range read {
		out[i] = w.Text
	}
	return out
}

// wordAt returns the word at an index, or an empty string when the list is shorter.
func wordAt(words []string, i int) string {
	if i < len(words) {
		return words[i]
	}
	return ""
}

// wordsFrom joins the words from an index to the end of the list.
func wordsFrom(words []string, i int) string {
	if i < len(words) {
		return strings.Join(words[i:], " ")
	}
	return ""
}
