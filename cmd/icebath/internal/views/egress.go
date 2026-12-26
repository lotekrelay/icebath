package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	egressv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/egress/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/egress/v1/egressv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// egressSection is the settings section of the key proxy.
const egressSection = "proxy"

// egressReveal is the key that shows the stand-in tokens whole while it is held, or until the next key press.
const egressReveal = "v"

// egressView is the key proxy view. The proxy keeps the real API keys out of Docker sandboxes and puts them on their requests.
func egressView() View {
	return View{
		Target: "egress", Also: []string{"proxy"}, Title: "Key proxy", About: "Keep your API keys out of Docker sandboxes with stand-in tokens",
		Group: GroupSafety, Words: "egress proxy keys sandbox container tokens hide firewall rotate",
		Render: func(open Open) m.Node { return egressPage(open) },
	}
}

// egressPage draws the key proxy: whether it hides keys, its process, its files, the stand-in tokens and the keys it cannot cover, and
// turns it on and off, sets it up again, starts, stops, restarts and reloads it.
var egressPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	shown, setShown := m.UseState(c, false)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*egressv1.StatusResponse, error) {
		return egressv1connect.NewEgressServiceClient(conn).Status(ctx, &egressv1.StatusRequest{})
	}, nil)

	turn := func(title string, request *egressv1.TurnRequest) {
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: title, Close: close, Done: status.Reload,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					return egressTurn(ctx, conn, w, request, tell)
				}})
		})
	}
	started := func(answer *egressv1.StartResponse) {
		said := append([]string(nil), answer.GetNotes()...)
		tone := core.ToneGood
		if refusal := answer.GetRefusal(); refusal != "" {
			tone = core.ToneError
			said = append(said, w.T("The key proxy did not start."), refusal, answer.GetHint())
		} else if answer.GetListening() {
			said = append(said, w.T("The key proxy runs as process %d on port %d and listens.", answer.GetPid(), answer.GetPort()))
		} else {
			said = append(said, w.T("The key proxy runs as process %d on port %d and does not listen yet.", answer.GetPid(), answer.GetPort()))
		}
		app.Notify(core.Note{Tone: tone, Title: w.T("Key proxy"), Text: strings.TrimSpace(strings.Join(said, " ")), Key: "egress"})
	}
	setup := func() {
		sources := []kit.Option{
			{Value: "env", Title: w.T("The profile's variables"), About: w.T("The keys file and the environment the server starts with")},
			{Value: "bitwarden", Title: w.T("Bitwarden Secrets Manager"), About: w.T("The project the Bitwarden secret store loads")},
		}
		source := status.Value.GetCredentialSource()
		if source != "" && source != "env" && source != "bitwarden" {
			sources = append([]kit.Option{{Value: "", Title: w.T("Keep %s", source), About: w.T("The source written in the settings")}}, sources...)
			source = ""
		}
		about := w.T("Setting up finds the provider keys again and makes stand-in tokens for new providers. " +
			"Sandboxes keep their tokens unless you replace them.")
		if status.Value.GetBinary() == "" {
			about += " " + w.T("It downloads the iron-proxy program first.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Set up the key proxy"), Action: w.As("verb", "Set up"), Close: close, About: about,
				Fields: []kit.Field{
					{Key: "source", Label: w.T("Real keys come from"), Kind: kit.FieldChoice, Options: sources, Value: source},
					{Key: "port", Label: w.T("Port for sandboxes"), Hint: egressPort(status.Value.GetPort()),
						Help: w.T("The proxy also listens on the two ports after it. Leave it blank to keep the port in the settings.")},
					{Key: "rotate", Label: w.T("Replace every stand-in token"), Kind: kit.FieldToggle, Value: "false",
						Help: status.Value.GetRotateWarning()},
					{Key: "stopped", Label: w.T("Leave the proxy stopped"), Kind: kit.FieldToggle, Value: "false"},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					request := &egressv1.TurnRequest{On: true, Again: true, Rotate: values["rotate"] == "true", Stopped: values["stopped"] == "true",
						FromBitwarden: values["source"] == "bitwarden", NoBitwarden: values["source"] == "env"}
					if typed := strings.TrimSpace(values["port"]); typed != "" {
						port, err := strconv.Atoi(typed)
						if err != nil || port < 1 || port > 65533 {
							return errors.New(w.T("Write a port from 1 to 65533. The proxy also listens on the two ports after it."))
						}
						request.TunnelPort = int32(port)
					}
					turn(w.T("Set up the key proxy"), request)
					return nil
				},
			})
		})
	}

	value := status.Value
	enabled, running := value.GetEnabled(), value.GetPid() > 0
	toggle := kit.Action{Key: "space", Title: w.T("turn on"), Main: !enabled, Run: func() {
		about := w.T("icebath makes a stand-in token for each provider key, writes the proxy's settings and certificate, and starts the " +
			"proxy. After that, Docker sandboxes get the stand-in tokens instead of your keys.")
		if value.GetBinary() == "" {
			about = w.T("icebath downloads the iron-proxy program, makes a stand-in token for each provider key, writes the proxy's " +
				"settings and certificate, and starts the proxy. After that, Docker sandboxes get the stand-in tokens instead of your keys.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Turn the key proxy on?"), Action: w.T("Turn on"), Close: close, About: about,
				Run: func(context.Context) error {
					turn(w.T("Turn the key proxy on"), &egressv1.TurnRequest{On: true})
					return nil
				}})
		})
	}}
	if enabled {
		toggle = kit.Action{Key: "space", Title: w.T("turn off"), Danger: true, Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Turn the key proxy off?"), Danger: true, Action: w.T("Turn off"), Close: close,
					About: w.T("The proxy stops, and Docker sandboxes get your real API keys again."),
					Run: func(context.Context) error {
						turn(w.T("Turn the key proxy off"), &egressv1.TurnRequest{On: false})
						return nil
					}})
			})
		}}
	}
	startNow := func() {
		run.Do(w.T("Key proxy"), func(ctx context.Context, conn core.Conn) error {
			answer, err := egressv1connect.NewEgressServiceClient(conn).Start(ctx, &egressv1.StartRequest{})
			if err == nil {
				started(answer)
			}
			return err
		}, status.Reload)
	}
	start := kit.Action{Key: "enter", Title: w.T("start"), Main: enabled, Off: off(!enabled, w.T("Turn the key proxy on first.")), Run: func() {
		if value.GetBinary() != "" {
			startNow()
			return
		}
		// Without its program the proxy downloads it before it starts, so the user hears that first.
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Start the key proxy?"), Action: w.T("Start"), Close: close,
				About: w.T("The iron-proxy program is not installed, so icebath downloads it first when the settings let it."),
				Run: func(context.Context) error {
					startNow()
					return nil
				}})
		})
	}}
	if running {
		start = kit.Action{Key: "enter", Title: w.T("restart"), Main: true, Run: func() {
			run.Do(w.T("Key proxy"), func(ctx context.Context, conn core.Conn) error {
				answer, err := egressv1connect.NewEgressServiceClient(conn).Restart(ctx, &egressv1.RestartRequest{RequestId: uuid.NewString()})
				if err == nil {
					started(answer.GetStarted())
				}
				return err
			}, status.Reload)
		}}
	}
	stopped := w.T("Key hiding stays on. Start the proxy again before you start Docker sandboxes.")
	if value.GetEnforce() {
		stopped = w.T("Key hiding stays on, and Docker sandboxes cannot start until the proxy runs again.")
	}
	actions := []kit.Action{
		start,
		toggle,
		{Key: "x", Title: w.T("stop"), Off: off(!running, w.T("The key proxy is not running.")), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop the key proxy?"), Action: w.T("Stop"), Close: close,
					About: stopped,
					Run: func(context.Context) error {
						answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*egressv1.StopResponse, error) {
							return egressv1connect.NewEgressServiceClient(conn).Stop(ctx, &egressv1.StopRequest{RequestId: uuid.NewString()})
						})
						if err != nil {
							return err
						}
						said := w.T("The key proxy was not running.")
						if answer.GetStopped() {
							said = w.T("Stopped the key proxy.")
						}
						app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Key proxy"), Text: said, Key: "egress"})
						status.Reload()
						return nil
					}})
			})
		}},
		{Key: "u", Title: w.T("set up"), Run: setup},
		{Key: "l", Title: w.T("reload rules"), Off: off(!running, w.T("The key proxy is not running.")), Run: func() {
			run.Do(w.T("Key proxy"), func(ctx context.Context, conn core.Conn) error {
				_, err := egressv1connect.NewEgressServiceClient(conn).Reload(ctx, &egressv1.ReloadRequest{})
				if err == nil {
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Key proxy"), Key: "egress",
						Text: w.T("Reloaded the proxy rules without dropping connections. New or changed API keys need a restart.")})
				}
				return err
			})
		}},
		{Key: egressReveal, Title: w.T("show tokens"), Off: off(len(value.GetMappings()) == 0, w.T("The proxy has no stand-in tokens yet.")),
			Run: func() { setShown(!shown) }},
		{Key: "o", Title: w.T("report"), Quiet: true, Run: func() {
			run.Do(w.T("Key proxy"), func(ctx context.Context, conn core.Conn) error {
				answer, err := egressv1connect.NewEgressServiceClient(conn).Text(ctx, &egressv1.TextRequest{})
				if err == nil {
					nav.Ask(func(close func()) m.Node {
						return kit.Show(kit.ShowProps{Title: w.T("Key proxy"), Text: answer.GetText(), Close: close})
					})
				}
				return err
			})
		}},
		{Key: "c", Title: w.T("copy certificate path"), Off: off(value.GetAuthority() == "", w.T("The proxy has no certificate yet.")),
			Run: func() { clip.Copy(value.GetAuthority()) }},
		{Key: "R", Title: w.T("refresh"), Run: status.Reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(egressSection) }},
	}
	note := w.T("Off")
	switch {
	case enabled && running && value.GetListening():
		note = w.T("Hiding keys")
	case enabled && running:
		note = w.T("Starting")
	case enabled:
		note = w.T("On, not running")
	}
	page := kit.PageProps{Title: w.T("Key proxy"), Note: note, Actions: actions, Close: open.Close,
		Busy: run.Busy || (status.Loading && status.Ready)}
	if !status.Ready {
		page.Note = ""
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: status.Problem == "", Problem: status.Problem}))
	}

	// The stand-in tokens show whole only while the reveal key is held, or until the next key press when the terminal does not report
	// releases. While the key stays down, its repeats keep them shown.
	hide := func(ev *m.KeyEvent) {
		switch {
		case ev.Matches(egressReveal) && ev.Repeat:
			ev.StopPropagation()
			ev.PreventDefault()
		case shown && !ev.Matches(egressReveal):
			setShown(false)
		}
	}
	release := func(ev *m.KeyEvent) {
		if shown && ev.Matches(egressReveal) {
			setShown(false)
		}
	}
	return m.Box(m.Props{Style: kit.Fill(), OnKeyDownCapture: hide, OnKeyUpCapture: release},
		kit.Page(page, kit.Scroll("egress", egressReport(w, th, value, shown, actions)...)))
})

