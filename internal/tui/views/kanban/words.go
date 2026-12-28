package kanban

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// laneKeys are the task statuses in lane order.
var laneKeys = []string{"triage", "todo", "scheduled", "ready", "running", "blocked", "review", "done", "archived"}

// laneName returns a status's display name.
func laneName(status string) string {
	switch status {
	case "triage":
		return kit.T("Triage")
	case "todo":
		return kit.T("Todo")
	case "scheduled":
		return kit.T("Scheduled")
	case "ready":
		return kit.T("Ready")
	case "running":
		return kit.T("Running")
	case "blocked":
		return kit.T("Blocked")
	case "review":
		return kit.T("Review")
	case "done":
		return kit.T("Done")
	case "archived":
		return kit.T("Archived")
	}
	return kit.Humanize(status)
}

// laneTone returns a status's tone.
func laneTone(status string) style.Tone {
	switch status {
	case "running":
		return style.Primary
	case "blocked":
		return style.Danger
	case "review", "scheduled":
		return style.Warning
	case "done":
		return style.Success
	}
	return style.Neutral
}

// blockName returns the reason why a task is blocked.
func blockName(kind string) string {
	switch kind {
	case "needs_input":
		return kit.T("Waiting for an answer")
	case "dependency":
		return kit.T("Waiting for another task")
	case "capability":
		return kit.T("Needs an agent that can do it")
	case "transient":
		return kit.T("Temporary failure")
	}
	return kit.Humanize(kind)
}

// roleName returns the display name for a task's role in a swarm.
func roleName(role string) string {
	switch role {
	case "swarm_root":
		return kit.T("Swarm root")
	case "swarm_worker":
		return kit.T("Swarm worker")
	case "swarm_verifier":
		return kit.T("Swarm verifier")
	case "swarm_synthesizer":
		return kit.T("Swarm synthesizer")
	}
	return kit.Humanize(role)
}

// outcomes are the ways an attempt can end.
var outcomes = []string{"completed", "blocked", "dependency_wait", "review_requested", "changes_requested", "scheduled", "crashed",
	"timed_out", "stale", "spawn_failed", "rate_limited", "gave_up", "reclaimed", "interrupted"}

// outcome returns an attempt's outcome and its tone. An empty outcome means the attempt is still running.
func outcome(word string) (string, style.Tone) {
	switch word {
	case "", "running":
		return kit.T("In progress"), style.Primary
	case "completed":
		return kit.T("Completed"), style.Success
	case "blocked":
		return kit.T("Blocked"), style.Danger
	case "dependency_wait":
		return kit.T("Waiting for task"), style.Warning
	case "review_requested":
		return kit.T("Sent to review"), style.Success
	case "changes_requested":
		return kit.T("Needs changes"), style.Warning
	case "scheduled":
		return kit.T("Postponed"), style.Warning
	case "crashed":
		return kit.T("Crashed"), style.Danger
	case "timed_out":
		return kit.T("Took too long"), style.Danger
	case "stale":
		return kit.T("Went silent"), style.Danger
	case "spawn_failed":
		return kit.T("Did not start"), style.Danger
	case "rate_limited":
		return kit.T("Rate limited"), style.Warning
	case "gave_up":
		return kit.T("Gave up"), style.Danger
	case "reclaimed":
		return kit.T("Stopped"), style.Warning
	case "interrupted":
		return kit.T("Interrupted"), style.Warning
	}
	return kit.Humanize(word), style.Neutral
}

// severity returns a diagnostic's severity and its tone.
func severity(word string) (string, style.Tone) {
	switch word {
	case "critical":
		return kit.T("Critical"), style.Danger
	case "error":
		return kit.T("Error"), style.Danger
	case "warning":
		return kit.T("Warning"), style.Warning
	}
	return kit.Humanize(word), style.Neutral
}

// modeName returns what a subscription does when something happens to a task.
func modeName(mode string) string {
	switch mode {
	case "notify":
		return kit.T("Notifies")
	case "notify+wake":
		return kit.T("Notifies and wakes the agent")
	case "wake":
		return kit.T("Wakes the agent")
	}
	return kit.Humanize(mode)
}

// first returns the text from a text and tone pair.
func first(words string, _ style.Tone) string { return words }

// second returns the tone from such a pair.
func second(_ string, tone style.Tone) style.Tone { return tone }

// at converts a server timestamp to a time. It returns the zero time if the timestamp is not set.
func at(ts *timestamppb.Timestamp) time.Time {
	if ts == nil {
		return time.Time{}
	}
	return ts.AsTime()
}

