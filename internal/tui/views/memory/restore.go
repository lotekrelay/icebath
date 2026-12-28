package memory

import (
	"context"
	"strings"

	"github.com/google/uuid"

	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// askRestore asks whether to restore files to a checkpoint and lists the effect on each file. An empty file means all files.
func askRestore(env *kit.Env, of project, point *checkpointsv1.Checkpoint, file string) {
	env.Dialog(kit.Dialog{Title: kit.T("Restore files"), Tone: style.Danger, Width: 84, Body: func(shut func()) element.Node {
		return restoreForm(restoreProps{of: of, point: point, file: file, shut: shut})
	}})
}

// restoreProps are the props of restoreForm.
type restoreProps struct {
	of    project
	point *checkpointsv1.Checkpoint
	file  string // File to restore. Empty means all files.
	shut  func()
}

// restoreForm asks for confirmation before a restore.
var restoreForm = component.New(func(c *state.Ctx, props restoreProps) element.Node {
	env := kit.Use(c)
	changes := useDiff(c, props.of, props.point)
	all, setAll := state.UseState(c, false)
	sent := useSending(c)
	var lines []element.Node
	for _, f := range filesOf(changes.Value) {
		if props.file != "" && f.was == props.file {
			// Restoring a renamed file under its old name brings the old file back and leaves the new file in place.
			f = fileChange{path: f.was, gone: true}
		}
		if props.file == "" || f.path == props.file {
			lines = append(lines, component.Text(kit.T("%s %s", f.path, f.undone())))
		}
	}
	question := kit.T("Restore all files in %s to checkpoint %s?", props.of.folder, pointText(props.point))
	if props.file != "" {
		question = kit.T("Restore %s to checkpoint %s? All later changes to it are lost, including your own.",
			props.file, pointText(props.point))
	}
	var listed, also element.Node
	switch {
	case changes.Err != nil:
		listed = kit.Banner(style.Danger, kit.Said(changes.Err))
	case !changes.Loaded:
		listed = kit.Loading(kit.T("Comparing the files"))
	case len(lines) == 0:
		listed = kit.Banner(style.Success, kit.T("The files already match this checkpoint."))
	default:
		lead := kit.T("The restore makes these changes.")
		if props.file == "" && !all {
			lead = kit.T("The restore makes these changes, except to files that you changed yourself.")
		}
		listed = component.Col(component.Props{}, kit.Quiet(lead),
			component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: 10, MinHeight: 1}}},
				component.Col(component.Props{}, lines...)))
		if props.file == "" {
			also = component.Checkbox(component.ToggleProps{Field: component.Field[bool]{
				Props: component.Props{Label: kit.T("Also undo my own changes")},
				Value: state.Bind(all, setAll),
				Hint:  kit.T("If you leave this off, files that you changed since the checkpoint are not restored."),
			}})
		}
	}
	return component.Col(component.Props{Gap: 1},
		component.Text(question),
		component.Col(component.Props{Key: "files"}, listed),
		also,
		kit.Quiet(kit.T("icebath saves the current files first, so you can undo this.")),
		sent.footer(
			kit.Action{Label: kit.T("Cancel"), Do: props.shut},
			kit.Action{Label: kit.T("Restore"), Tone: style.Danger, Primary: true, Disabled: len(lines) == 0, Do: func() {
				sent.run(func(ctx context.Context) error {
					err := restore(ctx, env, props.of, props.point.GetHash(), props.file, all)
					if err == nil {
						props.shut()
					}
					return err
				})
			}},
		),
	)
})

// pointText describes a checkpoint in a question. It falls back to the hash if the checkpoint does not have a time.
func pointText(p *checkpointsv1.Checkpoint) string {
	if p.GetWhen() == nil {
		return kit.Or(p.GetShort(), p.GetHash())
	}
	return pointName(p)
}

// restore restores one or all of a project's files to a checkpoint and shows the result.
func restore(ctx context.Context, env *kit.Env, of project, hash, file string, all bool) error {
	r, err := checkpoints(env).Restore(ctx, &checkpointsv1.RestoreRequest{
		SessionId: of.session, Profile: of.profile, Checkpoint: hash, File: file, All: all, RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	of.changed()
	env.Dialog(kit.Dialog{Title: kit.T("Restore files"), Width: 84, Body: func(shut func()) element.Node {
		return restored(restoredProps{of: of, answer: r, shut: shut})
	}})
	return nil
}

// restoredProps are the props of restored.
type restoredProps struct {
	of     project
	answer *checkpointsv1.RestoreResponse
	shut   func()
}

// restored shows which files a restore changed and which it left alone, with a button to undo it. It is a function because undoing is
// another restore, which shows this dialog again, and a variable cannot refer to itself in its own initializer.
func restored(props restoredProps) *element.Element {
	return element.New(renderRestored, props)
}

// renderRestored draws the restored dialog.
func renderRestored(c *state.Ctx, props restoredProps) element.Node {
	env, r := kit.Use(c), props.answer
	sent := useSending(c)
	again := func(hash, file string, all bool) func() {
		return func() {
			sent.run(func(ctx context.Context) error {
				err := restore(ctx, env, props.of, hash, file, all)
				if err == nil {
					props.shut()
				}
				return err
			})
		}
	}
	head := kit.Banner(style.Success, kit.T("The files were restored to checkpoint %s.", r.GetRestoredTo()))
	kept := len(r.GetKeptEdits())+len(r.GetKeptOversize())+len(r.GetFailedDeletes())+len(r.GetLinked()) > 0
	switch {
	case r.GetSafety() == "" && kept:
		head = kit.Banner(style.Warning, kit.T("Nothing was restored, and no files were changed."))
	case r.GetSafety() == "":
		head = kit.Banner(style.Success, kit.T("The files already matched checkpoint %s, so nothing was restored.", r.GetRestoredTo()))
	case r.GetFile() != "":
		head = kit.Banner(style.Success, kit.T("%s was restored to checkpoint %s.", r.GetFile(), r.GetRestoredTo()))
	}
	undo := ""
	if r.GetSafety() != "" {
		undo = kit.T("Checkpoint %s has the files from before the restore. Choose \"Undo\" to bring them back.", r.GetSafety())
	}
	return component.Col(component.Props{Gap: 1},
		head,
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: 14}}},
			component.Col(component.Props{Gap: 1},
				paths(kit.T("Restored"), r.GetRestored()),
				paths(kit.T("Deleted because they did not exist at the checkpoint"), r.GetDeleted()),
				paths(kit.T("Left alone because you have changed them since"), r.GetKeptEdits()),
				paths(kit.T("Left alone because they are too large for a checkpoint or could not be read"), r.GetKeptOversize()),
				paths(kit.T("Could not be deleted"), r.GetFailedDeletes()),
				paths(kit.T("Left alone because a link there leads outside the project"), r.GetLinked()),
			)),
		kit.Quiet(undo),
		sent.footer(
			kit.Action{Label: kit.T("Undo"), Hidden: r.GetSafety() == "", Do: again(r.GetSafety(), r.GetFile(), r.GetFile() == "")},
			kit.Action{Label: kit.T("Also restore files I changed"), Tone: style.Danger, Hidden: len(r.GetKeptEdits()) == 0,
				Do: again(r.GetRestoredTo(), "", true)},
			kit.Action{Label: kit.T("Close"), Primary: true, Do: props.shut},
		),
	)
}

// paths shows a list of paths below a heading. It returns nil if the list is empty.
func paths(title string, all []string) element.Node {
	if len(all) == 0 {
		return nil
	}
	return kit.Section(title, component.Text(strings.Join(all, "\n")))
}
