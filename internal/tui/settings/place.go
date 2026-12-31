// Package settings is the Settings place: the settings no other page edits, profiles, voice, languages, and the files behind them. Each
// page has a file of its own. What draws and edits a setting is the package settingsform.
package settings

import (
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// Place returns the Settings place with its pages in the order of the rail.
func Place() shell.Place {
	return shell.Place{ID: "settings", Title: "Settings", Letter: "e", Pages: []shell.Page{
		{
			ID: "general", Title: "General", Aliases: []string{"preferences", "options", "configuration", "config.yaml", "environment", "variables", "translations"},
			Targets: []string{"settings", "language"}, Areas: []string{"*"},
			View: func(v shell.Visit) element.Node { return general(v) },
		},
		{
			ID: "profiles", Title: "Profiles", Aliases: []string{"persona", "soul", "distribution", "launcher", "start profile"},
			Areas: []string{"profiles"},
			View:  func(v shell.Visit) element.Node { return profiles(v) },
		},
		{
			ID: "voice", Title: "Voice", Aliases: []string{"speech", "microphone", "speaker", "wake word", "text to speech", "speech to text"},
			Targets: []string{"speech.tts", "speech.stt", "speech.live", "speech.wake"}, Areas: []string{"voice", "stt", "tts", "wake_word"},
			View: func(v shell.Visit) element.Node { return voice(v) },
		},
		{
			ID: "agent", Title: "Agent", Aliases: []string{"reasoning", "helper models", "subagents", "prompt"},
			Areas: []string{"agent", "auxiliary", "delegation"},
			View:  func(v shell.Visit) element.Node { return settingsform.Tab("agent", v) },
		},
		{
			ID: "startup", Title: "Startup", Aliases: []string{"start", "exit", "restart", "battery"},
			Areas: []string{"launch", "lifecycle", "power"},
			View:  func(v shell.Visit) element.Node { return settingsform.Tab("startup", v) },
		},
		{
			ID: "network", Title: "Network", Aliases: []string{"api", "editors", "timeouts", "connections", "proxy"},
			Areas: []string{"network", "api", "acp", "transports"},
			View:  func(v shell.Visit) element.Node { return settingsform.Tab("network", v) },
		},
		{
			ID: "setup", Title: "Setup", Aliases: []string{"first run", "start over", "reset the settings"},
			View: func(v shell.Visit) element.Node { return firstRun(v) },
		},
	}}
}
