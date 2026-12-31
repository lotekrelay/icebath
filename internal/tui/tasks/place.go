// Package tasks is the Tasks place: the board the agent works from, the projects it works in and whether they build, its worktrees, and
// what conversations go on for by themselves. Each page has a file of its own, and the parts they share are in parts.go.
//
// A card waits on a person more often than anything else here does, so what waits and why is the first thing every page shows. Changing
// many cards at once, swarms, archives of whole boards and a board's upkeep are left to the web client.
package tasks

import (
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// Place returns the Tasks place with its pages in the order of the rail.
func Place() shell.Place {
	return shell.Place{ID: "tasks", Title: "Tasks", Letter: "t", Pages: []shell.Page{
		{
			ID: "board", Title: "Board", Aliases: []string{"kanban", "cards", "tasks", "workers", "dispatch", "blocked"},
			Targets: []string{"kanban"}, Areas: []string{"kanban", "kanban_dispatch", "kanban_health",
				"auxiliary.triage_specifier", "auxiliary.kanban_decomposer", "auxiliary.kanban_estimator"},
			View: func(v shell.Visit) element.Node { return board(v) }, Count: blocked,
		},
		{
			ID: "projects", Title: "Projects", Aliases: []string{"folders", "repositories", "build and test", "verify", "recipe"},
			Targets: []string{"project", "verify"}, Areas: []string{"projects", "tools.verify"},
			View: func(v shell.Visit) element.Node { return projects(v) },
		},
		{
			ID: "worktrees", Title: "Worktrees", Aliases: []string{"git", "branches", "checkouts", "archives"},
			Targets: []string{"worktree"}, Areas: []string{"tools.worktrees"},
			View: func(v shell.Visit) element.Node { return worktrees(v) },
		},
		{
			ID: "goals", Title: "Goals", Aliases: []string{"gates", "sub-goals", "goal judge"},
			Targets: []string{"goal"}, Areas: []string{"agent.goals", "auxiliary.goal_judge"},
			View: func(v shell.Visit) element.Node { return goals(v) },
		},
	}}
}
