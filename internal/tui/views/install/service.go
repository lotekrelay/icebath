package install

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1/installv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// daemon returns a client for managing the background service on the server's computer.
func daemon(env *kit.Env) installv1connect.DaemonServiceClient {
	return installv1connect.NewDaemonServiceClient(env.Conn())
}

// serviceView is the background service view. The argument "tickets" opens the tab for tickets, and every other /service argument
// opens the first tab.
var serviceView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	doing, setDoing := state.UseState(c, "")
	report := kit.UseQuery(c, func(ctx context.Context) (*installv1.ReportResponse, error) {
		return daemon(env).Report(ctx, &installv1.ReportRequest{})
	})
	start := ""
	if word, _, _ := strings.Cut(strings.TrimSpace(arg), " "); strings.HasPrefix(strings.ToLower(word), "ticket") {
		start = "tickets"
	}
	keeper := &serviceKeeper{env: env, setDoing: setDoing, reload: report.Reload}
	return kit.Body(kit.BodyProps{
		About: kit.T("A background service keeps this settings folder's icebath server running, even while no client is open."),
	},
		toolbar(keeper.actions(report.Value, doing != "")),
		working(doing),
		kit.Load(report, func(r *installv1.ReportResponse) element.Node {
			return kit.Tabs(start,
				kit.Tab{ID: "service", Label: kit.T("Service"), Content: serviceReport(r)},
				kit.Tab{ID: "server", Label: kit.T("Server"), Content: serverReport(r)},
				kit.Tab{ID: "tickets", Label: kit.T("Tickets"), Content: ticketsTab(r.GetRuntime().GetProfiles())},
			)
		}),
	)
})

// serviceKeeper makes changes to the background service.
type serviceKeeper struct {
	env      *kit.Env
	setDoing func(string)
	reload   func()
}

