package localmodels

import (
	"context"
	"errors"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	codexv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1/codexappserverv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The server's names for the Codex program and its settings.
const (
	codexProgram   = "codex"            // Package that installs the program, also used as the sign-in subject
	codexSettings  = "codex_app"        // Settings section
	codexSignInKey = "codex_app.signin" // Setting that chooses the account Codex uses
	codexLog       = "codex-app"        // App server log
	codexOwn       = "codex"            // Value of codexSignInKey for Codex's own account
)

// The Codex view's tabs.
const (
	tabStatus  = "status"
	tabAccount = "account"
	tabExtras  = "extras"
)

// liveEvery is how often the list of running app servers reloads. The server does not stream changes to it.
const liveEvery = 5 * time.Second

// parseCodex returns the tab to open for a /codex argument.
func parseCodex(arg string) string {
	verb, _, _ := strings.Cut(strings.TrimSpace(arg), " ")
	switch strings.ToLower(verb) {
	case "account", "signin", "signout":
		return tabAccount
	case "extras":
		return tabExtras
	}
	return tabStatus
}

// codexDesk makes the Codex views' server calls.
type codexDesk struct {
	env *kit.Env
}

func (d codexDesk) client() codexappserverv1connect.CodexAppServiceClient {
	return codexappserverv1connect.NewCodexAppServiceClient(d.env.Conn())
}

// codexRoot is the Codex view. The caller keeps the selected tab, so the tab survives while another page is open.
var codexRoot = component.New(func(c *state.Ctx, tab *state.Store[string]) element.Node {
	return kit.Body(kit.BodyProps{
		About: kit.T("Codex can run a provider's sessions instead of icebath's own agent, with its own sandbox and approvals."),
	}, tabs(state.Bind(state.Use(c, tab), tab.Set),
		kit.Tab{ID: tabStatus, Label: kit.T("Status"), Content: codexStatus()},
		kit.Tab{ID: tabAccount, Label: kit.T("Account"), Content: codexAccount()},
		kit.Tab{ID: tabExtras, Label: kit.T("Extras"), Content: codexExtras()},
	))
})

// codexStatus shows the program, the profile's providers, the running app servers, and the MCP servers and plugins that sessions
// pass to Codex.
var codexStatus = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	d := codexDesk{env}
	// The plain status is quick and changes while sessions run. A status with Look set runs the program, so the interval does not
	// reload it.
	now := kit.UseQuery(c, func(ctx context.Context) (*codexv1.StatusResponse, error) {
		return d.client().Status(ctx, &codexv1.StatusRequest{})
	})
	looked := kit.UseQuery(c, func(ctx context.Context) (*codexv1.StatusResponse, error) {
		return d.client().Status(ctx, &codexv1.StatusRequest{Look: true})
	})
	state.UseInterval(c, liveEvery, now.Reload)
	reload := func() {
		now.Reload()
		looked.Reload()
	}
	program := looked.Value
	install, question := kit.T("Install Codex"), kit.T("Download and install the Codex program on the server's computer?")
	if program.GetProgram() != "" {
		install, question = kit.T("Update Codex"), kit.T("Download and install the Codex release that icebath supports?")
	}
	missing := looked.Loaded && program.GetProgram() == ""
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: install, Key: "i", Primary: missing, Confirm: question, Do: func() { d.install(reload) }},
		{Label: kit.T("Settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, codexSettings) }},
		{Label: kit.T("Log"), Key: "o", Do: func() { env.Open("logs", codexLog) }},
		{Label: kit.T("Reload"), Key: "r", Do: reload},
	}}, kit.Load(now, func(r *codexv1.StatusResponse) element.Node {
		var checked element.Node
		switch {
		case looked.Loaded:
			checked = kit.Facts(programFacts(looked.Value)...)
		case looked.Err != nil:
			checked = kit.Banner(style.Danger, kit.Said(looked.Err))
		default:
			checked = kit.Loading(kit.T("Checking the program"))
		}
		var handed element.Node
		if facts := handoverFacts(program.GetHandover()); len(facts) > 0 {
			handed = kit.Section(kit.T("Passed to Codex"), kit.Facts(facts...))
		}
		return scroll(checked,
			kit.Section(kit.T("Providers"), providerTable(providerProps{status: r, changed: reload})),
			kit.Section(kit.T("Running app servers"), liveTable(r)),
			handed)
	}))
})

