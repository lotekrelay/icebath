package programs

import (
	"cmp"
	"strings"
	"time"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func since(at *timestamppb.Timestamp) time.Duration { return time.Since(at.AsTime()) }

// verbs are the verbs of the kinds of run.
var verbs = map[packagesv1.Kind]string{packagesv1.Kind_KIND_INSTALL: install, packagesv1.Kind_KIND_REMOVE: remove, packagesv1.Kind_KIND_CHECK: check,
	packagesv1.Kind_KIND_UPDATE: update, packagesv1.Kind_KIND_PIN: pin, packagesv1.Kind_KIND_CLEAN: clean}

// record lists what the runs of this profile did, the newest first.
var record = component.New(func(c *state.Ctx, s shared) element.Node {
	reading, read := state.UseState(c, "")
	var dialog element.Node
	if reading != "" {
		dialog = logDialog(logProps{path: reading, close: func() { read("") }})
	}
	return ui.Page(nil, s.panel, ui.Show(s.history, func(all []*packagesv1.Run) element.Node {
		return ui.Browse(ui.Browser[*packagesv1.Run]{Label: "Runs", Items: all, Key: func(r *packagesv1.Run) string { return r.GetStarted().AsTime().String() + r.GetKind().String() },
			Row: func(r *packagesv1.Run) ui.Row {
				at, _ := stands(r)
				return ui.Row{State: at, Name: called(r), About: trouble(r), Status: s.words.Ago(since(r.GetStarted()))}
			},
			Text: func(r *packagesv1.Run) string { return strings.Join(r.GetNames(), " ") },
			Commands: func(r *packagesv1.Run) []ui.Command {
				var commands []ui.Command
				for _, step := range r.GetSteps() {
					if step.GetLog() != "" {
						key := ""
						if len(commands) == 0 {
							key = "l"
						}
						commands = append(commands, ui.Can("Log of "+step.GetName(), key, func() { read(step.GetLog()) }))
					}
				}
				return commands
			},
			Detail: func(r *packagesv1.Run) element.Node { return account(s.words, r) },
			Empty: ui.Empty("No runs yet", "What installs, checks, updates and removals did shows here, with the log of each failure.",
				ui.Do("Check every program", "shift+c", s.run, work{verb: check})),
		})
	}), dialog)
})

// stands says how a run went, with the word for it. A run that neither ended nor runs was cut short.
func stands(r *packagesv1.Run) (ui.State, string) {
	switch {
	case r.GetRunning():
		return ui.Working, "It runs now"
	case r.GetFinished() == nil:
		return ui.Attention, "Cut short, because its server stopped. The steps say how far it got"
	case !r.GetOk():
		return ui.Failed, "Failed"
	case len(r.GetWarnings()) > 0:
		return ui.Attention, "Done, with warnings"
	}
	return ui.Good, "Done"
}

func called(r *packagesv1.Run) string {
	verb := map[string]string{install: "Install", remove: "Remove", check: "Check", update: "Update", pin: "Pin", clean: "Clean up"}[verbs[r.GetKind()]]
	what := strings.Join(r.GetNames(), ", ")
	if what == "" && verbs[r.GetKind()] != clean {
		what = "every program"
	}
	return strings.TrimSpace(cmp.Or(verb, "Run") + " " + what)
}

// trouble is the first thing that went wrong in a run, or what it did when nothing did.
func trouble(r *packagesv1.Run) string {
	if r.GetRefusal() != "" {
		return safetext.CleanText(r.GetRefusal())
	}
	did := ""
	for _, step := range r.GetSteps() {
		if !step.GetOk() {
			return reason(step)
		}
		did = reason(step)
	}
	if len(r.GetWarnings()) > 0 {
		return safetext.CleanText(r.GetWarnings()[0])
	}
	return did
}

func account(words *lang.Language, r *packagesv1.Run) element.Node {
	at, word := stands(r)
	facts := []ui.Fact{{Label: "Outcome", Value: word, State: at}, {Label: "Started", Value: words.When(r.GetStarted().AsTime().Local())}}
	if r.GetFinished() != nil {
		facts = append(facts, ui.Fact{Label: "Took", Value: words.Span(r.GetFinished().AsTime().Sub(r.GetStarted().AsTime()).Round(time.Second / 10))})
	}
	if r.GetRefusal() != "" {
		facts = append(facts, ui.Fact{Label: "Refused", Value: safetext.CleanText(r.GetRefusal()), State: ui.Failed})
	}
	for _, warning := range r.GetWarnings() {
		facts = append(facts, ui.Fact{Label: "Warning", Value: safetext.CleanText(warning), State: ui.Attention})
	}
	var steps []ui.Fact
	for _, step := range r.GetSteps() {
		f := ui.Fact{Label: step.GetName(), Value: cmp.Or(reason(step), "Done"), State: ui.Good}
		if !step.GetOk() {
			f.State = ui.Failed
		}
		steps = append(steps, f)
	}
	var did element.Node = ui.Quiet("It recorded no steps.")
	if len(steps) > 0 {
		did = component.Col(component.Props{}, ui.Heading("Steps"), ui.Sheet(steps...))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Sheet(facts...), did)
}
