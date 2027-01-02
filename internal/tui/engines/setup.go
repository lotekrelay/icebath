package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type setupSnapshot struct {
	Rev         uint64
	Loaded      bool
	Plan        *setupv1.PlanResponse
	Blanks      []*setupv1.Blanked
	ShowPrev    bool
	PreviewBusy bool
	BusyStep    string
	Err         string
}

// SetupPanelProps configures the guided first-run setup panel backed by SetupService.
type SetupPanelProps struct {
	Runtime    *rt.Runtime
	Compact    bool
	Embedded   bool
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

func setupNotice(p SetupPanelProps, msg string) {
	if msg != "" && p.OnNotice != nil {
		p.OnNotice(msg)
	}
}

func setupBackupNote(base, backupPath string) string {
	base = strings.TrimSpace(base)
	bp := strings.TrimSpace(backupPath)
	if bp == "" {
		return base
	}
	short := filepath.Base(bp)
	if strings.Contains(base, short) || strings.Contains(base, bp) {
		return base
	}
	if base == "" {
		return "Previous settings backed up to " + short
	}
	return base + " (backup: " + short + ")"
}

// SetupPanel renders SetupService.Plan steps with immediate configuration-level switching,
// a single Reset action menu, contextual minimal preview, and toast notifications.
var SetupPanel = component.New(func(c *state.Ctx, p SetupPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(setupSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	confirmAction, setConfirmAction := state.UseState(c, "")
	pendingPreset, setPendingPreset := state.UseState(c, "")

	update := func(fn func(*setupSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	claimStep := func(step string) bool {
		ok := false
		update(func(s *setupSnapshot) {
			if s.BusyStep == "" {
				ok = true
				s.BusyStep = step
			}
		})
		return ok
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Setup == nil {
			update(func(s *setupSnapshot) { s.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			plan, err := svcs.Setup.Plan(bg, &setupv1.PlanRequest{})
			update(func(s *setupSnapshot) {
				s.Loaded = true
				s.BusyStep = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				} else {
					s.Err = ""
					s.Plan = plan
				}
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		var revMu sync.Mutex
		lastRev := ""
		f := cli.FollowSetup(p.Runtime.Ctx(), &setupv1.WatchRequest{}, func(st *setupv1.StateResponse) {
			if st == nil {
				return
			}
			revMu.Lock()
			changed := st.GetRevision() != lastRev || st.GetEnded() != ""
			if st.GetRevision() != "" {
				lastRev = st.GetRevision()
			}
			revMu.Unlock()
			if changed {
				reload()
			}
		}, icebath.FollowOptions{})
		return func() { f.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, shellSnap.ServerAddress, shellSnap.Connected))

	svcs := p.Runtime.Services()

	runMark := func(busyKey, about string, action setupv1.MarkAction, done string) {
		if svcs == nil || svcs.Setup == nil || !claimStep(busyKey) {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			plan, err := svcs.Setup.Mark(bg, &setupv1.MarkRequest{
				About:     about,
				Action:    action,
				RequestId: rand.Text(),
			})
			update(func(s *setupSnapshot) {
				s.BusyStep = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Err = ""
				if plan != nil {
					s.Plan = plan
				}
			})
			if err != nil {
				setupNotice(p, rt.DescribeError(err).Message)
				reload()
				return
			}
			msg := cmp.Or(done, strings.TrimSpace(plan.GetSaid()))
			setupNotice(p, setupBackupNote(msg, plan.GetBackupPath()))
		}()
	}

	setPlan := func(busy, done string, call func(context.Context) (*setupv1.PlanResponse, error)) {
		if !claimStep(busy) {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			plan, err := call(bg)
			update(func(s *setupSnapshot) {
				s.BusyStep = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Err, s.Plan = "", plan
			})
			if err != nil {
				setupNotice(p, rt.DescribeError(err).Message)
				return
			}
			msg := cmp.Or(done, strings.TrimSpace(plan.GetSaid()))
			setupNotice(p, setupBackupNote(msg, plan.GetBackupPath()))
		}()
	}

	loadMinimalPreview := func() {
		if svcs == nil || svcs.Setup == nil {
			return
		}
		claimed := false
		update(func(s *setupSnapshot) {
			if !s.PreviewBusy {
				s.PreviewBusy = true
				claimed = true
			}
		})
		if !claimed {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Setup.PreviewBlank(bg, &setupv1.PreviewBlankRequest{})
			update(func(s *setupSnapshot) {
				s.PreviewBusy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				} else {
					s.Err = ""
					s.Blanks = append([]*setupv1.Blanked(nil), resp.GetBlanks()...)
					s.ShowPrev = true
				}
			})
		}()
	}

	var headerActions []element.Node
	if svcs != nil && svcs.Setup != nil && !snap.Plan.GetFinished() {
		headerActions = append(headerActions,
			kit.SecondaryBtn("setup-skip", "Skip setup", style.ToneAuto, func() {
				setConfirmAction("skip")
			}),
		)
	}

	var nodes []element.Node
	if !p.Compact && !p.Embedded {
		nodes = append(nodes, kit.SectionHead(t, "Setup", "Configure this profile step by step", headerActions...))
	} else if len(headerActions) > 0 {
		nodes = append(nodes, component.Row(component.Props{Width: style.Full, JustifyContent: style.End, Gap: 1, FlexShrink: style.Off}, headerActions...))
	}

	if snap.Err != "" {
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if svcs != nil && svcs.Setup != nil && len(snap.Plan.GetWays()) > 0 {
		curMode := snap.Plan.GetWay()
		progress := snap.Plan.GetProgress()
		started := progress.GetStarted() != nil || progress.GetFinished() != nil

		var modeOpts []kit.SegmentOption
		modeAbout := ""
		for _, w := range snap.Plan.GetWays() {
			title := w.GetTitle()
			if w.GetId() == "blank" && strings.EqualFold(title, "Blank") {
				title = "Minimal"
			}
			modeOpts = append(modeOpts, kit.SegmentOption{ID: "setup-mode-" + w.GetId(), Label: title, Value: w.GetId()})
			if w.GetId() == curMode {
				modeAbout = w.GetAbout()
			}
		}

		applyPreset := func(next string) {
			if started && !snap.Plan.GetFinished() {
				runMark("way", next, setupv1.MarkAction_MARK_ACTION_WAY, "Setup preset updated")
			} else {
				setPlan("start", "Setup preset updated", func(bg context.Context) (*setupv1.PlanResponse, error) {
					return svcs.Setup.Start(bg, &setupv1.StartRequest{Way: next, Rerun: snap.Plan.GetFinished(), RequestId: rand.Text()})
				})
			}
			if next == "blank" {
				loadMinimalPreview()
			} else if snap.ShowPrev {
				update(func(s *setupSnapshot) { s.ShowPrev = false })
			}
		}

		selectLevel := func(next string) {
			if next == "" || next == curMode {
				if next == "blank" && !snap.ShowPrev {
					loadMinimalPreview()
				}
				return
			}
			if started || next == "blank" {
				setPendingPreset(next)
				setConfirmAction("preset")
				return
			}
			applyPreset(next)
		}

		var metaParts []string
		switch {
		case snap.Plan.GetFinished():
			metaParts = append(metaParts, "Finished")
		case progress.GetFinished() != nil:
			metaParts = append(metaParts, "Incomplete")
		case started:
			if snap.Plan.GetResumed() {
				metaParts = append(metaParts, "Resumed")
			} else {
				metaParts = append(metaParts, "In progress")
			}
		default:
			metaParts = append(metaParts, "Not started")
		}
		if snap.Plan.GetReady() && !snap.Plan.GetFinished() {
			metaParts = append(metaParts, "Ready to finish")
		}
		runDesc := ""
		if needs := snap.Plan.GetNeeds(); len(needs) > 0 {
			stepTitles := make([]string, 0, len(needs))
			for _, id := range needs {
				title := id
				for _, st := range snap.Plan.GetSteps() {
					if st.GetId() == id && st.GetTitle() != "" {
						title = st.GetTitle()
						break
					}
				}
				stepTitles = append(stepTitles, title)
			}
			runDesc = "Required before chatting: " + strings.Join(stepTitles, ", ")
		}

		var runActs []element.Node
		if curMode == "blank" && !snap.ShowPrev {
			runActs = append(runActs, kit.SecondaryBtn("setup-blank", "Preview minimal", style.ToneAuto, loadMinimalPreview))
		}
		// One consolidated Reset action instead of multiple confusing reset/restart buttons.
		if started {
			var resetOpts []kit.SplitOption
			if !snap.Plan.GetFinished() {
				resetOpts = append(resetOpts, kit.SplitOption{
					ID:    "again",
					Label: "Restart checklist",
					Run: func() {
						runMark("again", "", setupv1.MarkAction_MARK_ACTION_AGAIN, "Setup checklist restarted")
					},
				})
			}
			resetOpts = append(resetOpts, kit.SplitOption{
				ID:            "reset-settings",
				Label:         "Reset profile settings",
				DividerBefore: len(resetOpts) > 0,
				Danger:        true,
				Run:           func() { setConfirmAction("reset") },
			})
			runActs = append(runActs, kit.SplitButton(kit.SplitButtonProps{
				ID:      "setup-reset",
				Label:   "Reset",
				Tone:    style.Neutral,
				Options: resetOpts,
			}))
		} else {
			runActs = append(runActs, kit.SecondaryBtn("setup-reset", "Reset settings", style.Danger, func() {
				setConfirmAction("reset")
			}))
		}
		switch {
		case snap.Plan.GetReady() && !snap.Plan.GetFinished():
			runActs = append(runActs, kit.PrimaryBtn("setup-finish", "Finish setup", style.Primary, func() {
				runMark("finish", "", setupv1.MarkAction_MARK_ACTION_FINISH, "Setup finished")
			}))
		case !started:
			runActs = append(runActs, kit.PrimaryBtn("setup-start", "Start setup", style.Primary, func() {
				setPlan("start", "Setup started", func(bg context.Context) (*setupv1.PlanResponse, error) {
					return svcs.Setup.Start(bg, &setupv1.StartRequest{Way: curMode, RequestId: rand.Text()})
				})
			}))
		case snap.Plan.GetFinished():
			runActs = append(runActs, kit.SecondaryBtn("setup-start", "Run again", style.ToneAuto, func() {
				setPlan("start", "Setup restarted", func(bg context.Context) (*setupv1.PlanResponse, error) {
					return svcs.Setup.Start(bg, &setupv1.StartRequest{Way: curMode, Rerun: true, RequestId: rand.Text()})
				})
			}))
		}

		nodes = append(nodes, kit.GroupCard(t, "", "", nil,
			kit.SettingRow(t, "Setup preset", "", modeAbout, kit.SegmentedBar("setup-mode", modeOpts, curMode, selectLevel), false),
			kit.ListRow(t, "Progress", strings.Join(metaParts, " · "), runDesc, runActs...),
		))
		if confirmAction == "preset" && pendingPreset != "" {
			nextPreset := pendingPreset
			presetTitle := nextPreset
			for _, o := range modeOpts {
				if o.Value == nextPreset {
					presetTitle = o.Label
					break
				}
			}
			nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
				ID:           "setup-preset-confirm",
				Title:        "Switch setup preset to " + presetTitle + "?",
				Message:      "Updates the checklist for profile " + shellSnap.Profile + " without deleting existing credentials.",
				ConfirmLabel: "Switch preset",
				CancelLabel:  "Cancel",
				ConfirmTone:  style.Primary,
				OnCancel:     func() { setConfirmAction(""); setPendingPreset("") },
				OnConfirm: func() {
					setConfirmAction("")
					setPendingPreset("")
					applyPreset(nextPreset)
				},
			}))
		}
	}

	willTurnOff := 0
	if snap.ShowPrev {
		var blankRows []element.Node
		for _, b := range snap.Blanks {
			if b == nil {
				continue
			}
			dotCol := t.Warning
			if b.GetAlready() {
				dotCol = t.FGDisabled
			} else {
				willTurnOff++
			}
			title := b.GetTitle()
			if title == "" {
				title = b.GetKey()
			}
			blankRows = append(blankRows, kit.DotListRow(t, dotCol, title, "", b.GetSaid()))
		}
		if len(blankRows) == 0 {
			blankRows = append(blankRows, component.Text("No optional features to turn off.", style.Style{FG: t.FGSecondary}))
		}
		var prevActions []element.Node
		prevActions = append(prevActions, kit.SecondaryBtn("setup-dismiss-blank", "Close", style.ToneAuto, func() {
			update(func(s *setupSnapshot) { s.ShowPrev = false })
		}))
		if willTurnOff > 0 && svcs != nil && svcs.Setup != nil {
			prevActions = append(prevActions, kit.PrimaryBtn("setup-apply-blank", "Apply minimal defaults", style.Primary, func() {
				setConfirmAction("blank")
			}))
		}
		sub := kit.Plural(willTurnOff, "optional feature", "optional features") + " to disable"
		if willTurnOff == 0 {
			sub = "All optional features already disabled"
		}
		if card := kit.GroupCard(t, "Minimal defaults preview", sub,
			component.Row(component.Props{Gap: 1, AlignItems: style.Center}, prevActions...),
			blankRows...,
		); card != nil {
			nodes = append(nodes, card)
		}
	}

	switch confirmAction {
	case "reset":
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "setup-reset-confirm",
			Title:        "Reset profile settings?",
			Message:      "Restores default settings for profile " + shellSnap.Profile + " and restarts setup.",
			Detail:       "Your current config.yaml is backed up first.",
			ConfirmLabel: "Reset settings",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmAction("") },
			OnConfirm: func() {
				setConfirmAction("")
				setPlan("reset", "Profile settings reset to defaults", func(bg context.Context) (*setupv1.PlanResponse, error) {
					return svcs.Setup.Reset(bg, &setupv1.ResetRequest{RequestId: rand.Text()})
				})
			},
		}))
	case "skip":
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "setup-skip-confirm",
			Title:        "Skip setup?",
			Message:      "Ends guided setup and marks remaining steps as skipped.",
			Detail:       "You can reopen setup here at any time.",
			ConfirmLabel: "Skip setup",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirmAction("") },
			OnConfirm: func() {
				setConfirmAction("")
				if !claimStep("skip-all") {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					_, err := svcs.Setup.Skip(bg, &setupv1.SkipRequest{RequestId: rand.Text()})
					if err != nil {
						setupNotice(p, rt.DescribeError(err).Message)
					} else {
						setupNotice(p, "Setup skipped")
					}
					reload()
				}()
			},
		}))
	case "blank":
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "setup-blank-confirm",
			Title:        "Apply minimal defaults?",
			Message:      fmt.Sprintf("Disables %s for profile %s.", kit.Plural(willTurnOff, "optional feature", "optional features"), shellSnap.Profile),
			Detail:       "Your current config.yaml is backed up first.",
			ConfirmLabel: "Apply minimal defaults",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirmAction("") },
			OnConfirm: func() {
				setConfirmAction("")
				if !claimStep("apply-blank") {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					resp, err := svcs.Setup.ApplyBlank(bg, &setupv1.ApplyBlankRequest{RequestId: rand.Text()})
					if err != nil {
						update(func(s *setupSnapshot) { s.BusyStep = ""; s.Err = rt.DescribeError(err).Message })
						setupNotice(p, rt.DescribeError(err).Message)
					} else {
						msg := setupBackupNote("Minimal defaults applied", resp.GetBackupPath())
						update(func(s *setupSnapshot) {
							s.ShowPrev = false
							s.Blanks = nil
							s.Err = ""
						})
						setupNotice(p, msg)
					}
					reload()
				}()
			},
		}))
	}

	if snap.Plan == nil || len(snap.Plan.GetSteps()) == 0 {
		if !snap.Loaded {
			nodes = append(nodes, kit.LoadingRow(t, "Loading setup plan..."))
		} else {
			nodes = append(nodes, kit.GroupCard(t, "", "", nil,
				kit.StatusRow(t.Success, t.Success, "Profile setup is ready."),
			))
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1}, nodes...)
	}

	routeForStep := func(step *setupv1.Step) (nav.Route, bool) {
		if key := strings.TrimSpace(step.GetSetting()); key != "" {
			return nav.ResolveConfigRoute(key, step.GetArea()), true
		}
		if area := strings.TrimSpace(step.GetArea()); area != "" {
			return nav.ResolveOpenView(area, ""), true
		}
		if sl := strings.TrimSpace(strings.TrimPrefix(step.GetSlash(), "/")); sl != "" {
			head := strings.Fields(sl)[0]
			return nav.ResolveOpenView(head, ""), true
		}
		return nav.Route{}, false
	}

	var stepRows []element.Node
	for _, st := range snap.Plan.GetSteps() {
		step := st
		if step == nil || step.GetState() == setupv1.StepState_STEP_STATE_HIDDEN {
			continue
		}
		dot := t.FGSecondary
		switch step.GetState() {
		case setupv1.StepState_STEP_STATE_DONE, setupv1.StepState_STEP_STATE_GONE:
			dot = t.Success
		case setupv1.StepState_STEP_STATE_SKIPPED:
			dot = t.FGSecondary
		default:
			if step.GetNeeded() {
				dot = t.Warning
			}
		}

		isBusy := snap.BusyStep == step.GetId()
		isConfigured := step.GetFound().GetDone() || step.GetState() == setupv1.StepState_STEP_STATE_DONE || step.GetState() == setupv1.StepState_STEP_STATE_GONE
		var right []element.Node
		if dest, ok := routeForStep(step); ok && p.OnNavigate != nil {
			id := step.GetId()
			right = append(right, kit.SecondaryBtn("setup-open-"+id, "Configure →", style.ToneAuto, func() {
				if svcs != nil && svcs.Setup != nil {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Second)
						defer cancel()
						_, _ = svcs.Setup.Mark(bg, &setupv1.MarkRequest{About: id, Action: setupv1.MarkAction_MARK_ACTION_VIEW, RequestId: rand.Text()})
					}()
				}
				p.OnNavigate(dest)
			}))
		}
		if step.GetProves() && isConfigured && svcs != nil && svcs.Setup != nil {
			id := step.GetId()
			title := step.GetTitle()
			verifyLbl := "Verify"
			if isBusy {
				verifyLbl = "Verifying..."
			}
			right = append(right, kit.PrimaryBtn("setup-prove-"+id, verifyLbl, style.Primary, func() {
				if !claimStep(id) {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					resp, err := svcs.Setup.Prove(bg, &setupv1.ProveRequest{Step: id, RequestId: rand.Text()})
					if err != nil {
						msg := rt.DescribeError(err).Message
						update(func(s *setupSnapshot) { s.Err = msg })
						setupNotice(p, msg)
					} else if !resp.GetWorked() {
						msg := fmt.Sprintf("%s check failed: %s", title, cmp.Or(resp.GetSaid(), "verification failed"))
						update(func(s *setupSnapshot) { s.Err = msg })
						setupNotice(p, msg)
					} else {
						msg := fmt.Sprintf("%s: %s", title, cmp.Or(resp.GetSaid(), "Verified"))
						update(func(s *setupSnapshot) { s.Err = "" })
						setupNotice(p, msg)
					}
					reload()
				}()
			}))
		}
		if svcs != nil && svcs.Setup != nil {
			id := step.GetId()
			switch step.GetState() {
			case setupv1.StepState_STEP_STATE_SKIPPED:
				right = append(right, kit.SecondaryBtn("setup-unskip-"+id, "Restore", style.ToneAuto, func() {
					runMark(id, id, setupv1.MarkAction_MARK_ACTION_UNSKIP, "")
				}))
			case setupv1.StepState_STEP_STATE_DUE, setupv1.StepState_STEP_STATE_UNSPECIFIED:
				if !step.GetNeeded() {
					right = append(right, kit.SecondaryBtn("setup-gone-"+id, "Mark done", style.ToneAuto, func() {
						runMark(id, id, setupv1.MarkAction_MARK_ACTION_GONE, "")
					}))
				}
				right = append(right, kit.SecondaryBtn("setup-skip-"+id, "Skip", style.ToneAuto, func() {
					runMark(id, id, setupv1.MarkAction_MARK_ACTION_SKIP, "")
				}))
			}
		}

		var metaParts []string
		if step.GetNeeded() && !isConfigured {
			metaParts = append(metaParts, "Required")
		}
		if step.GetProved() {
			metaParts = append(metaParts, "Verified")
		} else if step.GetState() == setupv1.StepState_STEP_STATE_SKIPPED {
			metaParts = append(metaParts, "Skipped")
		}
		var descLines []string
		if about := strings.TrimSpace(step.GetAbout()); about != "" {
			descLines = append(descLines, about)
		}
		if found := strings.TrimSpace(step.GetFound().GetSaid()); found != "" && !slices.Contains(descLines, found) {
			descLines = append(descLines, found)
		}
		if offers := step.GetFound().GetOffers(); len(offers) > 0 {
			joined := strings.Join(descLines, "\n")
			var unseen []string
			for _, o := range offers {
				if o = strings.TrimSpace(o); o != "" && !strings.Contains(joined, o) {
					unseen = append(unseen, o)
				}
			}
			if len(unseen) > 0 {
				descLines = append(descLines, "Detected: "+strings.Join(unseen, ", "))
			}
		}
		desc := strings.Join(descLines, "\n")
		stepRows = append(stepRows, kit.DotListRow(t, dot, step.GetTitle(), strings.Join(metaParts, " · "), desc, right...))
	}
	if len(stepRows) == 0 {
		nodes = append(nodes, kit.GroupCard(t, "", "", nil,
			kit.StatusRow(t.Success, t.Success, "All setup steps complete."),
		))
	} else if card := kit.GroupCard(t, "Checklist", "", nil, stepRows...); card != nil {
		nodes = append(nodes, card)
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1}, nodes...)
})
