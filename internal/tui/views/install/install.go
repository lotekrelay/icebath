// Package install has the views for managing the icebath installation on the server's computer: the background service that runs the
// server, the services inside the server, updates, the uninstall and first-run setup.
package install

import (
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// View IDs, which are also the targets that the server's slash commands ask a client to open.
const (
	serviceID   = "service"
	servicesID  = "services"
	updateID    = "update"
	uninstallID = "uninstall"
	setupID     = "setup"
)

// Views returns this package's views.
func Views() []kit.View {
	group := kit.T("System")
	return []kit.View{
		{
			ID: setupID, Title: kit.T("Setup"), Group: group,
			About:    kit.T("Take the first steps, such as choosing a language and a model, and check that they work"),
			Keywords: []string{"first run", "onboarding", "wizard", "blank slate", "reset settings", "welcome"},
			Render:   func(arg string) element.Node { return setupView(arg) },
		},
		{
			ID: serviceID, Title: kit.T("Background service"), Group: group,
			About:    kit.T("Keep the icebath server running on its computer, even while no client is open"),
			Keywords: []string{"daemon", "systemd", "launchd", "boot", "ticket", "restart", "install"},
			Render:   func(arg string) element.Node { return serviceView(arg) },
		},
		{
			ID: servicesID, Title: kit.T("Services"), Group: group,
			About:    kit.T("See the server's background services and the processes it runs for profiles"),
			Keywords: []string{"runner", "process", "unit", "health", "restart"},
			Render:   func(arg string) element.Node { return servicesView(arg) },
		},
		{
			ID: updateID, Title: kit.T("Updates"), Group: group,
			About:    kit.T("Check for a newer icebath, install it, and see what earlier updates did"),
			Keywords: []string{"upgrade", "version", "release", "channel", "restart", "fleet"},
			Render:   func(arg string) element.Node { return updateView(arg) },
		},
		{
			ID: uninstallID, Title: kit.T("Uninstall"), Group: group,
			About:    kit.T("Remove icebath or profile data from the server's computer"),
			Keywords: []string{"remove", "delete", "purge"},
			Render:   func(arg string) element.Node { return uninstallView(arg) },
		},
	}
}
