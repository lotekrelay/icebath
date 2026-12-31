package updates

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// result is how an update can end, in the word the list shows.
type result struct {
	state ui.State
	word  string
	tone  link.Tone
	said  string // The sentence for an outcome the receipt gives no reason for.
}

var results = map[string]result{
	"running":     {ui.Working, "running", link.Note, "The update still runs."},
	"success":     {ui.Good, "updated", link.Good, "The update is done."},
	"partial":     {ui.Attention, "updated, steps left", link.Warned, "The new version is installed, and something is left to do."},
	"failed":      {ui.Failed, "failed", link.Broke, "The update failed. The server did not say why."},
	"refused":     {ui.Failed, "refused", link.Broke, "The server refused the update. It did not say why."},
	"interrupted": {ui.Failed, "interrupted", link.Broke, "The update stopped before it ended."},
	"held":        {ui.Attention, "held back", link.Warned, "The update was held back."},
	"current":     {ui.Good, "nothing newer", link.Note, "The newest version was installed already."},
}

func resultOf(r *updatev1.Receipt) result {
	if known, ok := results[r.GetOutcome()]; ok {
		return known
	}
	return result{ui.Attention, cmp.Or(r.GetOutcome(), "unknown"), link.Warned, "The update ended as " + cmp.Or(r.GetOutcome(), "unknown") + "."}
}

// ended is the outcome of an update from its receipt.
func ended(r *updatev1.Receipt) link.Outcome {
	is := resultOf(r)
	out := link.Outcome{Tone: is.tone, Said: cmp.Or(safetext.CleanText(r.GetReason()), is.said)}
	if to := r.GetTo().GetShown(); to != "" && (r.GetOutcome() == "success" || r.GetOutcome() == "partial") {
		out.Said = strings.TrimSpace("icebath " + to + " is installed. " + safetext.CleanText(r.GetReason()))
	}
	var left []string
	for _, f := range slices.Concat(r.GetActions(), r.GetFollowups()) {
		left = append(left, sentences(f))
	}
	out.Next = strings.Join(left, "\n")
	return out
}

func sentences(f *updatev1.Followup) string {
	return safetext.CleanText(strings.TrimSpace(f.GetReason() + " " + f.GetRetry()))
}

// entitled names an update by where it led.
func entitled(r *updatev1.Receipt) string {
	if to := cmp.Or(r.GetTo().GetShown(), r.GetTarget()); to != "" {
		return "Update to " + to
	}
	return "Update " + r.GetId()
}

type pastProps struct {
	shared
	missing element.Node // Why an update the page was opened for cannot show.
}

// past lists the updates that ran, the newest first.
var past = component.New(func(c *state.Ctx, p pastProps) element.Node {
	nav, words := state.Use(c, shell.Current), link.Words(c)
	return ui.Page(nil, p.missing, ui.Outcome(p.settle), ui.Outcome(p.restart), ui.Show(p.history, func(all []*updatev1.Receipt) element.Node {
		return ui.Browse(ui.Browser[*updatev1.Receipt]{Label: "Updates", Items: all, Key: (*updatev1.Receipt).GetId,
			Row: func(r *updatev1.Receipt) ui.Row {
				is := resultOf(r)
				return ui.Row{State: is.state, Name: entitled(r), About: words.Ago(since(r.GetStarted())), Status: is.word}
			},
			Text:     func(r *updatev1.Receipt) string { return r.GetId() + " " + r.GetReason() },
			Commands: func(r *updatev1.Receipt) []ui.Command { return p.repairs(nav, r) },
			Detail:   func(r *updatev1.Receipt) element.Node { return detail(words, r) },
			Empty: ui.Empty("No updates yet", "Each update leaves a receipt here: what it installed, what it did step by step, and what is left to do.",
				ui.Do("Look for a newer version", "c", p.look, struct{}{})),
		})
	}))
})

// repairs are the commands that lead on from an update that left something to do.
func (s shared) repairs(nav shell.Nav, r *updatev1.Receipt) []ui.Command {
	var all []ui.Command
	if len(r.GetFollowups()) > 0 || r.GetOutcome() == "interrupted" || r.GetOutcome() == "running" {
		all = append(all, ui.Do("Finish it", "f", s.settle, struct{}{}))
	}
	if slices.ContainsFunc(slices.Concat(r.GetActions(), r.GetFollowups()), func(f *updatev1.Followup) bool { return f.GetStep() == "restart" }) {
		all = append(all, ui.Do("Restart the servers", "o", s.restart, struct{}{}))
	}
	if r.GetBackupSnapshot() != "" || r.GetBackupArchive() != "" {
		if _, ok := nav.Registry().Target("backup"); ok {
			all = append(all, ui.Can("Open the backups", "b", func() { nav.Open("backup", "") }))
		}
	}
	return all
}

