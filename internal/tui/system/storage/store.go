package storage

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// journalKey is the setting that names the journal mode of the store.
const journalKey = "sessions.sqlite.journal_mode"

// indexEvery is how often the page reads the store again while its search index is rebuilt, which nothing announces.
const indexEvery = 2 * time.Second

// entry is a row of the Conversations tab: a fact about the store, or a task that looks after it.
type entry struct {
	key, group  string
	name, about string
	state       ui.State
	word        string
	task        int // The task that does something about it, -1 for none.
	detail      element.Node
}

// storePart says what the store holds, what it costs and whether it is in order, and looks after it. The tasks stay in reach when the
// store cannot be read, which is when a person needs them most.
var storePart = component.View(func(c *state.Ctx) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	here := state.Use(c, state.Use(c, link.Current).Server())
	form, open := state.UseState(c, -1)
	chosen, choose := state.UseState(c, map[int]work{})
	stats := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.StatsResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Stats(ctx, &sessionsv1.StatsRequest{})
	}).On(c, link.TopicSessions)
	now, read := stats.Value()
	every := time.Duration(0)
	if now.GetIndexing() != nil {
		every = indexEvery
	}
	state.UseInterval(c, every, stats.Reload)

	runs, busy := make([]link.Doing[work, said], len(tasks)), false
	for i, t := range tasks {
		runs[i] = useTask(c, t, stats.Reload)
		busy = busy || runs[i].Pending()
	}

	var items []entry
	switch {
	case read && stats.Phase() != link.Broken:
		items = facts(words, now)
	case stats.Err() != nil:
		items = []entry{{key: "broken", group: inStore, name: "The store cannot be read", state: ui.Failed, word: "failed", task: checking,
			detail: component.Text(clean(link.Sentence(stats.Err())), ui.Prose)}}
	default:
		items = []entry{{key: "loading", group: inStore, name: "Reading the store", state: ui.Working, word: "loading", task: -1}}
	}
	for i, t := range tasks {
		at, word := t.row(runs[i])
		items = append(items, entry{key: "task " + strconv.Itoa(i), group: t.group, name: t.name, about: t.about, state: at, word: word, task: i,
			detail: component.Text(t.why, ui.Prose)})
	}
	pageCommands := []ui.Command{}
	if _, ok := nav.Registry().Area(autoKey); ok {
		pageCommands = append(pageCommands, ui.Can("Settings", "i", func() { nav.Setting(autoKey) }))
	}
	list := ui.Browse(ui.Browser[entry]{Label: "Store and upkeep", Items: items, Page: pageCommands,
		Key: func(e entry) string { return e.key }, Group: func(e entry) string { return e.group },
		Row: func(e entry) ui.Row { return ui.Row{State: e.state, Name: e.name, About: e.about, Status: e.word} },
		Detail: func(e entry) element.Node {
			var ended, ran element.Node
			if e.task >= 0 {
				ended, ran = result(runs[e.task]), progress(runs[e.task])
			}
			return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, ended, e.detail, ran)
		},
		Commands: func(e entry) []ui.Command {
			if e.task < 0 {
				return nil
			}
			all := tasks[e.task].commands(runs[e.task], busy && !runs[e.task].Pending(), func() { open(e.task) })
			// The store goes back to the mode its setting names when it opens the next time.
			if _, ok := nav.Registry().Area(journalKey); ok && tasks[e.task].kind == sessionsv1.Task_TASK_JOURNAL_MODE {
				all = append(all, ui.Can("Its setting", "s", func() { nav.Setting(journalKey) }))
			}
			return all
		}})
	var ask element.Node
	if form >= 0 {
		value, kept := chosen[form]
		if !kept {
			value = tasks[form].usual()
			if value.kind == sessionsv1.Task_TASK_RECOVER {
				value.path = now.GetPath()
			}
			if value.kind == sessionsv1.Task_TASK_JOURNAL_MODE {
				value.mode = strings.ToLower(now.GetJournalMode())
			}
		}
		ask = dialog(tasks[form].name, 78, true, func() { open(-1) }, optionsForm(optionsProps{task: tasks[form], remote: here.Remote(),
			value: state.Bind(value, func(next work) {
				all := map[int]work{form: next}
				for i, w := range chosen {
					if i != form {
						all[i] = w
					}
				}
				choose(all)
			}),
			run: func(w work) {
				if w.kind == sessionsv1.Task_TASK_RECOVER {
					w.look = w.look || strings.TrimSpace(w.output) == ""
				}
				open(-1)
				runs[form].Run(w)
			}}))
	}
	return ui.Page([]element.Node{summary(words, now, read)}, list, ask)
})

