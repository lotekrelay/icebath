package messaging

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1/botsv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// bots is the page of the bots: the profiles that people and other agents message by a handle, and the bots of this agent in chat apps.
var bots = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "agents")
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case v.Argument == "apps":
			show("apps")
		default:
			show("agents")
		}
	})
	return ui.Parts("Bots", state.Bind(at, show), ui.Part{ID: "agents", Label: "Agents", Content: botList(v)}, ui.Part{ID: "apps", Label: "In chat apps", Content: botsInApps()}, settingsform.Part("bots", v))
})

// botStates are the marks and the words for the states the server documents, of a bot, of a message and of what waits for a teammate.
var botStates = map[string]struct {
	mark ui.State
	word string
}{
	"idle": {ui.Good, "ready"}, "working": {ui.Working, "works"}, "waiting_approval": {ui.Attention, "waits for an approval"}, "waiting_clarify": {ui.Attention, "waits for an answer"}, "paused": {ui.Attention, "paused"},
	"queued": {ui.Plain, "waits its turn"}, "claimed": {ui.Plain, "was taken"}, "waiting_on_you": {ui.Attention, "waits for you"}, "running": {ui.Working, "works on it"}, "settled": {ui.Good, "answered"}, "failed": {ui.Failed, "failed"},
	"cancelled": {ui.Off, "stopped"}, "refused": {ui.Failed, "was refused"}, "ambiguous": {ui.Attention, "may have arrived"},
}

func stateOf(name string) (ui.State, string) {
	is, known := botStates[name]
	if !known {
		return ui.Plain, strings.ReplaceAll(name, "_", " ")
	}
	return is.mark, is.word
}

// local reports whether a bot is a profile of this icebath.
func local(b *botsv1.Bot) bool { return b.GetPeer() == "" && b.GetLink() == "" }

func botStanding(b *botsv1.Bot) (ui.State, string) {
	switch {
	case b.GetStanding().GetPaused() != nil:
		return ui.Attention, "paused"
	case b.Online != nil && !b.GetOnline():
		return ui.Off, "away"
	case !local(b):
		return ui.Plain, "elsewhere"
	case b.GetChat().GetState() != "":
		return stateOf(b.GetChat().GetState())
	}
	return ui.Good, "ready"
}

// useBots is a hook that follows the roster, and one bot with its newest messages when handle is set.
func useBots(c *state.Ctx, handle string) link.Data[watched] {
	return link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.BotsFollower {
		return w.FollowBots(ctx, &botsv1.WatchRequest{Bot: handle, Messages: 40}, func(*botsv1.WatchResponse) { changed() }, opts)
	}, func(f *icebath.BotsFollower) watched { return watched{f.Roster(), f.Bot()} }, handle)
}

type watched struct {
	roster *botsv1.RosterResponse
	bot    *botsv1.BotResponse
}

