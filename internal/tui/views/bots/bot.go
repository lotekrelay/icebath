package bots

import (
	"slices"
	"strings"

	"github.com/google/uuid"

	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// A page starts with the newest pageStep messages and loads another step each time the user asks for earlier messages. The server
// returns at most pageMost.
const (
	pageStep = 50
	pageMost = 500
)

// pageProps are the props for a bot's page.
type pageProps struct {
	ref   string // The bot's handle, title or profile
	write bool   // Focuses the message field so that the user can type right away
	first bool   // The page was opened directly, without the bot list behind it
}

// renderPage shows a live conversation with a bot, a field for writing to it, and the actions for managing it.
func renderPage(c *state.Ctx, props pageProps) element.Node {
	env := kit.Use(c)
	most, setMost := state.UseState(c, int32(pageStep))
	live := useBots(c, props.ref, most)
	field := state.UseRef(c, component.TextHandle{})
	log := state.UseRef(c, component.ListHandle{})
	b := live.Value.bot.GetBot()
	ref := kit.Or(b.GetHandle(), props.ref)

	leave := func() {
		if props.first {
			env.Open("bots", "")
			return
		}
		env.Back()
	}
	actions := []kit.Action{
		{Label: kit.T("Write"), Key: "s", Primary: true, Disabled: b == nil, Do: func() { field.Current.Focus() }},
	}
	if b != nil {
		actions = append(actions, manage(env, b, leave)...)
		actions = append(actions,
			kit.Action{Label: kit.T("Teammate deliveries"), Key: "w", Hidden: remote(b), Do: func() {
				env.Push(kit.T("Deliveries"), deliveriesPage(ref))
			}},
			kit.Action{Label: kit.T("All messages"), Key: "m", Do: func() { env.Push(kit.T("Messages"), messagesPage(ref)) }},
			kit.Action{Label: kit.T("About"), Key: "i", Do: func() { env.Show(b.GetName(), about(b)) }},
		)
	}
	actions = append(actions, kit.Action{Label: kit.T("All bots"), Key: "b", Hidden: !props.first, Do: func() { env.Open("bots", "") }})

	return kit.Body(kit.BodyProps{Actions: actions, Group: kit.T("Bot")}, kit.Load(live, func(now held) element.Node {
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			standing(now.bot.GetBot()),
			conversation(conversationProps{
				bot: now.bot.GetBot(), newest: now.bot.GetMessages(),
				earlier: func() { setMost(min(most+pageStep, pageMost)) },
				log:     log, focus: !props.write,
				more: len(now.bot.GetMessages()) >= int(most) && most < pageMost,
			}),
			composer(composerProps{ref: ref, field: field, focus: props.write, leave: func() {
				field.Current.Blur()
				log.Current.Focus()
			}}),
		)
	}))
}

// standing shows the bot's name, role and current state, and a banner while the loop guard pauses it.
func standing(b *botsv1.Bot) element.Node {
	said, tone := stateOf(b)
	where := ""
	if remote(b) {
		where = placeOf(b)
	}
	var paused element.Node
	if until := b.GetStanding().GetPaused(); until != nil {
		paused = kit.Banner(style.Warning, kit.T("The loop guard is holding messages from other bots until %s. Your messages still get through.",
			kit.Short(at(until))))
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		component.Row(component.Props{Gap: 2, FlexWrap: style.On},
			kit.Strong(b.GetName()), kit.Quiet(sum(handle(b.GetHandle()), where)), kit.Toned(said, tone),
			kit.Quiet(kit.Or(b.GetRole(), line(b.GetDescription())))),
		paused)
}

// about shows everything the server knows about a bot.
func about(b *botsv1.Bot) element.Node {
	var description element.Node
	if said := strings.TrimSpace(b.GetDescription()); said != "" {
		description = component.Markdown(component.MarkdownProps{Content: said})
	}
	return component.Col(component.Props{Gap: 1}, description, facts(b),
		kit.Section(kit.T("Everything the server knows"), kit.Detail(kit.DetailProps{
			Message: b, Skip: []string{"description", "standing.last"},
		})))
}

// conversationProps are the props for conversation.
type conversationProps struct {
	bot     *botsv1.Bot
	newest  []*botsv1.Message                      // The bot's messages in the server's order, newest first
	earlier func()                                 // Loads earlier messages
	more    bool                                   // There may be earlier messages
	log     *state.RefObject[component.ListHandle] // Handle for focusing the list
	focus   bool                                   // Focuses the list if it has messages when it first appears
}

