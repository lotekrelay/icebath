package security

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	egressv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/egress/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/egress/v1/egressv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// proxyService and proxyUnit identify a profile's key proxy among the background services. fromEnv is the key source for the
// environment. All other key sources are secret stores.
const (
	proxyService = "key-proxy"
	proxyUnit    = "proxy"
	fromEnv      = "env"
)

// egress makes the server calls for the key proxy view.
type egress struct {
	env     *kit.Env
	profile string
	pulse   *state.Store[int] // Incremented after every change
}

func (e egress) client() egressv1connect.EgressServiceClient {
	return egressv1connect.NewEgressServiceClient(e.env.Conn())
}

// turn sets up the proxy, turns it on or turns it off, and shows the server's progress messages.
func (e egress) turn(title string, request *egressv1.TurnRequest) {
	request.Profile = e.profile
	e.env.Task(kit.Task{
		Title: title,
		Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Working on the key proxy"), 0, 0)
			stream, err := e.client().Turn(ctx, request)
			if err != nil {
				return err
			}
			var done *egressv1.TurnDone
			if err := kit.Each(stream, func(event *egressv1.TurnEvent) {
				switch {
				case event.GetLine() != nil:
					sayLine(log, event.GetLine())
				case event.GetMinted() != nil:
					for _, m := range event.GetMinted().GetMappings() {
						log.Quiet(kit.T("Stand-in token for %s.", m.GetEnv()))
					}
				case event.GetDone() != nil:
					done = event.GetDone()
				}
			}); err != nil {
				return err
			}
			switch {
			case done == nil:
				return errors.New(kit.T("The server stopped without reporting a result. Check the key proxy's state."))
			case !done.GetOk():
				return failed(log, done.GetNote())
			}
			log.Say(style.Success, lines(done.GetNote()))
			return nil
		},
		Done: func(error) { beat(e.pulse) },
	})
}

// sayLine adds one of the server's progress messages to a log.
func sayLine(log *kit.Log, line *egressv1.TurnLine) {
	said := lines(line.GetText())
	switch line.GetTone() {
	case egressv1.Tone_TONE_STEP:
		log.Say(style.Primary, said)
		log.Progress(line.GetText(), 0, 0)
	case egressv1.Tone_TONE_GOOD:
		log.Say(style.Success, said)
	case egressv1.Tone_TONE_WARN:
		log.Say(style.Warning, said)
	case egressv1.Tone_TONE_BAD:
		log.Say(style.Danger, said)
	case egressv1.Tone_TONE_DETAIL:
		log.Quiet(said)
	default:
		log.Line(said)
	}
}