var botList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	nav, here, words := state.Use(c, shell.Current), state.Use(c, ui.Here), link.Words(c)
	list := useBots(c, "")
	now, has := list.Value()
	adding, add := state.UseState(c, false)
	titling, title := state.UseState[*botsv1.Bot](c, nil)
	useWanted(c, wanted{v, has, func(argument string) {
		if argument = strings.TrimPrefix(argument, "@"); !settingsform.Asked(v) && argument != "apps" {
			here.Open(argument, "@"+argument)
		}
	}})
	chat := link.Do(c, link.Act[string]{Name: "Open its conversation", Call: func(ctx context.Context, conn link.Conn, handle string) (link.Outcome, error) {
		done, err := botsv1connect.NewBotsServiceClient(conn).Chat(ctx, &botsv1.ChatRequest{Bot: handle})
		if err == nil && !nav.Chat(done.GetProfile(), done.GetSession()) {
			return link.Outcome{Tone: link.Note, Said: "This window has no page for conversations."}, nil
		}
		return link.Outcome{}, err
	}})
	fresh := link.Do(c, link.Act[string]{Name: "Start it afresh", Ask: func(handle string) *link.Question {
		return &link.Question{Title: "Start @" + flat(handle) + " afresh?", Text: "Its conversation goes to the archive, and it remembers nothing of it in the next one.", Yes: "Start afresh", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, handle string) (link.Outcome, error) {
		done, err := botsv1connect.NewBotsServiceClient(conn).Fresh(ctx, &botsv1.FreshRequest{Bot: handle})
		if !done.GetExisted() {
			return link.Outcome{Tone: link.Note, Said: "It has no conversation yet."}, err
		}
		return link.Did("Its next message begins a new conversation."), err
	}})
	unpause := link.Do(c, link.Act[string]{Name: "Let messages in", Call: func(ctx context.Context, conn link.Conn, handle string) (link.Outcome, error) {
		_, err := botsv1connect.NewBotsServiceClient(conn).Unpause(ctx, &botsv1.UnpauseRequest{Bot: handle})
		return link.Did("Messages of other bots reach @" + flat(handle) + " again."), err
	}})
	remove := link.Do(c, link.Act[string]{Name: "Remove the bot", Ask: func(handle string) *link.Question {
		return &link.Question{Title: "Remove @" + flat(handle) + "?", Text: "Nobody can message it by its handle then. Its profile and its conversation stay, and it can be added again.", Yes: "Remove", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, handle string) (link.Outcome, error) {
		_, err := botsv1connect.NewBotsServiceClient(conn).Remove(ctx, &botsv1.RemoveRequest{Bot: handle})
		return link.Did("@" + flat(handle) + " is no bot any more."), err
	}})
	more := ui.Can("Add a bot", "n", func() { add(true) })
	more.Disabled = !has
	body := component.Col(ui.Filling(component.Props{Gap: 1}), ui.Buttons(false, more), ui.Show(list, func(now watched) element.Node {
		var away []element.Node
		for _, u := range now.roster.GetUnreached() {
			away = append(away, ui.Status(ui.Attention, u.GetPeer()+" did not give its bots. "+clean(u.GetWhy())))
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), element.Fragment(away...), ui.Browse(ui.Browser[*botsv1.Bot]{Label: "Bots", Items: now.roster.GetBots(), Key: (*botsv1.Bot).GetHandle, Page: []ui.Command{more},
			Group: func(b *botsv1.Bot) string {
				switch {
				case b.GetPeer() != "":
					return "On " + b.GetPeer()
				case b.GetLink() != "":
					return "Through " + clean(cmp.Or(b.GetLinkLabel(), b.GetLink()))
				}
				return "Here"
			},
			Row: func(b *botsv1.Bot) ui.Row {
				mark, word := botStanding(b)
				if n := b.GetStanding().GetQueued() + b.GetStanding().GetRunning(); n > 0 {
					word += ", " + words.Number(int(n)) + " open"
				}
				return ui.Row{State: mark, Name: "@" + flat(b.GetHandle()), About: flat(cmp.Or(b.GetRole(), b.GetName())), Status: word}
			},
			Commands: func(b *botsv1.Bot) []ui.Command {
				handle := b.GetHandle()
				all := []ui.Command{ui.Can("Messages", "m", func() { enter(here, "bot", handle, "@"+flat(handle)) })}
				if !local(b) {
					return all
				}
				if b.GetStanding().GetPaused() != nil {
					all = append(all, ui.Do("Let messages in now", "u", unpause, handle))
				}
				return append(all, ui.Do("Open its conversation", "o", chat, handle), ui.Can("Change its title", "t", func() { title(b) }), ui.Do("Start it afresh", "f", fresh, handle), ui.Do("Remove the bot", "x", remove, handle))
			},
			Detail: func(b *botsv1.Bot) element.Node {
				var held, team element.Node
				if at := b.GetStanding().GetPaused(); at != nil {
					held = ui.Status(ui.Attention, "Bots kept answering each other, so messages of other bots are refused until "+when(words, at)+".")
				}
				profile := b.GetProfile()
				if b.GetSelf() {
					profile += ", the one this window works in"
				}
				last := b.GetStanding().GetLast()
				if local(b) {
					team = deliveries(b.GetHandle())
				}
				return column(held, component.Text(clean(cmp.Or(b.GetDescription(), b.GetRole(), "It has no description yet.")), ui.Prose), facts(ui.Fact{Label: "Title", Value: flat(b.GetTitle())}, ui.Fact{Label: "Profile", Value: profile},
					ui.Fact{Label: "Works on", Value: flat(b.GetStanding().GetWorking())}, ui.Fact{Label: "Last message", Value: ago(words, last.GetCreated()), Notes: some(flat(last.GetText()))}), team)
			},
			Empty: nothing("No bot yet", "A bot is an agent of this icebath with its own settings and memory, which others message by its handle.", more)}))
	}))
	var open, dialog element.Node
	if verb, handle := entered(here); verb == "bot" {
		open = botTalk(handle)
	}
	switch {
	case adding:
		dialog = box("Add a bot", func() { add(false) }, addBot(addBotProps{others: now.roster.GetOthers(), shut: func() { add(false) }}))
	case titling != nil:
		dialog = box("The title of @"+flat(titling.GetHandle()), func() { title(nil) }, addBot(addBotProps{of: titling, shut: func() { title(nil) }}))
	}
	return element.Fragment(layers(body, open), dialog)
})

