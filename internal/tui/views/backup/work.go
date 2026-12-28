package backup

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// source is a backup's location: an archive on the server's computer, a snapshot, or an uploaded archive.
type source struct {
	path     string
	snapshot string
	upload   string
}

// eventStream is the response stream for backup calls.
type eventStream interface {
	Receive() (*backupv1.Event, error)
	Close() error
}

// logWidth is the width of a log line in an 80-column terminal.
const logWidth = 58

// say adds text to a task's log. It wraps the text because the log cuts off long lines.
func say(log *kit.Log, tone style.Tone, said string) {
	log.Say(tone, strings.Join(text.Wrap(text.Strip(said), logWidth, style.WrapWord), "\n"))
}

// follow writes a stream's messages to a log and returns the stream's final result.
func follow(stream eventStream, log *kit.Log) (*backupv1.Done, error) {
	var done *backupv1.Done
	err := kit.Each(stream, func(e *backupv1.Event) {
		switch kind := e.GetKind().(type) {
		case *backupv1.Event_Line:
			say(log, style.ToneAuto, kind.Line)
		case *backupv1.Event_Progress:
			p := kind.Progress
			log.Progress(kit.T("%s of %s files", kit.Number(p.GetDone()), kit.Number(p.GetTotal())), float64(p.GetDone()), float64(p.GetTotal()))
		case *backupv1.Event_Done:
			done = kind.Done
		}
	})
	if err == nil && done == nil {
		err = errors.New(kit.T("The server stopped without reporting a result."))
	}
	return done, err
}

// making has the options for a new backup. It is comparable, so that a query can depend on it.
type making struct {
	profiles string // Profile names, one on each line. Empty means all profiles.
	alone    bool   // Leaves out the shared state
	bare     bool   // Leaves out keys and passwords
	output   string // File or folder on the server's computer. Empty means the archive folder.
}

// names returns the new backup's profile names.
func (m making) names() []string {
	return strings.Fields(m.profiles)
}

// create makes a backup and shows its progress.
func create(env *kit.Env, kept *shelf, m making) {
	env.Task(kit.Task{Title: kit.T("New backup"), Run: func(ctx context.Context, log *kit.Log) error {
		stream, err := service(env).Create(ctx, &backupv1.CreateRequest{
			Profiles: m.names(), Alone: m.alone, Bare: m.bare, Output: strings.TrimSpace(m.output),
		})
		if err != nil {
			return err
		}
		done, err := follow(stream, log)
		if err != nil {
			return err
		}
		kept.changed()
		a := done.GetArchive()
		say(log, style.Success, kit.T("The backup is ready, with %s in %s.", files(a.GetFiles()), kit.Size(float64(a.GetSize()))))
		say(log, style.ToneAuto, plain(a.GetPath()))
		if !a.GetSecrets() {
			say(log, style.ToneAuto, kit.T("Keys and passwords are not included."))
		}
		if left := a.GetLeft(); len(left) > 0 {
			say(log, style.ToneAuto, kit.T("The settings exclude: %s.", strings.Join(left, ", ")))
		}
		if failed := done.GetProblems(); len(failed) > 0 {
			say(log, style.Warning, kit.T("The backup is not complete. These files could not be read:"))
			say(log, style.Warning, strings.Join(failed, "\n"))
		}
		if pruned := done.GetPruned(); len(pruned) > 0 {
			say(log, style.ToneAuto, kit.N(len(pruned), "Removed %s older archive:", "Removed %s older archives:", kit.Number(len(pruned))))
			for _, path := range pruned {
				say(log, style.Neutral, plain(path))
			}
		}
		return nil
	}})
}

// files returns a file count with its unit, such as "3 files".
func files[N int | int32](n N) string {
	return kit.N(int(n), "%s file", "%s files", kit.Number(n))
}

// verify checks a backup's signature and files and shows the result. It then passes the server's archive details to then, which can be
// nil.
func verify(env *kit.Env, kept *shelf, name string, at source, then func(*backupv1.Archive)) {
	env.Task(kit.Task{Title: kit.T("Verify %s", name), Run: func(ctx context.Context, log *kit.Log) error {
		stream, err := service(env).Verify(ctx, &backupv1.VerifyRequest{Path: at.path, Snapshot: at.snapshot, Upload: at.upload})
		if err != nil {
			return err
		}
		done, err := follow(stream, log)
		if err != nil {
			forget(kept, at, err)
			return err
		}
		words, tone := signerWords(done.GetSigner())
		say(log, tone, kit.T("Signed by: %s", words))
		if notice, tone := signerNotice(done.GetSigner()); notice != "" {
			say(log, tone, notice)
		}
		if problems := done.GetProblems(); len(problems) > 0 {
			say(log, style.Danger, kit.N(len(problems), "Found %s problem:", "Found %s problems:", kit.Number(len(problems))))
			say(log, style.Danger, strings.Join(problems, "\n"))
		} else {
			say(log, style.Success, kit.T("Every file is intact."))
		}
		if then != nil && done.GetArchive() != nil {
			then(done.GetArchive())
		}
		return nil
	}})
}

// forget drops an upload if err means that the server has deleted it.
func forget(kept *shelf, at source, err error) {
	if refused, ok := icebath.RefusalOf(err); ok && at.upload != "" && refused.Code == connect.CodeNotFound {
		kept.drop(at.upload)
	}
}

