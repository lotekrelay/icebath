package skills

import (
	"errors"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// local returns a server time in the local time zone, or the zero time if it is not set.
func local(at *timestamppb.Timestamp) time.Time {
	if at == nil {
		return time.Time{}
	}
	return at.AsTime().Local()
}

// when returns a time with its date, or an empty string if it is not set.
func when(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.When(local(at))
}

// count returns a number for a tab's badge, or an empty string for zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// yes returns "Yes" if on is true, and an empty string otherwise.
func yes(on bool) string {
	if on {
		return kit.T("Yes")
	}
	return ""
}

// names joins names with commas.
func names(all []string) string {
	return strings.Join(all, ", ")
}

// scroll stacks its children in the remaining room, and scrolls when they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// useRow keeps track of a table's selected row and returns it for the details next to the table. The row with the key start is
// selected first. If that row or the selected row does not exist, the first row is selected.
func useRow[R any](c *state.Ctx, items []R, key func(R) string, start string) (state.Binding[string], R) {
	selected, choose := state.UseState(c, "")
	want := kit.Or(selected, start)
	for i := range items {
		if key(items[i]) == want {
			return state.Bind(want, choose), items[i]
		}
	}
	var none R
	if len(items) > 0 {
		none = items[0]
	}
	return state.Bind("", choose), none
}

// folderOf returns the folder that contains a file on the server's computer.
func folderOf(path string) string {
	if cut := strings.LastIndexAny(path, `/\`); cut > 0 {
		return path[:cut]
	}
	return path
}

// say writes a line from the hub to a log, in the color for its tone.
func say(log *kit.Log, line *skillsv1.Line) {
	if line == nil {
		return
	}
	tone := style.ToneAuto
	switch line.GetTone() {
	case skillsv1.Tone_TONE_DETAIL:
		tone = style.Neutral
	case skillsv1.Tone_TONE_GOOD:
		tone = style.Success
	case skillsv1.Tone_TONE_WARN:
		tone = style.Warning
	case skillsv1.Tone_TONE_BAD:
		tone = style.Danger
	case skillsv1.Tone_TONE_HEADING:
		tone = style.Primary
	case skillsv1.Tone_TONE_NOTE:
		tone = style.Secondary
	}
	log.Say(tone, line.GetText())
}

// errCut returns the error for a task when its stream ends before the last message.
func errCut() error {
	return errors.New(kit.T("The server stopped before the work was finished. Try again."))
}

// standing returns whether a skill is on, and the tone for that state.
func standing(s *skillsv1.Skill) (string, style.Tone) {
	switch {
	case s.GetEssential():
		return kit.T("Always on"), style.Success
	case !s.GetEnabled():
		return kit.T("Off"), style.Neutral
	case offIn(s, kit.Surface):
		return kit.T("Off here"), style.Warning
	}
	return kit.T("On"), style.Success
}

// offIn reports whether a skill is turned off in one app.
func offIn(s *skillsv1.Skill, surface string) bool {
	for _, name := range s.GetDisabledOn() {
		if name == surface {
			return true
		}
	}
	return false
}

// sourceWords returns where an installed skill comes from.
func sourceWords(source string) string {
	switch source {
	case "builtin":
		return kit.T("Built-in")
	case "hub":
		return kit.T("Hub")
	case "local":
		return kit.T("Made here")
	case "project":
		return kit.T("Project")
	case "create_dir":
		return kit.T("New skills folder")
	case "external":
		return kit.T("Other folder")
	case "plugin":
		return kit.T("Extension")
	}
	return kit.Humanize(source)
}

// trustWords returns how much a skill's source is trusted, and its tone.
func trustWords(trust string) (string, style.Tone) {
	switch trust {
	case "builtin":
		return kit.T("Official"), style.Success
	case "trusted":
		return kit.T("Trusted"), style.Success
	case "community":
		return kit.T("Community"), style.Warning
	}
	return sourceWords(trust), style.Neutral
}

// marks lists an installed skill's special properties in a few words.
func marks(s *skillsv1.Skill) string {
	var all []string
	for _, m := range []struct {
		on   bool
		word string
	}{
		{s.GetModified(), kit.T("Edited")}, {s.GetPinned(), kit.T("Pinned")}, {s.GetLocked(), kit.T("Locked")},
		{s.GetState() == "stale", kit.T("Unused")},
	} {
		if m.on {
			all = append(all, m.word)
		}
	}
	return names(all)
}

// updateWords returns the result from a skill's update check, and its tone.
func updateWords(status string) (string, style.Tone) {
	switch status {
	case "":
		return kit.T("Not checked"), style.Neutral
	case "up_to_date":
		return kit.T("Up to date"), style.Success
	case "update_available":
		return kit.T("New version"), style.Primary
	case "unavailable":
		return kit.T("Unreachable"), style.Warning
	case "orphaned":
		return kit.T("Not in the hub"), style.Warning
	case "invalid_install":
		return kit.T("Broken"), style.Danger
	}
	return kit.Humanize(status), style.Neutral
}

// fileWords returns what happened to a file, and its tone.
func fileWords(kind string) (string, style.Tone) {
	switch kind {
	case "added":
		return kit.T("Added"), style.Success
	case "removed":
		return kit.T("Removed"), style.Danger
	case "modified", "changed":
		return kit.T("Changed"), style.Warning
	case "binary":
		return kit.T("Changed, not text"), style.Warning
	}
	return kit.Humanize(kind), style.Neutral
}

// originWords returns who asked for a skill change.
func originWords(origin string) string {
	switch origin {
	case "background_review":
		return kit.T("Background review")
	case "curator":
		return kit.T("Curator")
	case "user":
		return kit.T("You")
	}
	return kit.T("Agent")
}

// first returns the text from a text and tone pair.
func first(words string, _ style.Tone) string { return words }

// second returns the tone from a text and tone pair.
func second(_ string, tone style.Tone) style.Tone { return tone }
