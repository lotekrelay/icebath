package views

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	peersv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// peersView lists the other icebath servers the profile works with, and the runs it started on them.
func peersView() View {
	return View{
		Target: "peers", Title: "Peers", About: "Other icebath servers this profile works with, and the runs started on them",
		Group: GroupSystem, Words: "remote instances federation delegate run connections rooms",
		Render: func(open Open) m.Node { return peersPage(open) },
	}
}

// The peers view's tabs.
const (
	// peersTabList lists the peers
	peersTabList = "peers"
	// peersTabRuns lists the runs started on peers
	peersTabRuns = "runs"
)

// peersScope is everything the peers view's tabs need to draw and act, captured by the view for one draw.
type peersScope struct {
	// app, w, th, nav, run and clip are the window, its words, its theme, the way around it, the way to act on the server and the
	// clipboard
	app  *core.App
	w    *lang.Language
	th   m.Theme
	nav  kit.Nav
	run  kit.Run
	clip m.ClipboardHandle
	// listed are the peers, runs the runs started on them and ready whether the runs were listed
	listed kit.Load[*peersv1.ListResponse]
	runs   []*peersv1.StartedRun
	ready  bool
	// checked maps each peer's name to its last check, and setChecked keeps another
	checked    map[string]*peersv1.CheckResponse
	setChecked func(func(map[string]*peersv1.CheckResponse) map[string]*peersv1.CheckResponse)
	// frame returns the view's frame for the tab that shows, with that tab's actions before the actions every tab offers
	frame func(actions ...kit.Action) kit.PageProps
	// chosen is the peer or the run to choose when a tab opens
	chosen string
	// toTab shows another tab
	toTab func(id string)
}

// peersPage draws the profile's peers and the runs started on them, and adds, edits, checks and removes peers and starts, inspects,
// stops and forgets runs.
var peersPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	_, words := programsWords(open.Argument)
	verb, rest := "", []string(nil)
	if len(words) > 0 {
		verb, rest = strings.ToLower(words[0]), words[1:]
	}
	first := peersTabList
	if verb == "runs" || verb == "status" || verb == "stop" || verb == "forget" {
		first = peersTabRuns
	}
	tab, setTab := m.UseState(c, first)
	checked, setChecked := m.UseUpdater(c, map[string]*peersv1.CheckResponse{})
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*peersv1.ListResponse, error) {
		return peersv1connect.NewPeersServiceClient(conn).List(ctx, &peersv1.ListRequest{})
	}, nil)
	runs, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func([]*peersv1.StartedRun)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		started := make(chan struct{})
		var listing *icebath.Listing[peersv1.StartedRun]
		listing = client.FollowPeerRuns(ctx, &peersv1.WatchRunsRequest{}, func(icebath.ListChange[peersv1.StartedRun]) {
			<-started
			each(listing.Items())
		}, icebath.FollowOptions{})
		close(started)
		return listing.Stop
	})

	s := peersScope{app: app, w: w, th: th, nav: nav, run: run, clip: clip, listed: listed, runs: runs, ready: ready, checked: checked,
		setChecked: setChecked, toTab: setTab}
	plain, _ := backupFlags(rest, "profile", "key", "note", "address", "session")
	switch {
	case verb == "status" || verb == "stop" || verb == "forget":
		if len(plain) >= 2 {
			s.chosen = peersRunKey(plain[0], plain[1])
		}
	case verb == "runs" || verb == "add":
	case len(plain) > 0 && verb != "":
		s.chosen = peersName(plain[0])
	case verb != "" && verb != "list" && verb != "ls":
		s.chosen = verb
	}
	active := 0
	for _, one := range runs {
		if !one.GetFinished() {
			active++
		}
	}
	tabs := []kit.Tab{
		{ID: peersTabList, Title: w.T("Peers"), Count: len(listed.Value.GetPeers())},
		{ID: peersTabRuns, Title: w.As("noun", "Runs"), Count: active},
	}
	note := w.T("no public address, so peers cannot reach this server")
	if reached := listed.Value.GetReachedAt(); reached != "" {
		note = w.T("peers reach this server at %s", reached)
	}
	if !listed.Ready {
		note = ""
	}
	s.frame = func(actions ...kit.Action) kit.PageProps {
		common := []kit.Action{
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("peers") }},
		}
		return kit.PageProps{Title: w.T("Peers"), Note: note, Tabs: tabs, Tab: tab, OnTab: setTab, Close: open.Close,
			Busy: run.Busy || (listed.Loading && listed.Ready), Actions: append(actions, common...)}
	}

	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		runVerb := verb == "status" || verb == "stop" || verb == "forget"
		if acted.Current || (!listed.Ready && listed.Problem == "") || (runVerb && !ready) {
			return nil
		}
		acted.Current = true
		s.act(verb, rest)
		return nil
	}, listed.Ready, listed.Problem, ready)

	if tab == peersTabRuns {
		return s.runsTab()
	}
	return s.peersTab()
})