// control starts, stops or restarts the proxy, and shows the server's answer.
func (e egress) control(ctx context.Context, title, verb string) error {
	answer, err := runnerv1connect.NewRunnerServiceClient(e.env.Conn()).Control(ctx, &runnerv1.ControlRequest{
		Name: proxyService, Unit: proxyUnit, Verb: verb, Profile: e.profile, RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	beat(e.pulse)
	said := func(parts ...string) string {
		return strings.TrimSpace(strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " "))
	}
	if answer.GetRefusal() != "" {
		e.env.Notify(style.Danger, title, said(answer.GetDone(), answer.GetRefusal(), answer.GetHint()))
		return nil
	}
	e.env.Notify(style.Success, title, said(append([]string{answer.GetDone()}, answer.GetNotes()...)...))
	return nil
}

// askSetup asks how to set up the proxy again. The keys can come from the environment or from a secret store.
func (e egress) askSetup(now *egressv1.StatusResponse) {
	title := kit.T("Set up the key proxy")
	e.env.Go(title, func(ctx context.Context) error {
		stores, err := secretsv1connect.NewSecretServiceClient(e.env.Conn()).Sources(ctx, &secretsv1.SourcesRequest{Profile: e.profile, Bare: true})
		if err != nil {
			return err
		}
		sources := []kit.Choice{{Value: fromEnv, Label: kit.T("The environment"), About: kit.T("The profile's keys file and environment variables")}}
		for _, s := range stores.GetSources() {
			sources = append(sources, kit.Choice{Value: s.GetName(), Label: s.GetLabel(), About: kit.T("Secret store")})
		}
		hide := []string{"on", "again"}
		if now.GetRotateWarning() == "" {
			hide = append(hide, "rotate")
		}
		e.env.Ask(title, kit.FormProps{
			Message: &egressv1.TurnRequest{On: true, Again: true}, Hide: hide, Yes: kit.T("Set up"),
			Labels: map[string]string{
				"tunnel_port": kit.T("Port"), "credential_source": kit.T("Where the keys come from"),
				"rotate": kit.T("Replace every stand-in token"), "stopped": kit.T("Leave the proxy stopped"),
			},
			Hints: map[string]string{
				"tunnel_port":       kit.T("From 1 to 65533, because the proxy also uses the next two ports. Leave it empty to keep port %d.", now.GetPort()),
				"credential_source": kit.T("If you do not choose a source, the one in the settings is used."),
				"rotate":            now.GetRotateWarning(),
				"stopped":           kit.T("Set everything up without starting the proxy."),
			},
			Choices: map[string][]kit.Choice{"credential_source": sources},
			OnSubmit: func(_ context.Context, m proto.Message) error {
				e.turn(title, m.(*egressv1.TurnRequest))
				return nil
			},
		})
		return nil
	})
}

// unitOf finds a profile's key proxy among the background services. It returns nil if there is no such unit.
func unitOf(r *runnerv1.ServicesResponse, profile string) *runnerv1.Unit {
	for _, s := range r.GetServices() {
		if s.GetName() != proxyService || s.GetElsewhere() {
			continue
		}
		for _, u := range s.GetUnits() {
			if u.GetName() == proxyUnit && u.GetProfile() == profile {
				return u
			}
		}
	}
	return nil
}

// egressView shows the key proxy. Its argument is the rest of the /egress command line, and "status tokens" shows the full tokens.
var egressView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	profile, rest := splitProfile(arg)
	window := kit.UseProfile(c)
	e := egress{env: env, profile: profile, pulse: usePulse(c)}
	_, word := splitVerb(rest)
	whole, setWhole := state.UseState(c, strings.EqualFold(word, "tokens"))
	services := kit.UseFollow(c, func(ctx context.Context, each func(*runnerv1.ServicesResponse)) *icebath.Follower {
		return env.Client.FollowBackgroundServices(ctx, &runnerv1.ServicesRequest{}, each, icebath.FollowOptions{}).Follower
	})
	unit := unitOf(services.Value, kit.Or(profile, window))
	// The follower keeps the process state up to date. The proxy's setup is fetched again whenever that state changes.
	status := kit.UseQuery(c, func(ctx context.Context) (*egressv1.StatusResponse, error) {
		return e.client().Status(ctx, &egressv1.StatusRequest{Profile: profile})
	}, profile)
	useAgain(c, status.Reload, state.Use(c, e.pulse), unit.GetState(), unit.GetPid())
	now := status.Value
	running := now.GetPid() != 0

	turn := kit.Action{Label: kit.T("Hide the keys"), Key: "t", Primary: true, Disabled: now == nil,
		Confirm: kit.T("Hide your API keys from Docker sandboxes? The first time, this installs the proxy and makes a stand-in token for each key."),
		Do:      func() { e.turn(kit.T("Hide the keys"), &egressv1.TurnRequest{On: true}) }}
	if now.GetEnabled() {
		turn = kit.Action{Label: kit.T("Stop hiding the keys"), Key: "t", Tone: style.Danger,
			Confirm: kit.T("Turn the key proxy off and stop it? New Docker sandboxes then get your real API keys."),
			Do:      func() { e.turn(kit.T("Stop hiding the keys"), &egressv1.TurnRequest{}) }}
	}
	can := func(verb string, otherwise bool) bool {
		if unit == nil {
			return otherwise
		}
		return slices.Contains(unit.GetVerbs(), verb)
	}
	run := func(title, verb string) func(context.Context) error {
		return func(ctx context.Context) error { return e.control(ctx, title, verb) }
	}
	tokens := kit.T("Show full tokens")
	if whole {
		tokens = kit.T("Mask the tokens")
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Docker sandboxes get stand-in tokens instead of your API keys, and the proxy adds the real keys to their requests."),
		Actions: []kit.Action{
			turn,
			{Label: kit.T("Set it up again"), Key: "g", Disabled: now == nil, Do: func() { e.askSetup(now) }},
			{Label: kit.T("Replace the tokens"), Key: "x", Tone: style.Danger, Hidden: now.GetRotateWarning() == "",
				Confirm: kit.T("%s Replace them?", now.GetRotateWarning()),
				Do: func() {
					e.turn(kit.T("Replace the tokens"), &egressv1.TurnRequest{On: true, Again: true, Rotate: true, Stopped: !running})
				}},
			{Label: kit.T("Start"), Key: "u", Disabled: now == nil || !can("up", !running), Run: run(kit.T("Start the key proxy"), "up")},
			{Label: kit.T("Stop"), Key: "p", Tone: style.Danger, Disabled: !can("down", running),
				Confirm: kit.T("Stop the key proxy? Requests from running Docker sandboxes will fail until you start it again."),
				Run:     run(kit.T("Stop the key proxy"), "down")},
			{Label: kit.T("Restart"), Key: "b", Disabled: !can("restart", running),
				Confirm: kit.T("Restart the key proxy to reload your API keys? Requests from Docker sandboxes will fail for a moment."),
				Run:     run(kit.T("Restart the key proxy"), "restart")},
			{Label: kit.T("Reload rules"), Key: "r", Disabled: now == nil, Run: func(ctx context.Context) error {
				if _, err := e.client().Reload(ctx, &egressv1.ReloadRequest{Profile: profile}); err != nil {
					return err
				}
				beat(e.pulse)
				env.Notify(style.Success, kit.T("Rules reloaded"),
					kit.T("All connections stayed open. If you added or changed an API key, restart the proxy."))
				return nil
			}},
			{Label: tokens, Key: "v", Hidden: len(now.GetMappings()) == 0, Do: func() { setWhole(!whole) }},
			{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, "proxy") }},
		},
	},
		aboutProfile(profile),
		kit.Load(status, func(r *egressv1.StatusResponse) element.Node {
			return column(proxyState(r, unit), kit.Banner(style.Neutral, sandboxNote(r)), banners(style.Warning, r.GetUncoveredNote()),
				lead(tokenTable(r, whole, env)))
		}),
	)
})