// actions returns the actions available in the background service's current state. All changes are disabled while another change is
// running.
func (k *serviceKeeper) actions(r *installv1.ReportResponse, busy bool) []kit.Action {
	unit := r.GetUnit()
	installed := unit != nil
	install := kit.T("Install")
	if installed {
		install = kit.T("Reinstall")
	}
	runs := unit.GetState() == "running" || unit.GetState() == "starting"
	return []kit.Action{
		{Label: install, Key: "i", Primary: r != nil && !installed, Disabled: busy, Do: k.install},
		{Label: kit.T("Start"), Key: "s", Primary: installed && !runs, Disabled: busy, Run: func(ctx context.Context) error {
			return k.change(kit.T("Start"), kit.T("Starting the service"), func() (*installv1.Outcome, error) {
				answer, err := daemon(k.env).Start(ctx, &installv1.StartRequest{})
				return answer.GetOutcome(), err
			})
		}},
		{Label: kit.T("Restart"), Key: "t", Tone: style.Warning, Disabled: busy,
			Confirm: kit.T("Restart the background service? Every client loses its connection until the server is back."),
			Run:     func(ctx context.Context) error { return k.restart(ctx, false) }},
		{Label: kit.T("Stop"), Key: "x", Tone: style.Danger, Disabled: busy,
			Confirm: kit.T("Stop the background service? Scheduled jobs and chat apps stop with it until the server runs again."),
			Run:     func(ctx context.Context) error { return k.stop(ctx, false) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Disabled: busy,
			Confirm: kit.T("Stop the background service and remove its definition? The server then runs only while a program runs it. " +
				"Settings and sessions stay."),
			Run: func(ctx context.Context) error {
				return k.change(kit.T("Remove"), kit.T("Removing the service"), func() (*installv1.Outcome, error) {
					answer, err := daemon(k.env).Remove(ctx, &installv1.RemoveRequest{RequestId: uuid.NewString()})
					return answer.GetOutcome(), err
				})
			}},
		{Label: kit.T("Reload"), Key: "r", Do: k.reload},
	}
}

// change makes a change, shows the server's answer and reloads the report.
func (k *serviceKeeper) change(title, doing string, call func() (*installv1.Outcome, error)) error {
	k.setDoing(doing)
	outcome, err := call()
	k.setDoing("")
	k.reload()
	if err != nil {
		return err
	}
	tell(k.env, title, outcome.GetLines()...)
	return nil
}

// install asks how to install the service.
func (k *serviceKeeper) install() {
	k.env.Ask(kit.T("Install the background service"), kit.FormProps{
		Message: &installv1.InstallRequest{Start: true}, Yes: kit.T("Install"), Tone: style.Primary,
		Labels: map[string]string{
			"start": kit.T("Start it right away"), "boot": kit.T("Keep it running while no one is signed in"),
			"manual": kit.T("Start it only when asked"),
		},
		Hints: map[string]string{
			"boot":   kit.T("Only if the service manager allows it."),
			"manual": kit.T("The service stays off at sign-in and when the computer starts. This overrides the switch above."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			return k.change(kit.T("Install"), kit.T("Installing the service"), func() (*installv1.Outcome, error) {
				answer, err := daemon(k.env).Install(ctx, m.(*installv1.InstallRequest))
				return answer.GetOutcome(), err
			})
		},
	})
}

// stop stops the service. If the server refuses because it is busy, stop asks the user whether to interrupt the work.
func (k *serviceKeeper) stop(ctx context.Context, interrupt bool) error {
	err := k.change(kit.T("Stop"), kit.T("Stopping the service"), func() (*installv1.Outcome, error) {
		answer, err := daemon(k.env).Stop(ctx, &installv1.StopRequest{Interrupt: interrupt})
		return answer.GetOutcome(), err
	})
	return k.interrupts(ctx, err, interrupt, kit.T("Stop anyway"), k.stop)
}

// restart restarts the service. Like stop, it asks before it interrupts work.
func (k *serviceKeeper) restart(ctx context.Context, interrupt bool) error {
	err := k.change(kit.T("Restart"), kit.T("Restarting the service"), func() (*installv1.Outcome, error) {
		answer, err := daemon(k.env).Restart(ctx, &installv1.RestartRequest{Interrupt: interrupt, RequestId: uuid.NewString()})
		return answer.GetOutcome(), err
	})
	return k.interrupts(ctx, err, interrupt, kit.T("Restart anyway"), k.restart)
}

// interrupts handles a change that the server refused because it is busy: it asks whether to interrupt the work, and then calls again
// to repeat the change. It returns err for any other refusal.
func (k *serviceKeeper) interrupts(ctx context.Context, err error, interrupted bool, yes string,
	again func(ctx context.Context, interrupt bool) error) error {
	refusal, refused := icebath.RefusalOf(err)
	if !refused || interrupted || refusal.Code != connect.CodeFailedPrecondition {
		return err
	}
	// The refusal does not have a specific code for this, but the report shows whether the server is busy.
	if r, failed := daemon(k.env).Report(ctx, &installv1.ReportRequest{}); failed != nil || r.GetWorking() == "" {
		return err
	}
	k.env.Confirm(kit.Confirmation{
		Title: yes, Tone: style.Danger, Yes: yes, No: kit.T("Let the work finish"), Body: kit.Said(err),
		Run: func(ctx context.Context) error { return again(ctx, true) },
	})
	return nil
}

// serviceReport shows the installed service, or the service manager that an install would use.
func serviceReport(r *installv1.ReportResponse) element.Node {
	unit := r.GetUnit()
	words, tone := unitState(unit.GetState())
	said := kit.T("No background service is installed. The server runs only while a program runs it.")
	switch {
	case unit == nil:
		tone = style.Warning
	default:
		said = kit.T("%s: %s.", kit.Language().Capital(unit.GetSaid()), words)
	}
	managed := ""
	if r.GetManagedBy() != "" {
		managed = kit.T("%s manages icebath on this computer, so use it to install, change or remove the service.", r.GetManagedBy())
	}
	elsewhere := ""
	if !r.GetHere() {
		elsewhere = kit.T("This is about the server's computer, not about yours. You can change the service only from there.")
	}
	facts := []kit.Fact{
		{Label: kit.T("Starts"), Value: unitStarts(unit)},
		{Label: kit.T("Definition"), Value: unit.GetFile()},
		{Label: kit.T("Program"), Value: unit.GetProgram()},
		{Label: kit.T("Arguments"), Value: strings.Join(unit.GetArguments(), " "), Tone: style.Warning,
			Hint: kit.T("icebath does not take arguments. Reinstall the service to remove them.")},
		{Label: kit.T("Account"), Value: unit.GetAccount()},
		{Label: kit.T("Service manager"), Value: manager(kit.Or(unit.GetKind(), r.GetBackend()))},
		{Label: kit.T("Scope"), Value: unit.GetScope()},
	}
	if unit != nil && !unit.GetOwned() {
		facts = append(facts, kit.Fact{Label: kit.T("Written by"), Tone: style.Warning,
			Value: kit.T("Someone else. icebath does not change it.")})
	}
	if unit.GetStale() {
		facts = append(facts, kit.Fact{Label: kit.T("Outdated"), Tone: style.Warning,
			Value: kit.T("The definition starts a different program instead of the connected icebath. Reinstall the service to correct it.")})
	}
	if r.GetWindowsServiceSession() {
		facts = append(facts, kit.Fact{Label: kit.T("Windows session"),
			Value: kit.T("The server runs elevated in session 0, where it refuses the account's ordinary programs.")})
	}
	return scroll(
		banner(tone, said),
		banner(style.Warning, r.GetUnavailable()),
		banner(style.Danger, r.GetRefusal()),
		banner(style.Primary, managed),
		banner(style.Primary, elsewhere),
		kit.Facts(facts...),
		section(kit.T("Notes"), bullets(r.GetNotes())),
	)
}

// serverReport shows the server that answers this window, and the server that a client on the same computer finds for the settings
// folder.
func serverReport(r *installv1.ReportResponse) element.Node {
	run, seen := r.GetRuntime(), r.GetObserved()
	words, tone := serverState(run.GetState())
	host := kit.T("The icebath program")
	if run.GetEmbedded() {
		host = kit.T("A program with a built-in server, such as this client")
	}
	serves := kit.T("This server serves the settings folder.")
	if !r.GetServing() {
		serves = kit.T("The settings folder has no server right now. This server only answers its own clients.")
		switch seen.GetState() {
		case "", "absent":
		case "hosted":
			serves = kit.T("Another program serves the settings folder.")
		default:
			serves = kit.T("Another icebath server serves the settings folder.")
		}
	}
	paused := ""
	if run.GetUpdatePaused() {
		paused = kit.T("This installation is being updated, so nothing starts until the update is done.")
	}
	outdated := ""
	if seen.GetOutdated() {
		outdated = kit.T("The settings folder's server runs a different build than this icebath. Restart it to finish the update.")
	}
	parked := make([]string, len(r.GetParked()))
	for i, p := range r.GetParked() {
		parked[i] = p.GetProfile() + ": " + p.GetWhy()
	}
	seenWords, seenTone := serverState(seen.GetState())
	return scroll(
		banner(style.Warning, paused),
		banner(style.Warning, outdated),
		kit.Section(kit.T("Connected server"), kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: words, Tone: tone},
			kit.Fact{Label: kit.T("Settings folder"), Value: serves},
			kit.Fact{Label: kit.T("Current work"), Value: kit.Or(r.GetWorking(), kit.T("None"))},
			kit.Fact{Label: kit.T("Runs in"), Value: host},
			kit.Fact{Label: kit.T("Address"), Value: run.GetAddress()},
			kit.Fact{Label: kit.T("Since"), Value: when(run.GetSince())},
			kit.Fact{Label: kit.T("Version"), Value: version(run.GetVersion(), run.GetCommit())},
			kit.Fact{Label: kit.T("Process"), Value: pid(run.GetPid())},
			kit.Fact{Label: kit.T("Kept running by"), Value: manager(run.GetSupervisor())},
			kit.Fact{Label: kit.T("Profiles"), Value: strings.Join(run.GetProfiles(), ", ")},
			kit.Fact{Label: kit.T("Run ID"), Value: run.GetInstance(), Hint: kit.T("The server gets a new random ID each time it starts.")},
			kit.Fact{Label: kit.T("Protocol"), Value: pid(run.GetProtocol())},
		)),
		section(kit.T("Profiles without a server"), bullets(parked)),
		kit.Section(kit.T("Seen by a client on the server's computer"), kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: seenWords, Tone: seenTone},
			kit.Fact{Label: kit.T("Details"), Value: seen.GetDetail()},
			kit.Fact{Label: kit.T("Reason"), Value: kit.Humanize(seen.GetReason()), Tone: style.Warning},
			kit.Fact{Label: kit.T("Next step"), Value: clientStep(seen.GetAction())},
			kit.Fact{Label: kit.T("Address"), Value: seen.GetAddress()},
			kit.Fact{Label: kit.T("Version"), Value: version(seen.GetVersion(), seen.GetCommit())},
			kit.Fact{Label: kit.T("Process"), Value: pid(seen.GetPid())},
			kit.Fact{Label: kit.T("Inside a program"), Value: yes(seen.GetEmbedded())},
			kit.Fact{Label: kit.T("Run ID"), Value: seen.GetInstance()},
			kit.Fact{Label: kit.T("Protocol"), Value: pid(seen.GetProtocol())},
		)),
	)
}

