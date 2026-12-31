// Package meetings is the Meetings page of the Toolbox: the bot that joins Google Meet calls, and the summaries of Microsoft Teams
// meetings.
package meetings

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	googlemeetv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1/googlemeetv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "meetings", Title: "Meetings", Aliases: []string{"google meet", "teams", "calls", "transcript"},
		Targets: []string{"meet", "teams-pipeline"},
		Areas:   []string{"meet", "teams_pipeline", "msgraph", "auxiliary.meeting_summary", "auxiliary.teams_meeting_summary"},
		View:    func(v shell.Visit) element.Node { return view(v) }}
}

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	return ui.Parts("Meetings", kit.UseTabs(c, v, "meet", func(v shell.Visit) string {
		if v.Target == "teams-pipeline" || strings.HasPrefix(v.Argument, "teams") {
			return "teams"
		}
		return "meet"
	}),
		ui.Part{ID: "meet", Label: "Google Meet", Content: kit.Tab("meet", meet())},
		ui.Part{ID: "teams", Label: "Teams summaries", Content: kit.Tab("teams", teams())},
		settingsform.Part("meetings", v))
})

// The states of a call (googlemeet.v1.Call.state).
const (
	waits   = "waiting"
	joins   = "joining"
	lobby   = "lobby"
	inCall  = "in_call"
	left    = "left"
	speaks  = "speak"
	listens = "transcribe"
)

// account is the Google account of the bot, as SignInService names it.
var account = icebath.SignInSubject{Kind: icebath.SignInTool, Name: "google_meet"}

// joining is a call to join.
type joining struct{ url, mode string }

// at is something to do to the call on a computer.
type at struct{ node, text string }

// How often a call is read again, which no stream tells of: while one is on, and while none is.
const (
	often  = 2 * time.Second
	seldom = 10 * time.Second
)

