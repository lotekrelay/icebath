package engines

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// BackupTask identifies which streaming backup operation to run.
type BackupTask string

const (
	BackupVerify  BackupTask = "verify"
	BackupRestore BackupTask = "restore"
	BackupCheck   BackupTask = "check"
)

type backupTaskState struct {
	Rev     uint64
	Running bool
	Repair  bool
	Trust   bool
	Others  bool
	Line    string
	Done    int32
	Total   int32
	Result  *backupv1.Done
	Err     string
}

// BackupTaskDialogProps configures a verify, restore, or database check run.
type BackupTaskDialogProps struct {
	Runtime  *rt.Runtime
	Task     BackupTask
	Name     string
	Path     string
	Snapshot string
	Profiles []string
	Alone    bool
	As       string
	Common   bool
	OnClose  func()
	OnUndo   func(snapshotID string)
	OnDone   func()
}

// BackupTaskDialog runs one streaming backup operation when it opens and shows its progress and result.
var BackupTaskDialog = component.New(func(c *state.Ctx, p BackupTaskDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(backupTaskState{Running: true}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	confirmRepair, setConfirmRepair := state.UseState(c, false)
	confirmUndo, setConfirmUndo := state.UseState(c, "")

	update := func(fn func(*backupTaskState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	// again repairs after a check, and accepts what stopped the last restore.
	run := func(again bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Backup == nil {
			update(func(s *backupTaskState) { s.Running = false; s.Err = "Disconnected from server" })
			return
		}
		var trust, others bool
		if last := storeRef.Current.Get(); again {
			trust = last.Trust || last.Result.GetUntrusted()
			others = last.Others || last.Result.GetWindows() > 0
		}
		update(func(s *backupTaskState) {
			*s = backupTaskState{Rev: s.Rev, Running: true, Repair: again && p.Task == BackupCheck, Trust: trust, Others: others}
		})
		bg, cancel := context.WithCancel(p.Runtime.Ctx())
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			var stream icebath.Stream[backupv1.Event]
			var err error
			switch p.Task {
			case BackupVerify:
				stream, err = svcs.Backup.Verify(bg, &backupv1.VerifyRequest{Path: p.Path, Snapshot: p.Snapshot})
			case BackupRestore:
				stream, err = svcs.Backup.Restore(bg, &backupv1.RestoreRequest{
					Path:     p.Path,
					Snapshot: p.Snapshot,
					Profiles: p.Profiles,
					Alone:    p.Alone,
					As:       p.As,
					Common:   p.Common,
					Trust:    trust,
					Others:   others,
				})
			default:
				stream, err = svcs.Backup.Check(bg, &backupv1.CheckRequest{Mend: again})
			}
			for err == nil {
				var ev *backupv1.Event
				if ev, err = stream.Receive(); err != nil {
					break
				}
				update(func(s *backupTaskState) {
					if ev.GetLine() != "" {
						s.Line = ev.GetLine()
					}
					if pr := ev.GetProgress(); pr != nil {
						s.Done, s.Total = pr.GetDone(), pr.GetTotal()
					}
					if ev.GetDone() != nil {
						s.Result = ev.GetDone()
					}
				})
			}
			if bg.Err() != nil {
				return
			}
			if errors.Is(err, io.EOF) {
				err = stream.Close()
			}
			update(func(s *backupTaskState) {
				s.Running = false
				if err != nil && s.Result == nil {
					s.Err = rt.DescribeError(err).Message
				}
			})
			if p.Task != BackupVerify && p.OnDone != nil {
				p.OnDone()
			}
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		run(false)
		return func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}
	}, state.On(p.Runtime, p.Task, p.Path, p.Snapshot, strings.Join(p.Profiles, ","), p.Alone, p.As, p.Common))

	var body []element.Node
	line := func(dot, fg style.Color, text string) {
		if text != "" {
			body = append(body, kit.StatusRow(dot, fg, text))
		}
	}
	var actions []element.Node
	if snap.Running {
		doing := map[BackupTask]string{
			BackupVerify:  "Verifying backup...",
			BackupRestore: "Restoring backup...",
			BackupCheck:   "Checking databases...",
		}[p.Task]
		if snap.Repair {
			doing = "Repairing databases..."
		}
		if snap.Total > 0 {
			body = append(body, component.Progress(component.ProgressProps{
				Props:       component.Props{Width: style.Full, Label: fmt.Sprintf("%d / %d files", snap.Done, snap.Total)},
				Value:       float64(snap.Done) / float64(snap.Total),
				ShowPercent: true,
			}))
		} else {
			body = append(body, kit.LoadingRow(t, doing))
		}
		if snap.Line != "" && snap.Line != doing {
			body = append(body, component.Text(snap.Line, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		actions = append(actions, kit.SecondaryBtn("backup-task-cancel", "Cancel", style.ToneAuto, p.OnClose))
	} else {
		actions = append(actions, kit.SecondaryBtn("backup-task-done", "Close", style.ToneAuto, p.OnClose))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if res := snap.Result; res != nil && !snap.Running {
		refused := res.GetUntrusted() || res.GetWindows() > 0
		switch p.Task {
		case BackupVerify:
			if len(res.GetProblems()) == 0 {
				line(t.Success, t.Success, "All files are intact")
			}
			dot, text := backupSigner(t, res.GetSigner())
			line(dot, t.FG, text)
			if k := res.GetKey(); k != "" {
				line(t.FGSecondary, t.FGSecondary, "Signing key: "+k)
			}
		case BackupRestore:
			switch {
			case refused:
				line(t.Warning, t.FG, "Nothing was restored")
				if res.GetUntrusted() {
					dot, text := backupSigner(t, res.GetSigner())
					line(dot, t.FG, text)
					if k := res.GetKey(); k != "" {
						line(t.Warning, t.FGSecondary, "Untrusted public key: "+k)
					}
					line(t.Warning, t.Warning, "Only restore backups from a source you trust. Untrusted backups can modify settings and run hooks.")
				}
				if res.GetWindows() > 0 {
					line(t.Warning, t.FG, fmt.Sprintf("Profiles in this backup are open in %s", kit.Plural(int(res.GetWindows()), "other client", "other clients")))
				}
				actions = append(actions, kit.PrimaryBtn("backup-task-force", "Restore anyway", style.Danger, func() { run(true) }))
			default:
				line(t.Success, t.Success, "Restored "+kit.Plural(int(res.GetWritten()), "file", "files"))
				if undoID := res.GetUndo(); undoID != "" {
					line(t.FGSecondary, t.FGSecondary, "Previous files saved in snapshot "+undoID)
					if p.OnUndo != nil {
						u := undoID
						actions = append(actions, kit.SecondaryBtn("backup-task-undo", "Undo restore", style.Warning, func() { setConfirmUndo(u) }))
					}
				}
			}
			for _, k := range res.GetKept() {
				how := k.GetHow()
				if how == "local" {
					how = "kept local file"
				} else if how == "copy" {
					how = "replaced symlink with copy"
				} else if how == "junction" {
					how = "replaced symlink with junction"
				}
				line(t.FGSecondary, t.FGSecondary, k.GetMember()+": "+how)
			}
			for _, f := range res.GetFewer() {
				line(t.Warning, t.FG, f)
			}
			line(t.Warning, t.FG, res.GetRelinked())
			line(t.Warning, t.FG, res.GetStaging())
			for _, pk := range res.GetParked() {
				line(t.FGSecondary, t.FGSecondary, pk.GetSaid())
			}
		case BackupCheck:
			broken := 0
			for _, d := range res.GetDamage() {
				title := strings.TrimSpace(d.GetProfile() + " " + d.GetTitle())
				switch {
				case d.GetRestored() != "":
					line(t.Success, t.FG, title+": restored from snapshot "+d.GetRestored())
				case d.GetFailure() != "":
					line(t.Danger, t.FG, title+": "+d.GetFailure())
				case d.GetCopy() == "":
					line(t.Danger, t.FG, title+": "+d.GetProblem()+" No valid snapshot copy found.")
				default:
					broken++
					line(t.Danger, t.FG, title+": "+d.GetProblem())
				}
			}
			if len(res.GetDamage()) == 0 {
				line(t.Success, t.Success, "All databases are intact")
			}
			if broken > 0 {
				actions = append(actions, kit.PrimaryBtn("backup-task-repair", "Repair", style.Primary, func() { setConfirmRepair(true) }))
			}
		}
		for _, pr := range res.GetProblems() {
			line(t.Danger, t.FG, pr)
		}
	}

	title := "Database check"
	switch p.Task {
	case BackupVerify:
		title = "Verify backup"
	case BackupRestore:
		title = "Restore backup"
	}
	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "backup-task-dialog",
		Title:    title,
		Subtitle: p.Name,
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))}
	if confirmRepair {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "backup-repair-confirm",
			Title:        "Repair databases?",
			Message:      "This replaces each damaged database with the copy in the newest valid snapshot. Later changes are lost.",
			ConfirmLabel: "Repair",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRepair(false) },
			OnConfirm: func() {
				setConfirmRepair(false)
				run(true)
			},
		}))
	}
	if confirmUndo != "" {
		undoSnap := confirmUndo
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "backup-undo-confirm",
			Title:        "Undo restore?",
			Message:      "This restores the pre-restore safety snapshot (" + undoSnap + ") and reverts the files changed by the restore.",
			ConfirmLabel: "Undo restore",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirmUndo("") },
			OnConfirm: func() {
				setConfirmUndo("")
				if p.OnUndo != nil {
					p.OnUndo(undoSnap)
				}
			},
		}))
	}
	return element.Fragment(nodes...)
})

func backupSigner(t style.Theme, signer string) (style.Color, string) {
	switch signer {
	case "own":
		return t.Success, "Signed by this server"
	case "trusted":
		return t.Success, "Signed by a trusted key"
	case "other":
		return t.Warning, "Signed by another installation"
	case "forged":
		return t.Danger, "Invalid signature"
	default:
		return t.Warning, "Not signed"
	}
}
