package install

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// runner returns a client for the server's own background services.
func runner(env *kit.Env) runnerv1connect.RunnerServiceClient {
	return runnerv1connect.NewRunnerServiceClient(env.Conn())
}

// useServices follows the background services. The server sends the full list again whenever a service changes. Reload also requests
// the list with a separate call, in case the server's stream is silent.
func useServices(c *state.Ctx) kit.Query[*runnerv1.ServicesResponse] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(*runnerv1.ServicesResponse)) error {
		// If the services cannot be listed, the plain call returns the reason right away. A stream would keep retrying instead.
		listed, err := runner(env).Services(ctx, &runnerv1.ServicesRequest{})
		if err != nil {
			return err
		}
		emit(listed)
		err = env.Client.FollowBackgroundServices(ctx, &runnerv1.ServicesRequest{}, emit, icebath.FollowOptions{}).Wait()
		if ctx.Err() != nil {
			return nil
		}
		return err
	})
}

// row is a table row: a service, or one of its processes.
type row struct {
	service *runnerv1.Service
	unit    *runnerv1.Unit // Nil if the row is the service itself.
}

// key returns the row's unique key.
func (r row) key() string {
	return strings.Join([]string{plain(int64(r.service.GetPid())), r.service.GetName(), r.unit.GetName(), r.unit.GetProfile()}, "/")
}

// title returns the row's display name.
func (r row) title() string {
	if r.unit == nil {
		return kit.Or(r.service.GetTitle(), r.service.GetName())
	}
	name := kit.Or(r.unit.GetTitle(), r.unit.GetName())
	if r.unit.GetProfile() != "" {
		name = kit.T("%s of %s", name, r.unit.GetProfile())
	}
	return name
}

// said describes the row's state and its problem, if any.
func (r row) said() string {
	said, unwell := r.service.GetSaid(), r.service.GetUnwell()
	if s := r.service; r.unit == nil && s.GetUp() && s.GetReady() && !s.GetStopping() && unwell == "" && s.GetSince() != nil {
		// The server's text has the running time, which is only correct at the moment it is sent. The start time stays correct.
		return kit.T("Running since %s", kit.Short(local(s.GetSince())))
	}
	if r.unit != nil {
		said, unwell = r.unit.GetSaid(), r.unit.GetUnwell()
	}
	if unwell == "" || strings.Contains(said, unwell) {
		return said
	}
	if said == "" {
		return unwell
	}
	return strings.TrimRight(said, ".") + ". " + unwell
}

// health returns a word for the row's health and its tone.
func (r row) health() (string, style.Tone) {
	if r.unit == nil {
		switch r.service.GetHealth() {
		case "well":
			return kit.T("Healthy"), style.Success
		case "unwell":
			return kit.T("Unhealthy"), style.Warning
		case "failed":
			return kit.T("Failed"), style.Danger
		case "stopped":
			return kit.T("Stopped"), style.Neutral
		}
		return kit.Humanize(r.service.GetHealth()), style.Neutral
	}
	switch r.unit.GetState() {
	case "running":
		if r.unit.GetUnwell() != "" {
			return kit.T("Unhealthy"), style.Warning
		}
		return kit.T("Running"), style.Success
	case "starting":
		return kit.T("Starting"), style.Warning
	case "waiting":
		return kit.T("Waiting"), style.Warning
	case "failed":
		return kit.T("Failed"), style.Danger
	case "stopped":
		return kit.T("Stopped"), style.Neutral
	}
	return kit.Humanize(r.unit.GetState()), style.Neutral
}

// verbs returns the controls that the server currently allows for the row.
func (r row) verbs() []string {
	if r.unit == nil {
		return r.service.GetVerbs()
	}
	return r.unit.GetVerbs()
}

// process returns the row's process ID.
func (r row) process() string {
	if r.unit != nil {
		return pid(r.unit.GetPid())
	}
	return pid(r.service.GetPid())
}

// rowsOf returns a row for each service, followed by rows for its processes.
func rowsOf(services []*runnerv1.Service) []row {
	var rows []row
	for _, s := range services {
		rows = append(rows, row{service: s})
		for _, u := range s.GetUnits() {
			rows = append(rows, row{service: s, unit: u})
		}
	}
	return rows
}

// servicesStart has the values parsed from the /services argument.
type servicesStart struct {
	name string // Service to select.
	unit string // The service's unit to select.
	pid  int32  // Process that runs the service. Zero means the connected server.
	wait *waiting
}

