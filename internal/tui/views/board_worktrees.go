package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// worktreeLine splits one line of "git worktree list" into path and branch.
var worktreeLine = regexp.MustCompile(`^(.+?) +[0-9a-f]{7,40} (?:\[(.+?)\])?`)

// worktreeLines renders the git worktree listing, formatting the main checkout and every worktree cleanly.
func boardMainWorktreePath(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	if m := worktreeLine.FindStringSubmatch(lines[0]); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func worktreeLines(t style.Theme, repo string, lines []string, audit *worktreesv1.AuditResponse, onOpen func(*worktreesv1.Tree)) []element.Node {
	var rows []element.Node
	for i, ln := range lines {
		var row element.Node
		for _, rec := range audit.GetTrees() {
			if !strings.HasPrefix(ln, rec.GetPath()+" ") {
				continue
			}
			dot := t.Success
			if rec.GetVerdict() != "keep" {
				dot = t.FGDisabled
			}
			meta := projectJoin(rec.GetBranch(), rec.GetKind())
			if rec.GetKind() == "" && rec.GetManaged() {
				meta = projectJoin(meta, "managed")
			}
			tree := &worktreesv1.Tree{Path: rec.GetPath(), Branch: rec.GetBranch(), Repo: audit.GetRepo()}
			row = kit.DotListRow(t, dot, rec.GetName(), meta, rec.GetReason(),
				kit.SecondaryBtn(fmt.Sprintf("wt-open-%d", i), "Open", style.ToneAuto, func() { onOpen(tree) }))
		}
		for _, ext := range audit.GetExternal() {
			if !strings.HasPrefix(ln, ext.GetPath()+" ") {
				continue
			}
			dot, meta := t.Success, ext.GetBranch()
			if ext.GetLocked() {
				meta = projectJoin(meta, "locked")
			}
			if ext.GetMissing() {
				dot = t.Danger
				meta = projectJoin(meta, "missing")
			}
			tree := &worktreesv1.Tree{Path: ext.GetPath(), Branch: ext.GetBranch(), Repo: audit.GetRepo()}
			row = kit.DotListRow(t, dot, projectPath(ext.GetPath()), meta, "",
				kit.SecondaryBtn(fmt.Sprintf("wt-open-%d", i), "Open", style.ToneAuto, func() { onOpen(tree) }))
		}
		if m := worktreeLine.FindStringSubmatch(ln); row == nil && m != nil {
			if i == 0 {
				row = kit.DotListRow(t, t.Primary, projectPath(m[1]), projectJoin(m[2], "primary checkout"), "")
			} else {
				tree := &worktreesv1.Tree{Path: m[1], Branch: m[2], Repo: repo}
				row = kit.DotListRow(t, t.Success, projectPath(m[1]), m[2], "",
					kit.SecondaryBtn(fmt.Sprintf("wt-open-%d", i), "Open", style.ToneAuto, func() { onOpen(tree) }))
			}
		}
		if row == nil {
			row = component.Text(projectPath(ln), style.Style{FG: t.FG, TextWrap: style.WrapWord})
		}
		rows = append(rows, row)
	}
	return rows
}

// worktreesPanelProps configures local branches, session worktrees, archives, and the worktree dialogs.
type worktreesPanelProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	Folder     string
	Audit      *worktreesv1.AuditResponse
	OpenTree   *worktreesv1.Tree
	NewTree    bool
	PruneOpen  bool
	PruneScope string
	OnOpen     func(*worktreesv1.Tree)
	OnNew      func(open bool)
	OnPrune    func(open bool, scope string)
	OnFolder   func(string)
	OnReload   func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// worktreesPanel renders local branches, session worktrees, archives, and worktree dialogs.
var worktreesPanel = component.New(func(c *state.Ctx, p worktreesPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	pickedSession, setPickedSession := state.UseState(c, "")
	owned, setOwned := state.UseState[*worktreesv1.OwnedResponse](c, nil)
	rev, setRev := state.UseState(c, 0)
	busy, setBusy := state.UseState(c, false)
	sessionNew, setSessionNew := state.UseState(c, false)
	finishOpen, setFinishOpen := state.UseState(c, false)
	restore, setRestore := state.UseState[*worktreesv1.Archive](c, nil)
	restorePath, setRestorePath := state.UseState(c, "")
	opCancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelOp := func() {
		if opCancelRef.Current != nil {
			opCancelRef.Current()
			opCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelOp() }
	}, state.OnMount)

	targetSession := pickedSession
	if targetSession == "" {
		targetSession = sess.SessionID
	}
	if targetSession != "" && targetSession != sess.SessionID && !slices.ContainsFunc(shellSnap.Sessions, func(s *sessionsv1.Session) bool { return s.GetId() == targetSession }) {
		targetSession = sess.SessionID
	}
	if targetSession == "" && len(shellSnap.Sessions) > 0 {
		targetSession = shellSnap.Sessions[0].GetId()
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Worktrees == nil || targetSession == "" {
			setOwned(nil)
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Worktrees.Owned(ctx, &worktreesv1.OwnedRequest{SessionId: targetSession})
			if err == nil && ctx.Err() == nil {
				setOwned(resp)
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, targetSession, p.Audit, rev))

	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Worktrees == nil {
		return nil
	}
	notice := func(msg string) {
		if p.OnNotice != nil && msg != "" {
			p.OnNotice(msg)
		}
	}
	reload := func() {
		setRev(rev + 1)
		p.OnReload()
	}

	var nodes []element.Node

	// Local Branches card
	if branches := p.Audit.GetBranches(); len(branches) > 0 {
		var branchRows []element.Node
		deletable := 0
		for _, br := range branches {
			dot := t.Success
			if br.GetVerdict() == "delete" {
				dot = t.Warning
				deletable++
			}
			branchRows = append(branchRows, kit.DotListRow(t, dot, br.GetName(), br.GetVerdict(), br.GetReason()))
		}
		var brAct element.Node
		if deletable > 0 && p.OnPrune != nil {
			brAct = kit.SecondaryBtn("wt-prune-branches", "Delete merged branches", style.Danger, func() {
				p.OnPrune(true, "branches")
			})
		}
		nodes = append(nodes, kit.GroupCard(t, "Local branches", kit.Plural(len(branches), "branch", "branches"), brAct, branchRows...))
	}

	// Session worktrees card (accessible from Welcome screen via session picker too)
	if targetSession != "" || len(shellSnap.Sessions) > 0 {
		var rows []element.Node
		if len(shellSnap.Sessions) > 1 {
			var sessOpts []component.Choice[string]
			for _, s := range shellSnap.Sessions {
				lbl := cmp.Or(s.GetTitle(), s.GetId())
				if s.GetId() == sess.SessionID {
					lbl += " (active)"
				}
				sessOpts = append(sessOpts, component.Choice[string]{Item: component.Item{ID: s.GetId(), Label: lbl}, Value: s.GetId()})
			}
			rows = append(rows, boardField(t, "Session", boardSelect("wt-session-select", targetSession, setPickedSession, sessOpts, style.Full)))
		}
		missing := false
		var treeRows []element.Node
		for i, o := range owned.GetTrees() {
			own := o
			tree := own.GetTree()
			dot := t.Success
			var right []element.Node
			if own.GetPresent() {
				if own.GetState() != "" {
					dot = t.Warning
				}
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("wt-own-open-%d", i), "Open", style.ToneAuto, func() { p.OnOpen(tree) }))
			} else {
				dot = t.FGDisabled
				missing = true
			}
			meta := tree.GetBranch()
			if own.GetStarted() {
				meta = projectJoin(meta, "session start")
			}
			if own.GetPresent() {
				meta = projectJoin(meta, worktreeState(own.GetState()))
			}
			desc := ""
			if own.GetBase() != "" {
				desc = boardFormatWorktreeBase(own.GetBase())
			}
			if done := own.GetSettled(); done != nil {
				desc = projectJoin(done.GetOutcome(), done.GetReason(), projectAge(done.GetAt()))
			}
			treeRows = append(treeRows, kit.DotListRow(t, dot, filepath.Base(tree.GetPath()), meta, desc, right...))
		}
		if len(treeRows) == 0 {
			rows = append(rows, component.Text("No worktrees in this session", style.Style{FG: t.FGSecondary}))
		} else {
			rows = append(rows, treeRows...)
		}
		acts := []element.Node{}
		if missing {
			acts = append(acts, kit.SecondaryBtn("wt-recreate", "Recreate", style.ToneAuto, func() {
				if busy || targetSession == "" {
					return
				}
				setBusy(true)
				cancelOp()
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
				opCancelRef.Current = cancel
				go func() {
					defer cancel()
					resp, err := svcs.Worktrees.Recreate(bg, &worktreesv1.RecreateRequest{
						SessionId: targetSession,
						RequestId: rand.Text(),
					})
					if bg.Err() == context.Canceled {
						return
					}
					setBusy(false)
					switch {
					case err != nil:
						notice(rt.DescribeError(err).Message)
					case resp.GetPath() == "":
						notice("Session worktree already exists.")
					default:
						notice("Recreated " + projectPath(resp.GetPath()))
					}
					reload()
				}()
			}))
		}
		if len(owned.GetTrees()) > 0 {
			acts = append(acts, kit.SecondaryBtn("wt-finish", "Clean up", style.ToneAuto, func() { setFinishOpen(true) }))
		}
		acts = append(acts, kit.SecondaryBtn("wt-session-new", "+ Worktree", style.Primary, func() { setSessionNew(true) }))
		nodes = append(nodes, kit.GroupCard(t, "Session worktrees", "",
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...), rows...))
	}

	var archives []element.Node
	for i, a := range p.Audit.GetArchives() {
		arc := a
		archives = append(archives, kit.ListRow(t, arc.GetName(), projectJoin(arc.GetBranch(), projectAge(arc.GetCreated())), arc.GetReason(),
			kit.SecondaryBtn(fmt.Sprintf("wt-restore-%d", i), "Restore", style.ToneAuto, func() {
				setRestorePath(arc.GetPath())
				setRestore(arc)
			}),
		))
	}
	if card := kit.GroupCard(t, "Archived worktrees", "", nil, archives...); card != nil {
		nodes = append(nodes, card)
	}

	// Cards come and go on reload, so dialogs sit beside them to keep their state.
	cards := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
	nodes = nil

	if p.OpenTree != nil {
		nodes = append(nodes, worktreeDialog(worktreeDialogProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			SessionID:  targetSession,
			Tree:       p.OpenTree,
			Audit:      p.Audit,
			OnClose:    func() { p.OnOpen(nil) },
			OnReload:   reload,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		}))
	}
	if p.NewTree || sessionNew {
		nodes = append(nodes, newWorktreeDialog(newWorktreeProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			Folder:     p.Folder,
			Session:    sessionNew,
			SessionID:  targetSession,
			OnClose:    func() { p.OnNew(false); setSessionNew(false) },
			OnFolder:   p.OnFolder,
			OnReload:   reload,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		}))
	}
	if p.PruneOpen {
		keepPath := ""
		for _, o := range owned.GetTrees() {
			if o.GetPresent() && o.GetTree().GetPath() != "" {
				keepPath = o.GetTree().GetPath()
				break
			}
		}
		nodes = append(nodes, pruneWorktreesDialog(pruneWorktreesProps{
			Runtime:      p.Runtime,
			Viewport:     p.Viewport,
			Directory:    cmp.Or(p.Audit.GetRepo(), p.Folder),
			Keep:         keepPath,
			InitialScope: p.PruneScope,
			OnClose:      func() { p.OnPrune(false, "") },
			OnReload:     reload,
			OnNotice:     p.OnNotice,
		}))
	}
	if finishOpen {
		nodes = append(nodes, finishWorktreesDialog(finishWorktreesProps{
			Runtime:   p.Runtime,
			Viewport:  p.Viewport,
			SessionID: targetSession,
			Trees:     owned.GetTrees(),
			OnClose:   func() { setFinishOpen(false) },
			OnReload:  reload,
			OnNotice:  p.OnNotice,
		}))
	}
	if restore != nil {
		arc := restore
		submit := func() {
			if busy {
				return
			}
			setBusy(true)
			cancelOp()
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
			opCancelRef.Current = cancel
			go func() {
				defer cancel()
				resp, err := svcs.Worktrees.Restore(bg, &worktreesv1.RestoreRequest{
					Directory: cmp.Or(p.Audit.GetRepo(), p.Folder),
					Name:      arc.GetName(),
					Path:      strings.TrimSpace(restorePath),
					RequestId: rand.Text(),
				})
				if bg.Err() == context.Canceled {
					return
				}
				setBusy(false)
				if err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				if resp.GetError() != "" {
					notice(resp.GetError())
					return
				}
				setRestore(nil)
				msg := "Restored " + projectPath(resp.GetPath())
				if resp.GetDetached() {
					msg += " on a detached HEAD"
				}
				if n := len(resp.GetSkipped()); n > 0 {
					msg += ". " + kit.Plural(n, "large file was", "large files were") + " not in the archive"
				}
				notice(msg)
				reload()
			}()
		}
		shaShort := arc.GetSha()
		if len(shaShort) > 12 {
			shaShort = shaShort[:12]
		}
		restoreBody := []element.Node{
			boardFacts(t,
				[2]string{"Branch", arc.GetBranch()},
				[2]string{"Created", boardFormatTimestamp(arc.GetCreated())},
				[2]string{"Reason", arc.GetReason()},
				[2]string{"Commit", shaShort},
			),
		}
		if sk := arc.GetSkipped(); len(sk) > 0 {
			var names []string
			for _, f := range sk {
				names = append(names, fmt.Sprintf("%s (%s)", f.GetPath(), kit.FormatBytes(f.GetBytes())))
			}
			restoreBody = append(restoreBody, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text(kit.Plural(len(sk), "large file was", "large files were")+" skipped when archived: "+strings.Join(names, ", "),
					style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
		}
		restoreBody = append(restoreBody, projectInput(t, "wt-restore-path", "Folder", "Original folder", restorePath, setRestorePath, true, submit))
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "wt-restore-dialog",
			Title:    "Restore worktree",
			Subtitle: arc.GetName(),
			MaxWidth: 72,
			Height:   boardCompactHeight(p.Viewport, 28),
			OnClose:  func() { setRestore(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("wt-restore-cancel", "Cancel", style.ToneAuto, func() { setRestore(nil) }),
				kit.PrimaryBtn("wt-restore-submit", "Restore", style.Primary, submit),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, restoreBody...)))
	}
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, append([]element.Node{cards}, nodes...)...)
})

