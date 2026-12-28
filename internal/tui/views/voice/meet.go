package voice

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	googlemeetv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1/googlemeetv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tab IDs in the meetings view.
const (
	meetCall       = "call"
	meetTranscript = "transcript"
	meetCalls      = "calls"
)

// invitation is the meetings view's parsed argument, which uses the same words as the /meet command.
type invitation struct {
	node string // Peer that runs the bot. Empty means the server's computer.
	tab  string
	last int                       // Maximum number of transcript lines to show. Zero means all lines.
	join *googlemeetv1.JoinRequest // Call to join, or nil
	say  string                    // Text to say in the call
}

// parseMeet parses the meetings view's argument: an optional @peer, then a verb and its text.
func parseMeet(arg string) invitation {
	node, rest := splitAt(arg)
	at := invitation{node: node, tab: meetCall}
	verb, rest, _ := strings.Cut(rest, " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(verb) {
	case "transcript", "read":
		at.tab = meetTranscript
		at.last, _ = strconv.Atoi(rest)
	case "calls", "list":
		at.tab = meetCalls
	case "say":
		at.say = rest
	case "join":
		at.join = parseJoin(rest)
	}
	return at
}

// parseJoin parses a call's address and its options in any order: speak or listen, "for" with a duration, and "to" with a destination.
func parseJoin(text string) *googlemeetv1.JoinRequest {
	join := &googlemeetv1.JoinRequest{}
	words := strings.Fields(text)
	for i := 0; i < len(words); i++ {
		switch word := strings.ToLower(words[i]); {
		case word == "speak" || word == "transcribe":
			join.Mode = word
		case word == "listen":
			join.Mode = "transcribe"
		case word == "for" && i+1 < len(words):
			i++
			join.Duration = words[i]
		case word == "to" && i+1 < len(words):
			i++
			join.Deliver = words[i]
		default:
			join.Url = words[i]
		}
	}
	return join
}

// meet calls the meetings service for one computer.
type meet struct {
	desk
	node string
}

// api returns the meetings service's client.
func (m meet) api() googlemeetv1connect.MeetServiceClient {
	return googlemeetv1connect.NewMeetServiceClient(m.env.Conn())
}

// meetings is the view for the bot that joins Google Meet calls.
var meetings = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	start := state.UseMemo(c, func() invitation { return parseMeet(arg) }, state.On(arg))
	node, setNode := state.UseState(c, start.node)
	m := meet{desk: desk{env: env}, node: node}
	account := useAccount(c, m.desk, "google_meet")
	status := kit.UseQuery(c, func(ctx context.Context) (*googlemeetv1.StatusResponse, error) {
		return m.api().Status(ctx, &googlemeetv1.NodeRequest{Node: node})
	}, node)
	calls := kit.UseQuery(c, func(ctx context.Context) (*googlemeetv1.CallsResponse, error) {
		return m.api().Calls(ctx, &googlemeetv1.NodeRequest{Node: node})
	}, node)
	call := status.Value.GetCall()
	on := running(call)
	reload := func() {
		status.Reload()
		calls.Reload()
	}
	// The server does not stream the call's status, so the view polls while a call is in progress.
	state.UseInterval(c, 4*time.Second, func() {
		if on {
			status.Reload()
		}
	})
	state.UseEffect(c, func() state.Cleanup {
		switch {
		case start.join != nil:
			m.join(start.join, reload)
		case start.say != "":
			m.say(start.say, reload)
		}
		return nil
	}, state.OnMount)

	actions := []kit.Action{
		{Label: kit.T("Join a call"), Key: "a", Primary: !on, Do: func() { m.join(&googlemeetv1.JoinRequest{}, reload) }},
		{Label: kit.T("Say something"), Key: "s", Primary: on, Disabled: !on, Do: func() { m.say("", reload) }},
		{Label: kit.T("Leave the call"), Key: "l", Tone: style.Danger, Disabled: !on,
			Confirm: kit.T("Make the bot leave the call? The transcript is kept."), Run: func(ctx context.Context) error {
				answer, err := m.api().Leave(ctx, &googlemeetv1.LeaveRequest{Node: node, RequestId: uuid.NewString()})
				if err == nil {
					env.Notify(style.Success, kit.T("The bot is leaving the call"), answer.GetSaid())
					reload()
				}
				return err
			}},
		{Label: kit.T("Where the bot runs"), Key: "n", Do: func() { m.chooseNode(status.Value.GetStanding().GetPeers(), setNode) }},
	}
	actions = append(actions, m.accountActions(account.Value, "google_meet", kit.T("Google Meet"), func() {
		account.Reload()
		status.Reload()
	})...)
	actions = append(actions, m.settings("meet"), kit.Action{Label: kit.T("Reload"), Key: "r", Do: func() {
		reload()
		account.Reload()
	}})

	count := ""
	if n := len(calls.Value.GetCalls()); n > 0 {
		count = kit.Number(n)
	}
	where := kit.T("The bot runs on the server's computer.")
	if node != "" {
		where = kit.T("The bot runs on %s.", kit.Or(status.Value.GetNode(), node))
	}
	return kit.Body(kit.BodyProps{}, toolbar(actions), kit.Quiet(where),
		kit.Tabs(start.tab,
			kit.Tab{ID: meetCall, Label: kit.T("Call"), Content: kit.Load(status, func(r *googlemeetv1.StatusResponse) element.Node {
				return scroll(accountStanding(account.Value), callStanding(call, r.GetSaid()), callFacts(call), botFacts(r.GetStanding()),
					followed(r.GetStanding().GetFollowed()))
			})},
			kit.Tab{ID: meetTranscript, Label: kit.T("Transcript"), Content: transcript(transcriptProps{meet: m, id: call.GetId(), last: start.last, live: on})},
			kit.Tab{ID: meetCalls, Label: kit.T("Calls"), Badge: count, Content: kit.Load(calls, func(r *googlemeetv1.CallsResponse) element.Node {
				return callTable(m, r.GetCalls())
			})},
		))
})

