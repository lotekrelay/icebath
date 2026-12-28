package memory

import (
	"context"
	"strconv"
	"strings"

	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// fileChange describes how a file has changed since a checkpoint.
type fileChange struct {
	path    string // Path relative to the project folder
	was     string // Path at the checkpoint, if the file was renamed
	made    bool   // The file did not exist at the checkpoint
	gone    bool   // The file existed at the checkpoint and is deleted
	added   int    // Lines added
	removed int    // Lines removed
	patch   string // The file's part of the diff
}

// said returns a word for the change, such as "Renamed".
func (f fileChange) said() string {
	switch {
	case f.made:
		return kit.T("New")
	case f.gone:
		return kit.T("Deleted")
	case f.was != "":
		return kit.T("Renamed")
	}
	return kit.T("Changed")
}

// undone describes how a restore changes the file. The text follows the file's path.
func (f fileChange) undone() string {
	switch {
	case f.made:
		return kit.T("is deleted")
	case f.gone:
		return kit.T("is restored")
	case f.was != "":
		return kit.T("is renamed back to %s", f.was)
	}
	return kit.T("returns to its earlier version")
}

// filesOf splits a diff into its files. The server sends each line's kind, so file content that looks like a header is not mistaken
// for a header.
func filesOf(r *checkpointsv1.DiffResponse) []fileChange {
	lines := r.GetLines()
	if len(lines) == 0 {
		// A diff without changed lines, for example for binary or empty files, only has headers, and the server does not send their kinds.
		for _, l := range strings.Split(strings.TrimRight(r.GetDiff(), "\n"), "\n") {
			lines = append(lines, &toolsv1.DiffLine{Kind: toolsv1.DiffLineKind_DIFF_LINE_KIND_HEADER, Text: l})
		}
	}
	var all []fileChange
	var patch strings.Builder
	end := func() {
		if len(all) > 0 {
			all[len(all)-1].patch = patch.String()
		}
		patch.Reset()
	}
	for _, l := range lines {
		text := l.GetText()
		header := l.GetKind() == toolsv1.DiffLineKind_DIFF_LINE_KIND_HEADER
		if names, ok := strings.CutPrefix(text, "diff --git "); header && ok {
			end()
			all = append(all, fileChange{path: samePath(names)})
		}
		if len(all) == 0 {
			continue
		}
		patch.WriteString(text + "\n")
		f := &all[len(all)-1]
		switch l.GetKind() {
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_ADDED:
			f.added++
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_REMOVED:
			f.removed++
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_HEADER:
			f.header(text)
		}
	}
	end()
	return all
}

// header reads a header line, which comes before the file's changed lines.
func (f *fileChange) header(text string) {
	switch {
	case strings.HasPrefix(text, "new file mode"):
		f.made = true
	case strings.HasPrefix(text, "deleted file mode"):
		f.gone = true
	case strings.HasPrefix(text, "rename from "):
		f.was = plainPath(strings.TrimPrefix(text, "rename from "))
	case strings.HasPrefix(text, "rename to "):
		f.path = plainPath(strings.TrimPrefix(text, "rename to "))
	case strings.HasPrefix(text, "--- "), strings.HasPrefix(text, "+++ "):
		if path := plainPath(text[4:]); path != "/dev/null" {
			f.path = sideless(path)
		}
	}
}

// plainPath returns a diff path without the quotes and escapes that Git adds to paths with unusual characters.
func plainPath(s string) string {
	s = strings.TrimSuffix(s, "\t")
	if strings.HasPrefix(s, `"`) {
		if plain, err := strconv.Unquote(s); err == nil {
			return plain
		}
	}
	return s
}

// sideless returns a diff path without its "a/" or "b/" prefix.
func sideless(path string) string {
	if len(path) > 2 && path[1] == '/' {
		return path[2:]
	}
	return path
}

// samePath returns the path from a file's first header line, which repeats the same path twice. A renamed file has separate header
// lines for its two paths.
func samePath(names string) string {
	if len(names) < 3 {
		return names
	}
	half := (len(names) - 1) / 2
	return sideless(plainPath(names[:half]))
}

// openDiff opens a page with the changes since a checkpoint. A nil point means the oldest checkpoint.
func openDiff(env *kit.Env, of project, point *checkpointsv1.Checkpoint) {
	title := kit.T("All changes")
	if point != nil {
		title = kit.T("Changes since %s", point.GetShort())
	}
	env.Push(title, diffPage(diffProps{of: of, point: point}))
}

// diffProps are the props of diffPage.
type diffProps struct {
	of    project
	point *checkpointsv1.Checkpoint // Nil means the oldest checkpoint
}

// useDiff loads the changes since a checkpoint.
func useDiff(c *state.Ctx, of project, point *checkpointsv1.Checkpoint) kit.Query[*checkpointsv1.DiffResponse] {
	env := kit.Use(c)
	return kit.UseQuery(c, func(ctx context.Context) (*checkpointsv1.DiffResponse, error) {
		return checkpoints(env).Diff(ctx, &checkpointsv1.DiffRequest{SessionId: of.session, Profile: of.profile, Checkpoint: point.GetHash()})
	}, of.session, point.GetHash())
}

// diffPage lists the files that have changed since a checkpoint and shows the selected file's changes.
var diffPage = component.New(func(c *state.Ctx, props diffProps) element.Node {
	env := kit.Use(c)
	changes := useDiff(c, props.of, props.point)
	selected, choose := state.UseState(c, "")
	side, setSide := state.UseState(c, false)
	files := state.UseMemo(c, func() []fileChange { return filesOf(changes.Value) }, state.On(changes.Value))

	// When the page compares with the oldest checkpoint, the answer has that checkpoint's hash.
	point := props.point
	if point == nil && changes.Value.GetHash() != "" {
		hash := changes.Value.GetHash()
		point = &checkpointsv1.Checkpoint{Hash: hash, Short: hash[:min(8, len(hash))], Reason: kit.T("the oldest checkpoint")}
	}
	of := props.of
	of.changed = func() {
		changes.Reload()
		props.of.changed()
	}
	about := kit.T("All changes in %s since its oldest checkpoint.", of.folder)
	if props.point != nil {
		about = kit.T("All changes in %s since checkpoint %s.", of.folder, pointName(props.point))
	}
	return kit.Body(kit.BodyProps{About: about, Group: kit.T("Changes"), Actions: []kit.Action{
		{Label: kit.T("Restore all files"), Key: "b", Tone: style.Danger, Disabled: point == nil || len(files) == 0,
			Do: func() { askRestore(env, of, point, "") }},
		{Label: kit.T("Side by side"), Key: "w", Do: func() { setSide(!side) }},
		{Label: kit.T("Reload"), Key: "r", Do: changes.Reload},
	}},
		kit.Load(changes, func(r *checkpointsv1.DiffResponse) element.Node {
			if len(files) == 0 {
				return kit.Banner(style.Success, kit.T("Nothing has changed since this checkpoint."))
			}
			shown := files[0]
			for _, f := range files {
				if f.path == selected {
					shown = f
				}
			}
			return kit.Split("changes", 0.36,
				kit.Table(kit.TableProps[fileChange]{
					Label: kit.T("Files"), Items: files, Key: func(f fileChange) string { return f.path }, Selected: state.Bind(selected, choose),
					Columns: []kit.Column[fileChange]{
						{Title: kit.T("File"), Width: style.Fr(1), Text: func(f fileChange) string { return f.path }},
						{Title: kit.T("Change"), Width: 9, Quiet: true, Text: fileChange.said},
						{Title: "+", Width: 5, Align: style.End, Text: func(f fileChange) string { return some(int32(f.added), "+") },
							Tone: func(fileChange) style.Tone { return style.Success }},
						{Title: "-", Width: 5, Align: style.End, Text: func(f fileChange) string { return some(int32(f.removed), "-") },
							Tone: func(fileChange) style.Tone { return style.Danger }},
					},
					Actions: func(f fileChange) []kit.Action {
						return []kit.Action{{Label: kit.T("Restore this file"), Key: "f", Tone: style.Danger, Disabled: point == nil,
							Do: func() { askRestore(env, of, point, kit.Or(f.was, f.path)) }}}
					},
				}),
				fileDiff(shown, side),
			)
		}),
	)
})

// fileDiff shows a file's changes.
func fileDiff(f fileChange, side bool) element.Node {
	if f.added == 0 && f.removed == 0 {
		return kit.Empty(kit.T("%s is empty or is not text, so there are no lines to show.", f.path)).(*element.Element).Key(f.path)
	}
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Key: f.path, Style: kit.Fill}},
		component.DiffView(component.DiffViewProps{Patch: f.patch, Split: side, SplitMinWidth: 60, WordDiff: true, FileName: f.path}))
}
