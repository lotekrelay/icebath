package engines

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// ArchiveAction identifies which server archive transfer to run.
type ArchiveAction string

const (
	ArchiveExportProfile  ArchiveAction = "export-profile"
	ArchiveSaveBackup     ArchiveAction = "save-backup"
	ArchiveExportSessions ArchiveAction = "export-sessions"
	ArchiveImportProfile  ArchiveAction = "import-profile"
	ArchiveUploadBackup   ArchiveAction = "upload-backup"
	ArchiveImportSessions ArchiveAction = "import-sessions"
)

type archiveState struct {
	Rev        uint64
	Running    bool
	Done       bool
	Err        string
	Status     string
	HasTotal   bool
	TotalBytes int64
	Bytes      int64
	Progress   float64
}

// ArchiveDialogProps configures the universal SHA-256 archive transfer dialog.
type ArchiveDialogProps struct {
	Runtime *rt.Runtime
	Action  ArchiveAction
	Target  string
	OnClose func()
	OnDone  func(summary string)
}

func defaultArchivePath(action ArchiveAction) string {
	home, _ := os.UserHomeDir()
	switch action {
	case ArchiveExportProfile, ArchiveImportProfile:
		return filepath.Join(home, "icebath-profile.tar.gz")
	case ArchiveSaveBackup, ArchiveUploadBackup:
		return filepath.Join(home, "icebath-backup.zip")
	case ArchiveExportSessions:
		return filepath.Join(home, "icebath-sessions")
	case ArchiveImportSessions:
		return filepath.Join(home, "icebath-sessions.jsonl")
	default:
		return filepath.Join(home, "icebath-archive.tar.gz")
	}
}

func expandHomePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p[0] != '~' {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[2:])
	}
	return p
}

