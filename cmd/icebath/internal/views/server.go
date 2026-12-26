package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	remotev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/remote/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/remote/v1/remotev1connect"
	serverv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/server/v1/serverv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// serverView shows where the window works, the server the profile saves for its clients on this computer, and the link a client on
// another computer connects to this server with.
func serverView() View {
	return View{
		Target: "server", Title: "Server", About: "Connection status, saved server for this profile, and remote access link",
		Group: GroupSystem, Words: "remote connect disconnect host link password address saved move local network",
		Render: func(open Open) m.Node { return serverPage(open) },
	}
}

// serverPage draws the server the window reaches and how it is doing, the profile's saved server, and this server's link, and
// saves, checks and clears the saved server and moves the window back to it.
var serverPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	clip := m.UseClipboard(c)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	profile, words := programsWords(open.Argument)
	revealed, setRevealed := m.UseState(c, len(words) > 0 && strings.EqualFold(words[0], "link"))
	checked, setChecked := m.UseState(c, (*remotev1.CheckResponse)(nil))
	saved, followed := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*remotev1.GetResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowSavedServer(ctx, &remotev1.GetRequest{Profile: profile}, each, icebath.FollowOptions{}).Stop
	}, profile)
	health := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*serverv1.HealthResponse, error) {
		return serverv1connect.NewServerServiceClient(conn).Health(ctx, &serverv1.HealthRequest{})
	}, nil)
	offers := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*serverv1.CapabilitiesResponse, error) {
		return serverv1connect.NewServerServiceClient(conn).Capabilities(ctx, &serverv1.CapabilitiesRequest{})
	}, nil)
	busy := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*serverv1.BusyResponse, error) {
		return serverv1connect.NewServerServiceClient(conn).Busy(ctx, &serverv1.BusyRequest{})
	}, nil)
	viewers := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*serverv1.ViewersResponse, error) {
		if shown == "" {
			return nil, nil
		}
		return serverv1connect.NewServerServiceClient(conn).Viewers(ctx, &serverv1.ViewersRequest{SessionId: shown})
	}, nil, shown)
	linked := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*serverv1.LinkResponse, error) {
		return serverv1connect.NewServerServiceClient(conn).Link(ctx, &serverv1.LinkRequest{})
	}, nil)
	reread := func() {
		health.Reload()
		offers.Reload()
		busy.Reload()
		viewers.Reload()
		linked.Reload()
	}
	reach := link.Reach
	mine := profile == "" || profile == app.Profile()

	checkSaved := func(address, password string) {
		run.Do(w.T("Server"), func(ctx context.Context, conn core.Conn) error {
			answer, err := remotev1connect.NewRemoteServiceClient(conn).Check(ctx, &remotev1.CheckRequest{Profile: profile, Address: address,
				Password: password})
			if err != nil {
				return err
			}
			setChecked(answer)
			return nil
		})
	}
	saveForm := func(address, password string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Save another server"), Action: w.T("Check and save"), Close: close,
				About: w.T("This profile's clients on this computer use the server you save instead of this one. It is checked first, and saved only when it answers and takes the password."),
				Fields: []kit.Field{
					{Key: "address", Label: w.T("Address"), Hint: "http://192.168.1.20:7433", Value: address, Needed: true,
						Help: w.T("Paste the link from that server's Server view, or type its address. A host name alone means http on port 7433.")},
					{Key: "password", Label: w.T("Password"), Kind: kit.FieldSecret, Value: password,
						Help: w.T("Leave it blank when the link includes it.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					address, password := strings.TrimSpace(values["address"]), values["password"]
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*remotev1.CheckResponse, error) {
						return remotev1connect.NewRemoteServiceClient(conn).Check(ctx, &remotev1.CheckRequest{Profile: profile, Address: address,
							Password: password})
					})
					if err != nil {
						return err
					}
					if !answer.GetAnswers() {
						return errors.New(cmp.Or(answer.GetProblem(), w.T("The server at %s did not answer.", address)))
					}
					set, err := core.Call(app, func(_ context.Context, conn core.Conn) (*remotev1.SetResponse, error) {
						return remotev1connect.NewRemoteServiceClient(conn).Set(ctx, &remotev1.SetRequest{Profile: profile, Address: address,
							Password: password})
					})
					if err != nil {
						return err
					}
					setChecked(answer)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Server"), Text: cmp.Or(set.GetNote(), w.T("Saved %s.", set.GetAddress())), Key: "server"})
					return nil
				}})
		})
	}
	clearSaved := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Forget the saved server?"), Detail: saved.GetShown(), Danger: true, Action: w.T("Forget"),
				About: w.T("Its address and password are forgotten, and this profile's clients on this computer use this server again."),
				Close: close,
				Run: func(ctx context.Context) error {
					set, err := core.Call(app, func(_ context.Context, conn core.Conn) (*remotev1.SetResponse, error) {
						return remotev1connect.NewRemoteServiceClient(conn).Set(ctx, &remotev1.SetRequest{Profile: profile, Clear: true})
					})
					if err != nil {
						return err
					}
					setChecked(nil)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Server"), Text: cmp.Or(set.GetNote(), w.T("The saved server is forgotten.")), Key: "server"})
					return nil
				}})
		})
	}
	moveBack := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Move back to %s?", reach.Fell), Action: w.T("Move"), Close: close,
				About: w.T("This window ends its streams here and starts over on that server, with the session it shows. Work that runs here keeps running here."),
				Run: func(ctx context.Context) error {
					client := app.Client()
					if client == nil {
						return core.ErrOffline
					}
					working, err := core.Call(app, func(_ context.Context, conn core.Conn) (*serverv1.BusyResponse, error) {
						return serverv1connect.NewServerServiceClient(conn).Busy(ctx, &serverv1.BusyRequest{})
					})
					if err != nil {
						return err
					}
					if summary := working.GetSummary(); summary != "" {
						return errors.New(summary)
					}
					var opens []icebath.Open
					if shown != "" {
						opens = append(opens, icebath.Open{Profile: app.Profile(), ID: shown})
					}
					return client.Move(ctx, opens)
				}})
		})
	}
	copyLink := func() {
		clip.Copy(linked.Value.GetUrl())
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Server"), Text: w.T("Copied the link. It includes the server password, so share it only with yourself."), Key: "server-link"})
	}

	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !followed {
			return nil
		}
		acted.Current = true
		if len(words) == 0 {
			return nil
		}
		rest := words[1:]
		switch strings.ToLower(words[0]) {
		case "connect":
			address, password := "", ""
			if len(rest) > 0 {
				address = rest[0]
			}
			if len(rest) > 1 {
				password = rest[1]
			}
			saveForm(address, password)
		case "disconnect":
			if saved.GetShown() != "" {
				clearSaved()
			}
		case "check":
			address, password := "", ""
			if len(rest) > 0 {
				address = rest[0]
			}
			if len(rest) > 1 {
				password = rest[1]
			}
			checkSaved(address, password)
		}
		return nil
	}, followed)

	hasSaved := saved.GetShown() != ""
	canMove := mine && reach.Fell != "" && reach.Answers
	moveOff := ""
	switch {
	case !mine:
		moveOff = w.T("This window works in another profile.")
	case reach.Fell == "":
		moveOff = w.T("Already connected to the configured server.")
	case !reach.Answers:
		moveOff = w.T("The saved server does not answer yet.")
	}
	linkTitle := w.T("show link")
	if revealed {
		linkTitle = w.T("hide link")
	}
	actions := []kit.Action{
		{Key: "enter", Title: w.T("move back"), Main: canMove, Off: moveOff, Run: moveBack},
		{Key: "n", Title: w.T("save a server"), Run: func() { saveForm("", "") }},
		{Key: "t", Title: w.T("check"), Off: off(!hasSaved, w.T("The profile has no saved server to check.")), Run: func() { checkSaved("", "") }},
		{Key: "d", Title: w.T("forget"), Danger: true, Off: off(!hasSaved, w.T("The profile has no saved server.")), Run: clearSaved},
		{Key: "o", Title: linkTitle, Off: off(linked.Value.GetUrl() == "", w.T("This server has no link for another computer.")),
			Run: func() { setRevealed(!revealed) }},
		{Key: "c", Title: w.T("copy link"), Off: off(linked.Value.GetUrl() == "", w.T("This server has no link for another computer.")), Run: copyLink},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("server") }},
		{Key: "R", Title: w.T("refresh"), Run: reread},
	}
	note := ""
	if !mine {
		note = w.T("for the profile %s", profile)
	}
	// The page's sheets share one name column, so their values start in one column down the page: a first pass gathers every sheet's
	// facts to measure them, and the second draws the parts.
	draw := func(sheet func([]kit.Fact) m.Node) []m.Node {
		return []m.Node{
			serverWhere(w, th, link, actions[0], sheet),
			serverHealth(w, th, health, offers, sheet),
			serverWork(w, th, busy, sheet),
			serverViewers(w, th, shown, viewers),
			serverSaved(w, th, profile, saved, followed, checked, actions[1:4], sheet),
			serverLinkPart(w, th, linked, revealed, actions[4:6], sheet),
			serverProtocol(w, th, offers, sheet),
		}
	}
	var sheets [][]kit.Fact
	draw(func(facts []kit.Fact) m.Node {
		sheets = append(sheets, facts)
		return nil
	})
	width := kit.FactsWidth(sheets...)
	parts := draw(func(facts []kit.Fact) m.Node { return kit.FactsWide(facts, width) })
	return kit.Page(kit.PageProps{Title: w.T("Server"), Note: note, Close: open.Close, Actions: actions,
		Busy: run.Busy || (health.Loading && health.Ready)}, kit.Scroll("server", parts...))
})