// sandboxNote explains whether Docker sandboxes start while the proxy is not running.
func sandboxNote(r *egressv1.StatusResponse) string {
	if r.GetEnforce() {
		return kit.T("While your keys are hidden, Docker sandboxes only start when the proxy is ready.")
	}
	return kit.T("Docker sandboxes start even when the proxy is not ready.")
}

// proxyState shows the proxy's status and setup.
func proxyState(r *egressv1.StatusResponse, unit *runnerv1.Unit) element.Node {
	keys, keysTone := kit.T("Not hidden"), style.Warning
	if r.GetEnabled() {
		keys, keysTone = kit.T("Hidden from Docker sandboxes"), style.Success
	}
	process, tone := kit.T("Stopped"), style.Neutral
	switch {
	case r.GetPid() != 0 && r.GetListening():
		process, tone = kit.T("Running on port %d as process %d", r.GetPort(), r.GetPid()), style.Success
	case r.GetPid() != 0:
		process, tone = kit.T("Process %d is running but not listening", r.GetPid()), style.Warning
	}
	program := kit.T("Not installed")
	if r.GetBinary() != "" {
		program = strings.TrimSpace(r.GetBinary() + " " + r.GetVersion())
	}
	source := r.GetCredentialSource()
	if source == "" || source == fromEnv {
		source = kit.T("The environment")
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("API keys"), Value: keys, Tone: keysTone},
		kit.Fact{Label: kit.T("Proxy"), Value: process, Tone: tone},
		kit.Fact{Label: kit.T("Problem"), Value: unit.GetUnwell(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Keys come from"), Value: source},
		kit.Fact{Label: kit.T("Program"), Value: program},
		kit.Fact{Label: kit.T("Rules"), Value: r.GetConfig()},
		kit.Fact{Label: kit.T("Certificate"), Value: r.GetAuthority()},
	)
}

// tokenTable lists the stand-in tokens. They are masked unless whole is set.
func tokenTable(r *egressv1.StatusResponse, whole bool, env *kit.Env) element.Node {
	token := func(m *egressv1.Mapping) string {
		if whole {
			return m.GetToken()
		}
		return masked(m.GetToken())
	}
	rows := r.GetMappings()
	return kit.Table(kit.TableProps[*egressv1.Mapping]{
		Label: kit.T("Stand-in tokens"), Items: rows, Key: (*egressv1.Mapping).GetEnv,
		Selected: startRow(rows, (*egressv1.Mapping).GetEnv, ""),
		Empty:    kit.T("There are no stand-in tokens. Choose \"Hide the keys\" to create a token for each provider API key."),
		Columns: []kit.Column[*egressv1.Mapping]{
			{Title: kit.T("Key"), Width: style.Fr(1), Text: (*egressv1.Mapping).GetEnv},
			{Title: kit.T("Stand-in token"), Width: style.Fr(1), Text: token},
			{Title: kit.T("Sent to"), Width: style.Fr(2), Quiet: true, Text: func(m *egressv1.Mapping) string { return strings.Join(m.GetHosts(), ", ") }},
		},
		OnOpen: func(m *egressv1.Mapping) {
			env.Show(m.GetEnv(), kit.Facts(
				kit.Fact{Label: kit.T("Stand-in token"), Value: token(m)},
				kit.Fact{Label: kit.T("Sent to"), Value: strings.Join(m.GetHosts(), "\n")},
				kit.Fact{Label: kit.T("Replaced in"), Value: strings.Join(m.GetHeaders(), ", ")},
				kit.Fact{Label: kit.T("Other variables"), Value: strings.Join(m.GetAliases(), ", ")},
			))
		},
	})
}

// masked returns the start and end of a token with "..." between them, or only "..." if the token is too short.
func masked(token string) string {
	if len(token) < 20 {
		return "..."
	}
	return token[:8] + "..." + token[len(token)-4:]
}
