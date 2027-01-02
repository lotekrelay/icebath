package views

import (
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type autoData struct {
	Rev            uint64
	CronLoaded     bool
	LoopsLoaded    bool
	WebhooksLoaded bool
	RunsLoaded     bool
	Cron           *cronv1.ListResponse
	Loops          *loopsv1.ListResponse
	Webhooks       *webhooksv1.ListResponse
	Runs           *runnerv1.ListResponse
}

// AutomationViewProps configures Cron jobs, Inbox, Loops, Webhooks, Unattended runs, Deliveries, and Batches.
type AutomationViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	Argument   string
	Target     string
	NavSeq     uint64
	Embedded   bool
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// AutomationView streams Cron jobs, Loops, Webhooks, Unattended runs, and Batch jobs live via SDK followers.
var AutomationView = component.New(func(c *state.Ctx, p AutomationViewProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(autoData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	initSec := "schedules"
	switch p.InitialSec {
	case "webhooks":
		initSec = "webhooks"
	case "loops":
		if p.Embedded {
			initSec = "loops"
		} else {
			initSec = "schedules"
		}
	case "batch":
		if p.Embedded {
			initSec = "batch"
		} else {
			initSec = "runs"
		}
	case "runs", "deliveries":
		initSec = "runs"
	default:
		initSec = "schedules"
	}
	section, setSection := state.UseState(c, initSec)
	inboxUnread, setInboxUnread := state.UseState[int32](c, 0)

	// Cron modals
	cronFormOpen, setCronFormOpen := state.UseState(c, false)
	cronEdit, setCronEdit := state.UseState[*cronv1.Job](c, nil)
	cronTplOpen, setCronTplOpen := state.UseState(c, false)
	cronJobOpen, setCronJobOpen := state.UseState(c, "")
	cronAction, setCronAction := state.UseState[*autoCronActionReq](c, nil)
	confirmRemoveCron, setConfirmRemoveCron := state.UseState[*cronv1.Job](c, nil)

	// Loops modals
	loopFormOpen, setLoopFormOpen := state.UseState(c, false)
	loopFormBeat, setLoopFormBeat := state.UseState(c, false)
	loopEdit, setLoopEdit := state.UseState[*loopsv1.Loop](c, nil)
	loopOpen, setLoopOpen := state.UseState(c, "")
	confirmRemoveLoop, setConfirmRemoveLoop := state.UseState[*loopsv1.Loop](c, nil)

	// Webhooks state & modals
	hookTab, setHookTab := state.UseState(c, "routes")
	hookFormOpen, setHookFormOpen := state.UseState(c, false)
	hookEdit, setHookEdit := state.UseState[*webhooksv1.Hook](c, nil)
	hookTest, setHookTest := state.UseState[*webhooksv1.Hook](c, nil)
	hookSecret, setHookSecret := state.UseState[*autoHookSecretInfo](c, nil)
	hookOpen, setHookOpen := state.UseState(c, "")
	confirmRemoveHook, setConfirmRemoveHook := state.UseState[*webhooksv1.Hook](c, nil)
	confirmRotateHook, setConfirmRotateHook := state.UseState(c, "")
	enablingListener, setEnablingListener := state.UseState(c, false)

	// Unattended runs & deliveries state & modals
	runsSubTab, setRunsSubTab := state.UseState(c, "runs")
	runsFilter, setRunsFilter := state.UseState(c, "all")
	runsSource, setRunsSource := state.UseState(c, "")
	runsSearch, setRunsSearch := state.UseState(c, "")
	runOpen, setRunOpen := state.UseState(c, autoRunRef{})
	cancelRun, setCancelRun := state.UseState[*runnerv1.Run](c, nil)
	cancelReason, setCancelReason := state.UseState(c, "")
	cancelBusy, setCancelBusy := state.UseState(c, false)
	cancelErr, setCancelErr := state.UseState(c, "")
	deliveriesFilter, setDeliveriesFilter := state.UseState(c, "")

	// Batches modals
	batchNewOpen, setBatchNewOpen := state.UseState(c, false)
	batchOpen, setBatchOpen := state.UseState(c, "")

	handledNavSeq := state.UseRef(c, ^uint64(0))

	updateData := func(fn func(*autoData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	closeAllModals := func() {
		setCronFormOpen(false)
		setCronEdit(nil)
		setCronTplOpen(false)
		setCronJobOpen("")
		setCronAction(nil)
		setConfirmRemoveCron(nil)
		setLoopFormOpen(false)
		setLoopEdit(nil)
		setLoopOpen("")
		setConfirmRemoveLoop(nil)
		setHookFormOpen(false)
		setHookEdit(nil)
		setHookTest(nil)
		setHookSecret(nil)
		setHookOpen("")
		setConfirmRemoveHook(nil)
		setConfirmRotateHook("")
		setRunOpen(autoRunRef{})
		setCancelRun(nil)
		setCancelReason("")
		setCancelErr("")
		setBatchNewOpen(false)
		setBatchOpen("")
	}

	// Core followers (Cron + Unattended runs stay active for sidebar badges) + profile-switch reset.
	state.UseEffect(c, func() state.Cleanup {
		muRef.Current.Lock()
		storeRef.Current.Set(autoData{})
		muRef.Current.Unlock()
		setInboxUnread(0)
		closeAllModals()

		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *autoData) {
				d.CronLoaded = true
				d.LoopsLoaded = true
				d.WebhooksLoaded = true
				d.RunsLoaded = true
			})
			return nil
		}
		cf := cli.FollowCron(p.Runtime.Ctx(), &cronv1.ListRequest{}, func(resp *cronv1.ListResponse) {
			updateData(func(d *autoData) { d.Cron = resp; d.CronLoaded = true })
		}, icebath.FollowOptions{})
		rf := cli.FollowUnattendedRuns(p.Runtime.Ctx(), &runnerv1.ListRequest{}, func(resp *runnerv1.ListResponse) {
			updateData(func(d *autoData) { d.Runs = resp; d.RunsLoaded = true })
		}, icebath.FollowOptions{})
		return func() {
			cf.Stop()
			rf.Stop()
		}
	}, state.On(p.Runtime, shellSnap.Profile))

	// Section-scoped Loops follower to avoid unnecessary background streams.
	loopsActive := section == "schedules" || section == "loops" || loopOpen != ""
	state.UseEffect(c, func() state.Cleanup {
		if !loopsActive {
			return nil
		}
		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *autoData) { d.LoopsLoaded = true })
			return nil
		}
		lf := cli.FollowLoops(p.Runtime.Ctx(), &loopsv1.ListRequest{}, func(resp *loopsv1.ListResponse) {
			updateData(func(d *autoData) { d.Loops = resp; d.LoopsLoaded = true })
		}, icebath.FollowOptions{})
		return func() { lf.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, loopsActive))

	// Section-scoped Webhooks follower.
	hooksActive := section == "webhooks" || hookOpen != ""
	state.UseEffect(c, func() state.Cleanup {
		if !hooksActive {
			return nil
		}
		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *autoData) { d.WebhooksLoaded = true })
			return nil
		}
		wf := cli.FollowWebhooks(p.Runtime.Ctx(), &webhooksv1.ListRequest{}, func(resp *webhooksv1.ListResponse) {
			updateData(func(d *autoData) { d.Webhooks = resp; d.WebhooksLoaded = true })
		}, icebath.FollowOptions{})
		return func() { wf.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, hooksActive))

	// Keep the Inbox sidebar unread badge up to date whenever Cron state ticks.
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Cron == nil {
			return nil
		}
		cronSvc := svcs.Cron
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			resp, err := cronSvc.Inbox(bg, &cronv1.InboxRequest{Limit: 1})
			if bg.Err() == context.Canceled || err != nil {
				return
			}
			setInboxUnread(resp.GetUnread())
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, data.Cron))

	state.UseEffect(c, func() state.Cleanup {
		setSection(initSec)
		return nil
	}, state.On(initSec, p.NavSeq))

	openNewCron := func() {
		setCronEdit(nil)
		setCronFormOpen(true)
	}
	openNewLoop := func() {
		setLoopEdit(nil)
		setLoopFormBeat(false)
		setLoopFormOpen(true)
	}
	openNewBeat := func() {
		setLoopEdit(nil)
		setLoopFormBeat(true)
		setLoopFormOpen(true)
	}
	openNewHook := func() {
		setHookEdit(nil)
		setHookFormOpen(true)
	}
	openNewBatch := func() {
		setBatchNewOpen(true)
	}

	// Honor deep-links carried in Route.Argument / Route.Target once per navigation.
	state.UseEffect(c, func() state.Cleanup {
		arg := strings.TrimSpace(p.Argument)
		if arg == "" || handledNavSeq.Current == p.NavSeq {
			return nil
		}
		switch p.InitialSec {
		case "cron", "", "schedules":
			if strings.EqualFold(arg, "new") {
				handledNavSeq.Current = p.NavSeq
				openNewCron()
				return nil
			}
			if !data.CronLoaded {
				return nil
			}
			handledNavSeq.Current = p.NavSeq
			for _, jb := range data.Cron.GetJobs() {
				if jb.GetId() == arg || strings.EqualFold(jb.GetName(), arg) || strings.EqualFold(jb.GetTitle(), arg) || (len(arg) >= 4 && strings.HasPrefix(jb.GetId(), arg)) {
					setCronJobOpen(jb.GetId())
					return nil
				}
			}
		case "loops":
			if strings.EqualFold(arg, "new") {
				handledNavSeq.Current = p.NavSeq
				if strings.EqualFold(p.Target, "heartbeat") {
					openNewBeat()
				} else {
					openNewLoop()
				}
				return nil
			}
			if !data.LoopsLoaded {
				return nil
			}
			handledNavSeq.Current = p.NavSeq
			for _, lp := range data.Loops.GetLoops() {
				if lp.GetSession() == arg || strings.EqualFold(lp.GetTitle(), arg) {
					setLoopOpen(lp.GetSession() + "-" + lp.GetKind())
					return nil
				}
			}
		case "webhooks":
			if strings.EqualFold(arg, "new") {
				handledNavSeq.Current = p.NavSeq
				openNewHook()
				return nil
			}
			if !data.WebhooksLoaded {
				return nil
			}
			handledNavSeq.Current = p.NavSeq
			for _, hk := range data.Webhooks.GetHooks() {
				if strings.EqualFold(hk.GetName(), arg) {
					setHookOpen(hk.GetName())
					return nil
				}
			}
		case "runs":
			if !data.RunsLoaded {
				return nil
			}
			handledNavSeq.Current = p.NavSeq
			if rn := autoFindLiveRun(data.Runs, arg, ""); rn != nil {
				setRunOpen(autoRunRef{Run: rn.GetId(), Session: rn.GetSession(), Title: rn.GetTitle()})
			} else {
				setRunOpen(autoRunRef{Run: arg})
			}
		case "batch":
			handledNavSeq.Current = p.NavSeq
			if strings.EqualFold(arg, "new") {
				openNewBatch()
			} else {
				setBatchOpen(arg)
			}
		}
		return nil
	}, state.On(p.NavSeq, section, p.Argument, p.Target, data.CronLoaded, data.LoopsLoaded, data.WebhooksLoaded, data.RunsLoaded))

	svcs := p.Runtime.Services()
	var openSession func(string)
	var openSettings func(sec, target string)
	var openServices func()
	var openTrajectories func()
	if p.OnNavigate != nil {
		openSession = func(id string) {
			p.Runtime.OpenSession(id)
			p.OnNavigate(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
		}
		openSettings = func(sec, target string) {
			p.OnNavigate(nav.ResolveConfigRoute(target, sec))
		}
		openServices = func() {
			p.OnNavigate(nav.CanvasRoute(nav.ViewActivity, "overview", "services", "services", ""))
		}
		openTrajectories = func() {
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Category: nav.SettingsData, Leaf: "storage", Tab: "trajectory", Target: "trajectory"})
		}
	}

	openOrigin := func(source, origin string) {
		switch source {
		case "cron":
			setSection("schedules")
			setCronJobOpen(origin)
		case "webhook":
			setSection("webhooks")
			setHookOpen(origin)
		case "loop", "heartbeat":
			setSection("schedules")
			setLoopOpen(origin + "-" + source)
		}
	}

	renewOwner := func(owner string) {
		if svcs == nil || svcs.Webhooks == nil {
			return
		}
		hookSvc := svcs.Webhooks
		reqID := rand.Text()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := hookSvc.Renew(bg, &webhooksv1.RenewRequest{Owner: owner, RequestId: reqID})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if p.OnNotice != nil {
				msg := strings.TrimSpace(resp.GetSaid())
				if msg == "" {
					msg = "Renewed subscriptions"
				}
				if len(resp.GetProblems()) > 0 {
					msg += " (" + strings.Join(resp.GetProblems(), "; ") + ")"
				}
				p.OnNotice(msg)
			}
		}()
	}

	toggleHookDisabled := func(hk *webhooksv1.Hook) {
		if svcs == nil || svcs.Webhooks == nil || hk == nil {
			return
		}
		hookSvc := svcs.Webhooks
		updated := autoHookCopy(hk)
		updated.Disabled = !hk.GetDisabled()
		reqID := rand.Text()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			resp, err := hookSvc.Save(bg, &webhooksv1.SaveRequest{
				Original:  hk.GetName(),
				Revision:  hk.GetRevision(),
				Hook:      updated,
				RequestId: reqID,
			})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if p.OnNotice != nil {
				if resp.GetHook().GetDisabled() {
					p.OnNotice("Disabled webhook " + hk.GetName())
				} else {
					p.OnNotice("Enabled webhook " + hk.GetName())
				}
			}
		}()
	}

	compact := p.Viewport.W < kit.WideFrom
	var sectionHeader element.Node
	var customPane element.Node
	var rows []element.Node

	appendLoopsBlock := func() {
		var loops []*loopsv1.Loop
		if data.Loops != nil {
			loops = data.Loops.GetLoops()
		}
		var headActs []element.Node
		if svcs != nil && svcs.Loops != nil {
			headActs = append(headActs,
				kit.SecondaryBtn("loop-new-btn", "+ New loop", style.ToneAuto, openNewLoop),
				kit.SecondaryBtn("beat-new-btn", "+ New heartbeat", style.ToneAuto, openNewBeat),
			)
		}
		if openSettings != nil {
			headActs = append(headActs, kit.SecondaryBtn("loop-settings", "Settings", style.ToneAuto, func() { openSettings("loops", "loops") }))
		}
		rows = append(rows, kit.SectionHead(t, "Loops", kit.Plural(len(loops), "loop", "loops"), headActs...))
		if data.Loops != nil && data.Loops.GetProblem() != "" {
			rows = append(rows, autoWarnPanel(t, data.Loops.GetProblem()))
		}
		if !data.LoopsLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading loops..."))
		} else if len(loops) == 0 {
			rows = append(rows, kit.EmptyState(t, "No loops active", "Recurring session loops and idle heartbeats appear here.", nil))
		} else {
			var cardRows []element.Node
			for _, lpItem := range loops {
				lp := lpItem
				dot := t.FGSecondary
				nonActiveState := ""
				if lp.GetRunning() {
					dot = t.Primary
					nonActiveState = "running"
				} else if lp.GetDeferred() {
					dot = t.Warning
					nonActiveState = "waiting for goal"
				} else if strings.EqualFold(lp.GetState(), "active") {
					dot = t.Success
				} else if strings.EqualFold(lp.GetState(), "paused") {
					dot = t.Warning
					nonActiveState = "paused"
				} else if lp.GetState() == "" {
					nonActiveState = "done"
				} else {
					nonActiveState = strings.ToLower(lp.GetState())
				}
				title := lp.GetTitle()
				if title == "" {
					title = lp.GetSession()
				}
				kindLbl := lp.GetKind()
				switch strings.ToLower(kindLbl) {
				case "heartbeat":
					kindLbl = "Heartbeat"
				case "loop":
					kindLbl = "Loop"
				}
				cadence := lp.GetCadence()
				secs := int64(math.Round(lp.GetIntervalSeconds()))
				if strings.EqualFold(lp.GetKind(), "heartbeat") {
					if secs > 0 {
						cadence = autoFormatDurationSecs(secs) + " idle"
					}
				} else if lp.GetMode() == "paced" {
					cadence = "agent-paced"
				} else if secs > 0 {
					cadence = "every " + autoFormatDurationSecs(secs)
				}
				meta := autoMeta(nonActiveState, kindLbl, cadence)
				desc := autoTruncatePreview(lp.GetPrompt(), 140)
				var notes []string
				if lp.GetUntil() != "" {
					notes = append(notes, "Until: "+lp.GetUntil())
				}
				if lp.GetReason() != "" {
					notes = append(notes, lp.GetReason())
				}
				if len(notes) > 0 {
					if desc != "" {
						desc += "\n" + strings.Join(notes, " · ")
					} else {
						desc = strings.Join(notes, " · ")
					}
				}

				key := lp.GetSession() + "-" + lp.GetKind()
				var right []element.Node
				if svcs != nil && svcs.Loops != nil {
					loopsSvc := svcs.Loops
					acts := lp.GetActions()
					runLoopOp := func(fallback string, fn func(context.Context) (*loopsv1.ChangeResponse, error)) {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							resp, err := fn(bg)
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil {
								msg := strings.TrimSpace(resp.GetMessage())
								if msg == "" {
									msg = fallback
								}
								p.OnNotice(msg)
							}
						}()
					}
					var menuOpts []kit.SplitOption
					var defID, defLbl string
					var defFn func()
					defPrimary := false
					defTone := style.ToneAuto
					if slices.Contains(acts, "resume") {
						defID, defLbl, defPrimary, defTone = "loop-resume-"+key, "Resume", true, style.Primary
						defFn = func() {
							runLoopOp("Resumed "+title, func(bg context.Context) (*loopsv1.ChangeResponse, error) {
								return loopsSvc.Resume(bg, &loopsv1.LoopRequest{Session: lp.GetSession(), Kind: lp.GetKind()})
							})
						}
					} else if slices.Contains(acts, "pause") {
						defID, defLbl = "loop-pause-"+key, "Pause"
						defFn = func() {
							runLoopOp("Paused "+title, func(bg context.Context) (*loopsv1.ChangeResponse, error) {
								return loopsSvc.Pause(bg, &loopsv1.LoopRequest{Session: lp.GetSession(), Kind: lp.GetKind()})
							})
						}
					} else if openSession != nil {
						defID, defLbl = "loop-chat-"+key, "Open chat"
						defFn = func() { openSession(lp.GetSession()) }
					}
					if openSession != nil && defLbl != "Open chat" {
						menuOpts = append(menuOpts, kit.SplitOption{ID: "loop-chat-" + key, Label: "Open chat", Run: func() { openSession(lp.GetSession()) }})
					}
					menuOpts = append(menuOpts, kit.SplitOption{ID: "loop-edit-" + key, Label: "Edit", Run: func() {
						setLoopEdit(lp)
						setLoopFormBeat(lp.GetKind() == "heartbeat")
						setLoopFormOpen(true)
					}})
					addedDangerDiv := false
					if slices.Contains(acts, "stop") {
						menuOpts = append(menuOpts, kit.SplitOption{
							ID:            "loop-stop-" + key,
							Label:         "Stop",
							DividerBefore: len(menuOpts) > 0,
							Danger:        true,
							Run: func() {
								runLoopOp("Stopped "+title, func(bg context.Context) (*loopsv1.ChangeResponse, error) {
									return loopsSvc.Stop(bg, &loopsv1.LoopRequest{Session: lp.GetSession(), Kind: lp.GetKind()})
								})
							},
						})
						addedDangerDiv = true
					}
					if slices.Contains(acts, "remove") {
						menuOpts = append(menuOpts, kit.SplitOption{
							ID:            "loop-rm-" + key,
							Label:         "Remove",
							DividerBefore: len(menuOpts) > 0 && !addedDangerDiv,
							Danger:        true,
							Run:           func() { setConfirmRemoveLoop(lp) },
						})
					}
					if defFn != nil {
						right = append(right, kit.SplitButton(kit.SplitButtonProps{
							ID:        defID,
							Label:     defLbl,
							Primary:   defPrimary,
							Tone:      defTone,
							OnDefault: defFn,
							Options:   menuOpts,
						}))
					}
					right = append(right, kit.SecondaryBtn("loop-detail-"+key, "Details", style.ToneAuto, func() { setLoopOpen(key) }))
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, title, meta, desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
	}

	switch section {
	case "loops":
		appendLoopsBlock()
	case "batch":
		sectionHeader = kit.SectionHead(t, "Batches", "Run prompts across JSONL rows in parallel",
			kit.PrimaryBtn("batch-new-btn", "+ New batch", style.Primary, openNewBatch),
		)
		rows = append(rows,
			engines.JobsPanel(engines.JobsPanelProps{
				Runtime:       p.Runtime,
				FilterOwner:   "batches",
				HideWhenEmpty: false,
				Title:         "Batch jobs",
				EmptyTitle:    "No batches yet",
				EmptyHint:     "Run prompts across JSONL rows in parallel with retry and progress tracking.",
				OnOpen: func(j *runnerv1.Job) {
					setBatchOpen(j.GetId())
				},
				OnNotice: p.OnNotice,
			}),
		)
	case "webhooks":
		var hooks []*webhooksv1.Hook
		var listener *webhooksv1.Listener
		var owners []*webhooksv1.Owner
		if data.Webhooks != nil {
			hooks = data.Webhooks.GetHooks()
			listener = data.Webhooks.GetListener()
			owners = data.Webhooks.GetOwners()
		}
		hears := listener != nil && listener.GetListening() && listener.GetServed()
		listenerMeta := ""
		if listener != nil {
			if listener.GetListening() && listener.GetServed() {
				listenerMeta = "Listening on " + listener.GetAddress()
			} else if listener.GetListening() {
				listenerMeta = "Listener not serving this profile"
			} else if listener.GetEnabled() {
				listenerMeta = "Listener enabled, not listening"
			} else {
				listenerMeta = "Listener off"
			}
		}
		meta := autoMeta(kit.Plural(len(hooks), "webhook", "webhooks"), listenerMeta)
		var headActs []element.Node
		hasTopSettings := false
		if svcs != nil && svcs.Webhooks != nil {
			headActs = append(headActs, kit.PrimaryBtn("hook-new-btn", "+ New webhook", style.Primary, openNewHook))
			if len(owners) > 0 {
				var renewOpts []kit.SplitOption
				for _, ow := range owners {
					o := ow
					renewOpts = append(renewOpts, kit.SplitOption{
						ID:    "hook-renew-" + o.GetKey(),
						Label: "Renew " + o.GetTitle(),
						Run:   func() { renewOwner(o.GetKey()) },
					})
				}
				if openSettings != nil {
					renewOpts = append(renewOpts, kit.SplitOption{ID: "hook-settings", Label: "Webhook settings", DividerBefore: true, Run: func() { openSettings("webhooks", "webhooks") }})
				}
				headActs = append(headActs, kit.SplitButton(kit.SplitButtonProps{
					ID:        "hook-renew-all",
					Label:     "Renew all",
					OnDefault: func() { renewOwner("") },
					Options:   renewOpts,
				}))
			} else if openSettings != nil {
				hasTopSettings = true
				headActs = append(headActs, kit.SecondaryBtn("hook-settings", "Settings", style.ToneAuto, func() { openSettings("webhooks", "webhooks") }))
			}
		} else if openSettings != nil {
			hasTopSettings = true
			headActs = append(headActs, kit.SecondaryBtn("hook-settings", "Settings", style.ToneAuto, func() { openSettings("webhooks", "webhooks") }))
		}
		hookTabs := kit.SegmentedBar("hook-view-tab", []kit.SegmentOption{
			{Label: "Routes", Value: "routes"},
			{Label: "All calls", Value: "calls"},
		}, hookTab, setHookTab)
		if compact {
			sectionHeader = component.Row(component.Props{
				Width:          style.Full,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				FlexWrap:       style.On,
				Gap:            1,
				FlexShrink:     style.Off,
			}, hookTabs, component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, headActs...))
		} else {
			sectionHeader = kit.SectionHead(t, "Webhooks", meta, headActs...)
		}

		if listener != nil && !hears {
			if listener.GetProblem() != "" {
				var actBtn element.Node
				if openSettings != nil {
					actBtn = kit.SecondaryBtn("hook-listener-fix", "Open settings", style.ToneAuto, func() { openSettings("config", "webhook_listener.address") })
				}
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 1,
					component.Text("Webhook listener error: "+listener.GetProblem(), style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
					actBtn,
				))
			} else if !listener.GetEnabled() {
				var acts []element.Node
				if svcs != nil && svcs.Config != nil {
					cfgSvc := svcs.Config
					lbl := "Turn on listener"
					if enablingListener {
						lbl = "Enabling..."
					}
					acts = append(acts, kit.PrimaryBtn("hook-enable-listener", lbl, style.Primary, func() {
						if enablingListener {
							return
						}
						setEnablingListener(true)
						go func() {
							defer setEnablingListener(false)
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := cfgSvc.SetAll(bg, &configv1.SetAllRequest{
								Values: []*configv1.KeyValue{{Key: "webhook_listener.enabled", Value: "true"}},
							})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil {
								note := strings.TrimSpace(resp.GetNote())
								if note == "" {
									note = "Webhook listener enabled"
								}
								p.OnNotice(note)
							}
						}()
					}))
				}
				if openSettings != nil && !hasTopSettings {
					acts = append(acts, kit.SecondaryBtn("hook-listener-settings", "Open settings", style.ToneAuto, func() { openSettings("webhooks", "webhooks") }))
				}
				if compact {
					rows = append(rows, kit.TintBar(t, style.Warning, 2,
						component.Text("Webhook listener is off.", style.Style{FG: t.Warning, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
						component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...),
					))
				} else {
					msg := "The webhook listener is off, so incoming events cannot reach these routes."
					if listener.GetAddress() != "" {
						msg += " When enabled, it listens on " + listener.GetAddress() + "."
					}
					rows = append(rows, autoWarnPanel(t, msg, acts...))
				}
			} else if listener.GetListening() {
				rows = append(rows, autoWarnPanel(t, "The listener is running, but no server process is handling events for this profile."))
			} else {
				msg := "The webhook listener is enabled and starting."
				if listener.GetAddress() != "" {
					msg = "The webhook listener is enabled and starting on " + listener.GetAddress() + "."
				}
				rows = append(rows, autoWarnPanel(t, msg))
			}
		}

		if !compact {
			rows = append(rows, hookTabs)
		}

		if hookTab == "calls" {
			rows = append(rows, autoHookCallsPanel(autoHookCallsPanelProps{
				Runtime:   p.Runtime,
				OnOpenRun: setRunOpen,
			}))
		} else if !data.WebhooksLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading webhooks..."))
		} else if len(hooks) == 0 {
			rows = append(rows, kit.EmptyState(t, "No webhooks configured", "Inbound webhook triggers and deliveries appear here.", nil))
		} else {
			var cardRows []element.Node
			for _, hkItem := range hooks {
				hk := hkItem
				dot := t.Warning
				stateLbl := "not reachable"
				if hk.GetProblem() != "" {
					dot = t.Danger
					stateLbl = "error"
				} else if hk.GetDisabled() {
					dot = t.FGSecondary
					stateLbl = "disabled"
				} else if hears {
					dot = t.Success
					stateLbl = "listening"
				}
				deliverPart := ""
				if hk.GetDeliverShown() != "" {
					deliverPart = "→ " + autoShortTarget(hk.GetDeliverShown())
				}
				desc := hk.GetDescription()
				if hk.GetProblem() != "" {
					desc = hk.GetProblem()
				} else if desc == "" && hk.GetName() != "" {
					desc = "/webhooks/" + hk.GetName()
				}
				var right []element.Node
				if svcs != nil && svcs.Webhooks != nil {
					editable := !hk.GetDeclared() && hk.GetManaged() == ""
					var moreOpts []kit.SplitOption
					if editable {
						moreOpts = append(moreOpts, kit.SplitOption{
							ID:    "hook-edit-" + hk.GetName(),
							Label: "Edit",
							Run: func() {
								setHookEdit(hk)
								setHookFormOpen(true)
							},
						})
						toggleLbl := "Disable"
						if hk.GetDisabled() {
							toggleLbl = "Enable"
						}
						moreOpts = append(moreOpts, kit.SplitOption{
							ID:    "hook-toggle-" + hk.GetName(),
							Label: toggleLbl,
							Run:   func() { toggleHookDisabled(hk) },
						})
					}
					if hk.GetRenewalOwner() != "" {
						ownerKey := hk.GetRenewalOwner()
						moreOpts = append(moreOpts, kit.SplitOption{
							ID:    "hook-renew-" + hk.GetName(),
							Label: "Renew subscriptions",
							Run:   func() { renewOwner(ownerKey) },
						})
					}
					if editable {
						moreOpts = append(moreOpts, kit.SplitOption{
							ID:            "hook-rm-" + hk.GetName(),
							Label:         "Remove",
							DividerBefore: len(moreOpts) > 0,
							Danger:        true,
							Run:           func() { setConfirmRemoveHook(hk) },
						})
					}
					if len(moreOpts) > 0 {
						right = append(right, kit.SplitButton(kit.SplitButtonProps{
							ID:        "hook-test-" + hk.GetName(),
							Label:     "Test",
							OnDefault: func() { setHookTest(hk) },
							Options:   moreOpts,
						}))
					} else {
						right = append(right, kit.SecondaryBtn("hook-test-"+hk.GetName(), "Test", style.ToneAuto, func() { setHookTest(hk) }))
					}
					right = append(right, kit.SecondaryBtn("hook-detail-"+hk.GetName(), "Details", style.ToneAuto, func() { setHookOpen(hk.GetName()) }))
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, hk.GetName(), autoMeta(stateLbl, deliverPart), desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "runs":
		var live, recent []*runnerv1.Run
		if data.Runs != nil {
			live = data.Runs.GetLive()
			recent = data.Runs.GetRecent()
		}
		var headActs []element.Node
		if svcs != nil && svcs.Batch != nil {
			headActs = append(headActs, kit.PrimaryBtn("batch-new-btn", "+ New batch", style.Primary, openNewBatch))
		}
		if openTrajectories != nil {
			headActs = append(headActs, kit.SecondaryBtn("runs-trajectories", "Datasets", style.ToneAuto, openTrajectories))
		}
		if openSettings != nil || openServices != nil {
			var opts []kit.SplitOption
			if openServices != nil {
				opts = append(opts, kit.SplitOption{ID: "runs-services", Label: "Background services", Run: openServices})
			}
			if openSettings != nil {
				opts = append(opts, kit.SplitOption{ID: "batch-settings", Label: "Batch settings", Run: func() { openSettings("batch", "batch") }})
				headActs = append(headActs, kit.SplitButton(kit.SplitButtonProps{
					ID:        "runs-settings",
					Label:     "Settings",
					OnDefault: func() { openSettings("runner", "runner") },
					Options:   opts,
				}))
			} else if openServices != nil {
				headActs = append(headActs, kit.SecondaryBtn("runs-services", "Services", style.ToneAuto, openServices))
			}
		}
		subTabs := kit.SegmentedBar("runs-subtab", []kit.SegmentOption{
			{Label: "Runs", Value: "runs"},
			{Label: "History", Value: "history"},
		}, runsSubTab, setRunsSubTab)
		if compact {
			sectionHeader = component.Row(component.Props{
				Width:          style.Full,
				JustifyContent: style.SpaceBetween,
				AlignItems:     style.Center,
				FlexWrap:       style.On,
				Gap:            1,
				FlexShrink:     style.Off,
			}, subTabs, component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, headActs...))
		} else {
			sectionHeader = kit.SectionHead(t, "Runs", fmt.Sprintf("%d live · %d recent", len(live), len(recent)), headActs...)
			rows = append(rows, subTabs)
		}

		if runsSubTab == "history" {
			rows = append(rows, autoLedgerPanel(autoLedgerPanelProps{
				Runtime:   p.Runtime,
				Live:      data.Runs,
				OnOpenRun: setRunOpen,
				OnNotice:  p.OnNotice,
			}))
		} else {
			liveIDs := map[string]bool{}
			for _, r := range live {
				liveIDs[r.GetId()] = true
			}
			all := append(append([]*runnerv1.Run(nil), live...), recent...)

			// Collect distinct sources for source filter dropdown.
			sourceSeen := map[string]bool{}
			sourceOpts := []component.Choice[string]{
				{Item: component.Item{Label: "All sources"}, Value: ""},
			}
			for _, rn := range all {
				src := rn.GetSource()
				if src == "" || sourceSeen[src] {
					continue
				}
				sourceSeen[src] = true
				lbl := rn.GetSourceTitle()
				if lbl == "" {
					lbl = src
				}
				sourceOpts = append(sourceOpts, component.Choice[string]{Item: component.Item{Label: lbl}, Value: src})
			}

			var filterCtrl element.Node
			sourceW := style.Cells(20)
			searchProps := component.Props{ID: "runs-search", Width: style.Cells(24), Elevation: -1}
			if compact {
				filterCtrl = component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "runs-filter-select", Width: style.Cells(16)},
						Value: state.Bind(runsFilter, setRunsFilter),
					},
					Choices: component.Choices[string]{Options: []component.Choice[string]{
						{Item: component.Item{Label: "All runs"}, Value: "all"},
						{Item: component.Item{Label: "Live"}, Value: "live"},
						{Item: component.Item{Label: "Failed"}, Value: "failed"},
						{Item: component.Item{Label: "Undelivered"}, Value: "undelivered"},
					}},
				})
				sourceW = style.Cells(17)
				searchProps = component.Props{ID: "runs-search", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(16), Elevation: -1}
			} else {
				filterCtrl = kit.SegmentedBar("runs-filter", []kit.SegmentOption{
					{Label: "All", Value: "all"},
					{Label: "Live", Value: "live"},
					{Label: "Failed", Value: "failed"},
					{Label: "Undelivered", Value: "undelivered"},
				}, runsFilter, setRunsFilter)
			}

			rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off},
				filterCtrl,
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "runs-source", Width: sourceW},
						Value: state.Bind(runsSource, setRunsSource),
					},
					Choices: component.Choices[string]{Options: sourceOpts},
				}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: searchProps,
							Value: state.Bind(runsSearch, setRunsSearch),
						},
						Placeholder: "Filter runs...",
					},
				}),
			))

			runUndelivered := func(r *runnerv1.Run) (bool, string) {
				for _, s := range r.GetSent() {
					if !s.GetDelivered() {
						if s.GetError() != "" {
							return true, "Delivery failed: " + s.GetError()
						}
						if s.GetHeld() != "" {
							return true, "Delivery held: " + s.GetHeld()
						}
						if s.GetUnknown() {
							return true, "Delivery status unknown"
						}
						return true, "Delivery pending"
					}
				}
				return false, ""
			}

			qLower := strings.ToLower(strings.TrimSpace(runsSearch))
			var filtered []*runnerv1.Run
			for _, rn := range all {
				active := liveIDs[rn.GetId()] || autoRunActive(rn)
				undel, _ := runUndelivered(rn)
				switch runsFilter {
				case "live":
					if !active {
						continue
					}
				case "failed":
					if rn.GetFailure() == "" && !strings.EqualFold(rn.GetState(), "failed") {
						continue
					}
				case "undelivered":
					if !undel {
						continue
					}
				}
				if runsSource != "" && rn.GetSource() != runsSource {
					continue
				}
				if qLower != "" {
					hay := strings.ToLower(strings.Join([]string{
						rn.GetTitle(), rn.GetSourceTitle(), rn.GetReply(), rn.GetFailure(), rn.GetId(), rn.GetSession(),
					}, " "))
					if !strings.Contains(hay, qLower) {
						continue
					}
				}
				filtered = append(filtered, rn)
			}

			if !data.RunsLoaded {
				rows = append(rows, kit.LoadingRow(t, "Loading unattended runs..."))
			} else if len(filtered) == 0 {
				if len(all) == 0 {
					rows = append(rows, kit.EmptyState(t, "No unattended runs", "Runs started by cron jobs, webhooks, and loops appear here.", nil))
				} else {
					rows = append(rows, kit.EmptyState(t, "No matching runs", "Try clearing the filter or search query.", nil))
				}
			} else {
				var cardRows []element.Node
				for _, rn := range filtered {
					run := rn
					active := liveIDs[run.GetId()] || autoRunActive(run)
					dot := autoStateDot(t, run.GetState())
					if run.GetFailure() != "" && !active {
						dot = t.Danger
					}
					statePart := ""
					st := strings.ToLower(strings.TrimSpace(run.GetState()))
					if st != "" && st != "done" && st != "completed" {
						statePart = run.GetState()
					}
					var right []element.Node
					if svcs != nil && svcs.Runner != nil {
						right = append(right, kit.SecondaryBtn("run-detail-"+run.GetId(), "Details", style.ToneAuto, func() {
							setRunOpen(autoRunRef{Run: run.GetId(), Session: run.GetSession(), Title: run.GetTitle()})
						}))
					}
					if run.GetSession() != "" && openSession != nil {
						sid := run.GetSession()
						right = append(right, kit.SecondaryBtn("run-chat-"+run.GetId(), "Open chat", style.ToneAuto, func() {
							openSession(sid)
						}))
					}
					if active && svcs != nil && svcs.Runner != nil {
						right = append(right, kit.SecondaryBtn("run-cancel-"+run.GetId(), "Cancel", style.Danger, func() {
							setCancelReason("")
							setCancelErr("")
							setCancelBusy(false)
							setCancelRun(run)
						}))
					}
					var leftNotes []element.Node
					if fail := strings.TrimSpace(run.GetFailure()); fail != "" {
						leftNotes = append(leftNotes, component.Text(fail, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
					}
					if undel, msg := runUndelivered(run); undel && msg != "" {
						tone := t.Warning
						if strings.HasPrefix(msg, "Delivery failed") {
							tone = t.Danger
						}
						leftNotes = append(leftNotes, component.Text(msg, style.Style{FG: tone, TextWrap: style.WrapWord}))
					}
					cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, run.GetTitle(),
						autoMeta(statePart, run.GetSourceTitle(), autoTime(run.GetStarted())),
						autoTruncatePreview(run.GetReply(), 140), leftNotes, 0, right...))
				}
				if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
					rows = append(rows, card)
				}
			}

			// Batch jobs & background jobs inline on Runs & batches.
			rows = append(rows,
				engines.JobsPanel(engines.JobsPanelProps{
					Runtime:       p.Runtime,
					FilterOwner:   "batches",
					HideWhenEmpty: false,
					Title:         "Batch jobs",
					EmptyTitle:    "No batch jobs",
					EmptyHint:     "Run prompts in parallel over a JSONL dataset to track progress here.",
					OnOpen: func(j *runnerv1.Job) {
						setBatchOpen(j.GetId())
					},
					OnNotice: p.OnNotice,
				}),
				deliveriesPanel(deliveriesPanelProps{
					Runtime:   p.Runtime,
					Live:      data.Runs,
					Compact:   compact,
					Inline:    true,
					Filter:    deliveriesFilter,
					OnFilter:  setDeliveriesFilter,
					OnOpenRun: setRunOpen,
					OnNotice:  p.OnNotice,
				}),
				engines.JobsPanel(engines.JobsPanelProps{
					Runtime:       p.Runtime,
					FilterOwner:   "",
					ExcludeOwner:  "batches",
					HideWhenEmpty: true,
					Title:         "Background jobs",
					OnOpen: func(j *runnerv1.Job) {
						if j.GetOwner() == "batches" {
							setBatchOpen(j.GetId())
						} else if j.GetOwner() == "trajectories" && openTrajectories != nil {
							openTrajectories()
						}
					},
					OnNotice: p.OnNotice,
				}),
			)
		}

	default:
		var jobs []*cronv1.Job
		var suggestions []*cronv1.Suggestion
		var holds []*cronv1.Hold
		if data.Cron != nil {
			jobs = data.Cron.GetJobs()
			suggestions = data.Cron.GetSuggestions()
			holds = data.Cron.GetHolds()
		}
		var headActs []element.Node
		if svcs != nil && svcs.Cron != nil {
			cronSvc := svcs.Cron
			var newOpts []kit.SplitOption
			if svcs.Loops != nil {
				newOpts = append(newOpts,
					kit.SplitOption{ID: "sched-new-loop", Label: "+ New loop", Run: openNewLoop},
					kit.SplitOption{ID: "sched-new-beat", Label: "+ New heartbeat", Run: openNewBeat},
				)
			}
			newOpts = append(newOpts,
				kit.SplitOption{ID: "cron-tpl-opt", Label: "From template...", DividerBefore: len(newOpts) > 0, Run: func() { setCronTplOpen(true) }},
				kit.SplitOption{
					ID:    "cron-tick-btn",
					Label: "Check due now",
					Run: func() {
						reqID := rand.Text()
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
							defer cancel()
							resp, err := cronSvc.Tick(bg, &cronv1.TickRequest{RequestId: reqID})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil {
								msg := strings.TrimSpace(resp.GetSaid())
								if msg == "" {
									if resp.GetStarted() > 0 {
										msg = "Started " + kit.Plural(int(resp.GetStarted()), "due job", "due jobs")
									} else {
										msg = "No cron jobs are due"
									}
								}
								p.OnNotice(msg)
							}
						}()
					},
				},
			)
			headActs = append(headActs, kit.SplitButton(kit.SplitButtonProps{
				ID:        "cron-new-btn",
				Label:     "+ New schedule",
				Primary:   true,
				Tone:      style.Primary,
				OnDefault: openNewCron,
				Options:   newOpts,
			}))
		}
		if openSettings != nil && !p.Embedded {
			headActs = append(headActs, kit.SecondaryBtn("cron-settings", "Settings", style.ToneAuto, func() { openSettings("cron", "cron") }))
		}
		pausedCnt := 0
		for _, jb := range jobs {
			if strings.EqualFold(jb.GetState(), "paused") {
				pausedCnt++
			}
		}
		cronMeta := kit.Plural(len(jobs), "schedule", "schedules")
		if data.Loops != nil && len(data.Loops.GetLoops()) > 0 {
			cronMeta = autoMeta(cronMeta, kit.Plural(len(data.Loops.GetLoops()), "loop", "loops"))
		}
		if pausedCnt > 0 {
			cronMeta = autoMeta(cronMeta, fmt.Sprintf("%d paused", pausedCnt))
		}
		sectionHeader = autoSectionBar(t, compact, "Schedules", cronMeta, headActs...)

		rows = append(rows, cronInboxPanel(cronInboxPanelProps{
			Runtime:       p.Runtime,
			Live:          data.Cron,
			Compact:       compact,
			Inline:        true,
			OnOpenRun:     setRunOpen,
			OnOpenSession: openSession,
			OnOpenJob:     func(jobID string) { setCronJobOpen(jobID) },
			OnUnread:      setInboxUnread,
			OnNotice:      p.OnNotice,
		}))

		if data.Cron != nil && strings.TrimSpace(data.Cron.GetNotice()) != "" {
			rows = append(rows, autoWarnPanel(t, data.Cron.GetNotice()))
		}
		if st := data.Cron.GetStore(); st != nil && (!st.GetWritable() || st.GetError() != "" || st.GetLow()) {
			var parts []string
			if !st.GetWritable() {
				parts = append(parts, "Cron job store is not writable; due runs are held.")
			}
			if st.GetError() != "" {
				parts = append(parts, st.GetError())
			}
			if st.GetSkipped() > 0 {
				parts = append(parts, kit.Plural(int(st.GetSkipped()), "due run held", "due runs held"))
			}
			if st.GetLow() {
				freeStr := "Low disk space on the job store volume."
				if st.GetFree() > 0 {
					freeStr = fmt.Sprintf("Low disk space (%s free).", kit.FormatBytes(st.GetFree()))
				}
				parts = append(parts, freeStr)
			}
			if st.GetFix() != "" {
				parts = append(parts, st.GetFix())
			}
			msg := strings.Join(parts, " ")
			if !st.GetWritable() {
				rows = append(rows, autoErrorPanel(t, msg))
			} else {
				rows = append(rows, autoWarnPanel(t, msg))
			}
		}
		if len(holds) > 0 {
			var holdRows []element.Node
			for _, hItem := range holds {
				h := hItem
				untilStr := ""
				if h.GetUntil() != nil {
					untilStr = "until " + h.GetUntil().AsTime().Local().Format("15:04")
				}
				var hRight []element.Node
				if svcs != nil && svcs.Cron != nil {
					cronSvc := svcs.Cron
					prov := h.GetProvider()
					hRight = append(hRight, kit.SecondaryBtn("cron-lift-"+prov, "Lift hold", style.ToneAuto, func() {
						reqID := rand.Text()
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							if resp, err := cronSvc.Lift(bg, &cronv1.LiftRequest{Provider: prov, RequestId: reqID}); err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil && resp.GetSaid() != "" {
								p.OnNotice(resp.GetSaid())
							}
						}()
					}))
				}
				holdRows = append(holdRows, kit.ListRow(t, h.GetProvider()+" hold", autoMeta(kit.Plural(int(h.GetHeld()), "job", "jobs")+" held", untilStr), h.GetError(), hRight...))
			}
			if card := kit.GroupCard(t, "Provider holds", "", nil, holdRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if !data.CronLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading cron jobs..."))
		} else if len(jobs) == 0 {
			rows = append(rows, kit.EmptyState(t, "No cron jobs", "Create a recurring prompt or script schedule, or accept a suggestion below.", nil))
		} else {
			var cardRows []element.Node
			for _, jb := range jobs {
				job := jb
				dot := t.Success
				if job.GetRunning() {
					dot = t.Primary
				} else if job.GetLastError() != "" || job.GetIncident() != nil {
					dot = t.Danger
				} else if strings.EqualFold(job.GetState(), "paused") || job.GetHeldUntil() != nil || job.GetRetryAt() != nil {
					dot = t.Warning
				} else if strings.EqualFold(job.GetState(), "completed") {
					dot = t.FGSecondary
				}
				title := cronJobTitle(job)
				var metaParts []string
				if job.GetRunning() {
					metaParts = append(metaParts, "running")
				} else if strings.EqualFold(job.GetState(), "paused") {
					metaParts = append(metaParts, "paused")
				} else if strings.EqualFold(job.GetState(), "completed") {
					metaParts = append(metaParts, "completed")
				}
				if job.GetSchedule() != "" {
					metaParts = append(metaParts, job.GetSchedule())
				}
				if len(metaParts) < 2 && job.GetNextRun() != nil {
					metaParts = append(metaParts, "next "+job.GetNextRun().AsTime().Local().Format("Jan 2 15:04"))
				}

				var right []element.Node
				if svcs != nil && svcs.Cron != nil {
					cronSvc := svcs.Cron
					acts := job.GetActions()
					hasAct := func(name string) bool {
						if len(acts) == 0 {
							// Fallback when a test stub leaves Actions empty.
							switch name {
							case "cancel":
								return job.GetRunning()
							case "run":
								return !job.GetRunning()
							case "resume":
								return strings.EqualFold(job.GetState(), "paused")
							case "pause":
								return !strings.EqualFold(job.GetState(), "paused") && !strings.EqualFold(job.GetState(), "completed")
							case "rearm":
								return strings.EqualFold(job.GetState(), "completed")
							case "ack":
								return job.GetIncident() != nil && job.GetIncident().GetAcked() == nil && job.GetIncident().GetClosed() == nil
							case "edit", "remove":
								return true
							}
							return false
						}
						return slices.Contains(acts, name)
					}

					runNow := func() {
						reqID := rand.Text()
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := cronSvc.Run(bg, &cronv1.RunRequest{Id: job.GetId(), RequestId: reqID})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil {
								msg := strings.TrimSpace(resp.GetMessage())
								if msg == "" {
									msg = "Started " + title
								}
								if resp.GetFailure() != "" {
									msg = autoMeta(msg, resp.GetFailure())
								}
								p.OnNotice(msg)
							}
						}()
					}
					pauseNow := func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							resp, err := cronSvc.Pause(bg, &cronv1.JobRequest{Id: job.GetId()})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil {
								msg := strings.TrimSpace(resp.GetMessage())
								if msg == "" {
									msg = "Paused " + title
								}
								p.OnNotice(msg)
							}
						}()
					}
					resumeNow := func() {
						reqID := rand.Text()
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							resp, err := cronSvc.Resume(bg, &cronv1.ResumeRequest{Id: job.GetId(), RequestId: reqID})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil {
								msg := strings.TrimSpace(resp.GetMessage())
								if msg == "" {
									msg = "Resumed " + title
								}
								p.OnNotice(msg)
							}
						}()
					}
					ackNow := func() {
						inc := job.GetIncident()
						if inc == nil {
							return
						}
						incID := inc.GetId()
						reqID := rand.Text()
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							resp, err := cronSvc.Ack(bg, &cronv1.AckRequest{Id: incID, RequestId: reqID})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil {
								msg := strings.TrimSpace(resp.GetSaid())
								if msg == "" {
									msg = "Acknowledged incident for " + title
								}
								p.OnNotice(msg)
							}
						}()
					}
					liftNow := func() {
						prov := job.GetHeldBy()
						if prov == "" {
							return
						}
						reqID := rand.Text()
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							resp, err := cronSvc.Lift(bg, &cronv1.LiftRequest{Provider: prov, RequestId: reqID})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil && resp.GetSaid() != "" {
								p.OnNotice(resp.GetSaid())
							}
						}()
					}

					var defID, defLbl string
					var defFn func()
					defPrimary := true
					defTone := style.Primary
					switch {
					case hasAct("cancel"):
						defID, defLbl, defPrimary, defTone = "cron-cancel-"+job.GetId(), "Cancel", false, style.Danger
						defFn = func() { setCronAction(&autoCronActionReq{Job: job, Kind: "cancel"}) }
					case hasAct("rearm"):
						defID, defLbl = "cron-rearm-"+job.GetId(), "Schedule again"
						defFn = func() { setCronAction(&autoCronActionReq{Job: job, Kind: "rearm"}) }
					case hasAct("run"):
						defID, defLbl = "cron-run-"+job.GetId(), "Run now"
						defFn = runNow
					case hasAct("resume"):
						defID, defLbl = "cron-resume-"+job.GetId(), "Resume"
						defFn = resumeNow
					default:
						defID, defLbl, defPrimary, defTone = "cron-edit-"+job.GetId(), "Edit", false, style.ToneAuto
						defFn = func() {
							setCronEdit(job)
							setCronFormOpen(true)
						}
					}

					var opts []kit.SplitOption
					if job.GetRunning() && hasAct("run") {
						opts = append(opts, kit.SplitOption{ID: "cron-queue-" + job.GetId(), Label: "Queue another run", Run: runNow})
					}
					if hasAct("run") {
						opts = append(opts, kit.SplitOption{ID: "cron-runnote-" + job.GetId(), Label: "Run with note...", Run: func() { setCronAction(&autoCronActionReq{Job: job, Kind: "run_note"}) }})
					}
					if hasAct("pause") {
						opts = append(opts, kit.SplitOption{ID: "cron-pause-" + job.GetId(), Label: "Pause", Run: pauseNow})
					}
					if hasAct("pause_until") {
						opts = append(opts, kit.SplitOption{ID: "cron-pauseuntil-" + job.GetId(), Label: "Pause until...", Run: func() { setCronAction(&autoCronActionReq{Job: job, Kind: "pause_until"}) }})
					}
					if hasAct("resume") && defLbl != "Resume" {
						opts = append(opts, kit.SplitOption{ID: "cron-resume-" + job.GetId(), Label: "Resume", Run: resumeNow})
					}
					if hasAct("resume_at") {
						opts = append(opts, kit.SplitOption{ID: "cron-resumeat-" + job.GetId(), Label: "Resume at...", Run: func() { setCronAction(&autoCronActionReq{Job: job, Kind: "resume_at"}) }})
					}
					if hasAct("rearm") && defLbl != "Schedule again" {
						opts = append(opts, kit.SplitOption{ID: "cron-rearm-" + job.GetId(), Label: "Schedule again", Run: func() { setCronAction(&autoCronActionReq{Job: job, Kind: "rearm"}) }})
					}
					if hasAct("session") && job.GetSession() != "" && openSession != nil {
						sid := job.GetSession()
						opts = append(opts, kit.SplitOption{ID: "cron-chat-" + job.GetId(), Label: "Open chat", Run: func() { openSession(sid) }})
					}
					if hasAct("ack") && job.GetIncident() != nil {
						opts = append(opts, kit.SplitOption{ID: "cron-ack-" + job.GetId(), Label: "Acknowledge incident", Run: ackNow})
					}
					if hasAct("lift") && job.GetHeldBy() != "" {
						opts = append(opts, kit.SplitOption{ID: "cron-lift-" + job.GetId(), Label: "Lift provider hold", Run: liftNow})
					}
					if hasAct("edit") && defLbl != "Edit" {
						opts = append(opts, kit.SplitOption{ID: "cron-edit-" + job.GetId(), Label: "Edit job", Run: func() {
							setCronEdit(job)
							setCronFormOpen(true)
						}})
					}
					if hasAct("remove") {
						opts = append(opts, kit.SplitOption{
							ID:            "cron-rm-" + job.GetId(),
							Label:         "Remove",
							DividerBefore: len(opts) > 0,
							Danger:        true,
							Run:           func() { setConfirmRemoveCron(job) },
						})
					}

					right = append(right,
						kit.SplitButton(kit.SplitButtonProps{
							ID:        defID,
							Label:     defLbl,
							Primary:   defPrimary,
							Tone:      defTone,
							OnDefault: defFn,
							Options:   opts,
						}),
						kit.SecondaryBtn("cron-detail-"+job.GetId(), "Details", style.ToneAuto, func() { setCronJobOpen(job.GetId()) }),
					)
				}

				var leftNotes []element.Node
				if job.GetQueued() != nil {
					leftNotes = append(leftNotes, component.Text("Another run queued", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				if job.GetFailureStreak() > 1 {
					leftNotes = append(leftNotes, component.Text(fmt.Sprintf("%d failures in a row", job.GetFailureStreak()), style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
				}
				if errTxt := strings.TrimSpace(job.GetLastError()); errTxt != "" {
					leftNotes = append(leftNotes, component.Text("Last error: "+errTxt, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
				}
				if delErr := strings.TrimSpace(job.GetLastDeliveryError()); delErr != "" {
					leftNotes = append(leftNotes, component.Text("Delivery error: "+delErr, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
				}
				if fireErr := strings.TrimSpace(job.GetLastFireError()); fireErr != "" {
					leftNotes = append(leftNotes, component.Text("Run held: "+fireErr, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
				}
				if job.GetHeldUntil() != nil {
					leftNotes = append(leftNotes, component.Text(fmt.Sprintf("Held by %s until %s", job.GetHeldBy(), autoTime(job.GetHeldUntil())), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
				}
				if job.GetRetryAt() != nil {
					leftNotes = append(leftNotes, component.Text(autoMeta(
						fmt.Sprintf("Retry %d/%d at %s", job.GetRetryAttempt(), job.GetRetries(), autoTime(job.GetRetryAt())),
						strings.ReplaceAll(job.GetRetryCause(), "_", " "),
					), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
				}
				if job.GetPausedReason() != "" || job.GetResumeAt() != nil {
					pLine := autoMeta(job.GetPausedReason(), func() string {
						if job.GetResumeAt() != nil {
							return "resumes " + autoTime(job.GetResumeAt())
						}
						return ""
					}())
					leftNotes = append(leftNotes, component.Text(pLine, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}

				desc := autoTruncatePreview(job.GetPrompt(), 140)
				if desc == "" && job.GetScript() != "" {
					desc = "Script: " + job.GetScript()
				}
				cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, title, strings.Join(metaParts, " · "), desc, leftNotes, 0, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if data.CronLoaded {
			rows = append(rows, cronStatusCard(cronStatusCardProps{Runtime: p.Runtime, Live: data.Cron}))
		}
		var sugActs element.Node
		if data.CronLoaded && svcs != nil && svcs.Cron != nil {
			cronSvc := svcs.Cron
			sugActs = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				kit.SecondaryBtn("cron-sug-more", "More suggestions", style.ToneAuto, func() {
					reqID := rand.Text()
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						resp, err := cronSvc.Catalog(bg, &cronv1.CatalogRequest{RequestId: reqID})
						if err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if p.OnNotice != nil && len(resp.GetAdded()) == 0 {
							p.OnNotice("No new suggestions")
						} else if p.OnNotice != nil {
							p.OnNotice("Added " + kit.Plural(len(resp.GetAdded()), "suggestion", "suggestions"))
						}
					}()
				}),
				kit.SecondaryBtn("cron-sug-clear", "Clear accepted", style.ToneAuto, func() {
					reqID := rand.Text()
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						resp, err := cronSvc.ClearSuggestions(bg, &cronv1.ClearSuggestionsRequest{RequestId: reqID})
						if err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if p.OnNotice != nil {
							p.OnNotice("Cleared " + kit.Plural(int(resp.GetCleared()), "accepted suggestion", "accepted suggestions"))
						}
					}()
				}),
			)
		}
		sugProblem := ""
		if data.Cron != nil {
			sugProblem = strings.TrimSpace(data.Cron.GetSuggestionsProblem())
		}
		if sugProblem != "" && len(suggestions) == 0 {
			rows = append(rows, kit.GroupCard(t, "Suggestions", "", sugActs,
				autoWarnPanel(t, "Could not load suggestions: "+sugProblem),
			))
		} else if len(suggestions) == 0 && sugActs != nil {
			rows = append(rows, kit.GroupCard(t, "Suggestions", "", sugActs,
				component.Text("No pending suggestions", style.Style{FG: t.FGSecondary}),
			))
		}
		if len(suggestions) > 0 {
			var sugRows []element.Node
			if sugProblem != "" {
				sugRows = append(sugRows, autoWarnPanel(t, sugProblem))
			}
			for _, sg := range suggestions {
				s := sg
				srcLbl := ""
				switch strings.ToLower(s.GetSource()) {
				case "agent":
					srcLbl = "Agent"
				case "catalog":
					srcLbl = "Catalog"
				default:
					srcLbl = s.GetSource()
				}
				schedLbl := s.GetMeaning()
				if schedLbl == "" {
					schedLbl = s.GetSchedule()
				}
				meta := autoMeta(srcLbl, schedLbl)
				desc := strings.TrimSpace(s.GetDescription())
				if pr := autoTruncatePreview(s.GetPrompt(), 160); pr != "" {
					if desc != "" {
						desc += "\nPrompt: " + pr
					} else {
						desc = "Prompt: " + pr
					}
				}
				var sRight []element.Node
				if svcs != nil && svcs.Cron != nil {
					cronSvc := svcs.Cron
					sRight = append(sRight,
						kit.SecondaryBtn("cron-sug-ok-"+s.GetId(), "Accept", style.Primary, func() {
							reqID := rand.Text()
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								resp, err := cronSvc.Accept(bg, &cronv1.SuggestionRequest{Id: s.GetId(), RequestId: reqID})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if p.OnNotice != nil {
									p.OnNotice(autoCronSaveNotice("Saved cron job", resp, s.GetTitle()))
								}
							}()
						}),
						kit.SecondaryBtn("cron-sug-no-"+s.GetId(), "Dismiss", style.ToneAuto, func() {
							reqID := rand.Text()
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := cronSvc.Dismiss(bg, &cronv1.SuggestionRequest{Id: s.GetId(), RequestId: reqID}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if p.OnNotice != nil {
									p.OnNotice("Dismissed " + s.GetTitle())
								}
							}()
						}),
					)
				}
				sugRows = append(sugRows, kit.ListRow(t, s.GetTitle(), meta, desc, sRight...))
			}
			if card := kit.GroupCard(t, "Suggestions", fmt.Sprintf("%d pending", len(suggestions)), sugActs, sugRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if !p.Embedded {
			appendLoopsBlock()
		}
	}

	schedLbl := "Schedules"
	if inboxUnread > 0 {
		schedLbl = fmt.Sprintf("Schedules (%d)", inboxUnread)
	}
	items := []kit.SegmentOption{
		{ID: "auto-schedules", Label: schedLbl, Value: "schedules"},
		{ID: "auto-webhooks", Label: "Webhooks", Value: "webhooks"},
		{ID: "auto-runs", Label: "Runs", Value: "runs"},
	}

	var overlays []element.Node
	if cronFormOpen {
		overlays = append(overlays, autoCronFormDialog(autoCronFormDialogProps{
			Runtime:  p.Runtime,
			Edit:     cronEdit,
			AllJobs:  data.Cron.GetJobs(),
			OnClose:  func() { setCronFormOpen(false); setCronEdit(nil) },
			OnNotice: p.OnNotice,
		}))
	}
	if cronAction != nil {
		overlays = append(overlays, autoCronActionDialog(autoCronActionDialogProps{
			Runtime:  p.Runtime,
			Action:   *cronAction,
			OnClose:  func() { setCronAction(nil) },
			OnNotice: p.OnNotice,
		}))
	}
	if confirmRemoveCron != nil {
		jb := confirmRemoveCron
		lbl := cronJobTitle(jb)
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "cron-remove-confirm",
			Title:        "Remove " + lbl + "?",
			Message:      "Deletes this cron job along with its saved outputs, notes, and incidents.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemoveCron(nil) },
			OnConfirm: func() {
				setConfirmRemoveCron(nil)
				if svcs == nil || svcs.Cron == nil {
					return
				}
				cronSvc := svcs.Cron
				reqID := rand.Text()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := cronSvc.Remove(bg, &cronv1.RemoveRequest{Id: jb.GetId(), RequestId: reqID}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Removed " + lbl)
					}
				}()
			},
		}))
	}
	if loopFormOpen {
		overlays = append(overlays, autoLoopFormDialog(autoLoopFormDialogProps{
			Runtime:     p.Runtime,
			InitialBeat: loopFormBeat,
			Edit:        loopEdit,
			Existing:    data.Loops.GetLoops(),
			OnClose:     func() { setLoopFormOpen(false); setLoopEdit(nil) },
			OnNotice:    p.OnNotice,
		}))
	}
	if confirmRemoveLoop != nil {
		lp := confirmRemoveLoop
		lbl := lp.GetTitle()
		if lbl == "" {
			lbl = lp.GetSession()
		}
		kind := lp.GetKind()
		if kind == "" {
			kind = "loop"
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "loop-remove-confirm",
			Title:        "Remove " + kind + " on " + lbl + "?",
			Message:      "Cancels any active run and deletes this " + kind + " configuration.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemoveLoop(nil) },
			OnConfirm: func() {
				setConfirmRemoveLoop(nil)
				if svcs == nil || svcs.Loops == nil {
					return
				}
				loopsSvc := svcs.Loops
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := loopsSvc.Remove(bg, &loopsv1.LoopRequest{Session: lp.GetSession(), Kind: lp.GetKind()})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						msg := strings.TrimSpace(resp.GetMessage())
						if msg == "" {
							msg = "Removed " + kind + " on " + lbl
						}
						p.OnNotice(msg)
					}
				}()
			},
		}))
	}
	if hookFormOpen {
		overlays = append(overlays, autoHookFormDialog(autoHookFormDialogProps{
			Runtime: p.Runtime,
			Hook:    hookEdit,
			Listed:  data.Webhooks,
			OnSaved: func(saved *webhooksv1.Hook, secret string) {
				if strings.TrimSpace(secret) != "" {
					setHookSecret(&autoHookSecretInfo{
						Name:   saved.GetName(),
						URL:    saved.GetUrl(),
						Secret: strings.TrimSpace(secret),
						Sender: slices.Clone(saved.GetSender()),
					})
				} else if p.OnNotice != nil {
					p.OnNotice("Saved webhook " + saved.GetName())
				}
			},
			OnClose: func() { setHookFormOpen(false); setHookEdit(nil) },
		}))
	}
	if hookTest != nil {
		overlays = append(overlays, autoHookTestDialog(autoHookTestDialogProps{
			Runtime:  p.Runtime,
			Hook:     hookTest,
			OnClose:  func() { setHookTest(nil) },
			OnNotice: p.OnNotice,
		}))
	}
	if hookSecret != nil {
		sec := hookSecret
		var secBody []element.Node
		secBody = append(secBody,
			component.Text("Secret", style.Style{FG: t.FGSecondary}),
			component.Box(component.Props{Width: style.Full, Elevation: style.Flat, Padding: style.Edges{Top: 1, Bottom: 1, Left: 2, Right: 2}, FlexShrink: style.Off},
				component.Text(sec.Secret, style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapWord}),
			),
		)
		if sec.URL != "" {
			secBody = append(secBody,
				kit.Hairline(t, 1),
				component.Text("Endpoint URL", style.Style{FG: t.FGSecondary}),
				component.Box(component.Props{Width: style.Full, Elevation: style.Flat, Padding: style.Edges{Top: 1, Bottom: 1, Left: 2, Right: 2}, FlexShrink: style.Off},
					component.Text(sec.URL, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				),
			)
		}
		if len(sec.Sender) > 0 {
			var lines []string
			for i, step := range sec.Sender {
				lines = append(lines, fmt.Sprintf("%d. %s", i+1, step))
			}
			secBody = append(secBody,
				kit.Hairline(t, 1),
				component.Text("Signing instructions", style.Style{FG: t.FGSecondary}),
				component.Text(strings.Join(lines, "\n"), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			)
		}
		secActions := []element.Node{
			kit.SecondaryBtn("hook-secret-copy", "Copy secret", style.ToneAuto, func() {
				if curApp != nil {
					_ = curApp.Clipboard().Write(sec.Secret)
				}
				if p.OnNotice != nil {
					p.OnNotice("Webhook secret copied")
				}
			}),
		}
		if sec.URL != "" {
			secActions = append(secActions, kit.SecondaryBtn("hook-secret-copy-url", "Copy URL", style.ToneAuto, func() {
				if curApp != nil {
					_ = curApp.Clipboard().Write(sec.URL)
				}
				if p.OnNotice != nil {
					p.OnNotice("Webhook URL copied")
				}
			}))
		}
		secActions = append(secActions, kit.PrimaryBtn("hook-secret-done", "Done", style.Primary, func() { setHookSecret(nil) }))
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "hook-secret-modal",
			Title:    "Webhook secret",
			Subtitle: "Shown once. Copy this secret into your sender now.",
			MaxWidth: 68,
			OnClose:  func() { setHookSecret(nil) },
			Actions:  secActions,
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, secBody...)))
	}
	if confirmRemoveHook != nil {
		hk := confirmRemoveHook
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "hook-remove-confirm",
			Title:        "Remove webhook " + hk.GetName() + "?",
			Message:      "Stops active runs for this webhook and clears its delivery history.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemoveHook(nil) },
			OnConfirm: func() {
				setConfirmRemoveHook(nil)
				if svcs == nil || svcs.Webhooks == nil {
					return
				}
				hookSvc := svcs.Webhooks
				reqID := rand.Text()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := hookSvc.Remove(bg, &webhooksv1.NameRequest{Name: hk.GetName(), RequestId: reqID}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Removed webhook " + hk.GetName())
					}
				}()
			},
		}))
	}
	if batchNewOpen {
		overlays = append(overlays, autoBatchFormDialog(autoBatchFormDialogProps{
			Runtime:  p.Runtime,
			OnClose:  func() { setBatchNewOpen(false) },
			OnNotice: p.OnNotice,
		}))
	}
	if cronTplOpen {
		overlays = append(overlays, cronTemplateDialog(cronTemplateDialogProps{
			Runtime:  p.Runtime,
			OnClose:  func() { setCronTplOpen(false) },
			OnNotice: p.OnNotice,
		}))
	}
	for _, job := range data.Cron.GetJobs() {
		if job.GetId() == cronJobOpen {
			jb := job
			overlays = append(overlays, cronJobDialog(cronJobDialogProps{
				Runtime:       p.Runtime,
				Job:           jb,
				OnOpenRun:     setRunOpen,
				OnOpenSession: openSession,
				OnEdit: func(j *cronv1.Job) {
					setCronEdit(j)
					setCronJobOpen("")
					setCronFormOpen(true)
				},
				OnClose:  func() { setCronJobOpen("") },
				OnNotice: p.OnNotice,
			}))
			break
		}
	}
	for _, lp := range data.Loops.GetLoops() {
		if lp.GetSession()+"-"+lp.GetKind() == loopOpen {
			cur := lp
			overlays = append(overlays, loopDetailDialog(loopDetailDialogProps{
				Runtime: p.Runtime,
				Loop:    cur,
				OnEdit: func(item *loopsv1.Loop) {
					setLoopEdit(item)
					setLoopFormBeat(item.GetKind() == "heartbeat")
					setLoopOpen("")
					setLoopFormOpen(true)
				},
				OnOpenSession: openSession,
				OnOpenRun:     setRunOpen,
				OnClose:       func() { setLoopOpen("") },
				OnNotice:      p.OnNotice,
			}))
			break
		}
	}
	for _, hk := range data.Webhooks.GetHooks() {
		if hk.GetName() == hookOpen {
			cur := hk
			editable := !cur.GetDeclared() && cur.GetManaged() == ""
			var onEdit, onToggle, onRenew, onRotate func()
			if editable {
				onEdit = func() {
					setHookEdit(cur)
					setHookOpen("")
					setHookFormOpen(true)
				}
				onToggle = func() { toggleHookDisabled(cur) }
			}
			if cur.GetRenewalOwner() != "" {
				ownerKey := cur.GetRenewalOwner()
				onRenew = func() { renewOwner(ownerKey) }
			}
			if editable && autoHookKindPosted(cur, data.Webhooks) {
				onRotate = func() { setConfirmRotateHook(cur.GetName()) }
			}
			var onOpenSetting func(string)
			if openSettings != nil {
				onOpenSetting = func(key string) { openSettings("config", key) }
			}
			overlays = append(overlays, hookDetailDialog(hookDetailDialogProps{
				Runtime:          p.Runtime,
				Hook:             cur,
				Listed:           data.Webhooks,
				OnEdit:           onEdit,
				OnToggleDisabled: onToggle,
				OnRenew:          onRenew,
				OnRotate:         onRotate,
				OnOpenRun:        setRunOpen,
				OnOpenSetting:    onOpenSetting,
				OnOpenJob: func(jid string) {
					setSection("cron")
					setCronJobOpen(jid)
				},
				OnClose:  func() { setHookOpen("") },
				OnNotice: p.OnNotice,
			}))
			break
		}
	}
	if confirmRotateHook != "" {
		name := confirmRotateHook
		var rotateActions []element.Node
		if openSettings != nil {
			rotateActions = append(rotateActions, kit.SecondaryBtn("hook-rotate-settings", "Overlap setting", style.ToneAuto, func() {
				setConfirmRotateHook("")
				openSettings("config", "webhooks.rotation_overlap")
			}))
		}
		rotateActions = append(rotateActions,
			kit.SecondaryBtn("hook-rotate-confirm-cancel", "Cancel", style.ToneAuto, func() { setConfirmRotateHook("") }),
			kit.PrimaryBtn("hook-rotate-confirm-confirm", "Rotate", style.Danger, func() {
				setConfirmRotateHook("")
				if svcs == nil || svcs.Webhooks == nil {
					return
				}
				hookSvc := svcs.Webhooks
				reqID := rand.Text()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := hookSvc.Rotate(bg, &webhooksv1.NameRequest{Name: name, RequestId: reqID})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					setHookOpen("")
					setHookSecret(&autoHookSecretInfo{
						Name:   resp.GetHook().GetName(),
						URL:    resp.GetHook().GetUrl(),
						Secret: resp.GetSecret(),
						Sender: slices.Clone(resp.GetHook().GetSender()),
					})
				}()
			}),
		)
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "hook-rotate-confirm",
			Title:    "Rotate secret for " + name + "?",
			MaxWidth: 56,
			OnClose:  func() { setConfirmRotateHook("") },
			Actions:  rotateActions,
		}, component.Text("Creates a new secret. The old secret stops working after the rotation overlap configured in Settings.", style.Style{FG: t.FG, TextWrap: style.WrapWord})))
	}
	if cancelRun != nil {
		rn := cancelRun
		submitCancel := func() {
			if cancelBusy {
				return
			}
			if svcs == nil || svcs.Runner == nil {
				setCancelErr("Runner service is unavailable.")
				return
			}
			runnerSvc := svcs.Runner
			reqID := rand.Text()
			why := strings.TrimSpace(cancelReason)
			setCancelBusy(true)
			setCancelErr("")
			go func() {
				defer setCancelBusy(false)
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := runnerSvc.Cancel(bg, &runnerv1.CancelRequest{
					Id:        rn.GetId(),
					Reason:    why,
					RequestId: reqID,
				})
				if err != nil {
					setCancelErr(rt.DescribeError(err).Message)
					return
				}
				if p.OnNotice != nil {
					msg := strings.TrimSpace(resp.GetMessage())
					if msg == "" {
						msg = "Canceled " + rn.GetTitle()
					}
					p.OnNotice(msg)
				}
				setCancelRun(nil)
			}()
		}
		var cBody []element.Node
		if cancelErr != "" {
			cBody = append(cBody, autoErrorPanel(t, cancelErr))
		}
		cBody = append(cBody, autoField(t, "Reason (optional)", autoGrowInput("run-cancel-reason", cancelReason, setCancelReason, "Recorded in run history", true, submitCancel)))
		cLbl := "Cancel run"
		if cancelBusy {
			cLbl = "Canceling..."
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "run-cancel-confirm",
			Title:    "Cancel " + rn.GetTitle() + "?",
			Subtitle: autoMeta("Run "+rn.GetId(), rn.GetState()),
			MaxWidth: 58,
			OnClose:  func() { setCancelRun(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("run-cancel-dismiss", "Keep running", style.ToneAuto, func() { setCancelRun(nil) }),
				kit.PrimaryBtn("run-cancel-submit", cLbl, style.Danger, submitCancel),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, cBody...)))
	}
	if batchOpen != "" {
		overlays = append(overlays, batchDetailDialog(batchDetailDialogProps{
			Runtime:            p.Runtime,
			Name:               batchOpen,
			OnOpenRun:          setRunOpen,
			OnOpenSession:      openSession,
			OnOpenTrajectories: openTrajectories,
			OnClose:            func() { setBatchOpen("") },
			OnNotice:           p.OnNotice,
		}))
	}
	if runOpen != (autoRunRef{}) {
		overlays = append(overlays, runDetailDialog(runDetailDialogProps{
			Runtime:       p.Runtime,
			Ref:           runOpen,
			Live:          data.Runs,
			OnClose:       func() { setRunOpen(autoRunRef{}) },
			OnOpenSession: openSession,
			OnOpenOrigin:  openOrigin,
			OnCancelRun: func(rn *runnerv1.Run) {
				setCancelReason("")
				setCancelErr("")
				setCancelBusy(false)
				setCancelRun(rn)
			},
			OnNotice: p.OnNotice,
		}))
	}

	rightPane := customPane
	if rightPane == nil {
		rightPane = autoPinnedSection(sectionHeader, kit.KeyedScrollBody("auto-body-"+section, false, rows...))
	}
	var wb element.Node
	if p.Embedded {
		wb = component.Box(component.Props{
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
			Padding:   style.Edges{Left: 2, Right: 2, Top: 1},
		}, rightPane)
	} else {
		wb = kit.SidebarWorkbench(t, "auto-split", p.Viewport, "Automate", items, section, setSection, nil, rightPane)
	}
	// Always the same root, so opening a dialog or resizing keeps section filters and scroll position.
	children := append([]element.Node{wb}, overlays...)
	return component.Box(component.Props{Width: style.Full, Height: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, MinHeight: style.Zero}, children...)
})