// serverWhere says where the window works: the server, whether it runs on this computer, and, after a fallback, the saved server the
// window left, why it left, and whether that server answers again. sheet draws its facts.
func serverWhere(w *lang.Language, th m.Theme, link core.Link, move kit.Action, sheet func([]kit.Fact) m.Node) m.Node {
	reach := link.Reach
	where := w.T("Another server")
	switch {
	case reach.Server == "":
		where = w.T("Embedded server")
	case reach.Local:
		where = w.T("This computer's server, attached through the settings folder")
	}
	state, tone := w.T("Connected"), core.ToneGood
	switch link.Phase {
	case core.Connecting:
		state, tone = w.T("Connecting"), core.ToneInfo
		if link.Restarting {
			state = w.T("Waiting for the server to come back from a restart")
		}
	case core.Failed:
		state, tone = w.T("No server reached"), core.ToneError
	}
	answers := ""
	if reach.Fell != "" {
		answers = w.T("Not yet. This window asks it again every 30 seconds.")
		if reach.Answers {
			answers = w.T("Yes, this window can move back to it")
		}
	}
	answerTone := core.ToneWarn
	if reach.Answers {
		answerTone = core.ToneGood
	}
	var buttons m.Node
	if reach.Fell != "" {
		buttons = kit.Buttons("server-move", move)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, w.T("Connection"), where),
		sheet([]kit.Fact{
			{Name: w.T("State"), Value: state, Tone: tone},
			{Name: w.T("Server"), Value: reach.Server, Code: true},
			{Name: w.T("Profile"), Value: reach.Profile},
			{Name: w.T("Problem"), Value: link.Problem, Tone: core.ToneError},
			{Name: w.T("Fell back from"), Value: reach.Fell, Tone: core.ToneWarn, Code: true},
			{Name: w.T("Why"), Value: reach.Why},
			{Name: w.T("It answers again"), Value: answers, Tone: answerTone},
		}),
		buttons,
	)
}

