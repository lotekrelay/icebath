// Package storage is the Storage page of the System place: what takes the space, whether the store of conversations is in order, and what
// can go.
//
//   - store.go says what the store holds, and tasks.go looks after it.
//   - filter.go is the form for a filter of conversations, and prune.go deletes the ones that fit.
//   - save.go saves conversations as files and brings an export back. adopt.go imports the conversations of another program.
//   - files.go holds the temporary files of the agent.
//   - prompt.go says how large the system prompt is, and looks after the stored ones.
//
// The settings of all of it are the last tab, which settingsform draws.
package storage

import (
	"strings"

	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// View draws the Storage page.
func View(v shell.Visit) element.Node { return page(v) }

// Count puts the temporary files that wait for the person's word on the page's row of the rail.
func Count(c *state.Ctx) shell.Count {
	now, _ := link.Live(c, followFiles).Value()
	return shell.Count{N: int(now.GetAskCount())}
}

var page = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "store")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
			return
		}
		show(tab(v))
	})
	return ui.Parts("Storage", state.Bind(at, show),
		ui.Part{ID: "store", Label: "Conversations", Content: storePart()},
		ui.Part{ID: "prune", Label: "Prune", Content: prunePart()},
		ui.Part{ID: "save", Label: "Exports", Content: savePart()},
		ui.Part{ID: "import", Label: "Import", Content: adoptPart()},
		ui.Part{ID: "files", Label: "Temporary files", Content: filesPart()},
		ui.Part{ID: "prompt", Label: "Prompt", Content: promptPart()},
		settingsform.Part("storage", v))
})

// tab returns the tab that shows what the page was opened for: a slash command with its first word.
func tab(v shell.Visit) string {
	word, _, _ := strings.Cut(v.Argument, " ")
	switch {
	case v.Target == "autoprune":
		return "prune"
	case v.Target == "disk-cleanup":
		return "files"
	}
	switch word {
	case "delete":
		return "prune"
	case "export", "restore":
		return "save"
	case "import":
		return "import"
	case "refresh", "prompts":
		return "prompt"
	}
	return "store"
}

// counted says how many of something there are: one for exactly one, and otherwise many with its %d.
func counted[I int | int32 | int64](words *lang.Language, n I, one, many string) string {
	return words.N(int64(n), one, strings.Replace(many, "%d", "%s", 1), words.Number(int64(n)))
}

// clean returns text without control characters and marks that turn the direction of writing, and keeps its lines.
func clean(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(archive.Clean(line))
	}
	return strings.Join(lines, "\n")
}

// dialog shows a form over the page. Its body mounts as it opens.
func dialog(title string, wide int, open bool, close func(), body element.Node) element.Node {
	if !open {
		return nil
	}
	return ui.Dialog(component.DialogProps{Title: title, Width: style.Clamp(40, style.Full-6, style.Cells(wide)), MaxHeight: style.Full - 2,
		Open: state.Bind(true, func(bool) { close() })}, body)
}

// part is a line of a list of sizes.
type part struct {
	name, about string
	size        float64
	shown       string
}

// shares shows sizes under each other, each with a bar that compares it with the largest.
func shares(all ...part) element.Node {
	largest := 1.0
	for _, p := range all {
		largest = max(largest, p.size)
	}
	rows := make([]element.Node, len(all))
	for i, p := range all {
		rows[i] = component.Row(component.Props{Key: p.name + "/" + p.about, Gap: 2, FlexShrink: style.Off},
			component.Text(p.name, ui.Line, style.Style{Width: style.Clamp(12, style.Pct(30), 30), FlexShrink: style.Off}),
			component.Progress(component.ProgressProps{Value: p.size, Max: largest, Width: style.Clamp(6, style.Pct(18), 24), FlexShrink: style.Off}),
			component.Text(p.shown, ui.Line, style.Style{Width: 9, FlexShrink: style.Off, TextAlign: style.End}),
			ui.Quiet(p.about, ui.Line, ui.Fill))
	}
	return component.Col(component.Props{FlexShrink: style.Off, MinWidth: style.Zero}, rows...)
}

// group is a heading with what stands under it.
func group(title string, body ...element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: style.Off, MinWidth: style.Zero}, append([]element.Node{ui.Heading(title)}, body...)...)
}

// scroll is a pane that scrolls, with a gap between its groups.
func scroll(label string, body ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Label: label, Style: ui.Fill}, component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, body...))
}

// standing says in a word how far an action is, which changes as it starts and as it ends.
func standing[P, S any](d link.Doing[P, S]) string {
	if d.Pending() {
		return "running"
	}
	out, over := d.Outcome()
	if over && out.Text() == "" {
		return "over"
	}
	return out.Text()
}

type revealed struct {
	standing string
	body     element.Node
}

// reveal scrolls what an action says into view as the action starts and as it ends, in a pane that is longer than the window.
var reveal = component.New(func(c *state.Ctx, p revealed) element.Node {
	at, was := state.UseRef[*element.Host](c, nil), state.UseRef(c, p.standing)
	state.UseEffect(c, func() state.Cleanup {
		if was.Current != p.standing && p.standing != "" {
			at.Current.ScrollIntoView(style.AlignAuto)
		}
		was.Current = p.standing
		return nil
	}, state.On(p.standing))
	if p.standing == "" {
		return nil
	}
	return component.Col(component.Props{Ref: at, Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, p.body)
})