// running reports whether the bot is joining a call or already in it.
func running(call *googlemeetv1.Call) bool {
	return call != nil && call.GetState() != "left"
}

// join asks which call to join and how, and sends the bot to it.
func (m meet) join(start *googlemeetv1.JoinRequest, done func()) {
	title := kit.T("Join a call")
	start = proto.Clone(start).(*googlemeetv1.JoinRequest)
	start.Node, start.Session = m.node, m.session()
	m.env.Go(title, func(ctx context.Context) error {
		// The list of summary destinations is only a convenience, so the form opens without it if it cannot be loaded.
		var places []kit.Choice
		if found, err := m.config().Options(ctx, &configv1.OptionsRequest{Key: "meet.deliver", Picks: "deliver"}); err == nil {
			for _, o := range found.GetOptions() {
				places = append(places, kit.Choice{
					Value: o.GetValue(), Label: o.GetTitle(), About: o.GetDescription(), Badge: o.GetBadge(), Group: o.GetGroup(), Disabled: o.GetUnavailable(),
				})
			}
		}
		m.env.Ask(title, kit.FormProps{
			Message: start, Only: []string{"url", "mode", "name", "duration", "summary", "deliver", "headed"}, Yes: kit.T("Join"),
			Labels: map[string]string{
				"url": kit.T("Call address"), "mode": kit.T("Bot mode"), "name": kit.T("Bot name"),
				"duration": kit.T("Time limit"), "summary": kit.T("Write a summary"), "deliver": kit.T("Send the summary to"),
				"headed": kit.T("Show the bot's browser window"),
			},
			Hints: map[string]string{
				"url": kit.T("For example, https://meet.google.com/abc-defg-hij."), "mode": kit.T("If you do not choose a mode, the settings decide."),
				"name":     kit.T("Leave it empty to use the name from the settings."),
				"duration": kit.T("For example, 30m or 2h. Enter \"none\" to remove the limit, or leave it empty to use the limit from the settings."),
				"summary":  kit.T("The bot writes it after the call. If you do not set this, the settings decide."),
				"deliver":  kit.T("If you do not choose a destination, the summary goes where the settings say, or otherwise to the session open in the chat."),
				"headed":   kit.T("The window opens on the bot's computer."),
			},
			Choices: map[string][]kit.Choice{"deliver": places, "mode": {
				{Value: "transcribe", Label: kit.T("Listen"), About: kit.T("Transcribe the call")},
				{Value: "speak", Label: kit.T("Listen and speak"), About: kit.T("Also speak the text that you or the agent give it")},
			}},
			OnSubmit: func(ctx context.Context, filled proto.Message) error {
				answer, err := m.api().Join(ctx, filled.(*googlemeetv1.JoinRequest))
				if err == nil {
					m.env.Notify(style.Success, kit.T("The bot is joining the call"), answer.GetSaid())
					done()
				}
				return m.told(title, err)
			},
		})
		return nil
	})
}

