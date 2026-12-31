package views

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	debugv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1"
	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	monitoringv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1"
	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	promptv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type consoleData struct {
	Rev          uint64
	Loaded       bool
	LogsLoaded   bool
	LogFiles     []*logsv1.File
	LogFile      string
	Records      []*logsv1.Record
	Services     []*runnerv1.Service
	Monitoring   *monitoringv1.OverviewResponse
	Insights     *sessionsv1.InsightsResponse
	Stats        *sessionsv1.StatsResponse
	PromptSize   *promptv1.SizeResponse
	Checkpoints  *checkpointsv1.ListResponse
	Trajectories *trajectoriesv1.FilesResponse
	Cleanup      *diskcleanupv1.StatusResponse
	Status       *statusv1.ReportResponse
	DebugBusy    bool
	DebugBundle  *debugv1.CollectResponse
	ShareLinks   []*debugv1.Link
	Err          string
}

// ConsoleViewProps configures the Diagnostics console:
// Live logs, System status, Processes, Services, Insights, Storage, Checkpoints,
// Disk cleanup, Monitoring, Trajectories, and Debug bundle.
type ConsoleViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	NavSeq     uint64
	OnNotice   func(string)
}

// ConsoleView renders all diagnostics tools via a uniform SidebarWorkbench (zero "&" tabs).
var ConsoleView = component.New(func(c *state.Ctx, p ConsoleViewProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sessSnap := state.Use(c, p.Runtime.SessionStore)
	storeRef := state.UseRef(c, state.NewStore(consoleData{LogFile: "icebath"}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	resolveTab := func(sec string) (string, string) {
		switch sec {
		case "warn":
			return "logs", "warn"
		case "processes", "services", "status", "insights", "storage", "rollback", "cleanup", "monitoring", "trajectory", "debug":
			return sec, "all"
		default:
			return "logs", "all"
		}
	}
	initTab, initLvl := resolveTab(p.InitialSec)
	tab, setTab := state.UseState(c, initTab)
	logLevel, setLogLevel := state.UseState(c, initLvl)
	logFileSel, setLogFileSel := state.UseState(c, "")
	logSearch, setLogSearch := state.UseState(c, "")
	logPaused, setLogPaused := state.UseState(c, false)
	logPausedRef := state.UseRef(c, false)
	logPausedRef.Current = logPaused
	svcFilter, setSvcFilter := state.UseState(c, "")
	insightDays, setInsightDays := state.UseState(c, "14")
	confirmCP, setConfirmCP := state.UseState[*checkpointsv1.Checkpoint](c, nil)
	confirmShare, setConfirmShare := state.UseState(c, false)

	updateData := func(fn func(*consoleData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	loadDiagnostics := func(days int32) {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *consoleData) { d.Loaded = true })
			return
		}
		cwd := p.Runtime.CWD()
		sid := sessSnap.SessionID
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var logFiles []*logsv1.File
			var ins *sessionsv1.InsightsResponse
			var stats *sessionsv1.StatsResponse
			var psize *promptv1.SizeResponse
			var cps *checkpointsv1.ListResponse
			var traj *trajectoriesv1.FilesResponse
			var stat *statusv1.ReportResponse
			var firstErr string
			var errMu sync.Mutex
			noteErr := func(err error) {
				if err == nil {
					return
				}
				errMu.Lock()
				if firstErr == "" {
					firstErr = rt.DescribeError(err).Message
				}
				errMu.Unlock()
			}

			if svcs.Logs != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if resp, err := svcs.Logs.Files(bg, &logsv1.FilesRequest{}); err == nil && resp != nil {
						logFiles = resp.GetFiles()
					}
				}()
			}
			if svcs.Sessions != nil {
				wg.Add(2)
				go func() {
					defer wg.Done()
					var err error
					ins, err = svcs.Sessions.Insights(bg, &sessionsv1.InsightsRequest{Days: days})
					noteErr(err)
				}()
				go func() {
					defer wg.Done()
					stats, _ = svcs.Sessions.Stats(bg, &sessionsv1.StatsRequest{})
				}()
			}
			if svcs.Prompt != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					psize, _ = svcs.Prompt.Size(bg, &promptv1.SizeRequest{Directory: cwd})
				}()
			}
			if svcs.Checkpoints != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					cps, _ = svcs.Checkpoints.List(bg, &checkpointsv1.ListRequest{SessionId: sid})
				}()
			}
			if svcs.Trajectories != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					traj, _ = svcs.Trajectories.Files(bg, &trajectoriesv1.FilesRequest{})
				}()
			}
			if svcs.Status != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					stat, err = svcs.Status.Report(bg, &statusv1.ReportRequest{})
					noteErr(err)
				}()
			}
			wg.Wait()
			updateData(func(d *consoleData) {
				d.Loaded = true
				d.Err = firstErr
				if len(logFiles) > 0 {
					d.LogFiles = logFiles
				}
				d.Insights = ins
				d.Stats = stats
				d.PromptSize = psize
				d.Checkpoints = cps
				d.Trajectories = traj
				d.Status = stat
			})
		}()
	}

	daysNum := int32(14)
	switch insightDays {
	case "7":
		daysNum = 7
	case "30":
		daysNum = 30
	}

	state.UseEffect(c, func() state.Cleanup {
		loadDiagnostics(daysNum)
		return nil
	}, state.On(p.Runtime, shellSnap.Profile, sessSnap.SessionID, insightDays))

	// Live streams: Logs (per selected file), Background services, Monitoring, and Disk cleanup.
	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *consoleData) { d.LogsLoaded = true })
			return nil
		}
		var lfMu sync.Mutex
		var lf *icebath.LogFollower
		syncLogs := func(ch icebath.LogChange) {
			if logPausedRef.Current {
				return
			}
			lfMu.Lock()
			cur := lf
			lfMu.Unlock()
			if cur == nil {
				return
			}
			recs := append([]*logsv1.Record(nil), cur.Records()...)
			fname := ""
			if ch.Read != nil && ch.Read.GetFile() != nil {
				fname = ch.Read.GetFile().GetName()
			}
			updateData(func(d *consoleData) {
				d.LogsLoaded = true
				if fname != "" {
					d.LogFile = fname
				}
				d.Records = recs
			})
		}
		f := cli.FollowLog(p.Runtime.Ctx(), &logsv1.ReadRequest{File: logFileSel, Count: 160}, syncLogs, icebath.LogOptions{Keep: 250})
		lfMu.Lock()
		lf = f
		lfMu.Unlock()
		return func() { f.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, logFileSel))

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		sf := cli.FollowBackgroundServices(p.Runtime.Ctx(), &runnerv1.ServicesRequest{}, func(resp *runnerv1.ServicesResponse) {
			sv := append([]*runnerv1.Service(nil), resp.GetServices()...)
			updateData(func(d *consoleData) { d.Services = sv })
		}, icebath.FollowOptions{})
		mf := cli.FollowMonitoring(p.Runtime.Ctx(), &monitoringv1.OverviewRequest{}, func(resp *monitoringv1.OverviewResponse) {
			updateData(func(d *consoleData) { d.Monitoring = resp })
		}, icebath.FollowOptions{})
		cf := cli.FollowDiskCleanup(p.Runtime.Ctx(), &diskcleanupv1.StatusRequest{}, func(resp *diskcleanupv1.StatusResponse) {
			updateData(func(d *consoleData) { d.Cleanup = resp })
		}, icebath.FollowOptions{})
		return func() {
			sf.Stop()
			mf.Stop()
			cf.Stop()
		}
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		nextTab, nextLvl := resolveTab(p.InitialSec)
		setTab(nextTab)
		if p.InitialSec == "warn" {
			setLogLevel(nextLvl)
		}
		return nil
	}, state.On(p.InitialSec, p.NavSeq))

	svcs := p.Runtime.Services()
	refreshAll := func() { loadDiagnostics(daysNum) }

	var rightPane element.Node
	switch tab {
	case "processes":
		rightPane = kit.ScrollBody(false, engines.ProcessesPanel(engines.ProcessesPanelProps{
			Runtime:  p.Runtime,
			OnNotice: p.OnNotice,
		}))

	case "services":
		var svcHeadActs []element.Node
		if len(data.Services) <= 6 {
			svcHeadActs = append(svcHeadActs, kit.SecondaryBtn("svc-refresh", "Refresh", style.ToneAuto, refreshAll))
		}
		rows := []element.Node{
			kit.SectionHead(t, "Background services", "", svcHeadActs...),
		}
		if len(data.Services) == 0 {
			rows = append(rows, kit.EmptyState(t, "No background services running", "Background services hosted by icebath appear here.", nil))
		} else {
			if len(data.Services) > 6 {
				rows = append(rows, component.Row(component.Props{
					Width:      style.Full,
					Gap:        1,
					AlignItems: style.Center,
					FlexShrink: style.Off,
				},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "svc-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
								Value: state.Bind(svcFilter, setSvcFilter),
							},
							Placeholder: fmt.Sprintf("Filter %d services...", len(data.Services)),
						},
						Prefix: "⌕ ",
					}),
					kit.SecondaryBtn("svc-refresh", "Refresh", style.ToneAuto, refreshAll),
				))
			}
			q := strings.ToLower(strings.TrimSpace(svcFilter))
			var cardRows []element.Node
			for _, s := range data.Services {
				svc := s
				title := svc.GetTitle()
				if title == "" {
					title = svc.GetName()
				}
				if q != "" && !strings.Contains(strings.ToLower(title+" "+svc.GetName()+" "+svc.GetAbout()+" "+svc.GetSaid()), q) {
					continue
				}
				dot := t.FGDisabled
				switch svc.GetHealth() {
				case "well":
					dot = t.Success
				case "unwell":
					dot = t.Warning
				case "failed":
					dot = t.Danger
				default:
					if svc.GetUp() {
						dot = t.Success
					}
				}
				var metaParts []string
				if svc.GetPid() > 0 {
					pidStr := fmt.Sprintf("pid %d", svc.GetPid())
					if svc.GetUp() && svc.GetSince() != nil {
						if up := kit.FormatDurationShort(time.Since(svc.GetSince().AsTime())); up != "" {
							pidStr += " (+" + up + ")"
						}
					}
					metaParts = append(metaParts, pidStr)
				} else if svc.GetUp() && svc.GetSince() != nil {
					if up := kit.FormatDurationShort(time.Since(svc.GetSince().AsTime())); up != "" {
						metaParts = append(metaParts, "+"+up)
					}
				}
				if svc.GetElsewhere() {
					metaParts = append(metaParts, "peer")
				}
				if svc.GetUp() && !svc.GetReady() && svc.GetUnready() != "" {
					metaParts = append(metaParts, strings.ToLower(svc.GetUnready()))
				}
				var right []element.Node

				// Collapse multiple server verbs ("up", "down", "restart", "once") into ONE calm SplitButton per row.
				if svcs != nil && svcs.Runner != nil && len(svc.GetVerbs()) > 0 {
					targetPID := int32(0)
					if svc.GetElsewhere() {
						targetPID = svc.GetPid()
					}
					runVerb := func(verb string) func() {
						return func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								resp, err := svcs.Runner.Control(bg, &runnerv1.ControlRequest{
									Name: svc.GetName(),
									Verb: verb,
									Pid:  targetPID,
								})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									if resp.GetRefusal() != "" {
										p.OnNotice(resp.GetRefusal())
									} else if resp.GetDone() != "" {
										p.OnNotice(resp.GetDone())
									}
								}
							}()
						}
					}
					verbs := svc.GetVerbs()
					firstVerb := verbs[0]
					firstLbl, firstTone, isPrimary := serviceVerbButton(firstVerb)
					if len(verbs) == 1 {
						btnID := "svc-" + firstVerb + "-" + svc.GetName()
						if isPrimary {
							right = append(right, kit.PrimaryBtn(btnID, firstLbl, firstTone, runVerb(firstVerb)))
						} else {
							right = append(right, kit.SecondaryBtn(btnID, firstLbl, firstTone, runVerb(firstVerb)))
						}
					} else {
						var splitOpts []kit.SplitOption
						for _, v := range verbs[1:] {
							vlbl, _, _ := serviceVerbButton(v)
							splitOpts = append(splitOpts, kit.SplitOption{
								ID:    v,
								Label: vlbl,
								Run:   runVerb(v),
							})
						}
						right = append(right, kit.SplitButton(kit.SplitButtonProps{
							ID:        "svc-" + firstVerb + "-" + svc.GetName(),
							Label:     firstLbl,
							Primary:   isPrimary,
							Tone:      firstTone,
							OnDefault: runVerb(firstVerb),
							Options:   splitOpts,
						}))
					}
				}
				desc := strings.TrimSpace(svc.GetAbout())
				if u := strings.TrimSpace(svc.GetUnwell()); u != "" {
					if desc != "" {
						desc += " · " + u
					} else {
						desc = u
					}
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, title, strings.Join(metaParts, " · "), desc, right...))

				// Render child service units cleanly when present
				for _, u := range svc.GetUnits() {
					unit := u
					uDot := t.FGDisabled
					switch unit.GetState() {
					case "running":
						uDot = t.Success
					case "starting", "waiting":
						uDot = t.Warning
					case "failed":
						uDot = t.Danger
					}
					var uRight []element.Node
					if svcs != nil && svcs.Runner != nil && len(unit.GetVerbs()) > 0 {
						uName := unit.GetName()
						uProf := unit.GetProfile()
						runUnitVerb := func(verb string) func() {
							return func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
									defer cancel()
									resp, err := svcs.Runner.Control(bg, &runnerv1.ControlRequest{
										Name:    svc.GetName(),
										Unit:    uName,
										Profile: uProf,
										Verb:    verb,
									})
									if err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									} else if p.OnNotice != nil && resp.GetDone() != "" {
										p.OnNotice(resp.GetDone())
									}
								}()
							}
						}
						uVerbs := unit.GetVerbs()
						uLbl, uTone, _ := serviceVerbButton(uVerbs[0])
						if len(uVerbs) == 1 {
							uRight = append(uRight, kit.SecondaryBtn("unit-"+uVerbs[0]+"-"+svc.GetName()+"-"+uName, uLbl, uTone, runUnitVerb(uVerbs[0])))
						} else {
							var uOpts []kit.SplitOption
							for _, uv := range uVerbs[1:] {
								ul, _, _ := serviceVerbButton(uv)
								uOpts = append(uOpts, kit.SplitOption{ID: uv, Label: ul, Run: runUnitVerb(uv)})
							}
							uRight = append(uRight, kit.SplitButton(kit.SplitButtonProps{
								ID:        "unit-" + uVerbs[0] + "-" + svc.GetName() + "-" + uName,
								Label:     uLbl,
								Primary:   false,
								Tone:      uTone,
								OnDefault: runUnitVerb(uVerbs[0]),
								Options:   uOpts,
							}))
						}
					}
					uTitle := "↳ " + unit.GetTitle()
					if unit.GetTitle() == "" {
						uTitle = "↳ " + unit.GetName()
					}
					uMeta := unit.GetProfile()
					if st := strings.TrimSpace(unit.GetState()); st != "" {
						if uMeta != "" {
							uMeta += " · " + strings.ToLower(st)
						} else {
							uMeta = strings.ToLower(st)
						}
					}
					uDesc := unit.GetSaid()
					if unit.GetUnwell() != "" {
						uDesc = unit.GetUnwell()
					}
					cardRows = append(cardRows, kit.DotListRow(t, uDot, uTitle, uMeta, uDesc, uRight...))
				}
			}
			if len(cardRows) == 0 {
				rows = append(rows, kit.EmptyState(t, "No services match \""+svcFilter+"\"", "Clear the filter to see all background services.", nil))
			} else if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	case "status":
		var statusActs []element.Node
		if data.Status != nil && len(data.Status.GetSections()) > 0 {
			statusActs = append(statusActs, kit.SecondaryBtn("status-copy", "Copy report", style.ToneAuto, func() {
				if curApp == nil {
					return
				}
				var sb strings.Builder
				for _, sec := range data.Status.GetSections() {
					sb.WriteString("## " + sec.GetTitle() + "\n")
					for _, r := range sec.GetRows() {
						sb.WriteString(fmt.Sprintf("- %s: %s\n", r.GetLabel(), r.GetValue()))
						for _, n := range r.GetNotes() {
							sb.WriteString("  " + n + "\n")
						}
					}
					sb.WriteString("\n")
				}
				_ = curApp.Clipboard().Write(sb.String())
				if p.OnNotice != nil {
					p.OnNotice("Copied system status report")
				}
			}))
		}
		statusActs = append(statusActs, kit.SecondaryBtn("status-refresh", "Refresh", style.ToneAuto, refreshAll))
		rows := []element.Node{
			kit.SectionHead(t, "System status", "Runtime environment and service health", statusActs...),
		}
		if data.Err != "" && data.Status == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading system status..."))
		} else if data.Status == nil || len(data.Status.GetSections()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No status sections reported", "", nil))
		} else {
			if data.Status.GetLeft() != "" {
				rows = append(rows, kit.TintBar(t, style.Warning, 2,
					component.Text(data.Status.GetLeft(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			}
			for _, sec := range data.Status.GetSections() {
				title := strings.TrimSpace(sec.GetTitle())
				if title == "" {
					title = "General"
				}
				var statusRows []element.Node
				for _, r := range sec.GetRows() {
					statusRows = append(statusRows, renderStatusKVRow(t, r, 0))
				}
				if len(statusRows) == 0 {
					continue
				}
				if card := kit.GroupCard(t, title, "", nil, statusRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	case "insights":
		rows := []element.Node{
			kit.SectionHead(t, "Insights", "Session activity and token breakdown",
				kit.SegmentedBar("ins-days", []kit.SegmentOption{
					{ID: "ins-7d", Label: "7d", Value: "7"},
					{ID: "ins-14d", Label: "14d", Value: "14"},
					{ID: "ins-30d", Label: "30d", Value: "30"},
				}, insightDays, setInsightDays),
				kit.SecondaryBtn("ins-refresh", "Refresh", style.ToneAuto, refreshAll),
			),
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading usage insights..."))
		} else if data.Insights == nil {
			rows = append(rows, kit.EmptyState(t, "No usage data yet", "Session usage, token totals, and model costs appear here.", nil))
		} else {
			in := data.Insights
			rows = append(rows, kit.GroupCard(t, fmt.Sprintf("Last %d days", in.GetDays()), fmt.Sprintf("$%.2f estimated", in.GetCost()), nil,
				kit.ListRow(t, "Activity", fmt.Sprintf("%d sessions · %d messages", in.GetSessions(), in.GetMessages()),
					fmt.Sprintf("Tokens: %s in · %s out · %s cached", formatTokens(in.GetInput()), formatTokens(in.GetOutput()), formatTokens(in.GetCached()))),
			))
			var modelRows []element.Node
			for _, m := range in.GetModels() {
				modelRows = append(modelRows, kit.ListRow(t, m.GetModel(), m.GetProvider(), "",
					component.Text(fmt.Sprintf("%d calls · $%.2f", m.GetCalls(), m.GetCost()), style.Style{FG: t.FGSecondary, FlexShrink: style.Off}),
				))
			}
			if card := kit.GroupCard(t, "By model", fmt.Sprintf("%d models", len(modelRows)), nil, modelRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	case "storage":
		rows := []element.Node{
			kit.SectionHead(t, "Storage", "Session database and system prompt footprint",
				kit.SecondaryBtn("stor-refresh", "Refresh", style.ToneAuto, refreshAll),
			),
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Inspecting storage and prompt size..."))
		} else {
			if st := data.Stats; st != nil {
				var stRows []element.Node
				stRows = append(stRows,
					kit.ListRow(t, "Session store", kit.FormatBytes(st.GetBytes()), st.GetPath(),
						component.Text(fmt.Sprintf("%d sessions · %d messages", st.GetSessions(), st.GetMessages()), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
					),
				)
				if st.GetJournalMode() != "" {
					stRows = append(stRows, kit.ListRow(t, "SQLite journal", st.GetJournalMode(), st.GetExports()))
				}
				if card := kit.GroupCard(t, "Session database", st.GetProfile(), nil, stRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if ps := data.PromptSize; ps != nil {
				var pRows []element.Node
				pRows = append(pRows, kit.ListRow(t, "System prompt", kit.FormatBytes(ps.GetBytes()),
					fmt.Sprintf("%d chars · %d tools (%s)", ps.GetChars(), ps.GetTools(), kit.FormatBytes(ps.GetToolBytes())),
					component.Text(ps.GetModel(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
				))
				for _, sec := range ps.GetSections() {
					tier := ""
					if !strings.EqualFold(sec.GetTier(), sec.GetName()) {
						tier = sec.GetTier()
					}
					pRows = append(pRows, kit.ListRow(t, sec.GetName(), tier, "",
						component.Text(kit.FormatBytes(sec.GetBytes()), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
					))
				}
				if card := kit.GroupCard(t, "Prompt footprint", ps.GetPlatform(), nil, pRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if data.Stats == nil && data.PromptSize == nil {
				rows = append(rows, kit.EmptyState(t, "Storage statistics unavailable", "", nil))
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	case "rollback":
		rows := []element.Node{
			kit.SectionHead(t, "Checkpoints", "Workspace snapshots captured before edits",
				kit.SecondaryBtn("cp-refresh", "Refresh", style.ToneAuto, refreshAll),
			),
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading checkpoints..."))
		} else if data.Checkpoints == nil || len(data.Checkpoints.GetCheckpoints()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No checkpoints", "Workspace snapshots captured before edits appear here.", nil))
		} else {
			var cardRows []element.Node
			for _, cp := range data.Checkpoints.GetCheckpoints() {
				chk := cp
				meta := fmt.Sprintf("%d files (+%d -%d)", chk.GetFiles(), chk.GetInsertions(), chk.GetDeletions())
				cardRows = append(cardRows, kit.ListRow(t, chk.GetShort(), meta, chk.GetReason(),
					kit.SecondaryBtn("cp-restore-"+chk.GetHash(), "Restore", style.Danger, func() {
						setConfirmCP(chk)
					}),
				))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	case "cleanup":
		rows := []element.Node{
			kit.SectionHead(t, "Disk cleanup", "Reclaim cached artifacts and temporary files"),
		}
		if data.Cleanup == nil && !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Scanning disk usage..."))
		} else if data.Cleanup == nil {
			rows = append(rows, kit.EmptyState(t, "Disk cleanup status unavailable", "", nil))
		} else {
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.ListRow(t, "Reclaimable space", kit.FormatBytes(data.Cleanup.GetSize()), "Temporary caches and expired tool outputs.",
					kit.PrimaryBtn("cleanup-run", "Clean now", style.Primary, func() {
						if svcs == nil || svcs.DiskCleanup == nil {
							return
						}
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
							defer cancel()
							_, err := svcs.DiskCleanup.Run(bg, &diskcleanupv1.RunRequest{})
							if err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								p.OnNotice("Disk cleanup completed")
							}
						}()
					}),
				),
			))
		}
		rightPane = kit.ScrollBody(false, rows...)

	case "monitoring":
		rows := []element.Node{
			kit.SectionHead(t, "Monitoring", "Telemetry and trace exporters"),
		}
		if data.Monitoring == nil && !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading telemetry exporters..."))
		} else if data.Monitoring == nil || len(data.Monitoring.GetExports()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No telemetry exporters configured", "Configure OpenTelemetry or Langfuse in Settings.", nil))
		} else {
			var cardRows []element.Node
			for _, ex := range data.Monitoring.GetExports() {
				exp := ex
				dot := t.FGSecondary
				if exp.GetOn() {
					dot = t.Success
				} else if len(exp.GetProblems()) > 0 {
					dot = t.Danger
				} else if len(exp.GetWarnings()) > 0 {
					dot = t.Warning
				}
				var acts []element.Node
				if exp.GetScrape() == nil && exp.GetEnabled() && svcs != nil && svcs.Monitoring != nil {
					ename := exp.GetName()
					acts = append(acts,
						kit.SecondaryBtn("mon-test-"+ename, "Test", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
								defer cancel()
								if _, err := svcs.Monitoring.Test(bg, &monitoringv1.TestRequest{Export: ename}); err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice("Telemetry test sent to " + exp.GetTitle())
								}
							}()
						}),
						kit.SecondaryBtn("mon-flush-"+ename, "Flush", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
								defer cancel()
								if _, err := svcs.Monitoring.Flush(bg, &monitoringv1.FlushRequest{Export: ename}); err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice("Flushed " + exp.GetTitle())
								}
							}()
						}),
					)
				}
				desc := exp.GetLeaves()
				if len(exp.GetProblems()) > 0 {
					desc = strings.Join(exp.GetProblems(), " · ")
				} else if len(exp.GetWarnings()) > 0 {
					desc = strings.Join(exp.GetWarnings(), " · ")
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, exp.GetTitle(), "", desc, acts...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	case "trajectory":
		var trajActs []element.Node
		if data.Trajectories != nil && svcs != nil && svcs.Trajectories != nil {
			saving := data.Trajectories.GetSaving()
			trajActs = append(trajActs,
				component.Row(component.Props{Gap: 1, AlignItems: style.Center},
					component.Text("Auto-save", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
					component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "traj-save-toggle"},
							Value: state.Bind(saving, func(on bool) {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
									defer cancel()
									if _, err := svcs.Trajectories.Save(bg, &trajectoriesv1.SaveRequest{On: on}); err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									refreshAll()
								}()
							}),
						},
					}),
				),
				kit.SecondaryBtn("traj-compress", "Compress", style.Primary, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
						defer cancel()
						if _, err := svcs.Trajectories.Compress(bg, &trajectoriesv1.CompressRequest{}); err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						if p.OnNotice != nil {
							p.OnNotice("Started trajectory compression job")
						}
					}()
				}),
			)
		}
		trajActs = append(trajActs, kit.SecondaryBtn("traj-refresh", "Refresh", style.ToneAuto, refreshAll))
		rows := []element.Node{
			kit.SectionHead(t, "Trajectories", "Recorded evaluation traces", trajActs...),
		}
		if jp := engines.JobsPanel(engines.JobsPanelProps{
			Runtime:       p.Runtime,
			FilterOwner:   "trajectories",
			HideWhenEmpty: true,
			Title:         "Compression jobs",
			OnNotice:      p.OnNotice,
		}); jp != nil {
			rows = append(rows, jp)
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading trajectory files..."))
		} else if data.Trajectories == nil || len(data.Trajectories.GetFiles()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No trajectory files yet", "Exported evaluation trajectories appear here.", nil))
		} else {
			var cardRows []element.Node
			for _, f := range data.Trajectories.GetFiles() {
				cardRows = append(cardRows, kit.ListRow(t, f.GetTitle(), fmt.Sprintf("%d lines · %s · %s", f.GetLines(), kit.FormatBytes(f.GetSize()), f.GetKind()), f.GetPath()))
			}
			if card := kit.GroupCard(t, "", data.Trajectories.GetFolder(), nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	case "debug":
		collectBtnLbl := "Collect bundle"
		if data.DebugBusy {
			collectBtnLbl = "Collecting..."
		}
		rows := []element.Node{
			kit.SectionHead(t, "Debug bundle", "Collect redacted diagnostics for support"),
			kit.GroupCard(t, "", "", nil,
				kit.ListRow(t, "Support bundle", "", "Packages redacted configuration, recent logs, and doctor findings.",
					kit.PrimaryBtn("debug-collect", collectBtnLbl, style.Primary, func() {
						if svcs == nil || svcs.Debug == nil || data.DebugBusy {
							return
						}
						updateData(func(d *consoleData) { d.DebugBusy = true; d.ShareLinks = nil })
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 25*time.Second)
							defer cancel()
							resp, err := svcs.Debug.Collect(bg, &debugv1.CollectRequest{})
							updateData(func(d *consoleData) {
								d.DebugBusy = false
								if err == nil {
									d.DebugBundle = resp
								}
							})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
						}()
					}),
				),
			),
		}
		if data.DebugBusy {
			rows = append(rows, kit.LoadingRow(t, "Collecting redacted diagnostics..."))
		}
		if b := data.DebugBundle; b != nil {
			var bundleActs []element.Node
			if curApp != nil && len(b.GetParts()) > 0 {
				bundleActs = append(bundleActs, kit.SecondaryBtn("debug-copy", "Copy report", style.ToneAuto, func() {
					var sb strings.Builder
					for _, part := range b.GetParts() {
						sb.WriteString("=== " + part.GetTitle() + " ===\n" + part.GetText() + "\n\n")
					}
					_ = curApp.Clipboard().Write(sb.String())
					if p.OnNotice != nil {
						p.OnNotice("Copied debug bundle to clipboard")
					}
				}))
			}
			if b.GetToken() != "" && svcs != nil && svcs.Debug != nil {
				bundleActs = append(bundleActs, kit.SecondaryBtn("debug-share", "Share link", style.Primary, func() {
					setConfirmShare(true)
				}))
			}
			rows = append(rows, kit.GroupCard(t, "Collected bundle", fmt.Sprintf("%d parts", len(b.GetParts())),
				component.Row(component.Props{Gap: 1, AlignItems: style.Center}, bundleActs...),
				component.Text(b.GetNotice(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			))
		}
		if len(data.ShareLinks) > 0 {
			var linkRows []element.Node
			for _, lk := range data.ShareLinks {
				linkRows = append(linkRows, kit.ListRow(t, lk.GetTitle(), lk.GetAddress(), lk.GetService()))
			}
			if card := kit.GroupCard(t, "Shared links", "", nil, linkRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	default:
		// Live structured logs stream with inline level filter, log file picker, search, pause, and hanging indent.
		q := strings.ToLower(strings.TrimSpace(logSearch))
		var logRows []element.Node
		for _, rec := range data.Records {
			lvl := strings.ToUpper(strings.TrimSpace(rec.GetLevel()))
			if lvl == "" {
				lvl = "INFO"
			}
			switch logLevel {
			case "info":
				if lvl != "INFO" {
					continue
				}
			case "warn":
				if lvl != "WARN" && lvl != "WARNING" && lvl != "ERROR" && lvl != "FATAL" {
					continue
				}
			case "error":
				if lvl != "ERROR" && lvl != "FATAL" {
					continue
				}
			}
			msg := rec.GetMessage()
			if msg == "" {
				msg = rec.GetLine()
			}
			comp := rec.GetComponent()
			if comp != "" && strings.HasPrefix(strings.ToLower(msg), strings.ToLower(comp)+": ") {
				msg = msg[len(comp)+2:]
			}
			if q != "" && !strings.Contains(strings.ToLower(comp+" "+msg+" "+lvl), q) {
				continue
			}
			ts := ""
			if rec.GetTime() != nil {
				ts = rec.GetTime().AsTime().Local().Format("15:04:05")
			}
			lvlColor := t.Primary
			switch lvl {
			case "WARN", "WARNING":
				lvlColor = t.Warning
			case "ERROR", "FATAL":
				lvlColor = t.Danger
			case "DEBUG":
				lvlColor = t.FGSecondary
			}
			msgSpans := []text.Span{{Text: msg, Ink: style.Ink{FG: t.FG}}}
			for _, fld := range rec.GetFields() {
				if fld.GetName() != "" && fld.GetValue() != "" {
					msgSpans = append(msgSpans, text.Span{
						Text: fmt.Sprintf("  %s=%s", fld.GetName(), fld.GetValue()),
						Ink:  style.Ink{FG: t.FGSecondary},
					})
				}
			}
			prefix := component.RichText(component.Props{Width: style.Cells(30), TextWrap: style.WrapNone, FlexShrink: style.Off},
				text.Span{Text: fmt.Sprintf("%-8s ", ts), Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: fmt.Sprintf("%-5s ", lvl), Ink: style.Ink{FG: lvlColor, Attrs: style.Bold}},
				text.Span{Text: fmt.Sprintf("%-14s ", comp), Ink: style.Ink{FG: t.FGSecondary}},
			)
			logRows = append(logRows, component.Row(component.Props{Width: style.Full, AlignItems: style.Start},
				prefix,
				component.RichText(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}, msgSpans...),
			))
		}
		if len(logRows) == 0 {
			if !data.LogsLoaded {
				logRows = append(logRows, kit.LoadingRow(t, "Waiting for log records..."))
			} else if len(data.Records) > 0 {
				logRows = append(logRows, kit.EmptyState(t, "No matching log records", "Adjust the level filter or search query.", nil))
			} else {
				logRows = append(logRows, kit.EmptyState(t, "No log records yet", "Server and plugin log output streams live here.", nil))
			}
		}

		var headRight []element.Node
		if len(data.LogFiles) > 1 {
			var fileOpts []component.Choice[string]
			for _, f := range data.LogFiles {
				lbl := f.GetTitle()
				if lbl == "" {
					lbl = f.GetName()
				}
				fileOpts = append(fileOpts, component.Choice[string]{Item: component.Item{Label: lbl}, Value: f.GetName()})
			}
			activeFile := logFileSel
			if activeFile == "" {
				activeFile = data.LogFiles[0].GetName()
			}
			headRight = append(headRight, component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "logs-file-select", Width: style.Cells(20)},
					Value: state.Bind(activeFile, setLogFileSel),
				},
				Choices: component.Choices[string]{Options: fileOpts},
			}))
		}
		pauseLbl := "Pause"
		if logPaused {
			pauseLbl = "Resume"
		}
		headRight = append(headRight, kit.SecondaryBtn("logs-pause-toggle", pauseLbl, style.ToneAuto, func() {
			setLogPaused(!logPaused)
		}))

		logToolbar := component.Row(component.Props{
			Width:          style.Full,
			Padding:        style.Edges{Right: 1},
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            1,
			FlexWrap:       style.On,
			FlexShrink:     style.Off,
		},
			kit.SegmentedBar("logs-level", []kit.SegmentOption{
				{ID: "log-lvl-all", Label: "All", Value: "all"},
				{ID: "log-lvl-info", Label: "Info", Value: "info"},
				{ID: "log-lvl-warn", Label: "Warn+", Value: "warn"},
				{ID: "log-lvl-error", Label: "Error", Value: "error"},
			}, logLevel, setLogLevel),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "logs-search", Width: style.Cells(26)},
						Value: state.Bind(logSearch, setLogSearch),
					},
					Placeholder: "Filter logs...",
				},
				Prefix: "⌕ ",
			}),
		)

		rightPane = component.Col(component.Props{
			Width:     style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinHeight: style.Zero,
			Gap:       1,
		},
			component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
				kit.SectionHead(t, "Live logs", data.LogFile, headRight...),
			),
			logToolbar,
			component.ScrollView(component.ScrollViewProps{
				Props:     kit.FlexFill,
				FollowEnd: !logPaused,
			},
				component.Col(component.Props{
					Width:      style.Full,
					Padding:    style.Edges{Bottom: 1},
					Gap:        0,
					FlexShrink: style.Off,
				}, logRows...),
			),
		)
	}

	items := []kit.SegmentOption{
		{ID: "con-nav-all", Label: "Live logs", Value: "logs"},
		{ID: "con-nav-status", Label: "System status", Value: "status"},
		{ID: "con-nav-processes", Label: "Processes", Value: "processes"},
		{ID: "con-nav-services", Label: "Services", Value: "services"},
		{ID: "con-nav-insights", Label: "Insights", Value: "insights"},
		{ID: "con-nav-storage", Label: "Storage", Value: "storage"},
		{ID: "con-nav-rollback", Label: "Checkpoints", Value: "rollback"},
		{ID: "con-nav-cleanup", Label: "Disk cleanup", Value: "cleanup"},
		{ID: "con-nav-monitoring", Label: "Monitoring", Value: "monitoring"},
		{ID: "con-nav-trajectory", Label: "Trajectories", Value: "trajectory"},
		{ID: "con-nav-debug", Label: "Debug bundle", Value: "debug"},
	}

	wb := kit.SidebarWorkbench(t, "console-split", p.Viewport, "Diagnostics", items, tab, setTab, nil, rightPane)
	var overlays []element.Node

	if confirmCP != nil {
		chk := confirmCP
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "cp-confirm-dialog",
			Title:        "Restore workspace to " + chk.GetShort() + "?",
			Message:      fmt.Sprintf("This reverts %d files (+%d -%d). Unsaved edits may be overwritten.", chk.GetFiles(), chk.GetInsertions(), chk.GetDeletions()),
			ConfirmLabel: "Restore",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmCP(nil) },
			OnConfirm: func() {
				setConfirmCP(nil)
				if svcs == nil || svcs.Checkpoints == nil {
					return
				}
				sid := sessSnap.SessionID
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					_, err := svcs.Checkpoints.Restore(bg, &checkpointsv1.RestoreRequest{
						SessionId:  sid,
						Checkpoint: chk.GetHash(),
					})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Restored checkpoint " + chk.GetShort())
					}
					refreshAll()
				}()
			},
		}))
	}

	if confirmShare && data.DebugBundle != nil {
		b := data.DebugBundle
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "debug-share-confirm",
			Title:        "Upload debug bundle?",
			Message:      b.GetNotice(),
			ConfirmLabel: "Upload",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirmShare(false) },
			OnConfirm: func() {
				setConfirmShare(false)
				if svcs == nil || svcs.Debug == nil {
					return
				}
				tok := b.GetToken()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Debug.Share(bg, &debugv1.ShareRequest{Token: tok})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					updateData(func(d *consoleData) { d.ShareLinks = resp.GetLinks() })
					if p.OnNotice != nil {
						p.OnNotice("Uploaded debug bundle")
					}
				}()
			},
		}))
	}

	if len(overlays) == 0 {
		return wb
	}
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, append([]element.Node{wb}, overlays...)...)
})

