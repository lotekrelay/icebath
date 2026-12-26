package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	googlemeetv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/googlemeet/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/googlemeet/v1/googlemeetv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// meetView shows the meeting bot that joins Google Meet calls for the profile, and the calls it joined.
func meetView() View {
	return View{
		Target: "meet", Title: "Meetings", About: "Send the meeting bot into a call to take notes or speak, and read what it heard",
		Group: GroupChannels, Words: "google meet call notetaker transcript bot join leave say speak",
		Render: func(open Open) m.Node { return meetPage(open) },
	}
}

// meetEvery is how often the view reads a call again while the bot joins it or is in it. The server does not stream call state.
const meetEvery = 3 * time.Second

// meetLive reports whether a call is still active: waiting for a runner, joining, waiting to be let in, or in the call.
func meetLive(call *googlemeetv1.Call) bool {
	switch call.GetState() {
	case "waiting", "joining", "lobby", "in_call":
		return true
	}
	return false
}

// meetState says, in the window's language, how a call is doing and, when the bot left the call, why.
func meetState(w *lang.Language, call *googlemeetv1.Call) string {
	switch call.GetState() {
	case "waiting":
		return w.T("Waiting for an icebath runner")
	case "joining":
		return w.T("Joining")
	case "lobby":
		return w.T("Waiting to be let in")
	case "in_call":
		return w.T("In the call")
	case "left":
		if why := meetReason(w, call.GetReason()); why != "" {
			return w.T("Left: %s", why)
		}
		return w.T("Left")
	}
	return call.GetState()
}

// meetReason says why the bot left a call.
func meetReason(w *lang.Language, reason string) string {
	switch reason {
	case "":
		return ""
	case "asked":
		return w.T("asked to leave")
	case "duration_expired":
		return w.T("the time limit was reached")
	case "lobby_timeout":
		return w.T("nobody let it in")
	case "denied":
		return w.T("it was denied entry")
	case "join_refused":
		return w.T("the meeting refused entry")
	case "knock_expired":
		return w.T("the request to join expired")
	case "meeting_ended":
		return w.T("the meeting ended")
	case "removed":
		return w.T("it was removed from the call")
	case "page_closed":
		return w.T("the call window closed")
	case "failed":
		return w.T("it failed")
	case "icebath_stopped":
		return w.T("icebath stopped")
	case "replaced":
		return w.T("another call replaced it")
	case "forgotten":
		return w.T("icebath lost track of it")
	}
	return strings.ReplaceAll(reason, "_", " ")
}

// meetTone returns the tone for a call's mark, and whether the bot is working on joining the call right now.
func meetTone(call *googlemeetv1.Call) (core.Tone, bool) {
	switch call.GetState() {
	case "in_call":
		return core.ToneGood, false
	case "waiting", "joining", "lobby":
		return core.ToneInfo, true
	}
	if call.GetError() != "" || call.GetReason() == "failed" {
		return core.ToneError, false
	}
	return core.ToneInfo, false
}

// meetPicked turns a choice in the join form into what JoinRequest takes: nil to keep the profile's setting, otherwise on or off.
func meetPicked(choice string) *bool {
	switch choice {
	case "yes":
		on := true
		return &on
	case "no":
		on := false
		return &on
	}
	return nil
}

