package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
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
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type consoleData struct {
	Rev             uint64
	Loaded          bool
	LogsLoaded      bool
	LogsErr         string
	LogFiles        []*logsv1.File
	LogFile         string
	LogComponents   []string
	LogSessions     []string
	LogCut          bool
	Records         []*logsv1.Record
	ServicesLoaded  bool
	Services        []*runnerv1.Service
	ServicesErr     string
	Monitoring      *monitoringv1.OverviewResponse
	Insights        *sessionsv1.InsightsResponse
	InsightsErr     string
	Stats           *sessionsv1.StatsResponse
	StatsErr        string
	Analytics       *sessionsv1.AnalyticsResponse
	AnalyticsErr    string
	PromptSize      *promptv1.SizeResponse
	PromptSizeErr   string
	Checkpoints     *checkpointsv1.ListResponse
	CheckpointsErr  string
	LastRestore     *checkpointsv1.RestoreResponse
	Trajectories    *trajectoriesv1.FilesResponse
	TrajectoriesErr string
	Cleanup         *diskcleanupv1.StatusResponse
	Status          *statusv1.ReportResponse
	StatusErr       string
	Health          *statusv1.HealthResponse
	HealthErr       string
	DebugBusy       bool
	DebugBundle     *debugv1.CollectResponse
	ShareLinks      []*debugv1.Link
	Err             string
}

