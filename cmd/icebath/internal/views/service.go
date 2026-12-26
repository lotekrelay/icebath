package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	installv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/install/v1/installv1connect"
	updatev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/update/v1/updatev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// viewMountContext returns a getter for a context canceled when the component unmounts.
func viewMountContext(c *m.Ctx) func() context.Context {
	app := kit.UseApp(c)
	ref := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		ref.Current = ctx
		return cancel
	}, m.OnMount)
	return func() context.Context {
		if ref.Current != nil {
			return ref.Current
		}
		return app.Context()
	}
}

// serviceView is the background service that keeps the icebath server running on the server's computer, and the server it runs.
func serviceView() View {
	return View{
		Target: "service", Also: []string{"restart"}, Title: "Background service",
		About: "Keeps the icebath server running in the background, and starts, stops or restarts it", Group: GroupSystem,
		Words:  "daemon server restart stop start sign-in boot supervisor",
		Render: func(open Open) m.Node { return servicePage(open) },
	}
}

// serviceRestart is a restart the view asked for, until the client reaches the server that comes after it.
type serviceRestart struct {
	// on says a restart was asked for
	on bool
	// from is the server run the restart replaces, and epoch the link epoch while the client reached it
	from  string
	epoch uint64
}

// servicePage reports the background service and the server it keeps running, and installs, starts, stops, restarts and removes it.
var servicePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	report := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*installv1.ReportResponse, error) {
		return installv1connect.NewDaemonServiceClient(conn).Report(ctx, &installv1.ReportRequest{})
	}, nil)
	restart, setRestart := m.UseState(c, serviceRestart{})
	waiting, setWaiting := m.UseState(c, (*updatev1.RestartServerResponse)(nil))
	asked := m.UseRef(c, false)

	rep := report.Value
	unit := rep.GetUnit()
	instance := rep.GetRuntime().GetInstance()

	tell := func(outcome *installv1.Outcome) {
		if said := strings.TrimSpace(strings.Join(outcome.GetLines(), " ")); said != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Background service"), Text: said, Key: "service"})
		}
	}
	restarted := func(from string, epoch uint64) func() {
		return func() { setRestart(serviceRestart{on: true, from: from, epoch: epoch}) }
	}
	// halt stops or restarts the server. While work runs the server refuses, and the view shows what would be interrupted and offers
	// to go ahead anyway.
	halt := func(again bool) {
		title := w.T("Stop")
		if again {
			title = w.T("Restart")
		}
		began := restarted(instance, link.Epoch)
		run.Do(title, func(ctx context.Context, conn core.Conn) error {
			service := installv1connect.NewDaemonServiceClient(conn)
			var outcome *installv1.Outcome
			var err error
			if again {
				answer, failed := service.Restart(ctx, &installv1.RestartRequest{RequestId: uuid.NewString()})
				outcome, err = answer.GetOutcome(), failed
			} else {
				answer, failed := service.Stop(ctx, &installv1.StopRequest{})
				outcome, err = answer.GetOutcome(), failed
			}
			switch {
			case err == nil:
				if again {
					began()
				}
				tell(outcome)
				return nil
			case core.Code(err) == connect.CodeUnavailable && again:
				began()
				return nil
			case core.Code(err) == connect.CodeUnavailable:
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Background service"), Text: w.T("The server stopped."), Key: "service"})
				return nil
			case core.Code(err) != connect.CodeFailedPrecondition:
				return err
			}
			fresh, look := service.Report(ctx, &installv1.ReportRequest{})
			if look != nil || strings.TrimSpace(fresh.GetWorking()) == "" {
				return err
			}
			said := app.Say(err)
			nav.Ask(func(close func()) m.Node {
				return serviceHalt(serviceHaltProps{again: again, said: said, close: close,
					done: func(outcome *installv1.Outcome) {
						if again {
							began()
						}
						tell(outcome)
						report.Reload()
					},
					waited: func(answer *updatev1.RestartServerResponse) {
						setWaiting(answer)
						if said := strings.TrimSpace(answer.GetSaid()); said != "" {
							app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Background service"), Text: said, Key: "service"})
						}
					}})
			})
			return nil
		}, report.Reload)
	}
	// haltNow stops or restarts the server at once, interrupting the work it runs, once the user confirms it.
	haltNow := func(again bool) {
		title, about, action := w.T("Stop now?"), w.T("Stopping now interrupts every reply, run, and background task in progress."),
			w.T("Stop now")
		if again {
			title, about, action = w.T("Restart now?"), w.T("Restarting now interrupts every reply, run, and background task in progress. "+
				"Your client will reconnect automatically."), w.T("Restart now")
		}
		began := restarted(instance, link.Epoch)
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, About: about, Action: action, Danger: true, Close: close,
				Run: func(ctx context.Context) error {
					conn, err := app.Conn()
					if err != nil {
						return err
					}
					var outcome *installv1.Outcome
					service := installv1connect.NewDaemonServiceClient(conn)
					if again {
						answer, failed := service.Restart(ctx, &installv1.RestartRequest{Interrupt: true, RequestId: uuid.NewString()})
						outcome, err = answer.GetOutcome(), failed
					} else {
						answer, failed := service.Stop(ctx, &installv1.StopRequest{Interrupt: true})
						outcome, err = answer.GetOutcome(), failed
					}
					if err != nil && core.Code(err) != connect.CodeUnavailable {
						return err
					}
					if again {
						began()
					}
					tell(outcome)
					report.Reload()
					return nil
				}})
		})
	}
	// later asks the server to restart once its work finishes, to restart now, or to forget a restart that waits.
	later := func(how updatev1.ServerRestart) {
		began := restarted(instance, link.Epoch)
		run.Do(w.T("Restart"), func(ctx context.Context, conn core.Conn) error {
			answer, err := updatev1connect.NewUpdateServiceClient(conn).RestartServer(ctx, &updatev1.RestartServerRequest{How: how,
				RequestId: uuid.NewString()})
			if err != nil {
				if how == updatev1.ServerRestart_SERVER_RESTART_NOW && core.Code(err) == connect.CodeUnavailable {
					setWaiting(nil)
					began()
					return nil
				}
				return err
			}
			setWaiting(answer)
			if how == updatev1.ServerRestart_SERVER_RESTART_NOW && !answer.GetWaiting() {
				began()
			}
			if said := strings.TrimSpace(answer.GetSaid()); said != "" {
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Background service"), Text: said, Key: "service"})
			}
			return nil
		}, report.Reload)
	}
	laterNow := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Restart now?"), Danger: true, Action: w.T("Restart now"), Close: close,
				About: w.T("This restarts immediately and interrupts work in progress."),
				Run: func(context.Context) error {
					later(updatev1.ServerRestart_SERVER_RESTART_NOW)
					return nil
				}})
		})
	}
	start := func() {
		run.Do(w.T("Start"), func(ctx context.Context, conn core.Conn) error {
			answer, err := installv1connect.NewDaemonServiceClient(conn).Start(ctx, &installv1.StartRequest{})
			if err != nil {
				return err
			}
			tell(answer.GetOutcome())
			return nil
		}, report.Reload)
	}
	install := func(begin, boot, manual bool) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Background service"), Action: w.T("Install"), Close: close,
				About: w.T("The service starts the icebath server for this settings folder, so it keeps running without a window open."),
				Fields: []kit.Field{
					{Key: "start", Label: w.T("Start it now"), Kind: kit.FieldToggle, Value: strconv.FormatBool(begin)},
					{Key: "boot", Label: w.T("Keep it running while you are signed out"), Kind: kit.FieldToggle, Value: strconv.FormatBool(boot)},
					{Key: "manual", Label: w.T("Run it only when started"), Kind: kit.FieldToggle, Value: strconv.FormatBool(manual),
						Help: w.T("Never starts at sign-in or boot, even when set to keep running while signed out.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					conn, err := app.Conn()
					if err != nil {
						return err
					}
					answer, err := installv1connect.NewDaemonServiceClient(conn).Install(ctx, &installv1.InstallRequest{Start: values["start"] == "true",
						Boot: values["boot"] == "true", Manual: values["manual"] == "true"})
					if err != nil {
						return err
					}
					tell(answer.GetOutcome())
					report.Reload()
					return nil
				}})
		})
	}
	remove := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove this background service?"), Danger: true, Action: w.T("Remove"), Close: close,
				Detail: unit.GetSaid(),
				About:  w.T("The service stops, and the definition icebath wrote is deleted. The server no longer starts at sign-in or boot."),
				Run: func(ctx context.Context) error {
					conn, err := app.Conn()
					if err != nil {
						return err
					}
					answer, err := installv1connect.NewDaemonServiceClient(conn).Remove(ctx, &installv1.RemoveRequest{RequestId: uuid.NewString()})
					if err != nil && core.Code(err) != connect.CodeUnavailable {
						return err
					}
					tell(answer.GetOutcome())
					report.Reload()
					return nil
				}})
		})
	}
	ask := func(again bool) {
		title, action := w.T("Stop this server?"), w.T("Stop")
		about := w.T("Every window loses the server until it runs again.")
		if again {
			title, action = w.T("Restart this server?"), w.T("Restart")
			about = w.T("The server stops and starts again. Your client will reconnect automatically.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, About: about, Action: action, Danger: !again, Close: close,
				Run: func(context.Context) error {
					halt(again)
					return nil
				}})
		})
	}

	// The view acts once on its opening words, the way /service and /restart take them.
	m.UseEffect(c, func() m.Cleanup {
		if asked.Current || !report.Ready {
			return nil
		}
		asked.Current = true
		words := strings.Fields(strings.ToLower(open.Argument))
		verb, rest := "", ""
		if strings.EqualFold(open.Name, "restart") {
			verb, rest = "restart", strings.Join(words, " ")
		} else if len(words) > 0 {
			verb, rest = words[0], strings.Join(words[1:], " ")
		}
		now := strings.Contains(" "+rest+" ", " now ") || strings.Contains(rest, "yes")
		switch verb {
		case "restart":
			switch {
			case strings.Contains(rest, "cancel"):
				later(updatev1.ServerRestart_SERVER_RESTART_CANCEL)
			case now:
				haltNow(true)
			default:
				ask(true)
			}
		case "stop":
			if now {
				haltNow(false)
			} else {
				ask(false)
			}
		case "start":
			start()
		case "install":
			install(strings.Contains(rest, "start"), strings.Contains(rest, "boot"), strings.Contains(rest, "manual"))
		case "remove", "uninstall":
			if unit != nil {
				remove()
			}
		}
		return nil
	}, report.Ready)
	// A restart the view asked for ends once the client reaches the server that comes after it.
	m.UseEffect(c, func() m.Cleanup {
		if !restart.on || link.Phase != core.Connected || link.Restarting {
			return nil
		}
		if link.Epoch != restart.epoch || instance != "" && instance != restart.from {
			setRestart(serviceRestart{})
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Background service"), Text: w.T("The server is back."), Key: "service"})
		}
		return nil
	}, restart, link.Epoch, link.Phase, link.Restarting, instance)

	here := !report.Ready || rep.GetHere()
	elsewhere := off(!here, w.T("The background service can be changed only from the computer that runs the server."))
	managed := ""
	if by := rep.GetManagedBy(); by != "" {
		managed = w.T("%s manages this service.", by)
	}
	none := off(unit == nil, w.T("No background service is installed."))
	running := unit.GetState() == "running" || unit.GetState() == "starting"
	installTitle := w.T("install")
	if unit != nil {
		installTitle = w.T("reinstall")
	}
	// Stopping and restarting the server cut off every window it serves, so both ask first.
	toggle := kit.Action{Key: "space", Title: w.T("start"), Run: start, Off: cmp.Or(elsewhere, none)}
	if running {
		toggle = kit.Action{Key: "space", Title: w.T("stop"), Run: func() { ask(false) }, Off: cmp.Or(elsewhere, none)}
	}
	acts := []kit.Action{
		{Key: "i", Title: installTitle, Main: unit == nil || unit.GetStale(), Run: func() { install(true, unit.GetLingers(), unit.GetManual()) },
			Off: cmp.Or(elsewhere, managed, off(unit == nil && !rep.GetAvailable(), cmp.Or(rep.GetUnavailable(),
				w.T("This computer has no service manager for icebath."))), off(unit != nil && !unit.GetOwned(),
				w.T("icebath did not write this service, so it cannot overwrite it.")))},
		toggle,
		{Key: "x", Title: w.T("restart"), Main: unit != nil && !unit.GetStale(), Run: func() { ask(true) }, Off: cmp.Or(elsewhere, none)},
		{Key: "d", Title: w.T("remove"), Danger: true, Run: remove, Off: cmp.Or(elsewhere, managed, none, off(unit != nil && !unit.GetOwned(),
			w.T("icebath did not write this service, so it cannot remove it.")))},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("server") }},
		{Key: "R", Title: w.T("refresh"), Run: report.Reload},
	}
	if !report.Ready {
		for n := range acts[:4] {
			acts[n].Off = w.T("The report is still loading.")
		}
	}

	restarting := restart.on || link.Restarting
	var body []m.Node
	body = append(body, kit.Heading(th, w.T("Background service"), w.T("The background service keeps the icebath server running on the "+
		"server's computer, even when no window is open.")))
	switch {
	case restarting:
		body = append(body, kit.Items(th, core.ToneInfo, w.T("The server is restarting. Your client will reconnect automatically.")))
	case link.Phase != core.Connected:
		body = append(body, kit.Items(th, core.ToneWarn, cmp.Or(link.Problem, w.T("Connecting to the server..."))))
	}
	if waiting.GetWaiting() {
		body = append(body, kit.Part(th, w.T("Restart pending"),
			kit.Quiet(th, waiting.GetSaid()),
			kit.Facts([]kit.Fact{{Name: w.T("Waiting for"), Value: waiting.GetWaitsFor()}}),
			kit.Buttons("service-wait",
				kit.Action{Title: w.T("restart now"), Danger: true, Run: laterNow},
				kit.Action{Title: w.T("cancel restart"), Run: func() { later(updatev1.ServerRestart_SERVER_RESTART_CANCEL) }}),
		))
	}
	switch {
	case !report.Ready && report.Problem != "":
		body = append(body, kit.Items(th, core.ToneError, report.Problem))
	case !report.Ready:
		body = append(body, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	default:
		if report.Problem != "" {
			body = append(body, kit.Items(th, core.ToneError, report.Problem))
		}
		// The report's sheets share one name column, so their values start in one column: a first pass gathers every sheet's facts to
		// measure them, and the second draws the parts.
		var sheets [][]kit.Fact
		serviceBody(th, w, rep, func(facts []kit.Fact) m.Node {
			sheets = append(sheets, facts)
			return nil
		})
		width := kit.FactsWidth(sheets...)
		body = append(body, serviceBody(th, w, rep, func(facts []kit.Fact) m.Node { return kit.FactsWide(facts, width) })...)
		body = append(body, kit.Buttons("service-act", acts[:4]...))
	}

	note := w.T("not installed")
	switch {
	case !report.Ready:
		note = ""
	case restarting:
		note = w.T("restarting")
	case unit != nil:
		note = serviceState(w, unit.GetState())
	}
	return kit.Page(kit.PageProps{Title: w.T("Background service"), Note: note, Close: open.Close, Actions: acts,
		Busy: run.Busy || (report.Loading && report.Ready) || restarting}, kit.Scroll("service", body...))
})