// egressReport draws the state of the key proxy, its files, the stand-in tokens, masked unless shown is set, and the keys it cannot
// cover.
func egressReport(w *lang.Language, th m.Theme, value *egressv1.StatusResponse, shown bool, actions []kit.Action) []m.Node {
	heading, about := w.T("Docker sandboxes get your real API keys"), w.T("Turn the proxy on to give them stand-in tokens instead.")
	switch {
	case value.GetEnabled() && value.GetPid() > 0:
		heading = w.T("Docker sandboxes get stand-in tokens")
		about = w.T("The proxy puts your real API keys on their requests to the providers.")
	case value.GetEnabled():
		heading, about = w.T("The proxy is not running"), w.T("Start it so Docker sandboxes can reach the providers.")
	}
	process := w.T("Not running")
	if pid := value.GetPid(); pid > 0 {
		process = w.T("Process %d, not listening yet", pid)
		if value.GetListening() {
			process = w.T("Process %d, listening", pid)
		}
	}
	ports := ""
	if port := value.GetPort(); port > 0 {
		ports = w.T("%d for sandboxes, %d for plain HTTP, %d for management", port, port+1, port+2)
	}
	program := w.T("Not installed yet")
	if value.GetBinary() != "" {
		program = strings.TrimSpace(kit.Tilde(value.GetBinary()) + " " + value.GetVersion())
	}
	sandboxes := w.T("Start without waiting for the proxy")
	if value.GetEnforce() {
		sandboxes = w.T("Cannot start until the proxy is ready")
	}
	source, code := value.GetCredentialSource(), true
	switch source {
	case "env":
		source, code = w.T("The profile's variables"), false
	case "bitwarden":
		source, code = w.T("Bitwarden Secrets Manager"), false
	}
	facts := []kit.Fact{
		{Name: w.T("Proxy"), Value: process},
		{Name: w.T("Ports"), Value: ports},
		{Name: w.T("Program"), Value: program, Code: value.GetBinary() != ""},
		{Name: w.T("Configuration"), Value: kit.Tilde(value.GetConfig()), Code: true},
		{Name: w.T("Certificate authority"), Value: kit.Tilde(value.GetAuthority()), Code: true},
		{Name: w.T("Real keys from"), Value: source, Code: code},
		{Name: w.T("Docker sandboxes"), Value: sandboxes},
	}
	sheets := make([][]kit.Fact, 0, len(value.GetMappings()))
	for _, mapping := range value.GetMappings() {
		token := strings.Repeat("•", 16)
		if shown {
			token = mapping.GetToken()
		}
		sheets = append(sheets, []kit.Fact{
			{Name: w.T("Stand-in token"), Value: token, Code: true},
			{Name: w.T("Real key goes to"), Value: strings.Join(mapping.GetHosts(), ", ")},
			{Name: w.T("In the headers"), Value: strings.Join(mapping.GetHeaders(), ", ")},
			{Name: w.T("Also named"), Value: strings.Join(mapping.GetAliases(), ", "), Code: true},
		})
	}
	// The proxy's facts and each token's share one name column.
	width := kit.FactsWidth(append([][]kit.Fact{facts}, sheets...)...)
	tokens := make([]m.Node, 0, len(sheets))
	for n, mapping := range value.GetMappings() {
		tokens = append(tokens, m.Col(m.Props{Key: mapping.GetEnv(), Style: m.NewStyle().WPct(100)},
			m.Text(kit.OneLine(mapping.GetEnv()), kit.Line().Bold().FGColor(th.FGHighlight)),
			kit.FactsWide(sheets[n], width),
		))
	}
	var hint m.Node
	if len(tokens) > 0 && !shown {
		hint = kit.Quiet(th, w.T("Keep %s pressed to show the tokens whole. They hide again when you release it or press another key.", egressReveal))
	}
	return []m.Node{
		kit.Heading(th, kit.OneLine(heading), about),
		kit.FactsWide(facts, width),
		kit.Buttons("egress-act", actions[:len(actions)-2]...),
		kit.Part(th, w.T("Stand-in tokens"), append([]m.Node{hint}, tokens...)...),
		kit.Part(th, w.T("Keys the proxy cannot cover"), kit.Items(th, core.ToneWarn, value.GetUncovered()...),
			kit.Quiet(th, value.GetUncoveredNote())),
	}
}

