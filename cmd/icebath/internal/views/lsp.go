package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	lspv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/lsp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/lsp/v1/lspv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// lspView shows the language servers on the host that check the code the agent writes, and what they report.
func lspView() View {
	return View{
		Target: "lsp", Title: "Language servers", Group: GroupExtend,
		About:  "Servers that check the code the agent writes, and what they report",
		Words:  "lsp diagnostics code checks errors install trust",
		Render: func(open Open) m.Node { return lspPage(open) },
	}
}

// The language server view's tabs.
const (
	lspTabServers = "servers"
	lspTabChecks  = "checks"
)

// lspAsk reads the argument the view opens with, word by word like /lsp: an optional @profile, then a verb and a server, or just
// a server name.
func lspAsk(argument string) (profile, tab, server string) {
	rest := strings.TrimSpace(argument)
	if after, ok := strings.CutPrefix(rest, "@"); ok {
		profile, rest, _ = strings.Cut(after, " ")
	}
	words := strings.Fields(rest)
	tab = lspTabServers
	switch {
	case len(words) == 0:
	case slices.Contains([]string{"trust", "stop", "status"}, strings.ToLower(words[0])):
		tab = lspTabChecks
	case slices.Contains([]string{"install", "which", "remove", "on", "off", "add"}, strings.ToLower(words[0])):
		if len(words) > 1 {
			server = words[1]
		}
	case strings.ToLower(words[0]) != "install-all":
		server = words[0]
	}
	return profile, tab, server
}

