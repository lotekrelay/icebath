// Package views holds every view the terminal client shows beside the conversation: one for each set of the server's own data that a
// slash command owns. A client action opens a view by that command's name.
package views

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	m "github.com/lotekrelay/matrix"
)

// View groups in display order.
const (
	GroupModels    = "Models"
	GroupAutomate  = "Automation"
	GroupChannels  = "Chat apps"
	GroupExtend    = "Extensions"
	GroupWorkspace = "Workspace"
	GroupSafety    = "Safety"
	GroupSystem    = "System"
	GroupSession   = "Session"
)

// Groups lists every view group in display order.
var Groups = []string{GroupModels, GroupAutomate, GroupChannels, GroupExtend, GroupWorkspace, GroupSafety, GroupSystem, GroupSession}

// Open is what a view gets when it opens.
type Open struct {
	// Name is the name the view was opened by: its target, or one of its other names
	Name string
	// Argument narrows the view to a part of its data: a name, a verb, a key
	Argument string
	// Close closes the view
	Close func()
	// Front says the user sees the view and types in it right now: no other view, dialog or list of commands lies over it. A view
	// that sent the user elsewhere learns that they came back when it turns true again
	Front bool
}

// View is one of the client's views.
type View struct {
	// Target is the name of the slash command that owns the view's data, by which a client action opens it
	Target string
	// Also are other command names that open the same view
	Also []string
	// Title is the view's name, in English
	Title string
	// About describes the view in one line, in English
	About string
	// Group is the group the palette lists the view under
	Group string
	// Words are more words the palette finds the view by
	Words string
	// Dialog shows the view as a dialog over what the window shows, and a view without it fills the window
	Dialog bool
	// Primary marks top-level views shown by default in the navigation rail
	Primary bool
	// Render draws the view
	Render func(Open) m.Node
}

// primaryTargets lists the core top-level views shown in the navigation rail by default.
var primaryTargets = map[string]bool{
	"providers":  true,
	"models":     true,
	"voice":      true,
	"llamacpp":   true,
	"cron":       true,
	"loops":      true,
	"batch":      true,
	"kanban":     true,
	"webhooks":   true,
	"runs":       true,
	"chatapps":   true,
	"pairing":    true,
	"rooms":      true,
	"bots":       true,
	"mcp":        true,
	"skills":     true,
	"extensions": true,
	"hooks":      true,
	"lsp":        true,
	"tools":      true,
	"workspace":  true,
	"projects":   true,
	"worktrees":  true,
	"memory":     true,
	"browser":    true,
	"approvals":  true,
	"security":   true,
	"vault":      true,
	"secrets":    true,
	"sandbox":    true,
	"pause":      true,
	"settings":   true,
	"profiles":   true,
	"server":     true,
	"service":    true,
	"update":     true,
	"backup":     true,
	"doctor":     true,
	"system":     true,
	"logs":       true,
	"storage":    true,
	"insights":   true,
	"history":    true,
	"agents":     true,
}

// every lists each client view once, by group in the order of Groups and by title within a group.
var every = sync.OnceValue(func() []View {
	all := []View{
		modelView(), effortView(), resumeView(), profilesView(), appearanceView(),
		extensionsView(), widgetsView(), toolsView(), petView(), hatchView(),
		providersView(), settingsView(), languageView(),
		programsView(), backupView(), snapshotView(), serverView(), peersView(), monitoringView(), langfuseView(), nemorelayView(),
		agentsView(), queueView(), processesView(), goalsView(), controlView(),
		llamacppView(), imagesView(), videosView(), voiceView(), usageView(), modelsView(),
		rollbackView(), sizeView(), contextView(), insightsView(), storageView(), autopruneView(), historyView(), trajectoryView(),
		aliasView(), quickView(), personalityView(),
		setupView(), migrateView(), serviceView(), pathView(), uninstallView(),
		skillsView(), curatorView(), designView(), memoryView(), journeyView(),
		projectsView(), worktreesView(), workspaceView(), verifyView(), diskCleanupView(),
		cronView(), loopsView(), batchView(), runsView(), servicesView(), webhooksView(), kanbanView(),
		roomsView(), botsView(),
		doctorView(), systemView(), debugView(), logsView(), updateView(), machineView(),
		browserView(), camofoxView(), computerView(), desktopView(), webView(), deviceView(),
		mcpView(), mcpEventsView(), connectionsView(), lspView(), hooksView(),
		chatappsView(), pairingView(), relayView(), meetView(), teamsView(), spotifyView(), slackView(), codexView(), connectorView(),
		approvalsView(), yoloView(), securityView(), guidanceView(), vaultView(), secretsView(), egressView(), sandboxView(), pauseView(),
	}
	for n := range all {
		all[n].Primary = !all[n].Dialog && primaryTargets[all[n].Target]
	}
	slices.SortStableFunc(all, func(a, b View) int {
		return cmp.Or(cmp.Compare(slices.Index(Groups, a.Group), slices.Index(Groups, b.Group)), cmp.Compare(a.Title, b.Title))
	})
	return all
})

// named maps every name that opens a view to the view.
var named = sync.OnceValue(func() map[string]View {
	names := map[string]View{}
	for _, view := range every() {
		names[view.Target] = view
		for _, name := range view.Also {
			names[name] = view
		}
	}
	return names
})

// Find returns the view that target opens.
func Find(target string) (View, bool) {
	view, ok := named()[strings.ToLower(strings.TrimPrefix(target, "/"))]
	return view, ok
}

// All returns every view, by group in the order of Groups and by title within a group.
func All() []View {
	return every()
}

// Saved opens a dialog for a file saved on the server from a session tool result, such as full command output or a generated image.
// message is the tool result's message ID, and path is the file's path in the result.
func Saved(session string, message int64, path string, close func()) m.Node {
	return toolsSaved(toolsSavedProps{session: session, message: message, path: path, close: close})
}