// serverHealth says how the window's server is doing, where it listens and since when, and what it offers. sheet draws its facts.
func serverHealth(w *lang.Language, th m.Theme, health kit.Load[*serverv1.HealthResponse], offers kit.Load[*serverv1.CapabilitiesResponse],
	sheet func([]kit.Fact) m.Node) m.Node {
	if health.Problem != "" {
		return kit.Part(th, w.T("This server"), kit.Items(th, core.ToneError, health.Problem))
	}
	answer := health.Value
	well, tone := w.T("Serves, and every required service is healthy"), core.ToneGood
	if !answer.GetWell() {
		well, tone = w.T("Some services are not healthy"), core.ToneError
	}
	if !health.Ready {
		well = ""
	}
	listens := answer.GetAddress()
	if answer.GetInside() {
		listens = w.T("No address. It serves the clients inside the program that hosts it.")
	}
	var problems []string
	for _, problem := range answer.GetProblems() {
		problems = append(problems, w.T("%s: %s", cmp.Or(problem.GetTitle(), problem.GetName()), problem.GetWhy()))
	}
	features := offers.Value.GetFeatures()
	sessionsOnly := ""
	if slices.Contains(features, "sessions_only") {
		sessionsOnly = w.T("It serves sessions only, and your icebath client runs the chat apps and scheduled jobs itself.")
	}
	return kit.Part(th, w.T("This server"),
		sheet([]kit.Fact{
			{Name: w.T("Health"), Value: well, Tone: tone},
			{Name: w.T("Listens at"), Value: listens, Code: !answer.GetInside()},
			{Name: w.T("Since"), Value: programsWhen(w, programsAt(answer.GetSince()))},
			{Name: w.T("Sessions only"), Value: sessionsOnly},
			{Name: w.T("Activity tracking"), Value: off(offers.Value.GetClientActivity(), w.T("Yes, tracks window activity"))},
		}),
		kit.Items(th, core.ToneError, problems...),
	)
}

