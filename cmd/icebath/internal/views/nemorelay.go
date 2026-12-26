package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	nemorelayv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/nemorelay/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/nemorelay/v1/nemorelayv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// nemorelayView shows the profile's NeMo Relay runtime, its plugins, its plugins file and its log.
func nemorelayView() View {
	return View{
		Target: "nemorelay", Title: "NeMo Relay", About: "The plugin runtime that sees and changes prompts, replies and tool calls",
		Group: GroupSystem, Words: "nemo relay plugins guardrails runtime python middleware",
		Render: func(open Open) m.Node { return nemorelayPage(open) },
	}
}

// The NeMo Relay view's tabs.
const (
	// nemorelayTabStatus shows the runtime
	nemorelayTabStatus = "status"
	// nemorelayTabPlugins lists the plugins
	nemorelayTabPlugins = "plugins"
	// nemorelayTabFile shows the plugins file and its validation
	nemorelayTabFile = "file"
	// nemorelayTabLog shows the end of the runtime's log
	nemorelayTabLog = "log"
)

// How much of the runtime's log the view reads.
const (
	// nemorelayLogLines is how many lines of the log the view reads at first
	nemorelayLogLines = 200
	// nemorelayLogMost caps how many lines the view reads
	nemorelayLogMost = 1000
)

// nemorelayStream is the stream of steps Switch and Reinstall send.
type nemorelayStream interface {
	// Receive returns the next step, and io.EOF once the stream ended
	Receive() (*nemorelayv1.SwitchEvent, error)
	// Close ends the stream
	Close() error
}