type pruneWorktreesProps struct {
	Runtime      *rt.Runtime
	Viewport     style.Size
	Directory    string
	Keep         string
	InitialScope string
	OnClose      func()
	OnReload     func()
	OnNotice     func(string)
}

// pruneWorktreesDialog previews and runs worktree/branch pruning with scope, idle-age, sweep, and keep options.
var pruneWorktreesDialog = component.New(func(c *state.Ctx, p pruneWorktreesProps) element.Node {
	t := state.Use(c, app.Theme)
	scope, setScope := state.UseState(c, cmp.Or(p.InitialScope, "both"))
	olderThan, setOlderThan := state.UseState(c, "")
	sweep, setSweep := state.UseState(c, false)
	keepActive, setKeepActive := state.UseState(c, p.Keep != "")
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	preview, setPreview := state.UseState[*worktreesv1.PruneResponse](c, nil)
	wasDry, setWasDry := state.UseState(c, true)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelPrune := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelPrune() }
	}, state.OnMount)
	closePrune := func() {
		cancelPrune()
		p.OnClose()
	}

	runPrune := func(dry bool) {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Worktrees == nil {
			return
		}
		req := &worktreesv1.PruneRequest{
			Directory:    p.Directory,
			DryRun:       dry,
			TreesOnly:    scope == "trees",
			BranchesOnly: scope == "branches",
			Sweep:        sweep,
			RequestId:    rand.Text(),
		}
		if keepActive && p.Keep != "" {
			req.Keep = p.Keep
		}
		if txt := strings.TrimSpace(olderThan); txt != "" {
			days, err := strconv.ParseFloat(txt, 64)
			if err != nil || days < 0 {
				setErrMsg("Idle days must be 0 or more")
				return
			}
			req.OlderThan = &days
		}
		setBusy(true)
		setErrMsg("")
		cancelPrune()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Worktrees.Prune(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			setPreview(resp)
			setWasDry(dry)
			if !dry {
				if p.OnNotice != nil {
					if n := len(resp.GetActions()); n > 0 {
						p.OnNotice(strings.Join(resp.GetActions(), " · "))
					} else {
						p.OnNotice("Worktree prune complete")
					}
				}
				if p.OnReload != nil {
					p.OnReload()
				}
			}
		}()
	}

	body := []element.Node{
		boardField(t, "Scope", kit.SegmentedBar("wt-prune-scope", []kit.SegmentOption{
			{Label: "Worktrees and branches", Value: "both"},
			{Label: "Worktrees only", Value: "trees"},
			{Label: "Branches only", Value: "branches"},
		}, scope, setScope)),
		projectInput(t, "wt-prune-days", "Minimum idle days (optional)", "Server default", olderThan, func(v string) {
			if errMsg != "" {
				setErrMsg("")
			}
			setOlderThan(v)
		}, false, func() { runPrune(true) }),
		kit.SettingRow(t, "Run full sweep", "", "Archives idle worktrees with unsaved work and drops missing git entries", boardSwitch("wt-prune-sweep", sweep, setSweep), false),
	}
	if p.Keep != "" {
		body = append(body, kit.SettingRow(t, "Keep active session worktree", "", projectPath(p.Keep), boardSwitch("wt-prune-keep", keepActive, setKeepActive), false))
	}
	if busy {
		lbl := "Previewing..."
		if !wasDry {
			lbl = "Pruning..."
		}
		body = append(body, kit.LoadingRow(t, lbl))
	}
	if preview != nil {
		title := "Preview (no changes made)"
		if !wasDry {
			title = "Prune result"
		}
		var outRows []element.Node
		for _, dec := range preview.GetSweep() {
			dot := t.FGDisabled
			if strings.HasPrefix(dec.GetAction(), "remove") || strings.HasPrefix(dec.GetAction(), "archive") {
				dot = t.Warning
			}
			outRows = append(outRows, kit.DotListRow(t, dot, dec.GetName(), dec.GetAction(), dec.GetReason()))
		}
		for _, act := range preview.GetActions() {
			outRows = append(outRows, kit.StatusRow(t.Primary, t.FG, act))
		}
		for _, kept := range preview.GetPreserved() {
			outRows = append(outRows, kit.StatusRow(t.Success, t.FGSecondary, "Preserved "+kept.GetName()+": "+kept.GetReason()))
		}
		if len(outRows) == 0 {
			outRows = append(outRows, component.Text("Nothing to prune.", style.Style{FG: t.FGSecondary}))
		}
		body = append(body, kit.GroupCard(t, title, "", nil, outRows...))
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "wt-prune-dialog",
		Title:      "Prune worktrees",
		Subtitle:   projectPath(p.Directory),
		MaxWidth:   76,
		Height:     boardCompactHeight(p.Viewport, 34),
		OnClose:    closePrune,
		FooterLeft: boardFormErr(t, errMsg),
		Actions: []element.Node{
			kit.SecondaryBtn("wt-prune-cancel", "Close", style.ToneAuto, closePrune),
			kit.SecondaryBtn("wt-prune-preview", "Preview", style.ToneAuto, func() { runPrune(true) }),
			kit.PrimaryBtn("wt-prune-confirm", "Prune now", style.Danger, func() { runPrune(false) }),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type worktreeDialogProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	SessionID  string
	Tree       *worktreesv1.Tree
	Audit      *worktreesv1.AuditResponse
	OnClose    func()
	OnReload   func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// worktreeDialog shows one worktree's state and moves the session into it or cleans it up.
var worktreeDialog = component.New(func(c *state.Ctx, p worktreeDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	sess := state.Use(c, p.Runtime.SessionStore)
	targetSID := cmp.Or(p.SessionID, sess.SessionID)
	status, setStatus := state.UseState[*worktreesv1.StateResponse](c, nil)
	statusErr, setStatusErr := state.UseState(c, "")
	choice, setChoice := state.UseState(c, "")
	confirm, setConfirm := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	opCancelRef := state.UseRef[context.CancelFunc](c, nil)
	path := p.Tree.GetPath()

	cancelOp := func() {
		if opCancelRef.Current != nil {
			opCancelRef.Current()
			opCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelOp() }
	}, state.OnMount)
	closeTree := func() {
		cancelOp()
		p.OnClose()
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Worktrees == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Worktrees.State(ctx, &worktreesv1.StateRequest{Tree: p.Tree, SessionId: targetSID})
			if err != nil {
				if p.Runtime.Ctx().Err() == nil && ctx.Err() != context.Canceled {
					setStatusErr(rt.DescribeError(err).Message)
				}
				return
			}
			setStatusErr("")
			setStatus(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, path, targetSID, p.Audit))

	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Worktrees == nil {
		return nil
	}
	notice := func(msg string) {
		if p.OnNotice != nil && msg != "" {
			p.OnNotice(msg)
		}
	}
	settle := func() {
		if busy {
			return
		}
		setBusy(true)
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
		opCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Worktrees.Settle(bg, &worktreesv1.SettleRequest{
				Tree:      p.Tree,
				Choice:    choice,
				SessionId: targetSID,
				RequestId: rand.Text(),
			})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			msg := strings.Join(resp.GetLines(), " ")
			if msg == "" {
				if out := resp.GetSettled().GetOutcome(); out != "" {
					msg = "Worktree " + out
				} else {
					msg = "Worktree settled"
				}
				if why := resp.GetSettled().GetReason(); why != "" {
					msg += ": " + why
				}
			}
			notice(msg)
			if resp.GetGone() {
				p.OnClose()
			}
			p.OnReload()
		}()
	}
	enter := func() {
		if targetSID == "" {
			notice("Open or select a session first")
			return
		}
		if busy {
			return
		}
		setBusy(true)
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		opCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Worktrees.Enter(bg, &worktreesv1.EnterRequest{
				SessionId: targetSID,
				Tree:      p.Tree,
				RequestId: rand.Text(),
			})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			notice(strings.Join(resp.GetLines(), "\n"))
			p.Runtime.RefreshSessions()
			p.OnReload()
			if p.OnNavigate != nil {
				p.OnClose()
				boardOpenChat(p.Runtime, p.OnNavigate, targetSID)
			}
		}()
	}

	if confirm {
		title, msg := worktreeConfirm(choice)
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "wt-settle-confirm",
			Title:        title,
			Message:      msg,
			Detail:       projectPath(path),
			ConfirmLabel: worktreeChoiceLabel(choice),
			OnCancel:     func() { setConfirm(false) },
			OnConfirm: func() {
				setConfirm(false)
				settle()
			},
		})
	}

	var body []element.Node
	if statusErr != "" {
		body = append(body, kit.StatusRow(t.Danger, t.Danger, statusErr))
	} else if status == nil {
		body = append(body, kit.LoadingRow(t, "Checking worktree..."))
	} else {
		dot := t.Success
		if status.GetState() != "" {
			dot = t.Warning
		}
		label := worktreeState(status.GetState())
		if status.GetInUse() {
			label += " · in use"
		}
		body = append(body, kit.StatusRow(dot, t.FG, label))
	}
	facts := []element.Node{projectFact(t, "Branch", p.Tree.GetBranch())}
	for _, rec := range p.Audit.GetTrees() {
		if rec.GetPath() != path {
			continue
		}
		size := ""
		if rec.SizeMb != nil {
			size = kit.FormatBytes(int64(rec.GetSizeMb()) << 20)
		}
		owner := projectJoin(rec.GetKind(), rec.GetOwner())
		if rec.GetManaged() {
			owner = projectJoin(owner, "managed")
		}
		facts = append(facts,
			projectFact(t, "Owner", owner),
			projectFact(t, "Size", size),
			projectFact(t, "Idle", fmt.Sprintf("%.1f days", rec.GetAgeDays())),
			projectFact(t, "Audit", rec.GetReason()),
			projectFact(t, "Untracked", strings.Join(rec.GetUntracked(), "\n")),
		)
	}
	body = append(body,
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, facts...),
		kit.Hairline(t, 1),
		component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			component.Text("Clean up", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, JustifyContent: style.SpaceBetween, FlexWrap: style.On, FlexShrink: style.Off},
				kit.SegmentedBar("wt-choice", []kit.SegmentOption{
					{ID: "wt-choice-auto", Label: "Auto", Value: ""},
					{Label: "Keep", Value: "keep"},
					{Label: "Archive", Value: "archive"},
					{Label: "Discard", Value: "discard"},
				}, choice, setChoice),
				kit.SecondaryBtn("wt-settle", "Apply", worktreeTone(choice), func() {
					if choice == "keep" {
						settle()
						return
					}
					setConfirm(true)
				}),
			),
			component.Text(worktreeChoiceHint(choice), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		),
	)

	var height style.Dimension
	if p.Viewport.H < kit.RoomyFrom {
		height = projectDialogHeight(p.Viewport)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "wt-dialog",
		Height:   height,
		Title:    filepath.Base(path),
		Subtitle: projectPath(path),
		MaxWidth: 76,
		OnClose:  closeTree,
		Actions: []element.Node{
			kit.SecondaryBtn("wt-dialog-done", "Close", style.ToneAuto, closeTree),
			kit.PrimaryBtn("wt-enter", "Move session here", style.Primary, enter),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type newWorktreeProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	Folder     string
	Session    bool // create from the session folder and move the session into it
	SessionID  string
	OnClose    func()
	OnFolder   func(string)
	OnReload   func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// newWorktreeDialog creates a worktree for a folder's repository or for the selected session.
var newWorktreeDialog = component.New(func(c *state.Ctx, p newWorktreeProps) element.Node {
	t := state.Use(c, app.Theme)
	name, setName := state.UseState(c, "")
	folder, setFolder := state.UseState(c, cmp.Or(p.Folder, p.Runtime.CWD()))
	repo, setRepo := state.UseState[*worktreesv1.StatusResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	submitCancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelSubmit := func() {
		if submitCancelRef.Current != nil {
			submitCancelRef.Current()
			submitCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelSubmit() }
	}, state.OnMount)
	closeNewWT := func() {
		cancelSubmit()
		p.OnClose()
	}
	clearErr := func(fn func(string)) func(string) {
		return func(v string) {
			if errText != "" {
				setErrText("")
			}
			fn(v)
		}
	}

	// Debounce Worktrees.Status so typing a path does not fire an RPC on every keystroke.
	state.UseEffect(c, func() state.Cleanup {
		setRepo(nil)
		svcs := p.Runtime.Services()
		dir := strings.TrimSpace(folder)
		if p.Session || svcs == nil || svcs.Worktrees == nil || dir == "" {
			return nil
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		timer := time.AfterFunc(250*time.Millisecond, func() {
			reqCtx, stop := context.WithTimeout(ctx, 10*time.Second)
			defer stop()
			resp, err := svcs.Worktrees.Status(reqCtx, &worktreesv1.StatusRequest{Directory: dir})
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setRepo(resp)
		})
		return func() {
			timer.Stop()
			cancel()
		}
	}, state.On(p.Runtime, folder, p.Session))

	submit := func() {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Worktrees == nil {
			return
		}
		sid := cmp.Or(p.SessionID, p.Runtime.ActiveSessionID())
		if p.Session && sid == "" {
			setErrText("Select or open a session first")
			return
		}
		setBusy(true)
		setErrText("")
		cancelSubmit()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 90*time.Second)
		submitCancelRef.Current = cancel
		go func() {
			defer cancel()
			var lines []string
			var createdRepo string
			var err error
			if p.Session {
				var resp *worktreesv1.OpenResponse
				resp, err = svcs.Worktrees.Open(bg, &worktreesv1.OpenRequest{
					SessionId: sid,
					Name:      strings.TrimSpace(name),
					RequestId: rand.Text(),
				})
				lines = resp.GetLines()
			} else {
				var resp *worktreesv1.CreateResponse
				resp, err = svcs.Worktrees.Create(bg, &worktreesv1.CreateRequest{
					Directory: boardLocalPath(strings.TrimSpace(folder)),
					Name:      strings.TrimSpace(name),
					RequestId: rand.Text(),
				})
				lines = resp.GetLines()
				createdRepo = resp.GetRepo()
			}
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil && len(lines) > 0 {
				p.OnNotice(strings.Join(lines, "\n"))
			}
			if p.Session {
				p.Runtime.RefreshSessions()
				p.OnClose()
				p.OnReload()
				boardOpenChat(p.Runtime, p.OnNavigate, sid)
				return
			}
			if createdRepo != "" && p.OnFolder != nil {
				p.OnFolder(createdRepo)
			}
			p.OnClose()
			p.OnReload()
		}()
	}

	title, subtitle := "New worktree", ""
	body := []element.Node{projectInput(t, "wt-new-name", "Name", "Optional", name, clearErr(setName), true, submit)}
	if p.Session {
		title, subtitle = "New session worktree", "Moves the session into the new worktree"
	} else {
		body = append(body, projectInput(t, "wt-new-folder", "Folder", "/path/to/repository", folder, clearErr(setFolder), false, submit))
		if repo != nil {
			if repo.GetRepo() != "" {
				body = append(body, kit.StatusRow(t.Success, t.FGSecondary, "Repository: "+projectPath(repo.GetRepo())))
			} else {
				body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, "Not a git repository"))
			}
		}
	}
	if busy {
		body = append(body, kit.LoadingRow(t, "Creating worktree..."))
	}
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "wt-new-dialog",
		Title:    title,
		Subtitle: subtitle,
		MaxWidth: 72,
		Height:   boardCompactHeight(p.Viewport, 24),
		OnClose:  closeNewWT,
		Actions: []element.Node{
			kit.SecondaryBtn("wt-new-cancel", "Cancel", style.ToneAuto, closeNewWT),
			kit.PrimaryBtn("wt-new-submit", "Create", style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type finishWorktreesProps struct {
	Runtime   *rt.Runtime
	Viewport  style.Size
	SessionID string
	Trees     []*worktreesv1.OwnedTree
	OnClose   func()
	OnReload  func()
	OnNotice  func(string)
}

// finishWorktreesDialog cleans up every worktree of the session with per-worktree and default choices.
var finishWorktreesDialog = component.New(func(c *state.Ctx, p finishWorktreesProps) element.Node {
	t := state.Use(c, app.Theme)
	choices, setChoices := state.UseState(c, map[string]string{})
	defaultChoice, setDefaultChoice := state.UseState(c, "")
	result, setResult := state.UseState[*worktreesv1.FinishResponse](c, nil)
	confirm, setConfirm := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelFinish := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelFinish() }
	}, state.OnMount)
	closeFinish := func() {
		cancelFinish()
		p.OnClose()
	}

	targetSID := cmp.Or(p.SessionID, p.Runtime.ActiveSessionID())

	submit := func() {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Worktrees == nil || targetSID == "" {
			return
		}
		// Only send choices for currently present worktrees to avoid InvalidArgument for removed paths.
		presentChoices := map[string]string{}
		for _, o := range p.Trees {
			if !o.GetPresent() {
				continue
			}
			path := o.GetTree().GetPath()
			if ch := choices[path]; ch != "" {
				presentChoices[path] = ch
			}
		}
		setBusy(true)
		cancelFinish()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 90*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Worktrees.Finish(bg, &worktreesv1.FinishRequest{
				SessionId: targetSID,
				Choices:   presentChoices,
				Choice:    defaultChoice,
				RequestId: rand.Text(),
			})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setResult(resp)
			p.OnReload()
		}()
	}

	if confirm {
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "wt-finish-confirm",
			Title:        "Clean up session worktrees?",
			Message:      "Auto removes worktrees with no unsaved work. Discard deletes a worktree with its changes and branch.",
			ConfirmLabel: "Clean up",
			OnCancel:     func() { setConfirm(false) },
			OnConfirm: func() {
				setConfirm(false)
				submit()
			},
		})
	}

	pending := map[string]bool{}
	var body []element.Node
	if result != nil {
		for _, f := range result.GetTrees() {
			if f.GetPending() {
				pending[f.GetTree().GetTree().GetPath()] = true
			}
		}
		if len(result.GetLines()) > 0 {
			body = append(body, component.Text(strings.Join(result.GetLines(), "\n"), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
	}
	choiceOpts := []component.Choice[string]{
		{Item: component.Item{Label: "Auto"}, Value: ""},
		{Item: component.Item{Label: "Keep"}, Value: "keep"},
		{Item: component.Item{Label: "Archive"}, Value: "archive"},
		{Item: component.Item{Label: "Discard"}, Value: "discard"},
	}
	present := 0
	var treeRows []element.Node
	for i, o := range p.Trees {
		if !o.GetPresent() {
			continue
		}
		present++
		path := o.GetTree().GetPath()
		dot, meta := t.Success, worktreeState(o.GetState())
		if o.GetState() != "" {
			dot = t.Warning
		}
		desc := ""
		if pending[path] {
			desc = "Kept due to unsaved changes. Choose how to settle it."
		}
		treeRows = append(treeRows, kit.DotListRow(t, dot, filepath.Base(path), meta, desc, component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: fmt.Sprintf("wt-finish-choice-%d", i), Width: style.Cells(16)},
				Value: state.Bind(choices[path], func(v string) {
					next := map[string]string{}
					for k, old := range choices {
						next[k] = old
					}
					next[path] = v
					setChoices(next)
				}),
			},
			Choices: component.Choices[string]{Options: choiceOpts},
		})))
	}
	if present > 0 {
		body = append(body,
			kit.SettingRow(t, "Default action", "", "Applied to worktrees left on Auto", boardSelect("wt-finish-default", defaultChoice, setDefaultChoice, choiceOpts, style.Cells(16)), false),
			kit.Hairline(t, 1),
		)
		body = append(body, boardSeparateWithHairlines(t, 1, treeRows)...)
	} else {
		body = append(body, component.Text("No active worktrees to clean up", style.Style{FG: t.FGSecondary}))
	}
	if busy {
		body = append(body, kit.LoadingRow(t, "Cleaning up worktrees..."))
	}
	actions := []element.Node{kit.SecondaryBtn("wt-finish-close", "Close", style.ToneAuto, closeFinish)}
	if present > 0 {
		actions = append(actions, kit.PrimaryBtn("wt-finish-submit", "Clean up", style.Primary, func() { setConfirm(true) }))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "wt-finish-dialog",
		Title:    "Clean up worktrees",
		Subtitle: "Worktrees owned by this session",
		MaxWidth: 76,
		Height:   boardCompactHeight(p.Viewport, 32),
		OnClose:  closeFinish,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

func worktreeState(s string) string {
	switch s {
	case "":
		return "clean"
	case "dirty":
		return "uncommitted changes"
	case "unpushed":
		return "unpushed commits"
	default:
		return s
	}
}

func worktreeChoiceLabel(choice string) string {
	switch choice {
	case "archive":
		return "Archive"
	case "discard":
		return "Discard"
	default:
		return "Clean up"
	}
}

func worktreeChoiceHint(choice string) string {
	switch choice {
	case "keep":
		return "Leaves the worktree in place"
	case "archive":
		return "Saves its work to an archive and removes the worktree"
	case "discard":
		return "Deletes the worktree, its changes and its branch"
	default:
		return "Removes the worktree only if no work would be lost"
	}
}

func worktreeConfirm(choice string) (title, message string) {
	switch choice {
	case "archive":
		return "Archive worktree?", "This saves its work to an archive and removes the worktree. You can restore it later."
	case "discard":
		return "Discard worktree?", "This permanently deletes the worktree, its uncommitted changes and its branch."
	default:
		return "Clean up worktree?", "This removes the worktree if it has no uncommitted or unpushed work."
	}
}

func worktreeTone(choice string) style.Tone {
	if choice == "discard" {
		return style.Danger
	}
	return style.Primary
}
