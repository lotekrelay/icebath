package views

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type checkpointDiffDialogProps struct {
	Runtime       *rt.Runtime
	SessionID     string
	Checkpoint    *checkpointsv1.Checkpoint
	OnRestore     func()
	OnRestoreFile func(file string)
	OnClose       func()
}

func conDiffFiles(patch string) []string {
	var files []string
	seen := map[string]bool{}
	for _, ln := range strings.Split(patch, "\n") {
		var name string
		if strings.HasPrefix(ln, "diff --git ") {
			parts := strings.Fields(ln)
			if len(parts) >= 4 {
				name = strings.TrimPrefix(parts[3], "b/")
			}
		} else if strings.HasPrefix(ln, "+++ b/") {
			name = strings.TrimPrefix(ln, "+++ b/")
		}
		if name != "" && name != "/dev/null" && !seen[name] {
			seen[name] = true
			files = append(files, name)
		}
	}
	return files
}

// checkpointDiffDialog shows what changed in the workspace since a checkpoint.
var checkpointDiffDialog = component.New(func(c *state.Ctx, p checkpointDiffDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	resp, setResp := state.UseState[*checkpointsv1.DiffResponse](c, nil)
	errText, setErrText := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Checkpoints == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Checkpoints.Diff(bg, &checkpointsv1.DiffRequest{SessionId: p.SessionID, Checkpoint: p.Checkpoint.GetHash()})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.SessionID, p.Checkpoint.GetHash()))

	var body []element.Node
	switch {
	case errText != "":
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case resp == nil:
		body = append(body, kit.LoadingRow(t, "Loading changes..."))
	case strings.TrimSpace(resp.GetDiff()) == "":
		body = append(body, component.Text("No changes since this checkpoint", style.Style{FG: t.FGSecondary}))
	default:
		if stat := strings.ReplaceAll(strings.TrimSpace(resp.GetStat()), "\n ", "\n"); stat != "" {
			body = append(body, component.Text(stat, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if p.OnRestoreFile != nil {
			if changedFiles := conDiffFiles(resp.GetDiff()); len(changedFiles) > 0 {
				body = append(body, kit.Hairline(t, 1),
					component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, FlexShrink: style.Off},
						component.Text("Restore single file", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
						component.Text(kit.Plural(len(changedFiles), "file", "files"), style.Style{FG: t.FGSecondary}),
					),
				)
				for i, fName := range changedFiles {
					file := fName
					if i > 0 {
						body = append(body, kit.Hairline(t, 1))
					}
					body = append(body, kit.ListRow(t, file, "", "",
						kit.SecondaryBtn(fmt.Sprintf("cp-diff-file-%d", i), "Restore file", style.Danger, func() {
							p.OnRestoreFile(file)
						}),
					))
				}
				body = append(body, kit.Hairline(t, 1))
			}
		}
		body = append(body, component.DiffView(component.DiffViewProps{
			Props:    component.Props{Width: style.Full},
			Patch:    resp.GetDiff(),
			WordDiff: true,
		}))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "cp-diff-dialog",
		Title:    "Changes since " + p.Checkpoint.GetShort(),
		Subtitle: p.Checkpoint.GetReason(),
		MaxWidth: 110,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("cp-diff-restore", "Restore", style.Danger, p.OnRestore),
			kit.PrimaryBtn("cp-diff-close", "Close", style.Primary, p.OnClose),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// CheckpointsDialogProps configures Chat's inline File undo (checkpoints) modal.
type CheckpointsDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
}

type cpDialogSnap struct {
	Rev         uint64
	Loaded      bool
	Err         string
	List        *checkpointsv1.ListResponse
	LastRestore *checkpointsv1.RestoreResponse
}

// CheckpointsDialog opens workspace file checkpoints directly over Chat so users can inspect diffs and undo edits in 1 click.
var CheckpointsDialog = component.New(func(c *state.Ctx, p CheckpointsDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	sessSnap := state.Use(c, p.Runtime.SessionStore)
	storeRef := state.UseRef(c, state.NewStore(cpDialogSnap{}))
	snap := state.Use(c, storeRef.Current)
	diffCP, setDiffCP := state.UseState[*checkpointsv1.Checkpoint](c, nil)
	confirmCP, setConfirmCP := state.UseState[*checkpointsv1.Checkpoint](c, nil)
	confirmFile, setConfirmFile := state.UseState(c, "")
	confirmAll, setConfirmAll := state.UseState(c, false)
	reloadTick, setReloadTick := state.UseState(c, 0)

	svcs := p.Runtime.Services()
	sid := sessSnap.SessionID

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Checkpoints == nil || strings.TrimSpace(sid) == "" {
			storeRef.Current.Set(cpDialogSnap{Rev: storeRef.Current.Get().Rev + 1, Loaded: true})
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Checkpoints.List(ctx, &checkpointsv1.ListRequest{SessionId: sid})
			if ctx.Err() == context.Canceled {
				return
			}
			cur := storeRef.Current.Get()
			cur.Rev++
			cur.Loaded = true
			if err != nil {
				cur.Err = rt.DescribeError(err).Message
			} else {
				cur.Err = ""
				cur.List = resp
			}
			storeRef.Current.Set(cur)
		}()
		return cancel
	}, state.On(p.Runtime, sid, reloadTick))

	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	doRestore := func(hash, short, file string, all bool) {
		if svcs == nil || svcs.Checkpoints == nil {
			return
		}
		if sessSnap.Busy {
			notice("Wait for the current response to finish before restoring files.")
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.Checkpoints.Restore(bg, &checkpointsv1.RestoreRequest{
				SessionId:  sid,
				Checkpoint: hash,
				File:       file,
				All:        all,
				RequestId:  rand.Text(),
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			cur := storeRef.Current.Get()
			cur.Rev++
			cur.LastRestore = resp
			storeRef.Current.Set(cur)
			notice("Restored checkpoint " + short)
			setReloadTick(reloadTick + 1)
		}()
	}

	var body []element.Node
	if svcs == nil || svcs.Checkpoints == nil {
		body = append(body, kit.EmptyState(t, "Server not connected", "Start or connect to an Icebath server to inspect file checkpoints.", nil))
	} else if !snap.Loaded {
		body = append(body, kit.LoadingRow(t, "Loading file checkpoints..."))
	} else {
		if snap.Err != "" {
			body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if lr := snap.LastRestore; lr != nil {
			var undoBtn element.Node
			if safety := strings.TrimSpace(lr.GetSafety()); safety != "" {
				undoBtn = kit.SecondaryBtn("cp-dlg-undo-restore", "Undo restore", style.Warning, func() {
					doRestore(safety, safety, "", true)
				})
			}
			body = append(body, kit.TintPanel(t, style.Success, 2, 0,
				kit.ListRow(t, "Restored "+lr.GetRestoredTo(), "", fmt.Sprintf("%s restored · %s deleted",
					kit.Plural(len(lr.GetRestored()), "file", "files"),
					kit.Plural(len(lr.GetDeleted()), "file", "files")), undoBtn),
			))
		}
		cps := snap.List.GetCheckpoints()
		if strings.TrimSpace(sid) == "" {
			body = append(body, kit.EmptyState(t, "No active session", "Start or open a session with agent file edits to inspect diffs and restore checkpoints.", nil))
		} else if len(cps) == 0 && snap.Err == "" {
			body = append(body, kit.EmptyState(t, "No file checkpoints yet", "Checkpoints are captured automatically before the agent edits workspace files.", nil))
		} else if len(cps) > 0 {
			var cpRows []element.Node
			for i, cpItem := range cps {
				cp := cpItem
				when := ""
				if cp.GetWhen() != nil {
					when = cp.GetWhen().AsTime().Local().Format("Jan 2 15:04")
				}
				meta := fmt.Sprintf("%s · +%d -%d", kit.Plural(int(cp.GetFiles()), "file", "files"), cp.GetInsertions(), cp.GetDeletions())
				if when != "" {
					meta = when + " · " + meta
				}
				cpRows = append(cpRows, kit.ListRow(t, cp.GetShort(), meta, cp.GetReason(),
					kit.SecondaryBtn(fmt.Sprintf("cp-dlg-diff-%d", i), "Diff", style.ToneAuto, func() { setDiffCP(cp) }),
					kit.SecondaryBtn(fmt.Sprintf("cp-dlg-restore-%d", i), "Restore", style.Danger, func() {
						if sessSnap.Busy {
							notice("Wait for the current response to finish before restoring files.")
							return
						}
						setConfirmFile("")
						setConfirmAll(false)
						setConfirmCP(cp)
					}),
				))
			}
			body = append(body, kit.GroupCard(t, "Checkpoints", kit.Plural(len(cpRows), "snapshot", "snapshots"), nil, cpRows...))
		}
		body = append(body, checkpointStorePanel(checkpointStorePanelProps{
			Runtime:   p.Runtime,
			Listed:    snap.List,
			OnChanged: func() { setReloadTick(reloadTick + 1) },
			OnNotice:  p.OnNotice,
		}))
	}

	sub := "Revert workspace edits captured before agent changes"
	if dir := strings.TrimSpace(snap.List.GetDirectory()); dir != "" {
		sub = dir
	}
	nodes := []element.Node{
		kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "checkpoints-dialog",
			Title:    "File undo",
			Subtitle: sub,
			MaxWidth: 84,
			OnClose:  p.OnClose,
			Actions:  []element.Node{kit.SecondaryBtn("checkpoints-dialog-done", "Close", style.ToneAuto, p.OnClose)},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...)),
	}
	if diffCP != nil {
		chk := diffCP
		nodes = append(nodes, checkpointDiffDialog(checkpointDiffDialogProps{
			Runtime:    p.Runtime,
			SessionID:  sid,
			Checkpoint: chk,
			OnRestore: func() {
				if sessSnap.Busy {
					notice("Wait for the current response to finish before restoring files.")
					return
				}
				setConfirmFile("")
				setConfirmAll(false)
				setConfirmCP(chk)
			},
			OnRestoreFile: func(file string) {
				if sessSnap.Busy {
					notice("Wait for the current response to finish before restoring files.")
					return
				}
				setConfirmFile(file)
				setConfirmAll(false)
				setConfirmCP(chk)
			},
			OnClose: func() { setDiffCP(nil) },
		}))
	}
	if confirmCP != nil {
		chk := confirmCP
		tf := confirmFile
		title := "Restore workspace to " + chk.GetShort() + "?"
		msg := fmt.Sprintf("Reverts %s (+%d -%d) to this checkpoint.", kit.Plural(int(chk.GetFiles()), "file", "files"), chk.GetInsertions(), chk.GetDeletions())
		if tf != "" {
			title = "Restore " + tf + "?"
			msg = fmt.Sprintf("Restores %s to checkpoint %s.", tf, chk.GetShort())
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "cp-dlg-confirm",
			Title:    title,
			Subtitle: chk.GetReason(),
			MaxWidth: 66,
			OnClose:  func() { setConfirmCP(nil); setConfirmFile("") },
			Actions: []element.Node{
				kit.SecondaryBtn("cp-dlg-confirm-cancel", "Cancel", style.ToneAuto, func() { setConfirmCP(nil); setConfirmFile("") }),
				kit.PrimaryBtn("cp-dlg-confirm-ok", "Restore", style.Danger, func() {
					all := confirmAll
					setConfirmCP(nil)
					setConfirmFile("")
					setDiffCP(nil)
					doRestore(chk.GetHash(), chk.GetShort(), tf, all)
				}),
			},
		},
			component.Text(msg, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			kit.SettingRow(t, "Also overwrite my edits", "", "When off, files you edited since this checkpoint are preserved.",
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "cp-dlg-restore-all"},
						Value: state.Bind(confirmAll, setConfirmAll),
					},
				}), false),
		))
	}
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, nodes...)
})

