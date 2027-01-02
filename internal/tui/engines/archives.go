package engines

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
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
	// A backup restore that stopped to ask keeps its upload for the retry.
	Upload string
	Trust  bool
	Others bool
	Ask    string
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
	vp := state.Use(c, app.Viewport)
	storeRef := state.UseRef(c, state.NewStore(archiveState{}))
	snap := state.Use(c, storeRef.Current)
	muRef := state.UseRef(c, &sync.Mutex{})
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	defPath := defaultArchivePath(p.Action)
	pathVal, setPathVal := state.UseState(c, defPath)
	overwrite, setOverwrite := state.UseState(c, false)
	confirmRestore, setConfirmRestore := state.UseState(c, false)
	exportFormat, setExportFormat := state.UseState(c, "jsonl")
	exportRedact, setExportRedact := state.UseState(c, true)
	exportPrompts, setExportPrompts := state.UseState(c, false)
	exportLineage, setExportLineage := state.UseState(c, false)
	exportDeleteAfter, setExportDeleteAfter := state.UseState(c, false)
	profileName, setProfileName := state.UseState(c, p.Target)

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
		setExportFormat("jsonl")
		setExportRedact(true)
		setExportPrompts(false)
		setExportLineage(false)
		setExportDeleteAfter(false)
		setProfileName(p.Target)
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
			update(func(s *archiveState) { s.Err = "Disconnected from server" })
			return
		}
		pending := storeRef.Current.Get()
		if p.Action == ArchiveUploadBackup && pending.Upload == "" && !confirmRestore {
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
		fmtVal := exportFormat
		redactVal := exportRedact
		promptsVal := exportPrompts
		lineageVal := exportLineage
		delAfterVal := exportDeleteAfter
		profTarget := strings.TrimSpace(profileName)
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
				if tr.Bytes == 0 && !tr.Done && !hasTotal {
					if tr.File != "" {
						label = "Preparing " + tr.File + "..."
					} else {
						label = "Preparing archive..."
					}
				} else if tr.File != "" {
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
				req := &sessionsv1.SaveRequest{
					Format: fmtVal,
					Redact: redactVal,
					Raw:    !redactVal,
				}
				if fmtVal == "jsonl" || fmtVal == "md" {
					req.Prompts = promptsVal
				}
				if fmtVal == "md" || fmtVal == "qmd" || fmtVal == "trajectory" {
					req.Lineage = lineageVal
				}
				if p.Target != "" {
					req.Session = p.Target
					if fmtVal == "md" || fmtVal == "qmd" {
						req.DeleteAfter = delAfterVal
					}
				}
				sfs, err = cli.SaveSessions(bg, req, icebath.SaveOptions{Path: targetPath, Overwrite: ow, Progress: onProg})
				if len(sfs) == 1 {
					msg = "Exported session to " + sfs[0].Path
				} else if len(sfs) > 1 {
					msg = fmt.Sprintf("Exported %s to %s", kit.Plural(len(sfs), "file", "files"), targetPath)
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
						var resp *profilev1.ImportResponse
						resp, err = svcs.Profiles.Import(bg, &profilev1.ImportRequest{
							Upload:    up.ID,
							Name:      profTarget,
							RequestId: rand.Text(),
						})
						if err == nil && resp != nil && resp.GetName() != "" {
							msg = "Imported profile " + resp.GetName()
							if resp.GetPath() != "" {
								msg += " (" + resp.GetPath() + ")"
							}
						} else {
							msg = "Imported profile from " + targetPath
						}
					} else {
						msg = "Imported profile from " + targetPath
					}
				}
			case ArchiveUploadBackup:
				upload, trust, others := pending.Upload, pending.Trust, pending.Others
				if upload == "" {
					f, openErr := os.Open(targetPath)
					if openErr != nil {
						err = openErr
						break
					}
					var up icebath.UploadedArchive
					up, _, err = cli.UploadBackup(bg, f, onProg)
					_ = f.Close()
					upload = up.ID
				}
				if err == nil && svcs != nil && svcs.Backup != nil {
					var done *backupv1.Done
					done, err = restoreBackup(bg, svcs, &backupv1.RestoreRequest{Upload: upload, Trust: trust, Others: others}, func(line string) {
						update(func(s *archiveState) { s.Status = line })
					})
					if err == nil && (done.GetUntrusted() || done.GetWindows() > 0) {
						var asks []string
						if done.GetUntrusted() {
							warn := "This backup is not signed by a trusted key."
							if k := strings.TrimSpace(done.GetKey()); k != "" {
								warn = fmt.Sprintf("This backup is signed by an untrusted key (%s).", k)
							}
							asks = append(asks, warn)
						}
						if n := done.GetWindows(); n > 0 {
							asks = append(asks, fmt.Sprintf("Profiles in this backup are open in %s.", kit.Plural(int(n), "other client", "other clients")))
						}
						update(func(s *archiveState) {
							*s = archiveState{Upload: upload, Trust: trust || done.GetUntrusted(), Others: others || done.GetWindows() > 0, Ask: strings.Join(asks, " ")}
						})
						return
					}
					if err == nil && len(done.GetProblems()) > 0 {
						err = errors.New(strings.Join(done.GetProblems(), "\n"))
					}
					if err == nil {
						parts := []string{fmt.Sprintf("Restored %s from %s", kit.Plural(int(done.GetWritten()), "file", "files"), targetPath)}
						if undo := strings.TrimSpace(done.GetUndo()); undo != "" {
							parts = append(parts, "Undo snapshot: "+undo)
						}
						if fewer := done.GetFewer(); len(fewer) > 0 {
							parts = append(parts, "Fewer records: "+strings.Join(fewer, ", "))
						}
						if relinked := strings.TrimSpace(done.GetRelinked()); relinked != "" {
							parts = append(parts, relinked)
						}
						if staging := strings.TrimSpace(done.GetStaging()); staging != "" {
							parts = append(parts, staging)
						} else if n := len(done.GetParked()); n > 0 {
							parts = append(parts, fmt.Sprintf("%s staged for manual placement", kit.Plural(n, "file", "files")))
						}
						msg = strings.Join(parts, " · ")
					}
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
						err = restoreSessions(bg, svcs, up.ID, func(line string) {
							update(func(s *archiveState) { s.Status = line })
						})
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
	if p.Action == ArchiveImportProfile {
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Target profile name (optional):", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "archive-profile-name",
							Width:     style.Full,
							Material:  style.Panel,
							Elevation: style.Flat,
							Disabled:  snap.Running,
						},
						Value: state.Bind(profileName, setProfileName),
					},
					Placeholder: "Default from archive",
					OnSubmit:    func(string) { run() },
				},
			}),
		))
	}
	if p.Action == ArchiveExportSessions {
		body = append(body,
			component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				component.Text("Format", style.Style{FG: t.FGSecondary}),
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "archive-export-fmt", Width: style.Full},
						Value: state.Bind(exportFormat, setExportFormat),
					},
					Choices: component.Choices[string]{
						Options: []component.Choice[string]{
							{Item: component.Item{Label: "Markdown", Description: "Readable document (.md)"}, Value: "md"},
							{Item: component.Item{Label: "JSONL", Description: "Structured line-delimited JSON"}, Value: "jsonl"},
							{Item: component.Item{Label: "HTML", Description: "Standalone web page"}, Value: "html"},
							{Item: component.Item{Label: "QMD", Description: "Quarto notebook document"}, Value: "qmd"},
							{Item: component.Item{Label: "Trace", Description: "Tool and event trace"}, Value: "trace"},
							{Item: component.Item{Label: "Dataset", Description: "Training trajectory format"}, Value: "trajectory"},
						},
					},
				}),
			),
		)
	}
	var switches []element.Node
	if p.Action == ArchiveExportSessions {
		redactNodes := []element.Node{sessionSwitch(t, "archive-export-redact", "Mask secrets (API keys, tokens, passwords)", state.Bind(exportRedact, setExportRedact), snap.Running)}
		if !exportRedact {
			redactNodes = append(redactNodes, component.Text("Unmasked secrets may be written to the exported file.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
		}
		switches = append(switches, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, redactNodes...))
		if exportFormat == "jsonl" || exportFormat == "md" {
			switches = append(switches, sessionSwitch(t, "archive-export-prompts", "Prompts only (omit responses)", state.Bind(exportPrompts, setExportPrompts), snap.Running))
		}
		if exportFormat == "md" || exportFormat == "qmd" || exportFormat == "trajectory" {
			switches = append(switches, sessionSwitch(t, "archive-export-lineage", "Include full continuation lineage", state.Bind(exportLineage, setExportLineage), snap.Running))
		}
		if p.Target != "" && (exportFormat == "md" || exportFormat == "qmd") {
			switches = append(switches, sessionSwitch(t, "archive-export-delete-after", "Delete session after verified export", state.Bind(exportDeleteAfter, setExportDeleteAfter), snap.Running))
		}
	}
	if isDownload {
		switches = append(switches, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
			component.Text("Overwrite existing file", style.Style{FG: t.FG}),
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "archive-overwrite", Disabled: snap.Running},
					Value: state.Bind(overwrite, setOverwrite),
				},
			}),
		))
	}
	if len(switches) > 0 {
		body = append(body, kit.Hairline(t, 1))
		for i, sw := range switches {
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			body = append(body, sw)
		}
	}
	if confirmRestore && !snap.Running && !snap.Done {
		body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text("Restoring a backup replaces all profiles and settings on the server. Select Confirm restore to continue.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
		))
	}
	if snap.Ask != "" && !snap.Running && !snap.Done {
		body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text(snap.Ask+" Nothing was restored. Select Restore anyway to continue.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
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
			if snap.Ask != "" {
				lbl = "Restore anyway"
			}
			actions = append(actions, kit.PrimaryBtn("archive-start", lbl, actionTone, run))
		}
	}

	var dlgHeight style.Dimension
	var content element.Node = component.Col(component.Props{Width: style.Full, Gap: 1}, body...)
	if vp.H < kit.RoomyFrom {
		dlgHeight = sessionDialogHeight(vp)
		content = kit.ScrollBody(false, body...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "archive-dialog",
		Title:    title,
		MaxWidth: 68,
		Height:   dlgHeight,
		OnClose:  closeDialog,
		Actions:  actions,
	}, content)
})

