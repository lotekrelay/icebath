package archive

import (
	"cmp"
	"strconv"
	"strings"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Show draws a move: how far it is with a button that stops it, and then how it ended with everything it reported. It draws nothing
// before the first run.
func Show[P any](words *lang.Language, d link.Doing[P, State]) element.Node {
	now := d.State()
	if !d.Pending() {
		if _, over := d.Outcome(); !over {
			return nil
		}
		said, report := ui.Outcome(d), Report(now.Done)
		if said == nil && report == nil {
			return nil
		}
		return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, said, report)
	}
	if now.Done != nil || now.Saved != nil {
		now = State{} // This is how the run before ended. The new one has said nothing so far.
	}
	value, known, count := 0.0, false, ""
	switch {
	case now.Total > 0:
		value, known, count = float64(now.Files)/float64(now.Total), true, words.Number(now.Files)+" of "+words.N(now.Total, "one file", "%d files", now.Total)
	case now.Of > 0:
		value, known, count = float64(now.Bytes)/float64(now.Of), true, words.Size(float64(now.Bytes))+" of "+words.Size(float64(now.Of))
	case now.Bytes > 0:
		count = words.Size(float64(now.Bytes))
	}
	const most = 5
	var lines []element.Node
	for _, l := range now.Lines[max(0, len(now.Lines)-most):] {
		lines = append(lines, component.Row(component.Props{Gap: 1}, ui.Mark(l.State), ui.Quiet(l.Text, ui.Line)))
	}
	doing := cmp.Or(now.Doing, "Waiting")
	return component.Col(component.Props{FlexShrink: style.Off, Role: "group", Label: doing},
		component.Row(component.Props{Gap: 2, AlignItems: style.Center}, ui.Status(ui.Working, doing), ui.Quiet(count, ui.Line), ui.Button(ui.Can("Stop", "", d.Cancel), false)),
		component.Progress(component.ProgressProps{Value: min(value, 1), Indeterminate: !known, ShowPercent: known, Style: style.Style{MaxWidth: 60}}),
		component.Col(component.Props{}, lines...))
}

// Report draws what a backup operation reported at its end, one group for each kind of thing, and nothing for nil or when all went well.
// Everything a restore did in another way than the backup says is in it.
func Report(end *backupv1.Done) element.Node {
	if end == nil {
		return nil
	}
	var parts []element.Node
	group := func(title string, state ui.State, lines ...string) {
		if len(lines) == 0 {
			return
		}
		rows := []element.Node{ui.Heading(title)}
		for _, line := range lines {
			rows = append(rows, ui.Status(state, Clean(line)))
		}
		parts = append(parts, component.Col(component.Props{Key: strconv.Itoa(len(parts)), FlexShrink: style.Off}, rows...))
	}
	if !end.GetUntrusted() {
		group("Problems", ui.Failed, end.GetProblems()...)
	}
	for _, d := range end.GetDamage() {
		state, line := ui.Failed, d.GetProblem()
		switch {
		case d.GetRestored() != "":
			state, line = ui.Good, "It was damaged, and is restored from the snapshot "+d.GetRestored()+"."
		case d.GetFailure() != "":
			line += " It could not be repaired: " + d.GetFailure()
		case d.GetCopy() != "":
			line += " The snapshot " + d.GetCopy() + " holds a good copy."
		default:
			line += " No snapshot holds a good copy."
		}
		group(strings.TrimSpace(cmp.Or(d.GetTitle(), Clean(d.GetPath()))+" "+d.GetProfile()), state, line)
	}
	group("Holds less than before", ui.Attention, end.GetFewer()...)
	parked := make([]string, len(end.GetParked()))
	for i, p := range end.GetParked() {
		parked[i] = p.GetSaid()
	}
	group(cmp.Or(end.GetStaging(), "Put aside"), ui.Attention, parked...)
	var kept []string
	for _, k := range end.GetKept() {
		if k.GetHow() == "local" {
			kept = append(kept, k.GetMember())
		}
	}
	group("Left as they were on this computer", ui.Plain, kept...)
	if end.GetRelinked() != "" {
		group("Links", ui.Attention, end.GetRelinked())
	}
	group("Older archives removed to keep to the limit", ui.Plain, end.GetPruned()...)
	if end.GetUndo() != "" {
		group("Undo", ui.Plain, "What was there before is in the snapshot "+end.GetUndo()+". Restore that snapshot to go back.")
	}
	if len(parts) == 0 {
		return nil
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}