// peersName returns a target's peer name, without the "/<profile>" that picks a profile on the peer.
func peersName(target string) string {
	name, _, _ := strings.Cut(target, "/")
	return name
}

// peersRunKey tells one run from every other: its target in lower case, since a peer's name matches in any letter case, and its ID
// on the peer.
func peersRunKey(target, run string) string {
	return strings.ToLower(target) + "\x00" + run
}

// peersTab lists the peers, with the chosen peer's last check result and the runs started on it.
func (s peersScope) peersTab() m.Node {
	w := s.w
	listed := s.listed
	add := kit.Action{Key: "n", Title: w.T("add"), Main: true, Run: func() { s.form(nil, nil) }}
	return kit.Browse(kit.BrowseProps[*peersv1.Peer]{
		Page:   s.frame(add, kit.Action{Key: "R", Title: w.T("refresh"), Run: listed.Reload}),
		ID:     "peers",
		Items:  listed.Value.GetPeers(),
		Choose: s.chosen,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No peers yet"),
			About:  w.T("A peer is another icebath server this profile reaches with an API key, to share rooms with it and start runs on it."),
			Action: &add},
		Row: func(peer *peersv1.Peer) kit.Row {
			row := kit.Row{Key: peer.GetName(), Title: peer.GetName(), Note: kit.OneLine(peer.GetUrl()), Find: peer.GetNote() + " " + peer.GetProfile()}
			if result := s.checked[peer.GetName()]; result != nil {
				row.Tone = core.ToneGood
				if result.GetProblem() != "" || !result.GetReached() {
					row.Tone = core.ToneError
				}
			}
			if !peer.GetKeyed() {
				row.Badge = w.T("no key")
			}
			return row
		},
		Detail: func(peer *peersv1.Peer) m.Node {
			return s.peerDetail(peer)
		},
		Actions: func(peer *peersv1.Peer) []kit.Action {
			name := peer.GetName()
			// A peer without its API key answers nothing, so the first thing to do with it is to save the key.
			if !peer.GetKeyed() {
				keyless := w.T("The peer has no API key yet. Save its key first.")
				return []kit.Action{
					{Key: "enter", Also: []string{"e"}, Title: w.T("edit"), Main: true, Run: func() { s.form(peer, nil) }},
					{Key: "t", Title: w.T("check"), Off: keyless, Run: func() { s.check(name) }},
					{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { s.remove(peer) }},
				}
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("start a run"), Main: true, Run: func() { s.runForm(name, "", "", "", "") }},
				{Key: "t", Title: w.T("check"), Run: func() { s.check(name) }},
				{Key: "e", Title: w.T("edit"), Run: func() { s.form(peer, nil) }},
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { s.remove(peer) }},
			}
		},
	})
}

