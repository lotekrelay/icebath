// Package storage has the views for managing a profile's stored sessions: the session store with its exports, imports and repairs, the
// cleanup of old sessions, session usage and costs, and the trajectories saved for training.
package storage

import (
	"strings"

	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	group := kit.T("Sessions")
	return []kit.View{
		{
			ID: "storage", Title: kit.T("Session storage"), Group: group,
			About:    kit.T("Export, import and repair stored sessions"),
			Keywords: []string{"export", "import", "restore", "save", "repair", "optimize", "database", "disk", "discard", "lost", "adopt"},
			Render:   renderStorage,
		},
		{
			ID: "insights", Title: kit.T("Insights"), Group: group,
			About:    kit.T("Usage and activity in recent sessions"),
			Keywords: []string{"statistics", "activity", "models", "tools", "skills", "recap", "inventory"},
			Render:   renderInsights,
		},
		{
			ID: "autoprune", Title: kit.T("Pruning"), Group: group,
			About:    kit.T("Delete or archive old sessions, by hand and at startup"),
			Keywords: []string{"cleanup", "clean up", "delete", "archive", "retention", "old", "disk"},
			Render:   renderPruning,
		},
		{
			ID: "usage", Title: kit.T("Usage"), Group: group,
			About:    kit.T("Session tokens and costs by day, model and provider"),
			Keywords: []string{"cost", "tokens", "limits", "spent", "money", "analytics"},
			Render:   renderUsage,
		},
		{
			ID: "trajectory", Title: kit.T("Trajectories"), Group: group,
			About:    kit.T("Save, upload and compress sessions for training"),
			Keywords: []string{"trajectories", "training", "dataset", "compress", "fine-tuning"},
			Render:   renderTrajectories,
		},
	}
}

// Tabs in the storage view.
const (
	partStats     = "stats"
	partExport    = "export"
	partImport    = "import"
	partUpkeep    = "upkeep"
	partPrompts   = "prompts"
	partInterrupt = "interrupted"
)

// storing is the storage view's state. It outlives the components, so the view looks the same when the user returns from a page on top
// of it.
type storing struct {
	profile string               // Profile to show. Empty means the window's profile.
	tab     *state.Store[string] // Tab that is open
	task    *state.Store[string] // Selected upkeep task
	saving  *saving              // Export form's state
	coming  *coming              // Import tab's state
	prompts *prompting           // System prompts tab's state
	lost    *losing              // Interrupted turns tab's state
	start   *starting            // Work to do once when the view opens
}

// starting is work to do once when a view opens because the view's argument requested it.
type starting struct {
	run  func(env *kit.Env)
	done bool
}

// useStart does the work requested by the view's argument, once.
func useStart(c *state.Ctx, s *starting) {
	env := kit.Use(c)
	state.UseEffect(c, func() state.Cleanup {
		if s != nil && s.run != nil && !s.done {
			s.done = true
			s.run(env)
		}
		return nil
	}, state.OnMount)
}

// renderStorage returns the storage view for "[@profile] [verb ...]", the same argument that /storage takes. The delete and archive
// verbs open the pruning view instead.
func renderStorage(arg string) element.Node {
	profile, rest := splitProfile(arg)
	given := parse(rest, "upload", "output", "format", "set", "report", "scratch", "batch", "idle", "title", "source", "folder", "recent",
		"after", "before", "model", "provider", "branch", "ended", "user", "chat", "kind", "messages", "tokens", "calls", "cost", "zone")
	s := &storing{
		profile: profile, tab: state.NewStore(partStats), task: state.NewStore(""), saving: newSaving(profile), coming: newComing(),
		prompts: newPrompting(), lost: newLosing(), start: &starting{},
	}
	verb := given.word(0)
	upkeepOf := map[string]string{
		"optimize": "optimize", "rebuild": "rebuild", "check": "repair", "repair": "repair", "rescue": "recover", "journal": "journal",
		"markers": "markers", "retitle": "retitle", "empty": "sweep",
	}
	switch verb {
	case "delete", "archive":
		return pruning(newPruning(profile, verb, given))
	case "export":
		s.tab.Set(partExport)
		s.saving.fill(given)
	case "import", "restore":
		s.tab.Set(partImport)
		s.start.run = func(env *kit.Env) { s.coming.begin(env, s.profile, verb, given.word(1)) }
	case "refresh", "prompts":
		s.tab.Set(partPrompts)
		if named := given.word(1); named != "apply" {
			s.prompts.session.Set(named)
		}
	case "lost", "discard":
		s.tab.Set(partInterrupt)
		s.lost.session.Set(given.word(1))
	default:
		if task, ok := upkeepOf[verb]; ok {
			s.tab.Set(partUpkeep)
			s.task.Set(task)
		}
	}
	return storage(s)
}

// storage is the session store's view.
func storage(s *storing) *element.Element {
	return element.New(func(c *state.Ctx, s *storing) element.Node {
		useStart(c, s.start)
		return kit.Body(kit.BodyProps{},
			aboutProfile(s.profile),
			tabs(tabsProps{at: s.tab, all: []kit.Tab{
				{ID: partStats, Label: kit.T("Overview"), Content: overview(s)},
				{ID: partExport, Label: kit.T("Export"), Content: exporting(s.saving)},
				{ID: partImport, Label: kit.T("Import"), Content: importing(importingProps{profile: s.profile, at: s.coming})},
				{ID: partUpkeep, Label: kit.T("Upkeep"), Content: upkeep(upkeepProps{profile: s.profile, selected: s.task})},
				{ID: partPrompts, Label: kit.T("System prompts"), Content: promptsPart(promptsProps{profile: s.profile, at: s.prompts})},
				{ID: partInterrupt, Label: kit.T("Interrupted"), Content: lostPart(lostProps{profile: s.profile, at: s.lost})},
			}}),
		)
	}, s)
}

// asked is a view's argument, split into words and options.
type asked struct {
	words   []string
	options map[string][]string
}

// word returns the word at index i, or an empty string when there are fewer words.
func (a asked) word(i int) string {
	if i < len(a.words) {
		if i == 0 {
			return strings.ToLower(a.words[0])
		}
		return a.words[i]
	}
	return ""
}

// has reports whether an option is set.
func (a asked) has(name string) bool {
	return len(a.options[name]) > 0
}

// value returns an option's last value.
func (a asked) value(name string) string {
	if all := a.options[name]; len(all) > 0 {
		return strings.TrimSpace(all[len(all)-1])
	}
	return ""
}

// conditionsOf returns the filter conditions among the options, keyed by the server's condition names, or nil when no condition is set.
func (a asked) conditionsOf() map[string]string {
	var out map[string]string
	for _, name := range strings.Fields("idle title source folder recent after before model provider branch ended user chat kind messages " +
		"tokens calls cost archived pinned running") {
		if !a.has(name) {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = kit.Or(a.value(name), "true")
	}
	return out
}