// ConsoleViewProps configures the Diagnostics console:
// Live logs, System status, Processes, Services, Insights, Storage, Checkpoints,
// Disk cleanup, Monitoring, Trajectories, and Debug bundle.
type ConsoleViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	Argument   string
	Target     string
	NavSeq     uint64
	Embedded   bool
	InlineFlow bool
	OnNavigate func(nav.Route)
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
		case "processes", "services", "status", "insights", "storage", "storage_all", "rollback", "cleanup", "monitoring", "trajectory", "debug":
			return sec, "all"
		default:
			return "logs", "all"
		}
	}
	initTab, initLvl := resolveTab(p.InitialSec)
	initLogFile := ""
	if initTab == "logs" && strings.TrimSpace(p.Argument) != "" {
		initLogFile = strings.TrimSpace(p.Argument)
	}
	tab, setTab := state.UseState(c, initTab)
	logLevel, setLogLevel := state.UseState(c, initLvl)
	logFileSel, setLogFileSel := state.UseState(c, initLogFile)
	logComp, setLogComp := state.UseState(c, "")
	logSess, setLogSess := state.UseState(c, "")
	logSince, setLogSince := state.UseState(c, component.TimeSpan{})
	logOlder, setLogOlder := state.UseState(c, false)
	logSearch, setLogSearch := state.UseState(c, "")
	logSearchDeb := state.UseDebounce(c, strings.TrimSpace(logSearch), 250*time.Millisecond)
	logSinceArg := ""
	switch logSince.Kind {
	case component.TimeDuration, component.TimeAt:
		logSinceArg = logSince.String()
	case component.TimeBetween:
		if !logSince.Start.IsZero() {
			logSinceArg = logSince.Start.Local().Format("2006-01-02 15:04")
		}
	}
	logRecordOpen, setLogRecordOpen := state.UseState[*logsv1.Record](c, nil)
	logPaused, setLogPaused := state.UseState(c, false)
	logPausedRef := state.UseRef(c, false)
	logPausedRef.Current = logPaused
	svcFilter, setSvcFilter := state.UseState(c, "")
	insightDays, setInsightDays := state.UseState(c, "14")
	statusDepth, setStatusDepth := state.UseState(c, "compact")
	statusHidden, setStatusHidden := state.UseState(c, false)
	statusSection, setStatusSection := state.UseState(c, "")
	statusSectionDeb := state.UseDebounce(c, strings.TrimSpace(statusSection), 250*time.Millisecond)
	confirmCP, setConfirmCP := state.UseState[*checkpointsv1.Checkpoint](c, nil)
	confirmCPFile, setConfirmCPFile := state.UseState(c, "")
	confirmCPAll, setConfirmCPAll := state.UseState(c, false)
	confirmCleanupRun, setConfirmCleanupRun := state.UseState(c, false)
	confirmShare, setConfirmShare := state.UseState(c, false)
	debugFull, setDebugFull := state.UseState(c, false)
	debugLines, setDebugLines := state.UseState(c, "")
	debugAlone, setDebugAlone := state.UseState(c, false)
	debugPartOpen, setDebugPartOpen := state.UseState[*debugv1.Part](c, nil)
	diffCP, setDiffCP := state.UseState[*checkpointsv1.Checkpoint](c, nil)
	statusText, setStatusText := state.UseState(c, false)
	monView, setMonView := state.UseState(c, "exports")
	monToggleConfirm, setMonToggleConfirm := state.UseState[*monitoringv1.Export](c, nil)
	tokenOpen, setTokenOpen := state.UseState(c, false)
	tokenAddr, setTokenAddr := state.UseState(c, "")
	tokenHas, setTokenHas := state.UseState(c, false)
	uploadFile, setUploadFile := state.UseState[*trajectoriesv1.File](c, nil)
	trajCompressOpen, setTrajCompressOpen := state.UseState(c, false)
	trajCompressInput, setTrajCompressInput := state.UseState(c, "")
	trajJobOpen, setTrajJobOpen := state.UseState(c, "")

	updateData := func(fn func(*consoleData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	refreshServices := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Runner == nil {
			updateData(func(d *consoleData) { d.ServicesLoaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Runner.Services(bg, &runnerv1.ServicesRequest{})
			updateData(func(d *consoleData) {
				d.ServicesLoaded = true
				if err != nil {
					d.ServicesErr = rt.DescribeError(err).Message
				} else {
					d.ServicesErr = ""
					d.Services = append([]*runnerv1.Service(nil), resp.GetServices()...)
				}
			})
		}()
	}

	loadDiagnostics := func(days int32) {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *consoleData) { d.Loaded = true })
			return
		}
		cwd := p.Runtime.CWD()
		sid := sessSnap.SessionID
		depthEnum := statusv1.Depth_DEPTH_UNSPECIFIED
		switch statusDepth {
		case "full":
			depthEnum = statusv1.Depth_DEPTH_FULL
		case "deep":
			depthEnum = statusv1.Depth_DEPTH_DEEP
		}
		hidden := statusHidden
		secFilter := statusSectionDeb
		go func() {
			timeout := 15 * time.Second
			if depthEnum == statusv1.Depth_DEPTH_DEEP {
				timeout = 45 * time.Second
			}
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), timeout)
			defer cancel()
			var wg sync.WaitGroup
			var logFiles []*logsv1.File
			var logsErr string
			var ins *sessionsv1.InsightsResponse
			var insErr string
			var stats *sessionsv1.StatsResponse
			var statsErr string
			var usage *sessionsv1.AnalyticsResponse
			var usageErr string
			var psize *promptv1.SizeResponse
			var psizeErr string
			var cps *checkpointsv1.ListResponse
			var cpsErr string
			var traj *trajectoriesv1.FilesResponse
			var trajErr string
			var stat *statusv1.ReportResponse
			var statErr string
			var health *statusv1.HealthResponse
			var healthErr string
			var firstErr string
			var errMu sync.Mutex
			noteErr := func(err error) string {
				if err == nil {
					return ""
				}
				msg := rt.DescribeError(err).Message
				errMu.Lock()
				if firstErr == "" {
					firstErr = msg
				}
				errMu.Unlock()
				return msg
			}

			if svcs.Logs != nil && tab == "logs" {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := svcs.Logs.Files(bg, &logsv1.FilesRequest{})
					if err != nil {
						logsErr = noteErr(err)
					} else if resp != nil {
						logFiles = resp.GetFiles()
					}
				}()
			}
			if svcs.Sessions != nil && tab == "insights" {
				wg.Add(2)
				go func() {
					defer wg.Done()
					var err error
					usage, err = svcs.Sessions.Analytics(bg, &sessionsv1.AnalyticsRequest{Days: days})
					usageErr = noteErr(err)
				}()
				go func() {
					defer wg.Done()
					var err error
					ins, err = svcs.Sessions.Insights(bg, &sessionsv1.InsightsRequest{Days: days})
					insErr = noteErr(err)
				}()
			}
			isStorage := tab == "storage" || tab == "storage_all"
			if svcs.Sessions != nil && isStorage {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					stats, err = svcs.Sessions.Stats(bg, &sessionsv1.StatsRequest{})
					statsErr = noteErr(err)
				}()
			}
			if svcs.Prompt != nil && isStorage {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					psize, err = svcs.Prompt.Size(bg, &promptv1.SizeRequest{Directory: cwd})
					psizeErr = noteErr(err)
				}()
			}
			if svcs.Checkpoints != nil && tab == "rollback" {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					cps, err = svcs.Checkpoints.List(bg, &checkpointsv1.ListRequest{SessionId: sid})
					cpsErr = noteErr(err)
				}()
			}
			if svcs.Trajectories != nil && (tab == "trajectory" || isStorage) {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var err error
					traj, err = svcs.Trajectories.Files(bg, &trajectoriesv1.FilesRequest{})
					trajErr = noteErr(err)
				}()
			}
			if svcs.Status != nil && tab == "status" {
				wg.Add(2)
				go func() {
					defer wg.Done()
					var err error
					health, err = svcs.Status.Health(bg, &statusv1.HealthRequest{})
					healthErr = noteErr(err)
				}()
				go func() {
					defer wg.Done()
					var err error
					stat, err = svcs.Status.Report(bg, &statusv1.ReportRequest{
						Depth:   depthEnum,
						Hidden:  hidden,
						Section: secFilter,
					})
					statErr = noteErr(err)
				}()
			}
			wg.Wait()
			activeTab := tab
			updateData(func(d *consoleData) {
				d.Loaded = true
				d.Err = firstErr
				switch activeTab {
				case "logs":
					d.LogsErr = logsErr
					if logsErr == "" {
						d.LogFiles = logFiles
					}
				case "insights":
					d.Insights = ins
					d.InsightsErr = insErr
					d.Analytics = usage
					d.AnalyticsErr = usageErr
				case "storage", "storage_all":
					d.Stats = stats
					d.StatsErr = statsErr
					d.PromptSize = psize
					d.PromptSizeErr = psizeErr
					d.Trajectories = traj
					d.TrajectoriesErr = trajErr
				case "rollback":
					d.Checkpoints = cps
					d.CheckpointsErr = cpsErr
				case "trajectory":
					d.Trajectories = traj
					d.TrajectoriesErr = trajErr
				case "status":
					d.Status = stat
					d.StatusErr = statErr
					d.Health = health
					d.HealthErr = healthErr
				}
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
	}, state.On(p.Runtime, shellSnap.Profile, sessSnap.SessionID, tab, insightDays, statusDepth, statusHidden, statusSectionDeb))

	// Live log follower with server-side Filter + Older support (active only when viewing Logs).
	state.UseEffect(c, func() state.Cleanup {
		if tab != "logs" {
			return nil
		}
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
			var comps, sess []string
			var cut bool
			hasRead := ch.Read != nil
			if ch.Read != nil {
				if ch.Read.GetFile() != nil {
					fname = ch.Read.GetFile().GetName()
				}
				comps = append([]string(nil), ch.Read.GetComponents()...)
				sess = append([]string(nil), ch.Read.GetSessions()...)
				cut = ch.Read.GetCut()
			}
			updateData(func(d *consoleData) {
				d.LogsLoaded = true
				if fname != "" {
					d.LogFile = fname
				}
				if hasRead {
					d.LogComponents = comps
					d.LogSessions = sess
					d.LogCut = cut
				}
				d.Records = recs
			})
		}
		srvLevel := ""
		if logLevel != "all" {
			srvLevel = logLevel
		}
		flt := &logsv1.Filter{
			Level:     srvLevel,
			Component: logComp,
			Session:   logSess,
			Since:     logSinceArg,
			Search:    logSearchDeb,
		}
		req := &logsv1.ReadRequest{
			File:   logFileSel,
			Filter: flt,
			Count:  300,
			Older:  logOlder,
		}
		f := cli.FollowLog(p.Runtime.Ctx(), req, syncLogs, icebath.LogOptions{Keep: 500})
		lfMu.Lock()
		lf = f
		lfMu.Unlock()
		return func() { f.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, tab == "logs", logFileSel, logLevel, logComp, logSess, logSinceArg, logSearchDeb, logOlder))

	// Clear profile-scoped state immediately when switching profiles.
	state.UseEffect(c, func() state.Cleanup {
		updateData(func(d *consoleData) {
			d.LogFiles = nil
			d.LogComponents = nil
			d.LogSessions = nil
			d.LogCut = false
			d.Records = nil
			d.Services = nil
			d.ServicesLoaded = false
			d.ServicesErr = ""
			d.Monitoring = nil
			d.Cleanup = nil
			d.DebugBundle = nil
			d.ShareLinks = nil
			d.LastRestore = nil
		})
		setLogComp("")
		setLogSess("")
		setLogRecordOpen(nil)
		setDebugPartOpen(nil)
		setTrajJobOpen("")
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	// Background services live follower (active only on Services tab).
	state.UseEffect(c, func() state.Cleanup {
		if tab != "services" {
			return nil
		}
		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *consoleData) { d.ServicesLoaded = true })
			return nil
		}
		sf := cli.FollowBackgroundServices(p.Runtime.Ctx(), &runnerv1.ServicesRequest{}, func(resp *runnerv1.ServicesResponse) {
			sv := append([]*runnerv1.Service(nil), resp.GetServices()...)
			updateData(func(d *consoleData) {
				d.ServicesLoaded = true
				d.ServicesErr = ""
				d.Services = sv
			})
		}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
			if ev.Kind == icebath.FollowEnded && ev.Err != nil {
				updateData(func(d *consoleData) {
					d.ServicesLoaded = true
					if len(d.Services) == 0 {
						d.ServicesErr = rt.DescribeError(ev.Err).Message
					}
				})
			}
		}})
		return func() { sf.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, tab == "services"))

	// Monitoring live follower (active only on Monitoring tab).
	state.UseEffect(c, func() state.Cleanup {
		if tab != "monitoring" {
			return nil
		}
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		mf := cli.FollowMonitoring(p.Runtime.Ctx(), &monitoringv1.OverviewRequest{}, func(resp *monitoringv1.OverviewResponse) {
			updateData(func(d *consoleData) { d.Monitoring = resp })
		}, icebath.FollowOptions{})
		return func() { mf.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, tab == "monitoring"))

	// Disk cleanup live follower (active on Cleanup and unified Storage tabs so Disk usage breakdown populates).
	wantCleanup := tab == "cleanup" || tab == "storage" || tab == "storage_all"
	state.UseEffect(c, func() state.Cleanup {
		if !wantCleanup {
			return nil
		}
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		cf := cli.FollowDiskCleanup(p.Runtime.Ctx(), &diskcleanupv1.StatusRequest{}, func(resp *diskcleanupv1.StatusResponse) {
			updateData(func(d *consoleData) { d.Cleanup = resp })
		}, icebath.FollowOptions{})
		return func() { cf.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, wantCleanup))

	state.UseEffect(c, func() state.Cleanup {
		nextTab, nextLvl := resolveTab(p.InitialSec)
		setTab(nextTab)
		if p.InitialSec == "warn" {
			setLogLevel(nextLvl)
		}
		if nextTab == "logs" && strings.TrimSpace(p.Argument) != "" {
			setLogFileSel(strings.TrimSpace(p.Argument))
			setLogComp("")
			setLogSess("")
		}
		return nil
	}, state.On(p.InitialSec, p.Argument, p.NavSeq))

	svcs := p.Runtime.Services()
	refreshAll := func() { loadDiagnostics(daysNum) }
	openSettingsBtn := func(id, label, area string) element.Node {
		if p.OnNavigate == nil {
			return nil
		}
		if label == "" {
			label = "Settings"
		}
		return kit.SecondaryBtn(id, label, style.ToneAuto, func() {
			p.OnNavigate(nav.ResolveConfigRoute(area, area))
		})
	}

	wrapBody := func(key string, children ...element.Node) element.Node {
		if p.InlineFlow {
			return kit.InlineBody(key, children...)
		}
		return kit.KeyedScrollBody(key, false, children...)
	}
	var rightPane element.Node
	switch tab {
	case "processes":
		rightPane = wrapBody("con-tab-processes", engines.ProcessesPanel(engines.ProcessesPanelProps{
			Runtime:  p.Runtime,
			OnNotice: p.OnNotice,
		}))

	case "services":
		var svcHeadActs []element.Node
		if len(data.Services) <= 6 {
			svcHeadActs = append(svcHeadActs, kit.SecondaryBtn("svc-refresh", "Refresh", style.ToneAuto, refreshServices))
		}
		rows := []element.Node{
			kit.SectionHead(t, "Background services", "", svcHeadActs...),
		}
		if !data.ServicesLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading background services..."))
		} else if data.ServicesErr != "" && len(data.Services) == 0 {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.ServicesErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if len(data.Services) == 0 {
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
							Placeholder: fmt.Sprintf("Filter %s...", kit.Plural(len(data.Services), "service", "services")),
						},
						Prefix: "⌕ ",
					}),
					kit.SecondaryBtn("svc-refresh", "Refresh", style.ToneAuto, refreshServices),
				))
			}
			q := strings.ToLower(strings.TrimSpace(svcFilter))
			var cardRows []element.Node
			for sIdx, s := range data.Services {
				svc := s
				title := cmp.Or(svc.GetTitle(), svc.GetName())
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
				targetPID := int32(0)
				if svc.GetElsewhere() {
					targetPID = svc.GetPid()
				}

				// Collapse multiple server verbs ("up", "down", "restart", "once") into ONE calm SplitButton per row.
				if svcs != nil && svcs.Runner != nil && len(svc.GetVerbs()) > 0 {
					runVerb := func(verb string) func() {
						return func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								resp, err := svcs.Runner.Control(bg, &runnerv1.ControlRequest{
									Name:      svc.GetName(),
									Verb:      verb,
									Pid:       targetPID,
									RequestId: rand.Text(),
								})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									if resp.GetRefusal() != "" {
										msg := resp.GetRefusal()
										if resp.GetHint() != "" {
											msg += " — " + resp.GetHint()
										}
										p.OnNotice(msg)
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
					svcKey := fmt.Sprintf("svc-%s-%s-%d", firstVerb, svc.GetName(), sIdx)
					if len(verbs) == 1 {
						if isPrimary {
							right = append(right, kit.PrimaryBtn(svcKey, firstLbl, firstTone, runVerb(firstVerb)))
						} else {
							right = append(right, kit.SecondaryBtn(svcKey, firstLbl, firstTone, runVerb(firstVerb)))
						}
					} else {
						var splitOpts []kit.SplitOption
						for i, v := range verbs[1:] {
							vlbl, _, _ := serviceVerbButton(v)
							isDanger := v == "down"
							splitOpts = append(splitOpts, kit.SplitOption{
								ID:            v,
								Label:         vlbl,
								Run:           runVerb(v),
								DividerBefore: isDanger && i > 0,
								Danger:        isDanger,
							})
						}
						right = append(right, kit.SplitButton(kit.SplitButtonProps{
							ID:        svcKey,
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
				for uIdx, u := range svc.GetUnits() {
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
										Name:      svc.GetName(),
										Unit:      uName,
										Profile:   uProf,
										Pid:       targetPID,
										Verb:      verb,
										RequestId: rand.Text(),
									})
									if err != nil {
										if p.OnNotice != nil {
											p.OnNotice(rt.DescribeError(err).Message)
										}
										return
									}
									if p.OnNotice != nil {
										if resp.GetRefusal() != "" {
											msg := resp.GetRefusal()
											if resp.GetHint() != "" {
												msg += " — " + resp.GetHint()
											}
											p.OnNotice(msg)
										} else if resp.GetDone() != "" {
											p.OnNotice(resp.GetDone())
										}
									}
								}()
							}
						}
						uVerbs := unit.GetVerbs()
						uLbl, uTone, _ := serviceVerbButton(uVerbs[0])
						uBtnID := fmt.Sprintf("unit-%s-%s-%s-%d-%d", uVerbs[0], svc.GetName(), uName, sIdx, uIdx)
						if len(uVerbs) == 1 {
							uRight = append(uRight, kit.SecondaryBtn(uBtnID, uLbl, uTone, runUnitVerb(uVerbs[0])))
						} else {
							var uOpts []kit.SplitOption
							for i, uv := range uVerbs[1:] {
								ul, _, _ := serviceVerbButton(uv)
								isDanger := uv == "down"
								uOpts = append(uOpts, kit.SplitOption{
									ID:            uv,
									Label:         ul,
									Run:           runUnitVerb(uv),
									DividerBefore: isDanger && i > 0,
									Danger:        isDanger,
								})
							}
							uRight = append(uRight, kit.SplitButton(kit.SplitButtonProps{
								ID:        uBtnID,
								Label:     uLbl,
								Primary:   false,
								Tone:      uTone,
								OnDefault: runUnitVerb(uVerbs[0]),
								Options:   uOpts,
							}))
						}
					}
					uTitle := "↳ " + cmp.Or(unit.GetTitle(), unit.GetName())
					var uMetaBits []string
					if unit.GetProfile() != "" {
						uMetaBits = append(uMetaBits, unit.GetProfile())
					}
					if st := strings.TrimSpace(unit.GetState()); st != "" {
						uMetaBits = append(uMetaBits, strings.ToLower(st))
					}
					if unit.GetPid() > 0 {
						uMetaBits = append(uMetaBits, fmt.Sprintf("pid %d", unit.GetPid()))
					}
					uDesc := unit.GetSaid()
					if unit.GetUnwell() != "" {
						uDesc = unit.GetUnwell()
					}
					cardRows = append(cardRows, kit.DotListRow(t, uDot, uTitle, strings.Join(uMetaBits, " · "), uDesc, uRight...))
				}
			}
			if len(cardRows) == 0 {
				rows = append(rows, kit.EmptyState(t, "No services match \""+svcFilter+"\"", "Clear the filter to see all background services.", nil))
			} else if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = wrapBody("con-tab-services", rows...)

	case "status":
		var statusActs []element.Node
		if p.Embedded && p.OnNavigate != nil {
			statusActs = append(statusActs, kit.SecondaryBtn("status-back-health", "← Health", style.ToneAuto, func() {
				p.OnNavigate(nav.SettingsRoute(nav.SettingsSystem, "diagnostics", "doctor", ""))
			}))
		}
		if data.Status != nil && len(data.Status.GetSections()) > 0 {
			statusActs = append(statusActs, kit.SecondaryBtn("status-copy", "Copy report", style.ToneAuto, func() {
				var sb strings.Builder
				for _, sec := range data.Status.GetSections() {
					sb.WriteString("## " + sec.GetTitle() + "\n")
					conFormatStatusRows(&sb, sec.GetRows(), 0)
					sb.WriteString("\n")
				}
				conCopyNotice(curApp, sb.String(), "Copied system status report", p.OnNotice)
			}))
		}
		statusActs = append(statusActs, kit.SecondaryBtn("status-text", "Plain text", style.ToneAuto, func() { setStatusText(true) }))
		statusActs = append(statusActs, kit.SecondaryBtn("status-refresh", "Refresh", style.ToneAuto, refreshAll))
		rows := []element.Node{
			kit.SectionHead(t, "System status", "Runtime environment and service health", statusActs...),
			component.Row(component.Props{
				Width:          style.Full,
				Gap:            1,
				AlignItems:     style.Center,
				JustifyContent: style.SpaceBetween,
				FlexWrap:       style.On,
				FlexShrink:     style.Off,
			},
				kit.SegmentedBar("status-depth", []kit.SegmentOption{
					{ID: "status-depth-compact", Label: "Compact", Value: "compact"},
					{ID: "status-depth-full", Label: "Full", Value: "full"},
					{ID: "status-depth-deep", Label: "Deep", Value: "deep"},
				}, statusDepth, setStatusDepth),
				component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "status-section", Width: style.Cells(24), Elevation: -1},
								Value: state.Bind(statusSection, setStatusSection),
							},
							Placeholder: "Filter section...",
						},
						Prefix: "⌕ ",
					}),
					component.Text("Hide keys", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
					component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "status-hidden", Tooltip: "Mask secrets completely instead of showing truncated ends"},
							Value: state.Bind(statusHidden, setStatusHidden),
						},
					}),
				),
			),
		}
		if data.HealthErr != "" && data.Health == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text("Server health error: "+data.HealthErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if data.StatusErr != "" && data.Status == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.StatusErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if data.Health != nil {
			var healthNodes []element.Node
			for _, r := range healthRows(data.Health) {
				healthNodes = append(healthNodes, renderStatusKVRow(t, r, 0))
			}
			rows = append(rows, kit.GroupCard(t, "Server health", "", nil, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, healthNodes...)))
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
				if card := kit.GroupCard(t, title, "", nil,
					component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, statusRows...),
				); card != nil {
					rows = append(rows, card)
				}
			}
		}
		rightPane = wrapBody("con-tab-status", rows...)

	case "insights":
		rows := []element.Node{
			kit.SectionHead(t, "Usage", "Session activity, token totals, and model spend",
				kit.SegmentedBar("ins-days", []kit.SegmentOption{
					{ID: "ins-7d", Label: "7d", Value: "7"},
					{ID: "ins-14d", Label: "14d", Value: "14"},
					{ID: "ins-30d", Label: "30d", Value: "30"},
				}, insightDays, setInsightDays),
				kit.SecondaryBtn("ins-refresh", "Refresh", style.ToneAuto, refreshAll),
			),
		}
		if data.InsightsErr != "" && data.Insights == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.InsightsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading usage data..."))
		} else if data.Insights == nil || (data.Insights.GetSessions() == 0 && data.Insights.GetMessages() == 0 && len(data.Insights.GetModels()) == 0) {
			rows = append(rows, kit.EmptyState(t, "No usage recorded yet", "Send a message in Chat to track token usage and estimated model costs.", nil))
		} else {
			in := data.Insights
			rows = append(rows, kit.GroupCard(t, "Last "+kit.Plural(int(in.GetDays()), "day", "days"), fmt.Sprintf("$%.2f estimated", in.GetCost()), nil,
				kit.ListRow(t, "Activity", fmt.Sprintf("%s · %s", kit.Plural64(in.GetSessions(), "session", "sessions"), kit.Plural64(in.GetMessages(), "message", "messages")),
					fmt.Sprintf("Tokens: %s in · %s out · %s cached", formatTokens(in.GetInput()), formatTokens(in.GetOutput()), formatTokens(in.GetCached()))),
			))
			var modelRows []element.Node
			for _, m := range in.GetModels() {
				modelRows = append(modelRows, kit.ListRow(t, m.GetModel(), m.GetProvider(), "",
					component.Text(fmt.Sprintf("%s · $%.2f", kit.Plural64(m.GetCalls(), "call", "calls"), m.GetCost()), style.Style{FG: t.FGSecondary, FlexShrink: style.Off}),
				))
			}
			if card := kit.GroupCard(t, "By model", kit.Plural(len(modelRows), "model", "models"), nil, modelRows...); card != nil {
				rows = append(rows, card)
			}
			if data.AnalyticsErr != "" && data.Analytics == nil {
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text("Usage breakdown error: "+data.AnalyticsErr, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			} else if data.Analytics != nil {
				rows = append(rows, renderUsageCards(t, data.Analytics, p.Viewport.W < kit.WideFrom)...)
			}
		}
		rows = append(rows, sessionInfoPanel(sessionInfoPanelProps{Runtime: p.Runtime, Insights: data.Insights, OnNotice: p.OnNotice}))
		rightPane = wrapBody("con-tab-insights", rows...)

	case "storage", "storage_all":
		isUnifiedStorage := tab == "storage_all"
		var storActs []element.Node
		if !isUnifiedStorage {
			storActs = append(storActs, kit.SecondaryBtn("stor-refresh", "Refresh", style.ToneAuto, refreshAll))
		}
		if btn := openSettingsBtn("stor-settings", "Settings", "sessions"); btn != nil {
			storActs = append(storActs, btn)
		}
		storSub := "Session database and system prompt footprint"
		if isUnifiedStorage {
			storSub = "Sessions database, disk cleanup, backups, and import"
		}
		rows := []element.Node{
			kit.SectionHead(t, "Storage", storSub, storActs...),
		}
		if svcs == nil {
			rows = append(rows, kit.EmptyState(t, "Server not connected", "Start or connect to an Icebath server to inspect storage, disk cleanup, and backups.", nil))
			rightPane = wrapBody("con-tab-"+tab, rows...)
			break
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Inspecting storage and prompt size..."))
		} else {
			if data.StatsErr != "" && data.Stats == nil {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text("Session database error: "+data.StatsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			}
			if st := data.Stats; st != nil {
				if st.GetSearchTeardownPending() {
					rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
						component.Text("Old search index tables are awaiting cleanup. Run \"Rebuild search index\" under Maintenance to reclaim space.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
					))
				}
				var stRows []element.Node
				stRows = append(stRows,
					kit.ListRow(t, "Session store", kit.FormatBytes(st.GetBytes()), st.GetPath(),
						component.Text(fmt.Sprintf("%s · %s", kit.Plural64(st.GetSessions(), "session", "sessions"), kit.Plural64(st.GetMessages(), "message", "messages")), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
					),
				)
				if h := st.GetHealth(); h != nil {
					hDot := t.Success
					if h.GetStatus() != "ok" || h.GetState() == "corrupt" {
						hDot = t.Danger
					}
					hMeta := h.GetStatus()
					if h.GetState() != "" && h.GetState() != h.GetStatus() {
						hMeta += " · " + h.GetState()
					}
					stRows = append(stRows, kit.DotListRow(t, hDot, "Database health", hMeta, h.GetDetail()))
				}
				if idx := st.GetIndexing(); idx != nil && idx.GetTotal() > 0 {
					stRows = append(stRows, kit.DotListRow(t, t.Primary, "Search index rebuild", fmt.Sprintf("%d%%", idx.GetPercent()),
						fmt.Sprintf("Indexed %d of %d messages", idx.GetIndexed(), idx.GetTotal())))
				}
				var sqliteBits []string
				if st.GetJournalMode() != "" {
					sqliteBits = append(sqliteBits, "journal "+strings.ToUpper(st.GetJournalMode()))
				}
				if st.WalSizeBytes != nil && st.GetWalSizeBytes() > 0 {
					sqliteBits = append(sqliteBits, "WAL "+kit.FormatBytes(st.GetWalSizeBytes()))
				}
				if st.FreelistCount != nil && st.PageSize != nil && st.GetFreelistCount() > 0 {
					sqliteBits = append(sqliteBits, kit.FormatBytes(st.GetFreelistCount()*st.GetPageSize())+" free pages")
				}
				if st.LogicalSizeBytes != nil && st.GetLogicalSizeBytes() > 0 {
					sqliteBits = append(sqliteBits, "logical "+kit.FormatBytes(st.GetLogicalSizeBytes()))
				}
				if len(sqliteBits) > 0 {
					stRows = append(stRows, kit.ListRow(t, "SQLite internals", strings.Join(sqliteBits, " · "), ""))
				}
				if expDir := strings.TrimSpace(st.GetExports()); expDir != "" {
					stRows = append(stRows, kit.ListRow(t, "Exports folder", "", expDir))
				}
				if len(st.GetSources()) > 0 {
					var srcBits []string
					for _, sc := range st.GetSources() {
						srcBits = append(srcBits, fmt.Sprintf("%s: %d", sc.GetSource(), sc.GetSessions()))
					}
					stRows = append(stRows, kit.ListRow(t, "By source", "", strings.Join(srcBits, " · ")))
				}
				if card := kit.GroupCard(t, "Session database", st.GetProfile(), nil, stRows...); card != nil {
					rows = append(rows, card)
				}
			}
			// Cross-category storage overview when disk cleanup or trajectory data is loaded.
			var diskRows []element.Node
			if data.Stats != nil {
				diskRows = append(diskRows, kit.ListRow(t, "Sessions database", kit.FormatBytes(data.Stats.GetBytes()), ""))
			}
			if data.Cleanup != nil && data.Cleanup.GetSize() > 0 {
				diskRows = append(diskRows, kit.ListRow(t, "Disk cleanup tracked", kit.FormatBytes(data.Cleanup.GetSize()),
					fmt.Sprintf("%s due now", kit.FormatBytes(data.Cleanup.GetAutoSize()))))
			}
			if data.Trajectories != nil && len(data.Trajectories.GetFiles()) > 0 {
				var trajBytes int64
				for _, tf := range data.Trajectories.GetFiles() {
					trajBytes += tf.GetSize()
				}
				diskRows = append(diskRows, kit.ListRow(t, "Trajectory files", kit.FormatBytes(trajBytes),
					kit.Plural(len(data.Trajectories.GetFiles()), "file", "files")))
			}
			if len(diskRows) > 1 {
				rows = append(rows, kit.GroupCard(t, "Disk usage breakdown", "", nil, diskRows...))
			}
			rows = append(rows,
				maintenancePanel(maintenancePanelProps{Runtime: p.Runtime, Journal: data.Stats.GetJournalMode(), OnChanged: refreshAll, OnNotice: p.OnNotice}),
				prunePanel(prunePanelProps{Runtime: p.Runtime, OnChanged: refreshAll, OnNotice: p.OnNotice}),
			)
			if data.PromptSizeErr != "" && data.PromptSize == nil {
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text("Prompt footprint error: "+data.PromptSizeErr, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			} else if ps := data.PromptSize; ps != nil {
				var pRows []element.Node
				pRows = append(pRows, kit.ListRow(t, "System prompt", kit.FormatBytes(ps.GetBytes()),
					fmt.Sprintf("%s · %s (%s)", kit.Plural64(ps.GetChars(), "char", "chars"), kit.Plural(int(ps.GetTools()), "tool", "tools"), kit.FormatBytes(ps.GetToolBytes())),
					component.Text(ps.GetModel(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
				))
				for _, sec := range ps.GetSections() {
					tier := ""
					if !strings.EqualFold(sec.GetTier(), sec.GetName()) {
						tier = conHumanizeKey(sec.GetTier())
					}
					pRows = append(pRows, kit.ListRow(t, conHumanizeKey(sec.GetName()), tier, "",
						component.Text(kit.FormatBytes(sec.GetBytes()), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
					))
				}
				if card := kit.GroupCard(t, "Prompt footprint", ps.GetPlatform(), nil, pRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if data.Stats == nil && data.PromptSize == nil && data.StatsErr == "" {
				rows = append(rows, kit.EmptyState(t, "Storage statistics unavailable", "", nil))
			}
			rows = append(rows, storedPromptsPanel(storedPromptsPanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}))

			if isUnifiedStorage {
				// Inline Disk cleanup section (live via FollowDiskCleanup).
				if cl := data.Cleanup; cl != nil {
					if !cl.GetEnabled() {
						var turnOn element.Node
						if svcs != nil && svcs.Config != nil {
							turnOn = kit.PrimaryBtn("cleanup-enable-btn", "Turn on", style.Primary, func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
									defer cancel()
									if _, err := svcs.Config.Set(bg, &configv1.SetRequest{Key: "disk_cleanup.enabled", Value: "true", Consented: true}); err != nil {
										if p.OnNotice != nil {
											p.OnNotice(rt.DescribeError(err).Message)
										}
										return
									}
									if p.OnNotice != nil {
										p.OnNotice("Enabled automatic disk cleanup")
									}
								}()
							})
						}
						rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
							kit.ListRow(t, "Automatic disk cleanup is off", "", "Turn on disk cleanup to track and remove temporary tool files automatically.", turnOn),
						))
					}
					cleanDisabled := cl.GetAutoCount() == 0 || cl.GetRunning() || svcs == nil || svcs.DiskCleanup == nil
					cleanLbl := "Clean now"
					if cl.GetRunning() {
						cleanLbl = "Cleaning..."
					}
					dueDesc := "No tracked files are due for automatic deletion right now."
					if cl.GetAutoCount() > 0 {
						dueDesc = fmt.Sprintf("%s ready to delete now.", kit.Plural(int(cl.GetAutoCount()), "path", "paths"))
					}
					var schedBits []string
					if cl.GetDueNow() {
						schedBits = append(schedBits, "scheduled run due now")
					} else if cl.GetNext() != nil {
						schedBits = append(schedBits, "next run "+cl.GetNext().AsTime().Local().Format("Jan 2, 15:04"))
					}
					if cl.GetDeleted() > 0 || cl.GetFreed() > 0 {
						schedBits = append(schedBits, fmt.Sprintf("lifetime: %s freed (%s)", kit.FormatBytes(cl.GetFreed()), kit.Plural(int(cl.GetDeleted()), "path", "paths")))
					}
					summaryRows := []element.Node{
						kit.ListRow(t, "Tracked files", kit.FormatBytes(cl.GetSize()), cmp.Or(strings.Join(schedBits, " · "), "Temporary files tracked by disk cleanup.")),
						kit.ListRow(t, "Due for cleanup", kit.FormatBytes(cl.GetAutoSize()), dueDesc,
							kit.MarkTall(component.Button(component.ButtonProps{
								Props: component.Props{
									ID:         "cleanup-run",
									Label:      cleanLbl,
									Material:   style.Solid,
									Tone:       style.Primary,
									Disabled:   cleanDisabled,
									FlexShrink: style.Off,
									OnClick: func(*event.MouseEvent) {
										if cleanDisabled {
											return
										}
										setConfirmCleanupRun(true)
									},
								},
							})),
						),
					}
					if cl.GetAskCount() > 0 {
						summaryRows = append(summaryRows, kit.ListRow(t, "Needs review", kit.FormatBytes(cl.GetAskSize()),
							fmt.Sprintf("%s waiting for manual review below.", kit.Plural(int(cl.GetAskCount()), "path", "paths"))))
					}
					rows = append(rows,
						kit.GroupCard(t, "Disk cleanup", "", openSettingsBtn("cleanup-settings", "Settings", "disk_cleanup"), summaryRows...),
						trackedPathsPanel(trackedPathsPanelProps{Runtime: p.Runtime, Status: cl, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice}),
					)
				}
				// Inline Backups & snapshots + Import from other agents on the same Storage page.
				rows = append(rows,
					engines.BackupsPanel(engines.BackupsPanelProps{Runtime: p.Runtime, Compact: true, OnNotice: p.OnNotice}),
					engines.MigratePanel(engines.MigratePanelProps{Runtime: p.Runtime, Compact: true, OnNotice: p.OnNotice}),
				)
			}
		}
		rightPane = wrapBody("con-tab-"+tab, rows...)

	case "rollback":
		cpActs := []element.Node{kit.SecondaryBtn("cp-sec-refresh", "Refresh", style.ToneAuto, refreshAll)}
		if btn := openSettingsBtn("cp-settings", "Settings", "tools.checkpoints"); btn != nil {
			cpActs = append(cpActs, btn)
		}
		cpSub := "Workspace snapshots captured before edits"
		if data.Checkpoints != nil && data.Checkpoints.GetDirectory() != "" {
			cpSub = data.Checkpoints.GetDirectory()
		}
		rows := []element.Node{
			kit.SectionHead(t, "Checkpoints", cpSub, cpActs...),
		}
		if lr := data.LastRestore; lr != nil {
			var lrLines []element.Node
			head := fmt.Sprintf("Restored %s", lr.GetRestoredTo())
			if lr.GetFile() != "" {
				head += " (" + lr.GetFile() + ")"
			}
			var sumBits []string
			if len(lr.GetRestored()) > 0 {
				sumBits = append(sumBits, kit.Plural(len(lr.GetRestored()), "file restored", "files restored"))
			}
			if len(lr.GetDeleted()) > 0 {
				sumBits = append(sumBits, kit.Plural(len(lr.GetDeleted()), "file deleted", "files deleted"))
			}
			if len(lr.GetKeptEdits()) > 0 {
				sumBits = append(sumBits, fmt.Sprintf("kept your edits in: %s", strings.Join(lr.GetKeptEdits(), ", ")))
			}
			if len(lr.GetKeptOversize()) > 0 {
				sumBits = append(sumBits, fmt.Sprintf("kept oversize: %s", strings.Join(lr.GetKeptOversize(), ", ")))
			}
			if len(lr.GetLinked()) > 0 {
				sumBits = append(sumBits, fmt.Sprintf("skipped symlinks/mounts: %s", strings.Join(lr.GetLinked(), ", ")))
			}
			if len(lr.GetFailedDeletes()) > 0 {
				sumBits = append(sumBits, fmt.Sprintf("could not delete: %s", strings.Join(lr.GetFailedDeletes(), ", ")))
			}
			var lrActs []element.Node
			if safety := strings.TrimSpace(lr.GetSafety()); safety != "" && svcs != nil && svcs.Checkpoints != nil {
				lrActs = append(lrActs, kit.SecondaryBtn("cp-undo-restore", "Undo restore", style.Warning, func() {
					if sessSnap.Busy {
						if p.OnNotice != nil {
							p.OnNotice("Wait for the current response to finish before undoing a restore.")
						}
						return
					}
					sid := sessSnap.SessionID
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
						defer cancel()
						resp, err := svcs.Checkpoints.Restore(bg, &checkpointsv1.RestoreRequest{
							SessionId:  sid,
							Checkpoint: safety,
							All:        true,
							RequestId:  rand.Text(),
						})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						updateData(func(d *consoleData) { d.LastRestore = resp })
						if p.OnNotice != nil {
							p.OnNotice("Undid restore using safety checkpoint " + safety)
						}
						refreshAll()
					}()
				}))
			}
			lrActs = append(lrActs, kit.PlainBtn("cp-last-dismiss", "Dismiss", t.FGSecondary, false, func() {
				updateData(func(d *consoleData) { d.LastRestore = nil })
			}))
			lrLines = append(lrLines, kit.ListRow(t, head, "", strings.Join(sumBits, " · "), lrActs...))
			tone := style.Success
			if len(lr.GetFailedDeletes()) > 0 || len(lr.GetKeptEdits()) > 0 || len(lr.GetKeptOversize()) > 0 || len(lr.GetLinked()) > 0 {
				tone = style.Warning
			}
			rows = append(rows, kit.TintPanel(t, tone, 2, 0, lrLines...))
		}
		if data.CheckpointsErr != "" && data.Checkpoints == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.CheckpointsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading checkpoints..."))
		} else {
			if data.Checkpoints != nil && !data.Checkpoints.GetEnabled() {
				var turnOn element.Node
				if svcs != nil && svcs.Config != nil {
					turnOn = kit.PrimaryBtn("cp-enable-btn", "Turn on", style.Primary, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Config.Set(bg, &configv1.SetRequest{Key: "tools.checkpoints.enabled", Value: "true", Consented: true}); err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								p.OnNotice("Enabled file checkpoints")
							}
							refreshAll()
						}()
					})
				}
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					kit.ListRow(t, "Checkpoints are turned off", "", "Enable checkpoints to snapshot workspace files automatically before edits.", turnOn),
				))
			}
			if data.Checkpoints != nil && strings.TrimSpace(data.Checkpoints.GetRefusal()) != "" {
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text(data.Checkpoints.GetRefusal(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			}
			if data.Checkpoints == nil || len(data.Checkpoints.GetCheckpoints()) == 0 {
				rows = append(rows, kit.EmptyState(t, "No checkpoints", "Workspace snapshots captured before edits appear here.", nil))
			} else {
				var cardRows []element.Node
				for _, cp := range data.Checkpoints.GetCheckpoints() {
					chk := cp
					meta := fmt.Sprintf("%s (+%d -%d)", kit.Plural(int(chk.GetFiles()), "file", "files"), chk.GetInsertions(), chk.GetDeletions())
					if chk.GetWhen() != nil {
						meta += " · " + chk.GetWhen().AsTime().Local().Format("Jan 2, 15:04")
					}
					cardRows = append(cardRows, kit.ListRow(t, chk.GetShort(), meta, chk.GetReason(),
						kit.SecondaryBtn("cp-diff-"+chk.GetHash(), "Diff", style.ToneAuto, func() {
							setDiffCP(chk)
						}),
						kit.SecondaryBtn("cp-restore-"+chk.GetHash(), "Restore", style.Danger, func() {
							if sessSnap.Busy {
								if p.OnNotice != nil {
									p.OnNotice("Wait for the current response to finish before restoring a checkpoint.")
								}
								return
							}
							setConfirmCPFile("")
							setConfirmCPAll(false)
							setConfirmCP(chk)
						}),
					))
				}
				if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}
		rows = append(rows, checkpointStorePanel(checkpointStorePanelProps{Runtime: p.Runtime, Listed: data.Checkpoints, OnChanged: refreshAll, OnNotice: p.OnNotice}))
		rightPane = wrapBody("con-tab-rollback", rows...)

	case "cleanup":
		var cleanHeadActs []element.Node
		if btn := openSettingsBtn("cleanup-settings", "Settings", "disk_cleanup"); btn != nil {
			cleanHeadActs = append(cleanHeadActs, btn)
		}
		rows := []element.Node{
			kit.SectionHead(t, "Disk cleanup", "Reclaim cached artifacts and temporary files", cleanHeadActs...),
		}
		if data.Cleanup == nil && !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Scanning disk usage..."))
		} else if data.Cleanup == nil {
			rows = append(rows, kit.EmptyState(t, "Disk cleanup status unavailable", "", nil))
		} else {
			cl := data.Cleanup
			if !cl.GetEnabled() {
				var turnOn element.Node
				if svcs != nil && svcs.Config != nil {
					turnOn = kit.PrimaryBtn("cleanup-enable-btn", "Turn on", style.Primary, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Config.Set(bg, &configv1.SetRequest{Key: "disk_cleanup.enabled", Value: "true", Consented: true}); err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								p.OnNotice("Enabled automatic disk cleanup")
							}
						}()
					})
				}
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					kit.ListRow(t, "Automatic disk cleanup is off", "", "Turn on disk cleanup to track and remove temporary tool files automatically.", turnOn),
				))
			}
			cleanDisabled := cl.GetAutoCount() == 0 || cl.GetRunning() || svcs == nil || svcs.DiskCleanup == nil
			cleanLbl := "Clean now"
			if cl.GetRunning() {
				cleanLbl = "Cleaning..."
			}
			dueDesc := "No tracked files are due for automatic deletion right now."
			if cl.GetAutoCount() > 0 {
				dueDesc = fmt.Sprintf("%s ready to delete now.", kit.Plural(int(cl.GetAutoCount()), "path", "paths"))
			}
			var schedBits []string
			if cl.GetDueNow() {
				schedBits = append(schedBits, "scheduled run due now")
			} else if cl.GetNext() != nil {
				schedBits = append(schedBits, "next run "+cl.GetNext().AsTime().Local().Format("Jan 2, 15:04"))
			}
			if cl.GetDeleted() > 0 || cl.GetFreed() > 0 {
				schedBits = append(schedBits, fmt.Sprintf("lifetime: %s freed (%s)", kit.FormatBytes(cl.GetFreed()), kit.Plural(int(cl.GetDeleted()), "path", "paths")))
			}
			summaryRows := []element.Node{
				kit.ListRow(t, "Tracked files", kit.FormatBytes(cl.GetSize()), cmp.Or(strings.Join(schedBits, " · "), "Temporary files tracked by disk cleanup.")),
				kit.ListRow(t, "Due for cleanup", kit.FormatBytes(cl.GetAutoSize()), dueDesc,
					kit.MarkTall(component.Button(component.ButtonProps{
						Props: component.Props{
							ID:         "cleanup-run",
							Label:      cleanLbl,
							Material:   style.Solid,
							Tone:       style.Primary,
							Disabled:   cleanDisabled,
							FlexShrink: style.Off,
							OnClick: func(*event.MouseEvent) {
								if cleanDisabled {
									return
								}
								setConfirmCleanupRun(true)
							},
						},
					})),
				),
			}
			if cl.GetAskCount() > 0 {
				summaryRows = append(summaryRows, kit.ListRow(t, "Needs review", kit.FormatBytes(cl.GetAskSize()),
					fmt.Sprintf("%s waiting for manual review below.", kit.Plural(int(cl.GetAskCount()), "path", "paths"))))
			}
			if last := cl.GetLast(); last != nil {
				lastMeta := ""
				if last.GetAt() != nil {
					lastMeta = last.GetAt().AsTime().Local().Format("Jan 2, 15:04")
				}
				lastDesc := cmp.Or(strings.TrimSpace(last.GetSaid()), fmt.Sprintf("Deleted %s, freed %s", kit.Plural(int(last.GetDeleted()), "path", "paths"), kit.FormatBytes(last.GetFreed())))
				summaryRows = append(summaryRows, kit.ListRow(t, "Last cleanup run", lastMeta, lastDesc))
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil, summaryRows...))
			rows = append(rows, trackedPathsPanel(trackedPathsPanelProps{Runtime: p.Runtime, Status: cl, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice}))
		}
		rightPane = wrapBody("con-tab-cleanup", rows...)

	case "monitoring":
		monActs := []element.Node{
			kit.SegmentedBar("mon-view", []kit.SegmentOption{
				{Label: "Exporters", Value: "exports"},
				{Label: "Metrics", Value: "metrics"},
				{Label: "Events", Value: "events"},
			}, monView, setMonView),
		}
		if btn := openSettingsBtn("mon-settings", "Settings", "monitoring"); btn != nil {
			monActs = append(monActs, btn)
		}
		rows := []element.Node{
			kit.SectionHead(t, "Monitoring", "Telemetry and trace exporters", monActs...),
		}
		if monView == "metrics" {
			rows = append(rows, metricsPanel(metricsPanelProps{Runtime: p.Runtime}))
		} else if monView == "events" {
			rows = append(rows, monitoringEventsPanel(monitoringEventsPanelProps{Runtime: p.Runtime}))
		} else if data.Monitoring == nil && !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading telemetry exporters..."))
		} else if data.Monitoring == nil || len(data.Monitoring.GetExports()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No telemetry exporters configured", "Configure OpenTelemetry or Langfuse in Settings.", openSettingsBtn("mon-empty-settings", "Open settings", "monitoring")))
		} else {
			for _, ex := range data.Monitoring.GetExports() {
				exp := ex
				dot := t.FGSecondary
				switch exp.GetMark() {
				case statusv1.Mark_MARK_GOOD:
					dot = t.Success
				case statusv1.Mark_MARK_WARN:
					dot = t.Warning
				case statusv1.Mark_MARK_BAD:
					dot = t.Danger
				case statusv1.Mark_MARK_OFF:
					dot = t.FGDisabled
				default:
					if exp.GetOn() {
						dot = t.Success
					} else if len(exp.GetProblems()) > 0 {
						dot = t.Danger
					} else if len(exp.GetWarnings()) > 0 {
						dot = t.Warning
					}
				}
				var acts []element.Node
				if exp.GetScrape() == nil && exp.GetEnabled() && svcs != nil && svcs.Monitoring != nil {
					ename := exp.GetName()
					etitle := cmp.Or(exp.GetTitle(), ename)
					acts = append(acts,
						kit.SecondaryBtn("mon-test-"+ename, "Test", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
								defer cancel()
								resp, err := svcs.Monitoring.Test(bg, &monitoringv1.TestRequest{Export: ename, RequestId: rand.Text()})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice(conFormatTestSummary(etitle, resp.GetTried()))
								}
							}()
						}),
						kit.SecondaryBtn("mon-flush-"+ename, "Flush", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
								defer cancel()
								resp, err := svcs.Monitoring.Flush(bg, &monitoringv1.FlushRequest{Export: ename})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice(conFormatFlushSummary(etitle, resp.GetFlushed()))
								}
							}()
						}),
					)
				}
				if sc := exp.GetScrape(); sc != nil && svcs != nil && svcs.Monitoring != nil {
					lbl := "Create token"
					if sc.GetToken() {
						lbl = "Show token"
					}
					acts = append(acts, kit.SecondaryBtn("mon-token-"+exp.GetName(), lbl, style.ToneAuto, func() {
						setTokenAddr(sc.GetAt())
						setTokenHas(sc.GetToken())
						setTokenOpen(true)
					}))
				}
				if exp.GetSetting() != "" && p.Runtime.Client() != nil {
					acts = append(acts, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "mon-toggle-" + exp.GetName(), Tooltip: "Enable or disable " + cmp.Or(exp.GetTitle(), exp.GetName())},
							Value: state.Bind(exp.GetEnabled(), func(nextOn bool) {
								if strings.TrimSpace(exp.GetConfirm()) != "" {
									setMonToggleConfirm(exp)
									return
								}
								cli := p.Runtime.Client()
								if cli == nil {
									return
								}
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
									defer cancel()
									if _, err := cli.SaveSettings(bg, icebath.SettingsSave{
										Values: []icebath.SettingValue{{Key: exp.GetSetting(), Value: nextOn}},
									}); err != nil {
										desc := rt.DescribeError(err)
										if desc.NeedsConsent {
											setMonToggleConfirm(exp)
											return
										}
										if p.OnNotice != nil {
											p.OnNotice(desc.Message)
										}
									}
								}()
							}),
						},
					}))
				}
				desc := strings.TrimSpace(exp.GetLeaves())
				if !exp.GetOn() && strings.TrimSpace(exp.GetOff()) != "" {
					offText := conCleanMonitoringHint(exp.GetOff(), exp.GetSetting() != "")
					if desc != "" {
						desc = offText + "\n" + desc
					} else {
						desc = offText
					}
				}
				if len(exp.GetProblems()) > 0 {
					desc = strings.Join(exp.GetProblems(), " · ")
				} else if len(exp.GetWarnings()) > 0 {
					desc = strings.Join(exp.GetWarnings(), " · ")
				}
				expRows := []element.Node{
					kit.DotListRow(t, dot, cmp.Or(exp.GetTitle(), exp.GetName()), exp.GetHeadline(), desc, acts...),
				}
				if sc := exp.GetScrape(); sc != nil && sc.GetAt() != "" {
					expRows = append(expRows, kit.ListRow(t, "Scrape endpoint", sc.GetAccess(), sc.GetAt()))
				}
				// Queue/spool counters when non-zero
				var qBits []string
				if exp.GetOpen() > 0 {
					qBits = append(qBits, fmt.Sprintf("%d open", exp.GetOpen()))
				}
				if exp.GetQueued() > 0 || exp.GetQueue() > 0 {
					qBits = append(qBits, fmt.Sprintf("%d/%d queued", exp.GetQueued(), exp.GetQueue()))
				}
				if exp.GetRetrying() > 0 {
					qBits = append(qBits, fmt.Sprintf("%d retrying", exp.GetRetrying()))
				}
				if exp.GetSpooled() > 0 {
					qBits = append(qBits, fmt.Sprintf("%d spooled", exp.GetSpooled()))
				}
				if exp.GetDropped() > 0 {
					qBits = append(qBits, fmt.Sprintf("%d dropped", exp.GetDropped()))
				}
				if len(qBits) > 0 {
					expRows = append(expRows, kit.ListRow(t, "Spool queue", "", strings.Join(qBits, " · ")))
				}
				for _, fc := range exp.GetFacts() {
					expRows = append(expRows, kit.ListRow(t, fc.GetName(), fc.GetValue(), ""))
				}
				for _, sig := range exp.GetSignals() {
					sDot := t.FGDisabled
					if sig.GetFailure() != "" {
						sDot = t.Danger
					} else if exp.GetOn() && sig.GetSent() {
						sDot = t.Success
					}
					var sMeta []string
					if sig.GetProtocol() != "" {
						sMeta = append(sMeta, sig.GetProtocol())
					}
					sMeta = append(sMeta, fmt.Sprintf("%d accepted · %d refused · %d lost", sig.GetTaken(), sig.GetRefused(), sig.GetLost()))
					sDesc := sig.GetWhere()
					if sig.GetFailure() != "" {
						if sDesc != "" {
							sDesc += " · " + sig.GetFailure()
						} else {
							sDesc = sig.GetFailure()
						}
					}
					expRows = append(expRows, kit.DotListRow(t, sDot, "Signal: "+sig.GetName(), strings.Join(sMeta, " · "), sDesc))
				}
				rows = append(rows, kit.GroupCard(t, "", "", nil, expRows...))
			}
			// Resource attributes, anonymous IDs, and rejected attributes card
			var resRows []element.Node
			for _, idItem := range data.Monitoring.GetIds() {
				resRows = append(resRows, kit.ListRow(t, idItem.GetWhat(), idItem.GetId(), ""))
			}
			for _, attr := range data.Monitoring.GetResource() {
				resRows = append(resRows, kit.ListRow(t, attr.GetKey(), attr.GetValue(), ""))
			}
			for _, u := range data.Monitoring.GetUnsent() {
				resRows = append(resRows, kit.StatusRow(t.Warning, t.FGSecondary, "Not exported: "+u))
			}
			if len(resRows) > 0 {
				rows = append(rows, kit.GroupCard(t, "Resources", data.Monitoring.GetKind(), nil, resRows...))
			}
		}
		rightPane = wrapBody("con-tab-monitoring", rows...)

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
				kit.SecondaryBtn("traj-compress", "Compress file...", style.ToneAuto, func() {
					setTrajCompressInput("")
					setTrajCompressOpen(true)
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
			OnOpen: func(j *runnerv1.Job) {
				if j != nil && j.GetId() != "" {
					setTrajJobOpen(j.GetId())
				}
			},
			OnNotice: p.OnNotice,
		}); jp != nil {
			rows = append(rows, jp)
		}
		if data.TrajectoriesErr != "" && data.Trajectories == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.TrajectoriesErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading trajectory files..."))
		} else if data.Trajectories == nil || len(data.Trajectories.GetFiles()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No trajectory files yet", "Exported evaluation trajectories appear here.", nil))
		} else {
			folder := strings.TrimSpace(data.Trajectories.GetFolder())
			var cardRows []element.Node
			for _, f := range data.Trajectories.GetFiles() {
				file := f
				metaParts := []string{
					kit.Plural64(f.GetLines(), "line", "lines"),
					kit.FormatBytes(f.GetSize()),
				}
				if kl := conTrajectoryKindLabel(f.GetKind()); kl != "" {
					metaParts = append(metaParts, kl)
				}
				if f.GetModified() != nil {
					metaParts = append(metaParts, f.GetModified().AsTime().Local().Format("Jan 2 15:04"))
				}
				relPath := f.GetName()
				if relPath == "" {
					if folder != "" {
						if rel, err := filepath.Rel(folder, f.GetPath()); err == nil && !strings.HasPrefix(rel, "..") {
							relPath = rel
						}
					}
					if relPath == "" {
						relPath = filepath.Base(f.GetPath())
					}
				}
				cardRows = append(cardRows, kit.ListRow(t, f.GetTitle(), strings.Join(metaParts, " · "), relPath,
					kit.SecondaryBtn("traj-compress-"+f.GetName(), "Compress", style.ToneAuto, func() {
						setTrajCompressInput(file.GetPath())
						setTrajCompressOpen(true)
					}),
					kit.SecondaryBtn("traj-upload-"+f.GetName(), "Upload", style.ToneAuto, func() { setUploadFile(file) }),
				))
			}
			if card := kit.GroupCard(t, "Trajectory files", folder, nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = wrapBody("con-tab-trajectory", rows...)

	case "debug":
		collectBtnLbl := "Collect bundle"
		if data.DebugBusy {
			collectBtnLbl = "Collecting..."
		}
		bundleDesc := "Public summary: versions, error counts, and setting names (no logs or values)."
		if debugFull {
			bundleDesc = "Full report: masked settings, checks, and recent log lines."
		}
		var dbgHeadActs []element.Node
		if p.Embedded && p.OnNavigate != nil {
			dbgHeadActs = append(dbgHeadActs, kit.SecondaryBtn("debug-back-health", "← Health", style.ToneAuto, func() {
				p.OnNavigate(nav.SettingsRoute(nav.SettingsSystem, "diagnostics", "doctor", ""))
			}))
		}
		if btn := openSettingsBtn("debug-settings", "Settings", "debug"); btn != nil {
			dbgHeadActs = append(dbgHeadActs, btn)
		}
		modeVal := "summary"
		if debugFull {
			modeVal = "full"
		}
		collectCardRows := []element.Node{
			kit.ListRow(t, "Support bundle", "", bundleDesc,
				kit.PrimaryBtn("debug-collect", collectBtnLbl, style.Primary, func() {
					if svcs == nil || svcs.Debug == nil || data.DebugBusy {
						return
					}
					req := &debugv1.CollectRequest{
						Full:      debugFull,
						RequestId: rand.Text(),
					}
					if debugFull {
						req.Alone = debugAlone
						if raw := strings.TrimSpace(debugLines); raw != "" {
							n, err := strconv.Atoi(raw)
							if err != nil || n < 0 || n > 5000 {
								if p.OnNotice != nil {
									p.OnNotice("Enter log lines between 0 and 5000.")
								}
								return
							}
							req.Lines = int32(n)
						}
					}
					updateData(func(d *consoleData) { d.DebugBusy = true; d.ShareLinks = nil })
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 25*time.Second)
						defer cancel()
						resp, err := svcs.Debug.Collect(bg, req)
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
			kit.SettingRow(t, "Report scope", "", "",
				kit.SegmentedBar("debug-mode", []kit.SegmentOption{
					{ID: "debug-mode-summary", Label: "Summary", Value: "summary"},
					{ID: "debug-mode-full", Label: "Full", Value: "full"},
				}, modeVal, func(v string) { setDebugFull(v == "full") }), false),
		}
		if debugFull {
			collectCardRows = append(collectCardRows,
				kit.SettingRow(t, "Log lines per file", "", "0 uses the configured debug.lines setting (max 5000).",
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "debug-lines", Width: style.Cells(10), Elevation: -1},
								Value: state.Bind(debugLines, setDebugLines),
							},
							Placeholder: "default",
						},
					}), false),
				kit.SettingRow(t, "Main report only", "", "Omit separate full log attachments.",
					component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "debug-alone"},
							Value: state.Bind(debugAlone, setDebugAlone),
						},
					}), false),
			)
		}
		rows := []element.Node{
			kit.SectionHead(t, "Debug bundle", "Collect redacted diagnostics for support", dbgHeadActs...),
			kit.GroupCard(t, "", "", nil, collectCardRows...),
		}
		if data.DebugBusy {
			rows = append(rows, kit.LoadingRow(t, "Collecting redacted diagnostics..."))
		}
		if b := data.DebugBundle; b != nil {
			var bundleActs []element.Node
			if len(b.GetParts()) > 0 {
				bundleActs = append(bundleActs, kit.SecondaryBtn("debug-copy", "Copy report", style.ToneAuto, func() {
					var sb strings.Builder
					for _, part := range b.GetParts() {
						sb.WriteString("=== " + part.GetTitle() + " ===\n" + part.GetText() + "\n\n")
					}
					conCopyNotice(curApp, sb.String(), "Copied debug bundle to clipboard", p.OnNotice)
				}))
			}
			if b.GetToken() != "" && svcs != nil && svcs.Debug != nil {
				bundleActs = append(bundleActs, kit.SecondaryBtn("debug-share", "Share link", style.Primary, func() {
					setConfirmShare(true)
				}))
			}
			bundleCardRows := []element.Node{
				component.Text(b.GetNotice(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			}
			for i, ptItem := range b.GetParts() {
				pt := ptItem
				bundleCardRows = append(bundleCardRows, kit.ListRow(t, pt.GetTitle(), kit.FormatBytes(int64(len(pt.GetText()))), "",
					kit.SecondaryBtn(fmt.Sprintf("debug-part-view-%d", i), "Preview", style.ToneAuto, func() { setDebugPartOpen(pt) }),
				))
			}
			kindLbl := "Summary"
			if b.GetFull() {
				kindLbl = "Full"
			}
			rows = append(rows, kit.GroupCard(t, "Collected bundle ("+kindLbl+")", kit.Plural(len(b.GetParts()), "part", "parts"),
				component.Row(component.Props{Gap: 1, AlignItems: style.Center}, bundleActs...),
				bundleCardRows...,
			))
		}
		rows = append(rows,
			sharedLinksPanel(sharedLinksPanelProps{
				Runtime: p.Runtime,
				Links:   data.ShareLinks,
				OnDeleted: func(address string) {
					updateData(func(d *consoleData) {
						var left []*debugv1.Link
						for _, lk := range d.ShareLinks {
							if lk.GetAddress() != address {
								left = append(left, lk)
							}
						}
						d.ShareLinks = left
					})
				},
				OnNotice: p.OnNotice,
			}),
			profilingPanel(profilingPanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}),
			eventBuffersCard(eventBuffersCardProps{Runtime: p.Runtime}),
		)
		rightPane = wrapBody("con-tab-debug", rows...)

	default:
		// Live structured logs stream with server-side + client-side filtering, rotated logs, export, and record inspection.
		narrowLogs := p.Viewport.W < kit.WideFrom
		q := strings.ToLower(strings.TrimSpace(logSearch))
		var logRows []element.Node
		for idx, recItem := range data.Records {
			rec := recItem
			if logSince.Kind == component.TimeBetween && !logSince.End.IsZero() && rec.GetTime() != nil && rec.GetTime().AsTime().After(logSince.End) {
				continue
			}
			lvl := strings.ToUpper(strings.TrimSpace(rec.GetLevel()))
			if lvl == "" {
				lvl = "INFO"
			}
			if !conLogMatchesLevel(logLevel, lvl) {
				continue
			}
			msg := rec.GetMessage()
			if msg == "" {
				msg = rec.GetLine()
			}
			comp := rec.GetComponent()
			if comp != "" && strings.HasPrefix(strings.ToLower(msg), strings.ToLower(comp)+": ") {
				msg = msg[len(comp)+2:]
			}
			if q != "" && !conLogMatchesQuery(rec, lvl, comp, msg, q) {
				continue
			}
			ts := ""
			if rec.GetTime() != nil {
				if narrowLogs {
					ts = rec.GetTime().AsTime().Local().Format("15:04")
				} else {
					ts = rec.GetTime().AsTime().Local().Format("15:04:05")
				}
			}
			lvlColor := t.Primary
			switch lvl {
			case "WARN", "WARNING":
				lvlColor = t.Warning
			case "ERROR", "FATAL", "PANIC":
				lvlColor = t.Danger
			case "DEBUG", "TRACE":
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
			var prefix element.Node
			if narrowLogs {
				shortLvl := lvl
				switch lvl {
				case "WARNING":
					shortLvl = "WARN"
				case "ERROR":
					shortLvl = "ERR"
				case "DEBUG":
					shortLvl = "DBG"
				case "TRACE":
					shortLvl = "TRC"
				}
				shortComp := conTruncateRunes(comp, 12)
				compTip := ""
				if shortComp != comp {
					compTip = comp
				}
				prefix = component.RichText(component.Props{Tooltip: compTip, Width: style.Cells(24), TextWrap: style.WrapNone, FlexShrink: style.Off},
					text.Span{Text: fmt.Sprintf("%-5s ", ts), Ink: style.Ink{FG: t.FGSecondary}},
					text.Span{Text: fmt.Sprintf("%-4s ", shortLvl), Ink: style.Ink{FG: lvlColor, Attrs: style.Bold}},
					text.Span{Text: fmt.Sprintf("%-12s ", shortComp), Ink: style.Ink{FG: t.FGSecondary}},
				)
			} else {
				shortComp := conTruncateRunes(comp, 20)
				compTip := ""
				if shortComp != comp {
					compTip = comp
				}
				prefix = component.RichText(component.Props{Tooltip: compTip, Width: style.Cells(36), TextWrap: style.WrapNone, FlexShrink: style.Off},
					text.Span{Text: fmt.Sprintf("%-8s ", ts), Ink: style.Ink{FG: t.FGSecondary}},
					text.Span{Text: fmt.Sprintf("%-5s ", lvl), Ink: style.Ink{FG: lvlColor, Attrs: style.Bold}},
					text.Span{Text: fmt.Sprintf("%-20s ", shortComp), Ink: style.Ink{FG: t.FGSecondary}},
				)
			}
			logRows = append(logRows, component.Row(component.Props{
				ID:         fmt.Sprintf("log-row-%d", idx),
				Width:      style.Full,
				AlignItems: style.Start,
				OnClick:    func(*event.MouseEvent) { setLogRecordOpen(rec) },
			},
				prefix,
				component.RichText(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}, msgSpans...),
			))
		}
		if len(logRows) == 0 {
			if data.LogsErr != "" {
				logRows = append(logRows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text(data.LogsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			} else if !data.LogsLoaded {
				logRows = append(logRows, kit.LoadingRow(t, "Waiting for log records..."))
			} else if len(data.Records) > 0 || logComp != "" || logSess != "" || logSinceArg != "" || logSearchDeb != "" {
				logRows = append(logRows, kit.EmptyState(t, "No matching log records", "Adjust the level, component, time, or search filters.", nil))
			} else {
				logRows = append(logRows, kit.EmptyState(t, "No log records yet", "Server and plugin log output streams live here.", nil))
			}
		}

		var headRight []element.Node
		if len(data.LogFiles) > 1 {
			var fileOpts []component.Choice[string]
			for _, f := range data.LogFiles {
				lbl := cmp.Or(f.GetTitle(), f.GetName())
				fileOpts = append(fileOpts, component.Choice[string]{Item: component.Item{Label: lbl}, Value: f.GetName()})
			}
			activeFile := logFileSel
			if activeFile == "" {
				activeFile = data.LogFiles[0].GetName()
			}
			headRight = append(headRight, component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "logs-file-select", Tooltip: "Log source", Width: style.Cells(conActiveSelectWidth(fileOpts, activeFile, 10, 24))},
					Value: state.Bind(activeFile, func(v string) {
						setLogFileSel(v)
						setLogComp("")
						setLogSess("")
					}),
				},
				Choices: component.Choices[string]{Options: fileOpts},
			}))
		}
		if len(data.LogComponents) > 0 || logComp != "" {
			compOpts := []component.Choice[string]{{Item: component.Item{Label: "All"}, Value: ""}}
			for _, cp := range data.LogComponents {
				compOpts = append(compOpts, component.Choice[string]{Item: component.Item{Label: cp}, Value: cp})
			}
			headRight = append(headRight, component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "logs-comp-select", Tooltip: "Filter by component", Width: style.Cells(conActiveSelectWidth(compOpts, logComp, 9, 24))},
					Value: state.Bind(logComp, setLogComp),
				},
				Choices: component.Choices[string]{Options: compOpts},
			}))
		}
		if svcs != nil && svcs.Logs != nil {
			headRight = append(headRight, kit.SecondaryBtn("logs-export", "Export", style.ToneAuto, func() {
				srvLevel := ""
				if logLevel != "all" {
					srvLevel = logLevel
				}
				req := &logsv1.ReadRequest{
					File: logFileSel,
					Filter: &logsv1.Filter{
						Level:     srvLevel,
						Component: logComp,
						Session:   logSess,
						Since:     logSinceArg,
						Search:    strings.TrimSpace(logSearch),
					},
					Count: 5000,
					Older: true,
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Logs.Read(bg, req)
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					var sb strings.Builder
					for _, r := range resp.GetRecords() {
						line := strings.TrimSpace(r.GetText())
						if line == "" {
							line = strings.TrimSpace(r.GetLine())
						}
						if line == "" {
							line = strings.TrimSpace(r.GetMessage())
						}
						if line != "" {
							sb.WriteString(line + "\n")
						}
					}
					conCopyNotice(curApp, sb.String(), fmt.Sprintf("Copied %s to clipboard", kit.Plural(len(resp.GetRecords()), "log record", "log records")), p.OnNotice)
				}()
			}))
		}
		pauseLbl := "Pause"
		if logPaused {
			pauseLbl = "Resume"
		}
		headRight = append(headRight, kit.SecondaryBtn("logs-pause-toggle", pauseLbl, style.ToneAuto, func() {
			setLogPaused(!logPaused)
		}))

		rightFilters := []element.Node{
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
				component.Text("Rotated", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "logs-older", Tooltip: "Include rotated older files"},
						Value: state.Bind(logOlder, setLogOlder),
					},
				}),
			),
			component.TimePicker(component.TimePickerProps{
				Field: component.Field[component.TimeSpan]{
					Props: component.Props{ID: "logs-since", Tooltip: "Filter by time range", FlexShrink: style.Off},
					Value: state.Bind(logSince, setLogSince),
				},
				Mode:        component.TimeModeDuration | component.TimeModeDateTime | component.TimeModeRange,
				Placeholder: "Any time",
				Side:        style.Bottom | style.Right,
			}),
		}
		if len(data.LogSessions) > 0 || logSess != "" {
			sessOpts := []component.Choice[string]{{Item: component.Item{Label: "Sessions"}, Value: ""}}
			for _, ss := range data.LogSessions {
				sessOpts = append(sessOpts, component.Choice[string]{Item: component.Item{Label: ss}, Value: ss})
			}
			rightFilters = append(rightFilters, component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "logs-sess-select", Tooltip: "Filter by session", Width: style.Cells(conActiveSelectWidth(sessOpts, logSess, 14, 22))},
					Value: state.Bind(logSess, setLogSess),
				},
				Choices: component.Choices[string]{Options: sessOpts},
			}))
		}
		rightFilters = append(rightFilters, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "logs-search", Width: style.Cells(19), FlexShrink: style.Off},
					Value: state.Bind(logSearch, setLogSearch),
				},
				Placeholder: "Filter...",
			},
			Prefix: "⌕ ",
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
			component.Row(component.Props{
				Gap:        1,
				AlignItems: style.Center,
				FlexWrap:   style.On,
				FlexShrink: style.Off,
			}, rightFilters...),
		)

		var logColItems []element.Node
		logColItems = append(logColItems,
			component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
				kit.SectionHead(t, "Live logs", "Real-time server and plugin logs", headRight...),
			),
			logToolbar,
		)
		if data.LogCut {
			logColItems = append(logColItems, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
				kit.TintBar(t, style.Warning, 2,
					component.Text("Showing the most recent matching records (more records matched the filter; narrow filters or use Export).", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				),
			))
		}
		logColItems = append(logColItems, component.ScrollView(component.ScrollViewProps{
			Props:     kit.FlexFill,
			FollowEnd: !logPaused,
		},
			component.Col(component.Props{
				Width:      style.Full,
				Padding:    style.Edges{Bottom: 1},
				Gap:        0,
				FlexShrink: style.Off,
			}, logRows...),
		))

		rightPane = component.Col(component.Props{
			Key:       "con-tab-logs",
			Width:     style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinHeight: style.Zero,
			Gap:       1,
		}, logColItems...)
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

	var wb element.Node
	if p.Embedded || p.InlineFlow {
		wb = rightPane
	} else {
		wb = kit.SidebarWorkbench(t, "console-split", p.Viewport, "Diagnostics", items, tab, setTab, nil, rightPane)
	}
	var overlays []element.Node

	if confirmCP != nil {
		chk := confirmCP
		targetFile := confirmCPFile
		title := "Restore workspace to " + chk.GetShort() + "?"
		msg := fmt.Sprintf("Reverts %s (+%d -%d) to this checkpoint.", kit.Plural(int(chk.GetFiles()), "file", "files"), chk.GetInsertions(), chk.GetDeletions())
		if targetFile != "" {
			title = "Restore " + targetFile + "?"
			msg = fmt.Sprintf("Restores %s to checkpoint %s.", targetFile, chk.GetShort())
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "cp-confirm-dialog",
			Title:    title,
			Subtitle: chk.GetReason(),
			MaxWidth: 66,
			OnClose:  func() { setConfirmCP(nil); setConfirmCPFile("") },
			Actions: []element.Node{
				kit.SecondaryBtn("cp-confirm-dialog-cancel", "Cancel", style.ToneAuto, func() { setConfirmCP(nil); setConfirmCPFile("") }),
				kit.PrimaryBtn("cp-confirm-dialog-confirm", "Restore", style.Danger, func() {
					allEdits := confirmCPAll
					setConfirmCP(nil)
					setConfirmCPFile("")
					setDiffCP(nil)
					if svcs == nil || svcs.Checkpoints == nil {
						return
					}
					sid := sessSnap.SessionID
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
						defer cancel()
						resp, err := svcs.Checkpoints.Restore(bg, &checkpointsv1.RestoreRequest{
							SessionId:  sid,
							Checkpoint: chk.GetHash(),
							File:       targetFile,
							All:        allEdits,
							RequestId:  rand.Text(),
						})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						updateData(func(d *consoleData) { d.LastRestore = resp })
						if p.OnNotice != nil {
							if len(resp.GetFailedDeletes()) > 0 {
								p.OnNotice(fmt.Sprintf("Restored %s with %s", chk.GetShort(), kit.Plural(len(resp.GetFailedDeletes()), "delete error", "delete errors")))
							} else if len(resp.GetKeptEdits()) > 0 {
								p.OnNotice(fmt.Sprintf("Restored %s (kept your edits in %s)", chk.GetShort(), kit.Plural(len(resp.GetKeptEdits()), "file", "files")))
							} else {
								p.OnNotice("Restored checkpoint " + chk.GetShort())
							}
						}
						refreshAll()
					}()
				}),
			},
		},
			component.Text(msg, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			kit.SettingRow(t, "Also overwrite my edits", "", "When off, files you edited since this checkpoint are preserved.",
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "cp-restore-all"},
						Value: state.Bind(confirmCPAll, setConfirmCPAll),
					},
				}), false),
		))
	}

	if confirmCleanupRun && data.Cleanup != nil {
		cl := data.Cleanup
		msg := cmp.Or(strings.TrimSpace(cl.GetQuestion()), fmt.Sprintf("Delete %s due for cleanup, freeing %s?", kit.Plural(int(cl.GetAutoCount()), "path", "paths"), kit.FormatBytes(cl.GetAutoSize())))
		var dueList []string
		for _, it := range cl.GetItems() {
			if it.GetDue() == "auto" {
				dueList = append(dueList, "• "+it.GetShown())
				if len(dueList) == 6 {
					break
				}
			}
		}
		if len(dueList) > 0 {
			msg += "\n\n" + strings.Join(dueList, "\n")
			if int(cl.GetAutoCount()) > len(dueList) {
				msg += fmt.Sprintf("\n… and %d more", int(cl.GetAutoCount())-len(dueList))
			}
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "cleanup-run-confirm",
			Title:        "Run disk cleanup?",
			Message:      msg,
			ConfirmLabel: "Clean now",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmCleanupRun(false) },
			OnConfirm: func() {
				setConfirmCleanupRun(false)
				if svcs == nil || svcs.DiskCleanup == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
					defer cancel()
					resp, err := svcs.DiskCleanup.Run(bg, &diskcleanupv1.RunRequest{RequestId: rand.Text()})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice(conFormatCleanupRun(resp))
					}
				}()
			},
		}))
	}

	if monToggleConfirm != nil {
		exp := monToggleConfirm
		nextOn := !exp.GetEnabled()
		title := "Enable " + cmp.Or(exp.GetTitle(), exp.GetName()) + "?"
		btnLbl := "Enable"
		if !nextOn {
			title = "Disable " + cmp.Or(exp.GetTitle(), exp.GetName()) + "?"
			btnLbl = "Disable"
		}
		msg := cmp.Or(strings.TrimSpace(exp.GetConfirm()), strings.TrimSpace(exp.GetLeaves()), "Update telemetry exporter state.")
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mon-toggle-confirm",
			Title:        title,
			Message:      msg,
			ConfirmLabel: btnLbl,
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setMonToggleConfirm(nil) },
			OnConfirm: func() {
				setMonToggleConfirm(nil)
				cli := p.Runtime.Client()
				if cli == nil || exp.GetSetting() == "" {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := cli.SaveSettings(bg, icebath.SettingsSave{
						Values:    []icebath.SettingValue{{Key: exp.GetSetting(), Value: nextOn}},
						Consented: true,
					}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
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
					resp, err := svcs.Debug.Share(bg, &debugv1.ShareRequest{Token: tok, RequestId: rand.Text()})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					links := resp.GetLinks()
					fails := resp.GetFailures()
					if len(links) > 0 {
						updateData(func(d *consoleData) { d.ShareLinks = links })
					}
					if p.OnNotice != nil {
						switch {
						case len(links) == 0 && len(fails) > 0:
							p.OnNotice("Upload failed: " + strings.Join(fails, "; "))
						case len(links) == 0:
							p.OnNotice("Upload failed: no links returned.")
						case len(fails) > 0:
							p.OnNotice(fmt.Sprintf("Uploaded %s; failed: %s", kit.Plural(len(links), "part", "parts"), strings.Join(fails, "; ")))
						default:
							p.OnNotice("Uploaded debug bundle")
						}
					}
				}()
			},
		}))
	}

	if debugPartOpen != nil {
		pt := debugPartOpen
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "debug-part-modal",
			Title:    pt.GetTitle(),
			Subtitle: kit.FormatBytes(int64(len(pt.GetText()))),
			MaxWidth: 96,
			OnClose:  func() { setDebugPartOpen(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("debug-part-copy", "Copy", style.ToneAuto, func() {
					conCopyNotice(curApp, pt.GetText(), "Copied "+pt.GetTitle(), p.OnNotice)
				}),
				kit.PrimaryBtn("debug-part-close", "Close", style.Primary, func() { setDebugPartOpen(nil) }),
			},
		}, component.Text(pt.GetText(), style.Style{FG: t.FG, TextWrap: style.WrapWord})))
	}

	if logRecordOpen != nil {
		rec := logRecordOpen
		var body []element.Node
		addKV := func(k, v string) {
			if strings.TrimSpace(v) != "" {
				body = append(body, kit.ListRow(t, k, v, ""))
			}
		}
		if rec.GetTime() != nil {
			addKV("Time", rec.GetTime().AsTime().Local().Format("2006-01-02 15:04:05.000"))
		}
		addKV("Level", strings.ToUpper(rec.GetLevel()))
		addKV("Component", rec.GetComponent())
		addKV("Profile", rec.GetProfile())
		addKV("Caller", rec.GetCaller())
		if sid := strings.TrimSpace(rec.GetSession()); sid != "" {
			var openBtn []element.Node
			if p.OnNavigate != nil {
				openBtn = append(openBtn, kit.SecondaryBtn("log-rec-open-sess", "Open conversation", style.ToneAuto, func() {
					setLogRecordOpen(nil)
					p.Runtime.OpenSession(sid)
					p.OnNavigate(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
				}))
			}
			body = append(body, kit.ListRow(t, "Session", sid, "", openBtn...))
		}
		if len(rec.GetFields()) > 0 {
			for _, fld := range rec.GetFields() {
				addKV(fld.GetName(), fld.GetValue())
			}
		}
		rawText := cmp.Or(strings.TrimSpace(rec.GetText()), strings.TrimSpace(rec.GetLine()), strings.TrimSpace(rec.GetMessage()))
		if rawText != "" {
			body = append(body, component.Box(component.Props{Width: style.Full, Elevation: style.Flat, Padding: style.XY(1, 0), FlexShrink: style.Off},
				component.Text(rawText, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			))
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "log-rec-modal",
			Title:    "Log record",
			Subtitle: rec.GetComponent(),
			MaxWidth: 88,
			OnClose:  func() { setLogRecordOpen(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("log-rec-copy", "Copy", style.ToneAuto, func() {
					conCopyNotice(curApp, rawText, "Log record copied", p.OnNotice)
				}),
				kit.PrimaryBtn("log-rec-close", "Close", style.Primary, func() { setLogRecordOpen(nil) }),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...)))
	}

	if diffCP != nil {
		chk := diffCP
		overlays = append(overlays, checkpointDiffDialog(checkpointDiffDialogProps{
			Runtime:    p.Runtime,
			SessionID:  sessSnap.SessionID,
			Checkpoint: chk,
			OnRestore: func() {
				if sessSnap.Busy {
					if p.OnNotice != nil {
						p.OnNotice("Wait for the current response to finish before restoring a checkpoint.")
					}
					return
				}
				setConfirmCPFile("")
				setConfirmCPAll(false)
				setConfirmCP(chk)
			},
			OnRestoreFile: func(file string) {
				if sessSnap.Busy {
					if p.OnNotice != nil {
						p.OnNotice("Wait for the current response to finish before restoring a file.")
					}
					return
				}
				setConfirmCPFile(file)
				setConfirmCPAll(false)
				setConfirmCP(chk)
			},
			OnClose: func() { setDiffCP(nil) },
		}))
	}
	if statusText {
		overlays = append(overlays, statusTextDialog(statusTextDialogProps{Runtime: p.Runtime, OnClose: func() { setStatusText(false) }, OnNotice: p.OnNotice}))
	}
	if tokenOpen {
		overlays = append(overlays, scrapeTokenDialog(scrapeTokenDialogProps{Runtime: p.Runtime, Address: tokenAddr, HasToken: tokenHas, OnClose: func() { setTokenOpen(false) }, OnNotice: p.OnNotice}))
	}
	if uploadFile != nil {
		overlays = append(overlays, trajectoryUploadDialog(trajectoryUploadDialogProps{Runtime: p.Runtime, File: uploadFile, OnClose: func() { setUploadFile(nil) }, OnNotice: p.OnNotice}))
	}
	if trajCompressOpen {
		overlays = append(overlays, conTrajectoryCompressDialog(conTrajectoryCompressProps{
			Runtime:      p.Runtime,
			Defaults:     data.Trajectories.GetDefaults(),
			InitialInput: trajCompressInput,
			OnStarted:    func(jobID string) { setTrajJobOpen(jobID) },
			OnClose:      func() { setTrajCompressOpen(false); setTrajCompressInput("") },
			OnNotice:     p.OnNotice,
		}))
	}
	if trajJobOpen != "" {
		overlays = append(overlays, conTrajectoryJobDialog(conTrajectoryJobProps{
			Runtime:  p.Runtime,
			JobID:    trajJobOpen,
			OnClose:  func() { setTrajJobOpen("") },
			OnNotice: p.OnNotice,
		}))
	}

	children := append([]element.Node{wb}, overlays...)
	if p.InlineFlow {
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, children...)
	}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	}, children...)
})

