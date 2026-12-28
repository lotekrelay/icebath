package extensions

import (
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// column stacks nodes vertically in the remaining room.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll stacks nodes vertically in the remaining room, and scrolls when they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// bullets shows texts as a list.
func bullets(all []string) element.Node {
	if len(all) == 0 {
		return nil
	}
	rows := make([]element.Node, len(all))
	for i, said := range all {
		rows[i] = component.Row(component.Props{Gap: 1},
			component.Text("•", style.Style{FlexShrink: style.Off}),
			component.Text(said, style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, rows...)
}

// sectionOf returns a kit.Section, or nil when the content is nil.
func sectionOf(title string, node element.Node) element.Node {
	if node == nil {
		return nil
	}
	return kit.Section(title, node)
}

// banner returns a kit.Banner, or nil when the text is empty.
func banner(tone style.Tone, said string) element.Node {
	if strings.TrimSpace(said) == "" {
		return nil
	}
	return kit.Banner(tone, said)
}

// count returns a number for a tab's badge. Zero returns an empty text, which hides the badge.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// list joins names into a single line.
func list(names []string) string {
	return strings.Join(names, ", ")
}

// yes returns "Yes" for true and an empty text for false.
func yes(on bool) string {
	if on {
		return kit.T("Yes")
	}
	return ""
}

// timeOf converts a server time to this computer's time zone. An unset time returns the zero time.
func timeOf(at *timestamppb.Timestamp) time.Time {
	if at == nil {
		return time.Time{}
	}
	return at.AsTime().Local()
}

// when returns a time with its date, or an empty text if the time is not set.
func when(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.When(timeOf(at))
}

// short returns a time for a table column, or an empty text if the time is not set.
func short(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.Short(timeOf(at))
}

// brief returns the start of a commit or a digest, which is enough to identify it, and any other version unchanged.
func brief(version string) string {
	if len(version) >= 32 && !strings.ContainsAny(version, " .") {
		return version[:10]
	}
	return version
}

// fromTo describes the change from one version to another.
func fromTo(from, to string) string {
	if from == "" {
		return brief(to)
	}
	return brief(from) + " → " + brief(to)
}

// severity returns the tone for an extension's state.
func severity(s extensionsv1.Severity) style.Tone {
	switch s {
	case extensionsv1.Severity_SEVERITY_FINE:
		return style.Success
	case extensionsv1.Severity_SEVERITY_HEED:
		return style.Warning
	case extensionsv1.Severity_SEVERITY_BROKEN:
		return style.Danger
	}
	return style.Neutral
}

// standing returns an extension's state in the server's words.
func standing(e *extensionsv1.Extension) string {
	return kit.Or(e.GetStandingLabel(), kit.Enum(e.GetStanding()))
}

// runtimeWords describes how an extension runs.
func runtimeWords(runtime string) string {
	switch runtime {
	case "":
		return kit.T("Files only, no code")
	case "program":
		return kit.T("A program on the server's computer")
	case "wasm":
		return kit.T("A WebAssembly module in a sandbox")
	}
	return kit.Humanize(runtime)
}

// sourceWords describes where an extension comes from.
func sourceWords(source string) string {
	switch source {
	case "catalog":
		return kit.T("The catalog")
	case "git":
		return kit.T("A Git repository")
	case "folder":
		return kit.T("A folder on the server's computer")
	}
	return kit.Humanize(source)
}

// systems returns the names of operating systems.
func systems(platforms []string) string {
	names := make([]string, len(platforms))
	for i, p := range platforms {
		switch p {
		case "linux":
			names[i] = "Linux"
		case "darwin":
			names[i] = "macOS"
		case "windows":
			names[i] = "Windows"
		default:
			names[i] = p
		}
	}
	return list(names)
}

// presenceWords returns whether the server's computer has the program that an extension needs, and the tone.
func presenceWords(state string) (string, style.Tone) {
	switch state {
	case "present":
		return kit.T("Found"), style.Success
	case "missing_app":
		return kit.T("Not found"), style.Warning
	case "app_not_running":
		return kit.T("Not running"), style.Warning
	}
	return kit.T("Unknown"), style.Neutral
}

// projectWords returns a project extension's state in words, and its tone.
func projectWords(state string) (string, style.Tone) {
	switch state {
	case "on":
		return kit.T("On"), style.Success
	case "off":
		return kit.T("Off"), style.Neutral
	case "waiting":
		return kit.T("Undecided"), style.Warning
	case "changed":
		return kit.T("Changed"), style.Warning
	case "broken":
		return kit.T("Broken"), style.Danger
	}
	return kit.Humanize(state), style.Neutral
}

// addsText returns the number of features an extension adds, by kind, such as "Tool: 2, Hook: 1". The nouns come from the server.
func addsText(adds []*extensionsv1.Adds) string {
	parts := make([]string, len(adds))
	for i, a := range adds {
		parts[i] = fmt.Sprintf("%s: %d", kit.Humanize(a.GetNoun()), len(a.GetNames()))
	}
	return list(parts)
}

// line is a result, with its tone.
type line struct {
	tone style.Tone
	said string
}

// activated lists the features that are available right after an extension loads, and the ones that wait for the next reply.
func activated(a *extensionsv1.Activation) []line {
	if a == nil {
		return nil
	}
	var out []line
	add := func(tone style.Tone, english string, names []string) {
		if len(names) > 0 {
			out = append(out, line{tone, kit.T(english, list(names))})
		}
	}
	if a.GetFailed() != "" {
		out = append(out, line{style.Danger, a.GetFailed()})
	}
	commands := make([]string, len(a.GetCommands()))
	for i, name := range a.GetCommands() {
		commands[i] = "/" + strings.TrimPrefix(name, "/")
	}
	add(style.Success, "Commands available now: %s.", commands)
	add(style.Success, "Hooks active now: %s.", a.GetHooks())
	add(style.Success, "Chat apps available now: %s.", a.GetApps())
	add(style.Success, "Languages available now: %s.", a.GetLocales())
	add(style.Success, "Skills available in open sessions now: %s.", a.GetSkills())
	for _, s := range a.GetServers() {
		if s.GetConnected() {
			out = append(out, line{style.Success, kit.N(s.GetTools(), "The MCP server %s is connected and has %d tool.",
				"The MCP server %s is connected and has %d tools.", s.GetName(), s.GetTools())})
		} else {
			out = append(out, line{style.Warning, kit.T("The MCP server %s is not connected. %s", s.GetName(), s.GetError())})
		}
	}
	add(style.Secondary, "Tools available in open sessions from the next reply: %s.", a.GetTools())
	add(style.Secondary, "Instructions used in open sessions from the next reply: %s.", a.GetPrompts())
	return out
}

// lines shows each result on its own line.
func lines(all []line) element.Node {
	if len(all) == 0 {
		return nil
	}
	rows := make([]element.Node, len(all))
	for i, l := range all {
		rows[i] = kit.Toned(l.said, l.tone)
	}
	return component.Col(component.Props{FlexShrink: style.Off}, rows...)
}

// tell shows a toast with a title and the extension's available features.
func (d desk) tell(title string, a *extensionsv1.Activation) {
	tone, said := style.Success, []string{}
	for _, l := range activated(a) {
		if l.tone == style.Danger || l.tone == style.Warning {
			tone = l.tone
		}
		said = append(said, l.said)
	}
	d.env.Notify(tone, title, strings.Join(said, " "))
}
