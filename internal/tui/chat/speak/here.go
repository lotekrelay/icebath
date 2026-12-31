package speak

import (
	"cmp"
	"context"
	"crypto/rand"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readEvery is how often the open conversations and voice mode on the server are read again, which no stream sends.
const readEvery = 3 * time.Second

// launch is how voice mode on the server starts.
type launch struct {
	trigger speechv1.Trigger
	keep    bool // It starts with the server from now on.
}

// herePart runs voice mode on the microphone and the speaker of the server's own computer, and shows its conversation live.
var herePart = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (*speechv1.HereState, error) {
		return speechv1connect.NewVoiceServiceClient(conn).HereStatus(ctx, &speechv1.HereStatusRequest{Profile: chat.Profile})
	}, chat.Profile)
	state.UseInterval(c, readEvery, read.Reload)
	return ui.Show(read, func(now *speechv1.HereState) element.Node { return hereView(hereProps{now, read.Reload}) })
})

type hereProps struct {
	now    *speechv1.HereState
	reload func()
}

var hereView = component.New(func(c *state.Ctx, p hereProps) element.Node {
	chat, now := state.Use(c, thread.Current), p.now
	trigger := state.UseBinding(c, state.Default(speechv1.Trigger_TRIGGER_UNSPECIFIED))
	start := link.Do(c, link.Act[launch]{Name: "Start voice on the server", Inline: true, Done: func(launch, link.Outcome) { p.reload() },
		Ask: func(how launch) *link.Question {
			text := "The microphone of the server's computer opens and listens to the room until you stop it."
			if how.keep {
				text += " It also starts with the server from now on."
			}
			return &link.Question{Title: "Listen on the server's computer?", Text: text, Yes: "Start"}
		},
		Call: func(ctx context.Context, conn link.Conn, how launch) (link.Outcome, error) {
			_, err := speechv1connect.NewVoiceServiceClient(conn).StartHere(ctx, &speechv1.HereStartRequest{Profile: chat.Profile, Trigger: how.trigger,
				Persist: how.keep, RequestId: rand.Text()})
			return link.Outcome{}, err
		}})
	stop := link.Do(c, link.Act[bool]{Name: "Stop voice on the server", Inline: true, Done: func(bool, link.Outcome) { p.reload() },
		Call: func(ctx context.Context, conn link.Conn, forget bool) (link.Outcome, error) {
			_, err := speechv1connect.NewVoiceServiceClient(conn).StopHere(ctx, &speechv1.HereStopRequest{Persist: forget, RequestId: rand.Text()})
			return link.Outcome{}, err
		}})
	// A start that failed may still have kept the setting, so the page reads again either way.
	_, tried := start.Outcome()
	state.UseEffect(c, func() state.Cleanup {
		if tried {
			p.reload()
		}
		return nil
	}, state.On(start.Pending()))

	var commands []ui.Command
	if now.GetRunning() {
		commands = append(commands, ui.Do("Stop", "g", stop, false))
	} else {
		commands = append(commands, ui.Do("Start", "g", start, launch{trigger: trigger.Get()}))
	}
	if now.GetEnabled() {
		commands = append(commands, ui.Do("Stop, and keep it off", "o", stop, true))
	} else {
		commands = append(commands, ui.Do("Start, and keep it on", "o", start, launch{trigger.Get(), true}))
	}
	ui.UseCommands(c, commands...)

	status := ui.Fact{Label: "Now", Value: "Off", State: ui.Off}
	switch {
	case now.GetRunning():
		status = ui.Fact{Label: "Now", Value: staged(now.GetStage(), now.GetPhrase()), State: ui.Attention}
		if now.GetSilent() {
			status.Notes = []string{"The microphone delivers only silence. " + sentence(now.GetHint())}
		}
	case !now.GetAvailable():
		status = ui.Fact{Label: "Now", Value: "It cannot run", State: ui.Failed, Notes: []string{now.GetHint()}}
	}
	all := []ui.Fact{status, {Label: "With the server", Value: map[bool]string{true: "Starts by itself", false: "Starts only when you say so"}[now.GetEnabled()]},
		fitted("Microphone", now.GetInput()), fitted("Speaker", now.GetOutput())}
	for _, problem := range now.GetProblems() {
		all = append(all, ui.Fact{Label: "Problem", Value: sentence(problem.GetCause()), State: ui.Attention, Notes: append(lines(problem.GetFix()), lines(problem.GetDetail())...)})
	}
	for _, words := range now.GetNotices() {
		all = append(all, ui.Fact{Label: "Worth knowing", Value: sentence(words)})
	}
	var live, ask element.Node
	if id := now.GetConversation(); id != "" {
		live = watched(watch{id: id, here: true, trigger: now.GetTrigger(), moved: p.reload})
	} else {
		options := []component.Choice[speechv1.Trigger]{{Item: component.Item{Label: "As set (" + strings.ToLower(triggers[now.GetTrigger()]) + ")"}}}
		for _, one := range []speechv1.Trigger{speechv1.Trigger_TRIGGER_WAKE_SERVER, speechv1.Trigger_TRIGGER_OPEN, speechv1.Trigger_TRIGGER_PUSH} {
			options = append(options, component.Choice[speechv1.Trigger]{Item: component.Item{Label: triggers[one]}, Value: one})
		}
		props := component.SelectProps[speechv1.Trigger]{Choices: component.Choices[speechv1.Trigger]{Options: options}}
		props.Label, props.Value = "How it listens", trigger
		ask = ui.Select(props)
	}
	return component.ScrollView(component.ScrollViewProps{Label: "Voice on the server's computer", Style: style.Merge(ui.Fill, style.Style{Gap: 1})},
		ui.Quiet("The computer that runs icebath listens and answers by itself, with its own microphone and speaker.", ui.Prose),
		component.Col(component.Props{FlexShrink: style.Off}, ask, steady(commands...), ui.Outcome(start), ui.Outcome(stop)), ui.Sheet(all...), live)
})

