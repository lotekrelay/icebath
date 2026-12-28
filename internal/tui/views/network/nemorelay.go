package network

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	nemorelayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1/nemorelayv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// NeMo Relay's names on the server.
const (
	nemoService = "nemo-relay"     // The name of both the background service and the runtime's Python set
	nemoUnit    = "runtime"        // The service unit that runs for a profile
	nemoOff     = "nemo_relay.off" // The setting that lists the profile's disabled plugins
)

// The NeMo Relay view's tabs.
const (
	tabStatus   = "status"
	tabPlugins  = "plugins"
	tabActivity = "activity"
)

// nemoPlace is the parsed view argument.
type nemoPlace struct {
	tab    string
	plugin string // Plugin to select
	log    bool   // Whether to open the log
}

// parseNemo parses the /nemorelay argument: a verb and its operands, or a plugin name.
func parseNemo(arg string) nemoPlace {
	verb, rest := split(arg)
	switch verb {
	case "", "help", "status", "show", "on", "off", "restart", "reinstall":
		return nemoPlace{tab: tabStatus}
	case "log":
		return nemoPlace{tab: tabStatus, log: true}
	case "activity":
		return nemoPlace{tab: tabActivity}
	case "plugins", "keep", "run":
		return nemoPlace{tab: tabPlugins, plugin: word(rest, 0)}
	}
	return nemoPlace{tab: tabPlugins, plugin: word(strings.Fields(arg), 0)}
}

// nemo returns the client for the server's NeMo Relay service.
func nemo(env *kit.Env) nemorelayv1connect.NemoRelayServiceClient {
	return nemorelayv1connect.NewNemoRelayServiceClient(env.Conn())
}

// useNemo follows NeMo Relay's status. It also returns a function that fetches the status right away.
func useNemo(c *state.Ctx) (kit.Query[*nemorelayv1.StatusResponse], func(ctx context.Context) error) {
	env := kit.Use(c)
	live := kit.UseFollow(c, func(ctx context.Context, each func(*nemorelayv1.StatusResponse)) *icebath.Follower {
		return env.Client.FollowNemoRelay(ctx, &nemorelayv1.ProfileRequest{}, each, icebath.FollowOptions{}).Follower
	})
	return useAsked(c, live, func(ctx context.Context) (*nemorelayv1.StatusResponse, error) {
		return nemo(env).Status(ctx, &nemorelayv1.ProfileRequest{})
	})
}

// nemoView shows NeMo Relay: its runtime's status, its plugins and their activity.
var nemoView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	place := state.UseMemo(c, func() nemoPlace { return parseNemo(arg) }, state.OnMount)
	relay, refresh := useNemo(c)
	now := relay.Value.GetStanding()
	once(c, relay.Loaded, func() {
		if place.log {
			env.Open("logs", now.GetLog())
		}
	})
	return kit.Body(kit.BodyProps{
		About: kit.T("NeMo Relay runs plugins on this profile's prompts, replies and tool calls."),
		Actions: []kit.Action{
			nemoSwitch(env, now),
			{Label: kit.T("Restart"), Key: "s", Disabled: !now.GetOn(), Run: func(ctx context.Context) error { return restartNemo(ctx, env) }},
			{Label: kit.T("Reinstall"), Key: "i", Hidden: now == nil || now.GetInstalled() == "absent" || now.GetInstalled() == "unsupported",
				Confirm: kit.T("Reinstall the NeMo Relay runtime? The runtime is downloaded again and stops until the installation is done."),
				Do:      func() { reinstallNemo(env) }},
			{Label: kit.T("Log"), Key: "l", Disabled: now.GetLog() == "", Do: func() { env.Open("logs", now.GetLog()) }},
			{Label: kit.T("Settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, "nemo_relay") }},
			{Label: kit.T("Reload"), Key: "r", Run: refresh},
		},
	}, kit.Load(relay, func(r *nemorelayv1.StatusResponse) element.Node {
		s := r.GetStanding()
		return column(
			nemoStanding(s),
			kit.Tabs(place.tab,
				kit.Tab{ID: tabStatus, Label: kit.T("Status"), Content: nemoStatus(s)},
				kit.Tab{ID: tabPlugins, Label: kit.T("Plugins"), Badge: count(len(s.GetPlugins())),
					Content: nemoPlugins(nemoPluginsProps{standing: s, start: place.plugin})},
				kit.Tab{ID: tabActivity, Label: kit.T("Activity"), Badge: count(len(s.GetFailures())), Content: nemoActivity(s)},
			),
		)
	}))
})