// lspPage draws the profile's language servers with the state of each, and the checks they run as a whole, and installs, adds, turns
// on and off, removes, stops and trusts them.
var lspPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	profile, asked, server := lspAsk(open.Argument)
	tab, setTab := m.UseState(c, asked)
	chosen, setChosen := m.UseState(c, server)
	// added is the server the user just added, which the list chooses once it has it
	added, setAdded := m.UseState(c, "")
	needs, setNeeds := m.UseState(c, []*lspv1.Need(nil))
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*lspv1.StatusResponse, error) {
		return lspService(conn).Status(ctx, &lspv1.StatusRequest{Profile: profile})
	}, nil, profile)
	chosenStamp := lspServerStamp(status.Value, chosen)
	which := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*lspv1.WhichResponse, error) {
		if chosen == "" || !status.Ready {
			return nil, nil
		}
		return lspService(conn).Which(ctx, &lspv1.WhichRequest{Profile: profile, Server: chosen})
	}, nil, profile, chosen, status.Ready, chosenStamp)
	report := status.Value
	note := ""
	switch {
	case !status.Ready:
	case report.GetChecking():
		note = w.T("Checks are on")
	default:
		note = w.T("Checks are off")
	}
	if profile != "" {
		note = w.T("Profile %s", profile) + "  " + note
	}

	// installing installs one server, or every server icebath can install for an empty id, and shows what the install says under title.
	installing := func(id, title string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: title, Close: close,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					defer status.Reload()
					stream, err := lspService(conn).Install(ctx, &lspv1.InstallRequest{Profile: profile, Server: id, All: id == ""})
					if err != nil {
						return "", err
					}
					defer stream.Close()
					var outcome *lspv1.Outcome
					exit := int32(0)
					partial := ""
					for {
						ev, err := stream.Receive()
						if errors.Is(err, io.EOF) {
							break
						}
						if err != nil {
							return "", err
						}
						switch kind := ev.GetKind().(type) {
						case *lspv1.InstallEvent_Out:
							partial += kind.Out
							for {
								at := strings.IndexByte(partial, '\n')
								if at < 0 {
									break
								}
								tell(strings.TrimRight(partial[:at], "\r"))
								partial = partial[at+1:]
							}
						case *lspv1.InstallEvent_Err:
							tell(kind.Err)
						case *lspv1.InstallEvent_Outcome:
							outcome = kind.Outcome
						case *lspv1.InstallEvent_ExitCode:
							exit = kind.ExitCode
						}
					}
					if partial != "" {
						tell(partial)
					}
					setNeeds(outcome.GetNeeds())
					said := lspOutcomeWords(w, outcome)
					if exit != 0 {
						return "", errors.New(cmp.Or(said, w.T("The install did not finish.")))
					}
					return said, nil
				}})
		})
	}
	// missing are the servers that are not installed, which installing every server tries.
	var missing []string
	for _, s := range report.GetServers() {
		if s.GetPath() == "" {
			missing = append(missing, s.GetId())
		}
	}
	// install installs one server, or every server icebath can install for an empty id, once the user agrees to what it puts on the host.
	install := func(id string) {
		ask, detail, title := w.T("Install every language server icebath can install?"), w.List(missing...),
			w.T("Installing every language server icebath can install")
		about := w.T("icebath downloads the language server programs and installs them on the host, for this profile's code " +
			"checks. A server icebath cannot install says how to install it by hand.")
		if id != "" {
			ask, title = w.T("Install %s?", id), w.T("Installing %s", id)
			about = w.T("icebath downloads %s and installs it on the host, for this profile's code checks.", id)
			for _, s := range report.GetServers() {
				if s.GetId() == id {
					detail = s.GetDescription()
				}
			}
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: ask, Detail: detail, About: about, Action: w.T("Install"), Close: close,
				Run: func(context.Context) error {
					installing(id, title)
					return nil
				}})
		})
	}
	add := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Add a language server"), Action: w.T("Add"), Close: close,
				About: w.T("A language server you add checks the files with the extensions you give, starting with the next edit."),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Hint: "mylsp", Needed: true, Help: w.T("Lowercase letters, digits, - and _.")},
					{Key: "command", Label: w.T("Command"), Hint: "mylsp --stdio", Needed: true,
						Help: w.T("The command that starts it on the host.")},
					{Key: "types", Label: w.T("File extensions"), Hint: ".foo, .bar", Needed: true,
						Help: w.T("File extensions it checks, separated by commas or spaces.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					name := strings.TrimSpace(values["name"])
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*lspv1.AddResponse, error) {
						return lspService(conn).Add(ctx, &lspv1.AddRequest{Profile: profile, Name: name, Command: strings.TrimSpace(values["command"]),
							Types: strings.TrimSpace(values["types"]), RequestId: uuid.NewString()})
					})
					if err == nil {
						setAdded(name)
						setChosen(name)
						status.Reload()
					}
					return err
				}})
		})
	}
	stop := func() {
		run.Do(w.T("Language servers"), func(ctx context.Context, conn core.Conn) error {
			answer, err := lspService(conn).Stop(ctx, &lspv1.StopRequest{Profile: profile, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			said := w.T("No language server was running.")
			if n := answer.GetStopped(); n > 0 {
				said = w.N(n, "Stopped %d language server. It starts again on the next edit.", "Stopped %d language servers. They start again on the next edit.", n)
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Language servers"), Text: said, Key: "lsp"})
			return nil
		}, status.Reload)
	}
	trust := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Trust the folders the language servers skipped?"), Action: w.As("verb", "Trust"), Close: close,
				Detail: w.List(lspTilded(report.GetSkipped())...),
				About:  w.T("A language server runs the project's own toolchain in a folder it trusts, so trust only folders whose code you trust."),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*lspv1.TrustResponse, error) {
						return lspService(conn).Trust(ctx, &lspv1.TrustRequest{Profile: profile, RequestId: uuid.NewString()})
					})
					if err == nil {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Language servers"), Key: "lsp",
							Text: w.T("Trusted %s. The language servers check code there starting with the next edit.", w.List(answer.GetFolders()...))})
						status.Reload()
					}
					return err
				}})
		})
	}
	apply := func(need *lspv1.Need) {
		run.Do(w.T("Language servers"), func(ctx context.Context, conn core.Conn) error {
			answer, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Profile: profile, Key: need.GetSetting(),
				Value: need.GetValue()})
			if err == nil {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Language servers"), Key: "lsp",
					Text: strings.TrimSpace(w.T("Set %s to %s. Install again to use it.", need.GetSetting(), need.GetValue()) + " " + answer.GetNote())})
			}
			return err
		}, status.Reload)
	}
	pageActs := []kit.Action{
		{Key: "n", Title: w.T("add"), Run: add},
		{Key: "I", Title: w.T("install all"), Off: off(status.Ready && len(missing) == 0, w.T("Every language server is installed.")),
			Run: func() { install("") }},
		{Key: "x", Title: w.T("stop all"), Off: off(len(report.GetClients()) == 0, w.T("No language server runs.")), Run: stop},
		{Key: "T", Title: w.T("trust skipped folders"), Off: off(len(report.GetSkipped()) == 0, w.T("No folder was skipped.")),
			Run: trust},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.lsp") }},
		{Key: "R", Title: w.T("refresh"), Quiet: true, Run: status.Reload},
	}
	frame := kit.PageProps{Title: w.T("Language servers"), Note: note, Close: open.Close, Busy: run.Busy || (status.Loading && status.Ready),
		Actions: pageActs, Tab: tab, OnTab: setTab,
		Tabs: []kit.Tab{{ID: lspTabServers, Title: w.T("Servers"), Count: len(report.GetServers())}, {ID: lspTabChecks, Title: w.T("Checks"),
			Count: len(report.GetWarnings()) + len(report.GetSkipped())}}}

	if tab == lspTabChecks {
		var body m.Node
		switch {
		case !status.Ready && status.Problem == "":
			body = kit.Empty(kit.EmptyProps{Loading: true})
		case !status.Ready:
			body = kit.Empty(kit.EmptyProps{Problem: status.Problem})
		default:
			body = lspChecks(th, w, report, needs, apply, pageActs)
		}
		return m.Box(m.Props{Key: lspTabChecks, Style: kit.Fill()}, kit.Page(frame, body))
	}
	disabled := report.GetDisabled()
	return m.Box(m.Props{Key: lspTabServers, Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*lspv1.Server]{
		Page:   frame,
		ID:     "lsp-servers",
		Items:  report.GetServers(),
		Choose: chosen,
		Chosen: func(s *lspv1.Server) {
			// A server the view just added is asked for before the list has it, so the list keeps asking for it until then.
			if added != "" && !slices.ContainsFunc(report.GetServers(), func(held *lspv1.Server) bool { return held.GetId() == added }) {
				return
			}
			setAdded("")
			setChosen(s.GetId())
		},
		Empty: kit.EmptyProps{Loading: !status.Ready && status.Problem == "", Problem: status.Problem, Title: w.T("No language servers"),
			About:  w.T("A language server checks the code the agent writes and tells it what is wrong right after each edit."),
			Action: &kit.Action{Title: w.T("Add a language server"), Run: add}},
		Row: func(s *lspv1.Server) kit.Row {
			turned := slices.Contains(disabled, s.GetId())
			// The badge is the first kind of file the server checks, short enough to leave the note its room.
			row := kit.Row{Key: s.GetId(), Title: s.GetId(), Note: s.GetState(), Tone: lspTone(s, turned), Dim: turned,
				Badge: strings.Join(s.GetExtensions()[:min(1, len(s.GetExtensions()))], " "), Group: w.T("Built in"),
				Find: s.GetDescription() + " " + strings.Join(s.GetExtensions(), " ")}
			if n := len(s.GetRunning()); n > 0 {
				row.Note = strings.TrimSpace(row.Note + "  " + w.N(n, "in %d folder", "in %d folders", n))
			}
			if s.GetAdded() {
				row.Group = w.T("Yours")
			}
			return row
		},
		Detail: func(s *lspv1.Server) m.Node {
			path := s.GetPath()
			if s.GetId() == chosen && which.Value != nil {
				path = which.Value.GetPath()
			}
			return lspDetail(th, w, report, s, path, needs, apply)
		},
		Actions: func(s *lspv1.Server) []kit.Action {
			id := s.GetId()
			on := !slices.Contains(disabled, id)
			missing := s.GetPath() == ""
			path := s.GetPath()
			if id == chosen && which.Value != nil {
				path = cmp.Or(which.Value.GetPath(), path)
			}
			turn := func() {
				run.Do(w.T("Language servers"), func(ctx context.Context, conn core.Conn) error {
					_, err := lspService(conn).Turn(ctx, &lspv1.TurnRequest{Profile: profile, Server: id, On: !on})
					return err
				}, status.Reload)
			}
			remove := w.T("remove")
			title, about, action := w.T("Remove the language server %s?", id), w.T("Its command and its settings are removed."), w.T("Remove")
			if !s.GetAdded() {
				remove = w.T("reset")
				title, about, action = w.T("Reset %s?", id), w.T("Your changes to it are cleared, and it works the way icebath ships it."), w.T("Reset")
			}
			// Enter runs the main action: installing a server icebath can install, and turning an installed one on or off.
			return []kit.Action{
				{Key: "i", Title: w.T("install"), Main: missing && s.GetInstallable(), Quiet: !s.GetInstallable(),
					Off: off(!s.GetInstallable(), cmp.Or(s.GetInstall(), w.T("icebath cannot install it. It is installed already, or by hand."))),
					Run: func() { install(id) }},
				{Key: "space", Title: mcpSwitchWord(w, on), Main: !missing, Run: turn},
				{Key: "c", Title: w.T("copy the program"), Quiet: true, Off: off(path == "", w.T("It is not installed.")), Run: func() {
					mcpCopy(app, clip, path, w.T("Copied program path to clipboard."))
				}},
				{Key: "d", Title: remove, Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: title, About: about, Action: action, Danger: true, Close: close,
							Run: func(ctx context.Context) error {
								_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*lspv1.RemoveResponse, error) {
									return lspService(conn).Remove(ctx, &lspv1.RemoveRequest{Profile: profile, Server: id, RequestId: uuid.NewString()})
								})
								if err == nil {
									status.Reload()
								}
								return err
							}})
					})
				}},
			}
		},
	}))
})