// triggers say in words what starts listening.
var triggers = map[speechv1.Trigger]string{speechv1.Trigger_TRIGGER_UNSPECIFIED: "When you press", speechv1.Trigger_TRIGGER_PUSH: "When you press", speechv1.Trigger_TRIGGER_OPEN: "All the time",
	speechv1.Trigger_TRIGGER_WAKE_SERVER: "After the wake phrase", speechv1.Trigger_TRIGGER_WAKE_CLIENT: "After the wake phrase"}

// staged says in words what a conversation does.
func staged(stage speechv1.VoiceStage, phrase string) string {
	switch stage {
	case speechv1.VoiceStage_VOICE_STAGE_IDLE:
		return "Ready"
	case speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
		if phrase != "" {
			return "Waiting for \"" + phrase + "\""
		}
		return "Waiting for the phrase"
	case speechv1.VoiceStage_VOICE_STAGE_LISTENING:
		return "Listening"
	case speechv1.VoiceStage_VOICE_STAGE_HEARING:
		return "Hearing someone"
	case speechv1.VoiceStage_VOICE_STAGE_TRANSCRIBING:
		return "Writing it down"
	case speechv1.VoiceStage_VOICE_STAGE_THINKING:
		return "Thinking"
	case speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
		return "Speaking"
	case speechv1.VoiceStage_VOICE_STAGE_PAUSED:
		return "Paused"
	}
	return "Starting"
}

func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// equipped is what the server says about a microphone and about a speaker of its computer.
type equipped interface {
	GetName() string
	GetHost() string
	GetError() string
}

func fitted(label string, one equipped) ui.Fact {
	f := ui.Fact{Label: label, Value: cmp.Or(one.GetName(), "None"), State: ui.Good}
	if one.GetHost() != "" {
		f.Value += " (" + one.GetHost() + ")"
	}
	if one.GetError() != "" {
		f.State, f.Notes = ui.Failed, []string{sentence(one.GetError())}
	}
	return f
}