// peerDetail says where a peer is, whether its key is saved, what uses it, how its last check went, and the runs started on it.
func (s peersScope) peerDetail(peer *peersv1.Peer) m.Node {
	w, th := s.w, s.th
	key, keyTone := w.T("Saved"), core.ToneGood
	var missing m.Node
	if !peer.GetKeyed() {
		key, keyTone = w.T("Not saved"), core.ToneWarn
		missing = kit.Items(th, core.ToneWarn, w.T("Edit the peer to save its key, or set the key variable in the profile's .env file."))
	}
	var check m.Node
	if result := s.checked[peer.GetName()]; result != nil {
		if result.GetProblem() != "" {
			check = kit.Part(th, w.T("Last check"), kit.Items(th, core.ToneError, result.GetProblem()))
		} else {
			check = kit.Part(th, w.T("Last check"), kit.Facts([]kit.Fact{
				{Name: w.T("Answers"), Value: w.As("duration", "In %s", kit.Took(time.Duration(result.GetTook())*time.Millisecond)), Tone: core.ToneGood},
				{Name: w.As("credential", "Key"), Value: off(result.GetReached(), peersKeyWords(w, result.GetKeyed())), Tone: peersKeyTone(result.GetKeyed())},
				{Name: w.T("Version"), Value: off(result.GetVersion() != "", w.T("icebath %s", kit.OneLine(result.GetVersion())))},
				{Name: w.T("Profile there"), Value: kit.OneLine(result.GetProfile())},
				{Name: w.T("Supports"), Value: w.List(result.GetServes()...)},
				{Name: w.T("Lacks"), Value: w.List(result.GetLacks()...), Tone: core.ToneWarn},
			}))
		}
	}
	var lines []string
	for _, one := range s.runs {
		if peersName(one.GetTarget()) == peer.GetName() && len(lines) < 5 {
			lines = append(lines, w.T("%s: %s", peersStatusWords(w, one), kit.OneLine(one.GetText())))
		}
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, peer.GetName(), peer.GetNote()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Address"), Value: peer.GetUrl(), Code: true},
			{Name: w.T("Profile there"), Value: cmp.Or(peer.GetProfile(), w.T("The server's default profile"))},
			{Name: w.T("API key"), Value: key, Tone: keyTone},
			{Name: w.T("Key variable"), Value: peer.GetVariable(), Code: true},
			{Name: w.T("Used by"), Value: w.List(peer.GetNeeds()...)},
		}),
		missing,
		check,
		kit.Part(th, w.T("Latest runs on it"), kit.Items(th, core.ToneInfo, lines...)),
	)
}

// peersKeyWords says whether a peer took the key it was checked with.
func peersKeyWords(w *lang.Language, keyed bool) string {
	if keyed {
		return w.T("Accepted")
	}
	return w.T("Not accepted")
}

// peersKeyTone returns the tone for showing whether a peer took its key.
func peersKeyTone(keyed bool) core.Tone {
	if keyed {
		return core.ToneGood
	}
	return core.ToneError
}

