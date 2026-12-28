package skills

import (
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// file is a changed file in a skill.
type file struct {
	path string
	kind string // One of added, removed, modified, changed or binary
	diff string // Unified diff, or empty if the file is not text
}

// filesView lists the changed files next to the selected file's changes.
var filesView = component.New(func(c *state.Ctx, files []file) element.Node {
	selected, current := useRow(c, files, func(f file) string { return f.path }, "")
	table := kit.Table(kit.TableProps[file]{
		Label: kit.T("Files"), Items: files, Key: func(f file) string { return f.path }, Selected: selected,
		Empty: kit.T("There are no differences."), Filter: len(files) > 12,
		Columns: []kit.Column[file]{
			{Title: kit.T("File"), Width: style.Fr(1), Text: func(f file) string { return f.path }},
			{Title: kit.T("Change"), Width: 10, Text: func(f file) string { return first(fileWords(f.kind)) },
				Tone: func(f file) style.Tone { return second(fileWords(f.kind)) }},
		},
	})
	if len(files) == 0 {
		return table
	}
	return kit.Split("skill-files", 0.4, table, component.Col(component.Props{Key: current.path, Style: kit.Fill}, patch(current)))
})

// patch shows a file's changes.
func patch(f file) element.Node {
	if f.diff == "" {
		return scroll(kit.Strong(f.path), kit.Quiet(kit.T("This file has no text to compare.")))
	}
	return scroll(component.Selectable(component.SelectableProps{},
		component.DiffView(component.DiffViewProps{Patch: f.diff, FileName: f.path})))
}