// serverProtocol lists the protocol features the server offers and the requests it sends its clients, in the server's words and last
// on the page, since they matter only when a client and a server do not work together. sheet draws its facts.
func serverProtocol(w *lang.Language, th m.Theme, offers kit.Load[*serverv1.CapabilitiesResponse], sheet func([]kit.Fact) m.Node) m.Node {
	if !offers.Ready || len(offers.Value.GetFeatures())+len(offers.Value.GetRequests()) == 0 {
		return nil
	}
	return kit.Part(th, w.T("Protocol"),
		sheet([]kit.Fact{
			{Name: w.T("Features"), Value: strings.Join(offers.Value.GetFeatures(), ", "), Code: true},
			{Name: w.T("Client requests"), Value: strings.Join(offers.Value.GetRequests(), ", "), Code: true},
		}),
	)
}

// serverWork says what runs on the server, which a move to another server would leave behind. sheet draws its facts.
func serverWork(w *lang.Language, th m.Theme, busy kit.Load[*serverv1.BusyResponse], sheet func([]kit.Fact) m.Node) m.Node {
	if busy.Problem != "" {
		return kit.Part(th, w.T("Work running here"), kit.Items(th, core.ToneError, busy.Problem))
	}
	if !busy.Ready {
		return nil
	}
	answer := busy.Value
	if answer.GetSummary() == "" {
		return kit.Part(th, w.T("Work running here"), kit.Items(th, core.ToneGood, w.T("Nothing runs right now.")))
	}
	return kit.Part(th, w.T("Work running here"),
		kit.Items(th, core.ToneWarn, answer.GetSummary()),
		sheet([]kit.Fact{
			{Name: w.T("Sessions working"), Value: programsCount(w, int64(answer.GetWorkingSessions()))},
			{Name: w.T("Sessions waiting for you"), Value: programsCount(w, int64(answer.GetWaitingSessions()))},
			{Name: w.T("Subagents running"), Value: programsCount(w, int64(answer.GetRunningSubagents()))},
			{Name: w.T("Profile folders"), Value: answer.GetProfileBusy(), Tone: core.ToneWarn},
		}),
	)
}

// serverViewers lists the windows that show the session this window shows, and how recently the user used each.
func serverViewers(w *lang.Language, th m.Theme, shown string, viewers kit.Load[*serverv1.ViewersResponse]) m.Node {
	if shown == "" {
		return nil
	}
	if viewers.Problem != "" {
		return kit.Part(th, w.T("Windows showing this session"), kit.Items(th, core.ToneError, viewers.Problem))
	}
	var lines []string
	for _, viewer := range viewers.Value.GetViewers() {
		line := cmp.Or(kit.OneLine(viewer.GetName()), w.T("Unnamed client"))
		if kind := kit.OneLine(viewer.GetKind()); kind != "" {
			line = w.T("%s, %s", line, kind)
		}
		if viewer.GetBasis() != "" {
			idle := time.Duration(viewer.GetIdleSeconds() * float64(time.Second))
			line = w.T("%s, used %s ago", line, kit.Took(idle))
		}
		if viewer.GetCanAlert() {
			line = w.T("%s, can get your attention", line)
		}
		lines = append(lines, line)
	}
	return kit.Part(th, w.T("Windows showing this session"), kit.Items(th, core.ToneInfo, lines...))
}