// markTone returns the tone for a server mark.
func markTone(mark statusv1.Mark) style.Tone {
	switch mark {
	case statusv1.Mark_MARK_GOOD:
		return style.Success
	case statusv1.Mark_MARK_WARN:
		return style.Warning
	case statusv1.Mark_MARK_BAD:
		return style.Danger
	case statusv1.Mark_MARK_OFF:
		return style.Neutral
	}
	return style.Primary
}

// nemoStanding shows NeMo Relay's status, the reason for it, and what a restart would change.
func nemoStanding(s *nemorelayv1.Standing) element.Node {
	said := kit.T("NeMo Relay: %s", s.GetHeadline())
	if why := s.GetWhy(); why != "" {
		said += ". " + why
	}
	var restart, next element.Node
	if s.GetRestartNeeded() {
		restart = kit.Banner(style.Warning, s.GetRestartSaid())
	}
	if s.GetNextStart() != nil {
		next = kit.Quiet(kit.T("The runtime restarts at %s.", kit.Short(at(s.GetNextStart()))))
	}
	return stack(kit.Banner(markTone(s.GetMark()), said), restart, next)
}

// nemoSwitch returns the action that turns NeMo Relay on or off. It asks the server's confirmation question first.
func nemoSwitch(env *kit.Env, s *nemorelayv1.Standing) kit.Action {
	a := kit.Action{
		Label: kit.T("Turn NeMo Relay on"), Key: "o", Tone: style.Warning, Primary: true, Confirm: s.GetConfirm(),
		Disabled: s == nil || s.GetPhase() == "installing", Do: func() { switchNemo(env, true) },
	}
	if s.GetOn() {
		a.Label, a.Tone, a.Primary, a.Do = kit.T("Turn NeMo Relay off"), style.Danger, false, func() { switchNemo(env, false) }
	}
	return a
}

// switchNemo turns NeMo Relay on or off as a task that shows each step.
func switchNemo(env *kit.Env, on bool) {
	title := kit.T("Turn NeMo Relay off")
	if on {
		title = kit.T("Turn NeMo Relay on")
	}
	env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		stream, err := nemo(env).Switch(ctx, &nemorelayv1.SwitchRequest{On: on})
		if err != nil {
			return err
		}
		last, end := "", (*nemorelayv1.SwitchEvent)(nil)
		err = kit.Each(stream, func(e *nemorelayv1.SwitchEvent) {
			if e.GetDone() {
				end = e
				return
			}
			last = e.GetLine()
			log.Line(last)
			log.Progress(last, 0, 0)
		})
		switch {
		case err != nil:
			return err
		case end == nil:
			return errors.New(kit.T("The server did not report a result. Check the status in the NeMo Relay view."))
		case !end.GetOk():
			return errors.New(end.GetLine())
		}
		if end.GetLine() != last {
			log.Line(end.GetLine())
		}
		log.Say(markTone(end.GetStanding().GetMark()), kit.T("NeMo Relay: %s", end.GetStanding().GetHeadline()))
		return nil
	}})
}