func conLogMatchesLevel(filterLevel, recLevel string) bool {
	lvl := strings.ToUpper(strings.TrimSpace(recLevel))
	if lvl == "" {
		lvl = "INFO"
	}
	switch filterLevel {
	case "info":
		return lvl == "INFO" || lvl == "WARN" || lvl == "WARNING" || lvl == "ERROR" || lvl == "FATAL" || lvl == "PANIC"
	case "warn":
		return lvl == "WARN" || lvl == "WARNING" || lvl == "ERROR" || lvl == "FATAL" || lvl == "PANIC"
	case "error":
		return lvl == "ERROR" || lvl == "FATAL" || lvl == "PANIC"
	default:
		return true
	}
}

func conLogMatchesQuery(rec *logsv1.Record, lvl, comp, msg, q string) bool {
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(comp+" "+msg+" "+lvl+" "+rec.GetSession()+" "+rec.GetCaller()), q) {
		return true
	}
	for _, fld := range rec.GetFields() {
		if strings.Contains(strings.ToLower(fld.GetName()+"="+fld.GetValue()), q) {
			return true
		}
	}
	return false
}

func conFormatStatusRows(sb *strings.Builder, rows []*statusv1.Row, depth int) {
	indent := strings.Repeat("  ", depth)
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("%s- %s: %s\n", indent, r.GetLabel(), conFormatStatusValue(r.GetLabel(), r.GetValue())))
		for _, n := range r.GetNotes() {
			sb.WriteString(indent + "  " + n + "\n")
		}
		if len(r.GetRows()) > 0 {
			conFormatStatusRows(sb, r.GetRows(), depth+1)
		}
	}
}

