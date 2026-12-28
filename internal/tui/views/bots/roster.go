package bots

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// asked is a roster from a manual refresh, and the followed roster it replaces. It is used until the follower sends a newer roster.
type asked struct {
	roster, over *botsv1.RosterResponse
}

// rosterTab lists the bots and shows details about the selected bot.
var rosterTab = component.New(func(c *state.Ctx, live *botsv1.RosterResponse) element.Node {
	env := kit.Use(c)
	selected, setSelected := state.UseState(c, "")
	fresh, setFresh := state.UseState(c, asked{})
	now := live
	if fresh.roster != nil && fresh.over == live {
		now = fresh.roster
	}
	var current *botsv1.Bot
	for _, b := range now.GetBots() {
		if b.GetHandle() == selected {
			current = b
		}
	}
	if current == nil && len(now.GetBots()) > 0 {
		current = now.GetBots()[0]
	}

	notes := make([]element.Node, 0, len(now.GetUnreached())+1)
	for _, u := range now.GetUnreached() {
		said := u.GetWhy()
		if u.GetPeer() != "" {
			said = kit.T("Peer %s did not answer.", u.GetPeer()) + " " + said
		}
		notes = append(notes, kit.Banner(style.Warning, said))
	}
	if n := len(now.GetOthers()); n > 0 && len(now.GetBots()) > 0 {
		notes = append(notes, kit.Quiet(kit.N(n, "%d profile here is not a bot.", "%d profiles here are not bots.", n)))
	}
	var look element.Node
	if current != nil {
		look = peek(peekProps{bot: current, now: now})
	}
	var above element.Node
	if len(notes) > 0 {
		above = component.Col(component.Props{FlexShrink: style.Off}, notes...)
	}
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("Bots are profiles that you and other profiles can message by handle."),
		Actions: []kit.Action{
			{Label: kit.T("Add a bot"), Key: "a", Primary: len(now.GetBots()) == 0, Run: func(ctx context.Context) error { return add(ctx, env) }},
			{Label: kit.T("Refresh"), Key: "r", Run: func(ctx context.Context) error {
				answer, err := service(env).Roster(ctx, &botsv1.RosterRequest{})
				if err == nil {
					setFresh(asked{roster: answer, over: live})
				}
				return err
			}},
		},
	},
		above,
		kit.Split("bots-roster", 0.6, kit.Table(kit.TableProps[*botsv1.Bot]{
			Label: kit.T("Bots"), Items: now.GetBots(), Key: (*botsv1.Bot).GetHandle, Group: kit.T("Bot"),
			Empty:    kit.T("There are no bots here yet. Add a bot so that you and your other profiles can message it."),
			Selected: state.Bind(selected, setSelected),
			OnOpen:   func(b *botsv1.Bot) { openBot(env, b.GetHandle(), b.GetName(), false) },
			Columns: []kit.Column[*botsv1.Bot]{
				{Title: kit.T("Bot"), Width: style.Fr(2), Text: (*botsv1.Bot).GetName},
				{Title: kit.T("Handle"), Width: style.Fr(2), Quiet: true, Text: func(b *botsv1.Bot) string { return handle(b.GetHandle()) }},
				{Title: kit.T("Where"), Width: style.Fr(2), Quiet: true, Text: placeOf},
				{Title: kit.T("State"), Width: style.Fr(2),
					Text: func(b *botsv1.Bot) string { said, _ := stateOf(b); return said },
					Tone: func(b *botsv1.Bot) style.Tone { _, tone := stateOf(b); return tone }},
				{Title: kit.T("Waiting"), Width: 11, Align: style.End, Text: func(b *botsv1.Bot) string { return count(int(b.GetStanding().GetQueued())) }},
			},
			Actions: func(b *botsv1.Bot) []kit.Action {
				return append([]kit.Action{{
					Label: kit.T("Send a message"), Key: "s", Primary: true,
					Do: func() { openBot(env, b.GetHandle(), b.GetName(), true) },
				}}, manage(env, b, nil)...)
			},
		}), look),
	)
})

// peekProps are the props for peek.
type peekProps struct {
	bot *botsv1.Bot            // The bot's roster entry
	now *botsv1.RosterResponse // The bot's roster. A change reloads the details.
}