func since(at *timestamppb.Timestamp) time.Duration { return time.Since(at.AsTime()) }

func build(b *updatev1.Build) string { return cmp.Or(b.GetLine(), b.GetShown()) }

// detail shows a receipt whole: how the update ended and why, what is left to do, and then each step.
func detail(words *lang.Language, r *updatev1.Receipt) element.Node {
	is := resultOf(r)
	parts := []element.Node{}
	add := func(title string, facts ...ui.Fact) {
		if len(facts) > 0 {
			parts = append(parts, component.Col(component.Props{FlexShrink: style.Off}, ui.Heading(title), ui.Sheet(facts...)))
		}
	}
	parts = append(parts, ui.Status(is.state, cmp.Or(safetext.CleanText(r.GetReason()), is.said)))
	var left []ui.Fact
	for _, f := range r.GetActions() {
		left = append(left, ui.Fact{Label: named(f.GetStep()), Value: safetext.CleanText(f.GetReason()), State: ui.Attention, Notes: noted(f.GetRetry())})
	}
	for _, f := range r.GetFollowups() {
		left = append(left, ui.Fact{Label: named(f.GetStep()), Value: safetext.CleanText(f.GetReason()), State: ui.Attention, Notes: noted(f.GetRetry())})
	}
	add("Left to do", left...)

	var facts []ui.Fact
	fact := func(label, value string, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: value, Notes: notes})
		}
	}
	fact("From", build(r.GetFrom()))
	fact("To", cmp.Or(build(r.GetTo()), r.GetTarget()))
	fact("Channel", r.GetChannel())
	fact("How", map[string]string{"release": "A published release", "checkout": "Built from the source checkout"}[r.GetRoute()])
	fact("Verified", r.GetChecked())
	fact("Asked for by", map[string]string{"client": "An icebath window", "slash": "/update in a chat", "chat": "A chat app", "service": "The server itself"}[r.GetBy()])
	fact("Started", words.When(r.GetStarted().AsTime().Local()))
	if r.GetFinished() != nil {
		fact("Took", words.Span(r.GetFinished().AsTime().Sub(r.GetStarted().AsTime()).Round(time.Second)))
	}
	if r.GetCompleted() != nil {
		fact("First ran", words.When(r.GetCompleted().AsTime().Local()))
	}
	fact("Backup before it", cmp.Or(r.GetBackupSnapshot(), r.GetBackupArchive()))
	if r.GetBackupSnapshot() != "" {
		fact("Backup archive", r.GetBackupArchive())
	}
	for _, problem := range r.GetBackupProblems() {
		facts = append(facts, ui.Fact{Label: "Backup problem", Value: safetext.CleanText(problem), State: ui.Attention})
	}
	fact("ID", r.GetId())
	add("About it", facts...)

	var steps []ui.Fact
	for _, s := range r.GetSteps() {
		f := ui.Fact{Label: named(s.GetName()), Value: cmp.Or(safetext.CleanText(s.GetDetail()), "Done"), State: ui.Good}
		if !s.GetOk() {
			f.State = ui.Failed
		}
		steps = append(steps, f)
	}
	add("Steps", steps...)
	var processes []ui.Fact
	for _, p := range r.GetProcesses() {
		processes = append(processes, ui.Fact{Label: fmt.Sprintf("Process %d", p.GetPid()), Value: cmp.Or(p.GetOutcome(), p.GetAnswer(), "No answer"),
			Notes: noted(strings.Join(slices.DeleteFunc([]string{purpose(p.GetPurpose()), p.GetSupervisor()}, func(s string) bool { return s == "" }), ", "))})
	}
	add("Other icebath processes", processes...)
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

// named writes the name of a step as a label.
func named(step string) string {
	step = strings.ReplaceAll(step, "_", " ")
	if step == "" {
		return "Step"
	}
	return strings.ToUpper(step[:1]) + step[1:]
}

func noted(text string) []string {
	if text == "" {
		return nil
	}
	return []string{safetext.CleanText(text)}
}

func purpose(p string) string {
	return cmp.Or(map[string]string{"server": "icebath server", "embedded": "icebath inside another program"}[p], p)
}