// The tasks that facts lead to.
var compacting, rebuilding, checking = placed(sessionsv1.Task_TASK_OPTIMIZE, false), placed(sessionsv1.Task_TASK_OPTIMIZE_STORAGE, false), placed(sessionsv1.Task_TASK_REPAIR, true)

func placed(kind sessionsv1.Task, check bool) int {
	for i, t := range tasks {
		if t.kind == kind && t.check == check {
			return i
		}
	}
	return -1
}

// summary is the tab's one line: how much there is and what it takes.
func summary(words *lang.Language, s *sessionsv1.StatsResponse, read bool) element.Node {
	if !read {
		return nil
	}
	return ui.Quiet(counted(words, int(s.GetSessions()), "One conversation", "%d conversations") + ", " + counted(words, int(s.GetMessages()), "one message", "%d messages") +
		" in profile " + s.GetProfile() + ". The store takes " + words.Size(float64(s.GetBytes())) + ".")
}

// facts puts the store into rows, leaving out what the server could not read.
func facts(words *lang.Language, s *sessionsv1.StatsResponse) []entry {
	whole := storeSheet(words, s)
	sources := make([]part, len(s.GetSources()))
	for i, from := range s.GetSources() {
		sources[i] = part{name: archive.Clean(cmp.Or(from.GetSource(), "unknown")), size: float64(from.GetSessions()), shown: words.Number(from.GetSessions())}
	}
	var from element.Node = ui.Quiet("There are none in this profile.")
	if len(sources) > 0 {
		from = group("Where they come from", shares(sources...))
	}
	all := []entry{{key: "conversations", group: inStore, name: "Conversations", about: counted(words, int(s.GetMessages()), "One message", "%d messages"),
		word: words.Number(s.GetSessions()), task: -1, detail: component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, from,
			ui.Sheet(ui.Fact{Label: "Profile", Value: s.GetProfile()}, ui.Fact{Label: "Exports go to", Value: archive.Clean(s.GetExports()), Notes: []string{"On the server's computer."}}))},
		{key: "size", group: inStore, name: "Database", about: archive.Clean(s.GetPath()), word: words.Size(float64(s.GetBytes())), task: compacting, detail: whole}}
	if free, share, ok := freed(s); ok {
		at := ui.Plain
		if share >= wasteful {
			at = ui.Attention
		}
		all = append(all, entry{key: "free", group: inStore, name: "Free space in the file", about: "Compacting gives it back", state: at,
			word: words.Size(free), task: compacting, detail: whole})
	}
	index := entry{key: "index", group: inStore, name: "Search index", state: ui.Good, word: "complete", task: rebuilding, detail: whole}
	switch {
	case s.GetIndexing() != nil:
		index.state, index.word = ui.Working, strconv.Itoa(int(s.GetIndexing().GetPercent()))+"% rebuilt"
	case s.GetSearchTablesUnknown():
		index.state, index.word = ui.Attention, "could not be read"
	case s.GetRebuild().GetPending() || s.GetSearchTeardownPending():
		index.state, index.word = ui.Attention, "unfinished"
	case len(s.GetSearchTables()) == 0:
		index.state, index.word = ui.Attention, "missing"
	}
	health := entry{key: "health", group: inStore, name: "Health", state: ui.Good, word: "in order", task: checking, detail: whole}
	if h := s.GetHealth(); damaged(h) {
		health.state, health.word, health.about = ui.Failed, cmp.Or(h.GetDetail(), h.GetStatus()), "Check it, then repair it"
	}
	return append(all, index, health)
}

// wasteful is the share of free space in the file from which compacting is worth it, which is also when the server compacts by itself.
const wasteful = 0.25