// peek shows a bot's most important details and its latest message beside the roster.
var peek = component.New(func(c *state.Ctx, props peekProps) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*botsv1.BotResponse, error) {
		return service(env).Bot(ctx, &botsv1.BotRequest{Bot: props.bot.GetHandle(), Messages: 1})
	}, props.bot.GetHandle(), props.now)
	b := props.bot
	var last *botsv1.Message
	if got := read.Value.GetBot(); got.GetHandle() == b.GetHandle() {
		b = got
		if all := read.Value.GetMessages(); len(all) > 0 {
			last = all[0]
		}
	}
	var failed, latest element.Node
	if read.Err != nil {
		failed = kit.Banner(style.Warning, kit.Said(read.Err))
	}
	if last != nil {
		said, tone := statusOf(last)
		latest = component.Col(component.Props{},
			kit.Quiet(kit.T("Latest message, %s", kit.Short(at(last.GetCreated())))),
			component.Text(sum(senderOf(last), kit.T("to %s", handle(last.GetTo())))+": "+line(last.GetText()),
				style.Style{MaxHeight: 3}),
			kit.Toned(said, tone))
	}
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Label: kit.T("Selected bot")}},
		component.Col(component.Props{Style: style.Style{Gap: 1, Padding: style.XY(1, 0)}},
			failed, kit.Strong(b.GetName()+"  "+handle(b.GetHandle())), kit.Quiet(kit.Or(b.GetRole(), line(b.GetDescription()))),
			facts(b), latest))
})

// facts lists the main facts about a bot.
func facts(b *botsv1.Bot) element.Node {
	said, tone := stateOf(b)
	all := []kit.Fact{{Label: kit.T("State"), Value: said, Tone: tone}}
	if remote(b) {
		where := kit.Fact{Label: kit.T("Where"), Value: placeOf(b)}
		if b.GetOwn() {
			where.Value = kit.T("%s (you can also use the peer's name as its handle)", where.Value)
		}
		return kit.Facts(append(all, where)...)
	}
	standing := b.GetStanding()
	if n := standing.GetQueued(); n > 0 {
		all = append(all, kit.Fact{Label: kit.T("Waiting"), Value: kit.N(n, "%d message", "%d messages", n)})
	}
	if work := standing.GetWorking(); work != "" {
		all = append(all, kit.Fact{Label: kit.T("In the background"), Value: work})
	}
	teammate := kit.T("This bot knows the other bots and can message them.")
	if !b.GetTeammate() {
		teammate = kit.T("This bot answers messages but does not message other bots on its own.")
	}
	return kit.Facts(append(all,
		kit.Fact{Label: kit.T("Teammates"), Value: teammate},
		kit.Fact{Label: kit.T("Session"), Value: chatLine(b.GetChat(), kit.T("Starts with the first message."))},
		kit.Fact{Label: kit.T("Last message"), Value: b.GetChat().GetPreview()},
		kit.Fact{Label: kit.T("Newest session"), Value: chatLine(b.GetNewest(), "")},
	)...)
}

// chatLine returns a session's title, message count and last activity on one line. It returns none if chat is nil.
func chatLine(chat *botsv1.Chat, none string) string {
	if chat == nil {
		return none
	}
	n := chat.GetMessages()
	return sum(chat.GetTitle(), kit.N(n, "%d message", "%d messages", n), kit.Ago(at(chat.GetActive())))
}

// openBot opens a bot's page. If write is true, the message field has the focus.
func openBot(env *kit.Env, ref, name string, write bool) {
	env.Push(name, page(pageProps{ref: ref, write: write}))
}

// openChat opens a bot's session in the chat. The server creates the session if it does not exist yet.
func openChat(ctx context.Context, env *kit.Env, ref string) error {
	answer, err := service(env).Chat(ctx, &botsv1.ChatRequest{Bot: ref})
	if err != nil {
		return err
	}
	env.OpenSession(answer.GetSession(), answer.GetProfile())
	return nil
}