// programFacts describes the installed program and its setup.
func programFacts(r *codexv1.StatusResponse) []kit.Fact {
	program := kit.Fact{Label: kit.T("Program"), Value: kit.T("Codex %s", r.GetVersion()), Tone: style.Success}
	if r.GetProblem() != "" {
		program.Value, program.Tone = r.GetProblem(), style.Danger
	}
	managed := ""
	if r.GetProgram() != "" {
		managed = kit.T("icebath, with its other programs")
		if !r.GetManaged() {
			managed = kit.T("You, or another program")
		}
	}
	account := kit.T("The provider's account, managed by icebath")
	if r.GetSignIn() == codexOwn {
		account = kit.T("Codex's own account")
	}
	return []kit.Fact{
		program,
		{Label: kit.T("File"), Value: r.GetProgram()},
		{Label: kit.T("Installed by"), Value: managed},
		{Label: kit.T("Oldest supported version"), Value: r.GetLeast()},
		{Label: kit.T("Account"), Value: account},
		{Label: kit.T("Folder"), Value: r.GetFolder()},
	}
}

// handoverFacts lists which MCP servers and plugins Codex runs in a session and which ones icebath keeps.
func handoverFacts(h *codexv1.Handover) []kit.Fact {
	if h == nil {
		return nil
	}
	var handed, kept, off []string
	for _, s := range h.GetHanded() {
		name := s.GetName()
		if s.GetCodexName() != "" && s.GetCodexName() != name {
			name = kit.T("%s, called %s there", name, s.GetCodexName())
		}
		if len(s.GetDropped()) > 0 {
			name = kit.T("%s, without %s", name, strings.Join(s.GetDropped(), ", "))
		}
		handed = append(handed, name)
	}
	for _, s := range h.GetKept() {
		kept = append(kept, kit.T("%s: %s", s.GetName(), s.GetReason()))
	}
	for _, p := range h.GetOff() {
		off = append(off, list(kit.Or(p.GetId(), p.GetName()), availability(p)))
	}
	facts := []kit.Fact{
		{Label: kit.T("Run by Codex"), Value: strings.Join(handed, "\n")},
		{Label: kit.T("Kept by icebath"), Value: strings.Join(kept, "\n")},
		{Label: kit.T("Set up in Codex"), Value: strings.Join(h.GetOwned(), ", ")},
		{Label: kit.T("Plugins ready"), Value: strings.Join(h.GetReady(), ", ")},
		{Label: kit.T("Plugins turned off"), Value: strings.Join(off, "\n"), Tone: style.Warning},
		{Label: kit.T("Could not be read"), Value: h.GetProblem(), Tone: style.Danger},
	}
	if len(handed)+len(kept)+len(h.GetOwned()) == 0 {
		facts = append(facts, kit.Fact{Label: kit.T("MCP servers"), Value: kit.T("No MCP server is passed to Codex.")})
	}
	return facts
}

// providerProps are the props of providerTable.
type providerProps struct {
	status  *codexv1.StatusResponse
	changed func() // Called after a provider is switched
}