func damaged(h *sessionsv1.Probe) bool {
	return h.GetStatus() != "" && h.GetStatus() != "ok" || h.GetState() == "corrupt"
}

// freed returns the free space inside the database file and its share of the file, false when the server could not read it.
func freed(s *sessionsv1.StatsResponse) (bytes, share float64, ok bool) {
	if s.FreelistCount == nil || s.PageSize == nil || s.GetPageCount() == 0 {
		return 0, 0, false
	}
	return float64(s.GetFreelistCount() * s.GetPageSize()), float64(s.GetFreelistCount()) / float64(s.GetPageCount()), true
}

// storeSheet describes the database behind the store.
func storeSheet(words *lang.Language, s *sessionsv1.StatsResponse) element.Node {
	size := ui.Fact{Label: "Size", Value: words.Size(float64(s.GetBytes())), Notes: []string{"Every profile keeps its conversations in it."}}
	if s.LogicalSizeBytes != nil {
		size.Rows = append(size.Rows, ui.Fact{Label: "Database", Value: words.Size(float64(s.GetLogicalSizeBytes()))})
	}
	if s.WalSizeBytes != nil {
		size.Rows = append(size.Rows, ui.Fact{Label: "Log beside it", Value: words.Size(float64(s.GetWalSizeBytes()))})
	}
	if free, share, ok := freed(s); ok {
		size.Rows = append(size.Rows, ui.Fact{Label: "Free inside", Value: words.Size(free) + ", " + strconv.Itoa(int(share*100)) + "% of it"})
	}
	all := []ui.Fact{size, {Label: "File", Value: archive.Clean(s.GetPath())},
		{Label: "Journal", Value: map[string]string{"wal": "Write-ahead log", "delete": "Deleted after each change"}[strings.ToLower(s.GetJournalMode())]}}
	if all[2].Value == "" {
		all[2].Value = cmp.Or(s.GetJournalMode(), "Unknown")
	}
	index := ui.Fact{Label: "Search index", Value: "Complete", State: ui.Good}
	switch i, r := s.GetIndexing(), s.GetRebuild(); {
	case i != nil:
		index.State, index.Value = ui.Working, words.Number(i.GetIndexed())+" of "+counted(words, int(i.GetTotal()), "one message", "%d messages")
		index.Notes = []string{"Search works while it is rebuilt and may miss older messages."}
	case s.GetSearchTablesUnknown():
		index.State, index.Value = ui.Attention, "The server could not read it"
	case r.GetPending():
		index.State, index.Value, index.Notes = ui.Attention, "A rebuild was interrupted", []string{"Rebuild the search index to finish it."}
		if r.GetDeferral() != "" {
			index.Notes = append(index.Notes, "It waits because another process has the store open.")
		}
	case s.GetSearchTeardownPending():
		index.State, index.Value, index.Notes = ui.Attention, "The one before it still takes space", []string{"Rebuild the search index to clear it."}
	case len(s.GetSearchTables()) == 0:
		index.State, index.Value, index.Notes = ui.Attention, "Missing", []string{"Rebuild the search index."}
	}
	health := ui.Fact{Label: "Health", Value: "It opens and reads well", State: ui.Good}
	if h := s.GetHealth(); damaged(h) {
		health.State, health.Value, health.Notes = ui.Failed, cmp.Or(h.GetDetail(), h.GetStatus()), []string{"Check the database, then repair it."}
	}
	all = append(all, index, health)
	if can := s.GetCapabilities(); can != nil {
		var lacks []string
		for _, ability := range []struct {
			has  bool
			name string
		}{{can.GetFullText(), "searching words"}, {can.GetSubstring(), "searching parts of words"}, {can.GetCrossProcess(), "several icebath processes at once"},
			{can.GetReopen(), "keeping conversations after a restart"}, {can.GetAdmin(), "the upkeep below"}} {
			if !ability.has {
				lacks = append(lacks, ability.name)
			}
		}
		if len(lacks) > 0 {
			all = append(all, ui.Fact{Label: "It cannot do", Value: words.List(lacks...), State: ui.Attention})
		}
	}
	return ui.Sheet(all...)
}
