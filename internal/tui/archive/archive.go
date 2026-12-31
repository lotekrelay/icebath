// Package archive moves archives between this computer and the server: conversations as session exports, and backups of the whole
// installation. Each move is a [link.Task] with progress, a way to stop it and an honest outcome. It is read to its end, a stream that is
// cut short fails, and what a finished one could not do is said.
//
// # Conversations
//
//   - [SaveSessions] is a hook that saves conversations as files on this computer.
//   - [SendSessions] is a hook for an export that leaves no file here: one the server uploads to a destination, writes into a folder of
//     its own, or only lists as a dry run.
//   - [RestoreSessions] is a hook that brings the conversations of a JSONL export back, from a file on this computer or on the server's.
//
// # Backups
//
//   - [CreateBackup], [Verify], [Restore] and [CheckDatabases] are hooks for the work the server does on its own computer.
//   - [SaveBackup] saves an archive of the server on this computer, and [UploadBackup] sends one of this computer to the server.
//
// A restore stops when nobody vouches for the backup, and when other windows have its profiles open. It wrote nothing then. [Again]
// returns the restore that goes on from there, which asks the person with the server's words.
//
// # Show
//
//   - [Show] draws a move beside the control that started it: how far it is, what the server said, a button that stops it, and how it
//     ended. It draws nothing before the first run.
//   - [Report] draws everything a backup operation reported at its end: problems, what was staged, what now holds less, and the snapshot
//     that undoes a restore.
//
// Every hook takes done, which runs once a run worked and may be nil. The outcome is [link.Doing.Outcome], and it is a notice when the
// page is gone by then.
//
//	save := archive.SaveSessions(c, nil)
//	ui.Do("Save as Markdown", "s", save, archive.Sessions{Session: id, Format: "md"})
//	...
//	archive.Show(link.Words(c), save)
package archive

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// State is how far a move came, and what it brought once it is over.
type State struct {
	Doing   string // The step it is at, such as "Sending backup.zip".
	Bytes   int64  // The bytes of the file that moves now.
	Of      int64  // The size of that file, 0 while it is not known.
	Files   int    // The files settled so far, for work that counts files.
	Total   int    // How many files it settles in all, 0 for work that counts none.
	Lines   []Line // What the server said, oldest first.
	Saved   []icebath.SavedFile
	Matches []*sessionsv1.Session // What a dry run of an export would save.
	Archive *backupv1.Archive     // The archive a move made, sent or looked at.
	Upload  string                // The upload the server keeps for a restore, for an hour.
	Done    *backupv1.Done        // The end of a backup operation as the server reported it, nil before.
}

// Line is a line the server said, with how it meant it.
type Line struct {
	Text  string
	State ui.State
}

var tones = map[sessionsv1.Tone]ui.State{sessionsv1.Tone_TONE_GOOD: ui.Good, sessionsv1.Tone_TONE_WARN: ui.Attention, sessionsv1.Tone_TONE_BAD: ui.Failed}

func (s State) say(text string, tone sessionsv1.Tone) State {
	if text != "" {
		s.Lines = append(slices.Clip(s.Lines), Line{Clean(text), tones[tone]})
	}
	return s
}

// last returns the last line the server said, for a stream whose end says nothing itself.
func (s State) last() string {
	if len(s.Lines) == 0 {
		return ""
	}
	return s.Lines[len(s.Lines)-1].Text
}

// ending returns the last lines the server said, for a stream that sums up in several.
func (s State) ending() string {
	const most = 4
	var said []string
	for _, l := range s.Lines[max(0, len(s.Lines)-most):] {
		said = append(said, l.Text)
	}
	return strings.Join(said, "\n")
}

// tone is the tone of an outcome after everything the server said.
func (s State) tone() link.Tone {
	if slices.ContainsFunc(s.Lines, func(l Line) bool { return l.State == ui.Failed || l.State == ui.Attention }) {
		return link.Warned
	}
	return link.Good
}

// Clean returns text on one line, without control characters and marks that turn the direction of writing. A path or a name out of an
// archive can hold both, and the server sends a few of them as they are.
func Clean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, text)
}

// Sessions says which conversations to save on this computer, and how.
type Sessions struct {
	Session   string             // One conversation. Empty saves those of Filter.
	Filter    *sessionsv1.Filter // Those that match, or every one of the profile when nil. ParseFilter makes one from text.
	Profile   string             // Empty for the window's.
	Format    string             // "md", "jsonl", "html", "qmd", "trace" or "trajectory". Empty is "md". Only "jsonl" can be restored.
	Prompts   bool               // Only what the person wrote, for "md" and "jsonl".
	Redact    bool               // Keys, tokens and passwords are masked.
	Raw       bool               // Secrets stay in a trace or a trajectory.
	Lineage   bool               // A conversation and those it continues share a file.
	To        string             // The folder on this computer. Empty is the one the SDK keeps for exports.
	Overwrite bool               // Replaces files that are there.
}