// serverSaved says which server the profile saves for its clients on this computer, and how that server's last check went. sheet
// draws its facts.
func serverSaved(w *lang.Language, th m.Theme, profile string, saved *remotev1.GetResponse, followed bool, checked *remotev1.CheckResponse,
	actions []kit.Action, sheet func([]kit.Fact) m.Node) m.Node {
	title := w.T("Saved server")
	if profile != "" {
		title = w.T("Saved server for %s", profile)
	}
	if !followed {
		return kit.Part(th, title, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	}
	if saved.GetProblem() != "" {
		return kit.Part(th, title, kit.Items(th, core.ToneError, saved.GetProblem()), kit.Buttons("server-saved", actions...))
	}
	if saved.GetShown() == "" {
		return kit.Part(th, title,
			kit.Quiet(th, w.T("None. This profile's clients on this computer use this server. Save another server to send their work there instead.")),
			kit.Buttons("server-saved", actions[0]))
	}
	password := w.T("Not saved")
	if saved.GetHasPassword() {
		password = w.T("Saved")
	}
	var result m.Node
	switch {
	case checked == nil:
	case checked.GetAnswers():
		result = kit.Items(th, core.ToneGood, w.T("%s answers and takes the password.", cmp.Or(checked.GetAddress(), saved.GetShown())))
	default:
		result = kit.Items(th, core.ToneError, cmp.Or(checked.GetProblem(), w.T("%s does not answer.", cmp.Or(checked.GetAddress(), saved.GetShown()))))
	}
	return kit.Part(th, title,
		sheet([]kit.Fact{
			{Name: w.T("Address"), Value: saved.GetShown(), Code: true},
			{Name: w.T("Password"), Value: password},
			{Name: w.T("Plain HTTP"), Value: off(saved.GetCleartext(),
				w.T("The server is on another computer and reached over plain HTTP, so its password and all traffic cross the network unencrypted.")),
				Tone: core.ToneWarn},
		}),
		result,
		kit.Buttons("server-saved", actions...),
	)
}

// serverLinkPart shows the link a client on another computer connects to this server with: its address always, and the whole link
// with the password only once the user asks. sheet draws its facts.
func serverLinkPart(w *lang.Language, th m.Theme, linked kit.Load[*serverv1.LinkResponse], revealed bool, actions []kit.Action,
	sheet func([]kit.Fact) m.Node) m.Node {
	title := w.T("Connect from another computer")
	if linked.Problem != "" {
		return kit.Part(th, title, kit.Items(th, core.ToneWarn, linked.Problem))
	}
	answer := linked.Value
	if !linked.Ready {
		return nil
	}
	password := w.T("Hidden")
	switch {
	case !answer.GetHasPassword():
		password = w.T("None. The server admits only programs on its own computer.")
	case revealed:
		password = answer.GetPassword()
	}
	facts := []kit.Fact{
		{Name: w.T("Address"), Value: answer.GetAddress(), Code: true},
		{Name: w.T("Password"), Value: password, Code: revealed && answer.GetHasPassword()},
	}
	if revealed {
		facts = append(facts, kit.Fact{Name: w.T("Link"), Value: answer.GetUrl(), Code: true})
	}
	var buttons m.Node
	if answer.GetUrl() != "" {
		buttons = kit.Buttons("server-link", actions...)
	}
	return kit.Part(th, title,
		sheet(facts),
		kit.Items(th, core.ToneWarn, answer.GetProblem()),
		kit.Quiet(th, off(answer.GetUrl() != "", w.T("Paste the link into the icebath client on the other computer, or enter the address and the password there."))),
		buttons,
	)
}
