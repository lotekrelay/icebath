package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// count returns a number for a tab's badge. It returns an empty string for zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// timeOf converts a timestamp from the server. An unset timestamp becomes the zero time.
func timeOf(at *timestamppb.Timestamp) time.Time {
	if at == nil {
		return time.Time{}
	}
	return at.AsTime()
}

// longTime formats a timestamp for a detail view. An unset timestamp becomes an empty string.
func longTime(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.When(at.AsTime())
}

// standing returns the tone for a server's state.
func standing(s *mcpv1.Server) style.Tone {
	switch {
	case !s.GetEnabled():
		return style.Neutral
	case s.GetState() == "failed":
		return style.Danger
	case s.GetNeedsAuth() || len(s.GetMissing()) > 0 || s.GetOauth() && !s.GetSignedIn():
		return style.Warning
	case s.GetState() == "connected":
		return style.Success
	}
	return style.Neutral
}

// reach returns a server's address, or its command with the arguments.
func reach(s *mcpv1.Server) string {
	if s.GetUrl() != "" {
		return s.GetUrl()
	}
	return commandLine(s.GetCommand(), s.GetArgs())
}

// commandLine returns a command with its arguments as readable text. Arguments with spaces are quoted.
func commandLine(command string, args []string) string {
	words := []string{command}
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n") {
			a = strconv.Quote(a)
		}
		words = append(words, a)
	}
	return strings.TrimSpace(strings.Join(words, " "))
}

// transportWords describes the transport that a server or an entry uses.
func transportWords(transport string) string {
	switch transport {
	case "stdio":
		return kit.T("A command on the server's computer")
	case "http":
		return kit.T("An address")
	case "sse":
		return kit.T("An address, with server-sent events")
	}
	return transport
}

// filterWords describes the tools that a server's filter allows the agent to use.
func filterWords(s *mcpv1.Server) string {
	switch {
	case s.GetIncluded() && len(s.GetInclude()) == 0:
		return kit.T("No tools")
	case s.GetIncluded():
		return kit.T("Only %s", strings.Join(s.GetInclude(), ", "))
	case len(s.GetExclude()) > 0:
		return kit.T("All but %s", strings.Join(s.GetExclude(), ", "))
	}
	return kit.T("Every tool")
}

// hintWords describes a tool's behavior, as reported by its server.
func hintWords(h *mcpv1.ToolHints) string {
	if h == nil {
		return ""
	}
	var words []string
	add := func(set *bool, yes, no string) {
		switch {
		case set == nil:
		case *set:
			words = append(words, yes)
		case no != "":
			words = append(words, no)
		}
	}
	add(h.ReadOnly, kit.T("reads only"), kit.T("changes things"))
	add(h.Destructive, kit.T("can destroy"), "")
	add(h.Idempotent, kit.T("safe to repeat"), "")
	add(h.OpenWorld, kit.T("reaches outside"), "")
	return strings.Join(words, ", ")
}

// tally returns the outcomes with a count above zero as a line, such as "Accepted 3, Declined 1".
func tally(counts map[string]int32) string {
	names := make([]string, 0, len(counts))
	for name, n := range counts {
		if n > 0 {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for i, name := range names {
		names[i] = kit.Humanize(name) + " " + kit.Number(counts[name])
	}
	return strings.Join(names, ", ")
}

// lines returns the non-empty lines in a text.
func lines(text string) []string {
	var all []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimRight(line, "\r"); strings.TrimSpace(line) != "" {
			all = append(all, line)
		}
	}
	return all
}

// pairs reads a text with NAME=value on each line.
func pairs(text string) (map[string]string, error) {
	all := map[string]string{}
	for _, line := range lines(text) {
		name, value, found := strings.Cut(line, "=")
		if name = strings.TrimSpace(name); !found || name == "" {
			return nil, errors.New(kit.T("Write each variable as NAME=value on its own line."))
		}
		all[name] = value
	}
	return all, nil
}

// pretty returns indented JSON. Text that is not JSON is returned unchanged.
func pretty(text string) string {
	var out bytes.Buffer
	if json.Indent(&out, []byte(text), "", "  ") != nil {
		return text
	}
	return out.String()
}

// refused combines the server's reasons for a refusal into one error. It returns nil if there are no reasons.
func refused(issues []string) error {
	if len(issues) == 0 {
		return nil
	}
	return errors.New(strings.Join(issues, "\n"))
}

// scroll shows parts of a page in a single scrolling area.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// code shows JSON or a schema as a block.
func code(text string) element.Node {
	return component.CodeBlock(component.CodeBlockProps{Code: pretty(text), Language: "json"})
}

// button returns a button for use outside the kit's rows of buttons.
func button(label string, tone style.Tone, do func()) element.Node {
	material := style.Tint
	if tone != style.ToneAuto {
		material = style.Solid
	}
	return component.Button(component.ButtonProps{Props: component.Props{
		Label: label, Listeners: kit.OnClick(do),
		Style: style.Style{Height: 1, FlexShrink: style.Off, Surface: style.Surface{Material: material, Tone: tone}},
	}})
}
