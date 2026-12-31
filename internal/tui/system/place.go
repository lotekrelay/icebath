// Package system is the System place: how the server and this installation are doing. Health and Logs are in this package, and every other
// page is a package below it.
package system

import (
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/backups"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/connection"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/programs"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/running"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/storage"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/updates"
)

// Place returns the System place with its pages in the order of the rail.
func Place() shell.Place {
	return shell.Place{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{
		{
			ID: "health", Title: "Health", Aliases: []string{"doctor", "status", "diagnostics", "checks", "problems", "support report", "memory", "cpu"},
			Targets: []string{"doctor", "system", "debug"}, Areas: []string{"doctor", "status", "debug", "diagnostics"},
			View: func(v shell.Visit) element.Node { return health(v) },
		},
		{
			ID: "logs", Title: "Logs", Aliases: []string{"errors", "records", "telemetry", "metrics", "opentelemetry", "prometheus"},
			Targets: []string{"monitoring", "langfuse"}, Areas: []string{"logging", "monitoring", "langfuse"},
			View: func(v shell.Visit) element.Node { return logs(v) },
		},
		{
			ID: "services", Title: "Services", Aliases: []string{"processes", "background", "running", "daemons", "jobs", "downloads", "stop", "kill"},
			Targets: []string{"jobs"},
			View:    running.View, Count: running.Count,
		},
		{
			ID: "storage", Title: "Storage", Aliases: []string{"space", "sessions", "prune", "clean up", "temporary files", "export", "database", "prompt size"},
			Targets: []string{"autoprune", "disk-cleanup"}, Areas: []string{"disk_cleanup", "sessions.auto_prune", "sessions.retention_days", "sessions.auto_prune_ask_after",
				"sessions.min_interval_hours", "sessions.vacuum_after_prune", "sessions.min_vacuum_interval_days", "sessions.store", "sessions.max_export_messages"},
			View: storage.View, Count: storage.Count,
		},
		{
			ID: "connection", Title: "Connection", Aliases: []string{"remote", "share link", "web client", "browser", "daemon", "background service", "path", "device"},
			Targets: []string{"server", "service", "path", "webapp"}, Areas: []string{"server", "webapp"},
			View: connection.View, Count: connection.Count,
		},
		{
			ID: "programs", Title: "Programs", Aliases: []string{"packages", "install", "dependencies", "python packages"},
			Areas: []string{"packages", "packages_downloads", "packages_path"},
			View:  programs.View,
		},
		{
			ID: "updates", Title: "Updates", Aliases: []string{"upgrade", "version", "channel", "release notes", "restart", "uninstall", "remove icebath"},
			Targets: []string{"update", "uninstall"}, Areas: []string{"updates", "uninstall"},
			View: updates.View, Count: updates.Count,
		},
		{
			ID: "backups", Title: "Backups", Aliases: []string{"archive", "restore", "snapshots", "databases", "import", "claude code", "codex"},
			Targets: []string{"backup", "snapshot", "migrate"}, Areas: []string{"backup", "migrate"},
			View: backups.View,
		},
	}}
}
