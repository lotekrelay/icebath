package extensions

import (
	"slices"
	"strings"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// lists are the permissions the server writes as a list in a sentence: how the sentence begins, and what stands behind the list.
var lists = [][2]string{{"Reads variables ", "."}, {"Reads ", "."}, {"Writes ", "."}, {"Connects to ", "."}, {"Connects the agent to MCP servers ", "."},
	{"Runs MCP servers ", " as local programs."}, {"Asks you to sign in to MCP servers ", " with /mcp-servers"}, {"Asks for an API key for MCP servers ", ", which you save"},
	{"Uses your sign-in for ", ": icebath sends"}, {gated, " that can change something."}}

// gated begins the sentence that names the MCP servers a person is asked about. It is the one that allows more when it names fewer.
const gated = "Asks you before each call of MCP servers "

// listed splits a permission into how it begins and what it lists. One that lists nothing is its own beginning.
func listed(line string) (string, []string) {
	for _, l := range lists {
		if rest, ok := strings.CutPrefix(line, l[0]); ok {
			if at := strings.LastIndex(rest, l[1]); at >= 0 {
				return l[0], strings.Split(rest[:at], ", ")
			}
		}
	}
	return line, nil
}

// grown parts what a version may do into what the installed one may not do and the rest. The server says that a version may do more and not
// what, so this compares the permissions it gives for both.
func grown(held *extensionsv1.Extension, r *extensionsv1.Review) (more, rest []kit.Said) {
	had := map[string][]string{}
	for _, line := range held.GetGrants() {
		begins, items := listed(line)
		had[begins] = append(had[begins], items...)
	}
	for i, line := range r.GetGrants() {
		if i == 0 && r.GetRuntime() != "" { // The server puts how it runs first, which the installed one tells in a field of its own.
			said := kit.Said{Text: line}
			if r.GetRuntime() == "program" {
				said.State = ui.Attention
			}
			if held.GetRuntime() == r.GetRuntime() || held.GetRuntime() == "program" {
				rest = append(rest, said)
			} else {
				said.State = ui.Attention
				more = append(more, said)
			}
			continue
		}
		begins, items := listed(line)
		before, known := had[begins]
		added := slices.DeleteFunc(slices.Clone(items), func(item string) bool { return slices.Contains(before, item) })
		if begins == gated || known && len(added) == 0 {
			rest = append(rest, kit.Said{Text: "- " + line})
			continue
		}
		more = append(more, kit.Said{Text: line, State: ui.Attention})
		if known {
			more = append(more, kit.Said{Text: "New: " + strings.Join(added, ", "), Quiet: true})
		}
	}
	// A server the person was asked about, and is not any more while the extension still brings it.
	brings := func(name string) bool {
		return slices.ContainsFunc(r.GetGrants(), func(line string) bool {
			begins, items := listed(line)
			return begins != gated && strings.Contains(begins, "MCP servers") && slices.Contains(items, name)
		})
	}
	var asked []string
	for _, line := range r.GetGrants() {
		if begins, items := listed(line); begins == gated {
			asked = append(asked, items...)
		}
	}
	free := slices.DeleteFunc(slices.Clone(had[gated]), func(name string) bool { return slices.Contains(asked, name) || !brings(name) })
	if len(free) > 0 {
		more = append(more, kit.Said{Text: "Calls MCP servers " + strings.Join(free, ", ") + " without asking you before each call that can change something.", State: ui.Attention})
	}
	return more, rest
}

// moved says from which version to which an update goes. A commit stands only where the server gives no version.
func moved(source, version, next, from, to string) string {
	version = kit.Plain(version)
	begin := version
	if begin == "" {
		begin = short(from)
	}
	switch {
	case next != "" && next != version:
		return begin + " to " + kit.Plain(next)
	case source == "folder" && version != "":
		return begin + " to what its folder holds now"
	}
	return begin + " to " + short(to)
}