// parseServices parses the /services argument: a verb with a service, one of its units and a process, or "wait" with its options.
func parseServices(arg string) servicesStart {
	words := strings.Fields(arg)
	if len(words) == 0 {
		return servicesStart{}
	}
	switch strings.ToLower(words[0]) {
	case "list", "ls", "show", "status":
		return servicesStart{}
	case "wait":
		return servicesStart{wait: parseWait(words[1:])}
	case "up", "down", "once", "restart":
		words = words[1:]
	}
	var start servicesStart
	for i, word := range words {
		n, err := strconv.ParseInt(word, 10, 32)
		switch {
		case i == 0:
			start.name = strings.ToLower(word)
		case err == nil:
			start.pid = int32(n)
		default:
			start.unit = word
		}
	}
	return start
}

// find returns the key for the row that matches the argument, or the first row's key if there is no match.
func (s servicesStart) find(rows []row) string {
	for _, r := range rows {
		here := s.pid == 0 && !r.service.GetElsewhere() || s.pid != 0 && r.service.GetPid() == s.pid
		if here && strings.EqualFold(r.service.GetName(), s.name) && r.unit.GetName() == s.unit {
			return r.key()
		}
	}
	if len(rows) > 0 {
		return rows[0].key()
	}
	return ""
}

// servicesView shows the server's own background services.
var servicesView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	start := state.UseMemo(c, func() servicesStart { return parseServices(arg) }, state.On(arg))
	listed := useServices(c)
	services := listed.Value.GetServices()
	// The dialog lists the services, so it opens only after they have loaded.
	opened := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if start.wait != nil && listed.Loaded && !opened.Current {
			opened.Current = true
			askWait(env, services, *start.wait)
		}
		return nil
	}, state.On(listed.Loaded))
	_, _, hasHealth := env.Find("system", "health")
	return kit.Body(kit.BodyProps{
		About: kit.T("The server runs these services on its own, such as the scheduler and the chat apps. " +
			"Each service's processes are listed below it."),
	},
		toolbar([]kit.Action{
			{Label: kit.T("Wait for services"), Key: "w", Disabled: !listed.Loaded, Do: func() {
				askWait(env, services, waiting{until: "ready", limit: waitUsual})
			}},
			{Label: kit.T("icebath health"), Key: "h", Hidden: !hasHealth, Do: func() { env.Open("system", "health") }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		}),
		kit.Load(listed, func(r *runnerv1.ServicesResponse) element.Node {
			rows := rowsOf(r.GetServices())
			return column(
				standingOf(r.GetServices()),
				lead(kit.Table(kit.TableProps[row]{
					Label: kit.T("Services"), Items: rows, Key: row.key, NoSort: true, Selected: state.Default(start.find(rows)),
					Empty: kit.T("The server does not run any services for this profile."),
					Columns: []kit.Column[row]{
						{Title: kit.T("Service"), Width: 26, Text: func(r row) string {
							if r.unit != nil {
								return "  " + r.title()
							}
							return r.title()
						}},
						{Title: kit.T("Health"), Width: 9, Text: func(r row) string { word, _ := r.health(); return word },
							Tone: func(r row) style.Tone { _, tone := r.health(); return tone }},
						{Title: kit.T("State"), Width: style.Fr(1), Quiet: true, Text: row.said},
						{Title: kit.T("Process"), Width: 9, Align: style.End, Quiet: true, Text: row.process},
					},
					OnOpen:  func(r row) { env.Push(r.title(), serviceDetail(r.key())) },
					Actions: func(r row) []kit.Action { return controls(env, r, services) },
				})),
			)
		}),
	)
})

// standingOf summarizes the health of all services in one line.
func standingOf(services []*runnerv1.Service) element.Node {
	bad, tone := 0, style.Warning
	for _, s := range services {
		switch s.GetHealth() {
		case "failed":
			bad, tone = bad+1, style.Danger
		case "unwell":
			bad++
		}
	}
	if len(services) == 0 {
		return nil
	}
	if bad == 0 {
		return kit.Banner(style.Success, kit.T("Every service that should be running is working."))
	}
	return kit.Banner(tone, kit.N(bad, "%d service is not working properly.", "%d services are not working properly.", bad))
}

// controls returns the actions for a service or one of its processes. The server decides which actions are currently available.
func controls(env *kit.Env, r row, all []*runnerv1.Service) []kit.Action {
	var actions []kit.Action
	for _, verb := range r.verbs() {
		a := kit.Action{Run: func(ctx context.Context) error { return control(ctx, env, r, verb, all) }}
		switch verb {
		case "up":
			a.Label, a.Key, a.Primary = kit.T("Start"), "s", true
		case "down":
			a.Label, a.Key, a.Tone = kit.T("Stop"), "x", style.Danger
			a.Confirm = kit.T("Stop %s? It stays stopped in every icebath process on this computer until someone starts it again.", r.title())
			if r.unit != nil {
				a.Confirm = kit.T("Stop %s? This ends its current work.", r.title())
			}
		case "restart":
			a.Label, a.Key, a.Tone = kit.T("Restart"), "t", style.Warning
			a.Confirm = kit.T("Restart %s? This ends its current work.", r.title())
		case "once":
			a.Label, a.Key = kit.T("Run once"), "o"
		default:
			a.Label = kit.Humanize(verb)
		}
		actions = append(actions, a)
	}
	return actions
}

