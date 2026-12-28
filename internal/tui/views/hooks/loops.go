package hooks

import (
	"context"
	"slices"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The server's names for the two things that can wake a session.
const (
	kindLoop      = "loop"
	kindHeartbeat = "heartbeat"
)

// kindTitle returns the display name for a kind.
func kindTitle(kind string) string {
	if kind == kindHeartbeat {
		return kit.T("Heartbeat")
	}
	return kit.T("Loop")
}

// loopKey identifies a loop or a heartbeat by its session and kind. A session has at most one of each.
func loopKey(l *loopsv1.Loop) string {
	return l.GetSession() + "\x00" + l.GetKind()
}

// useLoops follows a profile's loops and heartbeats.
func useLoops(c *state.Ctx, d desk) kit.Query[*loopsv1.ListResponse] {
	return kit.UseFollow(c, func(ctx context.Context, each func(*loopsv1.ListResponse)) *icebath.Follower {
		return d.env.Client.FollowLoops(ctx, &loopsv1.ListRequest{Profile: d.profile}, each, icebath.FollowOptions{}).Follower
	}, d.profile)
}

// loopsView lists the loops and heartbeats in every session.
var loopsView = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	d := desk{env: env}
	here := kit.UseSession(c)
	listed := useLoops(c, d)
	selected, choose := state.UseState(c, "")
	about := kit.T("Prompts that wake a session. A loop runs on its own schedule, and a heartbeat runs whenever the session is idle.")
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Loop in this chat"), Key: "a", Disabled: here.ID == "", Do: func() { env.Open(kindLoop, "") }},
		{Label: kit.T("Heartbeat in this chat"), Key: "h", Disabled: here.ID == "", Do: func() { env.Open(kindHeartbeat, "") }},
		{Label: kit.T("Settings"), Key: "s", Do: func() { d.settings("loops") }},
		{Label: kit.T("Reload"), Key: "r", Run: func(ctx context.Context) error {
			// If the loops file cannot be read, the followed list only waits. This call returns the reason.
			if _, err := d.loops().List(ctx, &loopsv1.ListRequest{}); err != nil {
				return err
			}
			listed.Reload()
			return nil
		}},
	}}, kit.Load(listed, func(r *loopsv1.ListResponse) element.Node {
		var problem element.Node
		if r.GetProblem() != "" {
			problem = kit.Banner(style.Danger, r.GetProblem())
		}
		open := func(l *loopsv1.Loop, mode string) {
			env.Push(kindTitle(l.GetKind()), loopPage(loopPageProps{desk: d, session: l.GetSession(), kind: l.GetKind(), mode: mode, pushed: true}))
		}
		table := component.Responsive(component.Props{Key: "loops", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*loopsv1.Loop]{
				{Title: kit.T("State"), Width: 10, Text: func(l *loopsv1.Loop) string { return first(loopState(l)) },
					Tone: func(l *loopsv1.Loop) style.Tone { return second(loopState(l)) }},
				{Title: kit.T("Kind"), Width: 10, Text: func(l *loopsv1.Loop) string { return kindTitle(l.GetKind()) }},
				{Title: kit.T("Session"), Width: style.Fr(2), Text: loopSession},
				{Title: kit.T("Prompt"), Width: style.Fr(3), Text: (*loopsv1.Loop).GetPrompt},
				{Title: kit.T("Next run"), Width: 16, Text: func(l *loopsv1.Loop) string { return kit.Short(local(l.GetNext())) }},
			}
			if size.W >= 90 {
				columns = append(columns, kit.Column[*loopsv1.Loop]{Title: kit.T("Runs"), Width: 10, Text: loopRuns})
			}
			return kit.Table(kit.TableProps[*loopsv1.Loop]{
				Label: kit.T("Loops and heartbeats"), Items: r.GetLoops(), Key: loopKey, Selected: state.Bind(selected, choose),
				Filter:  len(r.GetLoops()) > 8,
				Empty:   kit.T("No session has a loop or a heartbeat. Use /loop or /heartbeat in a chat to start."),
				Columns: columns, OnOpen: func(l *loopsv1.Loop) { open(l, modeShow) },
				Actions: func(l *loopsv1.Loop) []kit.Action {
					return loopActions(d, l, func(mode string) { open(l, mode) }, false)
				},
			})
		})

		return component.Col(component.Props{Style: kit.Fill}, problem, table)
	}))
})

// loopSession returns the session title for a loop, or the session ID when there is no title.
func loopSession(l *loopsv1.Loop) string {
	return kit.Or(l.GetTitle(), l.GetSession())
}

// loopRuns returns how often a loop has run, and its limit if it is set.
func loopRuns(l *loopsv1.Loop) string {
	if l.GetTimes() > 0 {
		return kit.T("%d of %d", l.GetRuns(), l.GetTimes())
	}
	return kit.Number(l.GetRuns())
}