var meet = component.View(func(c *state.Ctx) element.Node {
	words, tell := link.Words(c), kit.UseTell(c)
	node, move := state.UseState(c, "") // The other icebath whose bot shows, empty for this one's.
	open, show := state.UseState(c, "") // The dialog that is open.
	status := link.Load(c, func(ctx context.Context, conn link.Conn) (*googlemeetv1.StatusResponse, error) {
		return googlemeetv1connect.NewMeetServiceClient(conn).Status(ctx, &googlemeetv1.NodeRequest{Node: node})
	}, node)
	calls := link.Load(c, func(ctx context.Context, conn link.Conn) (*googlemeetv1.CallsResponse, error) {
		return googlemeetv1connect.NewMeetServiceClient(conn).Calls(ctx, &googlemeetv1.NodeRequest{Node: node})
	}, node)
	who := signin.Load(c, "", account, false)
	now, _ := status.Value()
	live := now.GetCall().GetId() != "" && now.GetCall().GetState() != left
	reread := func() { status.Reload(); calls.Reload() }
	pause := seldom
	if live {
		pause = often
	}
	state.UseInterval(c, pause, reread)

	join := link.Do(c, link.Act[joining]{Name: "Join the call",
		Done: func(_ joining, out link.Outcome) { reread(); tell("Google Meet", out) },
		Call: func(ctx context.Context, conn link.Conn, j joining) (link.Outcome, error) {
			done, err := googlemeetv1connect.NewMeetServiceClient(conn).Join(ctx, &googlemeetv1.JoinRequest{Node: node, Url: strings.TrimSpace(j.url), Mode: j.mode, RequestId: rand.Text()})
			return told(done), err
		}})
	leave := link.Do(c, link.Act[at]{Name: "Leave the call",
		Ask: func(a at) *link.Question {
			return &link.Question{Title: "Have the bot leave " + a.text + "?", Text: "It stops writing the transcript. What it has so far stays.", Yes: "Leave", Danger: true}
		},
		Done: func(at, link.Outcome) { reread() },
		Call: func(ctx context.Context, conn link.Conn, a at) (link.Outcome, error) {
			done, err := googlemeetv1connect.NewMeetServiceClient(conn).Leave(ctx, &googlemeetv1.LeaveRequest{Node: a.node, RequestId: rand.Text()})
			said := "The bot left the call."
			if done.GetCall().GetState() != left {
				said = "The bot is on its way out of the call."
			}
			return link.Did(cmp.Or(done.GetSaid(), said)), err
		}})
	say := link.Do(c, link.Act[at]{Name: "Say it in the call",
		Done: func(_ at, out link.Outcome) { reread(); tell("Google Meet", out) },
		Call: func(ctx context.Context, conn link.Conn, a at) (link.Outcome, error) {
			done, err := googlemeetv1connect.NewMeetServiceClient(conn).Say(ctx, &googlemeetv1.SayRequest{Node: a.node, Text: a.text, RequestId: rand.Text()})
			return link.Did(done.GetSaid()), err
		}})
	signOut := signin.UseSignOut(c, "", "Google Meet", func() { who.Reload(); reread() })

	var dialog element.Node
	switch open {
	case "join":
		dialog = kit.Ask(kit.AskProps[joining]{Title: "Join a Google Meet call", Yes: "Join", Shut: func() { show("") }, Send: join.Submit,
			About: "The bot joins as a participant everyone sees, and writes down what is said.",
			Fields: func(value state.Binding[joining]) element.Node {
				return component.Col(component.Props{Gap: 1},
					kit.Entry{Label: "Address of the call", Example: "https://meet.google.com/abc-defg-hij", First: true, Needed: true}.In(value.Field(func(j *joining) *string { return &j.url })),
					component.RadioGroup(component.RadioGroupProps[string]{Field: component.Field[string]{Props: component.Props{Label: "What it does"}, Value: value.Field(func(j *joining) *string { return &j.mode })},
						Choices: component.Choices[string]{Options: []component.Choice[string]{
							{Item: component.Item{Label: "As the settings say"}}, {Item: component.Item{Label: "Listen only"}, Value: listens}, {Item: component.Item{Label: "Listen and speak"}, Value: speaks}}}}))
			}})
	case "say":
		dialog = kit.Ask(kit.AskProps[string]{Title: "Say something in the call", Yes: "Say it", Shut: func() { show("") },
			About: "The bot reads it aloud to everyone in the call.",
			Fields: func(value state.Binding[string]) element.Node {
				return kit.Entry{Label: "What to say", First: true, Needed: true}.In(value)
			},
			Send: func(ctx context.Context, text string) error { return say.Submit(ctx, at{node, text}) }})
	case "sign in":
		dialog = signin.Dialog(signin.DialogProps{Title: "Sign the bot in to Google", Close: func() { show("") }, Props: signin.Props{Subject: account, Done: func(*icebath.SignedIn) { who.Reload(); reread() }}})
	}

	return element.Fragment(dialog, ui.Show(status, func(s *googlemeetv1.StatusResponse) element.Node {
		page := []ui.Command{ui.Can("Join a call", "n", func() { show("join") })}
		if signed, ok := who.Value(); ok {
			if signed.GetState() == signinv1.State_STATE_SIGNED_IN {
				page = append(page, ui.Do("Sign the bot out", "shift+o", signOut, account))
			} else {
				page = append(page, ui.Can("Sign the bot in", "i", func() { show("sign in") }))
			}
		}
		if peers := s.GetStanding().GetPeers(); len(peers) > 0 {
			nodes := append([]string{""}, peers...)
			next := nodes[(slices.Index(nodes, node)+1)%len(nodes)]
			page = append(page, ui.Can("Show the bot of "+kit.Plain(cmp.Or(next, "this server")), "v", func() { move(next) }))
		}
		all, listed := calls.Value()
		var broken element.Node
		if !listed || calls.Phase() == link.Broken {
			broken = ui.Show(calls, func(*googlemeetv1.CallsResponse) element.Node { return nil })
		}
		items := all.GetCalls()
		if s.GetCall().GetId() != "" { // The newest state of the current call.
			items = append([]*googlemeetv1.Call{s.GetCall()}, slices.DeleteFunc(slices.Clone(items), func(x *googlemeetv1.Call) bool { return x.GetId() == s.GetCall().GetId() })...)
		}
		shown := page
		if len(items) == 0 {
			shown = page[1:] // The empty list offers to join.
		}
		var bar []element.Node
		if len(shown) > 0 {
			bar = []element.Node{ui.Buttons(false, shown...)}
		}
		return ui.Page(bar, bot(botProps{s, who, node}), broken, ui.Browse(ui.Browser[*googlemeetv1.Call]{Label: "Calls", Items: items, Key: (*googlemeetv1.Call).GetId,
			Page: page, Row: func(x *googlemeetv1.Call) ui.Row { return called(words, x) },
			Commands: func(x *googlemeetv1.Call) []ui.Command {
				if x.GetState() == left {
					return nil
				}
				var all []ui.Command
				if x.GetMode() == speaks {
					all = append(all, ui.Can("Say something", "s", func() { show("say") }))
				}
				return append(all, ui.Do("Leave", "x", leave, at{node, place(x)}))
			},
			Detail: func(x *googlemeetv1.Call) element.Node { return call(callProps{x, node}) },
			Empty:  ui.Empty("No calls", "The bot joins a Google Meet call you give it, writes down what is said and sums it up.", page[0])}))
	}))
})