// providerTable lists the profile's providers and switches them between Codex and icebath's own agent.
var providerTable = component.New(func(c *state.Ctx, props providerProps) element.Node {
	env := kit.Use(c)
	d := codexDesk{env}
	session := kit.UseSession(c)
	return kit.Table(kit.TableProps[*codexv1.Provider]{
		Label: kit.T("Providers"), Items: props.status.GetProviders(), Key: (*codexv1.Provider).GetName, Rows: 6,
		Empty: kit.T("This profile has no providers. Add a provider first, then run it through Codex."),
		Columns: []kit.Column[*codexv1.Provider]{
			{Title: kit.T("Provider"), Width: style.Fr(1), Text: func(p *codexv1.Provider) string { return kit.Or(p.GetTitle(), p.GetName()) }},
			{Title: kit.T("Name"), Width: style.Fr(1), Quiet: true, Text: (*codexv1.Provider).GetName},
			{Title: kit.T("Runs through"), Width: 22, Text: func(p *codexv1.Provider) string {
				if p.GetOn() {
					return kit.T("Codex")
				}
				return kit.T("icebath's own agent")
			}, Tone: func(p *codexv1.Provider) style.Tone {
				if p.GetOn() {
					return style.Primary
				}
				return style.Neutral
			}},
		},
		Actions: func(p *codexv1.Provider) []kit.Action {
			title := kit.Or(p.GetTitle(), p.GetName())
			here := kit.Action{Label: kit.T("For this session"), Key: "h", Do: func() { d.switchHere(p, session, props.changed) }}
			if session.ID == "" {
				here.Label, here.Disabled = kit.T("For this session (not started yet)"), true
			}
			return []kit.Action{
				{Label: kit.T("Run through Codex"), Key: "t", Tone: style.Warning, Hidden: p.GetOn(),
					Confirm: kit.T("Run every session that uses %s through Codex? This takes effect with the next message. Codex then runs commands in its own "+
						"sandbox and uses its own approval rules instead of icebath's rules.", title),
					Run: func(ctx context.Context) error { return d.use(ctx, p, "", true, props.changed) }},
				{Label: kit.T("Back to icebath's agent"), Key: "t", Hidden: !p.GetOn(),
					Confirm: kit.T("Run every session that uses %s through icebath's own agent again? This takes effect with the next message.", title),
					Run:     func(ctx context.Context) error { return d.use(ctx, p, "", false, props.changed) }},
				here,
			}
		},
	})
})

// switchHere asks whether Codex or icebath's own agent runs a provider in the session open in the chat.
func (d codexDesk) switchHere(p *codexv1.Provider, session kit.Session, changed func()) {
	d.env.Choose(kit.Choosing{
		Title: kit.T("%s in the session %s", kit.Or(p.GetTitle(), p.GetName()), kit.Or(session.Title, session.ID)),
		Options: []kit.Choice{
			{Value: "on", Label: kit.T("Codex"), About: kit.T("With its own sandbox and approvals")},
			{Value: "off", Label: kit.T("icebath's own agent"), About: kit.T("With icebath's approvals")},
		},
		Pick: func(ctx context.Context, value string) error {
			return d.use(ctx, p, session.ID, value == "on", changed)
		},
	})
}

// use switches a provider to Codex or back, for a single session or for all sessions, and shows the server's notes on the setup.
// An empty session means all sessions.
func (d codexDesk) use(ctx context.Context, p *codexv1.Provider, session string, on bool, changed func()) error {
	answer, err := d.client().Use(ctx, &codexv1.UseRequest{Provider: p.GetName(), Session: session, On: on, RequestId: requestID()})
	if err != nil {
		return err
	}
	changed()
	lines := answer.GetLines()
	if len(lines) == 0 {
		lines = []string{answer.GetNote()}
	}
	rows := make([]element.Node, len(lines))
	for i, line := range lines {
		rows[i] = component.Text(line)
	}
	d.env.Show(kit.Or(p.GetTitle(), p.GetName()), component.Col(component.Props{Gap: 1}, rows...))
	return nil
}

