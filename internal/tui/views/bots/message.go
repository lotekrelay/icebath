package bots

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// messageWait is the number of seconds the server waits for an unfinished message to end before it returns the current status.
const messageWait = 5

// listLimit is the number of messages on each page in the message list.
const listLimit = 100

// openMessage opens a message's page.
func openMessage(env *kit.Env, id string) {
	env.Push(kit.T("Message"), message(messageProps{id: id}))
}

// act returns the available actions for a message. After the message is sent again, act calls sent with the new message. The sent
// function is optional.
func act(env *kit.Env, m *botsv1.Message, sent func(*botsv1.Message)) []kit.Action {
	again := ""
	if m.GetStatus() == statusAmbiguous {
		again = kit.T("%s may have acted on this message already. Send it again anyway?", handle(m.GetTo()))
	}
	return []kit.Action{
		{
			Label: kit.T("Stop reply"), Key: "x", Tone: style.Danger, Hidden: ended(m), Disabled: m.GetStop() != "",
			Confirm: kit.T("Stop this message to %s? This ends any reply in progress. Work that is already done is not undone.", handle(m.GetTo())),
			Run:     func(ctx context.Context) error { return stop(ctx, env, m.GetId()) },
		},
		{
			Label: kit.T("Send again"), Key: "g", Hidden: !resendable(m), Confirm: again,
			Run: func(ctx context.Context) error { return resend(ctx, env, m.GetId(), sent) },
		},
		{Label: kit.T("Copy"), Key: "y", Do: func() { env.Copy(kit.Or(m.GetReply(), m.GetText())) }},
	}
}