// lspDetail draws one language server in full: the files it checks, its program, the folders it runs in, fails in or skips, its
// processes, and the problems that block its install. path is its program, which Which finds.
func lspDetail(th m.Theme, w *lang.Language, report *lspv1.StatusResponse, s *lspv1.Server, path string, needs []*lspv1.Need,
	apply func(*lspv1.Need)) m.Node {
	id := s.GetId()
	var processes []string
	for _, client := range report.GetClients() {
		if client.GetServer() != id {
			continue
		}
		line := kit.Tilde(client.GetRoot()) + "  " + client.GetState()
		if folders := client.GetFolders(); len(folders) > 0 {
			tilded := make([]string, 0, len(folders))
			for _, folder := range folders {
				tilded = append(tilded, kit.Tilde(folder))
			}
			line += "  " + w.T("with %s", w.List(tilded...))
		}
		processes = append(processes, line)
	}
	var blocked []m.Node
	for n, need := range needs {
		if !slices.Contains(need.GetServers(), id) {
			continue
		}
		blocked = append(blocked, lspNeed(th, w, need, "lsp-need-"+id+"-"+strconv.Itoa(n), apply))
	}
	safe := w.T("Waits until the folder is trusted")
	if s.GetUntrustedSafe() {
		safe = w.T("Runs there")
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, id, s.GetDescription()),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: s.GetState(), Tone: lspTone(s, slices.Contains(report.GetDisabled(), id))},
			{Name: w.As("verb", "Checks"), Value: strings.Join(s.GetExtensions(), " ")},
			{Name: w.T("Program"), Value: kit.Tilde(path), Code: true},
			{Name: w.T("Command"), Value: s.GetCommand(), Code: true},
			{Name: w.T("Fallback for"), Value: s.GetStandsInFor()},
			{Name: w.T("Untrusted folders"), Value: safe},
			{Name: w.T("Tries again"), Value: off(len(s.GetFailed()) > 0, cmp.Or(s.GetRetry(), w.T("Not until icebath starts again")))},
		}),
		kit.Part(th, w.T("How to install it"), kit.Quiet(th, s.GetInstall())),
		kit.Part(th, w.T("Install blockers"), blocked...),
		kit.Part(th, w.T("Runs in"), kit.Items(th, core.ToneGood, lspTilded(s.GetRunning())...)),
		kit.Part(th, w.T("Failed in"), kit.Items(th, core.ToneError, lspTilded(s.GetFailed())...)),
		kit.Part(th, w.T("Skipped, as these folders are not trusted"), kit.Items(th, core.ToneWarn, lspTilded(s.GetSkipped())...),
			kit.Quiet(th, off(len(s.GetSkipped()) > 0, w.T("Trust them to let them run.")))),
		kit.Part(th, w.T("Left to the project's own checker"), kit.Items(th, core.ToneInfo, lspTilded(s.GetDeclined())...)),
		kit.Part(th, w.T("Processes"), kit.Items(th, core.ToneInfo, processes...)),
	)
}

