package views

import (
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type autoLoopFormDialogProps struct {
	Runtime     *rt.Runtime
	InitialBeat bool
	Edit        *loopsv1.Loop
	Existing    []*loopsv1.Loop
	OnClose     func()
	OnNotice    func(string)
}

func autoLoopInitEvery(lp *loopsv1.Loop, isBeat bool) string {
	if lp == nil {
		return "15m"
	}
	if lp.GetMode() == "paced" && !isBeat {
		return ""
	}
	if secs := int64(math.Round(lp.GetIntervalSeconds())); secs > 0 {
		return autoFormatDurationSecs(secs)
	}
	if isBeat {
		return "15m"
	}
	return ""
}

// autoLoopFormDialog creates or replaces a session loop or idle heartbeat.
var autoLoopFormDialog = component.New(func(c *state.Ctx, p autoLoopFormDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	editing := p.Edit != nil
	initKind := "loop"
	if p.Edit != nil && p.Edit.GetKind() != "" {
		initKind = p.Edit.GetKind()
	} else if p.InitialBeat {
		initKind = "heartbeat"
	}
	initSess := ""
	if p.Edit != nil {
		initSess = p.Edit.GetSession()
	} else {
		initSess = strings.TrimSpace(p.Runtime.SessionStore.Get().SessionID)
	}
	initTimes := ""
	if p.Edit != nil && p.Edit.GetTimes() > 0 && !p.Edit.GetBudget() {
		initTimes = strconv.Itoa(int(p.Edit.GetTimes()))
	}

	kind, setKind := state.UseState(c, initKind)
	sessID, setSessID := state.UseState(c, initSess)
	sessions, setSessions := state.UseState[[]*sessionsv1.Session](c, nil)
	prompt, setPrompt := state.UseState(c, p.Edit.GetPrompt())
	paced, setPaced := state.UseState(c, p.Edit != nil && p.Edit.GetMode() == "paced")
	every, setEvery := state.UseState(c, autoLoopInitEvery(p.Edit, initKind == "heartbeat"))
	times, setTimes := state.UseState(c, initTimes)
	until, setUntil := state.UseState(c, p.Edit.GetUntil())
	forever, setForever := state.UseState(c, p.Edit != nil && p.Edit.GetKind() == "loop" && p.Edit.GetTimes() == 0)
	later, setLater := state.UseState(c, false)
	writable, setWritable := state.UseState(c, strings.Join(p.Edit.GetWritable(), "\n"))
	formErr, setFormErr := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	reqIDRef := state.UseRef(c, rand.Text())
	createReqIDRef := state.UseRef(c, rand.Text())
	createdSessRef := state.UseRef(c, "")
	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if editing || svcs == nil || svcs.Sessions == nil {
			return nil
		}
		sessSvc := svcs.Sessions
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			resp, err := sessSvc.List(bg, &sessionsv1.ListRequest{
				Filter: &sessionsv1.Filter{Limit: 30, IncludeEmpty: true},
			})
			if bg.Err() == context.Canceled || err != nil {
				return
			}
			setSessions(resp.GetSessions())
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, editing))

	isBeat := kind == "heartbeat"
	var replaces *loopsv1.Loop
	if !editing && sessID != "" {
		for _, lp := range p.Existing {
			if lp.GetSession() == sessID && lp.GetKind() == kind && !strings.EqualFold(lp.GetState(), "done") {
				replaces = lp
				break
			}
		}
	}

	submit := func() {
		if busy {
			return
		}
		if svcs == nil || svcs.Loops == nil {
			setFormErr("Loops service is unavailable.")
			return
		}
		pr := strings.TrimSpace(prompt)
		if pr == "" {
			setFormErr("Prompt is required.")
			return
		}
		ev := strings.TrimSpace(every)
		if isBeat && ev == "" {
			setFormErr("Idle interval is required for a heartbeat (for example, 15m or 1h).")
			return
		}
		if !isBeat && !paced && ev == "" {
			setFormErr("Enter an interval or enable agent-paced mode.")
			return
		}
		var maxRuns int32
		if !isBeat && !forever {
			if s := strings.TrimSpace(times); s != "" {
				n, err := strconv.Atoi(s)
				if err != nil || n < 0 {
					setFormErr("Max runs must be a whole number.")
					return
				}
				maxRuns = int32(n)
			}
		}

		curSvcs := svcs
		targetSess := strings.TrimSpace(sessID)
		reqID := reqIDRef.Current
		createReqID := createReqIDRef.Current
		dirs := autoParseLines(writable)
		setBusy(true)
		setFormErr("")

		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()

			if targetSess == "" {
				if createdSessRef.Current != "" {
					targetSess = createdSessRef.Current
				} else {
					if curSvcs.Sessions == nil {
						setFormErr("Session service is unavailable to create a new session.")
						return
					}
					dir := p.Runtime.CWD()
					if curSvcs.Workspace != nil {
						if where, err := curSvcs.Workspace.Where(bg, &workspacev1.WhereRequest{Scope: &workspacev1.Scope{}}); err == nil && strings.TrimSpace(where.GetFolder()) != "" {
							dir = where.GetFolder()
						}
					}
					sessTitle := autoTruncatePreview(pr, 60)
					created, err := curSvcs.Sessions.Create(bg, &sessionsv1.CreateRequest{
						Directory: dir,
						Title:     sessTitle,
						RequestId: createReqID,
					})
					if err != nil {
						setFormErr(rt.DescribeError(err).Message)
						return
					}
					targetSess = created.GetSession().GetId()
					if targetSess == "" {
						setFormErr("Failed to create a new session.")
						return
					}
					createdSessRef.Current = targetSess
				}
			}

			var resp *loopsv1.ChangeResponse
			var err error
			if isBeat {
				resp, err = curSvcs.Loops.SetHeartbeat(bg, &loopsv1.SetHeartbeatRequest{
					Session:   targetSess,
					Every:     ev,
					Prompt:    pr,
					Writable:  dirs,
					RequestId: reqID,
				})
			} else {
				loopEvery := ev
				if paced {
					loopEvery = ""
				}
				resp, err = curSvcs.Loops.SetLoop(bg, &loopsv1.SetLoopRequest{
					Session:   targetSess,
					Every:     loopEvery,
					Prompt:    pr,
					Times:     maxRuns,
					Until:     strings.TrimSpace(until),
					Writable:  dirs,
					Later:     later,
					Forever:   forever,
					RequestId: reqID,
				})
			}
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				msg := strings.TrimSpace(resp.GetMessage())
				if msg == "" {
					if isBeat {
						msg = "Saved heartbeat"
					} else {
						msg = "Saved loop"
					}
				}
				p.OnNotice(msg)
			}
			p.OnClose()
		}()
	}

	var subHeader element.Node
	var body []element.Node
	if formErr != "" {
		body = append(body, autoErrorPanel(t, formErr))
	}
	if editing {
		sessLbl := p.Edit.GetTitle()
		if sessLbl == "" {
			sessLbl = p.Edit.GetSession()
		}
		body = append(body,
			autoWarnPanel(t, "Saving replaces the current "+kind+" on "+sessLbl+" and resets its run count."),
		)
	} else {
		subHeader = kit.SegmentedBar("loop-kind-bar", []kit.SegmentOption{
			{Label: "Loop", Value: "loop"},
			{Label: "Heartbeat", Value: "heartbeat"},
		}, kind, func(v string) {
			reqIDRef.Current = rand.Text()
			setKind(v)
			setFormErr("")
		})

		choices := []component.Choice[string]{
			{Item: component.Item{Label: "New session"}, Value: ""},
		}
		seenSess := map[string]bool{"": true}
		if initSess != "" && !seenSess[initSess] {
			lbl := initSess
			for _, s := range sessions {
				if s.GetId() == initSess && strings.TrimSpace(s.GetTitle()) != "" {
					lbl = s.GetTitle()
					break
				}
			}
			choices = append(choices, component.Choice[string]{Item: component.Item{Label: lbl + " (current)"}, Value: initSess})
			seenSess[initSess] = true
		}
		for _, s := range sessions {
			if s.GetId() == "" || seenSess[s.GetId()] {
				continue
			}
			seenSess[s.GetId()] = true
			lbl := strings.TrimSpace(s.GetTitle())
			if lbl == "" {
				lbl = s.GetId()
			}
			choices = append(choices, component.Choice[string]{Item: component.Item{Label: lbl}, Value: s.GetId()})
		}
		body = append(body, autoField(t, "Session", component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "loop-new-sess", Width: style.Full},
				Value: state.Bind(sessID, func(v string) {
					reqIDRef.Current = rand.Text()
					setSessID(v)
					setFormErr("")
				}),
			},
			Choices:     component.Choices[string]{Options: choices},
			Placeholder: "New session",
		})))
		if replaces != nil {
			body = append(body, autoWarnPanel(t, "This session already has an active "+kind+". Saving will replace it."))
		}
	}

	body = append(body, autoField(t, "Prompt", autoTextArea("loop-new-prompt", prompt, func(v string) {
		reqIDRef.Current = rand.Text()
		setPrompt(v)
		setFormErr("")
	}, "Prompt sent on each run", 3, true)))

	if !isBeat {
		body = append(body, autoSwitchRow(t, "loop-new-paced", "Agent-paced", "Let the loop adjust its own delay between runs.", paced, func(v bool) {
			reqIDRef.Current = rand.Text()
			setPaced(v)
			setFormErr("")
		}))
	}
	if isBeat || !paced {
		everyLbl := "Interval"
		if isBeat {
			everyLbl = "Idle interval"
		}
		body = append(body, autoField(t, everyLbl, autoInput("loop-new-every", every, func(v string) {
			reqIDRef.Current = rand.Text()
			setEvery(v)
			setFormErr("")
		}, "e.g. 15m or 1h", false, nil)))
	}
	if !isBeat {
		body = append(body,
			autoField(t, "Stop condition (optional)", autoGrowInput("loop-new-until", until, func(v string) {
				reqIDRef.Current = rand.Text()
				setUntil(v)
			}, "e.g. all tests pass", false, nil)),
			autoSwitchRow(t, "loop-new-forever", "No run limit", "Keep running until stopped or the stop condition is met.", forever, func(v bool) {
				reqIDRef.Current = rand.Text()
				setForever(v)
			}),
		)
		if !forever {
			body = append(body, autoField(t, "Max runs (optional)", autoInput("loop-new-times", times, func(v string) {
				reqIDRef.Current = rand.Text()
				setTimes(v)
				setFormErr("")
			}, "Profile default", false, nil)))
		}
		body = append(body, autoSwitchRow(t, "loop-new-later", "Wait one interval before first run", "Hold the first run instead of starting as soon as the session is idle.", later, func(v bool) {
			reqIDRef.Current = rand.Text()
			setLater(v)
		}))
	}
	body = append(body, autoField(t, "Writable folders (one per line, optional)", autoTextArea("loop-new-writable", writable, func(v string) {
		reqIDRef.Current = rand.Text()
		setWritable(v)
	}, "Session folder only", 2, false)))

	loopTitle, loopSub, startLbl := "New session loop", "Send a recurring prompt to a session", "Start loop"
	if isBeat {
		loopTitle, loopSub, startLbl = "New heartbeat", "Send a prompt after a session is idle", "Start heartbeat"
	}
	if editing {
		loopTitle = "Edit " + kind
		startLbl = "Replace " + kind
	}
	if busy {
		startLbl = "Saving..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "loop-new-modal",
		Title:     loopTitle,
		Subtitle:  loopSub,
		SubHeader: subHeader,
		MaxWidth:  68,
		OnClose:   p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("loop-new-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("loop-new-submit", startLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type loopDetailDialogProps struct {
	Runtime       *rt.Runtime
	Loop          *loopsv1.Loop
	OnEdit        func(*loopsv1.Loop)
	OnOpenSession func(string)
	OnOpenRun     func(autoRunRef)
	OnClose       func()
	OnNotice      func(string)
}

// loopDetailDialog shows the status, round history, and writable folders of a loop or heartbeat.
var loopDetailDialog = component.New(func(c *state.Ctx, p loopDetailDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	tab, setTab := state.UseState(c, "overview")
	status, setStatus := state.UseState(c, "")
	statusErr, setStatusErr := state.UseState(c, "")
	rounds, setRounds := state.UseState[*runnerv1.AttemptsResponse](c, nil)
	roundsErr, setRoundsErr := state.UseState(c, "")
	joinedWritable := strings.Join(p.Loop.GetWritable(), "\n")
	folders, setFolders := state.UseState(c, joinedWritable)
	saveErr, setSaveErr := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	rev, bumpRev := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)
	svcs := p.Runtime.Services()

	lpSess := p.Loop.GetSession()
	lpKind := p.Loop.GetKind()
	lpRuns := p.Loop.GetRuns()
	lpRunning := p.Loop.GetRunning()
	lpState := p.Loop.GetState()

	state.UseEffect(c, func() state.Cleanup {
		setFolders(joinedWritable)
		setSaveErr("")
		return nil
	}, state.On(lpSess, lpKind, joinedWritable))

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Loops == nil {
			return nil
		}
		loopsSvc := svcs.Loops
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			resp, err := loopsSvc.Status(bg, &loopsv1.LoopRequest{Session: lpSess, Kind: lpKind})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setStatusErr(rt.DescribeError(err).Message)
				setStatus("")
				return
			}
			setStatusErr("")
			setStatus(resp.GetMessage())
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, lpSess, lpKind, lpRuns, lpRunning, lpState, rev))

	state.UseEffect(c, func() state.Cleanup {
		if tab != "rounds" || svcs == nil || svcs.Runner == nil {
			return nil
		}
		runnerSvc := svcs.Runner
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := runnerSvc.Attempts(bg, &runnerv1.AttemptsRequest{
				Source: lpKind,
				Origin: lpSess,
				Kind:   "run",
				Limit:  100,
			})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setRoundsErr(rt.DescribeError(err).Message)
				return
			}
			setRoundsErr("")
			setRounds(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, tab, lpSess, lpKind, lpRuns, lpRunning, rev))

	save := func() {
		if busy {
			return
		}
		if svcs == nil || svcs.Loops == nil {
			setSaveErr("Loops service is unavailable.")
			return
		}
		loopsSvc := svcs.Loops
		writable := autoParseLines(folders)
		setBusy(true)
		setSaveErr("")
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := loopsSvc.SetWritable(bg, &loopsv1.SetWritableRequest{
				Session:  lpSess,
				Kind:     lpKind,
				Writable: writable,
			})
			if err != nil {
				setSaveErr(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				msg := strings.TrimSpace(resp.GetMessage())
				if msg == "" {
					msg = "Saved writable folders"
				}
				p.OnNotice(msg)
			}
			bumpRev(0)
		}()
	}

	title := p.Loop.GetTitle()
	if title == "" {
		title = lpSess
	}

	detailTabs := kit.SegmentedBar("loop-detail-tab", []kit.SegmentOption{
		{Label: "Overview", Value: "overview"},
		{Label: "Rounds", Value: "rounds"},
	}, tab, setTab)
	var body []element.Node

	if tab == "rounds" {
		if roundsErr != "" {
			body = append(body, autoErrorPanel(t, roundsErr))
		}
		if rounds == nil && roundsErr == "" {
			body = append(body, kit.LoadingRow(t, "Loading rounds..."))
		} else if len(rounds.GetAttempts()) == 0 {
			body = append(body, kit.EmptyState(t, "No rounds yet", "Completed runs for this "+lpKind+" appear here.", nil))
		} else {
			var rRows []element.Node
			for _, item := range rounds.GetAttempts() {
				a := item
				when := a.GetStarted()
				if when == nil {
					when = a.GetClaimed()
				}
				var right []element.Node
				if a.GetRun() != "" && p.OnOpenRun != nil {
					right = append(right, kit.SecondaryBtn("loop-round-"+a.GetId(), "Details", style.ToneAuto, func() {
						p.OnOpenRun(autoRunRef{Run: a.GetRun(), Session: lpSess, Title: title})
					}))
				}
				rRows = append(rRows, kit.DotListRow(t, autoStateDot(t, a.GetStatus()), autoTime(when),
					autoMeta(a.GetStatus(), autoDuration(a.GetStarted(), a.GetFinished())),
					a.GetError(), right...))
			}
			body = append(body, autoDialogRows(t, rRows...))
		}
	} else {
		if statusErr != "" {
			body = append(body, autoErrorPanel(t, statusErr))
		} else if p.Loop.GetState() == "" && p.Loop.GetPrompt() == "" && status != "" {
			body = append(body, component.Text(status, style.Style{FG: t.FG, TextWrap: style.WrapWord}), kit.Hairline(t, 1))
		}

		lp := p.Loop
		stLbl := lp.GetState()
		if lp.GetRunning() {
			stLbl = "running"
		} else if lp.GetDeferred() {
			stLbl = "waiting for goal"
		}
		runsStr := kit.Plural(int(lp.GetRuns()), "run", "runs")
		if lp.GetTimes() > 0 {
			runsStr = fmt.Sprintf("%d/%d runs", lp.GetRuns(), lp.GetTimes())
			if lp.GetBudget() {
				runsStr += " (default limit)"
			}
		}
		var infoRows []element.Node
		modeStr := lp.GetMode()
		if modeStr == "paced" && lp.GetDelaySeconds() > 0 {
			modeStr += " (current delay " + autoFormatDurationSecs(int64(math.Round(lp.GetDelaySeconds()))) + ")"
		}
		infoRows = append(infoRows, kit.ListRow(t, "State", autoMeta(stLbl, modeStr), lp.GetReason()))
		infoRows = append(infoRows, kit.ListRow(t, "Progress", autoMeta(runsStr, func() string {
			if lp.GetNext() != nil {
				return "next " + autoTime(lp.GetNext())
			}
			return ""
		}(), func() string {
			if lp.GetLast() != nil {
				return "last " + autoTime(lp.GetLast())
			}
			return ""
		}()), func() string {
			if lp.GetUntil() != "" {
				return "Stops when: " + lp.GetUntil()
			}
			return ""
		}()))
		var flags []string
		if lp.GetQuiet() {
			flags = append(flags, "quiet delivery")
		}
		if lp.GetSetBy() != "" {
			flags = append(flags, "set by "+lp.GetSetBy())
		}
		if lp.GetCreated() != nil {
			flags = append(flags, "created "+autoTime(lp.GetCreated()))
		}
		if len(flags) > 0 {
			infoRows = append(infoRows, kit.ListRow(t, "Details", "", strings.Join(flags, " · ")))
		}
		if pr := strings.TrimSpace(lp.GetPrompt()); pr != "" {
			infoRows = append(infoRows, kit.ListRow(t, "Prompt", "", pr))
		}
		body = append(body,
			autoDialogRows(t, infoRows...),
			kit.Hairline(t, 1),
			autoField(t, "Writable folders (one per line)",
				autoTextArea("loop-writable", folders, setFolders, "Session folder only", 3, false),
			),
		)
		if saveErr != "" {
			body = append(body, autoErrorPanel(t, saveErr))
		}
	}

	foldersDirty := !slices.Equal(autoParseLines(folders), autoParseLines(joinedWritable))
	var actions []element.Node
	if p.OnOpenSession != nil && lpSess != "" {
		actions = append(actions, kit.SecondaryBtn("loop-detail-chat", "Open chat", style.ToneAuto, func() {
			p.OnClose()
			p.OnOpenSession(lpSess)
		}))
	}
	if p.OnEdit != nil {
		actions = append(actions, kit.SecondaryBtn("loop-detail-edit", "Edit", style.ToneAuto, func() { p.OnEdit(p.Loop) }))
	}
	if tab == "rounds" {
		actions = append(actions,
			kit.SecondaryBtn("loop-rounds-refresh", "Refresh", style.ToneAuto, func() { bumpRev(0) }),
			kit.PrimaryBtn("loop-detail-done", "Done", style.Primary, p.OnClose),
		)
	} else if foldersDirty {
		saveLbl := "Save folders"
		if busy {
			saveLbl = "Saving..."
		}
		actions = append(actions,
			kit.SecondaryBtn("loop-detail-cancel", "Cancel", style.ToneAuto, func() {
				setFolders(joinedWritable)
				setSaveErr("")
			}),
			kit.PrimaryBtn("loop-detail-save", saveLbl, style.Primary, save),
		)
	} else {
		actions = append(actions, kit.PrimaryBtn("loop-detail-done", "Done", style.Primary, p.OnClose))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "loop-detail-modal",
		Title:     title,
		Subtitle:  autoMeta(lpKind, p.Loop.GetCadence()),
		SubHeader: detailTabs,
		MaxWidth:  76,
		OnClose:   p.OnClose,
		Actions:   actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})