type addBotProps struct {
	of     *botsv1.Bot // The bot whose title changes. Nil adds one.
	others []string    // The profiles that are no bots.
	shut   func()
}

type newBot struct{ name, title string }

var addBot = component.New(func(c *state.Ctx, p addBotProps) element.Node {
	nav := state.Use(c, shell.Current)
	name, yes, first := "Add the bot", "Add it", newBot{}
	if len(p.others) > 0 {
		first.name = p.others[0]
	}
	if p.of != nil {
		name, yes, first = "Change the title", "Save", newBot{p.of.GetProfile(), p.of.GetTitle()}
	}
	add := link.Do(c, link.Act[newBot]{Name: name, Inline: true, Done: func(newBot, link.Outcome) { p.shut() }, Call: func(ctx context.Context, conn link.Conn, b newBot) (link.Outcome, error) {
		title := strings.TrimSpace(b.title)
		_, err := botsv1connect.NewBotsServiceClient(conn).Add(ctx, &botsv1.AddRequest{Name: b.name, Title: &title})
		return link.Outcome{}, err
	}})
	if p.of == nil && len(p.others) == 0 {
		return arrivingButtons(component.Text("Every profile of this icebath is a bot already. Make a profile first: it gets its own settings, keys and memory.", ui.Prose),
			ui.Can("Profiles", "", func() { p.shut(); nav.Open("profiles", "") }), ui.Can("Cancel", "", p.shut))
	}
	return component.Form(component.FormProps[newBot]{Field: component.Field[newBot]{Value: state.Default(first)}, Action: add.Submit, Render: func(b state.Binding[newBot]) element.Node {
		var which element.Node
		if p.of == nil {
			choices := component.Choices[string]{}
			for _, name := range p.others {
				choices.Options = append(choices.Options, component.Choice[string]{Item: component.Item{Label: name}, Value: name})
			}
			which = ui.Select(component.SelectProps[string]{Choices: choices, Field: component.Field[string]{Props: component.Props{Label: "Profile", AutoFocus: true}, Hint: "A bot is a profile, with its own settings, keys and memory.", Value: b.Field(func(b *newBot) *string { return &b.name })}})
		}
		title := field("Title", "What people see beside the handle. It may stay empty.", b.Field(func(b *newBot) *string { return &b.title }))
		title.AutoFocus = p.of != nil
		return column(which, component.Input(title), went(add), sends(sendsProps{yes: yes, busy: add.Pending(), shut: p.shut}))
	}})
})

