package voice

import (
	"context"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// openTab lists the open voice conversations in this window and in others. The server does not stream this list, so the tab reloads it
// every few seconds.
var openTab = component.New(func(c *state.Ctx, d desk) element.Node {
	env := d.env
	listed := kit.UseQuery(c, func(ctx context.Context) (*speechv1.ConversationsReply, error) {
		return d.voices().Conversations(ctx, &speechv1.ConversationsRequest{Profile: d.profile})
	}, d.profile)
	state.UseInterval(c, 3*time.Second, listed.Reload)
	follow := func(v *speechv1.Conversation) {
		env.Push(kit.T("Voice conversation"), watchPage(watchProps{desk: d, id: v.GetId()}))
	}
	actions := []kit.Action{
		{Label: kit.T("Check a stop phrase"), Key: "y", Do: func() { d.stopPhrase("") }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}
	return stack(toolbar(actions), kit.Load(listed, func(r *speechv1.ConversationsReply) element.Node {
		return kit.Table(kit.TableProps[*speechv1.Conversation]{
			Label: kit.T("Open conversations"), Items: r.GetConversations(), Key: (*speechv1.Conversation).GetId,
			Empty:  kit.T("No voice conversation is open. Start one under \"Talk\"."),
			OnOpen: follow,
			Columns: []kit.Column[*speechv1.Conversation]{
				{Title: kit.T("Stage"), Width: 26, Text: func(v *speechv1.Conversation) string { return first(standingOf(v)) },
					Tone: func(v *speechv1.Conversation) style.Tone { return second(standingOf(v)) }},
				{Title: kit.T("Talk mode"), Width: 12, Text: func(v *speechv1.Conversation) string { return triggerWords(v.GetTrigger()) }},
				{Title: kit.T("Where"), Width: 14, Text: whereabouts},
				{Title: kit.T("Profile"), Width: 12, Text: (*speechv1.Conversation).GetProfile},
				{Title: kit.T("Since"), Width: style.Fr(1), Text: func(v *speechv1.Conversation) string {
					return kit.Ago(kit.Epoch(v.GetStartedMs()))
				}},
			},
			Actions: func(v *speechv1.Conversation) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Follow"), Key: "f", Primary: true, Do: func() { follow(v) }},
					d.pushed(v.GetId(), kit.T("End"), "e", speechv1.ControlKind_CONTROL_KIND_STOP, listed.Reload),
					{Label: kit.T("End with a stop phrase"), Key: "p", Do: func() { d.stopPhrase(v.GetId()) }},
					{Label: kit.T("Show the session"), Key: "o", Hidden: v.GetSessionId() == "",
						Do: func() { env.OpenSession(v.GetSessionId(), v.GetProfile()) }},
				}
			},
		})
	}))
})

// first returns the words from a pair of words and tone.
func first(words string, _ style.Tone) string { return words }

// second returns the tone from a pair of words and tone.
func second(_ string, tone style.Tone) style.Tone { return tone }

// standingOf returns an open conversation's stage in words, and its tone. A parked conversation is waiting for its window.
func standingOf(v *speechv1.Conversation) (string, style.Tone) {
	if v.GetParked() {
		return kit.T("Waiting for its window"), style.Warning
	}
	return stageWords(v.GetStage())
}

// whereabouts returns the program that runs an open conversation.
func whereabouts(v *speechv1.Conversation) string {
	if v.GetHere() {
		return kit.T("The server")
	}
	return v.GetSurface()
}

// pushed is an action that sends a control to an open conversation.
func (d desk) pushed(conversation, label, key string, kind speechv1.ControlKind, done func()) kit.Action {
	tone, confirm := style.ToneAuto, ""
	if kind == speechv1.ControlKind_CONTROL_KIND_STOP {
		tone, confirm = style.Danger, kit.T("End this voice conversation? Its session is kept.")
	}
	return kit.Action{Label: label, Key: key, Tone: tone, Confirm: confirm, Run: func(ctx context.Context) error {
		answer, err := d.voices().Push(ctx, &speechv1.PushRequest{
			Conversation: conversation,
			Request:      &speechv1.DuplexRequest{Part: &speechv1.DuplexRequest_Control{Control: &speechv1.Control{Kind: kind}}},
		})
		if err != nil {
			return err
		}
		if !answer.GetOk() {
			d.env.Notify(style.Warning, label, refusalWords(answer.GetRefusal()))
		}
		if done != nil {
			done()
		}
		return nil
	}}
}

