package kanban

import (
	"slices"
	"strconv"
	"strings"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
)

// place is where the user starts in the view: one of its tabs, or a page about one task or one attempt.
type place struct {
	Page     string                       // pageTabs, or one of the other pages
	Tab      string                       // The view's tab to start on
	Part     string                       // Tab to start on inside Tab, or on a task's page
	Board    string                       // Board to show. Empty means the default board.
	Ref      string                       // Task ID for a page or a tab
	Run      int64                        // Attempt ID for a page
	Filter   *kanbanv1.TasksRequest       // Tasks to show on the board
	Events   *kanbanv1.WatchEventsRequest // Events to show in the events list
	Severity string                       // Lowest severity to show in the board's health
	Draft    draft                        // Initial values for a new task
	All      bool                         // Shows archived boards as well
}

// Pages in the view.
const (
	pageTabs    = ""
	pageTask    = "task"
	pageAttempt = "attempt"
	pageCreate  = "create"
)

// plainOptions are the /kanban options that do not take a value.
var plainOptions = map[string]bool{
	"mine": true, "archived": true, "json": true, "triage": true, "goal": true, "blocked": true, "reclaim": true, "force": true,
	"dry-run": true, "all": true, "archive": true, "use": true, "delete": true, "logs": true, "no-attachments": true,
}

// split cuts a line into words. Quoted text keeps its spaces.
func split(line string) []string {
	var words []string
	var word strings.Builder
	quote, open := rune(0), false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case (r == '"' || r == '\'') && !open:
			quote, open = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if open {
				words = append(words, word.String())
				word.Reset()
				open = false
			}
		default:
			word.WriteRune(r)
			open = true
		}
	}
	if open {
		words = append(words, word.String())
	}
	return words
}

// options separates the /kanban options from the other words. An option that is given more than once keeps all its values.
func options(words []string) (rest []string, given map[string][]string) {
	given = map[string][]string{}
	for i := 0; i < len(words); i++ {
		name, found := strings.CutPrefix(words[i], "--")
		if !found || name == "" {
			rest = append(rest, words[i])
			continue
		}
		name, value, valued := strings.Cut(name, "=")
		if !valued && !plainOptions[name] && i+1 < len(words) {
			i++
			value = words[i]
		}
		given[name] = append(given[name], value)
	}
	return rest, given
}

// parse reads the /kanban argument: a verb and its arguments, or a task ID.
func parse(arg string) place {
	rest, given := options(split(arg))
	one := func(name string) string {
		if all := given[name]; len(all) > 0 {
			return all[len(all)-1]
		}
		return ""
	}
	has := func(name string) bool { return len(given[name]) > 0 }
	verb := ""
	if len(rest) > 0 {
		verb, rest = strings.ToLower(rest[0]), rest[1:]
	}
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	at := place{Tab: tabBoard, Board: one("board")}
	// task returns the page for the task in the first word, or a tab in the view if there is no such word.
	task := func(part, otherwise string) place {
		if first == "" {
			at.Tab = otherwise
			return at
		}
		at.Page, at.Part, at.Ref = pageTask, part, first
		return at
	}
	switch verb {
	case "", "list", "ls", "init", "bulk", "help":
		at.Filter = &kanbanv1.TasksRequest{
			Mine: has("mine"), Archived: has("archived"), Assignee: one("assignee"), Status: one("status"), Tenant: one("tenant"),
			Project: one("project"), Session: one("session"), Sort: one("sort"),
		}
	case "create":
		at.Page = pageCreate
		at.Draft = draft{
			Title: strings.Join(rest, " "), Body: one("body"), Assignee: one("assignee"), Priority: one("priority"),
			Triage: has("triage"), Parents: given["parent"], Skills: strings.Join(given["skill"], "\n"), Project: one("project"),
			Tenant: one("tenant"), Model: one("model"), Provider: one("provider"), Effort: one("effort"), Contract: one("contract"),
			Goal: has("goal"), GoalTurns: one("goal-turns"), Blocked: has("blocked"), Key: one("key"), CreatedBy: one("created-by"),
			Longest: one("max-runtime"), Retries: one("max-retries"), Branch: one("branch"), BodyPath: one("body-file"),
		}
		at.Draft.Kind, at.Draft.Path, _ = strings.Cut(one("workspace"), ":")
	case "swarm":
		at.Tab = tabSwarms
	case "blackboard", "post":
		at.Tab, at.Ref = tabSwarms, first
	case "attach", "attachments":
		return task(partFiles, tabBoard)
	case "link", "unlink":
		return task(partLinks, tabBoard)
	case "comment":
		return task(partComments, tabBoard)
	case "runs":
		return task(partAttempts, tabWorkers)
	case "log":
		return task(partLog, tabWorkers)
	case "context":
		return task(partContext, tabBoard)
	case "home-channels", "home-subscribe", "home-unsubscribe", "subscribe", "subscriptions", "unsubscribe":
		at.Part = keepNotices
		return task(partNotices, tabUpkeep)
	case "run", "inspect", "terminate":
		if n, err := strconv.ParseInt(first, 10, 64); err == nil {
			at.Page, at.Run = pageAttempt, n
			return at
		}
		at.Tab = tabWorkers
	case "workers", "dispatch":
		at.Tab = tabWorkers
	case "stats", "assignees":
		at.Tab, at.Part = tabUpkeep, keepNumbers
	case "diagnostics", "diag", "repair", "gc":
		if first = one("task"); first != "" {
			return task(partOverview, tabUpkeep)
		}
		at.Tab, at.Part, at.Severity = tabUpkeep, keepHealth, strings.ToLower(one("severity"))
	case "workflow", "orchestration":
		at.Tab, at.Part = tabUpkeep, keepPlan
	case "events":
		after, _ := strconv.ParseInt(one("after"), 10, 64)
		var kinds []string
		for _, kind := range strings.Split(one("kinds"), ",") {
			if kind = strings.TrimSpace(kind); kind != "" {
				kinds = append(kinds, kind)
			}
		}
		at.Tab, at.Events = tabEvents, &kanbanv1.WatchEventsRequest{
			Task: first, Assignee: one("assignee"), Tenant: one("tenant"), Kinds: kinds, After: after,
		}
	case "boards":
		at.Tab, at.All = tabBoards, has("all")
		if len(rest) > 1 && slices.Contains([]string{"use", "switch"}, first) {
			at.Tab, at.Board = tabBoard, rest[1]
		}
	case "show", "assign", "reassign", "set-model", "workspace", "reclaim", "claim", "heartbeat", "detach", "complete", "edit", "block",
		"schedule", "unblock", "promote", "request-review", "request-changes", "reopen-review", "reopen", "archive", "delete", "specify",
		"decompose", "estimate":
		return task(partOverview, tabBoard)
	default:
		first = verb
		return task(partOverview, tabBoard)
	}
	return at
}