// deliveries shows what a bot asked its teammates and has no answer to.
var deliveries = component.New(func(c *state.Ctx, handle string) element.Node {
	words := link.Words(c)
	list := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*botsv1.Delivery, error) {
		all, err := botsv1connect.NewBotsServiceClient(conn).Deliveries(ctx, &botsv1.DeliveriesRequest{Bot: handle})
		return all.GetDeliveries(), err
	}, handle)
	state.UseInterval(c, often, list.Reload)
	if all, ok := list.Value(); ok && len(all) == 0 && list.Err() == nil {
		return nil
	}
	return section("Asked its teammates", ui.Show(list, func(all []*botsv1.Delivery) element.Node {
		rows := make([]ui.Fact, len(all))
		for i, d := range all {
			mark, word := stateOf(d.GetState())
			switch d.GetWaitingOn() {
			case "approval":
				word = "waits for your approval"
			case "clarify":
				word = "waits for your answer"
			}
			rows[i] = ui.Fact{Label: "@" + flat(cmp.Or(d.GetTargetHandle(), d.GetTarget())), Value: word, State: mark, Notes: some(flat(d.GetPreview()), clean(cmp.Or(d.GetReasonWords(), d.GetError())), ago(words, d.GetSince()))}
		}
		return ui.Sheet(rows...)
	}))
})

