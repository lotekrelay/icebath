package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type backupsSnapshot struct {
	Rev       uint64
	Loaded    bool
	Busy      bool
	Creating  string
	Archives  *backupv1.ArchivesResponse
	Snapshots *backupv1.SnapshotsResponse
	Contents  *backupv1.ContentsResponse
}

// BackupsPanelProps configures the archive and snapshot lists in Settings or Storage.
type BackupsPanelProps struct {
	Runtime   *rt.Runtime
	Backups   *backupv1.ArchivesResponse
	Compact   bool
	OnArchive func(action ArchiveAction, target string)
	OnReload  func()
	OnNotice  func(string)
}

type setBackupRestorePrompt struct {
	Open     bool
	Name     string
	Path     string
	Snapshot string
}

type setBackupPrunePrompt struct {
	Kind string // "" | "archives" | "snapshots"
}

// BackupsPanel lists backup archives and quick snapshots with verify, restore, remove, and prune controls.
var BackupsPanel = component.New(func(c *state.Ctx, p BackupsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(backupsSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	label, setLabel := state.UseState(c, "")
	task, setTask := state.UseState(c, BackupTaskDialogProps{})
	confirm, setConfirm := state.UseState(c, kit.ConfirmDialogProps{})
	showContents, setShowContents := state.UseState(c, false)
	archiveAct, setArchiveAct := state.UseState(c, ArchiveAction(""))
	archiveTgt, setArchiveTgt := state.UseState(c, "")

	openArchive := func(action ArchiveAction, target string) {
		if p.OnArchive != nil {
			p.OnArchive(action, target)
			return
		}
		setArchiveAct(action)
		setArchiveTgt(target)
	}

	// Create backup options modal state
	createOpen, setCreateOpen := state.UseState(c, false)
	createProfs, setCreateProfs := state.UseState(c, "")
	createAlone, setCreateAlone := state.UseState(c, false)
	createBare, setCreateBare := state.UseState(c, false)
	createOutput, setCreateOutput := state.UseState(c, "")

	// Restore scoping options modal state
	restorePrompt, setRestorePrompt := state.UseState(c, setBackupRestorePrompt{})
	restProfs, setRestProfs := state.UseState(c, "")
	restAs, setRestAs := state.UseState(c, "")
	restAlone, setRestAlone := state.UseState(c, false)
	restCommon, setRestCommon := state.UseState(c, false)

	// Prune options modal state
	prunePrompt, setPrunePrompt := state.UseState(c, setBackupPrunePrompt{})
	pruneKeep, setPruneKeep := state.UseState(c, "")

	update := func(fn func(*backupsSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	svcs := p.Runtime.Services()
	ready := svcs != nil && svcs.Backup != nil

	loadSnapshots := func() {
		if !ready {
			update(func(s *backupsSnapshot) { s.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var resp *backupv1.SnapshotsResponse
			var arch *backupv1.ArchivesResponse
			var err error
			wg.Add(1)
			go func() {
				defer wg.Done()
				resp, err = svcs.Backup.Snapshots(bg, &backupv1.SnapshotsRequest{})
			}()
			if p.Backups == nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					arch, _ = svcs.Backup.Archives(bg, &backupv1.ArchivesRequest{})
				}()
			}
			wg.Wait()
			update(func(s *backupsSnapshot) {
				s.Loaded = true
				if err == nil {
					s.Snapshots = resp
				}
				if arch != nil {
					s.Archives = arch
				}
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		loadSnapshots()
		return nil
	}, state.On(p.Runtime))

	run := func(timeout time.Duration, fn func(context.Context) (string, error)) {
		if !ready || storeRef.Current.Get().Busy {
			return
		}
		update(func(s *backupsSnapshot) { s.Busy = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), timeout)
			defer cancel()
			msg, err := fn(bg)
			update(func(s *backupsSnapshot) { s.Busy = false; s.Creating = "" })
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			notice(msg)
			if p.OnReload != nil {
				p.OnReload()
			}
			loadSnapshots()
		}()
	}
	ask := func(props kit.ConfirmDialogProps, then func()) {
		props.ConfirmTone = style.Danger
		props.OnCancel = func() { setConfirm(kit.ConfirmDialogProps{}) }
		props.OnConfirm = func() {
			setConfirm(kit.ConfirmDialogProps{})
			then()
		}
		setConfirm(props)
	}
	runCreate := func(req *backupv1.CreateRequest) {
		setCreateOpen(false)
		run(30*time.Minute, func(bg context.Context) (string, error) {
			stream, err := svcs.Backup.Create(bg, req)
			if err != nil {
				return "", err
			}
			defer stream.Close()
			msg := "Backup archive created"
			for {
				ev, err := stream.Receive()
				if errors.Is(err, io.EOF) {
					return msg, nil
				}
				if err != nil {
					return "", err
				}
				if pr := ev.GetProgress(); pr != nil {
					update(func(s *backupsSnapshot) {
						s.Creating = fmt.Sprintf("Creating backup... %d / %d files", pr.GetDone(), pr.GetTotal())
					})
				}
				if done := ev.GetDone(); done != nil {
					if a := done.GetArchive(); a != nil && a.GetName() != "" {
						msg = fmt.Sprintf("Created %s (%s)", a.GetName(), kit.FormatBytes(a.GetSize()))
					}
					if n := len(done.GetPruned()); n > 0 {
						msg += fmt.Sprintf(" · pruned %s", kit.Plural(n, "old archive", "old archives"))
					}
					if n := len(done.GetProblems()); n > 0 {
						msg += fmt.Sprintf(" · %s failed", kit.Plural(n, "file", "files"))
					}
				}
			}
		})
	}
	openRestore := func(name, path, snapshot string) {
		setRestProfs("")
		setRestAs("")
		setRestAlone(false)
		setRestCommon(false)
		setRestorePrompt(setBackupRestorePrompt{Open: true, Name: name, Path: path, Snapshot: snapshot})
	}

	archives := p.Backups
	if archives == nil {
		archives = snap.Archives
	}

	var headActs []element.Node
	if snap.Busy {
		headActs = append(headActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	}
	headActs = append(headActs,
		kit.SplitButton(kit.SplitButtonProps{
			ID:        "backup-create",
			Label:     "Create backup",
			Primary:   !p.Compact,
			Tone:      style.Primary,
			OnDefault: func() { runCreate(&backupv1.CreateRequest{}) },
			Options: []kit.SplitOption{
				{ID: "custom", Label: "Create with options...", Run: func() {
					setCreateProfs("")
					setCreateAlone(false)
					setCreateBare(false)
					setCreateOutput("")
					setCreateOpen(true)
				}},
			},
		}),
	)
	headActs = append(headActs, kit.SecondaryBtn("backup-upload", "Upload backup", style.ToneAuto, func() { openArchive(ArchiveUploadBackup, "") }))
	var nodes []element.Node
	if !p.Compact {
		nodes = append(nodes, kit.SectionHead(t, "Backups", "Encrypted snapshots and portable archives", headActs...))
	}
	if snap.Creating != "" {
		nodes = append(nodes, kit.LoadingRow(t, snap.Creating))
	}

	if archives != nil {
		var statusRows []element.Node
		if sched := strings.TrimSpace(archives.GetSchedule()); sched != "" {
			schedVal := strings.ToUpper(sched[:1]) + sched[1:]
			if archives.GetNext() != nil && sched != "off" {
				schedVal += " · next " + archives.GetNext().AsTime().Local().Format("Jan 2 15:04")
			}
			statusRows = append(statusRows, settingsFactRow(t, "Schedule", schedVal))
		}
		if last := archives.GetLast(); last != nil && last.GetAt() != nil {
			lastTxt := cmp.Or(last.GetWhat(), "backup") + " · " + last.GetAt().AsTime().Local().Format("Jan 2 15:04")
			if last.GetFailure() != "" {
				lastTxt += " · failed: " + last.GetFailure()
			} else if last.GetTaken() != "" {
				lastTxt += " · " + last.GetTaken()
			}
			statusRows = append(statusRows, settingsFactRow(t, "Last run", lastTxt))
		}
		if folder := archives.GetFolder(); folder != "" {
			statusRows = append(statusRows, settingsFactRow(t, "Folder", folder))
		}
		if key := archives.GetKey(); key != "" {
			statusRows = append(statusRows, settingsFactRow(t, "Signing key", key))
		}
		if len(statusRows) > 0 {
			var statusRight element.Node
			if p.Compact {
				statusRight = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, headActs...)
			}
			nodes = append(nodes, kit.GroupCard(t, "Backups", "", statusRight,
				component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, statusRows...),
			))
		}
	}

	if !snap.Loaded && archives == nil {
		nodes = append(nodes, kit.LoadingRow(t, "Loading backups..."))
	} else if len(archives.GetArchives()) == 0 {
		var emptyRight element.Node
		if p.Compact && archives == nil {
			emptyRight = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, headActs...)
		}
		if p.Compact {
			nodes = append(nodes, kit.GroupCard(t, "Backup archives", "None yet", emptyRight,
				component.Text("Create a backup archive or take a quick snapshot below.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			))
		} else {
			nodes = append(nodes, kit.EmptyState(t, "No backup archives yet", "Create a backup or upload an existing archive.", nil))
		}
	} else {
		var rows []element.Node
		for _, a := range archives.GetArchives() {
			arch := a
			corrupt := arch.GetProblem() != ""
			var metaParts []string
			metaParts = append(metaParts, kit.FormatBytes(arch.GetSize()))
			if arch.GetMade() != nil {
				metaParts = append(metaParts, arch.GetMade().AsTime().Local().Format("Jan 2 15:04"))
			}

			var descParts []string
			if arch.GetProblem() != "" {
				descParts = append(descParts, arch.GetProblem())
			}
			if len(arch.GetFailed()) > 0 {
				descParts = append(descParts, kit.Plural(len(arch.GetFailed()), "file", "files")+" failed to archive")
			}
			if r := setBackupReasonLabel(arch.GetReason()); r != "" {
				descParts = append(descParts, r)
			}
			if arch.GetFiles() > 0 {
				descParts = append(descParts, kit.Plural(int(arch.GetFiles()), "file", "files"))
			}
			if s := setBackupSignerTag(arch.GetSigner()); s != "" {
				descParts = append(descParts, s)
			}
			if !corrupt && !arch.GetSecrets() && arch.GetFiles() > 0 {
				descParts = append(descParts, "No secrets")
			}
			if len(arch.GetProfiles()) > 0 {
				scope := strings.Join(arch.GetProfiles(), ", ")
				if arch.GetShared() {
					scope += " + shared state"
				}
				descParts = append(descParts, scope)
			} else if arch.GetShared() {
				descParts = append(descParts, "Shared state")
			}

			var splitOpts []kit.SplitOption
			if !corrupt {
				splitOpts = append(splitOpts, kit.SplitOption{ID: "restore", Label: "Restore", Run: func() { openRestore(arch.GetName(), arch.GetPath(), "") }})
			}
			splitOpts = append(splitOpts, kit.SplitOption{ID: "remove", Label: "Remove", DividerBefore: len(splitOpts) > 0, Danger: true, Run: func() {
				ask(kit.ConfirmDialogProps{
					ID:           "backup-remove-confirm",
					Title:        "Remove backup?",
					Message:      "This permanently deletes " + arch.GetName() + " from the server.",
					ConfirmLabel: "Remove",
				}, func() {
					run(15*time.Second, func(bg context.Context) (string, error) {
						_, err := svcs.Backup.Remove(bg, &backupv1.RemoveRequest{Path: arch.GetPath(), RequestId: rand.Text()})
						return "Removed " + arch.GetName(), err
					})
				})
			}})
			var rowActs []element.Node
			rowActs = append(rowActs, setActionBtn("backup-dl-"+arch.GetName(), "Download", false, style.ToneAuto, corrupt, func() {
				openArchive(ArchiveSaveBackup, arch.GetName())
			}))
			rowActs = append(rowActs, kit.SplitButton(kit.SplitButtonProps{
				ID:    "backup-verify-" + arch.GetName(),
				Label: "Verify",
				OnDefault: func() {
					setTask(BackupTaskDialogProps{Task: BackupVerify, Name: arch.GetName(), Path: arch.GetPath()})
				},
				Options: splitOpts,
			}))
			rows = append(rows, kit.ListRow(t, arch.GetName(), strings.Join(metaParts, " · "), strings.Join(descParts, " · "), rowActs...))
		}
		pruneBtn := kit.SecondaryBtn("backup-prune", "Prune", style.ToneAuto, func() {
			setPruneKeep("")
			setPrunePrompt(setBackupPrunePrompt{Kind: "archives"})
		})
		if card := kit.GroupCard(t, "Archives", fmt.Sprintf("%d", len(rows)), pruneBtn, rows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	if !snap.Loaded {
		nodes = append(nodes, kit.LoadingRow(t, "Loading snapshots..."))
	} else {
		var rows []element.Node
		for _, s := range snap.Snapshots.GetSnapshots() {
			shot := s
			corrupt := shot.GetProblem() != ""
			when := shot.GetId()
			if shot.GetMade() != nil {
				when = shot.GetMade().AsTime().Local().Format("Jan 2 15:04")
			}
			name := cmp.Or(shot.GetLabel(), when)
			meta := fmt.Sprintf("%s · %s", kit.FormatBytes(shot.GetBytes()), kit.Plural(int(shot.GetFiles()), "file", "files"))
			if name != when {
				meta = when + " · " + meta
			}
			desc := shot.GetProblem()
			if n := len(shot.GetFailed()); desc == "" && n > 0 {
				desc = kit.Plural(n, "file", "files") + " failed"
			}
			var snapOpts []kit.SplitOption
			if !corrupt {
				snapOpts = append(snapOpts, kit.SplitOption{ID: "restore", Label: "Restore", Run: func() { openRestore(name, "", shot.GetId()) }})
			}
			snapOpts = append(snapOpts, kit.SplitOption{ID: "remove", Label: "Remove", DividerBefore: len(snapOpts) > 0, Danger: true, Run: func() {
				ask(kit.ConfirmDialogProps{
					ID:           "snap-remove-confirm",
					Title:        "Remove snapshot \"" + name + "\"?",
					Message:      "This permanently deletes the snapshot from the server.",
					ConfirmLabel: "Remove",
				}, func() {
					run(15*time.Second, func(bg context.Context) (string, error) {
						_, err := svcs.Backup.RemoveSnapshot(bg, &backupv1.RemoveSnapshotRequest{Id: shot.GetId(), RequestId: rand.Text()})
						return "Removed snapshot " + name, err
					})
				})
			}})
			rows = append(rows, kit.ListRow(t, name, meta, desc,
				kit.SplitButton(kit.SplitButtonProps{
					ID:    "snap-verify-" + shot.GetId(),
					Label: "Verify",
					OnDefault: func() {
						setTask(BackupTaskDialogProps{Task: BackupVerify, Name: name, Snapshot: shot.GetId()})
					},
					Options: snapOpts,
				}),
			))
		}
		var pruneBtn element.Node
		if len(rows) > 0 {
			pruneBtn = kit.SecondaryBtn("snap-prune", "Prune", style.ToneAuto, func() {
				setPruneKeep("")
				setPrunePrompt(setBackupPrunePrompt{Kind: "snapshots"})
			})
		}
		take := func() {
			run(2*time.Minute, func(bg context.Context) (string, error) {
				resp, err := svcs.Backup.Snapshot(bg, &backupv1.SnapshotRequest{Label: strings.TrimSpace(label), RequestId: rand.Text()})
				if err != nil {
					return "", err
				}
				setLabel("")
				if resp.GetSnapshot() == nil {
					return "Nothing to snapshot", nil
				}
				return "Snapshot created", nil
			})
		}
		rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "snap-label", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(label, setLabel),
					},
					Placeholder: "Snapshot label (optional)...",
					OnSubmit:    func(string) { take() },
				},
			}),
			kit.PrimaryBtn("snap-create", "Create", style.Primary, take),
		))
		if card := kit.GroupCard(t, "Snapshots", fmt.Sprintf("Keeps the newest %d", snap.Snapshots.GetKept()), pruneBtn, rows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	nodes = append(nodes, kit.GroupCard(t, "Maintenance", "", nil,
		kit.ListRow(t, "Backup contents", "", "Files and sizes a full backup includes",
			kit.SecondaryBtn("backup-contents", "Preview", style.ToneAuto, func() {
				if !ready {
					return
				}
				update(func(s *backupsSnapshot) { s.Contents = nil })
				setShowContents(true)
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
					defer cancel()
					resp, err := svcs.Backup.Contents(bg, &backupv1.ContentsRequest{})
					if err != nil {
						setShowContents(false)
						notice(rt.DescribeError(err).Message)
						return
					}
					update(func(s *backupsSnapshot) { s.Contents = resp })
				}()
			}),
		),
		kit.ListRow(t, "Database check", "", "Checks every database for corruption",
			kit.SecondaryBtn("backup-check", "Run check", style.ToneAuto, func() {
				setTask(BackupTaskDialogProps{Task: BackupCheck})
			}),
		),
	))

	if createOpen {
		startCustomCreate := func() {
			var profs []string
			for _, part := range strings.Split(createProfs, ",") {
				if s := strings.TrimSpace(part); s != "" {
					profs = append(profs, s)
				}
			}
			runCreate(&backupv1.CreateRequest{
				Profiles: profs,
				Alone:    createAlone,
				Bare:     createBare,
				Output:   strings.TrimSpace(createOutput),
			})
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "backup-create-dialog",
			Title:    "Create backup archive",
			Subtitle: "Leave fields blank to back up all profiles and shared state.",
			MaxWidth: 66,
			OnClose:  func() { setCreateOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("backup-create-cancel", "Cancel", style.ToneAuto, func() { setCreateOpen(false) }),
				kit.PrimaryBtn("backup-create-confirm", "Create backup", style.Primary, startCustomCreate),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Profiles (comma-separated, optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "backup-create-profiles", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(createProfs, setCreateProfs),
						},
						Placeholder: "All profiles",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Output path on server (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "backup-create-output", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(createOutput, setCreateOutput),
						},
						Placeholder: "Default archives folder",
					},
				}),
			),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Exclude shared state", "", "Back up only the selected profile folders",
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{Props: component.Props{ID: "backup-create-alone"}, Value: state.Bind(createAlone, setCreateAlone)},
				}), false),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Exclude keys and secrets", "", "Create a bare archive without API keys or passwords",
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{Props: component.Props{ID: "backup-create-bare"}, Value: state.Bind(createBare, setCreateBare)},
				}), false),
		)))
	}

	if restorePrompt.Open {
		rp := restorePrompt
		closeRestore := func() { setRestorePrompt(setBackupRestorePrompt{}) }
		runRestore := func() {
			var profs []string
			for _, part := range strings.Split(restProfs, ",") {
				if s := strings.TrimSpace(part); s != "" {
					profs = append(profs, s)
				}
			}
			closeRestore()
			setTask(BackupTaskDialogProps{
				Task:     BackupRestore,
				Name:     rp.Name,
				Path:     rp.Path,
				Snapshot: rp.Snapshot,
				Profiles: profs,
				Alone:    restAlone,
				As:       strings.TrimSpace(restAs),
				Common:   restCommon,
			})
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "backup-restore-confirm",
			Title:    "Restore " + rp.Name + "?",
			Subtitle: "The current files are saved to a safety snapshot first.",
			MaxWidth: 66,
			OnClose:  closeRestore,
			Actions: []element.Node{
				kit.SecondaryBtn("backup-restore-confirm-cancel", "Cancel", style.ToneAuto, closeRestore),
				kit.PrimaryBtn("backup-restore-confirm-confirm", "Restore", style.Danger, runRestore),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			component.Text("This replaces the profiles and shared settings included in this backup.", style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			kit.Hairline(t, 1),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Profiles to restore (comma-separated, optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "backup-restore-profiles", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(restProfs, setRestProfs),
						},
						Placeholder: "All profiles in backup",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Restore single profile under new name (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "backup-restore-as", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(restAs, setRestAs),
						},
						Placeholder: "Keep original profile name",
					},
				}),
			),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Skip shared state", "", "Restore profile folders only",
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "backup-restore-alone"},
						Value: state.Bind(restAlone, func(v bool) {
							setRestAlone(v)
							if v {
								setRestCommon(false)
							}
						}),
					},
				}), false),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Shared state only", "", "Restore shared configuration without overwriting individual profiles",
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "backup-restore-common"},
						Value: state.Bind(restCommon, func(v bool) {
							setRestCommon(v)
							if v {
								setRestAlone(false)
							}
						}),
					},
				}), false),
		)))
	}

	if prunePrompt.Kind != "" {
		isSnaps := prunePrompt.Kind == "snapshots"
		dlgID := "backup-prune-confirm"
		title := "Prune archives?"
		msg := "This permanently deletes the oldest archives over the retention limit."
		if isSnaps {
			dlgID = "snap-prune-confirm"
			title = "Prune snapshots?"
			msg = fmt.Sprintf("This permanently deletes the oldest snapshots and keeps the newest %d (or the override below).", snap.Snapshots.GetKept())
		}
		closePrune := func() { setPrunePrompt(setBackupPrunePrompt{}) }
		runPrune := func() {
			var keep int32
			if s := strings.TrimSpace(pruneKeep); s != "" {
				n, err := strconv.Atoi(s)
				if err != nil || n < 0 {
					notice("Enter a non-negative number of items to keep.")
					return
				}
				keep = int32(n)
			}
			closePrune()
			if isSnaps {
				run(time.Minute, func(bg context.Context) (string, error) {
					resp, err := svcs.Backup.PruneSnapshots(bg, &backupv1.PruneSnapshotsRequest{Keep: keep, RequestId: rand.Text()})
					return prunedNotice(int(resp.GetRemoved()), "snapshot", "snapshots"), err
				})
			} else {
				run(time.Minute, func(bg context.Context) (string, error) {
					resp, err := svcs.Backup.Prune(bg, &backupv1.PruneRequest{Keep: keep, RequestId: rand.Text()})
					return prunedNotice(len(resp.GetRemoved()), "archive", "archives"), err
				})
			}
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       dlgID,
			Title:    title,
			MaxWidth: 56,
			OnClose:  closePrune,
			Actions: []element.Node{
				kit.SecondaryBtn(dlgID+"-cancel", "Cancel", style.ToneAuto, closePrune),
				kit.PrimaryBtn(dlgID+"-confirm", "Prune", style.Danger, runPrune),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			component.Text(msg, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Keep count override (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: dlgID + "-keep", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(pruneKeep, setPruneKeep),
						},
						Placeholder: "Default retention limit",
						OnSubmit:    func(string) { runPrune() },
					},
				}),
			),
		)))
	}

	if showContents {
		body := []element.Node{kit.LoadingRow(t, "Reading backup contents...")}
		sub := ""
		if snap.Contents != nil {
			body = nil
			sub = fmt.Sprintf("%s · %s", kit.Plural(int(snap.Contents.GetFiles()), "file", "files"), kit.FormatBytes(snap.Contents.GetBytes()))
			for i, part := range snap.Contents.GetParts() {
				if i > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				lbl := part.GetTitle()
				body = append(body, component.Row(component.Props{Width: style.Full, Gap: 2, JustifyContent: style.SpaceBetween, FlexShrink: style.Off},
					component.Text(lbl, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
					component.Text(fmt.Sprintf("%s · %s", kit.Plural(int(part.GetFiles()), "file", "files"), kit.FormatBytes(part.GetBytes())),
						style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
				))
			}
			if left := snap.Contents.GetLeft(); len(left) > 0 {
				body = append(body, component.Text("Excluded in settings: "+strings.Join(left, ", "),
					style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord, Padding: style.Edges{Top: 1}}))
			}
		}
		closeContents := func() { setShowContents(false) }
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "backup-contents-dialog",
			Title:    "Backup contents",
			Subtitle: sub,
			MaxWidth: 68,
			OnClose:  closeContents,
			Actions:  []element.Node{kit.SecondaryBtn("backup-contents-done", "Close", style.ToneAuto, closeContents)},
		}, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, body...)))
	}
	if task.Task != "" {
		task.Runtime = p.Runtime
		task.OnClose = func() { setTask(BackupTaskDialogProps{}) }
		task.OnUndo = func(undoSnapshot string) {
			setTask(BackupTaskDialogProps{Task: BackupRestore, Name: "Undo (" + undoSnapshot + ")", Snapshot: undoSnapshot})
		}
		task.OnDone = func() {
			if p.OnReload != nil {
				p.OnReload()
			}
			loadSnapshots()
		}
		// Keyed so a list change above it never restarts the task.
		nodes = append(nodes, BackupTaskDialog(task).Key("backup-task"))
	}
	if confirm.ID != "" {
		nodes = append(nodes, kit.ConfirmDialog(t, confirm))
	}
	if archiveAct != "" {
		nodes = append(nodes, ArchiveDialog(ArchiveDialogProps{
			Runtime: p.Runtime,
			Action:  archiveAct,
			Target:  archiveTgt,
			OnClose: func() { setArchiveAct(""); setArchiveTgt("") },
			OnDone: func(msg string) {
				setArchiveAct("")
				setArchiveTgt("")
				notice(msg)
				if p.OnReload != nil {
					p.OnReload()
				}
				loadSnapshots()
			},
		}).Key("backup-archive-dlg"))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

func setBackupReasonLabel(r string) string {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "hand":
		return "Manual"
	case "schedule":
		return "Scheduled"
	case "update":
		return "Pre-update"
	case "restore", "pre_restore":
		return "Pre-restore"
	default:
		return r
	}
}

func setBackupSignerTag(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "own":
		return "Signed"
	case "trusted":
		return "Trusted"
	case "other":
		return "Other host"
	case "forged":
		return "Invalid signature"
	case "unsigned":
		return "Unsigned"
	default:
		return ""
	}
}

func prunedNotice(n int, singular, plural string) string {
	if n == 0 {
		return "No " + plural + " over the retention limit"
	}
	return "Removed " + kit.Plural(n, singular, plural)
}