// nemorelayPage draws the profile's NeMo Relay runtime and how it is doing, its plugins, its plugins file and its log, and turns it on
// and off, restarts and reinstalls it, keeps plugins out or lets them run, and edits the plugins file.
var nemorelayPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	_, words := programsWords(open.Argument)
	verb := ""
	if len(words) > 0 {
		verb = strings.ToLower(words[0])
	}
	first := nemorelayTabStatus
	switch verb {
	case "plugins", "keep", "run":
		first = nemorelayTabPlugins
	case "log":
		first = nemorelayTabLog
	}
	lines := nemorelayLogLines
	if verb == "log" && len(words) > 1 {
		if n, err := strconv.Atoi(words[1]); err == nil && n > 0 {
			lines = min(n, nemorelayLogMost)
		}
	}
	tab, setTab := m.UseState(c, first)
	count, setCount := m.UseState(c, lines)
	draft, setDraft := m.UseState(c, (*nemorelayv1.PluginsResponse)(nil))
	status, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*nemorelayv1.StatusResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowNemoRelay(ctx, &nemorelayv1.ProfileRequest{}, each, icebath.FollowOptions{}).Stop
	})
	filing := tab == nemorelayTabFile
	file := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*nemorelayv1.PluginsResponse, error) {
		if !filing {
			return nil, nil
		}
		return nemorelayv1connect.NewNemoRelayServiceClient(conn).Plugins(ctx, &nemorelayv1.ProfileRequest{})
	}, nil, filing)
	logging := tab == nemorelayTabLog
	logged := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*nemorelayv1.LogResponse, error) {
		if !logging {
			return nil, nil
		}
		return nemorelayv1connect.NewNemoRelayServiceClient(conn).Log(ctx, &nemorelayv1.LogRequest{Lines: int32(count)})
	}, nil, logging, count)
	standing := status.GetStanding()

	stream := func(title string, opening func(ctx context.Context, service nemorelayv1connect.NemoRelayServiceClient) (nemorelayStream, error)) {
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: title, Close: close,
				Run: func(ctx context.Context, conn core.Conn, tell func(line string)) (string, error) {
					return nemorelayFollow(ctx, conn, w, opening, tell)
				}})
		})
	}
	toggle := func() {
		on := !standing.GetOn()
		question, action := w.T("Turn NeMo Relay off?"), w.T("Turn off")
		about := w.T("The runtime stops, and prompts, replies and tool calls no longer go through its plugins.")
		if on {
			question, action = w.T("Turn NeMo Relay on?"), w.T("Turn on")
			about = cmp.Or(standing.GetWarning(), w.T("Plugins are code from others that reads and changes every prompt, reply and tool call."))
		}
		// The server's question already says what plugins can do, so it reads instead of the view's own words under the short title.
		if asked := standing.GetConfirm(); asked != "" {
			about = asked
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: question, About: about, Action: action, Danger: on, Close: close,
				Run: func(context.Context) error {
					title := w.T("Turn NeMo Relay off")
					if on {
						title = w.T("Turn NeMo Relay on")
					}
					stream(title, func(ctx context.Context, service nemorelayv1connect.NemoRelayServiceClient) (nemorelayStream, error) {
						return service.Switch(ctx, &nemorelayv1.SwitchRequest{On: on})
					})
					return nil
				}})
		})
	}
	restart := func() {
		run.Do(w.T("NeMo Relay"), func(ctx context.Context, conn core.Conn) error {
			answer, err := nemorelayv1connect.NewNemoRelayServiceClient(conn).Restart(ctx, &nemorelayv1.RestartRequest{RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			if said := answer.GetMessage(); said != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("NeMo Relay"), Text: said, Key: "nemorelay"})
			}
			return nil
		})
	}
	reinstall := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Reinstall the NeMo Relay runtime?"), Action: w.T("Reinstall"), Close: close,
				About: w.T("Its Python environment is installed again from the pinned versions, and its programs run again."),
				Run: func(context.Context) error {
					stream(w.T("Reinstall NeMo Relay"), func(ctx context.Context, service nemorelayv1connect.NemoRelayServiceClient) (nemorelayStream, error) {
						return service.Reinstall(ctx, &nemorelayv1.ProfileRequest{})
					})
					return nil
				}})
		})
	}
	keep := func(plugin *nemorelayv1.Plugin, out bool) {
		name := plugin.GetName()
		do := func(ctx context.Context) error {
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*nemorelayv1.ChangeResponse, error) {
				return nemorelayv1connect.NewNemoRelayServiceClient(conn).Keep(ctx, &nemorelayv1.KeepRequest{Name: name, Off: out})
			})
			if err != nil {
				return err
			}
			if said := answer.GetMessage(); said != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("NeMo Relay"), Text: said, Key: "nemorelay-keep"})
			}
			file.Reload()
			return nil
		}
		if out {
			run.Do(w.T("NeMo Relay"), func(ctx context.Context, _ core.Conn) error { return do(ctx) })
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Let %s run?", cmp.Or(plugin.GetTitle(), name)), Danger: true, Action: w.T("Let it run"),
				About: cmp.Or(standing.GetWarning(), w.T("Plugins are code from others that reads and changes every prompt, reply and tool call.")),
				Close: close, Run: do})
		})
	}
	// edit opens the plugins file, or the edit checked last, in a form that saves it, or only checks it when check is set.
	edit := func(check bool) {
		held := file.Value
		if draft != nil {
			held = draft
		}
		title, action := w.T("Edit the plugins file"), w.T("Save")
		about := w.T("The file is checked first, and a file with an error is not saved. Saving restarts a running runtime with it.")
		if check {
			title, action = w.T("Check an edited plugins file"), w.T("Check")
			about = w.T("The edit is checked and kept here to save later, and the file does not change.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: title, Action: action, Close: close, About: about,
				Fields: []kit.Field{
					{Key: "text", Label: kit.Tilde(cmp.Or(file.Value.GetFile(), standing.GetPluginsFile())), Kind: kit.FieldLong, Value: held.GetText()},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*nemorelayv1.PluginsResponse, error) {
						return nemorelayv1connect.NewNemoRelayServiceClient(conn).Save(ctx, &nemorelayv1.SaveRequest{Text: values["text"], Check: check})
					})
					if err != nil {
						return err
					}
					if check {
						setDraft(answer)
						setTab(nemorelayTabFile)
						return nil
					}
					if !answer.GetSaved() {
						return errors.New(cmp.Or(answer.GetMessage(), answer.GetFailure(), w.T("The file was not saved.")))
					}
					setDraft(nil)
					if said := answer.GetMessage(); said != "" {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("NeMo Relay"), Text: said, Key: "nemorelay-file"})
					}
					file.Reload()
					return nil
				}})
		})
	}

	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !ready {
			return nil
		}
		acted.Current = true
		switch verb {
		case "on":
			if !standing.GetOn() {
				toggle()
			}
		case "off":
			if standing.GetOn() {
				toggle()
			}
		case "restart":
			restart()
		case "reinstall":
			reinstall()
		case "keep", "run":
			if len(words) > 1 {
				for _, plugin := range standing.GetPlugins() {
					if plugin.GetName() == words[1] {
						keep(plugin, verb == "keep")
					}
				}
			}
		}
		return nil
	}, ready)

	switchTitle := w.T("turn on")
	if standing.GetOn() {
		switchTitle = w.T("turn off")
	}
	running := off(!standing.GetOn(), w.T("NeMo Relay is off for this profile."))
	absent := off(standing.GetInstalled() == "absent", w.T("The runtime is not installed yet. Turning NeMo Relay on installs it."))
	common := []kit.Action{
		{Key: "space", Title: switchTitle, Run: toggle},
		{Key: "x", Title: w.T("restart"), Off: running, Run: restart},
		{Key: "i", Title: w.T("reinstall"), Off: absent, Run: reinstall},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("nemo_relay") }},
	}
	tabs := []kit.Tab{
		{ID: nemorelayTabStatus, Title: w.T("Runtime")},
		{ID: nemorelayTabPlugins, Title: w.T("Plugins"), Count: len(standing.GetPlugins())},
		{ID: nemorelayTabFile, Title: w.T("Plugins file")},
		{ID: nemorelayTabLog, Title: w.T("Log")},
	}
	frame := func(actions ...kit.Action) kit.PageProps {
		return kit.PageProps{Title: w.T("NeMo Relay"), Note: kit.OneLine(standing.GetHeadline()), Tabs: tabs, Tab: tab, OnTab: setTab,
			Close: open.Close, Busy: run.Busy || file.Loading || logged.Loading, Actions: append(actions, common...)}
	}
	if !ready {
		return kit.Page(frame(), kit.Empty(kit.EmptyProps{Loading: true}))
	}
	named := ""
	if len(words) > 1 && (verb == "keep" || verb == "run") {
		named = words[1]
	}

	switch tab {
	case nemorelayTabPlugins:
		return kit.Browse(kit.BrowseProps[*nemorelayv1.Plugin]{
			Page:   frame(),
			ID:     "nemorelay-plugins",
			Items:  standing.GetPlugins(),
			Choose: named,
			Empty: kit.EmptyProps{Title: w.T("No plugins"),
				About:  w.T("The plugins file lists the plugins the runtime loads. Edit it to add a plugin."),
				Action: &kit.Action{Title: w.T("open the plugins file"), Run: func() { setTab(nemorelayTabFile) }}},
			Row: func(plugin *nemorelayv1.Plugin) kit.Row {
				row := kit.Row{Key: plugin.GetName(), Title: cmp.Or(plugin.GetTitle(), plugin.GetName()), Note: kit.OneLine(plugin.GetSaid()),
					Tone: nemorelayPluginTone(plugin.GetState()), Find: plugin.GetKind()}
				switch plugin.GetState() {
				case "kept_off", "off", "not_selected":
					row.Dim = true
				}
				if plugin.GetKeptOff() {
					row.Badge = w.T("kept out")
				}
				return row
			},
			Detail: func(plugin *nemorelayv1.Plugin) m.Node {
				what := w.T("A component")
				if plugin.GetDynamic() {
					what = w.T("A dynamic plugin")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(plugin.GetTitle(), plugin.GetName()), plugin.GetSaid()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Name"), Value: plugin.GetName(), Code: true},
						{Name: w.T("Kind"), Value: plugin.GetKind()},
						{Name: w.T("Plugin type"), Value: what},
						{Name: w.T("Loaded"), Value: programsYes(w, plugin.GetOn()), Tone: nemorelayPluginTone(plugin.GetState())},
						{Name: w.T("This profile"), Value: off(plugin.GetKeptOff(), w.T("Keeps it out"))},
						{Name: w.T("Failure"), Value: plugin.GetFailure(), Tone: core.ToneError},
					}),
				)
			},
			Actions: func(plugin *nemorelayv1.Plugin) []kit.Action {
				if plugin.GetKeptOff() {
					return []kit.Action{{Key: "enter", Title: w.T("let it run"), Main: true, Run: func() { keep(plugin, false) }}}
				}
				return []kit.Action{{Key: "enter", Title: w.T("keep out"), Main: true, Run: func() { keep(plugin, true) }}}
			},
		})
	case nemorelayTabFile:
		reading := off(!file.Ready || file.Value == nil, w.T("Still loading the plugins file."))
		return kit.Page(frame(
			kit.Action{Key: "e", Title: w.T("edit"), Main: true, Off: reading, Run: func() { edit(false) }},
			kit.Action{Key: "t", Title: w.T("check an edit"), Off: reading, Run: func() { edit(true) }},
			kit.Action{Key: "R", Title: w.T("refresh"), Run: file.Reload},
		), nemorelayFile(w, th, file, draft, func() { setDraft(nil) }))
	case nemorelayTabLog:
		more := kit.Action{Key: "m", Title: w.T("more lines"), Off: off(count >= nemorelayLogMost, w.T("The view reads at most %d lines.", nemorelayLogMost)),
			Run: func() { setCount(min(nemorelayLogMost, count*2)) }}
		page := frame(more, kit.Action{Key: "R", Title: w.T("refresh"), Run: logged.Reload})
		if !logged.Ready || logged.Value == nil || strings.TrimSpace(logged.Value.GetText()) == "" {
			return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: (!logged.Ready || logged.Value == nil) && logged.Problem == "",
				Problem: logged.Problem, Title: w.T("No log lines yet"), About: logged.Value.GetMessage()}))
		}
		// The note says which file the lines come from, which the empty log already says in its own words.
		page.Note = kit.Tilde(logged.Value.GetPath())
		shown := strings.Split(logged.Value.GetText(), "\n")
		for n := range shown {
			shown[n] = kit.Clean(shown[n])
		}
		return kit.Page(page, m.Stream(m.StreamProps{ID: "nemorelay-log", Lines: shown, SoftWrap: true, Searchable: true, AutoFocus: true,
			Style: kit.Fill()}))
	}
	return kit.Page(frame(), kit.Scroll("nemorelay", nemorelayStatus(w, th, standing, restart)...))
})