// botTalk shows the messages to and from a bot, and sends it one.
var botTalk = component.New(func(c *state.Ctx, handle string) element.Node {
	l, words := state.Use(c, link.Current), link.Words(c)
	now := useBots(c, handle)
	older, add := state.UseState(c, []*botsv1.Message(nil))
	over, end := state.UseState(c, false)
	at, choose := state.UseState(c, "")
	about, tell := state.UseState(c, "")
	newest, _ := now.Value()
	// The newest stands at the bottom, beside the field.
	all := slices.Clone(newest.bot.GetMessages())
	for _, m := range older {
		if !slices.ContainsFunc(all, func(o *botsv1.Message) bool { return o.GetId() == m.GetId() }) {
			all = append(all, m)
		}
	}
	slices.Reverse(all)
	send := link.Do(c, link.Act[string]{Name: "Send the message", Inline: true, Done: func(string, link.Outcome) { choose("") }, Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
		_, err := botsv1connect.NewBotsServiceClient(conn).Send(ctx, &botsv1.SendRequest{Bot: handle, Text: text})
		return link.Outcome{}, err
	}})
	stop := link.Do(c, link.Act[string]{Name: "Stop the message", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		_, err := botsv1connect.NewBotsServiceClient(conn).Stop(ctx, &botsv1.StopRequest{Id: id})
		return link.Outcome{}, err
	}})
	again := link.Do(c, link.Act[string]{Name: "Send it again", Done: func(string, link.Outcome) { choose("") }, Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		_, err := botsv1connect.NewBotsServiceClient(conn).Resend(ctx, &botsv1.ResendRequest{Id: id})
		return link.Did("It is sent again, as a new message."), err
	}})
	more := link.Do(c, link.Act[string]{Name: "Read older messages", Call: func(ctx context.Context, conn link.Conn, _ string) (link.Outcome, error) {
		const page = 40
		request := &botsv1.MessagesRequest{Bot: handle, Limit: page}
		if len(all) > 0 {
			request.Before = all[0].GetCreated()
		}
		got, err := botsv1connect.NewBotsServiceClient(conn).Messages(ctx, request)
		if err == nil {
			add(append(slices.Clip(older), got.GetMessages()...))
			end(len(got.GetMessages()) < page)
		}
		return link.Outcome{}, err
	}})
	find := func(id string) *botsv1.Message {
		for _, m := range all {
			if m.GetId() == id {
				return m
			}
		}
		return nil
	}
	chosen := find(at)
	if chosen == nil && len(all) > 0 {
		chosen = all[len(all)-1]
	}
	var commands []ui.Command
	if chosen != nil {
		commands = append(commands, ui.Can("Everything about it", "i", func() { tell(chosen.GetId()) }))
		switch chosen.GetStatus() {
		case "queued", "running":
			commands = append(commands, ui.Do("Stop it", "s", stop, chosen.GetId()))
		case "failed", "refused", "cancelled":
			// What may have arrived must never go again.
			if chosen.GetReason() != "unknown_outcome" {
				commands = append(commands, ui.Do("Send it again", "g", again, chosen.GetId()))
			}
		}
	}
	if len(newest.bot.GetMessages()) >= 40 && !over {
		commands = append(commands, ui.Do("Older messages", "e", more, handle))
	}
	ui.UseCommands(c, commands...)
	var dialog element.Node
	if about != "" {
		dialog = box("About this message", func() { tell("") }, aboutMessage(aboutProps{about, func() { tell("") }}))
	}
	return element.Fragment(ui.Show(now, func(watched) element.Node {
		var list element.Node = ui.Quiet("Nobody messaged @" + flat(handle) + " yet.")
		if len(all) > 0 {
			list = component.List(component.ListProps[*botsv1.Message]{Label: "Messages", Items: all, ItemKey: (*botsv1.Message).GetId, ItemText: (*botsv1.Message).GetText, Style: ui.Fill, FollowEnd: true, Selected: state.Bind(chosen.GetId(), choose),
				RowHeight:  func(m *botsv1.Message, width int) int { return 3 + (len(m.GetText())+len(m.GetReply()))/max(width, 1) },
				OnActivate: func(e component.Entry[*botsv1.Message]) { tell(e.Key) },
				Render: func(e component.Entry[*botsv1.Message]) element.Node {
					m := e.Item
					mark, word := stateOf(cmp.Or(m.GetState(), m.GetStatus()))
					if m.GetSilent() {
						word = "read, no reply"
					}
					from := "@" + flat(m.GetFrom())
					if m.GetFromKind() == "person" {
						from = flat(m.GetFrom())
					}
					var reply, why element.Node
					if m.GetReply() != "" {
						reply = component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, ui.Quiet(">"), component.Col(component.Props{Style: ui.Fill}, prose(l, m.GetReply())))
					}
					if text := cmp.Or(m.GetReasonWords(), m.GetError()); text != "" {
						why = ui.Status(ui.Failed, clean(text))
					}
					return component.Col(component.Props{FlexGrow: 1, MinWidth: style.Zero, Padding: style.Edges{Bottom: 1}}, component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, ui.Title(from+" to @"+flat(m.GetTo()), ui.Line), ui.Status(mark, word), ui.Quiet(ago(words, m.GetCreated()), ui.Line)),
						component.Text(clean(m.GetText()), ui.Prose), reply, why)
				}})
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), ui.Buttons(false, commands...), component.Col(component.Props{Style: ui.Fill}, list),
			writing(writingProps{label: "Message @" + flat(handle), send: send.Submit}))
	}), dialog)
})

type aboutProps struct {
	id   string
	shut func()
}