// meetPage draws the calls the bot joined with their transcripts, and the bot with its sign-in, and joins, speaks in, and leaves
// calls on this host or on a peer.
var meetPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	words := strings.Fields(open.Argument)
	at := ""
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		at, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	verb := ""
	if len(words) > 0 {
		verb, words = strings.ToLower(words[0]), words[1:]
	}
	first := "calls"
	switch verb {
	case "signin", "signed", "done", "signout":
		first = "bot"
	}
	node, setNode := m.UseState(c, at)
	tab, setTab := m.UseState(c, first)
	chosen, setChosen := m.UseState(c, "")
	acted := m.UseRef(c, false)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*googlemeetv1.StatusResponse, error) {
		return googlemeetv1connect.NewMeetServiceClient(conn).Status(ctx, &googlemeetv1.NodeRequest{Node: node})
	}, nil, node)
	calls := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*googlemeetv1.CallsResponse, error) {
		return googlemeetv1connect.NewMeetServiceClient(conn).Calls(ctx, &googlemeetv1.NodeRequest{Node: node})
	}, nil, node)
	heard := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*googlemeetv1.TranscriptResponse, error) {
		if chosen == "" {
			return nil, nil
		}
		return googlemeetv1connect.NewMeetServiceClient(conn).Transcript(ctx, &googlemeetv1.TranscriptRequest{Node: node, Id: chosen, Last: 30})
	}, nil, node, chosen)

	standing := status.Value.GetStanding()
	current := status.Value.GetCall()
	listed := calls.Value.GetCalls()
	if current.GetId() != "" && !slices.ContainsFunc(listed, func(call *googlemeetv1.Call) bool { return call.GetId() == current.GetId() }) {
		listed = append([]*googlemeetv1.Call{current}, listed...)
	}
	live := meetLive(current) || standing.GetSigning()
	for _, call := range listed {
		live = live || meetLive(call)
	}
	every := time.Duration(0)
	if live {
		every = meetEvery
	}
	m.UseInterval(c, every, func() {
		status.Reload()
		calls.Reload()
		heard.Reload()
	})
	reread := func() {
		status.Reload()
		calls.Reload()
		heard.Reload()
	}
	tell := func(text string) {
		if text != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Meetings"), Text: text, Key: "meet"})
		}
	}

	join := func(address string) {
		choices := []kit.Option{{Value: "", Title: w.T("As the settings say")}, {Value: "yes", Title: w.T("Yes")}, {Value: "no", Title: w.T("No")}}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Join a call"), Action: w.T("Join"), Close: close,
				About: w.T("The bot joins the call, turns on captions and writes down what people say."),
				Fields: []kit.Field{
					{Key: "url", Label: w.T("Call link"), Hint: "https://meet.google.com/abc-defg-hij", Value: address, Needed: true,
						Help: w.T("The call's full Google Meet link.")},
					{Key: "mode", Label: w.T("Role in the call"), Kind: kit.FieldChoice, Options: []kit.Option{
						{Value: "", Title: w.T("As the settings say")},
						{Value: "transcribe", Title: w.T("Listens with the microphone off")},
						{Value: "speak", Title: w.T("Listens and speaks when asked")},
					}},
					{Key: "name", Label: w.T("Name in the call"), Hint: w.T("As the settings say")},
					{Key: "duration", Label: w.T("Longest stay"), Hint: w.T("As the settings say"),
						Help: w.T("A length such as 30m or 2h, or none for no limit.")},
					{Key: "summary", Label: w.T("Summary after the call"), Kind: kit.FieldChoice, Options: choices},
					{Key: "deliver", Label: w.T("Send the summary to"), Hint: w.T("This session"),
						Help: w.T("Where the summary goes, such as a chat app, a chat or a file.")},
					{Key: "headed", Label: w.T("Show the bot's browser window"), Kind: kit.FieldChoice, Options: choices},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*googlemeetv1.CallResponse, error) {
						return googlemeetv1connect.NewMeetServiceClient(conn).Join(ctx, &googlemeetv1.JoinRequest{Node: node,
							Url: strings.TrimSpace(values["url"]), Mode: values["mode"], Name: strings.TrimSpace(values["name"]),
							Duration: strings.TrimSpace(values["duration"]), Headed: meetPicked(values["headed"]),
							Summary: meetPicked(values["summary"]), Deliver: strings.TrimSpace(values["deliver"]), Session: session,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					tell(answer.GetSaid())
					setChosen(answer.GetCall().GetId())
					setTab("calls")
					reread()
					return nil
				}})
		})
	}
	say := func(text string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Say in the call"), Value: text, Hint: w.T("Words for the bot to say"), Action: w.T("Say"),
				About: w.T("The bot speaks this aloud in the call with the profile's voice."), Close: close,
				Submit: func(ctx context.Context, typed string) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*googlemeetv1.SaidResponse, error) {
						return googlemeetv1connect.NewMeetServiceClient(conn).Say(ctx, &googlemeetv1.SayRequest{Node: node, Text: strings.TrimSpace(typed),
							RequestId: uuid.NewString()})
					})
					if err == nil {
						tell(answer.GetSaid())
						reread()
					}
					return err
				}})
		})
	}
	leave := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Leave the call?"), Action: w.T("Leave"), Close: close,
				About: w.T("The bot leaves the call and keeps its notes."),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*googlemeetv1.CallResponse, error) {
						return googlemeetv1connect.NewMeetServiceClient(conn).Leave(ctx, &googlemeetv1.LeaveRequest{Node: node, RequestId: uuid.NewString()})
					})
					if err == nil {
						tell(answer.GetSaid())
						reread()
					}
					return err
				}})
		})
	}
	transcript := func(id string, last int32) {
		run.Do(w.T("Meetings"), func(ctx context.Context, conn core.Conn) error {
			answer, err := googlemeetv1connect.NewMeetServiceClient(conn).Transcript(ctx, &googlemeetv1.TranscriptRequest{Node: node, Id: id, Last: last})
			if err != nil {
				return err
			}
			text := strings.Join(answer.GetLines(), "\n")
			if text == "" {
				text = w.T("The bot wrote nothing down in this call yet.")
			}
			title := w.T("Transcript")
			if answer.GetTotal() > int32(len(answer.GetLines())) {
				title = w.T("Transcript, the last %[1]d of %[2]d lines", len(answer.GetLines()), answer.GetTotal())
			}
			nav.Ask(func(close func()) m.Node { return kit.Show(kit.ShowProps{Title: title, Text: text, Close: close}) })
			return nil
		})
	}
	signIn := func() {
		run.Do(w.T("Meetings"), func(ctx context.Context, conn core.Conn) error {
			answer, err := googlemeetv1connect.NewMeetServiceClient(conn).SignIn(ctx, &googlemeetv1.ProfileRequest{RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			reread()
			var finished atomic.Bool
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Sign the bot in to Google"), Detail: answer.GetSaid(), Action: w.T("I signed in"),
					About: w.T("Sign in to Google in the bot's browser window, then come back here. Cancel closes that window."),
					Close: func() {
						close()
						if finished.Load() {
							return
						}
						run.Do(w.T("Meetings"), func(ctx context.Context, conn core.Conn) error {
							_, err := googlemeetv1connect.NewMeetServiceClient(conn).SignedIn(ctx, &googlemeetv1.ProfileRequest{RequestId: uuid.NewString()})
							reread()
							return err
						})
					},
					Run: func(ctx context.Context) error {
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*googlemeetv1.SignInResponse, error) {
							return googlemeetv1connect.NewMeetServiceClient(conn).SignedIn(ctx, &googlemeetv1.ProfileRequest{RequestId: uuid.NewString()})
						})
						if err != nil {
							return err
						}
						reread()
						if !answer.GetSignedIn() {
							return errors.New(cmp.Or(answer.GetSaid(), w.T("Google does not show the bot as signed in yet.")))
						}
						finished.Store(true)
						tell(answer.GetSaid())
						return nil
					}})
			})
			return nil
		})
	}
	signOut := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Sign the bot out of Google?"), Danger: true, Action: w.T("Sign out"), Close: close,
				About: w.T("The bot forgets the Google account and joins calls as a guest."),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*googlemeetv1.SignInResponse, error) {
						return googlemeetv1connect.NewMeetServiceClient(conn).SignOut(ctx, &googlemeetv1.ProfileRequest{RequestId: uuid.NewString()})
					})
					if err == nil {
						tell(answer.GetSaid())
						reread()
					}
					return err
				}})
		})
	}
	where := func() {
		options := []kit.Option{{Value: "", Title: w.T("This host")}}
		if len(standing.GetPeers()) > 0 {
			options = append(options, kit.Option{Value: "auto", Title: w.T("The peer that hosts calls"),
				About: w.T("Picks the only peer set up to host calls")})
		}
		for _, peer := range standing.GetPeers() {
			options = append(options, kit.Option{Value: peer, Title: peer, Group: w.T("Peers")})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Where the bot runs"), Options: options, Current: node, Close: close,
				Submit: func(_ context.Context, value string) error {
					setNode(value)
					setChosen("")
					return nil
				}})
		})
	}

	// Once the status was read, a /meet verb that asks for something opens its dialog.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !status.Ready {
			return nil
		}
		acted.Current = true
		rest := strings.Join(words, " ")
		switch verb {
		case "join":
			address := ""
			if len(words) > 0 {
				address = words[0]
			}
			join(address)
		case "say":
			if meetLive(current) {
				say(rest)
			}
		case "leave", "stop":
			if meetLive(current) {
				leave()
			}
		case "transcript", "read":
			last := int32(0)
			if len(words) > 0 {
				if n, err := strconv.Atoi(words[0]); err == nil && n > 0 {
					last = int32(min(n, 1<<20))
				}
			}
			transcript(current.GetId(), last)
		case "calls", "list":
			setTab("calls")
		case "signed", "done":
			run.Do(w.T("Meetings"), func(ctx context.Context, conn core.Conn) error {
				answer, err := googlemeetv1connect.NewMeetServiceClient(conn).SignedIn(ctx, &googlemeetv1.ProfileRequest{RequestId: uuid.NewString()})
				if err == nil {
					tell(answer.GetSaid())
					reread()
				}
				return err
			})
		case "signin":
			if !standing.GetSignedIn() {
				signIn()
			}
		case "signout":
			if standing.GetSignedIn() {
				signOut()
			}
		}
		return nil
	}, status.Ready)

	note := w.T("Joins as a guest")
	if standing.GetSignedIn() {
		note = w.T("Signed in to Google")
	}
	if node != "" {
		note = w.T("%[1]s, on %[2]s", note, cmp.Or(status.Value.GetNode(), node))
	}
	if !status.Ready {
		note = ""
	}
	page := kit.PageProps{Title: w.T("Meetings"), Note: note, Tab: tab, OnTab: setTab, Close: open.Close,
		Busy: run.Busy || (status.Loading || calls.Loading) && status.Ready,
		Tabs: []kit.Tab{{ID: "calls", Title: w.As("meeting", "Calls"), Count: len(listed)}, {ID: "bot", Title: w.T("Bot")}}}
	joinAct := kit.Action{Key: "n", Title: w.T("join"), Run: func() { join("") }}
	whereAct := kit.Action{Key: "p", Title: w.T("where it runs"), Off: off(len(standing.GetPeers()) == 0 && node == "", w.T("No peer is set up to host calls.")),
		Run: where}
	sign := kit.Action{Key: "a", Title: w.T("sign in"), Run: signIn}
	if standing.GetSignedIn() {
		sign = kit.Action{Key: "d", Title: w.T("sign out"), Danger: true, Run: signOut}
	}
	settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("meet") }}
	again := kit.Action{Key: "R", Title: w.T("refresh"), Run: reread}
	loading := !status.Ready && status.Problem == "" || !calls.Ready && calls.Problem == ""

	if tab == "bot" {
		page.Actions = []kit.Action{sign, joinAct, whereAct, settings, again}
		if !status.Ready {
			return m.Fragment(kit.Page(page, kit.Empty(kit.EmptyProps{Loading: loading, Problem: status.Problem,
				Action: &kit.Action{Title: w.T("Refresh"), Run: reread}}))).Key("bot")
		}
		identity := w.T("A guest")
		if standing.GetIdentity() == "signed_in" {
			identity = w.T("The Google account it signed in with")
		}
		signed := w.T("No")
		if standing.GetSignedIn() {
			signed = w.T("Yes")
			if since := chatappsTime(standing.GetSignedAt()); !since.IsZero() {
				signed = w.T("Yes, since %s", roomsClock(w, since))
			}
		}
		launches := w.T("No, not supported on this host")
		if standing.GetLaunches() {
			launches = w.T("Yes")
		}
		chats := w.T("Only icebath clients control the bot")
		if standing.GetFromChats() {
			chats = w.T("Chat app users may control the bot")
		}
		followed := make([]string, 0, len(standing.GetFollowed()))
		for _, call := range standing.GetFollowed() {
			line := w.T("%[1]s on %[2]s", kit.OneLine(call.GetUrl()), call.GetPeer())
			if problem := call.GetProblem(); problem != "" {
				line = w.T("%[1]s: %[2]s", line, kit.OneLine(problem))
			}
			followed = append(followed, line)
		}
		return m.Fragment(kit.Page(page, kit.Scroll("meet-bot",
			kit.Heading(th, w.T("Meeting bot"), status.Value.GetSaid()),
			kit.Facts([]kit.Fact{
				{Name: w.T("Joins as"), Value: identity},
				{Name: w.T("Signed in to Google"), Value: signed},
				{Name: w.T("Signing in"), Value: chatappsWhen(standing.GetSigning(), w.T("The sign-in window is open"))},
				{Name: w.T("Runs here"), Value: chatappsWhen(standing.GetDriving(), w.T("Yes, this host runs the calls"))},
				{Name: w.T("Opens a browser"), Value: launches},
				{Name: w.T("Speaking"), Value: standing.GetDeviceMissing(), Tone: core.ToneWarn},
				{Name: w.T("Runner"), Value: standing.GetUnserved(), Tone: core.ToneWarn},
				{Name: w.T("From chat apps"), Value: chats},
				{Name: w.T("Peers"), Value: strings.Join(standing.GetPeers(), ", ")},
				{Name: w.T("Runs on"), Value: cmp.Or(status.Value.GetNode(), node)},
			}),
			kit.Part(th, w.T("Calls on peers"), kit.Items(th, core.ToneInfo, followed...)),
			kit.Buttons("meet-bot-act", sign, joinAct, whereAct, settings),
		))).Key("bot")
	}

	page.Actions = []kit.Action{joinAct, whereAct, sign, settings, again}
	return m.Fragment(kit.Browse(kit.BrowseProps[*googlemeetv1.Call]{
		Page: page, ID: "meet-calls", Items: listed, Choose: chosen,
		Chosen: func(call *googlemeetv1.Call) { setChosen(call.GetId()) },
		Empty: kit.EmptyProps{Loading: loading, Problem: cmp.Or(status.Problem, calls.Problem), Title: w.T("No calls yet"),
			About:  w.T("Send the bot into a Google Meet call. It takes notes from the captions and can speak when you ask."),
			Action: &kit.Action{Title: w.T("Join a call"), Run: joinAct.Run}},
		Row: func(call *googlemeetv1.Call) kit.Row {
			tone, busy := meetTone(call)
			row := kit.Row{Key: call.GetId(), Title: kit.OneLine(cmp.Or(call.GetUrl(), call.GetId())), Tone: tone, Busy: busy,
				Note: w.T("%[1]s, %[2]s", meetState(w, call), w.N(call.GetLines(), "%d line", "%d lines", call.GetLines())),
				Find: call.GetName() + " " + call.GetId()}
			if asked := chatappsTime(call.GetAsked()); !asked.IsZero() {
				row.Group = kit.Day(w, asked)
			}
			if call.GetMode() == "speak" {
				row.Badge = w.T("speaks")
			}
			return row
		},
		Detail: func(call *googlemeetv1.Call) m.Node {
			tone, _ := meetTone(call)
			limit := ""
			if seconds := call.GetDurationSeconds(); seconds > 0 {
				limit = w.Span(time.Duration(seconds) * time.Second)
			}
			mode := w.T("Listens with the microphone off")
			if call.GetMode() == "speak" {
				mode = w.T("Listens and speaks when asked")
			}
			lastCaption := ""
			if at := chatappsTime(call.GetLastCaption()); !at.IsZero() {
				lastCaption = kit.Since(w, at)
			}
			summary := call.GetSummarySaid()
			if call.GetSummaryOwed() {
				summary = w.T("Writing the summary")
			}
			var lines m.Node
			if heard.Value.GetId() == call.GetId() && len(heard.Value.GetLines()) > 0 {
				lines = kit.Block(th, strings.Join(heard.Value.GetLines(), "\n"))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(call.GetUrl(), call.GetId())), ""),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: meetState(w, call), Tone: tone},
					{Name: w.T("Problem"), Value: call.GetError(), Tone: core.ToneError},
					{Name: w.T("Name in the call"), Value: call.GetName()},
					{Name: w.T("The bot"), Value: mode},
					{Name: w.T("Asked"), Value: kit.Since(w, chatappsTime(call.GetAsked()))},
					{Name: w.T("Joined"), Value: kit.Since(w, chatappsTime(call.GetJoined()))},
					{Name: w.T("Left"), Value: kit.Since(w, chatappsTime(call.GetEnded()))},
					{Name: w.T("Longest stay"), Value: limit},
					{Name: w.T("Lines"), Value: w.Number(call.GetLines())},
					{Name: w.T("Last caption"), Value: lastCaption},
					{Name: w.T("Microphone"), Value: call.GetMic()},
					{Name: w.T("Spoke"), Value: chatappsWhen(call.GetSpoken() > 0, w.N(call.GetSpoken(), "%d time", "%d times", call.GetSpoken()))},
					{Name: w.T("Interrupted"), Value: kit.Since(w, chatappsTime(call.GetBargedIn()))},
					{Name: w.T("Taken over"), Value: chatappsWhen(call.GetResumed() > 0, w.N(call.GetResumed(), "%d time", "%d times", call.GetResumed()))},
					{Name: w.T("Summary"), Value: summary},
					{Name: w.T("Summary to"), Value: call.GetDeliver()},
					{Name: w.T("Transcript file"), Value: kit.Tilde(call.GetTranscriptPath()), Code: true},
					{Name: w.T("Call"), Value: call.GetId(), Code: true},
				}),
				kit.Part(th, w.T("Last lines"), lines),
			)
		},
		Actions: func(call *googlemeetv1.Call) []kit.Action {
			id, address := call.GetId(), call.GetUrl()
			active := meetLive(call) && call.GetId() == current.GetId()
			return []kit.Action{
				{Key: "enter", Title: w.T("transcript"), Main: true, Run: func() { transcript(id, 0) }},
				{Key: "y", Title: w.T("say"), Off: off(!active || call.GetState() != "in_call" || call.GetMode() != "speak",
					w.T("The bot speaks only in a live call, when it joined to speak.")), Run: func() { say("") }},
				{Key: "l", Title: w.T("leave"), Off: off(!active, w.T("The bot is not in this call.")), Run: leave},
				{Key: "o", Title: w.T("open call"), Off: off(address == "", w.T("This call has no link.")), Run: func() { nav.Link(address) }},
				{Key: "c", Title: w.T("copy link"), Off: off(address == "", w.T("This call has no link.")), Run: func() {
					clip.Copy(address)
					tell(w.T("Copied %s.", address))
				}},
			}
		},
	})).Key("calls")
})