// openPart lists the open voice conversations of the profile and watches one of them.
var openPart = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (*speechv1.ConversationsReply, error) {
		return speechv1connect.NewVoiceServiceClient(conn).Conversations(ctx, &speechv1.ConversationsRequest{Profile: chat.Profile})
	}, chat.Profile)
	state.UseInterval(c, readEvery, read.Reload)
	return ui.Show(read, func(all *speechv1.ConversationsReply) element.Node { return openView(opened{all, read.Reload}) })
})

type opened struct {
	all    *speechv1.ConversationsReply
	reload func()
}

var openView = component.New(func(c *state.Ctx, p opened) element.Node {
	l, chat, d := state.Use(c, link.Current), state.Use(c, thread.Current), state.Use(c, at)
	words := link.Words(c)
	mine := ""
	if talks := l.Conversation(); talks != nil && d.voice.On {
		mine = talks.ID()
	}
	return ui.Browse(ui.Browser[*speechv1.Conversation]{Label: "Open conversations", Items: p.all.GetConversations(), Key: (*speechv1.Conversation).GetId,
		Row: func(one *speechv1.Conversation) ui.Row {
			r := ui.Row{State: ui.Plain, Name: place(one, mine), About: "since " + words.Clock(time.UnixMilli(one.GetStartedMs())), Status: staged(one.GetStage(), "")}
			if one.GetParked() {
				r.State, r.Status = ui.Attention, "Lost its client"
			}
			return r
		},
		Detail: func(one *speechv1.Conversation) element.Node {
			return watched(watch{id: one.GetId(), here: one.GetHere(), trigger: one.GetTrigger(), moved: p.reload})
		},
		Commands: func(one *speechv1.Conversation) []ui.Command {
			show := ui.Can("Show the chat", "o", func() { chat.Open(one.GetProfile(), one.GetSessionId()) })
			show.Disabled = one.GetSessionId() == ""
			return []ui.Command{show}
		},
		Empty: ui.Empty("No open voice conversation", "Conversations of this profile show here while they run, in any window and on the server's computer.",
			ui.Can("Start voice", "v", func() { d.begin(asSet) }))})
})

// place says where a conversation is held.
func place(one *speechv1.Conversation, mine string) string {
	switch {
	case one.GetId() == mine:
		return "This window"
	case one.GetHere():
		return "The server's computer"
	}
	return sentenceCase(cmp.Or(strings.ReplaceAll(one.GetSurface(), "-", " "), "Another window"))
}

func sentenceCase(words string) string { return strings.TrimSuffix(sentence(words), ".") }

// watch names a conversation this window follows without holding it.
type watch struct {
	id      string
	here    bool
	trigger speechv1.Trigger
	moved   func() // Has what stands beside it read again, once the conversation came to another stage.
}

// seen is what was seen of a followed conversation.
type seen struct {
	told
	stage    speechv1.VoiceStage
	sentence string
	notice   string
}