type checkpointStorePanelProps struct {
	Runtime   *rt.Runtime
	Listed    *checkpointsv1.ListResponse // reloads the store when the list was refreshed
	OnChanged func()
	OnNotice  func(string)
}

// checkpointStorePanel shows the profile's checkpoint store with Prune and Clear.
var checkpointStorePanel = component.New(func(c *state.Ctx, p checkpointStorePanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	status, setStatus := state.UseState[*checkpointsv1.StatusResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	reloads, setReloads := state.UseState(c, 0)
	confirmClear, setConfirmClear := state.UseState(c, false)
	pruneOpen, setPruneOpen := state.UseState(c, false)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Checkpoints == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Checkpoints.Status(bg, &checkpointsv1.StatusRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setStatus(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Listed, reloads))

	if errText != "" {
		return kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		)
	}
	if status == nil {
		return kit.LoadingRow(t, "Loading checkpoint store...")
	}
	changed := func() {
		setReloads(reloads + 1)
		if p.OnChanged != nil {
			p.OnChanged()
		}
	}

	var acts []element.Node
	if status.GetExists() {
		acts = append(acts,
			kit.SecondaryBtn("cp-prune", "Prune", style.ToneAuto, func() { setPruneOpen(true) }),
			kit.SecondaryBtn("cp-clear", "Clear all", style.Danger, func() { setConfirmClear(true) }),
		)
	}
	rows := []element.Node{
		kit.ListRow(t, "Checkpoint store", kit.FormatBytes(status.GetTotalBytes()), status.GetBase(), acts...),
	}
	if status.GetFootprint() != "" {
		rows = append(rows, kit.StatusRow(t.Warning, t.FGSecondary, status.GetFootprint()))
	}
	for _, pr := range status.GetProjects() {
		rows = append(rows, checkpointProjectRow(t, pr))
	}
	nodes := []element.Node{
		kit.GroupCard(t, "Storage", kit.Plural(len(status.GetProjects()), "project", "projects"),
			kit.SecondaryBtn("cp-refresh", "Refresh", style.ToneAuto, changed), rows...),
	}
	if pruneOpen {
		nodes = append(nodes, checkpointPruneDialog(checkpointPruneDialogProps{
			Runtime:  p.Runtime,
			OnClose:  func() { setPruneOpen(false) },
			OnNotice: p.OnNotice,
			OnDone:   changed,
		}))
	}
	if confirmClear {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "cp-clear-confirm",
			Title:        "Delete all checkpoints?",
			Message:      "This permanently deletes all checkpoints in this profile.",
			ConfirmLabel: "Delete all",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmClear(false) },
			OnConfirm: func() {
				setConfirmClear(false)
				svcs := p.Runtime.Services()
				if svcs == nil || svcs.Checkpoints == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
					defer cancel()
					resp, err := svcs.Checkpoints.Clear(bg, &checkpointsv1.ClearRequest{RequestId: rand.Text()})
					if p.OnNotice != nil {
						if err != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else {
							p.OnNotice("Deleted all checkpoints, freed " + kit.FormatBytes(resp.GetFreed()))
						}
					}
					changed()
				}()
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

func checkpointProjectRow(t style.Theme, pr *checkpointsv1.Project, right ...element.Node) element.Node {
	dot := t.Success
	desc := kit.Plural(int(pr.GetCommits()), "checkpoint", "checkpoints")
	if pr.GetTouched() != nil {
		desc += " · last " + pr.GetTouched().AsTime().Local().Format("Jan 2 2006")
	}
	if !pr.GetExists() {
		dot = t.Warning
		desc += " · folder missing"
	}
	return kit.DotListRow(t, dot, pr.GetWorkdir(), "", desc, right...)
}

type checkpointPruneDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnDone   func()
	OnNotice func(string)
}

// checkpointPruneDialog previews a prune with CheckpointService.Prune dry runs before deleting anything.
var checkpointPruneDialog = component.New(func(c *state.Ctx, p checkpointPruneDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	days, setDays := state.UseState(c, "")
	size, setSize := state.UseState(c, "")
	picked, setPicked := state.UseState(c, []string(nil))
	plan, setPlan := state.UseState[*checkpointsv1.PruneResponse](c, nil)
	plannedReq, setPlannedReq := state.UseState[*checkpointsv1.PruneRequest](c, nil)
	errText, setErrText := state.UseState(c, "")
	confirm, setConfirm := state.UseState(c, false)
	limits := state.UseDebounce(c, days+"/"+size, 250*time.Millisecond)
	limitsPending := days+"/"+size != limits

	buildRequest := func(daysVal, sizeVal string, confirmed []string, dry bool) (*checkpointsv1.PruneRequest, bool) {
		req := &checkpointsv1.PruneRequest{DryRun: dry, Confirmed: slices.Clone(confirmed)}
		if v := strings.TrimSpace(daysVal); v != "" {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil || n < 0 {
				return nil, false
			}
			n32 := int32(n)
			req.RetentionDays = &n32
		}
		if v := strings.TrimSpace(sizeVal); v != "" {
			n, err := strconv.ParseInt(v, 10, 32)
			if err != nil || n < 0 {
				return nil, false
			}
			n32 := int32(n)
			req.MaxSizeMb = &n32
		}
		return req, true
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		dVal, sVal, _ := strings.Cut(limits, "/")
		req, ok := buildRequest(dVal, sVal, picked, true)
		if !ok {
			setErrText("Enter whole numbers, 0 or more")
			setPlannedReq(nil)
			return nil
		}
		if svcs == nil || svcs.Checkpoints == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Checkpoints.Prune(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setPlan(resp)
			// Snapshot the exact request parameters previewed so OnConfirm cannot race with new typing.
			execReq := &checkpointsv1.PruneRequest{
				RetentionDays: req.RetentionDays,
				MaxSizeMb:     req.MaxSizeMb,
				Confirmed:     slices.Clone(req.Confirmed),
				DryRun:        false,
			}
			setPlannedReq(execReq)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, limits, strings.Join(picked, ",")))

	if confirm && plan != nil && plannedReq != nil {
		msg := fmt.Sprintf("This permanently deletes checkpoints for %s.", kit.Plural(len(plan.GetDeleted()), "project", "projects"))
		if plan.GetOver() > 0 {
			msg += fmt.Sprintf(" Oldest checkpoints will be removed to free %s.", kit.FormatBytes(plan.GetOver()))
		}
		execReq := &checkpointsv1.PruneRequest{
			RetentionDays: plannedReq.RetentionDays,
			MaxSizeMb:     plannedReq.MaxSizeMb,
			Confirmed:     slices.Clone(plannedReq.Confirmed),
			DryRun:        false,
			RequestId:     rand.Text(),
		}
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "cp-prune-confirm",
			Title:        "Prune checkpoints?",
			Message:      msg,
			ConfirmLabel: "Prune",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(false) },
			OnConfirm: func() {
				svcs := p.Runtime.Services()
				p.OnClose()
				if svcs == nil || svcs.Checkpoints == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
					defer cancel()
					resp, err := svcs.Checkpoints.Prune(bg, execReq)
					if p.OnNotice != nil {
						switch {
						case err != nil:
							p.OnNotice(rt.DescribeError(err).Message)
						case resp.GetErrors() > 0:
							p.OnNotice(fmt.Sprintf("Pruned %s, %d failed. See the server log.", kit.Plural(len(resp.GetDeleted()), "project", "projects"), resp.GetErrors()))
						default:
							p.OnNotice(fmt.Sprintf("Pruned %s, freed %s", kit.Plural(len(resp.GetDeleted()), "project", "projects"), kit.FormatBytes(resp.GetFreed())))
						}
					}
					p.OnDone()
				}()
			},
		})
	}

	input := func(id, label, placeholder, val string, set func(string)) element.Node {
		return component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0},
			component.Text(label, style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat},
						Value: state.Bind(val, set),
					},
					Placeholder: placeholder,
				},
			}),
		)
	}
	daysHint, sizeHint := "", ""
	if plan != nil {
		daysHint = fmt.Sprintf("%d", plan.GetRetentionDays())
		sizeHint = fmt.Sprintf("%d", plan.GetMaxSizeMb())
	}
	body := []element.Node{
		component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.End},
			input("cp-prune-days", "Unused for (days, 0 = forever)", daysHint, days, setDays),
			input("cp-prune-size", "Size limit in MB (0 = none)", sizeHint, size, setSize),
		),
		kit.Hairline(t, 1),
	}
	canPrune := false
	switch {
	case errText != "":
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case plan == nil || limitsPending:
		body = append(body, kit.LoadingRow(t, "Checking projects..."))
	default:
		canPrune = len(plan.GetDeleted()) > 0 || plan.GetOver() > 0
		sum := "Nothing to prune"
		if canPrune {
			sum = fmt.Sprintf("%d of %s will be deleted", len(plan.GetDeleted()), kit.Plural(int(plan.GetScanned()), "project", "projects"))
			if plan.GetOver() > 0 {
				sum += " · " + kit.FormatBytes(plan.GetOver()) + " over the size limit"
			}
		}
		body = append(body, component.Text(sum, style.Style{FG: t.FG}))
		listed := map[string]bool{}
		row := func(pr *checkpointsv1.Project) element.Node {
			if pr.GetExists() {
				return checkpointProjectRow(t, pr)
			}
			hash := pr.GetHash()
			return checkpointProjectRow(t, pr, component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "cp-prune-pick-" + hash},
					Value: state.Bind(slices.Contains(picked, hash), func(on bool) {
						next := slices.DeleteFunc(slices.Clone(picked), func(h string) bool { return h == hash })
						if on {
							next = append(next, hash)
						}
						setPicked(next)
					}),
				},
			}))
		}
		rowCount := 0
		for _, pr := range plan.GetDeleted() {
			listed[pr.GetHash()] = true
			if rowCount > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			body = append(body, row(pr))
			rowCount++
		}
		for _, pr := range plan.GetMissing() {
			if !listed[pr.GetHash()] {
				if rowCount > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				body = append(body, row(pr))
				rowCount++
			}
		}
		if len(plan.GetMissing()) > 0 {
			body = append(body, component.Text("Select a missing project to delete its checkpoints (check that its drive or network share isn't just disconnected)", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
	}
	acts := []element.Node{kit.SecondaryBtn("cp-prune-cancel", "Cancel", style.ToneAuto, p.OnClose)}
	if canPrune && errText == "" && !limitsPending && plannedReq != nil {
		acts = append(acts, kit.PrimaryBtn("cp-prune-run", "Prune", style.Danger, func() { setConfirm(true) }))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "cp-prune-dialog",
		Title:    "Prune checkpoints",
		MaxWidth: 72,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