// told is the outcome of a join. A call that failed says so in its record.
func told(done *googlemeetv1.CallResponse) link.Outcome {
	if why := done.GetCall().GetError(); why != "" {
		return link.Outcome{Tone: link.Broke, Said: kit.Plain(why), Detail: done.GetSaid()}
	}
	_, word := stage(done.GetCall())
	return link.Outcome{Said: cmp.Or(done.GetSaid(), word+".")}
}

// place is the part of a call's address that names it.
func place(x *googlemeetv1.Call) string {
	return kit.Plain(strings.TrimPrefix(x.GetUrl(), "https://"))
}

// stage says where the bot is with a call.
func stage(x *googlemeetv1.Call) (ui.State, string) {
	switch x.GetState() {
	case waits:
		return ui.Working, "Waiting to join"
	case joins:
		return ui.Working, "Joining"
	case lobby:
		return ui.Attention, "Waiting to be let in"
	case inCall:
		return ui.Good, "In the call"
	case left:
		if x.GetError() != "" {
			return ui.Failed, "Failed"
		}
		return ui.Off, "Left"
	}
	return ui.Plain, x.GetState()
}

func called(words *lang.Language, x *googlemeetv1.Call) ui.Row {
	mark, word := stage(x)
	r := ui.Row{State: mark, Name: place(x), Status: word}
	if x.GetAsked() != nil {
		r.About = words.When(x.GetAsked().AsTime().Local())
	}
	return r
}

type botProps struct {
	*googlemeetv1.StatusResponse
	who  link.Data[*signinv1.SignIn]
	node string
}

// bot says what keeps the bot from calls and what account it joins with, in a line or two.
var bot = component.New(func(c *state.Ctx, p botProps) element.Node {
	s := p.GetStanding()
	var notes []element.Node
	if p.node != "" {
		notes = append(notes, ui.Status(ui.Plain, "This is the bot of "+kit.Plain(p.node)+"."))
	}
	if !s.GetLaunches() && p.node == "" {
		notes = append(notes, ui.Status(ui.Failed, "The server cannot start a browser, so the bot joins no call here."))
	}
	if s.GetUnserved() != "" {
		notes = append(notes, ui.Status(ui.Attention, s.GetUnserved()))
	}
	if p.GetSaid() != "" && p.GetSaid() != s.GetUnserved() {
		notes = append(notes, ui.Status(ui.Attention, kit.Plain(p.GetSaid())))
	}
	for _, f := range s.GetFollowed() {
		if f.GetProblem() != "" {
			notes = append(notes, ui.Status(ui.Failed, "The call on "+kit.Plain(f.GetPeer())+": "+kit.Plain(f.GetProblem())))
		}
	}
	joins := "Joins as a guest."
	if s.GetIdentity() == "signed_in" {
		joins = "Joins with its Google account."
	}
	if _, ok := p.who.Value(); !ok && p.who.Err() != nil {
		notes = append(notes, ui.Status(ui.Failed, link.Sentence(p.who.Err())))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, append(notes, ui.Quiet(joins, ui.Line))...)
})