// say asks for a text for the bot to speak in the call.
func (m meet) say(start string, done func()) {
	m.env.Prompt(kit.Prompt{Title: kit.T("Say something in the call"), Label: kit.T("Text"), Value: start, Lines: true, Yes: kit.T("Say it"),
		Submit: func(ctx context.Context, text string) error {
			answer, err := m.api().Say(ctx, &googlemeetv1.SayRequest{Node: m.node, Text: text, RequestId: uuid.NewString()})
			if err == nil {
				m.env.Notify(style.Success, kit.T("The bot is speaking"), answer.GetSaid())
				done()
			}
			return err
		}})
}

// chooseNode asks which computer runs the bot.
func (m meet) chooseNode(peers []string, take func(string)) {
	options := []kit.Choice{
		{Label: kit.T("The server's computer")},
		{Value: "auto", Label: kit.T("Automatic"), About: kit.T("The peer that is set up for calls")},
	}
	for _, p := range peers {
		options = append(options, kit.Choice{Value: p, Group: kit.T("Peers")})
	}
	m.env.Choose(kit.Choosing{Title: kit.T("Where the bot runs"), Options: options, Custom: true, Pick: func(_ context.Context, node string) error {
		take(strings.TrimPrefix(node, "@"))
		return nil
	}})
}

// callState returns a call's state in words, and its tone.
func callState(call *googlemeetv1.Call) (string, style.Tone) {
	switch call.GetState() {
	case "waiting":
		return kit.T("Waiting to start"), style.Secondary
	case "joining":
		return kit.T("Joining"), style.Secondary
	case "lobby":
		return kit.T("Waiting to be let in"), style.Warning
	case "in_call":
		return kit.T("In the call"), style.Success
	case "left":
		return kit.T("Ended"), style.Neutral
	}
	return call.GetState(), style.Neutral
}

// leftWords explains why the bot left a call.
func leftWords(reason string) string {
	switch reason {
	case "":
		return ""
	case "asked":
		return kit.T("It was asked to leave.")
	case "duration_expired":
		return kit.T("It reached its time limit.")
	case "lobby_timeout":
		return kit.T("Nobody let it in.")
	case "denied", "join_refused":
		return kit.T("It was not let in.")
	case "knock_expired":
		return kit.T("Its request to join expired.")
	case "meeting_ended":
		return kit.T("The call ended.")
	case "removed":
		return kit.T("Somebody removed it from the call.")
	case "page_closed":
		return kit.T("Its browser page closed.")
	case "failed":
		return kit.T("It failed.")
	case "icebath_stopped":
		return kit.T("The server stopped.")
	case "replaced":
		return kit.T("Another call replaced it.")
	case "forgotten":
		return kit.T("The bot for this call is gone.")
	}
	return kit.Humanize(reason)
}

// callStanding shows the bot's current state in a banner.
func callStanding(call *googlemeetv1.Call, said string) element.Node {
	if call == nil {
		return kit.Banner(style.Neutral, joined(kit.T("The bot has not been in a call yet."), said))
	}
	words, tone := callState(call)
	return kit.Banner(tone, joined(words+".", said))
}