// loopState returns a loop's state in words and the tone for it.
func loopState(l *loopsv1.Loop) (string, style.Tone) {
	switch {
	case l.GetRunning():
		return kit.T("Running"), style.Primary
	case l.GetState() == "active" && l.GetDeferred():
		return kit.T("Waiting"), style.Warning
	case l.GetState() == "active":
		return kit.T("Active"), style.Success
	case l.GetState() == "paused":
		return kit.T("Paused"), style.Warning
	case l.GetState() == "done":
		return kit.T("Ended"), style.Neutral
	}
	return kit.Humanize(l.GetState()), style.Neutral
}

// loopActions returns the available actions for a loop or a heartbeat in its current state. The function open shows its page in a mode.
func loopActions(d desk, l *loopsv1.Loop, open func(mode string), page bool) []kit.Action {
	can := func(action string) bool { return slices.Contains(l.GetActions(), action) }
	title := kindTitle(l.GetKind())
	do := func(call func(context.Context, *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error)) func(context.Context) error {
		return func(ctx context.Context) error {
			answer, err := call(ctx, &loopsv1.LoopRequest{Profile: d.profile, Session: l.GetSession(), Kind: l.GetKind()})
			if err == nil {
				d.env.Notify(style.Success, title, answer.GetMessage())
			}
			return err
		}
	}
	client := d.loops()
	resume := kit.T("Resume")
	if l.GetState() == "done" {
		resume = kit.T("Run again")
	}
	return []kit.Action{
		{Label: kit.T("Pause"), Key: "p", Hidden: !can("pause"), Run: do(client.Pause)},
		{Label: resume, Key: "p", Hidden: !can("resume"), Run: do(client.Resume)},
		{Label: kit.T("Stop"), Key: "x", Hidden: !can("stop"), Tone: style.Danger, Confirm: kit.T(
			"Stop it? A run in progress is cancelled. It stays in the list, so you can run it again."), Run: do(client.Stop)},
		{Label: kit.T("Edit"), Key: "e", Do: func() { open(modeEdit) }},
		{Label: kit.T("Folders"), Key: "w", Hidden: !can("writable"), Do: func() { open(modeFolders) }},
		{Label: kit.T("Open the chat"), Key: "o", Hidden: d.env.Session().ID == l.GetSession() && page,
			Do: func() { d.env.OpenSession(l.GetSession(), d.profile) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: !can("remove"), Confirm: kit.T(
			"Remove it from %s? Its prompt and schedule are deleted, and a run in progress is cancelled.", loopSession(l)),
			Run: do(client.Remove)},
	}
}

// loopFacts describes the setup and progress for a loop or a heartbeat.
func loopFacts(l *loopsv1.Loop) []kit.Fact {
	limit := kit.T("None. It runs until you stop it.")
	switch {
	case l.GetTimes() > 0 && l.GetBudget():
		limit = kit.N(l.GetTimes(), "It pauses after %d run because of the limit in the settings.", "It pauses after %d runs because of the limit in the settings.", l.GetTimes())
	case l.GetTimes() > 0:
		limit = kit.N(l.GetTimes(), "It ends after %d run.", "It ends after %d runs.", l.GetTimes())
	}
	if l.GetKind() == kindHeartbeat {
		limit = ""
	}
	waits := ""
	if l.GetDeferred() {
		waits = kit.T("The session is still working on its goal.")
	}
	quiet := ""
	if l.GetQuiet() {
		quiet = kit.T("Only the last reply from each run.")
	}
	last := ""
	if l.GetLast() != nil {
		last = ago(l.GetLast())
	}
	return []kit.Fact{
		{Label: kit.T("Session"), Value: loopSession(l), Hint: l.GetSession()},
		{Label: kit.T("Schedule"), Value: l.GetCadence()},
		{Label: kit.T("Next run"), Value: when(l.GetNext())},
		{Label: kit.T("Reason for waiting"), Value: waits, Tone: style.Warning},
		{Label: kit.T("Last run"), Value: kit.Or(last, kit.T("It has not run yet.")), Hint: when(l.GetLast())},
		{Label: kit.T("Runs so far"), Value: kit.Number(l.GetRuns())},
		{Label: kit.T("Limit"), Value: limit},
		{Label: kit.T("Ends when"), Value: l.GetUntil()},
		{Label: kit.T("Why"), Value: l.GetReason()},
		{Label: kit.T("Sent to its chat app"), Value: quiet},
		{Label: kit.T("May write to"), Value: kit.Or(joinLines(l.GetWritable()), kit.T("The folders that the profile allows for every run."))},
		{Label: kit.T("Set by"), Value: l.GetSetBy()},
		{Label: kit.T("Set"), Value: when(l.GetCreated())},
	}
}

// intervalText returns an interval as editable text, such as 90m or 2h30m. Zero gives an empty string.
func intervalText(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	text := time.Duration(seconds * float64(time.Second)).String()
	for _, zero := range []string{"m0s", "h0m"} {
		if len(text) > len(zero) && text[len(text)-len(zero):] == zero {
			text = text[:len(text)-2]
		}
	}
	return text
}