// conversation shows the messages to and from a bot with their replies. The newest message is at the end, and the list follows it.
var conversation = component.New(func(c *state.Ctx, props conversationProps) element.Node {
	env := kit.Use(c)
	selected, setSelected := state.UseState(c, "")
	// When the first message makes the list appear, the focus must stay in the message field.
	begun := state.UseMemo(c, func() bool { return len(props.newest) > 0 }, state.OnMount)
	all := slices.Clone(props.newest)
	slices.Reverse(all)
	var current *botsv1.Message
	for _, m := range all {
		if m.GetId() == selected {
			current = m
		}
	}
	if current == nil && len(all) > 0 {
		current = all[len(all)-1]
	}
	actions := []kit.Action{{Label: kit.T("Earlier messages"), Key: "e", Hidden: !props.more, Do: props.earlier}}
	if current != nil {
		actions = append(act(env, current, nil), actions...)
	}
	kit.UseActions(c, kit.T("Message"), actions...)
	if len(all) == 0 {
		return component.Col(component.Props{Style: kit.Fill},
			kit.Empty(kit.T("There are no messages with %s yet. Write the first message below.", handle(props.bot.GetHandle()))))
	}
	return component.Col(component.Props{Style: kit.Fill},
		component.List(component.ListProps[*botsv1.Message]{
			Collection: component.Collection[*botsv1.Message]{
				Props: component.Props{Label: kit.T("Conversation"), AutoFocus: begun && props.focus, Style: kit.Fill}, Ref: props.log,
				Items: all, ItemKey: (*botsv1.Message).GetId, FollowEnd: true,
				ItemText:   func(m *botsv1.Message) string { return m.GetText() + " " + m.GetReply() },
				Selected:   state.Bind(selected, setSelected),
				OnActivate: func(e component.Entry[*botsv1.Message]) { openMessage(env, e.Item.GetId()) },
			},
			Render: func(e component.Entry[*botsv1.Message]) element.Node { return exchange(e.Item, props.bot) },
			RowHeight: func(m *botsv1.Message, width int) int {
				return 4 + (len(m.GetText())+len(m.GetReply()))/max(width, 1)
			},
		}),
		kit.Buttons(actions...),
	)
})

// exchange draws a message with its outcome below it: the reply, a spinner while the bot is answering, or the reason why there is no
// reply.
func exchange(m *botsv1.Message, b *botsv1.Bot) element.Node {
	said, tone := statusOf(m)
	from := style.Primary
	if m.GetFromKind() != "person" {
		from = style.Secondary
	}
	to := ""
	if m.GetTo() != b.GetHandle() && m.GetTo() != b.GetHandle()+"@"+b.GetLink() {
		to = kit.T("to %s", handle(m.GetTo()))
	}
	var outcome element.Node
	switch why := whyOf(m.GetReason(), m.GetReasonWords(), m.GetError()); {
	case !ended(m) && m.GetStatus() == statusRunning:
		outcome = component.Spinner(component.SpinnerProps{Props: component.Props{Label: said}})
	case m.GetReply() != "":
		outcome = component.Col(component.Props{},
			component.Row(component.Props{Gap: 1}, kit.Badge(handle(m.GetTo()), style.Success), kit.Quiet(kit.Short(at(m.GetEnded())))),
			component.Markdown(component.MarkdownProps{Content: m.GetReply()}))
	case why != "":
		outcome = component.Row(component.Props{Gap: 1},
			component.Box(component.Props{FlexShrink: style.Off}, kit.Toned(said+".", tone)),
			component.Text(why, style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}))
	default:
		outcome = kit.Toned(said, tone)
	}
	return component.Col(component.Props{Padding: style.Edges{Left: 1, Right: 1, Bottom: 1}},
		component.Row(component.Props{Gap: 1},
			kit.Badge(senderOf(m), from), kit.Badge(kindOf(m), style.Neutral), kit.Quiet(sum(to, kit.Short(at(m.GetCreated()))))),
		component.Text(m.GetText()), outcome)
}

// composerProps are the props for the message field.
type composerProps struct {
	ref   string                                 // The bot's handle, title or profile
	field *state.RefObject[component.TextHandle] // Handle for focusing the field
	focus bool                                   // Focuses the field when it first appears
	leave func()                                 // Moves the focus out of the field
}

// newID returns a new message ID. The server accepts each ID only once, so sending a message again with the same ID is safe.
func newID() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")
}

// composer sends a message to a bot. If sending fails, the text stays in the field and keeps its ID for the next attempt, so the bot
// never gets the message twice.
var composer = component.New(func(c *state.Ctx, props composerProps) element.Node {
	env := kit.Use(c)
	draft, setDraft := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	id, setID := state.UseState(c, "")
	send := func(text string) {
		if busy || strings.TrimSpace(text) == "" {
			return
		}
		as := kit.Or(id, newID())
		setID(as)
		setBusy(true)
		setFailed("")
		go func() {
			_, err := service(env).Send(env.Life(), &botsv1.SendRequest{Bot: props.ref, Text: text, Id: as})
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			setID("")
			setDraft("")
		}()
	}
	var note element.Node
	if failed != "" {
		note = kit.Banner(style.Danger, failed)
	}
	keys := func(ev *event.KeyEvent) {
		if ev.Matches("escape") {
			props.leave()
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}
	return component.Col(component.Props{
		FlexShrink: style.Off, Listeners: event.Listeners{Capture: event.Handlers{OnKeyDown: keys}},
	}, note,
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Message to %s", handle(props.ref)), AutoFocus: props.focus},
					Value: state.Bind(draft, func(next string) {
						setDraft(next)
						setID("") // Changed text is a new message.
					}),
					ReadOnly: busy,
				},
				Ref: props.field, Placeholder: kit.T("Enter to send, Shift+Enter for a new line, Esc for the conversation"), OnSubmit: send,
			},
			Rows: 1, MaxRows: 6, SubmitOnEnter: true,
		}))
})
