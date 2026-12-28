// Package programs has the views for the tools on the server's computer: the programs and Python packages that icebath installs and
// runs, the language servers that check the code the agent writes, project verification, and single command lines.
package programs

import (
	"strings"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	tools := kit.T("Tools")
	return []kit.View{
		{
			ID: "programs", Title: kit.T("Programs"), Group: tools,
			About:    kit.T("The programs and Python packages that icebath installs and runs"),
			Keywords: []string{"package", "install", "update", "python", "node", "version", "pin", "download", "environment"},
			Render:   func(arg string) element.Node { return root(arg) },
		},
		{
			ID: "lsp", Title: kit.T("Language servers"), Group: tools,
			About:    kit.T("The programs that check the code the agent writes"),
			Keywords: []string{"lsp", "diagnostics", "lint", "gopls", "pyright", "typescript"},
			Render:   func(arg string) element.Node { return servers(arg) },
		},
		{
			ID: "verify", Title: kit.T("Verify the project"), Group: tools,
			About:    kit.T("Build, test and start the project in a folder"),
			Keywords: []string{"build", "test", "start", "check", "recipe"},
			Render:   func(arg string) element.Node { return verify(arg) },
		},
		{
			ID: "shell", Title: kit.T("Command line"), Group: tools,
			About:    kit.T("Run a command on the server's computer without asking the agent"),
			Keywords: []string{"terminal", "bash", "command", "run", "zsh", "powershell"},
			Render:   func(arg string) element.Node { return shell(arg) },
		},
	}
}

// changes counts the runs that have ended in this program. Every component that shows programs fetches them again when it changes.
var changes = state.NewStore(0)

// changed signals that the programs on the server's computer may have changed.
func changed() {
	changes.Update(func(n int) int { return n + 1 })
}

// useChanges calls reload after every run that ends in this program. The previous answer stays visible until the new one arrives.
func useChanges(c *state.Ctx, reload func()) {
	count := state.Use(c, changes)
	seen := state.UseRef(c, count)
	state.UseEffect(c, func() state.Cleanup {
		if seen.Current != count {
			seen.Current = count
			reload()
		}
		return nil
	}, state.On(count))
}

// desk is the context shared by all parts of the program view.
type desk struct {
	env     *kit.Env
	profile string // The profile given in the view's argument. Empty means the window's profile.
}

// client returns a client for the package service.
func (d desk) client() packagesv1connect.PackageServiceClient {
	return packagesv1connect.NewPackageServiceClient(d.env.Conn())
}

// place is the user's current location in the program view.
type place struct {
	Profile string   // The profile given in the argument after an @
	Page    string   // The open page. Empty means that the tabs are shown.
	Tab     string   // The initial tab
	Ref     string   // The program's name, or the path to the log
	Names   []string // Programs to show in the tab, or the command to look up
	Now     bool     // Asks the server right away, because the argument requested it
}

// Pages in the program view.
const (
	pageProgram = "program"
	pageLog     = "log"
)

// Tabs in the program view.
const (
	tabPrograms  = "programs"
	tabUpdates   = "updates"
	tabHistory   = "history"
	tabFiles     = "files"
	tabCommands  = "commands"
	tabVariables = "variables"
)

// parse reads the argument to /programs: a verb and its operands, or a program name.
func parse(arg string) place {
	profile, words := aim(arg)
	at := place{Profile: profile, Tab: tabPrograms}
	if len(words) == 0 {
		return at
	}
	rest := words[1:]
	program := func() place {
		if len(rest) > 0 {
			at.Page, at.Ref = pageProgram, rest[0]
		}
		return at
	}
	tab := func(id string) place {
		at.Tab, at.Names, at.Now = id, rest, true
		return at
	}
	switch strings.ToLower(words[0]) {
	case "list", "ls", "clean", "environment":
		return at
	case "show", "install", "remove", "uninstall", "check", "repair", "update", "upgrade", "pin", "reset":
		return program()
	case "updates":
		return tab(tabUpdates)
	case "history", "runs":
		return tab(tabHistory)
	case "verify":
		return tab(tabFiles)
	case "resolve", "which":
		return tab(tabCommands)
	case "env", "variables":
		return tab(tabVariables)
	case "log":
		at.Page, at.Ref = pageLog, strings.Join(rest, " ")
		return at
	}
	rest = words
	return program()
}

// root is the program view. It shows the tabs, or the page requested in its argument.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at, goTo := state.UseState(c, parse(arg))
	d := desk{env: env, profile: at.Profile}
	listed := useList(c, d)

	home := func() { goTo(place{Profile: at.Profile, Tab: tabPrograms}) }
	back := kit.Action{Label: kit.T("All programs"), Key: "b", Do: home}
	switch at.Page {
	case pageProgram:
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, programPage(programProps{desk: d, name: at.Ref}))
	case pageLog:
		content := lastLog(d)
		if at.Ref != "" {
			content = logPage(logProps{desk: d, path: at.Ref})
		}
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, content)
	}
	names := func(tab string) []string {
		if at.Tab == tab {
			return at.Names
		}
		return nil
	}
	return kit.Body(kit.BodyProps{}, profileNote(at.Profile), kit.Load(listed, func(r *packagesv1.ListResponse) element.Node {
		all := r.GetPrograms()
		return kit.Tabs(at.Tab,
			kit.Tab{ID: tabPrograms, Label: kit.T("Programs"), Content: listTab(listProps{desk: d, programs: all, reload: listed.Reload})},
			kit.Tab{ID: tabUpdates, Label: kit.T("Updates"), Content: updatesTab(updatesProps{
				desk: d, programs: all, names: names(tabUpdates), now: at.Now && at.Tab == tabUpdates,
			})},
			kit.Tab{ID: tabHistory, Label: kit.T("History"), Content: historyTab(d)},
			kit.Tab{ID: tabFiles, Label: kit.T("Files"), Content: filesTab(filesProps{desk: d, now: at.Now && at.Tab == tabFiles})},
			kit.Tab{ID: tabCommands, Label: kit.T("Commands"), Content: commandsTab(commandsProps{
				desk: d, programs: all, words: names(tabCommands),
			})},
			kit.Tab{ID: tabVariables, Label: kit.T("Variables"), Content: variables(variablesProps{desk: d, names: names(tabVariables)})},
		)
	}))
})
