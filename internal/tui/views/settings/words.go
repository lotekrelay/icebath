package settings

import (
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// sourceText describes where a setting's value comes from.
func sourceText(s *configv1.Setting) string {
	switch s.GetSource() {
	case configv1.Source_SOURCE_FILE:
		if s.GetVariable() != "" {
			return kit.T("The settings file, which uses the unset variable %s", s.GetVariable())
		}
		return kit.T("The settings file")
	case configv1.Source_SOURCE_ENVIRONMENT:
		return kit.T("The environment variable %s", s.GetVariable())
	case configv1.Source_SOURCE_MANAGED:
		return kit.T("Your administrator")
	}
	return kit.T("The default")
}

// sourceMark is a shorter sourceText for a list row, in one or two words. A default value gets an empty mark.
func sourceMark(s *configv1.Setting) (string, style.Tone) {
	switch {
	case s.GetInvalid():
		return kit.T("Not valid"), style.Danger
	case s.GetSource() == configv1.Source_SOURCE_MANAGED:
		return kit.T("Administrator"), style.Warning
	case s.GetLocked() != "":
		return kit.T("Locked"), style.Warning
	case s.GetSource() == configv1.Source_SOURCE_ENVIRONMENT:
		return s.GetVariable(), style.Secondary
	case s.GetCustom():
		return kit.Or(s.GetDomain().GetLabel(), kit.T("Managed")), style.Neutral
	case s.GetChanged():
		return kit.T("Changed"), style.Primary
	}
	return "", style.Neutral
}

// applyText says when a change to a setting takes effect.
func applyText(s *configv1.Setting) string {
	switch s.GetApply() {
	case configv1.Apply_APPLY_NEXT_MESSAGE:
		return kit.T("From your next message")
	case configv1.Apply_APPLY_NEW_SESSIONS:
		return kit.T("In new sessions")
	case configv1.Apply_APPLY_RESTART:
		return kit.T("After icebath restarts")
	}
	return kit.T("Immediately")
}

// freeText describes the changes to a setting that do not reduce the user's protection.
func freeText(s *configv1.Setting) string {
	switch s.GetFree() {
	case configv1.Free_FREE_OFF:
		return kit.T("Turning it off")
	case configv1.Free_FREE_ADD:
		return kit.T("Adding to the list")
	case configv1.Free_FREE_ALWAYS:
		return kit.T("Every change")
	}
	return ""
}

// rules describes the values that a setting accepts.
func rules(s *configv1.Setting) string {
	var said []string
	if s.GetNeed() {
		said = append(said, kit.T("Required."))
	}
	switch {
	case s.GetBounds() != "":
		said = append(said, kit.T("Takes %s.", s.GetBounds()))
	case len(s.GetStarts()) > 0:
		said = append(said, kit.T("Starts with %s.", kit.Language().Either(s.GetStarts()...)))
	case s.GetPath() != nil:
		switch s.GetPath().GetKind() {
		case configv1.PathKind_PATH_KIND_FILE:
			said = append(said, kit.T("The path to a file on the server's computer."))
		case configv1.PathKind_PATH_KIND_FOLDER:
			said = append(said, kit.T("The path to a folder on the server's computer."))
		case configv1.PathKind_PATH_KIND_PROGRAM:
			said = append(said, kit.T("A program on the server's computer, by name or path."))
		default:
			said = append(said, kit.T("A path on the server's computer."))
		}
	}
	if s.GetPath().GetExists() {
		said = append(said, kit.T("It must exist."))
	}
	number := s.GetKind() == configv1.Kind_KIND_NUMBER || s.GetKind() == configv1.Kind_KIND_DURATION
	if number && (s.GetUnlimited() || s.GetNullable() || s.GetEmpty()) {
		said = append(said, kit.T("Leave it empty for \"%s\".", kit.Or(s.GetZero(), kit.T("Not set"))))
	}
	return strings.Join(said, " ")
}

// fromText describes where a setting gets its value when it is not set.
func fromText(s *configv1.Setting, all *catalog) string {
	switch from := s.GetFrom(); {
	case from == "":
		return ""
	case from == "computer":
		return kit.T("The server computer's own setting")
	case all.section(from) != nil:
		return all.section(from).GetTitle()
	default:
		return all.titleOf(from)
	}
}