// manage returns the actions for managing a bot on this server. Bots elsewhere are managed there, so they do not get any actions. After
// removing the bot, manage calls gone, unless it is nil.
func manage(env *kit.Env, b *botsv1.Bot, gone func()) []kit.Action {
	if remote(b) {
		return nil
	}
	name := handle(b.GetHandle())
	return []kit.Action{
		{Label: kit.T("Open chat"), Key: "c", Run: func(ctx context.Context) error { return openChat(ctx, env, b.GetHandle()) }},
		{
			Label: kit.T("End pause"), Key: "u", Tone: style.Success, Hidden: b.GetStanding().GetPaused() == nil,
			Run: func(ctx context.Context) error {
				answer, err := service(env).Unpause(ctx, &botsv1.UnpauseRequest{Bot: b.GetHandle()})
				if err != nil {
					return err
				}
				if answer.GetPaused() {
					env.Done(kit.T("Other bots can reach %s again", name))
				} else {
					env.Notify(style.Neutral, kit.T("The pause for %s had already ended", name), "")
				}
				return nil
			},
		},
		{
			Label: kit.T("Start over"), Key: "f", Disabled: b.GetChat() == nil,
			Confirm: kit.T("Archive the session for %s? The next message starts a new session that does not remember this conversation.", name),
			Run: func(ctx context.Context) error {
				answer, err := service(env).Fresh(ctx, &botsv1.FreshRequest{Bot: b.GetHandle()})
				if err != nil {
					return err
				}
				if answer.GetExisted() {
					env.Done(kit.T("%s will start over", name))
				} else {
					env.Notify(style.Neutral, kit.T("%s has no session to archive", name), "")
				}
				return nil
			},
		},
		{Label: kit.T("Change title"), Key: "t", Do: func() { retitle(env, b) }},
		{
			Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove %s from the roster? Nobody will be able to message it. Its profile and session are kept.", name),
			Run: func(ctx context.Context) error {
				_, err := service(env).Remove(ctx, &botsv1.RemoveRequest{Bot: b.GetHandle(), RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				env.Done(kit.T("%s was removed", name))
				if gone != nil {
					gone()
				}
				return nil
			},
		},
	}
}

// add asks which profile to make a bot. It fetches the roster first, so that the list of available profiles is up to date.
func add(ctx context.Context, env *kit.Env) error {
	now, err := service(env).Roster(ctx, &botsv1.RosterRequest{})
	if err != nil {
		return err
	}
	if len(now.GetOthers()) == 0 {
		env.Notify(style.Neutral, kit.T("Every profile is already a bot"), kit.T("Create another profile with /profiles create, then add it here."))
		return nil
	}
	choices := make([]kit.Choice, len(now.GetOthers()))
	for i, name := range now.GetOthers() {
		choices[i] = kit.Choice{Value: name}
	}
	env.Ask(kit.T("Add a bot"), kit.FormProps{
		Message: &botsv1.AddRequest{Name: now.GetOthers()[0]}, Yes: kit.T("Add"),
		Choices: map[string][]kit.Choice{"name": choices},
		Labels:  map[string]string{"name": kit.T("Profile"), "title": kit.T("Title")},
		Hints: map[string]string{
			"name":  kit.T("The profile that answers messages. It keeps its own model, tools and memory."),
			"title": kit.T("A display name for the bot. If you leave it unset, the bot uses its previous title or its profile name."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := service(env).Add(ctx, m.(*botsv1.AddRequest))
			if err == nil {
				env.Done(kit.T("%s was added", handle(answer.GetBot().GetHandle())))
			}
			return err
		},
	})
	return nil
}

// retitle asks for a bot's new title. Adding a bot that is already on the roster only changes its title.
func retitle(env *kit.Env, b *botsv1.Bot) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Title for %s", handle(b.GetHandle())), Label: kit.T("Title"), Value: b.GetTitle(), Optional: true, Yes: kit.T("Save"),
		Hint: kit.T("People and bots can use the title instead of the handle. Leave it empty to remove the title."),
		Submit: func(ctx context.Context, title string) error {
			_, err := service(env).Add(ctx, &botsv1.AddRequest{Name: b.GetProfile(), Title: &title})
			return err
		},
	})
}