// unitState describes the state of an operating system service.
func unitState(name string) (string, style.Tone) {
	switch name {
	case "running":
		return kit.T("running"), style.Success
	case "starting":
		return kit.T("starting"), style.Warning
	case "stopping":
		return kit.T("stopping"), style.Warning
	case "failed":
		return kit.T("failed"), style.Danger
	case "stopped":
		return kit.T("stopped"), style.Warning
	}
	return kit.Humanize(name), style.Neutral
}

// unitStarts describes when the service manager starts a service.
func unitStarts(unit *installv1.Unit) string {
	switch {
	case unit == nil:
		return ""
	case unit.GetManual():
		return kit.T("Only when asked")
	case unit.GetEnabled() && unit.GetLingers():
		return kit.T("Automatically, and it keeps running while no one is signed in")
	case unit.GetEnabled():
		return kit.T("Automatically at sign-in")
	}
	return kit.T("Not automatically, because it is turned off")
}

// serverState describes a server's state, reported by the server itself or by a client that looks for it.
func serverState(name string) (string, style.Tone) {
	switch name {
	case "ready":
		return kit.T("Ready"), style.Success
	case "hosted":
		return kit.T("Ready, inside another program"), style.Success
	case "starting":
		return kit.T("Starting"), style.Warning
	case "draining":
		return kit.T("Stopping"), style.Warning
	case "absent":
		return kit.T("No server"), style.Neutral
	case "incompatible":
		return kit.T("Incompatible version"), style.Danger
	case "inaccessible":
		return kit.T("Cannot be reached"), style.Danger
	case "conflict":
		return kit.T("Something else is running in its place"), style.Danger
	}
	return kit.Humanize(name), style.Neutral
}

