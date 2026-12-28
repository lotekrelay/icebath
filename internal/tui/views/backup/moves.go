package backup

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// moveStream is the response stream for imports and undos.
type moveStream interface {
	Receive() (*migratev1.ApplyResponse, error)
	Close() error
}

// running reports whether the server refused the request because the other app is running. The user can choose to continue anyway.
func running(err error) bool {
	refused, ok := icebath.RefusalOf(err)
	return ok && refused.Code == connect.CodeAborted
}

// carry runs an import or an undo and logs every item's outcome. If the server refuses because the other app is running, carry asks the
// user whether to continue, and calls start again with anyway set.
func carry(ctx context.Context, env *kit.Env, log *kit.Log, start func(ctx context.Context, anyway bool) (moveStream, error)) (*migratev1.Result, error) {
	for anyway := false; ; anyway = true {
		var result *migratev1.Result
		stream, err := start(ctx, anyway)
		if err == nil {
			err = kit.Each(stream, func(m *migratev1.ApplyResponse) {
				switch kind := m.GetKind().(type) {
				case *migratev1.ApplyResponse_Line:
					say(log, style.ToneAuto, kind.Line)
				case *migratev1.ApplyResponse_Outcome:
					o, tone := kind.Outcome, style.Success
					if o.GetFailed() {
						tone = style.Danger
					}
					say(log, tone, o.GetTitle()+": "+o.GetSaid())
				case *migratev1.ApplyResponse_Result:
					result = kind.Result
				}
			})
		}
		if err != nil {
			if !anyway && running(err) && ask(ctx, env, kit.T("The other app is running"), kit.Said(err)+"\n\n"+kit.T("Continue anyway?"), style.Warning) {
				continue
			}
			return nil, err
		}
		if result == nil {
			return nil, errors.New(kit.T("The server stopped without reporting a result."))
		}
		return result, nil
	}
}

// sayMoved logs the overall result after an import or an undo.
func sayMoved(log *kit.Log, r *migratev1.Result) {
	if r.GetDone()+r.GetFailed() == 0 {
		say(log, style.Success, kit.T("There was nothing to change."))
		return
	}
	say(log, style.Success, kit.N(r.GetDone(), "%s item succeeded.", "%s items succeeded.", kit.Number(r.GetDone())))
	if n := r.GetFailed(); n > 0 {
		say(log, style.Danger, kit.N(n, "%s item failed.", "%s items failed.", kit.Number(n)))
	}
	if r.GetSnapshot() != "" {
		say(log, style.ToneAuto, kit.T("This snapshot has the profiles from before the import."))
		say(log, style.Neutral, r.GetSnapshot())
	}
	if r.GetFolder() != "" {
		say(log, style.ToneAuto, kit.T("The import report and the saved files are in this folder."))
		say(log, style.Neutral, plain(r.GetFolder()))
	}
}

// apply imports the plan's selected items and then calls then.
func apply(env *kit.Env, kept *shelf, wanted *migratev1.Ask, plan *migratev1.PlanResponse, then func()) {
	env.Task(kit.Task{Title: kit.T("Import from %s", plan.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
		result, err := carry(ctx, env, log, func(ctx context.Context, anyway bool) (moveStream, error) {
			sent := cloned(wanted)
			sent.Anyway = sent.GetAnyway() || anyway
			return importer(env).Apply(ctx, &migratev1.ApplyRequest{Ask: sent, Digest: plan.GetDigest()})
		})
		if err != nil {
			return err
		}
		sayMoved(log, result)
		return nil
	}, Done: func(error) {
		// A failed import can still have imported some items and taken a snapshot.
		kept.changed()
		then()
	}})
}

// again imports the changes at each location since its last import.
func again(env *kit.Env, kept *shelf, places []*migratev1.Imported) {
	title := kit.T("Import the changes")
	if len(places) == 1 {
		title = kit.T("Import the changes from %s", places[0].GetTitle())
	}
	env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		var failed error
		for _, last := range places {
			if len(places) > 1 {
				say(log, style.Primary, kit.T("%s from %s", last.GetTitle(), plain(last.GetPlace())))
			}
			result, err := carry(ctx, env, log, func(ctx context.Context, anyway bool) (moveStream, error) {
				return importer(env).Again(ctx, &migratev1.AgainRequest{Source: last.GetSource(), Place: last.GetPlace(), Anyway: anyway})
			})
			switch {
			case ctx.Err() != nil:
				return err
			case err != nil && len(places) > 1:
				// An unreadable app does not stop the remaining imports.
				say(log, style.Danger, kit.Said(err))
				failed = errors.New(kit.T("Some apps could not be imported again."))
			case err != nil:
				return err
			default:
				sayMoved(log, result)
			}
		}
		return failed
	}, Done: func(error) { kept.changed() }})
}

// undo reverts an import.
func undo(env *kit.Env, kept *shelf, i *migratev1.Imported) {
	env.Task(kit.Task{Title: kit.T("Undo the import from %s", i.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
		result, err := carry(ctx, env, log, func(ctx context.Context, _ bool) (moveStream, error) {
			return importer(env).Undo(ctx, &migratev1.UndoRequest{Source: i.GetSource(), Place: i.GetPlace(), Id: i.GetId()})
		})
		if err != nil {
			return err
		}
		sayMoved(log, result)
		return nil
	}, Done: func(error) { kept.changed() }})
}

// clean renames another app's folder so that nothing uses it by mistake. It first shows the folder's contents and its new name.
func clean(ctx context.Context, env *kit.Env, kept *shelf, source, title, place string) error {
	client := importer(env)
	shown, err := client.Clean(ctx, &migratev1.CleanRequest{Source: source, Place: place, Dry: true})
	if err != nil {
		return err
	}
	body := kit.T("The folder %s is renamed to %s. Nothing is deleted, but %s cannot find its data until the folder has its old name back.",
		plain(kit.Or(place, title)), plain(shown.GetTo()), title)
	if held := shown.GetHeld(); len(held) > 0 {
		body += "\n\n" + kit.T("The folder contains:") + "\n" + strings.Join(held, "\n")
	}
	if !ask(ctx, env, kit.T("Rename the %s folder?", title), body, style.Warning) {
		return nil
	}
	rename := func(anyway bool) (*migratev1.CleanResponse, error) {
		return client.Clean(ctx, &migratev1.CleanRequest{Source: source, Place: place, Anyway: anyway, RequestId: uuid.NewString()})
	}
	answer, err := rename(false)
	if running(err) {
		if !ask(ctx, env, kit.T("The other app is running"), kit.Said(err)+"\n\n"+kit.T("Continue anyway?"), style.Warning) {
			return nil
		}
		answer, err = rename(true)
	}
	if err != nil {
		return err
	}
	env.Notify(style.Success, kit.T("Folder renamed"), plain(answer.GetTo()))
	kept.changed()
	return nil
}