type callProps struct {
	call *googlemeetv1.Call
	node string
}

// call is a call with what was said in it.
var call = component.New(func(c *state.Ctx, p callProps) element.Node {
	words, x := link.Words(c), p.call
	said := link.Load(c, func(ctx context.Context, conn link.Conn) (*googlemeetv1.TranscriptResponse, error) {
		return googlemeetv1connect.NewMeetServiceClient(conn).Transcript(ctx, &googlemeetv1.TranscriptRequest{Node: p.node, Id: x.GetId()})
	}, p.node, x.GetId())
	lines := state.UseRef(c, x.GetLines())
	state.UseEffect(c, func() state.Cleanup {
		if lines.Current != x.GetLines() { // The transcript that shows stays until the longer one is there.
			lines.Current = x.GetLines()
			said.Reload()
		}
		return nil
	}, state.On(x.GetLines(), x.GetState()))

	var facts []ui.Fact
	if why := cmp.Or(x.GetError(), reasons[x.GetReason()]); why != "" {
		facts = append(facts, ui.Fact{Label: "Why it left", Value: kit.Plain(why)})
	}
	facts = append(facts, ui.Fact{Label: "What it does", Value: map[string]string{listens: "Listens", speaks: "Listens and speaks"}[x.GetMode()]}, ui.Fact{Label: "Its name there", Value: kit.Plain(x.GetName())})
	add := func(label, value string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: kit.Plain(value)})
		}
	}
	if x.GetJoined() != nil {
		add("Joined", words.When(x.GetJoined().AsTime().Local()))
	}
	if x.GetEnded() != nil {
		add("Left", words.When(x.GetEnded().AsTime().Local()))
	}
	if x.GetDurationSeconds() > 0 {
		add("Stays at most", words.Span(time.Duration(x.GetDurationSeconds())*time.Second))
	}
	if x.GetState() == inCall {
		add("Captions", map[bool]string{true: "It reads them", false: "It does not see them yet"}[x.GetCaptioning()])
		if x.GetMode() == speaks {
			add("Microphone", map[string]string{"on": "On", "off": "Off"}[x.GetMic()])
			add("Said so far", strconv.Itoa(int(x.GetSpoken())))
		}
	}
	add("Summary", cmp.Or(x.GetSummarySaid(), map[bool]string{true: "It is still to come"}[x.GetSummaryOwed()], map[bool]string{true: "Made after the call"}[x.GetSummary() && x.GetState() != left],
		map[bool]string{true: "None is made"}[!x.GetSummary()]))
	return kit.Stack(ui.Sheet(facts...), kit.Section("What was said", ui.Show(said, func(t *googlemeetv1.TranscriptResponse) element.Node {
		if len(t.GetLines()) == 0 {
			if t.GetLive() {
				return ui.Quiet("Nothing yet.")
			}
			return ui.Quiet("Nothing was written down.")
		}
		return component.Stream(component.StreamProps{Props: component.Props{Label: "Transcript", Height: style.Cells(min(len(t.GetLines()), 16)), FlexShrink: style.Off}, Content: kit.Plains(t.GetLines())})
	})))
})

// reasons say why the bot left (googlemeet.v1.Call.reason).
var reasons = map[string]string{"asked": "You had it leave.", "duration_expired": "Its time in the call was over.", "lobby_timeout": "Nobody let it in.",
	"denied": "It was not let in.", "join_refused": "Google Meet refused to let it join.", "knock_expired": "Its request to join ran out.", "meeting_ended": "The meeting ended.",
	"removed": "Somebody removed it.", "page_closed": "Its browser page closed.", "failed": "It failed.", "icebath_stopped": "icebath stopped.",
	"replaced": "Another call took its place.", "forgotten": "No icebath ran the call any more."}