// lspChecks draws how the profile's language servers check code as a whole: the settings they run with, the warnings, the folders
// they skip, trust and leave out, their processes, and what blocks an install.
func lspChecks(th m.Theme, w *lang.Language, report *lspv1.StatusResponse, needs []*lspv1.Need, apply func(*lspv1.Need),
	actions []kit.Action) m.Node {
	wait := report.GetWaitMode()
	switch wait {
	case "document":
		wait = w.T("Reports on the edited file")
	case "full":
		wait = w.T("Reports on the whole project")
	}
	warmup := w.T("None")
	if seconds := report.GetWarmupTimeout(); seconds > 0 {
		warmup = kit.Took(lspSeconds(seconds))
	}
	retry := w.T("Not until icebath starts again")
	if seconds := report.GetBrokenRetrySeconds(); seconds > 0 {
		retry = w.T("After %s", kit.Took(lspSeconds(seconds)))
	}
	var processes []string
	for _, client := range report.GetClients() {
		processes = append(processes, client.GetServer()+"  "+kit.Tilde(client.GetRoot())+"  "+client.GetState())
	}
	var broken []string
	for _, pair := range report.GetBroken() {
		broken = append(broken, pair.GetServer()+"  "+kit.Tilde(pair.GetRoot()))
	}
	var untrusted []string
	for _, pair := range report.GetUntrustedSkipped() {
		untrusted = append(untrusted, pair.GetServer()+"  "+kit.Tilde(pair.GetRoot()))
	}
	var blocked []m.Node
	for n, need := range needs {
		blocked = append(blocked, lspNeed(th, w, need, "lsp-need-"+strconv.Itoa(n), apply))
	}
	invalid := ""
	if report.GetExcludeRootsInvalid() {
		invalid = w.T("The excluded folders setting is not a list of folders, so every folder is skipped.")
	}
	state, tone := w.T("Off. The agent's edits are not checked."), core.ToneWarn
	if report.GetChecking() {
		state, tone = w.T("On. Each edit waits for what the language servers say about it."), core.ToneGood
	}
	return kit.Scroll("lsp-checks",
		kit.Heading(th, w.T("Code checks"), w.T("After each edit the agent makes, a language server tells it what is wrong in the code.")),
		kit.Facts([]kit.Fact{
			{Name: w.T("Checks"), Value: state, Tone: tone},
			{Name: w.T("Installs when needed"), Value: w.OnOff(report.GetInstallWhenNeeded())},
			{Name: w.T("An edit waits for"), Value: wait},
			{Name: w.T("It waits at most"), Value: kit.Took(lspSeconds(report.GetWaitTimeout()))},
			{Name: w.T("Extra wait at start"), Value: warmup},
			{Name: w.T("Retries a failed server"), Value: retry},
		}),
		kit.Part(th, w.T("Warnings"), kit.Items(th, core.ToneWarn, report.GetWarnings()...)),
		kit.Part(th, w.T("Skipped, as these folders are not trusted"), kit.Items(th, core.ToneWarn, lspTilded(report.GetSkipped())...),
			kit.Items(th, core.ToneInfo, untrusted...)),
		kit.Part(th, w.T("Failed, and tried again later"), kit.Items(th, core.ToneError, broken...)),
		kit.Part(th, w.T("Install blockers"), blocked...),
		kit.Part(th, w.T("Processes"), kit.Items(th, core.ToneInfo, processes...)),
		kit.Part(th, w.T("Trusted folders"), kit.Items(th, core.ToneGood, lspTilded(report.GetTrustedWorkspaces())...)),
		kit.Part(th, w.T("Excluded folders"), kit.Items(th, core.ToneInfo, report.GetExcludeRoots()...),
			kit.Quiet(th, invalid)),
		kit.Buttons("lsp-checks-act", actions...),
	)
}