// ArchiveDialog renders a file/folder path input + live SHA-256 transfer progress dialog using Client.Save*/Upload*.
var ArchiveDialog = component.New(func(c *state.Ctx, p ArchiveDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(archiveState{}))
	snap := state.Use(c, storeRef.Current)
	muRef := state.UseRef(c, &sync.Mutex{})
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	defPath := defaultArchivePath(p.Action)
	pathVal, setPathVal := state.UseState(c, defPath)
	overwrite, setOverwrite := state.UseState(c, false)
	confirmRestore, setConfirmRestore := state.UseState(c, false)

	cancelActive := func() {
		muRef.Current.Lock()
		fn := cancelRef.Current
		cancelRef.Current = nil
		muRef.Current.Unlock()
		if fn != nil {
			fn()
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		cancelActive()
		setPathVal(defaultArchivePath(p.Action))
		setOverwrite(false)
		setConfirmRestore(false)
		storeRef.Current.Set(archiveState{})
		return cancelActive
	}, state.On(p.Action, p.Target))

	if p.Action == "" {
		return nil
	}

	update := func(fn func(*archiveState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	run := func() {
		cli := p.Runtime.Client()
		svcs := p.Runtime.Services()
		if cli == nil {
			update(func(s *archiveState) { s.Err = "Not connected to icebath-server" })
			return
		}
		if p.Action == ArchiveUploadBackup && !confirmRestore {
			setConfirmRestore(true)
			return
		}
		cancelActive()
		bg, cancel := context.WithCancel(p.Runtime.Ctx())
		muRef.Current.Lock()
		cancelRef.Current = cancel
		muRef.Current.Unlock()

		targetPath := expandHomePath(pathVal)
		ow := overwrite
		setConfirmRestore(false)
		update(func(s *archiveState) {
			*s = archiveState{Running: true, Status: "Starting transfer..."}
		})

		go func() {
			defer cancel()

			var totalBytes int64
			hasTotal := false
			if p.Action == ArchiveImportProfile || p.Action == ArchiveUploadBackup || p.Action == ArchiveImportSessions {
				if fi, statErr := os.Stat(targetPath); statErr == nil && fi.Size() > 0 {
					totalBytes = fi.Size()
					hasTotal = true
				}
			}

			onProg := func(tr icebath.Transfer) {
				var ratio float64
				if tr.Done {
					ratio = 1.0
				} else if hasTotal && totalBytes > 0 {
					ratio = float64(tr.Bytes) / float64(totalBytes)
					if ratio > 0.99 {
						ratio = 0.99
					}
				}
				label := kit.FormatBytes(tr.Bytes)
				if hasTotal && totalBytes > 0 {
					label = fmt.Sprintf("%s / %s", kit.FormatBytes(tr.Bytes), kit.FormatBytes(totalBytes))
				}
				if tr.File != "" {
					label = tr.File + " · " + label
				}
				update(func(s *archiveState) {
					s.HasTotal = hasTotal
					s.TotalBytes = totalBytes
					s.Bytes = tr.Bytes
					s.Progress = ratio
					s.Status = label
				})
			}

			var err error
			var msg string
			switch p.Action {
			case ArchiveExportProfile:
				var sf icebath.SavedFile
				sf, err = cli.SaveExport(bg, p.Target, icebath.SaveOptions{Path: targetPath, Overwrite: ow, Progress: onProg})
				msg = "Exported profile to " + sf.Path
			case ArchiveSaveBackup:
				var sf icebath.SavedFile
				sf, _, err = cli.SaveBackup(bg, p.Target, icebath.SaveOptions{Path: targetPath, Overwrite: ow, Progress: onProg})
				msg = "Downloaded backup to " + sf.Path
			case ArchiveExportSessions:
				var sfs []icebath.SavedFile
				req := &sessionsv1.SaveRequest{Format: "jsonl"}
				if p.Target != "" {
					req.Session = p.Target
				}
				sfs, err = cli.SaveSessions(bg, req, icebath.SaveOptions{Path: targetPath, Overwrite: ow, Progress: onProg})
				if len(sfs) == 1 {
					msg = "Exported session to " + sfs[0].Path
				} else if len(sfs) > 1 {
					msg = fmt.Sprintf("Exported %d files to %s", len(sfs), targetPath)
				} else {
					msg = "Exported sessions to " + targetPath
				}
			case ArchiveImportProfile:
				f, openErr := os.Open(targetPath)
				if openErr != nil {
					err = openErr
				} else {
					var up icebath.UploadedArchive
					up, err = cli.UploadProfile(bg, f, onProg)
					_ = f.Close()
					if err == nil && svcs != nil && svcs.Profiles != nil {
						_, err = svcs.Profiles.Import(bg, &profilev1.ImportRequest{Upload: up.ID, Name: p.Target})
					}
					msg = "Imported profile from " + targetPath
				}
			case ArchiveUploadBackup:
				f, openErr := os.Open(targetPath)
				if openErr != nil {
					err = openErr
				} else {
					var up icebath.UploadedArchive
					up, _, err = cli.UploadBackup(bg, f, onProg)
					_ = f.Close()
					if err == nil && svcs != nil && svcs.Backup != nil {
						_, err = svcs.Backup.Restore(bg, &backupv1.RestoreRequest{Upload: up.ID})
					}
					msg = "Restored backup from " + targetPath
				}
			case ArchiveImportSessions:
				f, openErr := os.Open(targetPath)
				if openErr != nil {
					err = openErr
				} else {
					var up icebath.UploadedArchive
					up, err = cli.UploadSessions(bg, f, onProg)
					_ = f.Close()
					if err == nil && svcs != nil && svcs.Sessions != nil {
						_, err = svcs.Sessions.Restore(bg, &sessionsv1.RestoreRequest{Upload: up.ID})
					}
					msg = "Imported sessions from " + targetPath
				}
			}

			if bg.Err() != nil {
				return
			}
			update(func(s *archiveState) {
				s.Running = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Done = true
				s.Progress = 1
				s.Status = msg
			})
			if err == nil && p.OnDone != nil {
				p.OnDone(msg)
			}
		}()
	}

	title := "Archive transfer"
	pathPrompt := "Archive file path on this computer:"
	actionLbl := "Transfer"
	actionTone := style.Primary
	switch p.Action {
	case ArchiveExportProfile:
		title = "Export profile archive"
		pathPrompt = "Destination .tar.gz file on this computer:"
		actionLbl = "Export"
	case ArchiveSaveBackup:
		title = "Download backup archive"
		pathPrompt = "Destination .zip file on this computer:"
		actionLbl = "Download"
	case ArchiveExportSessions:
		title = "Export sessions"
		pathPrompt = "Destination folder on this computer:"
		actionLbl = "Export"
	case ArchiveImportProfile:
		title = "Import profile archive"
		pathPrompt = "Source .tar.gz file on this computer:"
		actionLbl = "Import"
	case ArchiveUploadBackup:
		title = "Restore backup archive"
		pathPrompt = "Source .zip backup file on this computer:"
		actionLbl = "Restore backup"
		actionTone = style.Danger
	case ArchiveImportSessions:
		title = "Import sessions"
		pathPrompt = "Source .jsonl file on this computer:"
		actionLbl = "Import"
	}

	isDownload := p.Action == ArchiveExportProfile || p.Action == ArchiveSaveBackup || p.Action == ArchiveExportSessions

	body := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text(pathPrompt, style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "archive-path",
							Width:     style.Full,
							Material:  style.Panel,
							Elevation: style.Flat,
							AutoFocus: true,
							Disabled:  snap.Running,
						},
						Value: state.Bind(pathVal, func(v string) {
							setPathVal(v)
							if confirmRestore {
								setConfirmRestore(false)
							}
						}),
					},
					Placeholder: defPath,
					OnSubmit:    func(string) { run() },
				},
			}),
		),
	}
	if isDownload {
		body = append(body, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
			component.Text("Overwrite existing file", style.Style{FG: t.FG}),
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "archive-overwrite", Disabled: snap.Running},
					Value: state.Bind(overwrite, setOverwrite),
				},
			}),
		))
	}
	if confirmRestore && !snap.Running && !snap.Done {
		body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text("Restoring a backup replaces all profiles and settings on the server. Click Confirm restore to continue.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
		))
	}
	if snap.Running {
		if snap.HasTotal && snap.TotalBytes > 0 {
			body = append(body, component.Progress(component.ProgressProps{
				Props:       component.Props{Width: style.Full, Label: snap.Status},
				Value:       snap.Progress,
				ShowPercent: true,
			}))
		} else {
			lbl := snap.Status
			if lbl == "" {
				lbl = "Transferring..."
			}
			body = append(body, kit.LoadingRow(t, lbl))
		}
	} else if snap.Done {
		body = append(body, kit.TintPanel(t, style.Success, 2, 0,
			component.Text(snap.Status, style.Style{FG: t.Success, TextWrap: style.WrapWord}),
		))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	closeDialog := func() {
		cancelActive()
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	var actions []element.Node
	if snap.Done {
		actions = append(actions, kit.PrimaryBtn("archive-done", "Done", style.Primary, closeDialog))
	} else {
		actions = append(actions, kit.SecondaryBtn("archive-close", "Cancel", style.ToneAuto, closeDialog))
		if !snap.Running {
			lbl := actionLbl
			if confirmRestore {
				lbl = "Confirm restore"
			}
			actions = append(actions, kit.PrimaryBtn("archive-start", lbl, actionTone, run))
		}
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "archive-dialog",
		Title:    title,
		MaxWidth: 68,
		OnClose:  closeDialog,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