// restoreBackup runs a backup restore to its end and returns the server's result.
func restoreBackup(ctx context.Context, svcs *rt.Services, req *backupv1.RestoreRequest, onLine func(string)) (*backupv1.Done, error) {
	stream, err := svcs.Backup.Restore(ctx, req)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var done *backupv1.Done
	for {
		ev, recvErr := stream.Receive()
		if recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				break
			}
			return nil, recvErr
		}
		if line := ev.GetLine(); line != "" && onLine != nil {
			onLine(line)
		}
		if ev.GetDone() != nil {
			done = ev.GetDone()
		}
	}
	if done == nil {
		return nil, errors.New("Restore ended without confirmation from the server.")
	}
	return done, nil
}

// restoreSessions imports an uploaded session export and waits for the server's final event.
func restoreSessions(ctx context.Context, svcs *rt.Services, upload string, onLine func(string)) error {
	stream, err := svcs.Sessions.Restore(ctx, &sessionsv1.RestoreRequest{Upload: upload})
	if err != nil {
		return err
	}
	defer stream.Close()
	last := ""
	for {
		ev, recvErr := stream.Receive()
		if recvErr != nil {
			if errors.Is(recvErr, io.EOF) {
				return nil
			}
			return recvErr
		}
		if line := ev.GetLine(); line != "" {
			last = line
			if onLine != nil {
				onLine(line)
			}
		}
		if ev.GetDone() && ev.GetFailed() {
			if last == "" {
				last = "Import failed."
			}
			return errors.New(last)
		}
	}
}