// ago returns how long ago a time was, or an empty string if the time is not set.
func ago(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return kit.Ago(ts.AsTime())
}

// when returns the full date and time, or an empty string if the time is not set.
func when(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return kit.When(ts.AsTime())
}

// took returns how long an attempt ran, or how long it has been running so far.
func took(r *kanbanv1.Run) string {
	if r.GetStarted() == nil {
		return ""
	}
	end := time.Now()
	if r.GetEnded() != nil {
		end = r.GetEnded().AsTime()
	}
	return kit.Span(max(end.Sub(r.GetStarted().AsTime()), 0).Round(time.Second))
}

// seconds returns a number of seconds as a duration, or an empty string for zero.
func seconds(n int64) string {
	if n <= 0 {
		return ""
	}
	return kit.Span(time.Duration(n) * time.Second)
}

// count returns a number as text, or an empty string for zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// yes returns "Yes" if on is true, or an empty string otherwise.
func yes(on bool) string {
	if on {
		return kit.T("Yes")
	}
	return ""
}

// model returns the name of a task's model, with its provider.
func model(name, provider string) string {
	if name != "" && provider != "" {
		return kit.T("%s from %s", name, provider)
	}
	return name
}

// lines returns the lines of a text that are not blank.
func lines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// addLine returns a text with a line added, unless the text already has that line.
func addLine(text, line string) string {
	all := lines(text)
	if !slices.Contains(all, line) {
		all = append(all, line)
	}
	return strings.Join(all, "\n")
}

// lengthOf reads a duration that the user typed, such as 90s, 15m, 2h or 1d, and returns it in seconds. Empty text means zero.
func lengthOf(text string) (int64, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return 0, nil
	}
	wrong := errors.New(kit.T("Enter a duration, such as 90s, 15m, 2h or 1d."))
	if days, ok := strings.CutSuffix(text, "d"); ok {
		n, err := strconv.ParseInt(strings.TrimSpace(days), 10, 32)
		if err != nil || n < 0 {
			return 0, wrong
		}
		return n * 24 * 60 * 60, nil
	}
	d, err := time.ParseDuration(strings.ReplaceAll(text, " ", ""))
	if err != nil || d < 0 {
		return 0, wrong
	}
	return int64(d / time.Second), nil
}

// wholeOf reads a whole number that the user typed. Empty text means zero.
func wholeOf(text string) (int32, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		return 0, errors.New(kit.T("Enter a whole number."))
	}
	return int32(n), nil
}

// pretty returns indented JSON. Text that is not JSON is returned unchanged.
func pretty(text string) string {
	var value any
	if json.Unmarshal([]byte(text), &value) != nil {
		return text
	}
	out, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return text
	}
	return string(out)
}

// flat returns a JSON object's fields on one line, such as "Status: ready, From: todo".
func flat(text string) string {
	var fields map[string]any
	if json.Unmarshal([]byte(text), &fields) != nil {
		var plain string
		if json.Unmarshal([]byte(text), &plain) == nil {
			return plain
		}
		return strings.TrimSpace(text)
	}
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names)
	var parts []string
	for _, name := range names {
		value := ""
		switch v := fields[name].(type) {
		case nil:
		case string:
			value = v
		case bool:
			if value = kit.T("No"); v {
				value = kit.T("Yes")
			}
		case []any:
			value = listed(v)
		default:
			raw, _ := json.Marshal(v)
			value = string(raw)
		}
		if value != "" && value != "[]" && value != "{}" {
			parts = append(parts, kit.Humanize(name)+": "+value)
		}
	}
	return strings.Join(parts, ", ")
}

// listed returns a JSON list's items, separated by commas.
func listed(all []any) string {
	items := make([]string, len(all))
	for i, item := range all {
		text, ok := item.(string)
		if !ok {
			raw, _ := json.Marshal(item)
			text = string(raw)
		}
		items[i] = text
	}
	return strings.Join(items, ", ")
}

// scroll stacks its children in the remaining space and scrolls when they need more.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// code shows JSON that can be selected and copied.
func code(text string) element.Node {
	return component.CodeBlock(component.CodeBlockProps{
		Props: component.Props{Style: style.Style{TextWrap: style.WrapWord}}, Code: pretty(text), Language: "json",
	})
}

// prose shows Markdown text that people or the agent wrote.
func prose(text string) element.Node {
	return component.Selectable(component.SelectableProps{}, component.Markdown(component.MarkdownProps{Content: text}))
}