// liveTable lists the Codex app servers running for the profile's sessions.
var liveTable = component.New(func(c *state.Ctx, r *codexv1.StatusResponse) element.Node {
	env := kit.Use(c)
	return kit.Table(kit.TableProps[*codexv1.Live]{
		Label: kit.T("App servers"), Items: r.GetLive(), Key: (*codexv1.Live).GetSession, Rows: 5,
		Empty: kit.T("No app server is running. An app server starts with the first message in a session that runs through Codex."),
		Columns: []kit.Column[*codexv1.Live]{
			{Title: kit.T("Session"), Width: style.Fr(1), Text: (*codexv1.Live).GetSession},
			{Title: kit.T("Model"), Width: style.Fr(1), Text: (*codexv1.Live).GetModel},
			{Title: kit.T("State"), Width: 10, Text: func(l *codexv1.Live) string { return first(liveState(l)) },
				Tone: func(l *codexv1.Live) style.Tone { return second(liveState(l)) }},
			{Title: kit.T("Context used"), Width: 13, Align: style.End, Text: func(l *codexv1.Live) string {
				if l.GetWindow() <= 0 {
					return ""
				}
				return kit.T("%d%%", l.GetTokens()*100/l.GetWindow())
			}},
		},
		OnOpen: func(l *codexv1.Live) {
			words, tone := liveState(l)
			env.Show(kit.T("App server"), kit.Facts(
				kit.Fact{Label: kit.T("State"), Value: words, Tone: tone},
				kit.Fact{Label: kit.T("Session"), Value: l.GetSession()},
				kit.Fact{Label: kit.T("Thread in Codex"), Value: l.GetThread()},
				kit.Fact{Label: kit.T("Model"), Value: l.GetModel()},
				kit.Fact{Label: kit.T("Process"), Value: kit.Number(l.GetPid())},
				kit.Fact{Label: kit.T("Last used"), Value: moment(l.GetServed().AsTime())},
				kit.Fact{Label: kit.T("Tokens in the last request"), Value: kit.Number(l.GetTokens())},
				kit.Fact{Label: kit.T("Context"), Value: tokens(l.GetWindow())},
				kit.Fact{Label: kit.T("Compacted"), Value: kit.N(l.GetCompactions(), "%d time", "%d times", l.GetCompactions())},
			))
		},
		Actions: func(l *codexv1.Live) []kit.Action {
			return []kit.Action{{Label: kit.T("Open the chat"), Key: "c", Do: func() { env.OpenSession(l.GetSession(), "") }}}
		},
	})
})

// liveState returns a label for whether an app server is working or idle, and its tone.
func liveState(l *codexv1.Live) (string, style.Tone) {
	if l.GetWorking() {
		return kit.T("Working"), style.Primary
	}
	return kit.T("Idle"), style.Neutral
}

// install installs the Codex program, or updates it to the release that icebath supports, and calls done at the end.
func (d codexDesk) install(done func()) {
	d.env.Task(kit.Task{
		Title: kit.T("Install Codex"),
		Done:  func(error) { done() },
		Run: func(ctx context.Context, log *kit.Log) error {
			stream, err := packagesv1connect.NewPackageServiceClient(d.env.Conn()).Install(ctx, &packagesv1.InstallRequest{
				Names: []string{codexProgram}, RequestId: requestID(),
			})
			if err != nil {
				return err
			}
			var end *packagesv1.Done
			if err := kit.Each(stream, func(e *packagesv1.Event) {
				if e.GetDone() != nil {
					end = e.GetDone()
				}
				tellInstall(log, e)
			}); err != nil {
				return err
			}
			if !end.GetOk() {
				return errors.New(kit.Or(end.GetError(), kit.T("Codex was not installed. The log above shows why.")))
			}
			return nil
		},
	})
}

// tellInstall writes an install event to the log.
func tellInstall(log *kit.Log, e *packagesv1.Event) {
	switch {
	case e.GetLine() != nil:
		tone := style.ToneAuto
		switch e.GetLine().GetTone() {
		case packagesv1.Tone_TONE_STEP:
			tone = style.Primary
		case packagesv1.Tone_TONE_GOOD:
			tone = style.Success
		case packagesv1.Tone_TONE_WARN:
			tone = style.Warning
		case packagesv1.Tone_TONE_BAD:
			tone = style.Danger
		case packagesv1.Tone_TONE_DETAIL:
			tone = style.Neutral
		}
		log.Say(tone, e.GetLine().GetText())
	case e.GetProgress() != nil:
		log.Progress(e.GetProgress().GetText(), float64(e.GetProgress().GetDone()), float64(e.GetProgress().GetTotal()))
	case e.GetStep() != nil && !e.GetStep().GetOk():
		log.Say(style.Danger, list(e.GetStep().GetName(), e.GetStep().GetDetail()))
		if e.GetStep().GetLogTail() != "" {
			log.Quiet(e.GetStep().GetLogTail())
		}
	case e.GetWarning() != "":
		log.Say(style.Warning, e.GetWarning())
	case e.GetRefusal() != "":
		log.Say(style.Danger, e.GetRefusal())
	}
}

// signInSubject identifies Codex's own account in sign-in calls.
var signInSubject = icebath.SignInSubject{Kind: icebath.SignInProgram, Name: codexProgram}