func conFormatStatusValue(label, val string) string {
	if strings.EqualFold(strings.TrimSpace(label), "Device bridge") {
		switch strings.ToLower(strings.TrimSpace(val)) {
		case "ask":
			return "Ask"
		case "auto":
			return "Auto"
		case "on":
			return "On"
		case "off":
			return "Off"
		}
	}
	return val
}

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

func conActiveSelectWidth(choices []component.Choice[string], active string, minW, maxW int) int {
	lbl := ""
	for _, ch := range choices {
		if ch.Value == active {
			lbl = ch.Item.Label
			break
		}
	}
	if lbl == "" && len(choices) > 0 {
		lbl = choices[0].Item.Label
	}
	w := text.Width(lbl) + 6
	if w < minW {
		w = minW
	}
	if maxW > 0 && w > maxW {
		w = maxW
	}
	return w
}

func conSelectWidth(choices []component.Choice[string], minW, maxW int) int {
	w := minW
	for _, ch := range choices {
		if n := text.Width(ch.Item.Label) + 8; n > w {
			w = n
		}
	}
	if maxW > 0 && w > maxW {
		w = maxW
	}
	return w
}

func conTruncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen || maxLen <= 1 {
		return s
	}
	return string(r[:maxLen-1]) + "…"
}

func conHumanizeKey(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	parts := strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(s))
	for i, w := range parts {
		upper := strings.ToUpper(w)
		switch upper {
		case "MCP", "API", "SQL", "SQLITE", "ID", "IDS", "OS", "CLI", "TUI", "URL", "HTTP", "HTTPS", "LLM", "SDK":
			parts[i] = upper
		default:
			if i == 0 {
				parts[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
			} else {
				parts[i] = strings.ToLower(w)
			}
		}
	}
	return strings.Join(parts, " ")
}