// SaveSessions is a hook that saves conversations as files on this computer.
func SaveSessions(c *state.Ctx, done func(Sessions, link.Outcome)) link.Doing[Sessions, State] {
	words := link.Words(c)
	return link.Task(c, link.Job[Sessions, State]{Name: "Save conversations", Inline: true, Done: done,
		Run: func(ctx context.Context, w *icebath.Client, p Sessions, tell func(State)) (link.Outcome, error) {
			now := State{Doing: "Waiting for the server"}
			tell(now)
			saved, err := w.SaveSessions(ctx, &sessionsv1.SaveRequest{Session: p.Session, Filter: p.Filter, Profile: link.In(ctx, p.Profile), Format: p.Format,
				Prompts: p.Prompts, Redact: p.Redact, Raw: p.Raw, Lineage: p.Lineage}, icebath.SaveOptions{Path: p.To, Overwrite: p.Overwrite,
				Said: func(line string, tone sessionsv1.Tone) { now = now.say(line, tone); tell(now) },
				Progress: func(t icebath.Transfer) {
					now.Doing, now.Bytes = "Receiving "+Clean(t.File), t.Bytes
					if t.Done {
						now.Files++
					}
					tell(now)
				}})
			now.Saved = saved
			tell(now)
			switch {
			case err != nil && len(saved) == 0:
				return link.Outcome{}, err
			case err != nil:
				return link.Outcome{Tone: link.Broke, Said: link.Sentence(err), Err: err,
					Detail: words.N(len(saved), "One file was saved before that.", "%d files were saved before that.", len(saved)) + "\n" + paths(saved)}, nil
			case len(saved) == 0:
				return link.Outcome{Tone: link.Warned, Said: cmp.Or(now.last(), "The server had nothing to save.")}, nil
			}
			return link.Outcome{Tone: now.tone(), Said: words.N(len(saved), "One file was saved on this computer.", "%d files were saved on this computer.", len(saved)),
				Detail: paths(saved)}, nil
		}})
}

// paths names the files a download saved: each of a few, and the folder of many.
func paths(saved []icebath.SavedFile) string {
	const few = 3
	if len(saved) > few {
		return Clean(filepath.Dir(saved[0].Path))
	}
	all := make([]string, len(saved))
	for i, f := range saved {
		all[i] = Clean(f.Path)
	}
	return strings.Join(all, "\n")
}

// SendSessions is a hook for an export that saves nothing on this computer: one with a Destination, a DryRun or an Output on the
// server's computer. State.Matches holds what a dry run found.
func SendSessions(c *state.Ctx, done func(*sessionsv1.SaveRequest, link.Outcome)) link.Doing[*sessionsv1.SaveRequest, State] {
	return link.Task(c, link.Job[*sessionsv1.SaveRequest, State]{Name: "Export conversations", Inline: true, Done: done, Run: link.Drain(
		func(ctx context.Context, conn link.Conn, p *sessionsv1.SaveRequest) (icebath.Stream[sessionsv1.SaveResponse], error) {
			return sessionsv1connect.NewSessionServiceClient(conn).Save(ctx, p)
		},
		func(_ *sessionsv1.SaveRequest, now State, m *sessionsv1.SaveResponse) (State, *link.Outcome) {
			if m.GetDone() && m.GetFailed() {
				out := link.Judge(false, m.GetLine(), "")
				return now, &out
			}
			now.Doing = "Exporting"
			now = now.say(m.GetLine(), m.GetTone())
			now.Matches = append(slices.Clip(now.Matches), m.GetMatches()...)
			if !m.GetDone() {
				return now, nil
			}
			return now, &link.Outcome{Tone: now.tone(), Said: now.last()}
		})})
}

// Export is a JSONL session export to restore.
type Export struct {
	Path     string
	OnServer bool   // Path is on the server's computer. Otherwise the file is on this one, and goes to the server first.
	Profile  string // The profile that gets the conversations, empty for the window's.
}

// RestoreSessions is a hook that brings back the conversations of an export that the profile lacks.
func RestoreSessions(c *state.Ctx, done func(Export, link.Outcome)) link.Doing[Export, State] {
	return link.Task(c, link.Job[Export, State]{Name: "Restore conversations", Inline: true, Done: done,
		Run: func(ctx context.Context, w *icebath.Client, p Export, tell func(State)) (link.Outcome, error) {
			request, now := &sessionsv1.RestoreRequest{Profile: link.In(ctx, p.Profile)}, State{}
			if p.OnServer {
				request.Path = p.Path
			} else {
				err := send(p.Path, &now, tell, func(file io.Reader, progress func(icebath.Transfer)) error {
					sent, err := w.UploadSessions(ctx, file, progress)
					request.Upload = sent.ID
					return err
				})
				if err != nil {
					return link.Outcome{}, err
				}
			}
			now.Doing, now.Bytes, now.Of = "Restoring", 0, 0
			tell(now)
			last, err := w.RestoreSessions(ctx, request, func(m *sessionsv1.RestoreResponse) {
				if m.GetStatus() != "" {
					now.Doing = Clean(m.GetStatus())
				}
				if !m.GetFailed() {
					now = now.say(m.GetLine(), m.GetTone())
				}
				tell(now)
			})
			if err != nil {
				return link.Outcome{}, err
			}
			if last.GetFailed() {
				return link.Judge(false, last.GetLine(), ""), nil
			}
			return link.Outcome{Tone: now.tone(), Said: cmp.Or(now.ending(), "The conversations are restored.")}, nil
		}})
}

// send opens a file of this computer and sends it with upload, telling how much of it went.
func send(path string, now *State, tell func(State), upload func(io.Reader, func(icebath.Transfer)) error) error {
	path = here(path)
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("The file cannot be read on this computer, so nothing was sent: %w.", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("The file cannot be read on this computer, so nothing was sent: %w.", err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a folder. Choose the file to send.", Clean(path))
	}
	now.Doing, now.Of = "Sending "+Clean(filepath.Base(path)), info.Size()
	tell(*now)
	return upload(file, func(t icebath.Transfer) { now.Bytes = t.Bytes; tell(*now) })
}

// here returns a path of this computer with ~ written out as the home folder.
func here(path string) string {
	path = strings.TrimSpace(path)
	if rest, found := strings.CutPrefix(path, "~"); found && (rest == "" || os.IsPathSeparator(rest[0])) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}