func serviceVerbButton(verb string) (label string, tone style.Tone, primary bool) {
	switch verb {
	case "up":
		return "Start", style.Primary, true
	case "down":
		return "Stop", style.Danger, false
	case "restart":
		return "Restart", style.ToneAuto, false
	case "once":
		return "Run once", style.ToneAuto, false
	default:
		if len(verb) > 0 {
			return strings.ToUpper(verb[:1]) + verb[1:], style.ToneAuto, false
		}
		return verb, style.ToneAuto, false
	}
}

func renderStatusKVRow(t style.Theme, r *statusv1.Row, depth int) element.Node {
	dot := t.FGSecondary
	switch r.GetMark() {
	case statusv1.Mark_MARK_GOOD:
		dot = t.Success
	case statusv1.Mark_MARK_WARN:
		dot = t.Warning
	case statusv1.Mark_MARK_BAD:
		dot = t.Danger
	}
	indent := depth * 2
	line := component.Row(component.Props{
		Width:      style.Full,
		AlignItems: style.Start,
		Padding:    style.Edges{Left: style.Cells(indent)},
		Gap:        1,
		FlexShrink: style.Off,
	},
		component.Text("●", style.Style{FG: dot, Width: style.Cells(1), TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text(r.GetLabel(), style.Style{FG: t.FGSecondary, Width: style.Cells(22), TextWrap: style.WrapTruncate, FlexShrink: style.Off}),
		component.Text(r.GetValue(), style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
	)
	if len(r.GetNotes()) == 0 && len(r.GetRows()) == 0 {
		return line
	}
	children := []element.Node{line}
	for _, note := range r.GetNotes() {
		if trimmed := strings.TrimSpace(note); trimmed != "" {
			children = append(children, component.Text(trimmed, style.Style{
				FG:       t.FGSecondary,
				Padding:  style.Edges{Left: style.Cells(indent + 2)},
				TextWrap: style.WrapWord,
			}))
		}
	}
	for _, sub := range r.GetRows() {
		children = append(children, renderStatusKVRow(t, sub, depth+1))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, children...)
}

func formatTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}