func conCleanMonitoringHint(off string, hasSwitch bool) string {
	s := strings.TrimSpace(off)
	if s == "" {
		return ""
	}
	if hasSwitch {
		s = strings.ReplaceAll(s, "Enable it in /settings monitoring", "Turn it on here or adjust options in Settings")
		s = strings.ReplaceAll(s, "Enable scraping in /settings monitoring", "Turn it on here or adjust options in Settings")
		s = strings.ReplaceAll(s, "/settings monitoring", "Settings")
		s = strings.ReplaceAll(s, "/settings", "Settings")
	} else {
		s = strings.ReplaceAll(s, "/settings monitoring", "Settings")
		s = strings.ReplaceAll(s, "/settings", "Settings")
	}
	return s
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
	val := conFormatStatusValue(r.GetLabel(), r.GetValue())
	valNodes := []element.Node{
		component.Text(val, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
	}
	for _, note := range r.GetNotes() {
		if trimmed := strings.TrimSpace(note); trimmed != "" {
			valNodes = append(valNodes, component.Text(trimmed, style.Style{
				FG:       t.FGSecondary,
				TextWrap: style.WrapWord,
			}))
		}
	}
	line := component.Row(component.Props{
		Width:      style.Full,
		AlignItems: style.Start,
		Padding:    style.Edges{Left: style.Cells(indent)},
		Gap:        1,
		FlexShrink: style.Off,
	},
		component.Text("●", style.Style{FG: dot, Width: style.Cells(1), TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text(r.GetLabel(), style.Style{FG: t.FGSecondary, Width: style.Cells(22), TextWrap: style.WrapWord, FlexShrink: style.Off}),
		component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, valNodes...),
	)
	if len(r.GetRows()) == 0 {
		return line
	}
	children := []element.Node{line}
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