// refusalWords explains why a conversation refused a control.
func refusalWords(why speechv1.PushRefusal) string {
	switch why {
	case speechv1.PushRefusal_PUSH_REFUSAL_UNKNOWN:
		return kit.T("The conversation is no longer open.")
	case speechv1.PushRefusal_PUSH_REFUSAL_ENDED:
		return kit.T("The conversation has ended.")
	case speechv1.PushRefusal_PUSH_REFUSAL_NOT_ALLOWED:
		return kit.T("This conversation does not allow that.")
	}
	return kit.T("The conversation did not accept that. Try again.")
}

// stopPhrase asks for a text and checks whether it is one of the profile's stop phrases. If a conversation is given, a stop phrase also
// ends it.
func (d desk) stopPhrase(conversation string) {
	title, hint := kit.T("Check a stop phrase"), kit.T("Checks whether saying only this text ends a voice conversation.")
	if conversation != "" {
		title, hint = kit.T("End with a stop phrase"), kit.T("Ends the conversation if this text is one of its stop phrases.")
	}
	d.env.Prompt(kit.Prompt{
		Title: title, Label: kit.T("Phrase"), Hint: hint, Submit: func(ctx context.Context, text string) error {
			answer, err := d.voices().StopPhrase(ctx, &speechv1.StopPhraseRequest{
				Profile: d.profile, Text: text, Conversation: conversation, RequestId: uuid.NewString(),
			})
			if err == nil {
				phraseTold(d.env, text, answer.GetStop(), answer.GetStopped())
			}
			return err
		},
	})
}

// watchProps are the props of watched and of watchPage.
type watchProps struct {
	desk desk
	id   string // Conversation to follow
}

// watchPage follows a conversation that runs in another window or on the server's computer.
var watchPage = component.New(func(c *state.Ctx, props watchProps) element.Node {
	return kit.Body(kit.BodyProps{About: kit.T("You are following this conversation. It keeps listening and speaking where it was started.")}, watched(props))
})

// watched shows a conversation that runs outside this program, with the controls this program can send.
var watched = component.New(func(c *state.Ctx, props watchProps) element.Node {
	d := props.desk
	told := kit.UseStream(c, func(ctx context.Context, emit func(*tale)) error {
		now := tale{}
		return d.env.Client.FollowConversation(ctx, props.id, func(e *speechv1.DuplexEvent) {
			if e.GetAudio() != nil {
				return
			}
			now = now.tell(e)
			next := now
			emit(&next)
		}, icebath.FollowOptions{}).Wait()
	}, props.id)
	return kit.Load(told, func(t *tale) element.Node {
		if t == nil {
			return kit.Loading("")
		}
		words, tone := stageWords(t.stage)
		over := t.ended != nil
		if over {
			words = kit.T("Ended")
			tone = style.Neutral
		}
		pause := d.pushed(props.id, kit.T("Pause"), "p", speechv1.ControlKind_CONTROL_KIND_PAUSE, nil)
		if t.stage == speechv1.VoiceStage_VOICE_STAGE_PAUSED {
			pause = d.pushed(props.id, kit.T("Resume"), "p", speechv1.ControlKind_CONTROL_KIND_RESUME, nil)
		}
		talk := d.pushed(props.id, kit.T("Listen"), "t", speechv1.ControlKind_CONTROL_KIND_BEGIN, nil)
		if hears(t.stage) {
			talk = d.pushed(props.id, kit.T("Done talking"), "t", speechv1.ControlKind_CONTROL_KIND_END, nil)
		}
		drop := d.pushed(props.id, kit.T("Discard"), "x", speechv1.ControlKind_CONTROL_KIND_CANCEL, nil)
		drop.Disabled = !hears(t.stage)
		actions := []kit.Action{
			talk, drop, d.pushed(props.id, kit.T("Hush"), "h", speechv1.ControlKind_CONTROL_KIND_HUSH, nil), pause,
			d.pushed(props.id, kit.T("End"), "e", speechv1.ControlKind_CONTROL_KIND_STOP, nil),
			{Label: kit.T("End with a stop phrase"), Key: "y", Do: func() { d.stopPhrase(props.id) }},
			{Label: kit.T("Show the session"), Key: "o", Do: func() { d.env.OpenSession(t.session, t.ready.GetProfile()) }},
			{Label: kit.T("Details"), Key: "i", Do: func() { d.env.Show(kit.T("Conversation"), terms(*t)) }},
		}
		for i := range actions {
			actions[i].Disabled = actions[i].Disabled || over && i < 6
		}
		actions[6].Hidden = t.session == ""
		return stack(toolbar(actions), kit.Banner(tone, words), taleView(*t))
	})
})