// lspNeed draws a problem that blocks installing some servers, with the setting that gets around it when there is one.
func lspNeed(th m.Theme, w *lang.Language, need *lspv1.Need, id string, apply func(*lspv1.Need)) m.Node {
	rows := []m.Node{kit.Items(th, core.ToneWarn, need.GetText())}
	if need.GetByHand() {
		rows = append(rows, kit.Quiet(th, w.T("It is installed by hand.")))
	}
	if need.GetSetting() != "" {
		rows = append(rows, kit.Buttons(id, kit.Action{Title: w.T("Set %s to %s", need.GetSetting(), need.GetValue()), Run: func() { apply(need) }}))
	}
	return m.Col(m.Props{Key: id, Style: m.NewStyle().WPct(100)}, rows...)
}

// lspTone is how a language server is doing, which its mark shows: good once it is installed, and quiet while it is off or missing.
// off says it is turned off.
func lspTone(s *lspv1.Server, off bool) core.Tone {
	switch {
	case off:
		return core.ToneInfo
	case len(s.GetFailed()) > 0:
		return core.ToneError
	case len(s.GetSkipped()) > 0:
		return core.ToneWarn
	case len(s.GetRunning()) > 0 || s.GetPath() != "":
		return core.ToneGood
	}
	return core.ToneInfo
}

