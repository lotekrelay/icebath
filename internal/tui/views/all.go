// Package views collects all of the client's views. Each area has its own package.
package views

import (
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/agents"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/backup"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/bots"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/browser"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/chatapps"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/core"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/cron"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/extensions"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/health"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/hooks"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/install"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/kanban"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/localmodels"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/mcp"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/memory"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/model"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/network"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/pause"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/pets"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/profiles"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/programs"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/projects"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/providers"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/references"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/rooms"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/runs"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/secrets"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/security"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/sessions"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/settings"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/skills"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/storage"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/voice"
)

// All returns the client's views in the order the palette shows them.
func All() []kit.View {
	var all []kit.View
	for _, views := range [][]kit.View{
		sessions.Views(),
		storage.Views(),
		agents.Views(),
		model.Views(),
		providers.Views(),
		memory.Views(),
		references.Views(),
		settings.Views(),
		profiles.Views(),
		cron.Views(),
		runs.Views(),
		hooks.Views(),
		kanban.Views(),
		chatapps.Views(),
		bots.Views(),
		rooms.Views(),
		voice.Views(),
		localmodels.Views(),
		extensions.Views(),
		skills.Views(),
		mcp.Views(),
		projects.Views(),
		browser.Views(),
		programs.Views(),
		pause.Views(),
		security.Views(),
		secrets.Views(),
		health.Views(),
		install.Views(),
		backup.Views(),
		network.Views(),
		pets.Views(),
		core.Views(),
	} {
		all = append(all, views...)
	}
	return all
}