// stop stops a message. A toast shows whether it has stopped or the bot still has to finish.
func stop(ctx context.Context, env *kit.Env, id string) error {
	answer, err := service(env).Stop(ctx, &botsv1.StopRequest{Id: id, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	if ended(answer.GetMessage()) {
		env.Done(kit.T("The message was stopped"))
	} else {
		env.Notify(style.Neutral, kit.T("The bot was asked to stop"), "")
	}
	return nil
}

// resend sends a message again as a new message.
func resend(ctx context.Context, env *kit.Env, id string, sent func(*botsv1.Message)) error {
	answer, err := service(env).Resend(ctx, &botsv1.ResendRequest{Id: id, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	env.Done(kit.T("Sent again as a new message"))
	if sent != nil {
		sent(answer.GetMessage())
	}
	return nil
}

// messageProps are the props for a message's page.
type messageProps struct {
	id    string
	first bool // The page was opened directly, without the bot list behind it
}

// renderMessage shows a message and its reply. It keeps asking the server for the current status until the message ends.
func renderMessage(c *state.Ctx, props messageProps) element.Node {
	env := kit.Use(c)
	read := kit.UseStream(c, func(ctx context.Context, emit func(*botsv1.Message)) error {
		for wait := int32(0); ; wait = messageWait {
			answer, err := service(env).Message(ctx, &botsv1.MessageRequest{Id: props.id, Wait: wait})
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				return err
			}
			emit(answer.GetMessage())
			if ended(answer.GetMessage()) {
				return nil
			}
		}
	}, props.id)
	m := read.Value
	var actions []kit.Action
	if m != nil {
		other := m.GetTo()
		if m.GetFromKind() == "bot" && m.GetCategory() == "answer" {
			other = m.GetFrom()
		}
		actions = append(act(env, m, func(sent *botsv1.Message) { openMessage(env, sent.GetId()) }),
			kit.Action{Label: kit.T("Open session"), Key: "c", Hidden: m.GetSession() == "" || m.GetTarget() == "", Do: func() {
				env.OpenSession(m.GetSession(), m.GetTarget())
			}},
			kit.Action{Label: kit.T("Open the answer"), Key: "a", Hidden: m.GetAnswered() == "", Do: func() { openMessage(env, m.GetAnswered()) }},
			kit.Action{Label: kit.T("Open conversation"), Key: "o", Do: func() { openBot(env, other, handle(other), false) }},
		)
	}
	actions = append(actions,
		kit.Action{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		kit.Action{Label: kit.T("All bots"), Key: "b", Hidden: !props.first, Do: func() { env.Open("bots", "") }},
	)
	return kit.Body(kit.BodyProps{Actions: actions, Group: kit.T("Message")}, kit.Load(read, func(m *botsv1.Message) element.Node {
		return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}}, contents(m))
	}))
}

// contents shows a message, its outcome, and everything else the server knows about it.
func contents(m *botsv1.Message) element.Node {
	said, tone := statusOf(m)
	took := ""
	if m.GetStarted() != nil && m.GetEnded() != nil {
		took = kit.Span(at(m.GetEnded()).Sub(at(m.GetStarted())).Round(time.Second))
	}
	until := ""
	if m.GetUntil() != nil && !ended(m) {
		until = kit.When(at(m.GetUntil()))
	}
	tries := ""
	if m.GetTries() > 1 {
		tries = kit.Number(m.GetTries())
	}
	var reply element.Node
	if m.GetReply() != "" {
		reply = kit.Section(kit.T("Reply"), component.Selectable(component.SelectableProps{},
			component.Markdown(component.MarkdownProps{Content: m.GetReply()})))
	}
	return component.Col(component.Props{Gap: 1},
		kit.Facts(
			kit.Fact{Label: kit.T("From"), Value: sum(senderOf(m), kindOf(m))},
			kit.Fact{Label: kit.T("To"), Value: handle(m.GetTo())},
			kit.Fact{Label: kit.T("Status"), Value: said, Tone: tone},
			kit.Fact{Label: kit.T("Why"), Value: whyOf(m.GetReason(), m.GetReasonWords(), m.GetError())},
			kit.Fact{Label: kit.T("Stop reason"), Value: m.GetStop()},
			kit.Fact{Label: kit.T("Sent"), Value: kit.When(at(m.GetCreated()))},
			kit.Fact{Label: kit.T("Answered in"), Value: took},
			kit.Fact{Label: kit.T("Attempts"), Value: tries},
			kit.Fact{Label: kit.T("Expires"), Value: until, Hint: kit.T("If the bot has not started on the message by then, it is not delivered.")},
		),
		kit.Section(kit.T("Message"), component.Selectable(component.SelectableProps{}, component.Text(m.GetText()))),
		reply,
		kit.Section(kit.T("Everything the server knows"), kit.Detail(kit.DetailProps{
			Message: m, Skip: []string{"text", "reply", "error", "reason_words"},
		})),
	)
}

// messagesPage shows a bot's messages as a separate page.
var messagesPage = component.New(func(c *state.Ctx, ref string) element.Node {
	live := useBots(c, "", 0)
	return kit.Body(kit.BodyProps{}, kit.Load(live, func(now held) element.Node {
		return messagesTab(messagesProps{ref: ref, roster: now.roster})
	}))
})

// messagesProps are the props for messagesTab.
type messagesProps struct {
	ref    string                 // Bot to start with. Empty means every bot here.
	roster *botsv1.RosterResponse // The roster. It changes with every message, which reloads the list.
}

// groupOf returns the message statuses that a status filter covers.
func groupOf(kind string) []string {
	switch kind {
	case "":
		return nil
	case "open":
		return []string{statusQueued, statusRunning}
	case "bad":
		return []string{statusFailed, statusRefused, statusAmbiguous}
	}
	return []string{kind}
}

// messagesTab lists the messages for one bot or for every bot here in pages, newest first.
var messagesTab = component.New(func(c *state.Ctx, props messagesProps) element.Node {
	env := kit.Use(c)
	ref, setRef := state.UseState(c, props.ref)
	kind, setKind := state.UseState(c, "")
	pages, setPages := state.UseState(c, []time.Time(nil)) // Start time for each page after the first
	before := time.Time{}
	if len(pages) > 0 {
		before = pages[len(pages)-1]
	}
	listed := kit.UseQuery(c, func(ctx context.Context) (*botsv1.MessagesResponse, error) {
		request := &botsv1.MessagesRequest{Bot: ref, Statuses: groupOf(kind), Limit: listLimit}
		if !before.IsZero() {
			request.Before = timestamppb.New(before)
		}
		answer, err := service(env).Messages(ctx, request)
		if err != nil {
			return nil, err
		}
		return answer, nil
	}, ref, kind, before, props.roster)
	all := listed.Value.GetMessages()

	bots := []component.Choice[string]{{Item: component.Item{ID: "all", Label: kit.T("Every bot here")}}}
	known := ref == ""
	for _, b := range props.roster.GetBots() {
		bots = append(bots, component.Choice[string]{
			Item: component.Item{ID: b.GetHandle(), Label: b.GetName(), Description: handle(b.GetHandle())}, Value: b.GetHandle(),
		})
		known = known || b.GetHandle() == ref
	}
	if !known {
		bots = append(bots, component.Choice[string]{Item: component.Item{ID: "asked", Label: ref}, Value: ref})
	}
	kinds := []component.Choice[string]{
		{Item: component.Item{ID: "all", Label: kit.T("Any status")}},
		{Item: component.Item{Label: kit.T("In progress")}, Value: "open"},
		{Item: component.Item{Label: kit.T("Waiting")}, Value: statusQueued},
		{Item: component.Item{Label: kit.T("Answering")}, Value: statusRunning},
		{Item: component.Item{Label: kit.T("Answered")}, Value: statusSettled},
		{Item: component.Item{Label: kit.T("Any problem")}, Value: "bad"},
		{Item: component.Item{Label: kit.T("Failed")}, Value: statusFailed},
		{Item: component.Item{Label: kit.T("Not delivered")}, Value: statusRefused},
		{Item: component.Item{Label: kit.T("Outcome unknown")}, Value: statusAmbiguous},
		{Item: component.Item{Label: kit.T("Stopped")}, Value: statusCancelled},
	}
	pick := func(set func(string)) func(string) {
		return func(next string) {
			set(next)
			setPages(nil)
		}
	}
	half := component.Props{Style: kit.Fill}
	half.Label = kit.T("Bot")
	other := component.Props{Style: kit.Fill}
	other.Label = kit.T("Status")
	return kit.Body(kit.BodyProps{
		Plain: true,
		Actions: []kit.Action{
			{Label: kit.T("Older"), Key: "o", Disabled: len(all) < listLimit, Do: func() {
				// Several messages can have the same time, so the next page repeats the last messages from this page.
				setPages(append(pages[:len(pages):len(pages)], at(all[len(all)-1].GetCreated()).Add(time.Millisecond)))
			}},
			{Label: kit.T("Newer"), Key: "n", Hidden: len(pages) == 0, Do: func() { setPages(pages[:len(pages)-1]) }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	},
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off},
			component.Select(component.SelectProps[string]{
				Field:   component.Field[string]{Props: half, Value: state.Bind(ref, pick(setRef))},
				Choices: component.Choices[string]{Options: bots},
			}),
			component.Select(component.SelectProps[string]{
				Field:   component.Field[string]{Props: other, Value: state.Bind(kind, pick(setKind))},
				Choices: component.Choices[string]{Options: kinds},
			}),
		),
		kit.Load(listed, func(r *botsv1.MessagesResponse) element.Node {
			return kit.Table(kit.TableProps[*botsv1.Message]{
				Label: kit.T("Messages"), Group: kit.T("Message"), Items: r.GetMessages(), Key: (*botsv1.Message).GetId, NoSort: true,
				Empty:  kit.T("No messages match."),
				OnOpen: func(m *botsv1.Message) { openMessage(env, m.GetId()) },
				Columns: []kit.Column[*botsv1.Message]{
					{Title: kit.T("Sent"), Width: 15, Quiet: true, Text: func(m *botsv1.Message) string { return kit.Short(at(m.GetCreated())) }},
					{Title: kit.T("From"), Width: 13, Text: senderOf},
					{Title: kit.T("To"), Width: 13, Text: func(m *botsv1.Message) string { return handle(m.GetTo()) }},
					{Title: kit.T("Status"), Width: 20,
						Text: func(m *botsv1.Message) string { said, _ := statusOf(m); return said },
						Tone: func(m *botsv1.Message) style.Tone { _, tone := statusOf(m); return tone }},
					{Title: kit.T("Message"), Width: style.Fr(1), Text: (*botsv1.Message).GetText},
				},
				Actions: func(m *botsv1.Message) []kit.Action { return act(env, m, nil) },
			})
		}),
	)
})