// form asks for what a peer is, starting from peer when it edits one and from given for the values a command line gave, and saves it.
func (s peersScope) form(peer *peersv1.Peer, given map[string]string) {
	w, app := s.w, s.app
	reload := s.listed.Reload
	value := func(key, held string) string {
		if typed, ok := given[key]; ok {
			return typed
		}
		return held
	}
	var fields []kit.Field
	if peer == nil {
		fields = append(fields, kit.Field{Key: "name", Label: w.T("Name"), Hint: "spark", Value: value("name", ""), Needed: true,
			Help: w.T("What you call the peer here, such as in a room or a run.")})
	}
	keyHelp := w.T("The API key for the profile on the peer. You can save it later.")
	if peer.GetKeyed() {
		keyHelp = w.T("Leave it blank to keep the saved key.")
	}
	fields = append(fields,
		kit.Field{Key: "address", Label: w.T("Address"), Hint: "http://spark.lan:7433", Value: value("address", peer.GetUrl()), Needed: true},
		kit.Field{Key: "profile", Label: w.T("Profile there"), Value: value("profile", peer.GetProfile()),
			Help: w.T("Leave it blank for the peer's default profile.")},
		kit.Field{Key: "key", Label: w.T("API key"), Kind: kit.FieldSecret, Value: value("key", ""), Help: keyHelp},
		kit.Field{Key: "note", Label: w.As("memo", "Note"), Value: value("note", peer.GetNote())},
	)
	title, action := w.T("Add a peer"), w.T("Add")
	if peer != nil {
		title, action = w.T("Edit %s", peer.GetName()), w.T("Save")
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, Action: action, Close: close, Fields: fields,
			About: w.T("A peer is another icebath server. Its key lets this profile work with one of its profiles."),
			Submit: func(ctx context.Context, values map[string]string) error {
				name := peer.GetName()
				if peer == nil {
					name = strings.TrimSpace(values["name"])
				}
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*peersv1.SaveResponse, error) {
					return peersv1connect.NewPeersServiceClient(conn).Save(ctx, &peersv1.SaveRequest{
						Peer: &peersv1.Peer{Name: name, Url: strings.TrimSpace(values["address"]), Profile: strings.TrimSpace(values["profile"]),
							Note: strings.TrimSpace(values["note"])},
						Key: strings.TrimSpace(values["key"]), RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				saved := answer.GetPeer()
				said := w.T("Saved the peer %s.", saved.GetName())
				if answer.GetAdded() {
					said = w.T("Added the peer %s.", saved.GetName())
				}
				tone := core.ToneGood
				if !saved.GetKeyed() {
					said += " " + w.T("It has no key yet: edit it to save its key, or set %s in the profile's .env file.", saved.GetVariable())
					tone = core.ToneWarn
				}
				app.Notify(core.Note{Tone: tone, Title: w.T("Peers"), Text: said, Key: "peers"})
				reload()
				return nil
			}})
	})
}

// check checks whether the peer target answers, which version it runs and whether it takes its key, and keeps the answer.
func (s peersScope) check(target string) {
	setChecked := s.setChecked
	s.run.Do(s.w.T("Peers"), func(ctx context.Context, conn core.Conn) error {
		answer, err := peersv1connect.NewPeersServiceClient(conn).Check(ctx, &peersv1.CheckRequest{Target: target})
		if err != nil {
			return err
		}
		setChecked(func(held map[string]*peersv1.CheckResponse) map[string]*peersv1.CheckResponse {
			next := make(map[string]*peersv1.CheckResponse, len(held)+1)
			for name, one := range held {
				next[name] = one
			}
			next[peersName(target)] = answer
			return next
		})
		return nil
	})
}

// remove asks before it removes a peer and its key, and removes it.
func (s peersScope) remove(peer *peersv1.Peer) {
	w, app := s.w, s.app
	reload := s.listed.Reload
	about := w.T("Its address is removed from this profile. Runs started on it keep running there.")
	if peer.GetKeyed() {
		about = w.T("Its address and its saved key are removed from this profile. Runs started on it keep running there.")
	}
	if needs := peer.GetNeeds(); len(needs) > 0 {
		about += " " + w.T("%s use it and stop working with it.", w.List(needs...))
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the peer %s?", peer.GetName()), Detail: peer.GetUrl(), About: about, Danger: true,
			Action: w.T("Remove"), Close: close,
			Run: func(ctx context.Context) error {
				_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*peersv1.RemoveResponse, error) {
					return peersv1connect.NewPeersServiceClient(conn).Remove(ctx, &peersv1.RemoveRequest{Name: peer.GetName(), RequestId: uuid.NewString()})
				})
				if err == nil {
					reload()
				}
				return err
			}})
	})
}