// callFacts lists a call's details.
func callFacts(call *googlemeetv1.Call) element.Node {
	if call == nil {
		return nil
	}
	mode := kit.T("Listens")
	if call.GetMode() == "speak" {
		mode = kit.T("Listens and speaks")
	}
	longest := kit.T("No limit")
	if call.GetDurationSeconds() > 0 {
		longest = kit.Span(time.Duration(call.GetDurationSeconds()) * time.Second)
	}
	summary := kit.T("No")
	switch {
	case call.GetSummaryOwed():
		summary = kit.T("In progress")
	case call.GetSummarySaid() != "":
		summary = call.GetSummarySaid()
	case call.GetSummary():
		summary = kit.T("After the call")
	}
	microphone := ""
	switch call.GetMic() {
	case "on":
		microphone = kit.T("On")
	case "off":
		microphone = kit.T("Off")
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Address"), Value: call.GetUrl()},
		kit.Fact{Label: kit.T("Bot"), Value: kit.T("%s, %s", call.GetName(), strings.ToLower(mode))},
		kit.Fact{Label: kit.T("Joined"), Value: moment(call.GetJoined())},
		kit.Fact{Label: kit.T("Ended"), Value: joined(moment(call.GetEnded()), leftWords(call.GetReason()))},
		kit.Fact{Label: kit.T("Time limit"), Value: longest},
		kit.Fact{Label: kit.T("Transcript lines"), Value: kit.Number(call.GetLines())},
		kit.Fact{Label: kit.T("Latest line"), Value: moment(call.GetLastCaption())},
		kit.Fact{Label: kit.T("Microphone"), Value: microphone},
		kit.Fact{Label: kit.T("Texts spoken"), Value: kit.Number(call.GetSpoken())},
		kit.Fact{Label: kit.T("Summary"), Value: summary},
		kit.Fact{Label: kit.T("Summary goes to"), Value: call.GetDeliver()},
		kit.Fact{Label: kit.T("Problem"), Value: call.GetError(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Transcript file"), Value: call.GetTranscriptPath()},
	)
}

// moment formats a server time with its date. It returns an empty string if the time is not set.
func moment(at *timestamppb.Timestamp) string {
	if at == nil || at.GetSeconds() <= 0 {
		return ""
	}
	return kit.When(at.AsTime().Local())
}

// botFacts lists the bot's setup.
func botFacts(s *googlemeetv1.Standing) element.Node {
	if s == nil {
		return nil
	}
	joins := kit.T("As a guest")
	if s.GetIdentity() == "signed_in" {
		joins = kit.T("With its Google account")
	}
	return kit.Section(kit.T("Bot"), kit.Facts(
		kit.Fact{Label: kit.T("Joins"), Value: joins},
		kit.Fact{Label: kit.T("Google account"), Value: signedWords(s)},
		kit.Fact{Label: kit.T("Can open a browser"), Value: yesNo(s.GetLaunches()), Tone: good(s.GetLaunches())},
		kit.Fact{Label: kit.T("Calls unavailable"), Value: s.GetUnserved(), Tone: style.Warning},
		kit.Fact{Label: kit.T("Virtual microphone"), Value: s.GetDeviceMissing(), Tone: style.Warning},
		kit.Fact{Label: kit.T("Chat apps may control it"), Value: yesNo(s.GetFromChats())},
		kit.Fact{Label: kit.T("Peers"), Value: strings.Join(s.GetPeers(), ", ")},
	))
}

// signedWords describes the bot's Google sign-in.
func signedWords(s *googlemeetv1.Standing) string {
	switch {
	case s.GetSigning():
		return kit.T("A sign-in browser is open")
	case s.GetSignedIn() && s.GetSignedAt() != nil:
		return kit.T("Signed in since %s", moment(s.GetSignedAt()))
	case s.GetSignedIn():
		return kit.T("Signed in")
	}
	return kit.T("Not signed in")
}

// followed lists the calls on peers with a pending summary.
func followed(calls []*googlemeetv1.Followed) element.Node {
	if len(calls) == 0 {
		return nil
	}
	return kit.Section(kit.T("Calls on peers"), kit.Table(kit.TableProps[*googlemeetv1.Followed]{
		Label: kit.T("Calls on peers"), Items: calls, Rows: 5, Key: func(f *googlemeetv1.Followed) string { return f.GetPeer() + "/" + f.GetId() },
		Columns: []kit.Column[*googlemeetv1.Followed]{
			{Title: kit.T("Peer"), Width: 16, Text: (*googlemeetv1.Followed).GetPeer},
			{Title: kit.T("Address"), Width: style.Fr(1), Text: (*googlemeetv1.Followed).GetUrl},
			{Title: kit.T("Last checked"), Width: 14, Text: func(f *googlemeetv1.Followed) string { return kit.Short(f.GetTried().AsTime()) }},
			{Title: kit.T("Problem"), Width: style.Fr(1), Text: (*googlemeetv1.Followed).GetProblem},
		},
	}))
}

// callTable lists the bot's calls, latest first.
func callTable(m meet, calls []*googlemeetv1.Call) element.Node {
	open := func(call *googlemeetv1.Call) { m.env.Push(kit.T("Call"), callPage(callProps{meet: m, call: call})) }
	return kit.Table(kit.TableProps[*googlemeetv1.Call]{
		Label: kit.T("Calls"), Items: calls, Key: (*googlemeetv1.Call).GetId, OnOpen: open, Filter: len(calls) > 12,
		Empty: kit.T("The bot has not been in a call yet. Choose \"Join a call\" to send it to a call."),
		Columns: []kit.Column[*googlemeetv1.Call]{
			{Title: kit.T("Requested"), Width: 16, Text: func(call *googlemeetv1.Call) string { return kit.Short(call.GetAsked().AsTime()) }},
			{Title: kit.T("State"), Width: 20, Text: func(call *googlemeetv1.Call) string { return first(callState(call)) },
				Tone: func(call *googlemeetv1.Call) style.Tone { return second(callState(call)) }},
			{Title: kit.T("Address"), Width: style.Fr(2), Text: (*googlemeetv1.Call).GetUrl},
			{Title: kit.T("Lines"), Width: 7, Align: style.End, Text: func(call *googlemeetv1.Call) string { return kit.Number(call.GetLines()) }},
			{Title: kit.T("Summary"), Width: style.Fr(1), Quiet: true, Text: (*googlemeetv1.Call).GetSummarySaid},
		},
		Actions: func(call *googlemeetv1.Call) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Open"), Key: "v", Do: func() { open(call) }},
				{Label: kit.T("Copy the address"), Key: "c", Do: func() { m.env.Copy(call.GetUrl()) }},
				{Label: kit.T("Join again"), Key: "j", Hidden: running(call), Do: func() {
					m.join(&googlemeetv1.JoinRequest{Url: call.GetUrl(), Mode: call.GetMode(), Name: call.GetName()}, func() {})
				}},
			}
		},
	})
}