// restartNemo restarts the profile's runtime and shows the result in a toast.
func restartNemo(ctx context.Context, env *kit.Env) error {
	answer, err := runnerv1connect.NewRunnerServiceClient(env.Conn()).Control(ctx, &runnerv1.ControlRequest{
		Name: nemoService, Unit: nemoUnit, Verb: "restart", RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	tone := style.Success
	if answer.GetRefusal() != "" || answer.GetUnit().GetUnwell() != "" {
		tone = style.Warning
	}
	said := []string{answer.GetDone(), answer.GetRefusal(), answer.GetHint(), answer.GetUnit().GetUnwell()}
	said = append(said, answer.GetNotes()...)
	said = slices.DeleteFunc(said, func(line string) bool { return line == "" })
	env.Notify(tone, kit.T("Restart NeMo Relay"), strings.Join(said, "\n"))
	return nil
}

// reinstallNemo reinstalls the runtime as a task that shows each step.
func reinstallNemo(env *kit.Env) {
	env.Task(kit.Task{Title: kit.T("Reinstall NeMo Relay"), Run: func(ctx context.Context, log *kit.Log) error {
		stream, err := packagesv1connect.NewPackageServiceClient(env.Conn()).Install(ctx, &packagesv1.InstallRequest{
			Names: []string{nemoService}, Again: true, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		var end *packagesv1.Done
		err = kit.Each(stream, func(e *packagesv1.Event) {
			switch {
			case e.GetDone() != nil:
				end = e.GetDone()
			case e.GetLine() != nil:
				log.Say(lineTone(e.GetLine().GetTone()), e.GetLine().GetText())
			case e.GetProgress() != nil:
				p := e.GetProgress()
				log.Progress(p.GetText(), float64(p.GetDone()), float64(p.GetTotal()))
			case e.GetStep() != nil:
				sayStep(log, e.GetStep())
			case e.GetWarning() != "":
				log.Say(style.Warning, e.GetWarning())
			case e.GetRefusal() != "":
				log.Say(style.Danger, e.GetRefusal())
			}
		})
		switch {
		case err != nil:
			return err
		case !end.GetOk():
			return errors.New(kit.Or(end.GetError(), kit.T("The runtime was not installed. See the log above for the reason.")))
		}
		return nil
	}})
}

// lineTone returns the tone for a line in an installation log.
func lineTone(tone packagesv1.Tone) style.Tone {
	switch tone {
	case packagesv1.Tone_TONE_STEP:
		return style.Primary
	case packagesv1.Tone_TONE_GOOD:
		return style.Success
	case packagesv1.Tone_TONE_WARN:
		return style.Warning
	case packagesv1.Tone_TONE_BAD:
		return style.Danger
	case packagesv1.Tone_TONE_DETAIL:
		return style.Neutral
	}
	return style.ToneAuto
}

// sayStep writes an installation step's result to a task's log.
func sayStep(log *kit.Log, step *packagesv1.Step) {
	tone := style.Success
	if !step.GetOk() {
		tone = style.Danger
	}
	log.Say(tone, strings.TrimSuffix(step.GetName()+": "+step.GetDetail(), ": "))
	if step.GetLogTail() != "" {
		log.Quiet(step.GetLogTail())
	}
	if step.GetLog() != "" {
		log.Quiet(kit.T("The full log is in %s.", step.GetLog()))
	}
}

// nemoStatus shows the runtime's details and its counts since icebath started.
func nemoStatus(s *nemorelayv1.Standing) element.Node {
	pid := ""
	if s.GetPid() != 0 {
		pid = kit.T("%d", s.GetPid())
	}
	counts := s.GetCounts()
	number := func(label string, n int32, tone style.Tone, hint string) kit.Fact {
		if n == 0 {
			tone = style.ToneAuto
		}
		return kit.Fact{Label: label, Value: kit.Number(n), Tone: tone, Hint: hint}
	}
	return scroll(
		kit.Toned(s.GetWarning(), style.Warning),
		kit.Section(kit.T("Runtime"), kit.Facts(
			kit.Fact{Label: kit.T("Phase"), Value: s.GetPhaseSaid(), Tone: markTone(s.GetMark())},
			kit.Fact{Label: kit.T("Since"), Value: when(s.GetSince())},
			kit.Fact{Label: kit.T("Why"), Value: s.GetWhy()},
			kit.Fact{Label: kit.T("Installation"), Value: s.GetInstalledSaid()},
			kit.Fact{Label: kit.T("Cannot be installed"), Value: s.GetUnsupported(), Tone: style.Danger},
			kit.Fact{Label: kit.T("Plugins"), Value: s.GetPluginsSaid()},
			kit.Fact{Label: kit.T("Open sessions"), Value: kit.Number(s.GetSessions())},
			kit.Fact{Label: kit.T("NeMo Relay version"), Value: s.GetRelay()},
			kit.Fact{Label: kit.T("Python version"), Value: s.GetPython()},
			kit.Fact{Label: kit.T("Process"), Value: pid},
			kit.Fact{Label: kit.T("Plugins file"), Value: s.GetPluginsFile()},
			kit.Fact{Label: kit.T("Settings read from"), Value: strings.Join(s.GetConfigPaths(), "\n")},
		)),
		kit.Section(kit.T("Since icebath started"), kit.Facts(
			number(kit.T("Starts"), counts.GetStarts(), style.ToneAuto, ""),
			number(kit.T("Unexpected exits"), counts.GetExits(), style.Danger, kit.T("How often the runtime exited without a request to stop.")),
			number(kit.T("Tool calls"), counts.GetTools(), style.ToneAuto, kit.T("Tool calls that went through plugins.")),
			number(kit.T("Model requests"), counts.GetModels(), style.ToneAuto, kit.T("Model requests without streaming that went through plugins.")),
			number(kit.T("Streamed requests"), counts.GetStreams(), style.ToneAuto, kit.T("Streamed model requests that went through plugins.")),
			number(kit.T("Refused by a plugin"), counts.GetRefusals(), style.Warning, ""),
			number(kit.T("Bypassed NeMo Relay"), counts.GetFallbacks(), style.Warning,
				kit.T("Calls that continued without it because the runtime was slow, was stopped or had failed.")),
			number(kit.T("Steps not recorded"), counts.GetLost(), style.Warning, kit.T("Steps that took longer to record than the timeout allows.")),
		)),
	)
}

// nemoActivity shows the failures and the events that plugins reported, newest first.
var nemoActivity = component.New(func(_ *state.Ctx, s *nemorelayv1.Standing) element.Node {
	failures := make([]kit.Fact, 0, len(s.GetFailures()))
	for _, f := range slices.Backward(s.GetFailures()) {
		failures = append(failures, kit.Fact{Label: kit.Short(at(f.GetAt())), Value: f.GetWhat(), Tone: style.Danger})
	}
	kinds := make([]string, 0, len(s.GetEventCounts()))
	for kind := range s.GetEventCounts() {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	counted := make([]kit.Fact, len(kinds))
	for i, kind := range kinds {
		counted[i] = kit.Fact{Label: kind, Value: kit.Number(s.GetEventCounts()[kind])}
	}
	events := make([]kit.Fact, 0, len(s.GetEvents()))
	for _, e := range slices.Backward(s.GetEvents()) {
		said := e.GetName()
		if e.GetCategory() != "" {
			said = kit.T("%s, %s", said, e.GetCategory())
		}
		events = append(events, kit.Fact{Label: e.GetAt(), Value: kit.T("%s: %s", e.GetKind(), said)})
	}
	return scroll(
		kit.Section(kit.T("Failures"), orQuiet(kit.Facts(failures...), kit.T("Nothing has failed."))),
		kit.Section(kit.T("Events by kind"), orQuiet(kit.Facts(counted...), kit.T("No plugin has reported an event since the runtime started."))),
		kit.Section(kit.T("Latest events"), orQuiet(kit.Facts(events...), kit.T("There are no events."))),
	)
})

// orQuiet returns node, or said as a quiet line when node is nil.
func orQuiet(node element.Node, said string) element.Node {
	if node == nil {
		return kit.Quiet(said)
	}
	return node
}