// runForm asks what to run on the peer target, starting from the values a command line gave, and starts the run.
func (s peersScope) runForm(target, profile, text, session, key string) {
	w, app, toTab := s.w, s.app, s.toTab
	name := peersName(target)
	if _, there, ok := strings.Cut(target, "/"); ok && profile == "" {
		profile = there
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Start a run on %s", name), Action: w.T("Start"), Close: close,
			About: w.T("The peer runs the prompt in the background, and this server follows the run until it ends."),
			Fields: []kit.Field{
				{Key: "text", Label: w.T("Prompt"), Kind: kit.FieldLong, Value: text, Needed: true},
				{Key: "profile", Label: w.T("Profile there"), Value: profile, Help: w.T("Leave it blank to use the peer's saved profile.")},
				{Key: "session", Label: w.T("Session there"), Value: session, Help: w.T("A session on the peer to continue. Leave it blank for a new one.")},
				{Key: "key", Label: w.T("Run key"), Value: key,
					Help: w.T("A run started again with the same key is not started twice. Leave it blank for a new key.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				to := name
				if there := strings.TrimSpace(values["profile"]); there != "" {
					to = name + "/" + there
				}
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*peersv1.RunResponse, error) {
					return peersv1connect.NewPeersServiceClient(conn).Run(ctx, &peersv1.RunRequest{Target: to, Text: values["text"],
						Session: strings.TrimSpace(values["session"]), Key: strings.TrimSpace(values["key"]), RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				said := w.T("Started the run %s on %s.", answer.GetRun(), name)
				if answer.GetReplayed() {
					said = w.T("The run %s was started before with the same key, so %s answered with it again.", answer.GetRun(), name)
				}
				if !answer.GetDurable() {
					said += " " + w.T("The peer forgets run keys when it restarts.")
				}
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Peers"), Text: said, Key: "peers-run"})
				toTab(peersTabRuns)
				return nil
			}})
	})
}

// pickPeer asks which peer to start a run on, and asks what to run there.
func (s peersScope) pickPeer() {
	w := s.w
	options := make([]kit.Option, 0, len(s.listed.Value.GetPeers()))
	for _, peer := range s.listed.Value.GetPeers() {
		// A peer without its API key cannot take a run, so it shows without being offered.
		option := kit.Option{Value: peer.GetName(), Title: peer.GetName(), About: kit.OneLine(peer.GetUrl()), Off: !peer.GetKeyed()}
		if !peer.GetKeyed() {
			option.Badge = w.T("no key")
		}
		options = append(options, option)
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Start a run on which peer?"), Options: options, Close: close,
			Problem: off(len(options) == 0, w.T("Add a peer first.")),
			Submit: func(_ context.Context, name string) error {
				s.runForm(name, "", "", "", "")
				return nil
			}})
	})
}

// peersStatusWords describes a run's status in words.
func peersStatusWords(w *lang.Language, one *peersv1.StartedRun) string {
	switch one.GetStanding().GetStatus() {
	case "queued":
		return w.T("Queued")
	case "running":
		return w.T("Running")
	case "waiting_for_approval":
		return w.T("Waiting for approval")
	case "stopping":
		return w.T("Stopping")
	case "completed":
		return w.T("Completed")
	case "failed":
		return w.T("Failed")
	case "cancelled":
		return w.T("Cancelled")
	case "":
		return w.T("Pending")
	}
	return kit.OneLine(strings.ReplaceAll(one.GetStanding().GetStatus(), "_", " "))
}

