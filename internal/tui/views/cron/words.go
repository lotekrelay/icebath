package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// local converts a server time to this computer's time zone. It returns the zero time when at is nil.
func local(at *timestamppb.Timestamp) time.Time {
	if at == nil {
		return time.Time{}
	}
	return at.AsTime().Local()
}

// when formats a time with its date. It returns an empty string when at is nil.
func when(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.When(local(at))
}

// short formats a time for a narrow column: the day and the time of day, or only the date when the time is more than 300 days away.
func short(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	t := local(at)
	day := kit.Language().DayMonth(t)
	if away := time.Until(t).Abs(); away > 300*24*time.Hour {
		return kit.T("%s %d", day, t.Year())
	}
	return kit.T("%s, %s", day, kit.Language().Clock(t))
}

// ago formats a time relative to the current time. It returns an empty string when at is nil.
func ago(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return kit.Ago(local(at))
}

// count returns the text for a tab's badge. It is empty for zero, which hides the badge.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// yes returns "Yes" when on is true, and an empty string otherwise.
func yes(on bool) string {
	if on {
		return kit.T("Yes")
	}
	return ""
}

// seconds formats a duration in seconds as words. It returns an empty string when n is zero.
func seconds(n int64) string {
	if n == 0 {
		return ""
	}
	return kit.Span(time.Duration(n) * time.Second)
}

// progress returns a string that changes whenever a job's run starts or ends or its incident changes. Queries use it to know when to
// fetch run data again.
func progress(jobs ...*cronv1.Job) string {
	var b strings.Builder
	for _, j := range jobs {
		fmt.Fprintf(&b, "%s %t %d %s %s %d;", j.GetId(), j.GetRunning(), j.GetLastRun().GetSeconds(), j.GetLastStatus(),
			j.GetIncident().GetState(), j.GetIncident().GetFailures())
	}
	return b.String()
}

// openIncidents counts the jobs with an open incident.
func openIncidents(jobs []*cronv1.Job) int {
	n := 0
	for _, j := range jobs {
		if j.GetIncident() != nil {
			n++
		}
	}
	return n
}

// can reports whether a job offers an action in its current state.
func can(job *cronv1.Job, action string) bool {
	for _, a := range job.GetActions() {
		if a == action {
			return true
		}
	}
	return false
}

// standing returns the label and tone for a job's state.
func standing(job *cronv1.Job) (string, style.Tone) {
	switch {
	case job.GetRunning():
		return kit.T("Running"), style.Primary
	case job.GetHeldUntil() != nil && job.GetState() == "scheduled":
		return kit.T("Delayed"), style.Warning
	}
	switch job.GetState() {
	case "scheduled":
		return kit.T("Scheduled"), style.Success
	case "paused":
		return kit.T("Paused"), style.Warning
	case "completed":
		return kit.T("Completed"), style.Neutral
	}
	return kit.Humanize(job.GetState()), style.Neutral
}

// outcome returns the label and tone for a run's result.
func outcome(status string) (string, style.Tone) {
	switch status {
	case "":
		return "", style.Neutral
	case "ok":
		return kit.T("Answered"), style.Success
	case "error":
		return kit.T("Failed"), style.Danger
	case "silent":
		return kit.T("Nothing new"), style.Neutral
	case "no_change":
		return kit.T("No change"), style.Neutral
	case "stopped":
		return kit.T("Stopped"), style.Warning
	case "busy":
		return kit.T("Session busy"), style.Warning
	}
	return kit.Humanize(status), style.Neutral
}

// incidentState returns the label and tone for an incident's state.
func incidentState(state string) (string, style.Tone) {
	switch state {
	case "detected":
		return kit.T("Open"), style.Danger
	case "alerted":
		return kit.T("Open, reported"), style.Danger
	case "resolved":
		return kit.T("Resolved"), style.Success
	case "closed":
		return kit.T("Acknowledged"), style.Neutral
	}
	return kit.Humanize(state), style.Neutral
}

// failureKind returns the label for a failure category.
func failureKind(kind string) string {
	switch kind {
	case "rate_limit":
		return kit.T("Rate limit")
	case "quota":
		return kit.T("Quota used up")
	case "timeout":
		return kit.T("Timed out")
	case "auth":
		return kit.T("Sign-in")
	case "delivery":
		return kit.T("Delivery")
	case "undelivered":
		return kit.T("Not delivered")
	case "config":
		return kit.T("Settings")
	case "script":
		return kit.T("Script")
	case "agent":
		return kit.T("Agent")
	case "unknown":
		return kit.T("Other")
	}
	return kit.Humanize(kind)
}

// lengthText formats a number of seconds as editable text, such as 1h30m. It returns an empty string for zero.
func lengthText(n int64) string {
	if n <= 0 {
		return ""
	}
	text := (time.Duration(n) * time.Second).String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

// lengthOf parses a typed duration, such as 90s, 15m, 2h or 1d, and returns it in seconds. Empty text means zero.
func lengthOf(text string) (int64, bool) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return 0, true
	}
	if days, ok := strings.CutSuffix(text, "d"); ok {
		n, err := strconv.ParseInt(strings.TrimSpace(days), 10, 32)
		return n * 24 * 60 * 60, err == nil && n >= 0
	}
	d, err := time.ParseDuration(strings.ReplaceAll(text, " ", ""))
	return int64(d / time.Second), err == nil && d >= 0
}

// useRow keeps a table's selected row as state and returns that row, so that its details can show beside the table. It returns the first
// row until the user selects another row, and also when the selected row is gone.
func useRow[R any](c *state.Ctx, items []R, key func(R) string) (state.Binding[string], *R) {
	selected, choose := state.UseState(c, "")
	for i := range items {
		if key(items[i]) == selected {
			return state.Bind(selected, choose), &items[i]
		}
	}
	if len(items) == 0 {
		return state.Bind("", choose), nil
	}
	return state.Bind("", choose), &items[0]
}

// scroll stacks children in the remaining space and scrolls when they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// told confirms a change with a toast. If the server sent notices, the toast is a warning that includes them.
func told(env *kit.Env, title string, notices []string) {
	if len(notices) > 0 {
		env.Notify(style.Warning, title, strings.Join(notices, " "))
		return
	}
	env.Done(title)
}