// nemorelayFollow follows a Switch or Reinstall stream to its last step, and returns how the work ended.
func nemorelayFollow(ctx context.Context, conn core.Conn, w *lang.Language,
	opening func(ctx context.Context, service nemorelayv1connect.NemoRelayServiceClient) (nemorelayStream, error), tell func(line string)) (string, error) {
	stream, err := opening(ctx, nemorelayv1connect.NewNemoRelayServiceClient(conn))
	if err != nil {
		return "", err
	}
	defer stream.Close()
	for {
		event, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return "", errors.New(w.T("The work ended before it said how it went."))
		}
		if err != nil {
			return "", err
		}
		if !event.GetDone() {
			tell(kit.Clean(event.GetLine()))
			continue
		}
		if event.GetOk() {
			return event.GetLine(), nil
		}
		return "", errors.New(cmp.Or(event.GetLine(), w.T("The work failed.")))
	}
}

// nemorelayPluginTone returns the tone for drawing a plugin's effective state.
func nemorelayPluginTone(state string) core.Tone {
	switch state {
	case "loaded":
		return core.ToneGood
	case "failed":
		return core.ToneError
	case "refused":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// nemorelayInstalledTone returns the tone for drawing the state of the runtime's Python environment.
func nemorelayInstalledTone(installed string) core.Tone {
	switch installed {
	case "current":
		return core.ToneGood
	case "outdated":
		return core.ToneWarn
	case "broken", "unsupported":
		return core.ToneError
	}
	return core.ToneInfo
}

// nemorelayStatus draws the runtime: its state and phase, its versions and environment, what its plugins do, its activity, its recent
// failures and the plugin events it heard.
func nemorelayStatus(w *lang.Language, th m.Theme, standing *nemorelayv1.Standing, restart func()) []m.Node {
	pid := ""
	if standing.GetPid() > 0 {
		pid = strconv.Itoa(int(standing.GetPid()))
	}
	pluginsTone := core.ToneInfo
	switch standing.GetPluginsState() {
	case "active":
		pluginsTone = core.ToneGood
	case "failed", "refused":
		pluginsTone = core.ToneError
	case "foreign":
		pluginsTone = core.ToneWarn
	}
	counts := standing.GetCounts()
	var restartNeeded m.Node
	if standing.GetRestartNeeded() {
		restartNeeded = m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Items(th, core.ToneWarn, cmp.Or(standing.GetRestartSaid(), w.T("Restart NeMo Relay to apply the plugin changes."))),
			kit.Buttons("nemorelay-restart", kit.Action{Title: w.T("restart"), Main: true, Run: restart}))
	}
	failures := standing.GetFailures()
	lines := make([]string, 0, len(failures))
	for n := len(failures) - 1; n >= 0; n-- {
		failure := failures[n]
		lines = append(lines, strings.TrimSpace(programsWhen(w, programsAt(failure.GetAt()))+"  "+kit.OneLine(failure.GetWhat())))
	}
	heard := standing.GetEventCounts()
	tally := make([]kit.Fact, 0, len(heard))
	for _, kind := range slices.Sorted(maps.Keys(heard)) {
		tally = append(tally, kit.Fact{Name: kind, Value: w.Number(heard[kind])})
	}
	var tallied m.Node
	if len(tally) > 0 {
		tallied = kit.Facts(tally)
	}
	events := standing.GetEvents()
	recent := make([]string, 0, min(len(events), 12))
	for n := len(events) - 1; n >= 0 && len(recent) < 12; n-- {
		event := events[n]
		recent = append(recent, strings.TrimSpace(strings.Join(slices.DeleteFunc([]string{event.GetAt(), event.GetKind(), event.GetName(),
			event.GetCategory()}, func(part string) bool { return part == "" }), "  ")))
	}
	activity := []kit.Fact{
		{Name: w.As("noun", "Starts"), Value: programsCount(w, int64(counts.GetStarts()))},
		{Name: w.T("Exits nobody asked for"), Value: programsCount(w, int64(counts.GetExits())), Tone: core.ToneWarn},
		{Name: w.T("Tool calls"), Value: programsCount(w, int64(counts.GetTools()))},
		{Name: w.T("Model requests"), Value: programsCount(w, int64(counts.GetModels()))},
		{Name: w.T("Streamed requests"), Value: programsCount(w, int64(counts.GetStreams()))},
		{Name: w.T("Refused by a plugin"), Value: programsCount(w, int64(counts.GetRefusals())), Tone: core.ToneWarn},
		{Name: w.T("Went ahead without it"), Value: programsCount(w, int64(counts.GetFallbacks())), Tone: core.ToneWarn},
		{Name: w.T("Recording steps lost"), Value: programsCount(w, int64(counts.GetLost())), Tone: core.ToneWarn},
	}
	var active m.Node
	if slices.ContainsFunc(activity, func(fact kit.Fact) bool { return fact.Value != "" }) {
		active = kit.Facts(activity)
	}
	return []m.Node{
		kit.Heading(th, w.T("Plugin runtime"), standing.GetWhy()),
		restartNeeded,
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: standing.GetHeadline(), Tone: langfuseMark(standing.GetMark())},
			{Name: w.T("Phase"), Value: cmp.Or(standing.GetPhaseSaid(), standing.GetPhase())},
			{Name: w.T("Since"), Value: programsWhen(w, programsAt(standing.GetSince()))},
			{Name: w.T("Starts again"), Value: programsWhen(w, programsAt(standing.GetNextStart()))},
			{Name: w.T("Process"), Value: pid},
			{Name: w.T("NeMo Relay"), Value: standing.GetRelay()},
			{Name: w.T("Python"), Value: standing.GetPython()},
			{Name: w.T("Environment"), Value: cmp.Or(standing.GetInstalledSaid(), standing.GetInstalled()), Tone: nemorelayInstalledTone(standing.GetInstalled())},
			{Name: w.T("Cannot install here"), Value: standing.GetUnsupported(), Tone: core.ToneError},
			{Name: w.T("Plugins"), Value: cmp.Or(standing.GetPluginsSaid(), standing.GetPluginsState()), Tone: pluginsTone},
			{Name: w.T("Sessions open"), Value: programsCount(w, int64(standing.GetSessions()))},
			{Name: w.T("Plugins file"), Value: kit.Tilde(standing.GetPluginsFile()), Code: true},
		}),
		kit.Part(th, w.T("Plugin access"), kit.Quiet(th, standing.GetWarning())),
		kit.Part(th, w.T("Activity since icebath started"), active),
		kit.Part(th, w.T("Configuration files, lowest first"), kit.Items(th, core.ToneInfo, standing.GetConfigPaths()...)),
		kit.Part(th, w.T("Recent failures, newest first"), kit.Items(th, core.ToneError, lines...)),
		kit.Part(th, w.T("Plugin events heard"), tallied, kit.Items(th, core.ToneInfo, recent...)),
	}
}