// runsTab lists the runs started on peers newest first, with the chosen run's reply.
func (s peersScope) runsTab() m.Node {
	w := s.w
	start := kit.Action{Key: "n", Title: w.T("start a run"), Main: true, Run: s.pickPeer,
		Off: off(s.listed.Ready && len(s.listed.Value.GetPeers()) == 0, w.T("Add a peer first, in the Peers tab."))}
	return kit.Browse(kit.BrowseProps[*peersv1.StartedRun]{
		Page:   s.frame(start),
		ID:     "peer-runs",
		Items:  s.runs,
		Choose: s.chosen,
		Wide:   true,
		Empty: kit.EmptyProps{Loading: !s.ready, Title: w.T("No runs yet"),
			About: w.T("A run sends a prompt to a peer, which answers it in the background while this server follows it."), Action: &start},
		Row: func(one *peersv1.StartedRun) kit.Row {
			row := kit.Row{Key: peersRunKey(one.GetTarget(), one.GetRun()), Title: cmp.Or(kit.OneLine(one.GetText()), one.GetRun()),
				Note: strings.TrimSpace(peersStatusWords(w, one) + "  " + kit.Since(w, programsAt(one.GetStarted()))), Badge: one.GetTarget(),
				Find: one.GetRun() + " " + one.GetStanding().GetSession()}
			switch status := one.GetStanding().GetStatus(); {
			case status == "completed":
				row.Tone = core.ToneGood
			case status == "failed":
				row.Tone = core.ToneError
			case status == "cancelled":
				row.Dim = true
			case status == "waiting_for_approval" || one.GetProblem() != "":
				row.Tone = core.ToneWarn
			case !one.GetFinished():
				row.Busy = true
			}
			return row
		},
		Detail: func(one *peersv1.StartedRun) m.Node {
			return s.runDetail(one)
		},
		Actions: func(one *peersv1.StartedRun) []kit.Action {
			return s.runActions(one)
		},
	})
}

// runDetail shows a run on a peer: its status, what it was asked, and what it answered.
func (s peersScope) runDetail(one *peersv1.StartedRun) m.Node {
	w, th := s.w, s.th
	standing := one.GetStanding()
	tone := core.ToneInfo
	switch standing.GetStatus() {
	case "completed":
		tone = core.ToneGood
	case "failed":
		tone = core.ToneError
	case "waiting_for_approval":
		tone = core.ToneWarn
	}
	following := ""
	if one.GetFollowed() {
		following = w.T("This server follows it until it ends")
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, w.T("Run on %s", one.GetTarget()), programsWhen(w, programsAt(one.GetStarted()))),
		kit.Facts([]kit.Fact{
			{Name: w.T("Status"), Value: peersStatusWords(w, one), Tone: tone},
			{Name: w.T("Waiting approvals"), Value: programsCount(w, int64(standing.GetWaiting())), Tone: core.ToneWarn},
			{Name: w.T("Followed"), Value: following},
			{Name: w.T("Last checked"), Value: kit.Since(w, programsAt(one.GetRead()))},
			{Name: w.T("Last check failed"), Value: one.GetProblem(), Tone: core.ToneWarn},
			{Name: w.As("noun", "Run"), Value: one.GetRun(), Code: true},
			{Name: w.T("Session there"), Value: cmp.Or(standing.GetSession(), one.GetSession()), Code: true},
			{Name: w.T("Run key"), Value: one.GetKey(), Code: true},
		}),
		kit.Part(th, w.T("Prompt"), kit.Quiet(th, one.GetText())),
		kit.Part(th, w.T("Error"), kit.Items(th, core.ToneError, standing.GetError())),
		kit.Part(th, w.T("Reply"), kit.Prose(standing.GetOutput())),
	)
}

// runActions returns what the user can do with a run on a peer.
func (s peersScope) runActions(one *peersv1.StartedRun) []kit.Action {
	w, nav, clip := s.w, s.nav, s.clip
	output := one.GetStanding().GetOutput()
	noReply := off(output == "", w.T("The run has no reply yet."))
	return []kit.Action{
		{Key: "enter", Title: w.T("open reply"), Main: true, Off: noReply, Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: w.T("Reply from the run on %s", one.GetTarget()), Prose: output, Close: close})
			})
		}},
		{Key: "c", Title: w.T("copy reply"), Off: noReply, Run: func() { clip.Copy(output) }},
		{Key: "t", Title: w.T("check status"), Run: func() { s.status(one) }},
		{Key: "x", Title: w.T("stop"), Danger: true, Off: off(one.GetFinished(), w.T("The run has ended.")), Run: func() { s.stop(one) }},
		{Key: "d", Title: w.T("forget"), Danger: true, Run: func() { s.forget(one) }},
	}
}

