package connection

import (
	"cmp"
	"context"
	"crypto/rand"
	"strconv"
	"strings"
	"time"

	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1/installv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// serviceEvery is how often the page asks the service manager again.
const serviceEvery = 15 * time.Second

// change is a change of the installed service. working is what the server was running when the person was asked, which they agreed to
// interrupt.
type change struct{ verb, working string }

// starts says when an installed service runs.
type starts string

const (
	atSignIn starts = "sign-in"
	atBoot   starts = "boot"
	byHand   starts = "manual"
)

// installing is what the person chose for an install.
type installing struct {
	when starts
	now  bool
}

// servicePart shows the background service that keeps the server running, in the server's words, and changes it.
var servicePart = component.View(func(c *state.Ctx) element.Node {
	words, here := link.Words(c), state.Use(c, state.Use(c, link.Current).Server())
	open, setOpen := state.UseState(c, false)
	report := link.Load(c, func(ctx context.Context, conn link.Conn) (*installv1.ReportResponse, error) {
		return installv1connect.NewDaemonServiceClient(conn).Report(ctx, &installv1.ReportRequest{})
	})
	state.UseInterval(c, serviceEvery, report.Reload)
	now, _ := report.Value()
	act := link.Do(c, link.Act[change]{Name: "Change the service", Inline: true, Done: func(change, link.Outcome) { report.Reload() },
		Ask:  func(p change) *link.Question { return p.question(now) },
		Call: func(ctx context.Context, conn link.Conn, p change) (link.Outcome, error) { return p.run(ctx, conn) }})

	var bar []ui.Command
	do := func(label, key, verb string) {
		bar = append(bar, ui.Do(label, key, act, change{verb, now.GetWorking()}))
	}
	if now.GetHere() {
		if now.GetUnit() == nil && now.GetAvailable() && now.GetManagedBy() == "" {
			bar = append(bar, ui.Can("Install the service", "i", func() { setOpen(true) }))
		}
		if unit := now.GetUnit(); unit != nil {
			switch unit.GetState() {
			case "running", "starting":
				do("Restart it", "r", "restart")
				do("Stop it", "x", "stop")
			default:
				do("Start it", "s", "start")
			}
			if unit.GetOwned() && now.GetManagedBy() == "" {
				bar = append(bar, ui.Can("Install it again", "i", func() { setOpen(true) }))
				do("Remove it", "d", "remove")
			}
		}
	}
	bar = append(bar, ui.Can("Look again", "l", report.Reload))
	var busy element.Node
	if act.Pending() {
		busy = component.Spinner(component.SpinnerProps{Label: "The service manager is working. This can take half a minute."})
	}
	if report.Phase() == link.Loading {
		return component.Spinner(component.SpinnerProps{Label: "Asking the service manager"})
	}
	return element.Fragment(
		sheet("Service", bar, busy, ui.Outcome(act), ui.Show(report, func(r *installv1.ReportResponse) element.Node { return serviceSheet(words, here, r) })),
		ui.Dialog(component.DialogProps{Title: "Install the background service", Width: style.Clamp(40, style.Full-6, 76), Open: state.Bind(open, setOpen)},
			installForm(installProps{done: func() { setOpen(false); report.Reload() }})))
})

// question asks before a change that ends something.
func (p change) question(now *installv1.ReportResponse) *link.Question {
	said := cmp.Or(now.GetUnit().GetSaid(), "the service")
	runs := now.GetRuntime().GetSupervisor() != ""
	ends := ""
	if runs {
		ends = "This window works on that server and loses it. It connects again once a server answers."
	}
	work := p.working
	if work == "" {
		work = "The server is running nothing now."
	}
	switch p.verb {
	case "stop":
		return &link.Question{Title: "Stop the background service?", Text: paragraphs("This stops "+said+".", work, ends), Yes: "Stop it", Danger: true}
	case "restart":
		return &link.Question{Title: "Restart the background service?", Text: paragraphs("This stops "+said+" and starts it again.", work, ends), Yes: "Restart it", Danger: p.working != ""}
	case "remove":
		return &link.Question{Title: "Remove the background service?", Text: paragraphs("This stops "+said+" and removes the definition icebath wrote. Your chats and settings stay.", work, ends), Yes: "Remove it", Danger: true}
	}
	return nil
}

// run makes the change. Work the person agreed to interrupt is interrupted, and the server refuses to interrupt work that started since.
func (p change) run(ctx context.Context, conn link.Conn) (link.Outcome, error) {
	daemon := installv1connect.NewDaemonServiceClient(conn)
	var done interface{ GetOutcome() *installv1.Outcome }
	var err error
	switch p.verb {
	case "start":
		done, err = daemon.Start(ctx, &installv1.StartRequest{})
	case "stop":
		done, err = daemon.Stop(ctx, &installv1.StopRequest{Interrupt: p.working != ""})
	case "restart":
		done, err = daemon.Restart(ctx, &installv1.RestartRequest{Interrupt: p.working != "", RequestId: rand.Text()})
	case "remove":
		done, err = daemon.Remove(ctx, &installv1.RemoveRequest{RequestId: rand.Text()})
	}
	if err != nil {
		return link.Outcome{}, err
	}
	out := link.Did(strings.Join(done.GetOutcome().GetLines(), "\n"))
	if state := done.GetOutcome().GetUnit().GetState(); p.verb == "start" && state != "running" || p.verb == "restart" && state == "starting" {
		out.Tone = link.Warned // The service manager took the request, and no server came up while the server waited for one.
	}
	return out, nil
}

type installProps struct{ done func() }

// installForm asks when the service runs. It stays open and shows why when the server refuses.
var installForm = component.New(func(c *state.Ctx, p installProps) element.Node {
	l := state.Use(c, link.Current)
	install := link.Do(c, link.Act[installing]{Name: "Install the service", Done: func(_ installing, out link.Outcome) {
		p.done()
		l.Tell(link.Notice{Tone: link.Good, Title: "Service installed", Body: out.Text()})
	}, Call: func(ctx context.Context, conn link.Conn, i installing) (link.Outcome, error) {
		done, err := installv1connect.NewDaemonServiceClient(conn).Install(ctx, &installv1.InstallRequest{Start: i.now, Boot: i.when == atBoot, Manual: i.when == byHand})
		return link.Did(strings.Join(done.GetOutcome().GetLines(), "\n")), err
	}})
	return component.Form(component.FormProps[installing]{Value: state.Default(installing{when: atSignIn, now: true}), Action: install.Submit,
		Render: func(i state.Binding[installing]) element.Node {
			return component.Col(component.Props{Gap: 1},
				ui.Quiet("The service keeps the icebath server running for this settings folder, so chats, schedules and chat apps go on when no window is open.", ui.Prose),
				component.RadioGroup(component.RadioGroupProps[starts]{Label: "When it runs", AutoFocus: true, Value: i.Field(func(i *installing) *starts { return &i.when }),
					Options: []component.Choice[starts]{
						{Value: atSignIn, Label: "From sign-in on"},
						{Value: atBoot, Label: "Also while nobody is signed in"},
						{Value: byHand, Label: "Only when I start it"}}}),
				component.Checkbox(component.ToggleProps{Label: "Start it right away", Value: i.Field(func(i *installing) *bool { return &i.now })}),
				component.Button(component.ButtonProps{Label: "Install", Submit: true, AlignSelf: style.Start}))
		}})
})

// serviceSheet shows the report: the service first, then the server that answers, then what a client on that computer finds.
func serviceSheet(words *lang.Language, here link.Server, r *installv1.ReportResponse) element.Node {
	var top []element.Node
	if r.GetRefusal() != "" {
		top = append(top, ui.Status(ui.Failed, r.GetRefusal()))
	}
	if !r.GetHere() {
		top = append(top, ui.Status(ui.Attention, "This is the service of the computer that runs the server at "+here.Name()+". Only an icebath client on that computer changes it."))
	}
	if r.GetRuntime().GetUpdatePaused() {
		top = append(top, ui.Status(ui.Working, "An update is in progress, and nothing starts until it is over."))
	}
	if r.GetWindowsServiceSession() {
		top = append(top, ui.Status(ui.Attention, "The server runs elevated in the Windows service session, where it refuses the ordinary programs of the account."))
	}
	parts := append(top, group("Background service", ui.Sheet(unitFacts(words, r)...)))
	if len(r.GetNotes()) > 0 {
		notes := make([]element.Node, len(r.GetNotes()))
		for i, note := range r.GetNotes() {
			notes[i] = component.Text(note, ui.Prose)
		}
		parts = append(parts, group("Good to know", notes...))
	}
	parts = append(parts, group("The server that answers", ui.Sheet(runtimeFacts(words, r)...)))
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

func unitFacts(words *lang.Language, r *installv1.ReportResponse) []ui.Fact {
	unit := r.GetUnit()
	if unit == nil {
		f := ui.Fact{Label: "Service", Value: "Not installed", State: ui.Off}
		switch {
		case r.GetManagedBy() != "":
			f.Notes = []string{r.GetManagedBy() + " manages the icebath service of this computer. Change it there."}
		case !r.GetAvailable():
			f.Notes = []string{r.GetUnavailable()}
		default:
			f.Notes = []string{"An install uses " + r.GetBackend() + "."}
		}
		return []ui.Fact{f}
	}
	at := map[string]ui.State{"running": ui.Good, "starting": ui.Working, "stopping": ui.Working, "stopped": ui.Off, "failed": ui.Failed}[unit.GetState()]
	when := "Only when started"
	switch {
	case unit.GetEnabled() && unit.GetLingers():
		when = "By itself, also while nobody is signed in"
	case unit.GetEnabled():
		when = "By itself at sign-in"
	}
	facts := []ui.Fact{{Label: "Service", Value: words.Capital(unit.GetState()), State: at, Notes: []string{words.Capital(unit.GetSaid())}}, {Label: "Starts", Value: when},
		{Label: "Program", Value: strings.Join(append([]string{unit.GetProgram()}, unit.GetArguments()...), " ")}}
	if unit.GetStale() {
		facts[2].State = ui.Attention
	}
	if unit.GetFile() != "" {
		facts = append(facts, ui.Fact{Label: "Definition", Value: unit.GetFile()})
	}
	if !unit.GetOwned() {
		facts = append(facts, ui.Fact{Label: "Written by", Value: cmp.Or(r.GetManagedBy(), "Somebody else"), Notes: []string{"icebath did not write it, so it does not change or remove it."}})
	}
	if unit.GetAccount() != "" {
		facts = append(facts, ui.Fact{Label: "Runs as", Value: unit.GetAccount()})
	}
	return facts
}

func runtimeFacts(words *lang.Language, r *installv1.ReportResponse) []ui.Fact {
	run := r.GetRuntime()
	how := "Started by " + run.GetSupervisor()
	switch {
	case run.GetEmbedded():
		how = "Inside a program, and it stops with it"
	case run.GetSupervisor() == "":
		how = "Started by hand"
	}
	server := ui.Fact{Label: "Server", Value: words.Capital(run.GetState()), State: map[string]ui.State{"ready": ui.Good, "starting": ui.Working, "draining": ui.Attention}[run.GetState()],
		Notes: []string{"Process " + strconv.FormatInt(run.GetPid(), 10)}}
	if run.GetEmbedded() && run.GetAddress() == "" {
		server.Value, server.State = "Serves this program alone", ui.Good // It listens nowhere, so it never says it is ready.
	}
	facts := []ui.Fact{server, {Label: "How it runs", Value: how}, {Label: "Listens at", Value: cmp.Or(run.GetAddress(), "No address")}}
	if run.GetSince() != nil {
		facts = append(facts, ui.Fact{Label: "Since", Value: words.When(run.GetSince().AsTime().Local())})
	}
	if len(run.GetProfiles()) > 0 {
		facts = append(facts, ui.Fact{Label: "Profiles", Value: strings.Join(run.GetProfiles(), ", ")})
	}
	facts = append(facts, ui.Fact{Label: "Running now", Value: cmp.Or(r.GetWorking(), "Nothing it reports")})
	for _, parked := range r.GetParked() {
		facts = append(facts, ui.Fact{Label: "Not served", Value: parked.GetProfile(), State: ui.Attention, Notes: []string{parked.GetWhy()}})
	}
	if seen := r.GetObserved(); !r.GetServing() || seen.GetDetail() != "" || seen.GetOutdated() {
		f := ui.Fact{Label: "Other clients find", Value: cmp.Or(map[string]string{"absent": "No server for this settings folder", "hosted": "A program that hosts this settings folder", "ready": "A server that is ready",
			"starting": "A server that is starting", "draining": "A server that is stopping", "incompatible": "A server of another version", "inaccessible": "A server they cannot reach", "conflict": "Something else in its place"}[seen.GetState()], seen.GetState())}
		if seen.GetState() != "absent" && seen.GetState() != "hosted" && seen.GetState() != "ready" {
			f.State = ui.Attention
		}
		if seen.GetAddress() != "" {
			f.Notes = append(f.Notes, "At "+seen.GetAddress()+", process "+strconv.FormatInt(seen.GetPid(), 10))
		}
		if seen.GetDetail() != "" {
			f.Notes = append(f.Notes, seen.GetDetail())
		}
		if seen.GetOutdated() {
			f.State, f.Notes = ui.Attention, append(f.Notes, "It runs another build than this icebath and needs a restart.")
		}
		facts = append(facts, f)
	}
	return facts
}
