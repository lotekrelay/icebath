// Package safety is the Safety place: what the agent may do without asking, where its commands run, what the security check found, how API
// keys are kept from it, and the emergency stop on every page. Each page has a file of its own.
//
// Nothing here changes anything by one key. A command that changes something either asks first, with the server's description of what
// follows and the keyboard on Cancel, or opens a dialog whose own button does it.
package safety

import (
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// Place returns the Safety place with its pages in the order of the rail.
func Place() shell.Place {
	return shell.Place{ID: "safety", Title: "Safety", Letter: "y", Urgent: urgent, Pages: []shell.Page{
		{
			ID: "approvals", Title: "Approvals", Aliases: []string{"permissions", "allowlist", "blocklist", "yolo", "ask", "emergency stop", "pause", "resume"},
			Targets: []string{"pause", "unpause", "yolo"}, Areas: []string{"approvals", "pause", "auxiliary.approval"},
			View: func(v shell.Visit) element.Node { return approvals(v) }, Count: count,
		},
		{
			ID: "sandbox", Title: "Where commands run", Aliases: []string{"backend", "docker", "ssh", "container", "isolation", "place"},
			Targets: []string{"terminal", "backends"}, Areas: []string{"terminal", "tools.terminal"},
			View: func(v shell.Visit) element.Node { return sandbox(v) },
		},
		{
			ID: "security", Title: "Security check", Aliases: []string{"audit", "findings", "vulnerabilities", "malware", "code warnings", "dangerous code"},
			Targets: []string{"security-guidance"}, Areas: []string{"security", "security_host", "security_guidance", "osv"},
			View: func(v shell.Visit) element.Node { return security(v) },
		},
		{
			ID: "egress", Title: "Key proxy", Aliases: []string{"iron-proxy", "hide keys", "firewall"},
			Targets: []string{"proxy", "key-proxy"}, Areas: []string{"proxy"},
			View: func(v shell.Visit) element.Node { return egress(v) },
		},
		{
			ID: "secrets", Title: "API key sources", Aliases: []string{"secret stores", "bitwarden", "1password", "password manager", "tokens", "environment"},
			Areas: []string{"secrets"},
			View:  func(v shell.Visit) element.Node { return stores(v) },
		},
	}}
}

// count is how many requests wait for the person.
func count(c *state.Ctx) shell.Count {
	n := len(state.Use(c, state.Use(c, link.Current).Waiting()))
	return shell.Count{N: n, Urgent: n > 0}
}