// egressPort writes the port the proxy listens on for sandboxes, and leaves it blank before the proxy has a port.
func egressPort(port int32) string {
	if port <= 0 {
		return ""
	}
	return strconv.Itoa(int(port))
}

// egressTurn turns key hiding on or off as request asks, telling each progress line, and returns how the turn ended.
func egressTurn(ctx context.Context, conn core.Conn, w *lang.Language, request *egressv1.TurnRequest, tell func(string)) (string, error) {
	stream, err := egressv1connect.NewEgressServiceClient(conn).Turn(ctx, request)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	for {
		event, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return "", errors.New(w.T("The key proxy stopped before it said how the change ended."))
		}
		if err != nil {
			return "", err
		}
		switch {
		case event.GetLine() != nil:
			line := event.GetLine()
			switch line.GetTone() {
			case egressv1.Tone_TONE_STEP:
				tell(line.GetText())
			case egressv1.Tone_TONE_WARN:
				tell("  " + w.T("Warning: %s", line.GetText()))
			case egressv1.Tone_TONE_BAD:
				tell("  " + w.T("Failed: %s", line.GetText()))
			case egressv1.Tone_TONE_DETAIL:
				tell("    " + line.GetText())
			default:
				tell("  " + line.GetText())
			}
		case event.GetMinted() != nil:
			minted := event.GetMinted()
			if n := len(minted.GetMappings()); n > 0 {
				tell("  " + w.N(n, "Made %d stand-in token.", "Made %d stand-in tokens.", n))
			}
			for _, uncovered := range minted.GetUncovered() {
				tell("  " + w.T("Not covered: %s", uncovered))
			}
		case event.GetDone() != nil:
			done := event.GetDone()
			if !done.GetOk() {
				return "", errors.New(cmp.Or(done.GetNote(), w.T("The change did not work.")))
			}
			return done.GetNote(), nil
		}
	}
}