// watched follows a conversation live. The one on the server's computer also takes controls, since no window holds it.
var watched = component.New(func(c *state.Ctx, p watch) element.Node {
	live := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(seen), opts icebath.FollowOptions) error {
		var now seen
		return w.FollowConversation(ctx, p.id, func(e *speechv1.DuplexEvent) {
			switch part := e.GetEvent().(type) {
			case *speechv1.DuplexEvent_Audio, *speechv1.DuplexEvent_Reply:
				return
			case *speechv1.DuplexEvent_State:
				if now.stage = part.State.GetStage(); now.stage != speechv1.VoiceStage_VOICE_STAGE_SPEAKING {
					now.sentence = ""
				}
			case *speechv1.DuplexEvent_Sentence:
				now.sentence = part.Sentence.GetText()
			case *speechv1.DuplexEvent_Notice:
				now.notice = part.Notice
			}
			now.told = now.take(e)
			emit(now)
		}, opts).Wait()
	}, p.id)
	push := link.Do(c, link.Act[speechv1.ControlKind]{Name: "Voice on the server", Call: func(ctx context.Context, conn link.Conn, kind speechv1.ControlKind) (link.Outcome, error) {
		done, err := speechv1connect.NewVoiceServiceClient(conn).Push(ctx, &speechv1.PushRequest{Conversation: p.id,
			Request: &speechv1.DuplexRequest{Part: &speechv1.DuplexRequest_Control{Control: &speechv1.Control{Kind: kind}}}})
		if err != nil {
			return link.Outcome{}, err
		}
		return link.Judge(done.GetOk(), "", "It may have ended just now."), nil
	}})
	now, _ := live.Value()
	at := state.UseRef(c, now.stage)
	moved := state.UseEffectEvent(c, func() {
		if at.Current != now.stage || now.ended != nil {
			at.Current = now.stage
			p.moved()
		}
	})
	state.UseEffect(c, func() state.Cleanup { moved(); return nil }, state.On(now.stage, now.ended != nil))
	var commands []ui.Command
	if p.here && now.ended == nil {
		commands = []ui.Command{ui.Do("Pause", "u", push, speechv1.ControlKind_CONTROL_KIND_PAUSE)}
		switch now.stage {
		case speechv1.VoiceStage_VOICE_STAGE_PAUSED:
			commands = []ui.Command{ui.Do("Resume", "u", push, speechv1.ControlKind_CONTROL_KIND_RESUME)}
		case speechv1.VoiceStage_VOICE_STAGE_LISTENING, speechv1.VoiceStage_VOICE_STAGE_HEARING:
			commands = append(commands, ui.Do("Send", "t", push, speechv1.ControlKind_CONTROL_KIND_END), ui.Do("Drop it", "d", push, speechv1.ControlKind_CONTROL_KIND_CANCEL))
		case speechv1.VoiceStage_VOICE_STAGE_SPEAKING:
			commands = append(commands, ui.Do("Stop talking", "s", push, speechv1.ControlKind_CONTROL_KIND_HUSH))
		case speechv1.VoiceStage_VOICE_STAGE_IDLE, speechv1.VoiceStage_VOICE_STAGE_WAITING_WAKE:
			commands = append(commands, ui.Do("Listen now", "t", push, speechv1.ControlKind_CONTROL_KIND_BEGIN))
		}
	}
	ui.UseCommands(c, commands...)
	return ui.Show(live, func(now seen) element.Node {
		all := []ui.Fact{{Label: "Now", Value: staged(now.stage, now.ready.GetPhrase())}}
		if now.ended != nil {
			text, _ := now.ending(link.Voice{})
			all[0] = ui.Fact{Label: "Now", Value: "Ended", State: ui.Off, Notes: []string{sentence(text)}}
		}
		if heard := cmp.Or(now.words.GetText(), now.part); heard != "" {
			all = append(all, ui.Fact{Label: "Heard", Value: heard})
		} else if why := dropped(now.words); why != "" {
			all = append(all, ui.Fact{Label: "Heard", Value: why})
		}
		if now.sentence != "" {
			all = append(all, ui.Fact{Label: "Says", Value: now.sentence})
		}
		if now.notice != "" {
			all = append(all, ui.Fact{Label: "Worth knowing", Value: now.notice})
		}
		all = append(all, ui.Fact{Label: "Listens", Value: triggers[p.trigger]}, ui.Fact{Label: "Hears with", Value: cmp.Or(now.ready.GetRecognizer(), "Nothing")},
			ui.Fact{Label: "Reads with", Value: map[bool]string{true: now.ready.GetVoice(), false: "Nothing, it only writes"}[now.ready.GetSpeak()]})
		return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Sheet(all...), steady(commands...))
	})
})