// restore restores a backup and shows its progress. The server can stop to ask whether to trust the backup, or whether to continue while
// other windows are open. In that case restore asks the user and continues if the answer is yes.
func restore(env *kit.Env, kept *shelf, name string, request *backupv1.RestoreRequest) {
	title := kit.T("Restore %s", name)
	env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		for {
			stream, err := service(env).Restore(ctx, request)
			if err != nil {
				return err
			}
			done, err := follow(stream, log)
			if err != nil {
				forget(kept, source{upload: request.GetUpload()}, err)
				return err
			}
			switch {
			case done.GetUntrusted() && !request.GetTrust():
				say(log, style.Warning, strings.Join(done.GetProblems(), "\n"))
				body := strings.Join(done.GetProblems(), "\n")
				if key := done.GetKey(); key != "" && !strings.Contains(body, key) {
					body += "\n\n" + kit.T("Key: %s", key)
				}
				if !ask(ctx, env, kit.T("Trust this backup?"), body, style.Danger) {
					return errors.New(kit.T("Nothing was restored."))
				}
				request.Trust = true
				continue
			case done.GetWindows() > 0 && !request.GetOthers():
				n := done.GetWindows()
				body := kit.N(n, "%s other window has these profiles open. It will continue with the restored files, and its unsaved work can be lost. Restore anyway?",
					"%s other windows have these profiles open. They will continue with the restored files, and their unsaved work can be lost. Restore anyway?",
					kit.Number(n))
				say(log, style.Warning, kit.N(n, "%s other window has these profiles open.", "%s other windows have these profiles open.", kit.Number(n)))
				if !ask(ctx, env, kit.T("Restore while other windows are open?"), body, style.Danger) {
					return errors.New(kit.T("Nothing was restored."))
				}
				request.Others = true
				continue
			}
			sayRestored(log, done)
			if request.GetUpload() != "" {
				kept.drop(request.GetUpload())
			}
			kept.changed()
			env.Refresh()
			return nil
		}
	}})
}

// sayRestored logs the files that a restore wrote, the files it did not change, and how to go back.
func sayRestored(log *kit.Log, done *backupv1.Done) {
	say(log, style.Success, kit.T("Restored %s.", files(done.GetWritten())))
	if undo := done.GetUndo(); undo != "" {
		say(log, style.ToneAuto, kit.T("The previous files are in this snapshot. To go back, restore it in the \"Snapshots\" view."))
		say(log, style.ToneAuto, undo)
	}
	for _, said := range done.GetFewer() {
		say(log, style.Warning, said)
	}
	if problems := done.GetProblems(); len(problems) > 0 {
		say(log, style.Danger, kit.T("These files could not be written:"))
		say(log, style.Danger, strings.Join(problems, "\n"))
	}
	if said := done.GetRelinked(); said != "" {
		say(log, style.Warning, said)
	}
	for _, k := range done.GetKept() {
		say(log, style.Neutral, keptWords(k))
	}
	if said := done.GetStaging(); said != "" {
		say(log, style.Warning, said)
	}
	for _, p := range done.GetParked() {
		say(log, style.ToneAuto, p.GetSaid())
	}
}

// keptWords describes how a restored file differs from the backup.
func keptWords(k *backupv1.Kept) string {
	switch k.GetHow() {
	case "local":
		return kit.T("%s was not changed on this server.", k.GetMember())
	case "copy":
		return kit.T("%s was restored as a copy instead of a link.", k.GetMember())
	case "junction":
		return kit.T("%s was restored as a folder junction instead of a link.", k.GetMember())
	}
	return k.GetMember() + ": " + kit.Humanize(k.GetHow())
}

// check looks for damaged databases, repairs them if mend is set, and saves the result on the shelf.
func check(env *kit.Env, kept *shelf, mend bool) {
	title := kit.T("Check the databases")
	if mend {
		title = kit.T("Repair the databases")
	}
	env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		server := env.Client.Reach().Server
		stream, err := service(env).Check(ctx, &backupv1.CheckRequest{Mend: mend})
		if err != nil {
			return err
		}
		done, err := follow(stream, log)
		if err != nil {
			return err
		}
		kept.check.Set(checked{server: server, at: time.Now(), mended: mend, damage: done.GetDamage()})
		if len(done.GetDamage()) == 0 {
			say(log, style.Success, kit.T("Every database is sound."))
		}
		for _, d := range done.GetDamage() {
			words, tone := damageWords(d)
			say(log, tone, d.GetTitle()+": "+d.GetProblem()+" "+words)
		}
		return nil
	}})
}

// damageWords describes a damaged database's repair, or whether a repair is possible.
func damageWords(d *backupv1.Damage) (string, style.Tone) {
	switch {
	case d.GetFailure() != "":
		return kit.T("The repair failed. %s", d.GetFailure()), style.Danger
	case d.GetRestored() != "":
		return kit.T("Repaired from the snapshot %s.", d.GetRestored()), style.Success
	case d.GetCopy() != "":
		return kit.T("The snapshot %s has a sound copy.", d.GetCopy()), style.Warning
	}
	return kit.T("No snapshot has a sound copy."), style.Danger
}