// aboutMessage shows everything the server keeps of a message, read again until it ended.
var aboutMessage = component.New(func(c *state.Ctx, p aboutProps) element.Node {
	nav, words := state.Use(c, shell.Current), link.Words(c)
	one := link.Load(c, func(ctx context.Context, conn link.Conn) (*botsv1.Message, error) {
		got, err := botsv1connect.NewBotsServiceClient(conn).Message(ctx, &botsv1.MessageRequest{Id: p.id})
		return got.GetMessage(), err
	}, p.id)
	state.UseInterval(c, 2*time.Second, one.Reload)
	now, _ := one.Value()
	commands := []ui.Command{ui.Can("Close", "", p.shut)}
	if now.GetSession() != "" && now.GetTarget() != "" {
		commands = append(commands, ui.Can("Open the conversation", "", func() { p.shut(); nav.Chat(now.GetTarget(), now.GetSession()) }))
	}
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	return body("About this message", ui.Show(one, func(m *botsv1.Message) element.Node {
		mark, word := stateOf(m.GetStatus())
		took, tries := "", ""
		if m.GetStarted() != nil && m.GetEnded() != nil {
			took = words.Span(m.GetEnded().AsTime().Sub(m.GetStarted().AsTime()).Round(time.Millisecond))
		}
		if m.GetTries() > 0 {
			tries = words.Number(int(m.GetTries()))
		}
		return facts(ui.Fact{Label: "State", Value: word, State: mark}, ui.Fact{Label: "From", Value: flat(m.GetFrom()) + ", a " + m.GetFromKind()}, ui.Fact{Label: "To", Value: "@" + flat(m.GetTo())}, ui.Fact{Label: "Kind", Value: m.GetCategory()},
			ui.Fact{Label: "Written", Value: when(words, m.GetCreated())}, ui.Fact{Label: "Started", Value: when(words, m.GetStarted())}, ui.Fact{Label: "Ended", Value: when(words, m.GetEnded())}, ui.Fact{Label: "Took", Value: took}, ui.Fact{Label: "Tries", Value: tries},
			ui.Fact{Label: "Runs out", Value: when(words, m.GetUntil())}, ui.Fact{Label: "Stopped because", Value: clean(m.GetStop())}, ui.Fact{Label: "Why", Value: clean(cmp.Or(m.GetReasonWords(), m.GetError()))}, ui.Fact{Label: "Message ID", Value: m.GetId()})
	}), element.FragmentWithRef(first, ui.Buttons(false, commands...)))
})

// botsInApps lists the bots this agent has in chat apps: one for each app whose vendor wants one made, or whose account is a bot.
var botsInApps = component.View(func(c *state.Ctx) element.Node {
	nav := state.Use(c, shell.Current)
	setups, links := useSetups(c), useGateway(c)
	connected, _ := links.Value()
	at := func(name string) *gatewayv1.App {
		for _, app := range connected.GetApps() {
			if app.GetName() == name {
				return app
			}
		}
		return nil
	}
	return ui.Show(setups, func(now *setupv1.ChatAppsResponse) element.Node {
		var all []*setupv1.ChatApp
		for _, app := range now.GetApps() {
			if app.GetMaterial() {
				all = append(all, app)
			}
		}
		return ui.Browse(ui.Browser[*setupv1.ChatApp]{Label: "Bots in chat apps", Items: all, Key: (*setupv1.ChatApp).GetName,
			Row: func(app *setupv1.ChatApp) ui.Row {
				is := at(app.GetName())
				return ui.Row{State: markOf(is), Name: app.GetTitle(), About: cmp.Or(flat(is.GetAccount()), app.GetAbout()), Status: is.GetStanding()}
			},
			Commands: func(app *setupv1.ChatApp) []ui.Command {
				name := app.GetName()
				make := ui.Can("How to make the bot", "b", func() { nav.Open("chatapps", "bot "+name) })
				fill := ui.Can("Give its values", "u", func() { nav.Open("chatapps", "setup "+name) })
				show := ui.Can("The chat app", "g", func() { nav.Open("chatapps", name) })
				if app.GetReady() {
					return []ui.Command{show, fill, make}
				}
				return []ui.Command{make, fill, show}
			},
			Detail: func(app *setupv1.ChatApp) element.Node {
				var missing element.Node
				if app.GetMissing() != "" {
					missing = ui.Status(ui.Attention, app.GetMissing())
				}
				return column(missing, component.Text("The bot is made at the vendor of the app, step by step. Its token is a value of the app: it is typed once, kept on the server and never shown again. The bot is turned on, turned off and removed with the app.", ui.Prose),
					facts(ui.Fact{Label: "Account", Value: flat(at(app.GetName()).GetAccount())}))
			},
			Empty: nothing("No chat app needs a bot of its own", "The apps of this profile connect without one.", ui.Can("Chat apps", "g", func() { nav.Open("chatapps", "") }))})
	})
})
