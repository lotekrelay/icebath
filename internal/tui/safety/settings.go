package safety

import (
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// settings is the ID of the last tab of each page.
const settings = settingsform.ID

// asked reports whether a page was opened for one of its settings.
func asked(v shell.Visit) bool { return settingsform.Asked(v) }

// settingsPart is the Settings tab of a page. The server says which changes take a protection away, and the form asks first with its words.
func settingsPart(page string, v shell.Visit) ui.Part { return settingsform.Part(page, v) }