// clientStep describes a client's next step after it looks for the settings folder's server.
func clientStep(action string) string {
	switch action {
	case "attach":
		return kit.T("It connects.")
	case "wait-owner":
		return kit.T("It waits for the program that is using the folder.")
	case "wait-update":
		return kit.T("It waits for the update to finish.")
	case "wait-service":
		return kit.T("It waits for the service to start.")
	case "start-service":
		return kit.T("It starts the service.")
	case "serve-here":
		return kit.T("It runs its own server.")
	case "replace-owner":
		return kit.T("It replaces the older server.")
	case "reject-version":
		return kit.T("It stops because the versions are not compatible.")
	case "reject-access":
		return kit.T("It stops because it does not have access.")
	case "reject-conflict":
		return kit.T("It stops because something else answers.")
	}
	return kit.Humanize(action)
}

// manager returns a service manager's name.
func manager(kind string) string {
	switch kind {
	case "systemd", "launchd", "runit", "s6":
		return kind
	case "task":
		return kit.T("Task Scheduler")
	case "service":
		return kit.T("Windows services")
	}
	return kit.Humanize(kind)
}

// version returns a version name with the first characters of its commit.
func version(name, commit string) string {
	if len(commit) > 10 {
		commit = commit[:10]
	}
	if name == "" || commit == "" || strings.Contains(name, commit) {
		return kit.Or(name, commit)
	}
	return kit.T("%s, commit %s", name, commit)
}