// serviceTone returns the tone for a service or server state.
func serviceTone(state string) core.Tone {
	switch state {
	case "running", "ready":
		return core.ToneGood
	case "failed", "incompatible", "inaccessible", "conflict":
		return core.ToneError
	case "stopped", "absent", "draining", "stopping":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// serviceState says a service, server or observed state in words. A state the view does not know stays in the server's words.
func serviceState(w *lang.Language, state string) string {
	switch state {
	case "running":
		return w.T("Running")
	case "starting":
		return w.T("Starting")
	case "stopping":
		return w.T("Stopping")
	case "stopped":
		return w.T("Stopped")
	case "failed":
		return w.T("Failed")
	case "ready":
		return w.T("Ready")
	case "draining":
		return w.T("Finishing its work before it stops")
	case "absent":
		return w.T("Not running")
	case "incompatible":
		return w.T("Runs a version this client cannot work with")
	case "inaccessible":
		return w.T("Cannot be reached")
	case "conflict":
		return w.T("Another server uses the folder")
	case "hosted":
		return w.T("Hosted inside a program")
	}
	return kit.OneLine(state)
}

// serviceNext says what a client on this computer does next about the folder's server, for the step the server names.
func serviceNext(w *lang.Language, action string) string {
	switch action {
	case "attach":
		return w.T("Connects to it")
	case "wait-owner":
		return w.T("Waits for the process that uses the folder")
	case "wait-update":
		return w.T("Waits for the update to finish")
	case "wait-service":
		return w.T("Waits for the background service to start it")
	case "start-service":
		return w.T("Starts the background service")
	case "serve-here":
		return w.T("Starts its own server")
	case "replace-owner":
		return w.T("Takes the folder over from the process that uses it")
	case "reject-version":
		return w.T("Refuses it, since it runs another version")
	case "reject-access":
		return w.T("Refuses it, since it cannot be reached safely")
	case "reject-conflict":
		return w.T("Refuses it, since another server uses the folder")
	}
	return kit.OneLine(action)
}

// serviceBuild returns a version followed by the start of its commit, which it leaves out when the version names that commit already.
func serviceBuild(version, commit string) string {
	if len(commit) > 12 {
		commit = commit[:12]
	}
	if commit != "" && strings.Contains(version, commit) {
		commit = ""
	}
	return strings.TrimSpace(version + " " + commit)
}

// serviceShort returns the start of a long random ID, which tells it from other IDs well enough to read.
func serviceShort(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// serviceBody draws the report: the service and the server it runs, any work a stop would interrupt, how this computer sees the
// folder's server, and the report's advice. sheet draws each sheet of facts.
func serviceBody(th m.Theme, w *lang.Language, rep *installv1.ReportResponse, sheet func([]kit.Fact) m.Node) []m.Node {
	var parts []m.Node
	if !rep.GetHere() {
		parts = append(parts, kit.Items(th, core.ToneWarn, w.T("This window is on another computer, so it only shows the background service. Change "+
			"it from the computer that runs the server.")))
	}
	if by := rep.GetManagedBy(); by != "" {
		parts = append(parts, kit.Items(th, core.ToneInfo, w.T("%s declares icebath on this computer and writes its service, so icebath leaves "+
			"installing, changing and removing it to that system.", by)))
	}
	if refusal := rep.GetRefusal(); refusal != "" {
		parts = append(parts, kit.Items(th, core.ToneError, refusal))
	}
	unit := rep.GetUnit()
	if unit == nil {
		if rep.GetAvailable() {
			parts = append(parts, kit.Part(th, w.T("Service"),
				kit.Quiet(th, w.T("No background service is installed. Installing it keeps the server running without a window open.")),
				sheet([]kit.Fact{{Name: w.T("Would use"), Value: rep.GetBackend()}})))
		} else {
			parts = append(parts, kit.Part(th, w.T("Service"), kit.Items(th, core.ToneWarn, cmp.Or(rep.GetUnavailable(),
				w.T("This computer has no service manager for icebath.")))))
		}
	} else {
		starts := w.T("Not on its own")
		switch {
		case unit.GetManual():
			starts = w.T("Only when started")
		case unit.GetEnabled():
			starts = w.T("At sign-in or boot")
		}
		away := w.T("Stops")
		if unit.GetLingers() {
			away = w.T("Keeps running")
		}
		writer := w.T("Another program or you")
		if unit.GetOwned() {
			writer = w.T("icebath")
		}
		var warns []string
		if unit.GetStale() {
			warns = append(warns, w.T("The service starts a different program from this icebath build, which an update or moved install can leave behind. "+
				"Reinstall the service to fix it."))
		}
		if len(unit.GetArguments()) > 0 {
			warns = append(warns, w.T("The definition passes arguments that icebath ignores. Installing it again removes them."))
		}
		parts = append(parts, kit.Part(th, w.T("Service"),
			sheet([]kit.Fact{
				{Name: w.T("Service"), Value: unit.GetSaid()},
				{Name: w.T("State"), Value: serviceState(w, unit.GetState()), Tone: serviceTone(unit.GetState())},
				{Name: w.As("verb", "Starts"), Value: starts},
				{Name: w.T("While signed out"), Value: away},
				{Name: w.T("Manager"), Value: strings.TrimSpace(unit.GetKind() + " " + unit.GetScope())},
				{Name: w.T("Name"), Value: unit.GetName(), Code: true},
				{Name: w.T("Definition"), Value: kit.Tilde(unit.GetFile()), Code: true},
				{Name: w.T("Program"), Value: kit.Tilde(unit.GetProgram()), Code: true},
				{Name: w.T("Arguments"), Value: strings.Join(unit.GetArguments(), " "), Code: true},
				{Name: w.T("Account"), Value: unit.GetAccount()},
				{Name: w.T("Written by"), Value: writer},
			}),
			kit.Items(th, core.ToneWarn, warns...)))
	}
	if code := rep.GetRefusalCode(); code != "" {
		parts = append(parts, sheet([]kit.Fact{{Name: w.T("Refusal code"), Value: code, Code: true}}))
	}

	live := rep.GetRuntime()
	since, pid, protocol := "", "", ""
	if at := live.GetSince(); at != nil {
		since = kit.Since(w, kit.At(at))
	}
	if live.GetPid() > 0 {
		pid = strconv.FormatInt(live.GetPid(), 10)
	}
	if live.GetProtocol() > 0 {
		protocol = strconv.Itoa(int(live.GetProtocol()))
	}
	// When the answering process does not serve the folder, the part about this computer shows what does.
	serving := programsYes(w, rep.GetServing())
	host := w.T("The icebath program")
	if live.GetEmbedded() {
		host = w.T("A program that embeds icebath")
	}
	var serverWarns []string
	if live.GetUpdatePaused() {
		serverWarns = append(serverWarns, w.T("An icebath update is in progress, so nothing starts until it finishes."))
	}
	if rep.GetWindowsServiceSession() {
		serverWarns = append(serverWarns, w.T("The answering process runs elevated in Windows session 0. A server it starts there refuses your "+
			"account's ordinary programs."))
	}
	parts = append(parts, kit.Part(th, w.T("Server"),
		sheet([]kit.Fact{
			{Name: w.T("State"), Value: serviceState(w, live.GetState()), Tone: serviceTone(live.GetState())},
			{Name: w.T("Version"), Value: serviceBuild(live.GetVersion(), live.GetCommit())},
			{Name: w.T("Address"), Value: live.GetAddress(), Code: true},
			{Name: w.T("Process"), Value: pid},
			{Name: w.T("Runs in"), Value: host},
			{Name: w.T("Serves the folder"), Value: serving},
			{Name: w.T("Supervised by"), Value: live.GetSupervisor()},
			{Name: w.T("Listening since"), Value: since},
			{Name: w.T("Profiles"), Value: strings.Join(live.GetProfiles(), ", ")},
			{Name: w.T("Run ID"), Value: serviceShort(live.GetInstance()), Code: true},
			{Name: w.T("Protocol"), Value: protocol},
		}),
		kit.Items(th, core.ToneWarn, serverWarns...)))

	if working := strings.TrimSpace(rep.GetWorking()); working != "" {
		parts = append(parts, kit.Part(th, w.T("Work in progress"), kit.Quiet(th, working),
			kit.Quiet(th, w.T("Stopping or restarting the server now interrupts this work."))))
	}

	if seen := rep.GetObserved(); seen != nil && rep.GetHere() {
		observedPid, observedProtocol := "", ""
		if seen.GetPid() > 0 {
			observedPid = strconv.FormatInt(seen.GetPid(), 10)
		}
		if seen.GetProtocol() > 0 {
			observedProtocol = strconv.Itoa(int(seen.GetProtocol()))
		}
		// A hosted folder's state says already that a program hosts it.
		embedded := ""
		if seen.GetEmbedded() && seen.GetState() != "hosted" {
			embedded = w.T("A program hosts the folder with a server inside it")
		}
		var seenWarns []string
		if seen.GetOutdated() {
			seenWarns = append(seenWarns, w.T("This server runs a different build from the icebath installed here, so it needs a restart."))
		}
		// The server seen on this computer is often the one that answered. Its version, address and process show above already, so they
		// show here only when they differ.
		version, address := serviceBuild(seen.GetVersion(), seen.GetCommit()), seen.GetAddress()
		instance := serviceShort(seen.GetInstance())
		if seen.GetInstance() != "" && seen.GetInstance() == live.GetInstance() {
			version, address, observedPid, instance, observedProtocol = "", "", "", "", ""
			if serviceBuild(seen.GetVersion(), seen.GetCommit()) != serviceBuild(live.GetVersion(), live.GetCommit()) {
				version = serviceBuild(seen.GetVersion(), seen.GetCommit())
			}
		}
		parts = append(parts, kit.Part(th, w.T("Running on this host"),
			sheet([]kit.Fact{
				{Name: w.T("State"), Value: serviceState(w, seen.GetState()), Tone: serviceTone(seen.GetState())},
				{Name: w.T("Reason"), Value: seen.GetReason(), Code: true},
				{Name: w.T("Detail"), Value: seen.GetDetail()},
				{Name: w.T("Next step"), Value: serviceNext(w, seen.GetAction())},
				{Name: w.T("Host"), Value: embedded},
				{Name: w.T("Version"), Value: version},
				{Name: w.T("Address"), Value: address, Code: true},
				{Name: w.T("Process"), Value: observedPid},
				{Name: w.T("Run ID"), Value: instance, Code: true},
				{Name: w.T("Protocol"), Value: observedProtocol},
			}),
			kit.Items(th, core.ToneWarn, seenWarns...)))
	}

	var parked []string
	for _, profile := range rep.GetParked() {
		parked = append(parked, w.T("%s: %s", profile.GetProfile(), profile.GetWhy()))
	}
	if len(parked) > 0 {
		parts = append(parts, kit.Part(th, w.T("Profiles not served here"), kit.Items(th, core.ToneWarn, parked...)))
	}
	if notes := rep.GetNotes(); len(notes) > 0 {
		parts = append(parts, kit.Part(th, w.T("Notes"), kit.Items(th, core.ToneInfo, notes...)))
	}
	return parts
}

// serviceHaltProps configure the dialog that offers to stop or restart a server that runs work.
type serviceHaltProps struct {
	// again restarts the server, and a false again stops it
	again bool
	// said is the refusal, which says what the stop or restart would interrupt
	said string
	// close closes the dialog
	close func()
	// done hears what stopping or restarting at once did
	done func(*installv1.Outcome)
	// waited hears the restart that waits for the work to finish
	waited func(*updatev1.RestartServerResponse)
}

// serviceHalt shows what stopping or restarting the server would interrupt, and offers to do it at once anyway, or to restart once the
// work finishes.
var serviceHalt = m.Component(func(c *m.Ctx, p serviceHaltProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	mountCtx := viewMountContext(c)
	busy, setBusy := m.UseState(c, "")
	problem, setProblem := m.UseState(c, "")
	now := func() {
		if busy != "" {
			return
		}
		ctx := mountCtx()
		setBusy("now")
		setProblem("")
		go func() {
			conn, err := app.Conn()
			var outcome *installv1.Outcome
			if err == nil {
				service := installv1connect.NewDaemonServiceClient(conn)
				if p.again {
					answer, failed := service.Restart(ctx, &installv1.RestartRequest{Interrupt: true, RequestId: uuid.NewString()})
					outcome, err = answer.GetOutcome(), failed
				} else {
					answer, failed := service.Stop(ctx, &installv1.StopRequest{Interrupt: true})
					outcome, err = answer.GetOutcome(), failed
				}
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil && core.Code(err) != connect.CodeUnavailable {
				setBusy("")
				setProblem(app.Say(err))
				return
			}
			p.close()
			p.done(outcome)
		}()
	}
	wait := func() {
		if busy != "" {
			return
		}
		ctx := mountCtx()
		setBusy("wait")
		setProblem("")
		go func() {
			conn, err := app.Conn()
			var answer *updatev1.RestartServerResponse
			if err == nil {
				answer, err = updatev1connect.NewUpdateServiceClient(conn).RestartServer(ctx, &updatev1.RestartServerRequest{
					How: updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE, RequestId: uuid.NewString()})
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setBusy("")
				setProblem(app.Say(err))
				return
			}
			p.close()
			p.waited(answer)
		}()
	}
	title, about, action := w.T("Stop anyway?"), w.T("Stopping it now interrupts this work. You can also let the work finish and "+
		"stop the server later."), w.T("Stop now")
	if p.again {
		title, about, action = w.T("Restart anyway?"), w.T("Restarting it now interrupts this work. You can also have the server "+
			"restart once the work finishes."), w.T("Restart now")
	}
	rows := []m.Node{
		m.Text(kit.Clean(p.said), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapWord)),
		m.Text(about, m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	buttons := []m.Node{
		m.Button(m.ButtonProps{ID: "service-halt-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, AutoFocus: true, OnClick: p.close}),
	}
	if p.again {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "service-halt-wait", Label: w.T("Restart when it finishes"), Variant: m.ButtonFlat,
			Role: m.RolePrimary, Compact: true, Loading: busy == "wait", OnClick: wait}))
	}
	buttons = append(buttons, m.Button(m.ButtonProps{ID: "service-halt-now", Label: action, Variant: m.ButtonSolid, Role: m.RoleDanger,
		Compact: true, Loading: busy == "now", OnClick: now}))
	return m.Dialog(m.DialogProps{
		Open: true, Title: title, Width: kit.DialogWidth(win.W, 68), Role: m.RoleDanger, OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)}, buttons...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})
