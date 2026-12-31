// Package system is the System place: how the server and this installation are doing. Each page has a file of its own.
package system

import (
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
)

// Place returns the System place with its pages in the order of the rail.
func Place() shell.Place {
	return shell.Place{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{
		{
			ID: "health", Title: "Health", Aliases: []string{"doctor", "status", "diagnostics", "checks", "problems", "support report", "memory", "cpu"},
			Targets: []string{"doctor", "system", "debug"},
			View:    func(v shell.Visit) element.Node { return health(v) },
		},
		{
			ID: "logs", Title: "Logs", Aliases: []string{"errors", "records", "telemetry", "metrics", "opentelemetry", "prometheus"},
			Targets: []string{"monitoring", "langfuse"},
			View:    func(v shell.Visit) element.Node { return logs(v) },
		},
	}}
}