// callProps are the props of callPage.
type callProps struct {
	meet meet
	call *googlemeetv1.Call
}

// callPage shows one call and its transcript.
var callPage = component.New(func(_ *state.Ctx, props callProps) element.Node {
	words, tone := callState(props.call)
	return kit.Body(kit.BodyProps{}, kit.Banner(tone, words), callFacts(props.call),
		transcript(transcriptProps{meet: props.meet, id: props.call.GetId(), live: running(props.call)}))
})

// transcriptProps are the props of transcript.
type transcriptProps struct {
	meet meet
	id   string // Call to show. Empty means there is no call yet.
	last int    // Maximum number of lines to show. Zero means all lines.
	live bool   // The call is still in progress, so more lines can follow
}

// transcript shows a call's transcript.
var transcript = component.New(func(c *state.Ctx, props transcriptProps) element.Node {
	m := props.meet
	last, setLast := state.UseState(c, props.last)
	heard := kit.UseQuery(c, func(ctx context.Context) (*googlemeetv1.TranscriptResponse, error) {
		if props.id == "" {
			return nil, nil
		}
		return m.api().Transcript(ctx, &googlemeetv1.TranscriptRequest{Node: m.node, Id: props.id, Last: int32(last)})
	}, m.node, props.id, last, props.live)
	state.UseInterval(c, 3*time.Second, func() {
		if props.live {
			heard.Reload()
		}
	})
	if props.id == "" {
		return kit.Empty(kit.T("There is no call with a transcript yet."))
	}
	return kit.Load(heard, func(r *googlemeetv1.TranscriptResponse) element.Node {
		said := kit.N(r.GetTotal(), "%d line", "%d lines", r.GetTotal())
		if shown := len(r.GetLines()); shown < int(r.GetTotal()) {
			said = kit.T("The last %d of %d lines", shown, r.GetTotal())
		}
		if r.GetLive() {
			said = kit.T("%s, and the call is still in progress", said)
		}
		more := kit.Action{Label: kit.T("Show only the last lines"), Key: "t", Do: func() { setLast(50) }}
		if last > 0 {
			more = kit.Action{Label: kit.T("Show all lines"), Key: "t", Do: func() { setLast(0) }}
		}
		if len(r.GetLines()) == 0 {
			return kit.Empty(kit.T("This call's transcript is still empty."))
		}
		return stack(
			toolbar([]kit.Action{more,
				{Label: kit.T("Copy the transcript"), Key: "c", Do: func() { m.env.Copy(strings.Join(r.GetLines(), "\n")) }}}),
			kit.Quiet(said),
			component.Stream(component.StreamProps{
				Props: component.Props{Label: kit.T("Transcript"), Style: kit.Fill}, Content: r.GetLines(), Search: component.Filter{Show: true},
			}))
	})
})
