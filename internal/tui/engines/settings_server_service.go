package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type serviceSnapshot struct {
	Rev    uint64
	Report *installv1.ReportResponse
	Busy   string
	Err    string
}

// ServicePanelProps configures the background service card.
type ServicePanelProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// ServicePanel renders DaemonService.Report with Install, Start, Stop, Restart, and Remove controls.
var ServicePanel = component.New(func(c *state.Ctx, p ServicePanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(serviceSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	installing, setInstalling := state.UseState(c, false)
	startMode, setStartMode := state.UseState(c, "signin")
	startNow, setStartNow := state.UseState(c, true)
	confirming, setConfirming := state.UseState(c, "")

	update := func(fn func(*serviceSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Daemon == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.Daemon.Report(bg, &installv1.ReportRequest{})
			update(func(s *serviceSnapshot) {
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Report, s.Err = resp, ""
			})
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, shell.ServerAddress))
	state.UseInterval(c, 20*time.Second, reload)

	// interrupt is set only when the confirm dialog listed the work it stops.
	run := func(action string, interrupt bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Daemon == nil {
			return
		}
		busy := map[string]string{"install": "Installing", "start": "Starting", "stop": "Stopping", "restart": "Restarting", "remove": "Removing"}[action]
		claimed := false
		update(func(s *serviceSnapshot) {
			if s.Busy == "" {
				claimed = true
				s.Busy = busy + " service..."
			}
		})
		if !claimed {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			var out interface{ GetOutcome() *installv1.Outcome }
			var err error
			switch action {
			case "install":
				out, err = svcs.Daemon.Install(bg, &installv1.InstallRequest{Start: startNow, Boot: startMode == "boot", Manual: startMode == "manual"})
			case "start":
				out, err = svcs.Daemon.Start(bg, &installv1.StartRequest{})
			case "stop":
				out, err = svcs.Daemon.Stop(bg, &installv1.StopRequest{Interrupt: interrupt})
			case "restart":
				out, err = svcs.Daemon.Restart(bg, &installv1.RestartRequest{Interrupt: interrupt, RequestId: rand.Text()})
			case "remove":
				out, err = svcs.Daemon.Remove(bg, &installv1.RemoveRequest{RequestId: rand.Text()})
			}
			update(func(s *serviceSnapshot) { s.Busy = "" })
			if p.OnNotice != nil {
				if err != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else {
					msg := strings.TrimSpace(strings.Join(out.GetOutcome().GetLines(), " "))
					if msg == "" {
						msg = setServiceDoneNotice(action)
					}
					p.OnNotice(msg)
				}
			}
			reload()
		}()
	}

	rep := snap.Report
	if rep == nil {
		if snap.Err != "" {
			return kit.GroupCard(t, "Background service", "", nil, kit.StatusRow(t.Danger, t.Danger, snap.Err))
		}
		return kit.GroupCard(t, "Background service", "", nil, kit.LoadingRow(t, "Loading service status..."))
	}

	unit := rep.GetUnit()
	canChange := rep.GetHere() && snap.Busy == ""
	canInstall := canChange && rep.GetAvailable() && rep.GetManagedBy() == ""
	openInstall := func() {
		setStartMode("signin")
		if unit.GetManual() {
			setStartMode("manual")
		} else if unit.GetLingers() {
			setStartMode("boot")
		}
		setStartNow(true)
		setInstalling(true)
	}

	var rows []element.Node
	if unit == nil {
		desc := "Keeps the server running when no client is open."
		if rep.GetUnavailable() != "" {
			desc = rep.GetUnavailable()
		}
		var acts []element.Node
		if canInstall {
			acts = append(acts, kit.PrimaryBtn("svc-install", "Install", style.Primary, openInstall))
		}
		rows = append(rows, kit.DotListRow(t, t.FGDisabled, "Not installed", rep.GetBackend(), desc, acts...))
	} else {
		dot := t.FGDisabled
		running := false
		switch unit.GetState() {
		case "running":
			dot, running = t.Success, true
		case "starting":
			dot, running = t.Warning, true
		case "stopping":
			dot = t.Warning
		case "failed":
			dot = t.Danger
		}
		starts := "manual start"
		if unit.GetEnabled() && unit.GetLingers() {
			starts = "starts at boot"
		} else if unit.GetEnabled() {
			starts = "starts at sign-in"
		}
		meta := []string{unit.GetState(), starts}
		if unit.GetAccount() != "" {
			meta = append(meta, "runs as "+unit.GetAccount())
		}
		desc := unit.GetFile()
		if desc == "" {
			desc = unit.GetSaid()
		}

		var acts []element.Node
		if canChange {
			var more []kit.SplitOption
			if running {
				more = append(more, kit.SplitOption{ID: "stop", Label: "Stop", Run: func() { setConfirming("stop") }})
			}
			if unit.GetOwned() && canInstall {
				more = append(more, kit.SplitOption{ID: "reinstall", Label: "Reinstall", Run: openInstall})
			}
			if unit.GetOwned() && rep.GetManagedBy() == "" {
				more = append(more, kit.SplitOption{ID: "remove", Label: "Remove", DividerBefore: len(more) > 0, Danger: true, Run: func() { setConfirming("remove") }})
			}
			if running {
				acts = append(acts, kit.SplitButton(kit.SplitButtonProps{ID: "svc-restart", Label: "Restart", OnDefault: func() { setConfirming("restart") }, Options: more}))
			} else {
				acts = append(acts, kit.SplitButton(kit.SplitButtonProps{ID: "svc-start", Label: "Start", Primary: true, OnDefault: func() { run("start", false) }, Options: more}))
			}
		}
		rows = append(rows, kit.DotListRow(t, dot, unit.GetName(), strings.Join(meta, " · "), desc, acts...))
	}

	var notes []element.Node
	if snap.Busy != "" {
		notes = append(notes, kit.LoadingRow(t, snap.Busy))
	}
	if snap.Err != "" {
		notes = append(notes, kit.StatusRow(t.Danger, t.Danger, snap.Err))
	}
	if rep.GetRefusal() != "" {
		notes = append(notes, kit.StatusRow(t.Danger, t.FG, rep.GetRefusal()))
	}
	if unit.GetStale() {
		notes = append(notes, kit.StatusRow(t.Warning, t.FG, "Points to a different binary: "+unit.GetProgram()+". Reinstall to update it."))
	}
	if len(unit.GetArguments()) > 0 {
		notes = append(notes, kit.StatusRow(t.Warning, t.FG, "Passes ignored arguments: "+strings.Join(unit.GetArguments(), " ")))
	}
	if rep.GetManagedBy() != "" {
		notes = append(notes, kit.StatusRow(t.FGSecondary, t.FGSecondary, "Managed by "+rep.GetManagedBy()+"."))
	} else if !rep.GetHere() {
		notes = append(notes, kit.StatusRow(t.FGSecondary, t.FGSecondary, "Only a client on the server host can change the service."))
	}
	if rep.GetRuntime().GetUpdatePaused() {
		notes = append(notes, kit.StatusRow(t.Warning, t.FG, "Update in progress. The service cannot start until it finishes."))
	}
	if rep.GetWindowsServiceSession() {
		notes = append(notes, kit.StatusRow(t.Warning, t.FG, "The server runs in the Windows service session."))
	}
	if o := rep.GetObserved(); !rep.GetServing() && o.GetDetail() != "" {
		notes = append(notes, kit.StatusRow(t.Warning, t.FG, o.GetDetail()))
	}
	if rep.GetObserved().GetOutdated() {
		notes = append(notes, kit.StatusRow(t.Warning, t.FG, "The server runs an older build. Restart to update it."))
	}
	for _, pk := range rep.GetParked() {
		notes = append(notes, kit.StatusRow(t.Warning, t.FG, pk.GetProfile()+": "+pk.GetWhy()))
	}
	for _, n := range rep.GetNotes() {
		notes = append(notes, kit.StatusRow(t.FGSecondary, t.FGSecondary, n))
	}
	if len(notes) > 0 {
		rows = append(rows, component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, notes...))
	}

	proc := rep.GetRuntime()
	if proc == nil {
		rows = append(rows, kit.DotListRow(t, t.FGDisabled, "Server process", "Not running", ""))
	} else {
		var procMeta []string
		if proc.GetPid() > 0 {
			procMeta = append(procMeta, fmt.Sprintf("PID %d", proc.GetPid()))
		}
		if proc.GetVersion() != "" {
			procMeta = append(procMeta, proc.GetVersion())
		}
		if since := proc.GetSince(); since != nil {
			if up := kit.FormatDurationShort(time.Since(since.AsTime())); up != "" {
				procMeta = append(procMeta, "up "+up)
			}
		}
		var procDesc []string
		if proc.GetAddress() != "" {
			procDesc = append(procDesc, proc.GetAddress())
		}
		switch {
		case proc.GetEmbedded():
			procDesc = append(procDesc, "embedded in a client")
		case proc.GetSupervisor() != "":
			procDesc = append(procDesc, "run by "+proc.GetSupervisor())
		}
		if len(proc.GetProfiles()) > 0 {
			procDesc = append(procDesc, "profiles: "+strings.Join(proc.GetProfiles(), ", "))
		}
		procDot := t.Success
		if proc.GetState() != "ready" {
			procDot = t.Warning
			if st := proc.GetState(); st != "" {
				procMeta = append([]string{st}, procMeta...)
			}
		}
		rows = append(rows, kit.DotListRow(t, procDot, "Server process", strings.Join(procMeta, " · "), strings.Join(procDesc, " · ")))
	}

	nodes := []element.Node{kit.GroupCard(t, "Background service", "", nil, rows...)}

	if installing {
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "svc-install-dialog",
			Title:    "Install background service",
			Subtitle: "Uses " + rep.GetBackend(),
			MaxWidth: 60,
			OnClose:  func() { setInstalling(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("svc-install-cancel", "Cancel", style.ToneAuto, func() { setInstalling(false) }),
				kit.PrimaryBtn("svc-install-confirm", "Install", style.Primary, func() {
					setInstalling(false)
					run("install", false)
				}),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1},
			component.RadioGroup(component.RadioGroupProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "svc-install-mode", Label: "Start the service", AutoFocus: true},
					Value: state.Bind(startMode, setStartMode),
				},
				Choices: component.Choices[string]{Options: []component.Choice[string]{
					{Item: component.Item{Label: "At sign-in"}, Value: "signin"},
					{Item: component.Item{Label: "At boot"}, Value: "boot"},
					{Item: component.Item{Label: "Manually"}, Value: "manual"},
				}},
			}),
			kit.Hairline(t, 1),
			component.Checkbox(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "svc-install-now", Label: "Start now"},
					Value: state.Bind(startNow, setStartNow),
				},
			}),
		)))
	}

	if confirming != "" {
		action := confirming
		label := strings.ToUpper(action[:1]) + action[1:]
		svcTarget := cmp.Or(unit.GetSaid(), unit.GetName(), "the service")
		msg := map[string]string{
			"stop":    "This stops " + svcTarget + ".",
			"restart": "This stops " + svcTarget + " and starts it again.",
			"remove":  "This stops " + svcTarget + " and removes the service configuration. Sessions and settings are kept.",
		}[action]
		var detail []string
		if rep.GetWorking() != "" {
			detail = append(detail, rep.GetWorking())
		}
		if proc.GetSupervisor() != "" {
			detail = append(detail, "This client disconnects until a server is running again.")
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "svc-" + action + "-confirm",
			Title:        label + " background service?",
			Message:      msg,
			Detail:       strings.Join(detail, "\n"),
			ConfirmLabel: label,
			OnCancel:     func() { setConfirming("") },
			OnConfirm: func() {
				setConfirming("")
				run(action, rep.GetWorking() != "")
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, nodes...)
})

func setServiceDoneNotice(action string) string {
	switch action {
	case "install":
		return "Service installed"
	case "start":
		return "Service started"
	case "stop":
		return "Service stopped"
	case "restart":
		return "Service restarted"
	case "remove":
		return "Service removed"
	default:
		return "Service updated"
	}
}
