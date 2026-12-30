package views

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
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

// AutomationViewProps configures Cron jobs, Loops, Webhooks, Unattended runs, and Batches.
type AutomationViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	NavSeq     uint64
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

	initSec := "cron"
	switch p.InitialSec {
	case "loops", "webhooks", "runs", "batch":
		initSec = p.InitialSec
	}
	section, setSection := state.UseState(c, initSec)

	// Cron modals
	cronNewOpen, setCronNewOpen := state.UseState(c, false)
	cronNewName, setCronNewName := state.UseState(c, "")
	cronNewSched, setCronNewSched := state.UseState(c, "")
	cronNewPrompt, setCronNewPrompt := state.UseState(c, "")
	confirmRemoveCron, setConfirmRemoveCron := state.UseState[*cronv1.Job](c, nil)

	// Loops modals
	loopNewOpen, setLoopNewOpen := state.UseState(c, false)
	loopNewSess, setLoopNewSess := state.UseState(c, "")
	loopNewEvery, setLoopNewEvery := state.UseState(c, "")
	loopNewPrompt, setLoopNewPrompt := state.UseState(c, "")
	confirmRemoveLoop, setConfirmRemoveLoop := state.UseState[*loopsv1.Loop](c, nil)

	// Webhooks modals
	hookNewOpen, setHookNewOpen := state.UseState(c, false)
	hookNewName, setHookNewName := state.UseState(c, "")
	hookNewEvents, setHookNewEvents := state.UseState(c, "")
	hookNewPrompt, setHookNewPrompt := state.UseState(c, "")
	hookSecretShown, setHookSecretShown := state.UseState(c, "")
	confirmRemoveHook, setConfirmRemoveHook := state.UseState[*webhooksv1.Hook](c, nil)

	// Batches modal
	batchNewOpen, setBatchNewOpen := state.UseState(c, false)
	batchNewName, setBatchNewName := state.UseState(c, "")
	batchNewDataset, setBatchNewDataset := state.UseState(c, "")
	batchNewWorkers, setBatchNewWorkers := state.UseState(c, "")
	batchNewMax, setBatchNewMax := state.UseState(c, "")

	updateData := func(fn func(*autoData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	state.UseEffect(c, func() state.Cleanup {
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
		lf := cli.FollowLoops(p.Runtime.Ctx(), &loopsv1.ListRequest{}, func(resp *loopsv1.ListResponse) {
			updateData(func(d *autoData) { d.Loops = resp; d.LoopsLoaded = true })
		}, icebath.FollowOptions{})
		wf := cli.FollowWebhooks(p.Runtime.Ctx(), &webhooksv1.ListRequest{}, func(resp *webhooksv1.ListResponse) {
			updateData(func(d *autoData) { d.Webhooks = resp; d.WebhooksLoaded = true })
		}, icebath.FollowOptions{})
		rf := cli.FollowUnattendedRuns(p.Runtime.Ctx(), &runnerv1.ListRequest{}, func(resp *runnerv1.ListResponse) {
			updateData(func(d *autoData) { d.Runs = resp; d.RunsLoaded = true })
		}, icebath.FollowOptions{})
		return func() {
			cf.Stop()
			lf.Stop()
			wf.Stop()
			rf.Stop()
		}
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSection(initSec)
		return nil
	}, state.On(initSec, p.NavSeq))

	svcs := p.Runtime.Services()
	openNewCron := func() {
		setCronNewName("")
		setCronNewSched("every 1h")
		setCronNewPrompt("")
		setCronNewOpen(true)
	}
	openNewLoop := func() {
		setLoopNewSess(p.Runtime.SessionStore.Get().SessionID)
		setLoopNewEvery("15m")
		setLoopNewPrompt("")
		setLoopNewOpen(true)
	}
	openNewHook := func() {
		setHookNewName("")
		setHookNewEvents("")
		setHookNewPrompt("")
		setHookNewOpen(true)
	}
	openNewBatch := func() {
		setBatchNewName("")
		setBatchNewDataset("")
		setBatchNewWorkers("")
		setBatchNewMax("")
		setBatchNewOpen(true)
	}

	var rows []element.Node
	switch section {
	case "loops":
		var loops []*loopsv1.Loop
		if data.Loops != nil {
			loops = data.Loops.GetLoops()
		}
		var headActs []element.Node
		if svcs != nil && svcs.Loops != nil {
			headActs = append(headActs, kit.PrimaryBtn("loop-new-btn", "+ New loop", style.Primary, openNewLoop))
		}
		rows = append(rows, kit.SectionHead(t, "Loops", fmt.Sprintf("%d configured", len(loops)), headActs...))
		if data.Loops != nil && data.Loops.GetProblem() != "" {
			rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text(data.Loops.GetProblem(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
		}
		if !data.LoopsLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading loops..."))
		} else if len(loops) == 0 {
			rows = append(rows, kit.EmptyState(t, "No loops active", "Recurring session loops and heartbeats stream live here.", nil))
		} else {
			var cardRows []element.Node
			for _, lpItem := range loops {
				lp := lpItem
				dot := t.FGSecondary
				stateLbl := lp.GetState()
				if lp.GetRunning() {
					dot = t.Primary
					stateLbl = "Running"
				} else if strings.EqualFold(lp.GetState(), "active") {
					dot = t.Success
					stateLbl = "Active"
				} else if strings.EqualFold(lp.GetState(), "paused") {
					dot = t.Warning
					stateLbl = "Paused"
				} else if stateLbl == "" {
					stateLbl = "Done"
				}
				title := lp.GetTitle()
				if title == "" {
					title = lp.GetSession()
				}
				var metaParts []string
				if lp.GetKind() != "" {
					metaParts = append(metaParts, lp.GetKind())
				}
				if lp.GetCadence() != "" {
					metaParts = append(metaParts, lp.GetCadence())
				}
				if lp.GetTimes() > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%d/%d runs", lp.GetRuns(), lp.GetTimes()))
				} else if lp.GetRuns() > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%d runs", lp.GetRuns()))
				}
				if lp.GetNext() != nil {
					metaParts = append(metaParts, "next "+lp.GetNext().AsTime().Local().Format("15:04"))
				}
				desc := strings.TrimSpace(lp.GetPrompt())
				if lp.GetReason() != "" {
					if desc != "" {
						desc += "\n" + lp.GetReason()
					} else {
						desc = lp.GetReason()
					}
				}
				if stateLbl != "" {
					metaParts = append([]string{strings.ToLower(stateLbl)}, metaParts...)
				}
				var right []element.Node
				if svcs != nil && svcs.Loops != nil {
					key := lp.GetSession() + "-" + lp.GetKind()
					acts := lp.GetActions()
					if slices.Contains(acts, "pause") {
						right = append(right, kit.SecondaryBtn("loop-pause-"+key, "Pause", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Loops.Pause(bg, &loopsv1.LoopRequest{Session: lp.GetSession(), Kind: lp.GetKind()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					if slices.Contains(acts, "resume") {
						right = append(right, kit.PrimaryBtn("loop-resume-"+key, "Resume", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Loops.Resume(bg, &loopsv1.LoopRequest{Session: lp.GetSession(), Kind: lp.GetKind()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					if slices.Contains(acts, "stop") {
						right = append(right, kit.SecondaryBtn("loop-stop-"+key, "Stop", style.Danger, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Loops.Stop(bg, &loopsv1.LoopRequest{Session: lp.GetSession(), Kind: lp.GetKind()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					if slices.Contains(acts, "remove") {
						right = append(right, kit.SecondaryBtn("loop-rm-"+key, "Remove", style.ToneAuto, func() {
							setConfirmRemoveLoop(lp)
						}))
					}
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, title, strings.Join(metaParts, " · "), desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "webhooks":
		var hooks []*webhooksv1.Hook
		var listener *webhooksv1.Listener
		if data.Webhooks != nil {
			hooks = data.Webhooks.GetHooks()
			listener = data.Webhooks.GetListener()
		}
		meta := fmt.Sprintf("%d hooks", len(hooks))
		if listener != nil {
			if listener.GetListening() {
				meta = "Listening on " + listener.GetAddress()
			} else if listener.GetEnabled() {
				meta = "Listener enabled (not listening)"
			} else {
				meta = "Listener off"
			}
		}
		var headActs []element.Node
		if svcs != nil && svcs.Webhooks != nil {
			headActs = append(headActs, kit.PrimaryBtn("hook-new-btn", "+ New webhook", style.Primary, openNewHook))
		}
		rows = append(rows, kit.SectionHead(t, "Webhooks", meta, headActs...))
		if listener != nil && listener.GetProblem() != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(listener.GetProblem(), style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if !data.WebhooksLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading webhooks..."))
		} else if len(hooks) == 0 {
			rows = append(rows, kit.EmptyState(t, "No webhooks configured", "Inbound webhook triggers and deliveries appear here.", nil))
		} else {
			var cardRows []element.Node
			for _, hkItem := range hooks {
				hk := hkItem
				dot := t.Success
				stateLbl := "Active"
				if hk.GetProblem() != "" {
					dot = t.Danger
					stateLbl = "Error"
				} else if hk.GetDisabled() {
					dot = t.FGSecondary
					stateLbl = "Disabled"
				}
				var metaParts []string
				if len(hk.GetEvents()) > 0 {
					metaParts = append(metaParts, strings.Join(hk.GetEvents(), ", "))
				}
				if hk.GetUrl() != "" {
					metaParts = append(metaParts, hk.GetUrl())
				}
				if hk.GetDeliverShown() != "" {
					metaParts = append(metaParts, "→ "+hk.GetDeliverShown())
				}
				desc := hk.GetDescription()
				if hk.GetProblem() != "" {
					desc = hk.GetProblem()
				}
				if stateLbl != "" {
					metaParts = append([]string{strings.ToLower(stateLbl)}, metaParts...)
				}
				var right []element.Node
				if svcs != nil && svcs.Webhooks != nil {
					right = append(right, kit.SecondaryBtn("hook-test-"+hk.GetName(), "Test", style.ToneAuto, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
							defer cancel()
							resp, err := svcs.Webhooks.Test(bg, &webhooksv1.TestRequest{Name: hk.GetName()})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil {
								note := strings.TrimSpace(resp.GetNote())
								if note == "" {
									note = fmt.Sprintf("HTTP %d", resp.GetStatus())
								}
								p.OnNotice(fmt.Sprintf("%s test: %s", hk.GetName(), note))
							}
						}()
					}))
					if !hk.GetDeclared() {
						right = append(right, kit.SecondaryBtn("hook-rm-"+hk.GetName(), "Remove", style.Danger, func() {
							setConfirmRemoveHook(hk)
						}))
					}
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, hk.GetName(), strings.Join(metaParts, " · "), desc, right...))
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
		rows = append(rows, kit.SectionHead(t, "Unattended runs", fmt.Sprintf("%d live · %d recent", len(live), len(recent))))
		all := append(append([]*runnerv1.Run(nil), live...), recent...)
		if !data.RunsLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading unattended runs..."))
		} else if len(all) == 0 {
			rows = append(rows, kit.EmptyState(t, "No unattended runs", "Runs triggered by cron jobs, webhooks, and loops stream live here.", nil))
		} else {
			var cardRows []element.Node
			for _, rn := range all {
				run := rn
				dot := t.FGSecondary
				if strings.EqualFold(run.GetState(), "running") {
					dot = t.Success
				} else if run.GetFailure() != "" {
					dot = t.Danger
				}
				var right []element.Node
				if strings.EqualFold(run.GetState(), "running") && svcs != nil && svcs.Runner != nil {
					right = append(right, kit.SecondaryBtn("run-cancel-"+run.GetId(), "Cancel", style.Danger, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							_, err := svcs.Runner.Cancel(bg, &runnerv1.CancelRequest{Id: run.GetId()})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
						}()
					}))
				}
				var leftNotes []element.Node
				if fail := strings.TrimSpace(run.GetFailure()); fail != "" {
					leftNotes = append(leftNotes, component.Text(fail, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
				}
				cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, run.GetTitle(), run.GetSourceTitle(), strings.TrimSpace(run.GetReply()), leftNotes, 0, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "batch":
		var headActs []element.Node
		if svcs != nil && svcs.Batch != nil {
			headActs = append(headActs, kit.PrimaryBtn("batch-new-btn", "+ New batch", style.Primary, openNewBatch))
		}
		rows = append(rows, kit.SectionHead(t, "Batches", "Parallel prompt dataset batches", headActs...))
		rows = append(rows, engines.JobsPanel(engines.JobsPanelProps{
			Runtime:       p.Runtime,
			FilterOwner:   "batches",
			HideWhenEmpty: false,
			Title:         "Batch runs",
			EmptyTitle:    "No batch jobs",
			EmptyHint:     "Run the agent over a JSONL prompt dataset to track parallel progress here.",
			OnNotice:      p.OnNotice,
		}))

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
			headActs = append(headActs,
				kit.PrimaryBtn("cron-new-btn", "+ New schedule", style.Primary, openNewCron),
				kit.SecondaryBtn("cron-tick-btn", "Check due", style.ToneAuto, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
						defer cancel()
						if _, err := svcs.Cron.Tick(bg, &cronv1.TickRequest{}); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if p.OnNotice != nil {
							p.OnNotice("Checked scheduled jobs")
						}
					}()
				}),
			)
		}
		rows = append(rows, kit.SectionHead(t, "Cron jobs", fmt.Sprintf("%d scheduled", len(jobs)), headActs...))
		if data.Cron != nil && strings.TrimSpace(data.Cron.GetNotice()) != "" {
			rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text(data.Cron.GetNotice(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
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
					hRight = append(hRight, kit.SecondaryBtn("cron-lift-"+h.GetProvider(), "Lift hold", style.ToneAuto, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							if resp, err := svcs.Cron.Lift(bg, &cronv1.LiftRequest{Provider: h.GetProvider()}); err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil && resp.GetSaid() != "" {
								p.OnNotice(resp.GetSaid())
							}
						}()
					}))
				}
				holdRows = append(holdRows, kit.ListRow(t, h.GetProvider()+" hold", fmt.Sprintf("%d jobs held · %s", h.GetHeld(), untilStr), h.GetError(), hRight...))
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
				} else if strings.EqualFold(job.GetState(), "paused") {
					dot = t.Warning
				} else if strings.EqualFold(job.GetState(), "completed") {
					dot = t.FGSecondary
				}
				title := job.GetTitle()
				if title == "" {
					title = job.GetName()
				}
				if title == "" {
					title = job.GetId()
				}
				var metaParts []string
				if job.GetSchedule() != "" {
					metaParts = append(metaParts, job.GetSchedule())
				}
				if job.GetNextRun() != nil {
					metaParts = append(metaParts, "next "+job.GetNextRun().AsTime().Local().Format("Jan 2 15:04"))
				}
				if job.GetDeliverShown() != "" {
					metaParts = append(metaParts, "→ "+job.GetDeliverShown())
				}
				var right []element.Node
				if svcs != nil && svcs.Cron != nil {
					if job.GetRunning() {
						right = append(right, kit.SecondaryBtn("cron-cancel-"+job.GetId(), "Cancel", style.Danger, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Cron.Cancel(bg, &cronv1.JobRequest{Id: job.GetId()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					} else {
						right = append(right, kit.PrimaryBtn("cron-run-"+job.GetId(), "Run now", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								_, err := svcs.Cron.Run(bg, &cronv1.RunRequest{Id: job.GetId()})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if p.OnNotice != nil {
									p.OnNotice("Triggered " + title)
								}
							}()
						}))
					}
					if strings.EqualFold(job.GetState(), "paused") {
						right = append(right, kit.SecondaryBtn("cron-resume-"+job.GetId(), "Resume", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Cron.Resume(bg, &cronv1.ResumeRequest{Id: job.GetId()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					} else if !strings.EqualFold(job.GetState(), "completed") {
						right = append(right, kit.SecondaryBtn("cron-pause-"+job.GetId(), "Pause", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Cron.Pause(bg, &cronv1.JobRequest{Id: job.GetId()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					if inc := job.GetIncident(); inc != nil && inc.GetAcked() == nil && inc.GetClosed() == nil {
						incID := inc.GetId()
						right = append(right, kit.SecondaryBtn("cron-ack-"+job.GetId(), "Ack", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Cron.Ack(bg, &cronv1.AckRequest{Id: incID}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					right = append(right, kit.SecondaryBtn("cron-rm-"+job.GetId(), "Remove", style.Danger, func() {
						setConfirmRemoveCron(job)
					}))
				}
				var leftNotes []element.Node
				if errTxt := strings.TrimSpace(job.GetLastError()); errTxt != "" {
					leftNotes = append(leftNotes, component.Text("Last error: "+errTxt, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
				}
				if delErr := strings.TrimSpace(job.GetLastDeliveryError()); delErr != "" {
					leftNotes = append(leftNotes, component.Text("Delivery error: "+delErr, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
				}
				cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, title, strings.Join(metaParts, " · "), job.GetPrompt(), leftNotes, 0, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if len(suggestions) > 0 {
			var sugRows []element.Node
			for _, sg := range suggestions {
				s := sg
				meta := s.GetMeaning()
				if meta == "" {
					meta = s.GetSchedule()
				}
				var sRight []element.Node
				if svcs != nil && svcs.Cron != nil {
					sRight = append(sRight,
						kit.SecondaryBtn("cron-sug-ok-"+s.GetId(), "Accept", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Cron.Accept(bg, &cronv1.SuggestionRequest{Id: s.GetId()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if p.OnNotice != nil {
									p.OnNotice("Scheduled " + s.GetTitle())
								}
							}()
						}),
						kit.SecondaryBtn("cron-sug-no-"+s.GetId(), "Dismiss", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Cron.Dismiss(bg, &cronv1.SuggestionRequest{Id: s.GetId()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}),
					)
				}
				sugRows = append(sugRows, kit.ListRow(t, s.GetTitle(), meta, s.GetDescription(), sRight...))
			}
			if card := kit.GroupCard(t, "Suggestions", fmt.Sprintf("%d pending", len(sugRows)), nil, sugRows...); card != nil {
				rows = append(rows, card)
			}
		}
	}

	items := []kit.SegmentOption{
		{ID: "auto-cron", Label: "Cron jobs", Value: "cron"},
		{ID: "auto-loops", Label: "Loops", Value: "loops"},
		{ID: "auto-webhooks", Label: "Webhooks", Value: "webhooks"},
		{ID: "auto-runs", Label: "Unattended runs", Value: "runs"},
		{ID: "auto-batch", Label: "Batches", Value: "batch"},
	}

	var overlays []element.Node
	if cronNewOpen {
		submitCron := func() {
			sched := strings.TrimSpace(cronNewSched)
			prompt := strings.TrimSpace(cronNewPrompt)
			if sched == "" || prompt == "" || svcs == nil || svcs.Cron == nil {
				return
			}
			name := strings.TrimSpace(cronNewName)
			setCronNewOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				changes := &cronv1.Changes{
					Schedule: &sched,
					Prompt:   &prompt,
				}
				if name != "" {
					changes.Name = &name
				}
				resp, err := svcs.Cron.Save(bg, &cronv1.SaveRequest{Changes: changes})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					lbl := resp.GetJob().GetTitle()
					if lbl == "" {
						lbl = name
					}
					p.OnNotice("Saved cron job " + lbl)
				}
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "cron-new-modal",
			Title:    "New cron job",
			Subtitle: "Schedule a recurring agent prompt",
			MaxWidth: 64,
			OnClose:  func() { setCronNewOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("cron-new-cancel", "Cancel", style.ToneAuto, func() { setCronNewOpen(false) }),
				kit.PrimaryBtn("cron-new-submit", "Save schedule", style.Primary, submitCron),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Name (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "cron-new-name", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(cronNewName, setCronNewName),
						},
						Placeholder: "e.g. Morning briefing",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Schedule", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "cron-new-sched", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(cronNewSched, setCronNewSched),
						},
						Placeholder: "every 2h or 0 9 * * 1-5",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Prompt", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "cron-new-prompt", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(cronNewPrompt, setCronNewPrompt),
						},
						Placeholder: "What should the agent do on each run?",
						OnSubmit:    func(string) { submitCron() },
					},
				}),
			),
		))
	}

	if confirmRemoveCron != nil {
		jb := confirmRemoveCron
		lbl := jb.GetTitle()
		if lbl == "" {
			lbl = jb.GetId()
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "cron-remove-confirm",
			Title:        "Remove " + lbl + "?",
			Message:      "Deletes this cron job along with its saved outputs, notepad, and incidents.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemoveCron(nil) },
			OnConfirm: func() {
				setConfirmRemoveCron(nil)
				if svcs == nil || svcs.Cron == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.Cron.Remove(bg, &cronv1.RemoveRequest{Id: jb.GetId()}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Removed " + lbl)
					}
				}()
			},
		}))
	}

	if loopNewOpen {
		submitLoop := func() {
			sess := strings.TrimSpace(loopNewSess)
			prompt := strings.TrimSpace(loopNewPrompt)
			if sess == "" || prompt == "" || svcs == nil || svcs.Loops == nil {
				return
			}
			every := strings.TrimSpace(loopNewEvery)
			setLoopNewOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
				defer cancel()
				resp, err := svcs.Loops.SetLoop(bg, &loopsv1.SetLoopRequest{
					Session: sess,
					Every:   every,
					Prompt:  prompt,
				})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil && resp.GetMessage() != "" {
					p.OnNotice(resp.GetMessage())
				}
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "loop-new-modal",
			Title:    "New session loop",
			Subtitle: "Configure a recurring wakeup on a session",
			MaxWidth: 62,
			OnClose:  func() { setLoopNewOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("loop-new-cancel", "Cancel", style.ToneAuto, func() { setLoopNewOpen(false) }),
				kit.PrimaryBtn("loop-new-submit", "Start loop", style.Primary, submitLoop),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Session ID", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "loop-new-sess", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(loopNewSess, setLoopNewSess),
						},
						Placeholder: "Target session ID",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Interval (empty for agent-paced)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "loop-new-every", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(loopNewEvery, setLoopNewEvery),
						},
						Placeholder: "e.g. 15m or 1h",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Prompt", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "loop-new-prompt", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(loopNewPrompt, setLoopNewPrompt),
						},
						Placeholder: "Prompt sent on each wakeup",
						OnSubmit:    func(string) { submitLoop() },
					},
				}),
			),
		))
	}

	if confirmRemoveLoop != nil {
		lp := confirmRemoveLoop
		lbl := lp.GetTitle()
		if lbl == "" {
			lbl = lp.GetSession()
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "loop-remove-confirm",
			Title:        "Remove loop on " + lbl + "?",
			Message:      "Cancels any active wakeup and deletes this " + lp.GetKind() + " configuration.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemoveLoop(nil) },
			OnConfirm: func() {
				setConfirmRemoveLoop(nil)
				if svcs == nil || svcs.Loops == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Loops.Remove(bg, &loopsv1.LoopRequest{Session: lp.GetSession(), Kind: lp.GetKind()}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
				}()
			},
		}))
	}

	if hookNewOpen {
		submitHook := func() {
			name := strings.TrimSpace(hookNewName)
			if name == "" || svcs == nil || svcs.Webhooks == nil {
				return
			}
			var evs []string
			for _, part := range strings.Split(hookNewEvents, ",") {
				if e := strings.TrimSpace(part); e != "" {
					evs = append(evs, e)
				}
			}
			prompt := strings.TrimSpace(hookNewPrompt)
			setHookNewOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				resp, err := svcs.Webhooks.Save(bg, &webhooksv1.SaveRequest{
					Hook: &webhooksv1.Hook{
						Name:   name,
						Events: evs,
						Prompt: prompt,
					},
				})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if sec := strings.TrimSpace(resp.GetSecret()); sec != "" {
					setHookSecretShown(sec)
				} else if p.OnNotice != nil {
					p.OnNotice("Saved webhook " + name)
				}
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "hook-new-modal",
			Title:    "New webhook",
			Subtitle: "Create an inbound HTTP webhook route",
			MaxWidth: 62,
			OnClose:  func() { setHookNewOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("hook-new-cancel", "Cancel", style.ToneAuto, func() { setHookNewOpen(false) }),
				kit.PrimaryBtn("hook-new-submit", "Create webhook", style.Primary, submitHook),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Name (lowercase letters, digits, hyphens)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "hook-new-name", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(hookNewName, setHookNewName),
						},
						Placeholder: "e.g. github-ci",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Events (optional, comma-separated)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "hook-new-events", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(hookNewEvents, setHookNewEvents),
						},
						Placeholder: "push, pull_request",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Prompt template (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "hook-new-prompt", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(hookNewPrompt, setHookNewPrompt),
						},
						Placeholder: "Summarize incoming event...",
						OnSubmit:    func(string) { submitHook() },
					},
				}),
			),
		))
	}

	if hookSecretShown != "" {
		sec := hookSecretShown
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "hook-secret-modal",
			Title:    "Webhook secret",
			Subtitle: "Shown once — copy this secret into your external sender now",
			MaxWidth: 64,
			OnClose:  func() { setHookSecretShown("") },
			Actions: []element.Node{
				kit.SecondaryBtn("hook-secret-copy", "Copy secret", style.ToneAuto, func() {
					if curApp != nil {
						_ = curApp.Clipboard().Write(sec)
					}
					if p.OnNotice != nil {
						p.OnNotice("Webhook secret copied")
					}
				}),
				kit.PrimaryBtn("hook-secret-done", "Done", style.Primary, func() { setHookSecretShown("") }),
			},
		},
			component.Box(component.Props{Width: style.Full, Elevation: style.Flat, Padding: style.Edges{Top: 1, Bottom: 1, Left: 2, Right: 2}},
				component.Text(sec, style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapWord}),
			),
		))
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
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Webhooks.Remove(bg, &webhooksv1.NameRequest{Name: hk.GetName()}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Removed webhook " + hk.GetName())
					}
				}()
			},
		}))
	}

	if batchNewOpen {
		submitBatch := func() {
			ds := strings.TrimSpace(batchNewDataset)
			if ds == "" || svcs == nil || svcs.Batch == nil {
				return
			}
			opts := &batchv1.Options{
				Name:    strings.TrimSpace(batchNewName),
				Dataset: ds,
			}
			if w, err := strconv.Atoi(strings.TrimSpace(batchNewWorkers)); err == nil && w > 0 {
				opts.Workers = int32(w)
			}
			if m, err := strconv.Atoi(strings.TrimSpace(batchNewMax)); err == nil && m > 0 {
				opts.MaxSamples = int32(m)
			}
			setBatchNewOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
				defer cancel()
				resp, err := svcs.Batch.Start(bg, &batchv1.StartRequest{Options: opts})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					lbl := resp.GetJob().GetTitle()
					if lbl == "" {
						lbl = opts.Name
					}
					p.OnNotice("Started batch " + lbl)
				}
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "batch-new-modal",
			Title:    "New batch run",
			Subtitle: "Run the agent in parallel over a JSONL prompt dataset",
			MaxWidth: 64,
			OnClose:  func() { setBatchNewOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("batch-new-cancel", "Cancel", style.ToneAuto, func() { setBatchNewOpen(false) }),
				kit.PrimaryBtn("batch-new-submit", "Start batch", style.Primary, submitBatch),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Dataset JSONL path", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "batch-new-ds", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(batchNewDataset, setBatchNewDataset),
						},
						Placeholder: "/path/to/prompts.jsonl",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Batch name (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "batch-new-name", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(batchNewName, setBatchNewName),
						},
						Placeholder: "Defaults to dataset filename",
					},
				}),
			),
			component.Row(component.Props{Width: style.Full, Gap: 2},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					component.Text("Workers (optional)", style.Style{FG: t.FGSecondary}),
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "batch-new-workers", Width: style.Full, Elevation: style.Flat},
								Value: state.Bind(batchNewWorkers, setBatchNewWorkers),
							},
							Placeholder: "Default",
						},
					}),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					component.Text("Max rows (optional)", style.Style{FG: t.FGSecondary}),
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "batch-new-max", Width: style.Full, Elevation: style.Flat},
								Value: state.Bind(batchNewMax, setBatchNewMax),
							},
							Placeholder: "All rows",
							OnSubmit:    func(string) { submitBatch() },
						},
					}),
				),
			),
		))
	}

	wb := kit.SidebarWorkbench(t, "auto-split", p.Viewport, "Automation", items, section, setSection, nil, kit.ScrollBody(false, rows...))
	if len(overlays) == 0 {
		return wb
	}
	children := append([]element.Node{wb}, overlays...)
	return component.Box(component.Props{Width: style.Full, Height: style.Full}, children...)
})
