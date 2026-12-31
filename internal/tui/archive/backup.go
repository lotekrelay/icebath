package archive

import (
	"cmp"
	"context"
	"io"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// follow folds an event of a backup operation into its state, and returns the end once it came.
func follow(now State, doing string, event *backupv1.Event) (State, *backupv1.Done) {
	now.Doing = doing
	switch kind := event.GetKind().(type) {
	case *backupv1.Event_Line:
		now = now.say(kind.Line, sessionsv1.Tone_TONE_UNSPECIFIED)
	case *backupv1.Event_Progress:
		now.Files, now.Total = int(kind.Progress.GetDone()), int(kind.Progress.GetTotal())
	case *backupv1.Event_Done:
		now.Done = kind.Done
		if kind.Done.GetArchive() != nil {
			now.Archive = kind.Done.GetArchive()
		}
	}
	return now, now.Done
}

// Backup says what a new backup holds. The zero Backup holds everything.
type Backup struct {
	Profiles []string // Every profile when empty.
	Alone    bool     // The state the profiles share stays out.
	Bare     bool     // Keys and passwords stay out.
	Output   string   // A file or a folder on the server's computer, the archive folder when empty.
}

// CreateBackup is a hook that makes a backup archive on the server's computer. It works in part when some files could not be read.
func CreateBackup(c *state.Ctx, done func(Backup, link.Outcome)) link.Doing[Backup, State] {
	words := link.Words(c)
	return link.Task(c, link.Job[Backup, State]{Name: "Create a backup", Inline: true, Done: done, Run: link.Drain(
		func(ctx context.Context, conn link.Conn, p Backup) (icebath.Stream[backupv1.Event], error) {
			return backupv1connect.NewBackupServiceClient(conn).Create(ctx, &backupv1.CreateRequest{Profiles: p.Profiles, Alone: p.Alone, Bare: p.Bare, Output: p.Output})
		},
		func(_ Backup, now State, event *backupv1.Event) (State, *link.Outcome) {
			now, end := follow(now, "Creating the backup", event)
			if end == nil {
				return now, nil
			}
			made := end.GetArchive()
			out := link.Outcome{Said: "The backup is complete, with " + words.N(int(made.GetFiles()), "one file", "%d files", int(made.GetFiles())) + " in " + words.Size(float64(made.GetSize())) + ".",
				Detail: Clean(made.GetPath())}
			if failed := len(end.GetProblems()); failed > 0 {
				out.Tone = link.Warned
				out.Said = "The backup was made without " + words.N(failed, "one file that could not be read.", "%d files that could not be read.", failed)
			}
			return now, &out
		})})
}

// Source names a backup: exactly one of its fields is set.
type Source struct {
	Path     string // An archive on the server's computer.
	Snapshot string // The ID of a quick snapshot.
	Upload   string // What UploadBackup left with the server ([State.Upload]).
}

// signers say who vouches for a backup, by the server's word for it.
var signers = map[string]string{
	"own": "Signed by this installation.", "trusted": "Signed by an installation that this one trusts.",
	"other": "Signed by an installation that this one does not know.", "unsigned": "Not signed, so nobody vouches for what is in it.",
	"forged": "The signature does not fit the content, so the backup was changed after it was made.",
}

// Signer says in a sentence who vouches for a backup, from the signer an archive or an outcome names.
func Signer(word string) string { return cmp.Or(signers[word], word) }

// Verify is a hook that checks the signature, every file and every database of a backup. A backup that is not whole fails.
func Verify(c *state.Ctx, done func(Source, link.Outcome)) link.Doing[Source, State] {
	return link.Task(c, link.Job[Source, State]{Name: "Verify the backup", Inline: true, Done: done, Run: link.Drain(
		func(ctx context.Context, conn link.Conn, p Source) (icebath.Stream[backupv1.Event], error) {
			return backupv1connect.NewBackupServiceClient(conn).Verify(ctx, &backupv1.VerifyRequest{Path: p.Path, Snapshot: p.Snapshot, Upload: p.Upload})
		},
		func(_ Source, now State, event *backupv1.Event) (State, *link.Outcome) {
			now, end := follow(now, "Verifying the backup", event)
			if end == nil {
				return now, nil
			}
			out := link.Outcome{Said: "Every file is intact.", Detail: Signer(end.GetSigner())}
			switch {
			case len(end.GetProblems()) > 0 || end.GetSigner() == "forged":
				out.Tone, out.Said = link.Broke, "This backup is damaged."
			case end.GetSigner() != "own" && end.GetSigner() != "trusted":
				out.Tone = link.Warned
			}
			return now, &out
		})})
}

// Restoring says which backup to restore, and how. Its text is what the person confirms.
type Restoring struct {
	Source
	Name     string   // What the person calls the backup, for the question.
	Profiles []string // Every profile in the backup when empty.
	Alone    bool     // The state the profiles share stays as it is.
	Common   bool     // Only the state the profiles share is restored.
	As       string   // The name a single restored profile gets.
	Trust    bool     // Restores a backup nobody vouches for. [Again] sets it.
	Others   bool     // Restores although other windows have the profiles open. [Again] sets it.
	Why      string   // What the server said that makes the person decide again. [Again] sets it.
}

// Restore is a hook that restores a backup. It always asks first. The outcome fails when nothing was written, and State.Done says why.
func Restore(c *state.Ctx, done func(Restoring, link.Outcome)) link.Doing[Restoring, State] {
	words := link.Words(c)
	return link.Task(c, link.Job[Restoring, State]{Name: "Restore the backup", Inline: true, Done: done, Ask: ask, Run: link.Drain(
		func(ctx context.Context, conn link.Conn, p Restoring) (icebath.Stream[backupv1.Event], error) {
			return backupv1connect.NewBackupServiceClient(conn).Restore(ctx, &backupv1.RestoreRequest{Path: p.Path, Snapshot: p.Snapshot, Upload: p.Upload,
				Profiles: p.Profiles, Alone: p.Alone, Common: p.Common, As: p.As, Trust: p.Trust, Others: p.Others})
		},
		func(_ Restoring, now State, event *backupv1.Event) (State, *link.Outcome) {
			now, end := follow(now, "Restoring the backup", event)
			if end == nil {
				return now, nil
			}
			out := restored(words, end)
			return now, &out
		})})
}

func ask(p Restoring) *link.Question {
	name := cmp.Or(p.Name, p.Path, p.Snapshot, "this backup")
	q := &link.Question{Title: "Restore " + Clean(name) + "?", Yes: "Restore", Danger: true}
	if p.Why != "" {
		q.Text, q.Yes = p.Why, "Restore anyway"
		return q
	}
	named := strings.Join(p.Profiles, ", ")
	what := "every profile in the backup and the state they share"
	switch {
	case p.Common:
		what = "the state the profiles share"
	case named != "" && p.Alone:
		what = named
	case named != "":
		what = named + " and the state the profiles share"
	case p.Alone:
		what = "every profile in the backup"
	}
	if p.As != "" {
		q.Text = "This restores " + what + " under the name " + p.As + "."
		return q
	}
	q.Text = "This replaces " + what + " with what the backup holds. The files it replaces go into a snapshot first, which undoes the restore."
	return q
}

// restored tells how a restore ended.
func restored(words *lang.Language, end *backupv1.Done) link.Outcome {
	unwritten := ""
	if failed := len(end.GetProblems()); failed > 0 {
		unwritten = words.N(failed, "One file could not be written.", "%d files could not be written.", failed)
	}
	switch {
	case end.GetUntrusted():
		return link.Outcome{Tone: link.Broke, Said: "Nothing was restored.", Detail: strings.Join(end.GetProblems(), "\n")}
	case end.GetWindows() > 0:
		return link.Outcome{Tone: link.Broke, Said: "Nothing was restored.", Detail: windows(words, end)}
	case unwritten != "" && end.GetWritten() == 0:
		return link.Outcome{Tone: link.Broke, Said: "Nothing was restored.", Detail: unwritten}
	}
	out := link.Outcome{Said: words.N(int(end.GetWritten()), "One file was restored.", "%d files were restored.", int(end.GetWritten())), Detail: unwritten}
	if unwritten != "" || len(end.GetFewer())+len(end.GetParked()) > 0 {
		out.Tone = link.Warned
	}
	return out
}

func windows(words *lang.Language, end *backupv1.Done) string {
	return words.N(int(end.GetWindows()), "One window of another client has a profile of this backup open, and what it shows changes under it.",
		"%d windows of other clients have profiles of this backup open, and what they show changes under them.", int(end.GetWindows()))
}

// Again returns the restore that goes on after one that stopped before it wrote anything, with the label of its button. It returns false
// when the last restore did not stop that way.
func Again(words *lang.Language, last Restoring, end *backupv1.Done) (next Restoring, label string, ok bool) {
	switch next = last; {
	case end.GetUntrusted():
		next.Trust, next.Why = true, cmp.Or(strings.Join(end.GetProblems(), "\n"), Signer(end.GetSigner()))
		return next, "Trust it and restore", true
	case end.GetWindows() > 0:
		next.Others, next.Why = true, windows(words, end)
		return next, "Restore anyway", true
	}
	return last, "", false
}

// Saving says which archive of the server's computer to save on this one.
type Saving struct {
	Archive   string // Its path on the server's computer.
	To        string // A file or a folder here. Empty is the folder the SDK keeps for backups.
	Size      int64  // The size of the archive, for the progress.
	Overwrite bool   // Replaces a file that is there.
}

// SaveBackup is a hook that saves an archive of the server on this computer.
func SaveBackup(c *state.Ctx, done func(Saving, link.Outcome)) link.Doing[Saving, State] {
	return link.Task(c, link.Job[Saving, State]{Name: "Save the backup here", Inline: true, Done: done,
		Run: func(ctx context.Context, w *icebath.Client, p Saving, tell func(State)) (link.Outcome, error) {
			now := State{Doing: "Waiting for the server", Of: p.Size}
			tell(now)
			saved, described, err := w.SaveBackup(ctx, p.Archive, icebath.SaveOptions{Path: p.To, Overwrite: p.Overwrite, Progress: func(t icebath.Transfer) {
				now.Doing, now.Bytes = "Receiving "+Clean(t.File), t.Bytes
				tell(now)
			}})
			if err != nil {
				return link.Outcome{}, err
			}
			now.Saved, now.Archive = []icebath.SavedFile{saved}, described
			tell(now)
			out := link.Outcome{Said: "The backup is on this computer, readable by your account alone.", Detail: Clean(saved.Path)}
			if described.GetSecrets() {
				out.Next = "It holds keys and passwords, so keep it where nobody else reads it."
			}
			return out, nil
		}})
}

// UploadBackup is a hook that sends an archive of this computer, named by its path, to the server. The server keeps it for an hour as
// [State.Upload], for Verify and Restore, and [State.Archive] describes it.
func UploadBackup(c *state.Ctx, done func(string, link.Outcome)) link.Doing[string, State] {
	return link.Task(c, link.Job[string, State]{Name: "Send the backup", Inline: true, Done: done,
		Run: func(ctx context.Context, w *icebath.Client, path string, tell func(State)) (link.Outcome, error) {
			var now State
			err := send(path, &now, tell, func(file io.Reader, progress func(icebath.Transfer)) error {
				sent, described, err := w.UploadBackup(ctx, file, progress)
				now.Upload, now.Archive = sent.ID, described
				return err
			})
			if err != nil {
				return link.Outcome{}, err
			}
			tell(now)
			if now.Archive.GetProblem() != "" {
				return link.Outcome{Tone: link.Warned, Said: "The server has the backup but cannot read all of it.", Detail: now.Archive.GetProblem()}, nil
			}
			return link.Outcome{Said: "The server has the backup and keeps it for an hour.", Detail: Signer(now.Archive.GetSigner())}, nil
		}})
}

// CheckDatabases is a hook that checks every database of the installation, and repairs the damaged ones from the newest good snapshot when
// run with true. A repair asks first.
func CheckDatabases(c *state.Ctx, done func(bool, link.Outcome)) link.Doing[bool, State] {
	words := link.Words(c)
	return link.Task(c, link.Job[bool, State]{Name: "Check the databases", Inline: true, Done: done,
		Ask: func(mend bool) *link.Question {
			if !mend {
				return nil
			}
			return &link.Question{Title: "Repair the damaged databases?", Yes: "Repair", Danger: true,
				Text: "Each damaged database is replaced with its copy in the newest snapshot that holds a good one. What was written since that snapshot is lost."}
		},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, mend bool) (icebath.Stream[backupv1.Event], error) {
			return backupv1connect.NewBackupServiceClient(conn).Check(ctx, &backupv1.CheckRequest{Mend: mend})
		}, func(_ bool, now State, event *backupv1.Event) (State, *link.Outcome) {
			now, end := follow(now, "Checking the databases", event)
			if end == nil {
				return now, nil
			}
			left := slices.DeleteFunc(slices.Clone(end.GetDamage()), func(d *backupv1.Damage) bool { return d.GetRestored() != "" })
			out := link.Outcome{Said: "Every database is intact."}
			switch {
			case len(left) > 0:
				out = link.Outcome{Tone: link.Broke, Said: words.N(len(left), "One database is damaged.", "%d databases are damaged.", len(left))}
			case len(end.GetDamage()) > 0:
				out.Said = words.N(len(end.GetDamage()), "The damaged database is repaired.", "%d damaged databases are repaired.", len(end.GetDamage()))
			}
			return now, &out
		})})
}