// target returns the process ID for a control request about the row. Zero means the connected server, which controls its own services
// and every unit that it also has. All other requests go to the process that runs the service.
func (r row) target(all []*runnerv1.Service) int32 {
	if !r.service.GetElsewhere() {
		return 0
	}
	if r.unit != nil {
		for _, s := range all {
			if !s.GetElsewhere() && s.GetName() == r.service.GetName() && slices.ContainsFunc(s.GetUnits(), func(u *runnerv1.Unit) bool {
				return u.GetName() == r.unit.GetName() && u.GetProfile() == r.unit.GetProfile()
			}) {
				return 0
			}
		}
	}
	return r.service.GetPid()
}

// control starts, stops or restarts a service or one of its processes and shows the result. Work that continues after the answer
// shows as a task.
func control(ctx context.Context, env *kit.Env, r row, verb string, all []*runnerv1.Service) error {
	answer, err := runner(env).Control(ctx, &runnerv1.ControlRequest{
		Name: r.service.GetName(), Verb: verb, Pid: r.target(all), Unit: r.unit.GetName(), Profile: r.unit.GetProfile(),
		RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	if answer.GetRefusal() != "" {
		env.Show(r.title(), component.Col(component.Props{Gap: 1},
			kit.Banner(style.Warning, answer.GetRefusal()),
			hinted(answer.GetHint()), hinted(answer.GetDone()), bullets(answer.GetNotes())))
		return nil
	}
	if job := answer.GetJob(); job != nil {
		followJob(env, job, r.unit.GetProfile())
		return nil
	}
	said := append([]string{answer.GetDone()}, answer.GetNotes()...)
	if answer.GetDone() == "" {
		said[0] = answer.GetUnit().GetSaid()
	}
	tell(env, r.title(), said...)
	return nil
}

// hinted returns a text node, or nil if said is empty.
func hinted(said string) element.Node {
	if said == "" {
		return nil
	}
	return component.Text(said)
}

// followJob opens a task that shows a service's background job for a profile until the job ends. Closing the task does not stop the
// job.
func followJob(env *kit.Env, job *runnerv1.Job, profile string) {
	env.Task(kit.Task{Title: kit.Or(job.GetTitle(), job.GetOwnerTitle()), Run: func(ctx context.Context, log *kit.Log) error {
		phase := ""
		var last *runnerv1.Job
		request := &runnerv1.JobRequest{Profile: profile, Owner: job.GetOwner(), Id: job.GetId()}
		err := env.Client.FollowJob(ctx, request, func(now *runnerv1.Job) {
			last = now
			if now.GetPhase() != "" && now.GetPhase() != phase {
				phase = now.GetPhase()
				log.Line(phase)
			}
			log.Progress(kit.Or(now.GetDetail(), phase), float64(now.GetDone()), float64(now.GetTotal()))
		}, icebath.FollowOptions{}).Wait()
		if err != nil {
			return err
		}
		switch last.GetState() {
		case "failed":
			return serverSaid(kit.Or(last.GetError(), last.GetDetail(), kit.T("The work failed.")))
		case "cut":
			return serverSaid(kit.T("The server stopped before the work was done."))
		case "stopped", "paused":
			log.Say(style.Warning, kit.Or(last.GetDetail(), kit.T("The work was stopped.")))
		default:
			log.Say(style.Success, kit.Or(last.GetDetail(), kit.T("The work is done.")))
		}
		return nil
	}})
}

// serverSaid is an error with a ready-made sentence for the user, such as the server's explanation for a failure.
type serverSaid string

func (s serverSaid) Error() string { return string(s) }

// serviceDetail is the page for a service or one of its processes. Its argument is the row's key. The page updates when the service
// changes.
var serviceDetail = component.New(func(c *state.Ctx, key string) element.Node {
	env := kit.Use(c)
	return kit.Load(useServices(c), func(r *runnerv1.ServicesResponse) element.Node {
		for _, at := range rowsOf(r.GetServices()) {
			if at.key() != key {
				continue
			}
			about, facts := at.service.GetAbout(), serviceFacts(at.service)
			if at.unit != nil {
				about, facts = kit.T("This process belongs to the service %s.", row{service: at.service}.title()), unitFacts(at.unit)
			}
			word, tone := at.health()
			var units element.Node
			if at.unit == nil && len(at.service.GetUnits()) > 0 {
				units = kit.Section(kit.T("Processes"), kit.Facts(unitLines(at.service.GetUnits())...))
			}
			return kit.Body(kit.BodyProps{About: about},
				toolbar(controls(env, at, r.GetServices())),
				component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Badge(word, tone), component.Text(at.said())),
				scroll(kit.Facts(facts...), units),
			)
		}
		return kit.Empty(kit.T("This service is gone. The icebath process that ran it has ended."))
	})
})

// unitLines describes the state of each process that a service runs.
func unitLines(units []*runnerv1.Unit) []kit.Fact {
	facts := make([]kit.Fact, len(units))
	for i, u := range units {
		at := row{unit: u}
		word, tone := at.health()
		facts[i] = kit.Fact{Label: at.title(), Value: kit.Or(at.said(), word), Tone: tone}
	}
	return facts
}

// unitFacts lists the details for one process that a service runs.
func unitFacts(u *runnerv1.Unit) []kit.Fact {
	return []kit.Fact{
		{Label: kit.T("Name"), Value: u.GetName()},
		{Label: kit.T("Profile"), Value: kit.Or(u.GetProfile(), kit.T("Shared by every profile"))},
		{Label: kit.T("Since"), Value: when(u.GetSince())},
		{Label: kit.T("Process"), Value: pid(u.GetPid())},
		{Label: kit.T("Problem"), Value: u.GetUnwell(), Tone: style.Danger},
	}
}

// serviceFacts lists a service's current state and its history.
func serviceFacts(s *runnerv1.Service) []kit.Fact {
	where := kit.T("This server, process %s", plain(int64(s.GetPid())))
	switch {
	case s.GetElsewhere() && s.GetServer():
		where = kit.T("Another icebath server, process %s", plain(int64(s.GetPid())))
	case s.GetElsewhere():
		where = kit.T("A program with a built-in server, process %s", plain(int64(s.GetPid())))
	}
	wanted := kit.T("It is not needed right now")
	switch {
	case s.GetHeld():
		wanted = kit.T("Someone stopped it, so it stays stopped until it is started again")
	case s.GetWanted() && s.GetOnce():
		wanted = kit.T("It should run once")
	case s.GetWanted():
		wanted = kit.T("It should run")
	}
	state := kit.T("Stopped")
	switch {
	case s.GetStopping() && s.GetLate():
		state = kit.T("Stopping, but past its time limit")
	case s.GetStopping():
		state = kit.T("Stopping")
	case s.GetUp() && s.GetReady():
		state = kit.T("Running and ready")
	case s.GetUp():
		state = kit.T("Running, but not ready")
	}
	facts := []kit.Fact{
		{Label: kit.T("Name"), Value: s.GetName()},
		{Label: kit.T("State"), Value: state},
		{Label: kit.T("Since"), Value: when(s.GetSince())},
		{Label: kit.T("Ready since"), Value: when(s.GetReadySince())},
		{Label: kit.T("Not ready because"), Value: s.GetUnready(), Tone: style.Warning},
		{Label: kit.T("Problem"), Value: s.GetUnwell(), Tone: style.Danger},
		{Label: kit.T("Permanently stopped"), Value: s.GetGone(), Tone: style.Danger},
		{Label: kit.T("Expected"), Value: wanted},
		{Label: kit.T("Runs in"), Value: where},
		{Label: kit.T("Profiles"), Value: strings.Join(s.GetProfiles(), ", ")},
		{Label: kit.T("Next start"), Value: when(s.GetNext())},
		{Label: kit.T("Starts"), Value: kit.Number(s.GetStarts())},
		{Label: kit.T("Crashes"), Value: count(int(s.GetDeaths())), Tone: style.Warning},
		{Label: kit.T("Quick failures in a row"), Value: count(int(s.GetFailing())), Tone: style.Danger},
	}
	if last := s.GetLast(); last != nil {
		facts = append(facts, kit.Fact{Label: kit.T("Last run"), Value: strings.TrimSpace(kit.T("%s %s after %s. %s",
			runEnd(last.GetKind()), ago(last.GetAt()), kit.Span(last.GetRan().AsDuration()), last.GetCause()))})
	}
	if s.GetLimit().AsDuration() > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Time to stop"), Value: kit.Span(s.GetLimit().AsDuration())})
	}
	return facts
}

// runEnd describes how a service's run ended.
func runEnd(kind string) string {
	switch kind {
	case "stopped":
		return kit.T("Stopped")
	case "returned":
		return kit.T("Ended on its own")
	case "failed":
		return kit.T("Failed")
	case "panicked":
		return kit.T("Crashed")
	case "down":
		return kit.T("Ended with its server")
	}
	return kit.Humanize(kind)
}