// nemorelayFile draws the plugins file, what the runtime's validation found in it, and the last check on an unsaved edit, which discard
// drops.
func nemorelayFile(w *lang.Language, th m.Theme, file kit.Load[*nemorelayv1.PluginsResponse], draft *nemorelayv1.PluginsResponse,
	discard func()) m.Node {
	if file.Problem != "" || !file.Ready || file.Value == nil {
		return kit.Empty(kit.EmptyProps{Loading: file.Problem == "", Problem: file.Problem})
	}
	answer := file.Value
	parts := []m.Node{
		kit.Heading(th, kit.Tilde(answer.GetFile()), off(!answer.GetExists(), w.T("The file does not exist yet. Saving an edit makes it."))),
		kit.Items(th, core.ToneError, answer.GetFailure()),
		kit.Quiet(th, answer.GetMessage()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Routes calls"), Value: off(answer.GetManaged(), w.T("At least one active plugin routes tool calls or model requests through NeMo Relay"))},
			{Name: w.T("Plugins"), Value: programsCount(w, int64(len(answer.GetPlugins())))},
		}),
		nemorelayDiagnostics(w, th, w.T("Validation findings"), answer.GetDiagnostics()),
	}
	if draft != nil {
		// The check is good news only when the runtime validated the edit without an error. A runtime that is off validates nothing, and
		// its words about that stay neutral.
		tone := core.ToneInfo
		erred := slices.ContainsFunc(draft.GetDiagnostics(), func(one *nemorelayv1.Diagnostic) bool { return one.GetLevel() == "error" })
		switch {
		case draft.GetFailure() != "" || erred:
			tone = core.ToneError
		case len(draft.GetDiagnostics()) > 0:
			tone = core.ToneGood
		}
		parts = append(parts, kit.Part(th, w.T("Checked edit, not saved"),
			kit.Items(th, tone, cmp.Or(draft.GetMessage(), draft.GetFailure())),
			nemorelayDiagnostics(w, th, w.T("Check findings"), draft.GetDiagnostics()),
			kit.Quiet(th, w.T("Use edit to save this draft, or check an edit to revise and check it again.")),
			kit.Buttons("nemorelay-draft", kit.Action{Title: w.T("discard this edit"), Run: discard})))
	}
	parts = append(parts, kit.Part(th, w.T("The file"), kit.Block(th, answer.GetText())))
	return kit.Scroll("nemorelay-file", parts...)
}

// nemorelayDiagnostics draws the findings from validating the plugins file under title, errors first.
func nemorelayDiagnostics(w *lang.Language, th m.Theme, title string, diagnostics []*nemorelayv1.Diagnostic) m.Node {
	var errs, warns []string
	for _, one := range diagnostics {
		where := strings.Trim(strings.Join([]string{one.GetComponent(), one.GetField()}, "."), ".")
		line := one.GetMessage()
		if where != "" {
			line = w.T("%s: %s", where, line)
		}
		if one.GetLevel() == "error" {
			errs = append(errs, line)
			continue
		}
		warns = append(warns, line)
	}
	return kit.Part(th, title, kit.Items(th, core.ToneError, errs...), kit.Items(th, core.ToneWarn, warns...))
}