// status asks the peer for a run's status right away. The server keeps the answer, and the list then shows it.
func (s peersScope) status(one *peersv1.StartedRun) {
	s.run.Do(s.w.T("Peers"), func(ctx context.Context, conn core.Conn) error {
		_, err := peersv1connect.NewPeersServiceClient(conn).Status(ctx, &peersv1.StatusRequest{Target: one.GetTarget(), Run: one.GetRun()})
		return err
	})
}

// stop asks before it cancels a run on its peer, and cancels it.
func (s peersScope) stop(one *peersv1.StartedRun) {
	w, app := s.w, s.app
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop the run on %s?", one.GetTarget()), Detail: kit.OneLine(one.GetText()), Danger: true,
			About: w.T("The peer cancels the run, and what it did not answer yet is lost."), Action: w.T("Stop"), Close: close,
			Run: func(ctx context.Context) error {
				_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*peersv1.StopResponse, error) {
					return peersv1connect.NewPeersServiceClient(conn).Stop(ctx, &peersv1.StopRequest{Target: one.GetTarget(), Run: one.GetRun(),
						RequestId: uuid.NewString()})
				})
				return err
			}})
	})
}

// forget asks before this profile forgets a run, and forgets it. The run keeps running on its peer.
func (s peersScope) forget(one *peersv1.StartedRun) {
	w, app := s.w, s.app
	about := w.T("This profile forgets the run and its reply, and stops following it.")
	if !one.GetFinished() {
		about += " " + w.T("The run continues running on the peer.")
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Forget the run on %s?", one.GetTarget()), Detail: kit.OneLine(one.GetText()), Danger: true,
			About: about, Action: w.T("Forget"), Close: close,
			Run: func(ctx context.Context) error {
				_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*peersv1.ForgetResponse, error) {
					return peersv1connect.NewPeersServiceClient(conn).Forget(ctx, &peersv1.ForgetRequest{Target: one.GetTarget(), Run: one.GetRun(),
						RequestId: uuid.NewString()})
				})
				return err
			}})
	})
}

// act does what the /peers verb the view was opened with asks, with the words after it. A verb that changes something opens the
// dialog that asks first.
func (s peersScope) act(verb string, rest []string) {
	plain, flags := backupFlags(rest, "profile", "key", "note", "address", "session")
	given := map[string]string{}
	for name, values := range flags {
		given[name] = backupLast(values)
	}
	find := func(name string) *peersv1.Peer {
		for _, peer := range s.listed.Value.GetPeers() {
			if strings.EqualFold(peer.GetName(), peersName(name)) {
				return peer
			}
		}
		return nil
	}
	findRun := func() *peersv1.StartedRun {
		if len(plain) < 2 {
			return nil
		}
		for _, one := range s.runs {
			if peersRunKey(one.GetTarget(), one.GetRun()) == peersRunKey(plain[0], plain[1]) {
				return one
			}
		}
		return nil
	}
	switch verb {
	case "add":
		if len(plain) > 0 {
			given["name"] = plain[0]
		}
		if len(plain) > 1 {
			given["address"] = plain[1]
		}
		s.form(nil, given)
	case "set":
		if len(plain) > 0 {
			if peer := find(plain[0]); peer != nil {
				s.form(peer, given)
			}
		}
	case "remove", "rm":
		if len(plain) > 0 {
			if peer := find(plain[0]); peer != nil {
				s.remove(peer)
			}
		}
	case "check":
		if len(plain) > 0 {
			s.check(plain[0])
		}
	case "run":
		if len(plain) > 0 {
			s.runForm(plain[0], "", strings.Join(plain[1:], " "), given["session"], given["key"])
		}
	case "status":
		if one := findRun(); one != nil {
			s.status(one)
		}
	case "stop":
		if one := findRun(); one != nil {
			s.stop(one)
		}
	case "forget":
		if one := findRun(); one != nil {
			s.forget(one)
		}
	}
}