// lspOutcomeWords says what an install did: the servers installed or there already, and what still blocks the others.
func lspOutcomeWords(w *lang.Language, outcome *lspv1.Outcome) string {
	var lines []string
	for _, done := range outcome.GetInstalled() {
		if done.GetAlready() {
			lines = append(lines, w.T("%s was installed already, at %s.", done.GetServer(), kit.Tilde(done.GetPath())))
		} else {
			lines = append(lines, w.T("%s is installed, at %s.", done.GetServer(), kit.Tilde(done.GetPath())))
		}
	}
	if said := outcome.GetDone(); said != "" && len(lines) == 0 {
		lines = append(lines, said)
	}
	for _, need := range outcome.GetNeeds() {
		lines = append(lines, need.GetText())
	}
	return strings.Join(lines, "\n")
}

// lspTilded returns folders with the home folder written as "~".
func lspTilded(folders []string) []string {
	out := make([]string, 0, len(folders))
	for _, folder := range folders {
		out = append(out, kit.Tilde(folder))
	}
	return out
}

// lspSeconds returns a number of seconds as a length of time.
func lspSeconds(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

// lspServerStamp returns a stable fingerprint for the chosen server's install/command state so unrelated status reloads do not refetch Which.
func lspServerStamp(report *lspv1.StatusResponse, id string) string {
	if report == nil || id == "" {
		return ""
	}
	for _, s := range report.GetServers() {
		if s.GetId() == id {
			return s.GetPath() + "\x00" + s.GetCommand() + "\x00" + s.GetState()
		}
	}
	return ""
}

// lspService returns the language server service at conn.
func lspService(conn core.Conn) lspv1connect.LspServiceClient {
	return lspv1connect.NewLspServiceClient(conn)
}
