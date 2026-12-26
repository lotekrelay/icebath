package views

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	botsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/bots/v1/botsv1connect"
	messagingv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/messaging/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/messaging/v1/messagingv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// botsView lists the profile's bots, the messages bots exchange, and the chats the profile's chat apps reach.
func botsView() View {
	return View{
		Target: "bots", Title: "Bots", About: "Bots, the messages they exchange, and the chats your chat apps reach",
		Group: GroupChannels, Words: "bot roster handle message teammate peer relay deliveries chat send react",
		Render: func(open Open) m.Node { return botsPage(open) },
	}
}

// botsNewest is how many of a bot's newest messages the view follows with it.
const botsNewest = 20

// botsBatch is how many messages the message list reads at a time.
const botsBatch = 100

// botsStatuses are the delivery states a message goes through, for narrowing the message list.
var botsStatuses = []string{"queued", "running", "settled", "failed", "cancelled", "refused", "ambiguous"}

// botsRoster is the bot roster the view keeps.
type botsRoster struct {
	// roster is the roster, nil until the first one arrived
	roster *botsv1.RosterResponse
	// problem says why the roster could not be followed, empty while it can
	problem string
}

// botsEntry is one roster row: a bot, or a peer that did not answer with its bots.
type botsEntry struct {
	// bot is the bot, nil in a row for a peer that did not answer
	bot *botsv1.Bot
	// unreached is the peer that did not answer, nil in a bot's row
	unreached *botsv1.Unreached
}

// botsLine is one row in the message list: a message, or the row that reads older messages.
type botsLine struct {
	// message is the message, nil in the row that reads older messages
	message *botsv1.Message
	// older marks the row that reads older messages
	older bool
}

// botsChat is one chat the profile's chat apps send to.
type botsChat struct {
	// target is the chat the server listed
	target *messagingv1.Target
	// bare says the app has not found a chat yet, so the app's name alone reaches its home chat
	bare bool
}

// botsOlder are the messages read before the newest page, with the narrowing used to read them.
type botsOlder struct {
	// key is the narrowing used to read the messages
	key string
	// messages are the older messages, newest first
	messages []*botsv1.Message
	// done says the list reached the oldest message
	done bool
}

// botsAsked is the view's argument, read in /bots grammar.
type botsAsked struct {
	// tab is the part of the view to show
	tab string
	// verb is the /bots verb, or empty
	verb string
	// bot is the bot's handle or name, and message is a message ID
	bot, message string
	// text is what follows the bot as typed: a message to send, or a title
	text string
}

// botsPage draws the bot roster and what each bot is doing, the messages to and from bots, and the chats the chat apps reach.
var botsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	act := botsUseAct(c)
	asked := m.UseMemo(c, func() botsAsked { return botsParse(open.Argument) }, open.Argument)
	tab, setTab := m.UseState(c, asked.tab)
	seen, setSeen := m.UseState(c, map[string]bool{asked.tab: true})
	listed, ready := kit.UseFollow(c, botsFollow)
	counts, _ := kit.UseFollow(c, botsFollowOutbox)
	chosen, setChosen := m.UseState(c, "")
	acted := m.UseRef(c, false)

	bots := listed.roster.GetBots()
	found := botsFind(bots, asked.bot)
	picked := cmp.Or(chosen, found.GetHandle())
	var current *botsv1.Bot
	for _, bot := range bots {
		if bot.GetHandle() == picked {
			current = bot
		}
	}
	follow := current.GetHandle()
	followed, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*botsv1.BotResponse)) func() {
		client := app.Client()
		if client == nil || follow == "" {
			return nil
		}
		return client.FollowBots(ctx, &botsv1.WatchRequest{Bot: follow, Messages: botsNewest}, func(answer *botsv1.WatchResponse) {
			if bot := answer.GetBot(); bot != nil {
				each(bot)
			}
		}, icebath.FollowOptions{}).Stop
	}, follow)
	if followed.GetBot().GetHandle() != follow {
		followed = nil
	}
	local := current.GetProfile() != ""
	deliveries := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*botsv1.DeliveriesResponse, error) {
		if follow == "" || !local {
			return nil, nil
		}
		return botsService(conn).Deliveries(ctx, &botsv1.DeliveriesRequest{Bot: follow})
	}, nil, follow, local)
	botPulse := botsBotPulse(followed)
	prevBotPulse := m.UseRef(c, "")
	prevFollow := m.UseRef(c, "")
	m.UseEffect(c, func() m.Cleanup {
		if prevFollow.Current != follow {
			prevFollow.Current = follow
			prevBotPulse.Current = botPulse
			return nil
		}
		if botPulse != "" && prevBotPulse.Current != "" && prevBotPulse.Current != botPulse && follow != "" && local {
			deliveries.Reload()
		}
		if botPulse != "" {
			prevBotPulse.Current = botPulse
		}
		return nil
	}, follow, local, botPulse)

	narrowBot, setNarrowBot := m.UseState(c, botsNarrowed(asked))
	narrowStatus, setNarrowStatus := m.UseState(c, "")
	narrowed := narrowBot + "\x00" + narrowStatus
	var statuses []string
	if narrowStatus != "" {
		statuses = strings.Split(narrowStatus, ",")
	}
	messages := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*botsv1.MessagesResponse, error) {
		if !seen["messages"] {
			return nil, nil
		}
		return botsService(conn).Messages(ctx, &botsv1.MessagesRequest{Bot: narrowBot, Statuses: statuses, Limit: botsBatch})
	}, nil, narrowed, seen["messages"])
	rosterPulse := botsRosterPulse(listed.roster)
	prevRosterPulse := m.UseRef(c, "")
	m.UseEffect(c, func() m.Cleanup {
		if seen["messages"] && rosterPulse != "" && prevRosterPulse.Current != "" && prevRosterPulse.Current != rosterPulse {
			messages.Reload()
		}
		if rosterPulse != "" {
			prevRosterPulse.Current = rosterPulse
		}
		return nil
	}, rosterPulse, seen["messages"])
	older, setOlder := m.UseUpdater(c, botsOlder{})
	chosenMessage, setChosenMessage := m.UseState(c, "")
	targets := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*messagingv1.TargetsResponse, error) {
		if !seen["chats"] {
			return nil, nil
		}
		return messagingv1connect.NewMessagingServiceClient(conn).Targets(ctx, &messagingv1.TargetsRequest{})
	}, []string{"platforms"}, seen["chats"])
	chosenChat, setChosenChat := m.UseState(c, "")

	onTab := func(id string) {
		setTab(id)
		if !seen[id] {
			next := map[string]bool{id: true}
			for key, on := range seen {
				next[key] = on
			}
			setSeen(next)
		}
	}
	others := listed.roster.GetOthers()
	add := func(profile, title string) { act.add(others, profile, title, setChosen) }

	// The view acts once on the verb it opened with, as soon as the roster arrived.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !ready {
			return nil
		}
		acted.Current = true
		switch asked.verb {
		case "add":
			add(asked.bot, asked.text)
			return nil
		case "message", "stop", "resend":
			if asked.message != "" {
				act.read(asked.message)
			}
			return nil
		case "", "messages":
			return nil
		}
		if found == nil {
			if asked.bot != "" {
				act.app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Bots"), Text: w.T("No bot is called %s.", asked.bot), Key: "bots-missing"})
			}
			return nil
		}
		switch asked.verb {
		case "send", "dm":
			act.message(found, asked.text)
		case "title":
			act.title(found, cmp.Or(asked.text, found.GetTitle()))
		case "remove":
			act.remove(found)
		case "chat":
			act.chat(found)
		case "fresh":
			act.fresh(found)
		}
		return nil
	}, ready)

	tabs := []kit.Tab{
		{ID: "bots", Title: w.T("Bots"), Count: len(bots)},
		{ID: "messages", Title: w.T("Messages")},
		{ID: "chats", Title: w.T("Chats"), Count: len(targets.Value.GetTargets())},
	}
	frame := func(note string, actions []kit.Action) kit.PageProps {
		return kit.PageProps{Title: w.T("Bots"), Note: note, Tabs: tabs, Tab: tab, OnTab: onTab, Close: open.Close, Busy: act.run.Busy,
			Actions: actions}
	}
	command := kit.Action{Key: ":", Title: w.T("command"), Run: act.command}

	switch tab {
	case "messages":
		first := messages.Value.GetMessages()
		all := make([]*botsv1.Message, 0, len(first)+len(older.messages))
		have := map[string]bool{}
		more := len(first) >= botsBatch
		heldOlder := older.key == narrowed
		pages := [][]*botsv1.Message{first}
		if heldOlder {
			pages = append(pages, older.messages)
			more = more && !older.done
		}
		for _, page := range pages {
			for _, message := range page {
				if !have[message.GetId()] {
					have[message.GetId()] = true
					all = append(all, message)
				}
			}
		}
		lines := make([]botsLine, 0, len(all)+1)
		for _, message := range all {
			lines = append(lines, botsLine{message: message})
		}
		if more && len(all) > 0 {
			lines = append(lines, botsLine{older: true})
		}
		readOlder := func() {
			if len(all) == 0 {
				return
			}
			before := all[len(all)-1].GetCreated()
			key, bot, kinds := narrowed, narrowBot, statuses
			act.run.Do(w.T("Bots"), func(ctx context.Context, conn core.Conn) error {
				page, err := botsService(conn).Messages(ctx, &botsv1.MessagesRequest{Bot: bot, Statuses: kinds, Limit: botsBatch, Before: before})
				if err != nil {
					return err
				}
				setOlder(func(held botsOlder) botsOlder {
					if held.key != key {
						held = botsOlder{key: key}
					}
					held.messages = append(slices.Clone(held.messages), page.GetMessages()...)
					held.done = len(page.GetMessages()) < botsBatch
					return held
				})
				return nil
			})
		}
		note := w.T("Every bot here")
		if narrowBot != "" {
			note = w.T("To and from %s", narrowBot)
		}
		if len(statuses) > 0 {
			words := make([]string, 0, len(statuses))
			for _, status := range statuses {
				words = append(words, botsStatusWord(w, status))
			}
			note += "  ·  " + w.List(words...)
		}
		about := w.T("Messages between bots, and from you to a bot, show here.")
		start := &kit.Action{Title: w.T("Show the bots"), Run: func() { onTab("bots") }}
		if narrowed != "\x00" {
			about = w.T("No messages match the chosen bot and states.")
			start = &kit.Action{Title: w.T("Show every message"), Run: func() {
				setNarrowBot("")
				setNarrowStatus("")
			}}
		}
		browse := kit.Browse(kit.BrowseProps[botsLine]{
			Page: frame(note, []kit.Action{
				{Key: "b", Title: w.T("by bot"), Run: func() { act.narrowBot(bots, narrowBot, setNarrowBot) }},
				{Key: "v", Title: w.T("by state"), Run: func() { act.narrowStatus(statuses, setNarrowStatus) }},
				{Key: "R", Title: w.T("refresh"), Run: func() {
					setOlder(func(botsOlder) botsOlder { return botsOlder{} })
					messages.Reload()
				}},
				command,
			}),
			ID: "bots-messages", Items: lines, Choose: cmp.Or(chosenMessage, asked.message),
			Chosen: func(line botsLine) { setChosenMessage(botsLineKey(line)) },
			Empty: kit.EmptyProps{Loading: messages.Value == nil && messages.Problem == "", Problem: messages.Problem, Title: w.T("No messages"),
				About: about, Action: start},
			Row:     func(line botsLine) kit.Row { return botsMessageRow(w, line) },
			Detail:  func(line botsLine) m.Node { return botsMessageDetail(th, w, line) },
			Actions: func(line botsLine) []kit.Action { return act.messageActions(line, readOlder) },
		})
		return m.Box(m.Props{Key: "messages:" + botsFlag(messages.Value != nil), Style: kit.Fill()}, browse)
	case "chats":
		chats := make([]botsChat, 0, len(targets.Value.GetTargets())+len(targets.Value.GetPlatforms()))
		reached := map[string]bool{}
		for _, target := range targets.Value.GetTargets() {
			reached[strings.ToLower(target.GetPlatform())] = true
			chats = append(chats, botsChat{target: target})
		}
		for _, platform := range targets.Value.GetPlatforms() {
			if !reached[strings.ToLower(platform)] {
				chats = append(chats, botsChat{target: &messagingv1.Target{Target: platform, Platform: platform, Home: true}, bare: true})
			}
		}
		slices.SortStableFunc(chats, func(a, b botsChat) int {
			return strings.Compare(strings.ToLower(botsApp(a.target)), strings.ToLower(botsApp(b.target)))
		})
		note := w.N(len(chats), "%d chat", "%d chats", len(chats))
		setUp := func() { act.nav.Open("chatapps", "") }
		browse := kit.Browse(kit.BrowseProps[botsChat]{
			Page: frame(note, []kit.Action{
				{Key: "n", Title: w.T("send to an address"), Run: func() { act.send("") },
					Off: off(targets.Value != nil && len(chats) == 0, w.T("Set up a chat app first. The message goes out through it."))},
				{Key: "o", Title: w.T("chat apps"), Run: setUp},
				{Key: "R", Title: w.T("refresh"), Run: targets.Reload},
				command,
			}),
			ID: "bots-chats", Items: chats, Choose: chosenChat,
			Chosen: func(chat botsChat) { setChosenChat(chat.target.GetTarget()) },
			Empty: kit.EmptyProps{Loading: targets.Value == nil && targets.Problem == "", Problem: targets.Problem,
				Title:  w.T("No chat app is set up"),
				About:  w.T("Chat apps carry messages to the chats you have elsewhere. Set one up to send to its chats from here."),
				Action: &kit.Action{Title: w.T("Set up a chat app"), Run: setUp}},
			Row:    func(chat botsChat) kit.Row { return botsChatRow(w, chat) },
			Detail: func(chat botsChat) m.Node { return botsChatDetail(th, w, chat) },
			Actions: func(chat botsChat) []kit.Action {
				target := chat.target.GetTarget()
				return []kit.Action{
					{Key: "enter", Title: w.T("send"), Main: true, Run: func() { act.send(target) }},
					{Key: "a", Title: w.T("react"), Run: func() { act.react(target) }},
					{Key: "c", Title: w.T("copy address"), Run: func() { act.copy(target) }},
				}
			},
		})
		return m.Box(m.Props{Key: "chats:" + botsFlag(targets.Value != nil), Style: kit.Fill()}, browse)
	}

	entries := make([]botsEntry, 0, len(bots)+len(listed.roster.GetUnreached()))
	for _, bot := range bots {
		entries = append(entries, botsEntry{bot: bot})
	}
	for _, peer := range listed.roster.GetUnreached() {
		entries = append(entries, botsEntry{unreached: peer})
	}
	note := w.N(len(bots), "%d bot", "%d bots", len(bots))
	if n := int(counts.GetPending() + counts.GetClaimed() + counts.GetStopping()); n > 0 {
		note += "  ·  " + w.N(n, "%d relayed message waits", "%d relayed messages wait", n)
	}
	if n := len(listed.roster.GetUnreached()); n > 0 {
		note += "  ·  " + w.N(n, "%d peer did not answer", "%d peers did not answer", n)
	}
	addOff := off(ready && len(others) == 0, w.T("Every profile here is a bot already."))
	var first *kit.Action
	if addOff == "" {
		first = &kit.Action{Title: w.T("Add a bot"), Run: func() { add("", "") }}
	}
	browse := kit.Browse(kit.BrowseProps[botsEntry]{
		Page: frame(note, []kit.Action{
			{Key: "n", Title: w.T("add"), Off: addOff, Run: func() { add("", "") }},
			{Key: "s", Title: w.T("settings"), Run: func() { act.nav.Setting("bots") }},
			command,
		}),
		ID: "bots", Items: entries, Choose: picked,
		Chosen: func(entry botsEntry) { setChosen(botsEntryKey(entry)) },
		Empty: kit.EmptyProps{Loading: !ready, Problem: listed.problem, Title: w.T("No bots yet"),
			About:  w.T("A bot is a profile that other bots and people message by its handle. Make one of your profiles a bot to start."),
			Action: first},
		Row: func(entry botsEntry) kit.Row { return botsRow(w, entry) },
		Detail: func(entry botsEntry) m.Node {
			shown := followed
			if shown.GetBot().GetHandle() != entry.bot.GetHandle() {
				shown = nil
			}
			waits := deliveries.Value
			if entry.bot.GetHandle() != follow {
				waits = nil
			}
			return botsDetail(th, w, entry, shown, waits, counts)
		},
		Actions: func(entry botsEntry) []kit.Action {
			handle := entry.bot.GetHandle()
			return act.botActions(entry, func() {
				setNarrowBot(handle)
				onTab("messages")
			})
		},
	})
	return m.Box(m.Props{Key: "bots:" + botsFlag(ready), Style: kit.Fill()}, browse)
})

// botsService returns the bots service of conn.
func botsService(conn core.Conn) botsv1connect.BotsServiceClient {
	return botsv1connect.NewBotsServiceClient(conn)
}

// botsBotPulse returns a stable fingerprint of a bot's message and queue standing so stream ticks without changes do not trigger reloads.
func botsBotPulse(r *botsv1.BotResponse) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(r.GetBot().GetHandle())
	st := r.GetBot().GetStanding()
	b.WriteByte('|')
	b.WriteString(strconv.Itoa(int(st.GetQueued())))
	b.WriteByte(':')
	b.WriteString(strconv.Itoa(int(st.GetRunning())))
	if last := st.GetLast(); last != nil {
		b.WriteByte('|')
		b.WriteString(last.GetId())
		b.WriteByte(':')
		b.WriteString(last.GetStatus())
	}
	if msgs := r.GetMessages(); len(msgs) > 0 {
		b.WriteByte('|')
		b.WriteString(msgs[0].GetId())
		b.WriteByte(':')
		b.WriteString(msgs[0].GetStatus())
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(len(msgs)))
	}
	return b.String()
}

// botsRosterPulse returns a stable fingerprint of every bot's latest message standing so stream ticks without changes do not trigger reloads.
func botsRosterPulse(r *botsv1.RosterResponse) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	for _, bot := range r.GetBots() {
		st := bot.GetStanding()
		b.WriteString(bot.GetHandle())
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(int(st.GetQueued())))
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(int(st.GetRunning())))
		if last := st.GetLast(); last != nil {
			b.WriteByte(':')
			b.WriteString(last.GetId())
			b.WriteByte(':')
			b.WriteString(last.GetStatus())
		}
		b.WriteByte(';')
	}
	return b.String()
}

// botsFollow follows the profile's bot roster and gives each roster to each.
func botsFollow(ctx context.Context, app *core.App, each func(botsRoster)) func() {
	client := app.Client()
	if client == nil {
		return nil
	}
	var mu sync.Mutex
	var held *botsv1.RosterResponse
	follower := client.FollowBots(ctx, &botsv1.WatchRequest{}, func(answer *botsv1.WatchResponse) {
		mu.Lock()
		if roster := answer.GetRoster(); roster != nil {
			held = roster
		}
		roster := held
		mu.Unlock()
		each(botsRoster{roster: roster})
	}, icebath.FollowOptions{})
	go func() {
		<-follower.Done()
		if err := follower.Err(); err != nil && ctx.Err() == nil {
			mu.Lock()
			roster := held
			mu.Unlock()
			each(botsRoster{roster: roster, problem: app.Say(err)})
		}
	}()
	return follower.Stop
}

// botsFollowOutbox follows how many relayed messages wait for a relaying client.
func botsFollowOutbox(ctx context.Context, app *core.App, each func(*botsv1.OutboxResponse)) func() {
	client := app.Client()
	if client == nil {
		return nil
	}
	return client.FollowOutbox(ctx, &botsv1.OutboxRequest{}, each, icebath.FollowOptions{}).Stop
}

// botsParse reads the view's argument in /bots grammar: a verb, then the bot or the message it acts on, then the rest. A bare word is
// a bot.
func botsParse(argument string) botsAsked {
	words, ends := botsSplit(argument)
	asked := botsAsked{tab: "bots"}
	if len(words) == 0 {
		return asked
	}
	asked.verb = strings.ToLower(words[0])
	word := ""
	if len(words) > 1 {
		word, asked.text = words[1], strings.TrimSpace(argument[ends[1]:])
	}
	switch asked.verb {
	case "list", "ls":
		asked.verb = ""
	case "show", "deliveries", "waiting", "unpause", "send", "dm", "title", "remove", "chat", "fresh":
		asked.bot = strings.TrimPrefix(word, "@")
	case "messages":
		asked.tab, asked.bot = "messages", strings.TrimPrefix(word, "@")
	case "message", "stop", "resend":
		asked.tab, asked.message = "messages", word
	case "add":
		asked.bot = word
	case "chats", "targets":
		asked.tab, asked.verb = "chats", ""
	default:
		asked.verb, asked.bot, asked.text = "show", strings.TrimPrefix(strings.TrimSpace(argument), "@"), ""
	}
	return asked
}

// botsNarrowed returns the bot the list of messages narrows to as the view opens.
func botsNarrowed(asked botsAsked) string {
	if asked.tab == "messages" {
		return asked.bot
	}
	return ""
}

// botsSplit returns the words in text without /bots flags and their values, and with each word the offset right after it in text.
func botsSplit(text string) ([]string, []int) {
	var words []string
	var ends []int
	value := false
	for at := 0; at < len(text); {
		for at < len(text) && strings.ContainsRune(" \t\n", rune(text[at])) {
			at++
		}
		end := at
		for end < len(text) && !strings.ContainsRune(" \t\n", rune(text[end])) {
			end++
		}
		if end > at {
			word := text[at:end]
			switch {
			case value:
				value = false
			case word == "--wait":
				value = true
			case strings.HasPrefix(word, "--"):
			default:
				words = append(words, word)
				ends = append(ends, end)
			}
		}
		at = end
	}
	return words, ends
}

// botsFind returns the bot a word names, by its handle first, then by its title, its profile or its name, and nil when none has it.
func botsFind(bots []*botsv1.Bot, word string) *botsv1.Bot {
	word = strings.TrimPrefix(strings.TrimSpace(word), "@")
	if word == "" {
		return nil
	}
	for _, bot := range bots {
		if strings.EqualFold(bot.GetHandle(), word) {
			return bot
		}
	}
	for _, bot := range bots {
		if strings.EqualFold(bot.GetTitle(), word) || strings.EqualFold(bot.GetProfile(), word) || strings.EqualFold(bot.GetName(), word) {
			return bot
		}
	}
	return nil
}

// botsEntryKey returns what tells one roster row from every other row.
func botsEntryKey(entry botsEntry) string {
	if entry.unreached != nil {
		return "unreached:" + entry.unreached.GetPeer()
	}
	return entry.bot.GetHandle()
}

// botsLineKey returns what tells one message list row from every other row.
func botsLineKey(line botsLine) string {
	if line.older {
		return "older"
	}
	return line.message.GetId()
}

// botsTime returns ts as a time in this computer's time zone, and the zero time without a timestamp.
func botsTime(ts *timestamppb.Timestamp) time.Time {
	return kit.At(ts)
}

// botsName returns what a bot is called.
func botsName(bot *botsv1.Bot) string {
	return kit.OneLine(cmp.Or(bot.GetName(), bot.GetTitle(), bot.GetHandle()))
}

// botsPaused reports whether the loop guard keeps messages from other bots away from a bot right now.
func botsPaused(bot *botsv1.Bot) bool {
	until := botsTime(bot.GetStanding().GetPaused())
	return !until.IsZero() && until.After(time.Now())
}

// botsOnlineField is the bot field that says whether its relaying client reported it reachable, which a bot may leave out.
var botsOnlineField = (&botsv1.Bot{}).ProtoReflect().Descriptor().Fields().ByName("online")

// botsOnline reports whether the relaying client said a relayed bot is reachable, and whether it said anything.
func botsOnline(bot *botsv1.Bot) (online, known bool) {
	if bot == nil || !bot.ProtoReflect().Has(botsOnlineField) {
		return false, false
	}
	return bot.GetOnline(), true
}

// botsFlag returns "on" for true and "off" for false, for a key that changes with a flag.
func botsFlag(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// botsStateWord returns how a bot session's live state or a delivery's state reads.
func botsStateWord(w *lang.Language, state string) string {
	switch state {
	case "idle":
		return w.T("idle")
	case "working":
		return w.T("working")
	case "waiting_approval":
		return w.T("waits for approval")
	case "waiting_clarify":
		return w.T("waits for an answer")
	case "paused":
		return w.T("paused")
	case "queued":
		return w.T("queued")
	case "claimed":
		return w.T("claimed")
	case "waiting_on_you":
		return w.T("waits for you")
	case "failed":
		return w.T("failed")
	}
	return state
}

// botsStatusWord returns how the delivery status of a message reads.
func botsStatusWord(w *lang.Language, status string) string {
	switch status {
	case "queued":
		return w.T("queued")
	case "running":
		return w.T("running")
	case "settled":
		return w.T("answered")
	case "failed":
		return w.T("failed")
	case "cancelled":
		return w.T("stopped")
	case "refused":
		return w.T("refused")
	case "ambiguous":
		return w.T("outcome unknown")
	}
	return status
}

// botsMessageTone returns the tone a message's delivery status takes, and whether it still runs.
func botsMessageTone(status string) (core.Tone, bool) {
	switch status {
	case "queued":
		return core.ToneInfo, true
	case "running":
		return core.ToneGood, true
	case "settled":
		return core.ToneGood, false
	case "failed", "refused":
		return core.ToneError, false
	case "ambiguous", "cancelled":
		return core.ToneWarn, false
	}
	return core.ToneInfo, false
}

// botsGroup returns the roster heading for a bot's group.
func botsGroup(w *lang.Language, bot *botsv1.Bot) string {
	switch {
	case bot.GetPeer() != "":
		return w.T("On %s", bot.GetPeer())
	case bot.GetLink() != "":
		return w.T("Through %s", cmp.Or(bot.GetLinkLabel(), bot.GetLink()))
	}
	return w.T("On this icebath")
}

// botsRow returns how a roster row reads: a bot with its handle, its role and what it is doing, or a peer that did not answer.
func botsRow(w *lang.Language, entry botsEntry) kit.Row {
	if gone := entry.unreached; gone != nil {
		return kit.Row{Key: botsEntryKey(entry), Title: gone.GetPeer(), Note: kit.OneLine(gone.GetWhy()), Badge: w.T("no answer"),
			Tone: core.ToneError, Group: w.T("Peers that did not answer"), Dim: true}
	}
	bot := entry.bot
	// A row gets a mark only for a state worth seeing: offline, paused, waiting, working, queued or online.
	row := kit.Row{Key: bot.GetHandle(), Title: botsName(bot), Group: botsGroup(w, bot), Tone: core.ToneInfo, Plain: true,
		Note: strings.TrimSpace("@" + bot.GetHandle() + "  " + kit.OneLine(bot.GetRole())),
		Find: strings.Join([]string{bot.GetProfile(), bot.GetPeer(), bot.GetTitle(), bot.GetLinkLabel(), bot.GetDescription()}, " ")}
	state := bot.GetChat().GetState()
	standing := bot.GetStanding()
	online, known := botsOnline(bot)
	switch {
	case known && !online:
		row.Badge, row.Tone, row.Plain = w.T("offline"), core.ToneError, false
	case botsPaused(bot) || state == "paused":
		row.Badge, row.Tone, row.Plain = w.T("paused"), core.ToneWarn, false
	case state == "waiting_approval" || state == "waiting_clarify":
		row.Badge, row.Tone, row.Plain = w.T("waits for you"), core.ToneWarn, false
	case state == "working" || bot.GetChat().GetBusy() || standing.GetRunning() > 0:
		row.Badge, row.Tone, row.Busy, row.Plain = w.T("working"), core.ToneGood, true, false
	case standing.GetQueued() > 0:
		row.Badge, row.Plain = w.T("%d queued", int(standing.GetQueued())), false
	case known && online:
		row.Badge, row.Tone, row.Plain = w.T("online"), core.ToneGood, false
	case bot.GetSelf():
		row.Badge = w.T("you")
	}
	return row
}

// botsDetail draws what a bot is and how it is doing: its session, its queue, its newest messages and what its teammates do with the
// messages it sent them. A peer that did not answer reads as what went wrong.
func botsDetail(th m.Theme, w *lang.Language, entry botsEntry, followed *botsv1.BotResponse, deliveries *botsv1.DeliveriesResponse,
	counts *botsv1.OutboxResponse) m.Node {
	if gone := entry.unreached; gone != nil {
		return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Heading(th, gone.GetPeer(), w.T("This peer did not answer, so its bots are missing from the roster.")),
			m.Text(kit.Clean(gone.GetWhy()), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)),
		)
	}
	bot := entry.bot
	if whole := followed.GetBot(); whole != nil {
		bot = whole
	}
	chat, newest, standing := bot.GetChat(), bot.GetNewest(), bot.GetStanding()
	online, known := botsOnline(bot)
	reach := ""
	if known {
		reach = w.T("offline")
		if online {
			reach = w.T("online")
		}
	}
	paused := ""
	if botsPaused(bot) {
		paused = w.T("Messages from other bots wait until %s.", w.Clock(botsTime(standing.GetPaused())))
	}
	teammate := ""
	if bot.GetTeammate() {
		teammate = w.T("Knows its teammates and can message them.")
	}
	last := ""
	if message := standing.GetLast(); message != nil {
		last = w.T("%s to %s, %s", kit.OneLine(message.GetFrom()), kit.OneLine(message.GetTo()), botsStatusWord(w, message.GetStatus()))
	}
	// The title is left out where it only repeats the name over it, and the role, which opens the description, is in the heading.
	title := bot.GetTitle()
	if strings.EqualFold(kit.OneLine(title), botsName(bot)) {
		title = ""
	}
	facts := []kit.Fact{
		{Name: w.T("Handle"), Value: "@" + bot.GetHandle(), Code: true},
		{Name: w.T("Title"), Value: title},
		{Name: w.T("Profile"), Value: bot.GetProfile()},
		{Name: w.T("Peer"), Value: bot.GetPeer()},
		{Name: w.T("Connection"), Value: cmp.Or(bot.GetLinkLabel(), bot.GetLink())},
		{Name: w.T("Reachable"), Value: reach, Tone: botsReachTone(known, online)},
		{Name: w.T("Session"), Value: kit.OneLine(chat.GetTitle())},
		{Name: w.T("Session state"), Value: botsStateWord(w, chat.GetState())},
		{Name: w.T("Last active"), Value: kit.Since(w, botsTime(chat.GetActive()))},
		{Name: w.T("Messages in it"), Value: botsCount(w, chat.GetMessages())},
		{Name: w.T("Said last"), Value: kit.OneLine(chat.GetPreview())},
		{Name: w.T("Newest session"), Value: botsNewer(chat, newest)},
		{Name: w.T("Queued"), Value: botsCount(w, int64(standing.GetQueued()))},
		{Name: w.T("Running"), Value: botsCount(w, int64(standing.GetRunning()))},
		{Name: w.T("Busy with"), Value: kit.OneLine(standing.GetWorking())},
		{Name: w.T("Paused"), Value: paused, Tone: core.ToneWarn},
		{Name: w.T("Last message"), Value: last},
		{Name: w.T("Teammates"), Value: teammate},
	}
	if bot.GetLink() != "" {
		facts = append(facts,
			kit.Fact{Name: w.T("Waiting to go out"), Value: botsCount(w, int64(counts.GetPending()))},
			kit.Fact{Name: w.T("Carried without a reply"), Value: botsCount(w, int64(counts.GetClaimed()))},
			kit.Fact{Name: w.T("Stops to carry"), Value: botsCount(w, int64(counts.GetStopping()))},
		)
	}
	recent := make([]m.Node, 0, 8)
	for n, message := range followed.GetMessages() {
		if n == 8 {
			break
		}
		tone, _ := botsMessageTone(message.GetStatus())
		recent = append(recent, m.Row(m.Props{Key: message.GetId(), Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Dot(th, tone),
			m.Text(w.As("sender and recipient", "%s to %s", kit.OneLine(message.GetFrom()), kit.OneLine(message.GetTo())), kit.Line().FGColor(th.FG).Shrink(1).MinW(6)),
			m.Text(kit.OneLine(message.GetText()), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			m.Text(botsStatusWord(w, message.GetStatus()), kit.Line().FGColor(th.FGSecondary)),
		))
	}
	waits := make([]m.Node, 0, len(deliveries.GetDeliveries()))
	for _, delivery := range deliveries.GetDeliveries() {
		tone := core.ToneInfo
		switch delivery.GetState() {
		case "waiting_on_you":
			tone = core.ToneWarn
		case "failed":
			tone = core.ToneError
		case "working", "claimed":
			tone = core.ToneGood
		}
		state := botsStateWord(w, delivery.GetState())
		if on := delivery.GetWaitingOn(); on != "" {
			state = w.T("%s, for %s", state, on)
		}
		under := kit.OneLine(delivery.GetPreview())
		if why := kit.OneLine(cmp.Or(delivery.GetReasonWords(), delivery.GetError(), delivery.GetReason())); why != "" {
			under = why
		}
		waits = append(waits, m.Col(m.Props{Key: delivery.GetId(), Style: m.NewStyle().WPct(100)},
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Dot(th, tone),
				m.Text("@"+delivery.GetTargetHandle(), kit.Line().FGColor(th.FG).Shrink(1).MinW(4)),
				m.Text(state, kit.Line().FGColor(kit.Tone(th, tone)).Flex(1).MinW(0)),
				m.Text(kit.Since(w, botsTime(delivery.GetSince())), kit.Line().FGColor(kit.Faint(th))),
			),
			m.Text(under, kit.Line().FGColor(th.FGSecondary).PadTRBL(0, 0, 0, 2)),
		))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, botsName(bot), bot.GetDescription()),
		kit.Facts(facts),
		kit.Part(th, w.T("Newest messages"), recent...),
		kit.Part(th, w.T("Waiting on teammates"), waits...),
	)
}

// botsReachTone returns the tone for what a relaying client said about a bot being reachable.
func botsReachTone(known, online bool) core.Tone {
	switch {
	case !known:
		return core.ToneInfo
	case online:
		return core.ToneGood
	}
	return core.ToneError
}

// botsCount returns n in digits while it is above zero, and nothing otherwise.
func botsCount(w *lang.Language, n int64) string {
	if n <= 0 {
		return ""
	}
	return w.Number(n)
}

// botsNewer returns the newest session in a bot's profile, in one line, when it is not the bot session itself.
func botsNewer(chat, newest *botsv1.Chat) string {
	if newest == nil || newest.GetSession() == chat.GetSession() {
		return ""
	}
	return kit.OneLine(cmp.Or(newest.GetTitle(), newest.GetPreview(), newest.GetSession()))
}

// botsMessageRow returns how a message list row reads: who wrote to whom, what, and how its delivery is doing.
func botsMessageRow(w *lang.Language, line botsLine) kit.Row {
	if line.older {
		return kit.Row{Key: botsLineKey(line), Title: w.T("Older messages"), Note: w.T("enter reads them"), Plain: true}
	}
	message := line.message
	tone, busy := botsMessageTone(message.GetStatus())
	group := ""
	if at := botsTime(message.GetCreated()); !at.IsZero() {
		group = kit.Day(w, at)
	}
	return kit.Row{Key: message.GetId(), Title: w.As("sender and recipient", "%s to %s", kit.OneLine(message.GetFrom()), kit.OneLine(message.GetTo())),
		Note: kit.OneLine(message.GetText()), Badge: botsStatusWord(w, message.GetStatus()), Tone: tone, Busy: busy, Group: group,
		Find: strings.Join([]string{message.GetId(), message.GetCategory(), message.GetReply(), message.GetStatus()}, " ")}
}

// botsMessageDetail draws a message in full: who sent it to whom, how its delivery went, and the reply.
func botsMessageDetail(th m.Theme, w *lang.Language, line botsLine) m.Node {
	if line.older {
		return kit.Quiet(th, w.T("The list shows the newest messages. Open this row to load earlier ones."))
	}
	message := line.message
	tone, _ := botsMessageTone(message.GetStatus())
	when := func(ts *timestamppb.Timestamp) string { return roomsClock(w, botsTime(ts)) }
	took := ""
	if started, ended := botsTime(message.GetStarted()), botsTime(message.GetEnded()); !started.IsZero() && !ended.IsZero() {
		took = kit.Took(ended.Sub(started))
	}
	why := kit.OneLine(cmp.Or(message.GetReasonWords(), message.GetReason()))
	var reply m.Node
	switch {
	case strings.TrimSpace(message.GetReply()) != "":
		reply = kit.Prose(message.GetReply())
	case message.GetSilent():
		reply = kit.Quiet(th, w.T("The bot chose not to reply."))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, w.As("sender and recipient", "%s to %s", kit.OneLine(message.GetFrom()), kit.OneLine(message.GetTo())), why),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: botsStatusWord(w, message.GetStatus()), Tone: tone},
			{Name: w.T("Error"), Value: message.GetError(), Tone: core.ToneError},
			{Name: w.T("Kind"), Value: message.GetCategory()},
			{Name: w.T("Sent by"), Value: message.GetFromKind()},
			{Name: w.T("Bot session"), Value: botsStateWord(w, message.GetState())},
			{Name: w.T("Tries"), Value: botsCount(w, int64(message.GetTries()))},
			{Name: w.T("Profile"), Value: message.GetTarget()},
			{Name: w.T("Peer"), Value: message.GetPeer()},
			{Name: w.T("From profile"), Value: message.GetAuthor()},
			{Name: w.T("Relayed to"), Value: message.GetLink()},
			{Name: w.T("Relayed from"), Value: message.GetVia()},
			{Name: w.T("Stop asked"), Value: message.GetStop(), Tone: core.ToneWarn},
			{Name: w.T("Created"), Value: when(message.GetCreated())},
			{Name: w.T("Started"), Value: chatappsWhen(took == "", when(message.GetStarted()))},
			{Name: w.T("Took"), Value: took},
			{Name: w.T("Refused after"), Value: when(message.GetUntil())},
			{Name: w.T("Reply message"), Value: message.GetAnswered(), Code: true},
			{Name: w.T("Sent together as"), Value: message.GetFan(), Code: true},
			{Name: w.T("Session"), Value: message.GetSession(), Code: true},
			{Name: w.T("Message ID"), Value: message.GetId(), Code: true},
		}),
		kit.Part(th, w.T("Message"), kit.Prose(message.GetText())),
		kit.Part(th, w.T("Reply"), reply),
	)
}

// botsApp returns the name of the chat app a chat belongs to.
func botsApp(target *messagingv1.Target) string {
	return kit.OneLine(cmp.Or(target.GetPlatformTitle(), target.GetPlatform()))
}

// botsChatTitle returns what a chat is called.
func botsChatTitle(w *lang.Language, chat botsChat) string {
	if chat.bare {
		return w.T("%s home chat", botsApp(chat.target))
	}
	return kit.OneLine(cmp.Or(chat.target.GetName(), chat.target.GetTarget()))
}

// botsChatRow returns how a chat reads in the list: its name, its kind and topic, and whether it is the app's home chat.
func botsChatRow(w *lang.Language, chat botsChat) kit.Row {
	target := chat.target
	note := strings.TrimSpace(kit.OneLine(target.GetKind()) + "  " + kit.OneLine(target.GetTopic()))
	if chat.bare {
		note = w.T("no chat found yet")
	}
	badge := ""
	if target.GetHome() {
		badge = w.As("chat", "home")
	}
	return kit.Row{Key: target.GetTarget(), Title: botsChatTitle(w, chat), Note: note, Badge: badge, Plain: true, Group: botsApp(target),
		Find: target.GetTarget() + " " + target.GetPlatform()}
}

// botsChatDetail draws a chat the chat apps reach: its address and what the app says about it.
func botsChatDetail(th m.Theme, w *lang.Language, chat botsChat) m.Node {
	target := chat.target
	home := ""
	if target.GetHome() {
		home = w.T("The app sends here when a message gives only the app's name.")
	}
	var bare m.Node
	if chat.bare {
		bare = kit.Quiet(th, w.T("No chat was found for this app yet. Its name alone sends to its home chat, and app:chat reaches any "+
			"other chat."))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, botsChatTitle(w, chat), target.GetTopic()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Address"), Value: target.GetTarget(), Code: true},
			{Name: w.T("App"), Value: botsApp(target)},
			{Name: w.T("Kind"), Value: target.GetKind()},
			{Name: w.T("Home chat"), Value: home},
		}),
		bare,
	)
}

// botsAct is what every part of the bots view acts through.
type botsAct struct {
	// app is the window, w the words it speaks, nav the way around it, run how the view works on the server, and link where it works
	app  *core.App
	w    *lang.Language
	nav  kit.Nav
	run  kit.Run
	link core.Link
	// copy puts text on the clipboard
	copy func(text string)
}

// botsUseAct returns what a bots view component acts through.
func botsUseAct(c *m.Ctx) botsAct {
	clip := m.UseClipboard(c)
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	return botsAct{app: app, w: w, nav: nav, run: run, link: link, copy: clip.Copy}
}

// botActions returns what the user can do with a roster row: talk to the bot or message it, read its messages, lift its pause,
// change its title, start its session fresh, or take it off the roster.
func (a botsAct) botActions(entry botsEntry, messages func()) []kit.Action {
	w := a.w
	if gone := entry.unreached; gone != nil {
		peer := gone.GetPeer()
		return []kit.Action{{Key: "enter", Title: w.T("peers"), Main: true, Run: func() { a.nav.Open("peers", peer) }}}
	}
	bot := entry.bot
	local := bot.GetProfile() != ""
	away := off(!local, w.T("Only a bot on this icebath takes that."))
	var acts []kit.Action
	if local {
		acts = append(acts,
			kit.Action{Key: "enter", Title: w.T("chat"), Main: true, Run: func() { a.chat(bot) }},
			kit.Action{Key: "m", Title: w.T("message"), Run: func() { a.message(bot, "") }},
		)
	} else {
		acts = append(acts, kit.Action{Key: "enter", Title: w.T("message"), Main: true, Run: func() { a.message(bot, "") }})
	}
	return append(acts,
		kit.Action{Key: "o", Title: w.T("messages"), Run: messages},
		kit.Action{Key: "space", Title: w.T("unpause"), Quiet: !botsPaused(bot),
			Off: cmp.Or(away, off(!botsPaused(bot), w.T("The bot is not paused."))), Run: func() { a.unpause(bot) }},
		kit.Action{Key: "r", Title: w.T("rename"), Off: away, Run: func() { a.title(bot, bot.GetTitle()) }},
		kit.Action{Key: "f", Title: w.T("start fresh"), Quiet: bot.GetChat() == nil,
			Off: cmp.Or(away, off(bot.GetChat() == nil, w.T("The bot has no session yet."))), Run: func() { a.fresh(bot) }},
		kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Off: away, Run: func() { a.remove(bot) }},
		kit.Action{Key: "c", Title: w.T("copy handle"), Run: func() { a.copy("@" + bot.GetHandle()) }},
	)
}

// messageActions returns what the user can do with a message list row: read it in full, wait for its reply, stop it,
// send it again, open the session it reached, or copy it. The row of older messages reads them.
func (a botsAct) messageActions(line botsLine, older func()) []kit.Action {
	w := a.w
	if line.older {
		return []kit.Action{{Key: "enter", Title: w.T("read older"), Main: true, Run: older}}
	}
	message := line.message
	id, status := message.GetId(), message.GetStatus()
	running := status == "queued" || status == "running"
	again := status == "failed" || status == "refused" || status == "cancelled"
	ended := off(!running, w.T("The message ended."))
	return []kit.Action{
		{Key: "enter", Title: w.T("read"), Main: true, Run: func() { a.read(id) }},
		{Key: "w", Title: w.T("wait"), Quiet: !running, Off: ended, Run: func() { a.wait(message) }},
		{Key: "x", Title: w.T("stop"), Danger: true, Quiet: !running, Off: ended, Run: func() { a.stop(message) }},
		{Key: "t", Title: w.T("send again"), Quiet: !again,
			Off: off(!again, w.T("Only a message that was not delivered goes again. One with an unknown outcome never does, since the bot may have acted.")),
			Run: func() { a.resend(message) }},
		{Key: "o", Title: w.T("session"),
			Off: off(message.GetSession() == "" || message.GetPeer() != "" || message.GetLink() != "", w.T("The message did not reach a session here.")),
			Run: func() { a.visit(message.GetTarget(), message.GetSession(), kit.OneLine(message.GetTo())) }},
		{Key: "c", Title: w.T("copy"), Run: func() { a.copy(cmp.Or(message.GetReply(), message.GetText())) }},
	}
}

// chat opens the session a local bot talks in, which the first use makes.
func (a botsAct) chat(bot *botsv1.Bot) {
	handle, name := bot.GetHandle(), botsName(bot)
	a.run.Do(a.w.T("Bots"), func(ctx context.Context, conn core.Conn) error {
		chat, err := botsService(conn).Chat(ctx, &botsv1.ChatRequest{Bot: handle})
		if err != nil {
			return err
		}
		a.visit(chat.GetProfile(), chat.GetSession(), name)
		return nil
	})
}

// visit shows the session in the conversation. A session in a different profile from this window asks first, then moves the window to
// that profile.
func (a botsAct) visit(profile, session, who string) {
	w := a.w
	if session == "" {
		return
	}
	if profile == "" || profile == a.app.Profile() {
		a.nav.Session(session)
		return
	}
	a.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Switch to the profile %s?", profile), Action: w.T("Switch and open"), Close: close,
			About: w.T("%s keeps its session in the profile %s. This window switches to that profile and opens the session.", who, profile),
			Run: func(ctx context.Context) error {
				if err := a.app.Switch(ctx, profile); err != nil {
					return err
				}
				a.nav.Session(session)
				return nil
			}})
	})
}

// message asks for a message to a bot, sends it, and waits for the reply when the user asks to.
func (a botsAct) message(bot *botsv1.Bot, text string) {
	w, handle, name := a.w, bot.GetHandle(), botsName(bot)
	a.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Message %s", name), Action: w.T("Send"), Close: close,
			About: w.T("The bot reads it as a message from you and answers when it can."),
			Fields: []kit.Field{
				{Key: "text", Label: w.T("Message"), Kind: kit.FieldLong, Value: text, Needed: true},
				{Key: "wait", Label: w.T("Wait here for the reply"), Kind: kit.FieldToggle, Value: "true"},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				id := strings.ReplaceAll(uuid.NewString(), "-", "")
				sent, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*botsv1.SendResponse, error) {
					return botsService(conn).Send(ctx, &botsv1.SendRequest{Bot: handle, Text: strings.TrimSpace(values["text"]), Id: id})
				})
				if err != nil {
					return err
				}
				if values["wait"] == "true" {
					a.wait(sent.GetMessage())
				}
				return nil
			}})
	})
}

// wait shows a message's delivery as it goes, and its reply once it ended.
func (a botsAct) wait(message *botsv1.Message) {
	w, id, to := a.w, message.GetId(), kit.OneLine(message.GetTo())
	a.nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: w.T("Waiting for %s", to), Close: close,
			Run: func(ctx context.Context, conn core.Conn, tell func(line string)) (string, error) {
				told := ""
				for {
					asked := time.Now()
					read, err := botsService(conn).Message(ctx, &botsv1.MessageRequest{Id: id, Wait: 600})
					if err != nil {
						return "", err
					}
					got := read.GetMessage()
					status := got.GetStatus()
					line := botsStatusWord(w, status)
					if state := got.GetState(); state != "" {
						line += "  ·  " + botsStateWord(w, state)
					}
					if line != told {
						told = line
						tell(line)
					}
					if _, running := botsMessageTone(status); running {
						// A server that answers before the wait ran out gets a moment before the next ask, so the asks never spin.
						select {
						case <-ctx.Done():
							return "", ctx.Err()
						case <-time.After(max(0, time.Second-time.Since(asked))):
						}
						continue
					}
					if reply := strings.TrimSpace(got.GetReply()); reply != "" {
						tell("")
						tell(kit.Clean(reply))
					}
					why := kit.OneLine(cmp.Or(got.GetReasonWords(), got.GetError(), got.GetReason()))
					switch status {
					case "settled":
						if got.GetSilent() {
							return w.T("The bot chose not to reply."), nil
						}
						return w.T("Answered."), nil
					case "cancelled":
						return cmp.Or(why, w.T("The message was stopped.")), nil
					}
					return "", botsFailed(cmp.Or(why, botsStatusWord(w, status)))
				}
			}})
	})
}

// botsFailed is a message delivery that ended without an answer, in the server's words.
type botsFailed string

// Error returns the server's words.
func (f botsFailed) Error() string {
	return string(f)
}

// read shows a message in full with its reply, read again from the server.
func (a botsAct) read(id string) {
	a.nav.Ask(func(close func()) m.Node { return botsRead(botsReadProps{id: id, close: close}) })
}

// botsReadProps are the inputs for the dialog that shows a message in full.
type botsReadProps struct {
	// id is the message's ID
	id string
	// close closes the dialog
	close func()
}

// botsRead shows a message in full, its reply and how its delivery ended.
var botsRead = m.Component(func(c *m.Ctx, p botsReadProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*botsv1.MessageResponse, error) {
		return botsService(conn).Message(ctx, &botsv1.MessageRequest{Id: p.id})
	}, nil, p.id)
	if !read.Ready {
		var body m.Node = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
		if read.Problem != "" {
			body = m.Text(read.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
		}
		return m.Dialog(m.DialogProps{Open: true, Title: w.T("Message"), Width: kit.DialogWidth(win.W, 60), OnClose: p.close}, body)
	}
	message := read.Value.GetMessage()
	tone, _ := botsMessageTone(message.GetStatus())
	var prose strings.Builder
	prose.WriteString("**" + w.T("Message") + "**\n\n" + strings.TrimSpace(message.GetText()) + "\n")
	switch {
	case strings.TrimSpace(message.GetReply()) != "":
		prose.WriteString("\n**" + w.T("Reply") + "**\n\n" + strings.TrimSpace(message.GetReply()) + "\n")
	case message.GetSilent():
		prose.WriteString("\n" + w.T("The bot chose not to reply.") + "\n")
	}
	if why := kit.OneLine(cmp.Or(message.GetReasonWords(), message.GetError(), message.GetReason())); why != "" {
		prose.WriteString("\n" + why + "\n")
	}
	return kit.Show(kit.ShowProps{Title: w.T("%s to %s, %s", kit.OneLine(message.GetFrom()), kit.OneLine(message.GetTo()),
		botsStatusWord(w, message.GetStatus())), Prose: prose.String(), Failed: tone == core.ToneError, Close: p.close})
})

// stop asks whether to stop a message that waits or runs, and stops it.
func (a botsAct) stop(message *botsv1.Message) {
	w, id := a.w, message.GetId()
	a.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop the message to %s?", kit.OneLine(message.GetTo())), Danger: true, Action: w.T("Stop"),
			Close: close, Detail: kit.OneLine(message.GetText()), About: w.T("The bot stops working on it, and no reply comes."),
			Run: func(context.Context) error {
				_, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*botsv1.StopResponse, error) {
					return botsService(conn).Stop(ctx, &botsv1.StopRequest{Id: id, RequestId: uuid.NewString()})
				})
				return err
			}})
	})
}

// resend sends a message that was not delivered again, under a new ID.
func (a botsAct) resend(message *botsv1.Message) {
	w, id := a.w, message.GetId()
	a.run.Do(w.T("Bots"), func(ctx context.Context, conn core.Conn) error {
		again, err := botsService(conn).Resend(ctx, &botsv1.ResendRequest{Id: id, RequestId: uuid.NewString()})
		if err == nil {
			a.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Bots"),
				Text: w.T("Sent again to %s, %s.", kit.OneLine(again.GetMessage().GetTo()), botsStatusWord(w, again.GetMessage().GetStatus()))})
		}
		return err
	})
}

// unpause lifts a local bot's loop guard pause, so messages from other bots reach it again at once.
func (a botsAct) unpause(bot *botsv1.Bot) {
	handle := bot.GetHandle()
	a.run.Do(a.w.T("Bots"), func(ctx context.Context, conn core.Conn) error {
		_, err := botsService(conn).Unpause(ctx, &botsv1.UnpauseRequest{Bot: handle})
		return err
	})
}

// add asks for a profile on this icebath to make a bot, with its title, and calls made with the new bot's handle.
func (a botsAct) add(others []string, profile, title string, made func(handle string)) {
	w := a.w
	options := make([]kit.Option, 0, len(others)+1)
	for _, other := range others {
		options = append(options, kit.Option{Value: other, Title: other})
	}
	if profile != "" && !slices.Contains(others, profile) {
		options = append(options, kit.Option{Value: profile, Title: profile})
	}
	first := profile
	if first == "" && len(options) > 0 {
		first = options[0].Value
	}
	a.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Add a bot"), Action: w.T("Add"), Close: close,
			About: w.T("A bot is a profile that other bots and people message by its handle."),
			Fields: []kit.Field{
				{Key: "profile", Label: w.T("Profile"), Kind: kit.FieldChoice, Options: options, Value: first, Needed: true},
				{Key: "title", Label: w.T("Title"), Value: title, Help: w.T("The name other bots and people see. Leave it out to use the profile name.")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				request := &botsv1.AddRequest{Name: values["profile"]}
				if given := strings.TrimSpace(values["title"]); given != "" {
					request.Title = &given
				}
				added, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*botsv1.AddResponse, error) {
					return botsService(conn).Add(ctx, request)
				})
				if err == nil && made != nil {
					made(added.GetBot().GetHandle())
				}
				return err
			}})
	})
}

// title asks for a local bot's title, and gives it.
func (a botsAct) title(bot *botsv1.Bot, value string) {
	w, profile, name := a.w, bot.GetProfile(), botsName(bot)
	a.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", name), Value: value, Action: w.T("Rename"), Close: close,
			About: w.T("Other bots and people see the bot by this title. Clear it to use the profile name."),
			Submit: func(_ context.Context, typed string) error {
				given := strings.TrimSpace(typed)
				_, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*botsv1.AddResponse, error) {
					return botsService(conn).Add(ctx, &botsv1.AddRequest{Name: profile, Title: &given})
				})
				return err
			}})
	})
}

// remove asks whether to take a local bot off the roster, and takes it off.
func (a botsAct) remove(bot *botsv1.Bot) {
	w, handle, name := a.w, bot.GetHandle(), botsName(bot)
	a.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Take %s off the roster?", name), Danger: true, Action: w.T("Remove"), Close: close,
			About: w.T("The profile and its session stay. Other bots can no longer message it."),
			Run: func(context.Context) error {
				_, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*botsv1.RemoveResponse, error) {
					return botsService(conn).Remove(ctx, &botsv1.RemoveRequest{Bot: handle, RequestId: uuid.NewString()})
				})
				return err
			}})
	})
}

// fresh asks whether to archive a local bot's session, and archives it, so the next message starts a new session.
func (a botsAct) fresh(bot *botsv1.Bot) {
	w, handle, name := a.w, bot.GetHandle(), botsName(bot)
	a.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Start %s fresh?", name), Action: w.T("Start fresh"), Close: close,
			About: w.T("Its session is archived, and its next message starts a new session."),
			Run: func(context.Context) error {
				done, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*botsv1.FreshResponse, error) {
					return botsService(conn).Fresh(ctx, &botsv1.FreshRequest{Bot: handle})
				})
				if err == nil && !done.GetExisted() {
					a.app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Bots"), Text: w.T("%s did not have a session yet.", name)})
				}
				return err
			}})
	})
}

// narrowBot asks which bot the list of messages narrows to, every bot here among the choices.
func (a botsAct) narrowBot(bots []*botsv1.Bot, current string, set func(string)) {
	w := a.w
	options := []kit.Option{{Value: "", Title: w.T("Every bot here")}}
	for _, bot := range bots {
		options = append(options, kit.Option{Value: bot.GetHandle(), Title: botsName(bot), About: "@" + bot.GetHandle(), Group: botsGroup(w, bot)})
	}
	a.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Narrow the messages to a bot"), Options: options, Current: current, Custom: true, Close: close,
			Submit: func(_ context.Context, value string) error {
				set(strings.TrimPrefix(strings.TrimSpace(value), "@"))
				return nil
			}})
	})
}

// narrowStatus asks which delivery states the message list narrows to, where picking no state lists every state.
func (a botsAct) narrowStatus(current []string, set func(string)) {
	w := a.w
	options := make([]kit.Option, 0, len(botsStatuses))
	for _, status := range botsStatuses {
		options = append(options, kit.Option{Value: status, Title: botsStatusWord(w, status)})
	}
	a.nav.Ask(func(close func()) m.Node {
		return kit.Many(kit.ManyProps{Title: w.T("Narrow the messages to some states"), About: w.T("Pick none to list messages in every state."),
			Options: options, Chosen: current, Action: w.T("Show"), Close: close,
			Submit: func(_ context.Context, values []string) error {
				set(strings.Join(values, ","))
				return nil
			}})
	})
}

// command asks for a /bots command, runs it and shows what it says.
func (a botsAct) command() {
	w := a.w
	a.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Run a bots command"), About: w.T("Runs a /bots command and shows what it says."),
			Hint: w.T("deliveries @bot"), Action: w.As("verb", "Run"), Close: close,
			Submit: func(_ context.Context, typed string) error {
				words := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(typed), "/bots"))
				said, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*botsv1.CommandResponse, error) {
					return botsService(conn).Command(ctx, &botsv1.CommandRequest{Words: words, Session: a.app.Shown.Get().ID, RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				if output := strings.TrimSpace(said.GetOutput()); output != "" {
					a.nav.Ask(func(close func()) m.Node {
						return kit.Show(kit.ShowProps{Title: strings.TrimSpace("/bots " + words), Prose: output, Failed: !said.GetOk(), Close: close})
					})
				}
				return nil
			}})
	})
}

// send asks for a message to a chat the chat apps reach and sends it, with files on this computer along when the server runs here.
// An empty target asks for the address too.
func (a botsAct) send(target string) {
	w := a.w
	here := a.link.Reach.Local || a.link.Reach.Server == ""
	var fields []kit.Field
	if target == "" {
		fields = append(fields, kit.Field{Key: "target", Label: w.T("Address"), Hint: "app:chat", Needed: true,
			Help: w.T("An app name alone sends to its home chat. A chat ID after a colon reaches that chat, and a thread ID after another " +
				"colon reaches the thread.")})
	}
	fields = append(fields,
		kit.Field{Key: "subject", Label: w.T("Heading"), Help: w.T("A first line above the message, such as an alert title.")},
		kit.Field{Key: "message", Label: w.T("Message"), Kind: kit.FieldLong, Needed: true, Help: w.T("Markdown works here.")},
		kit.Field{Key: "mentions", Label: w.T("Mentions"),
			Help: w.T("People to mention, separated by commas, in the form the chat app uses. A chat app that cannot mention people refuses them.")},
	)
	if here {
		fields = append(fields, kit.Field{Key: "files", Label: w.T("Files"), Kind: kit.FieldLong, Hint: "~/report.pdf",
			Help: w.T("Paths on this computer, one on each line. Each file goes along with the message.")})
	}
	title := w.T("Send to a chat")
	if target != "" {
		title = w.T("Send to %s", target)
	}
	a.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, Action: w.T("Send"), Close: close, Fields: fields,
			Submit: func(_ context.Context, values map[string]string) error {
				to := cmp.Or(strings.TrimSpace(values["target"]), target)
				text := strings.TrimRight(values["message"], "\n")
				for _, line := range strings.Split(values["files"], "\n") {
					if path := strings.TrimSpace(line); path != "" {
						text += "\nMEDIA:" + botsPath(path, a.app.Folder)
					}
				}
				var mentions []string
				for _, part := range strings.Split(values["mentions"], ",") {
					if named := strings.TrimSpace(part); named != "" {
						mentions = append(mentions, named)
					}
				}
				sent, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*messagingv1.SendResponse, error) {
					return messagingv1connect.NewMessagingServiceClient(conn).Send(ctx, &messagingv1.SendRequest{Target: to, Message: text,
						Subject: strings.TrimSpace(values["subject"]), Mentions: mentions, RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				said, tone := w.T("Sent to %s.", cmp.Or(sent.GetTarget(), to)), core.ToneGood
				if sent.GetHome() {
					said = w.T("Sent to the home chat, %s.", cmp.Or(sent.GetTarget(), to))
				}
				if dropped := sent.GetDropped(); len(dropped) > 0 {
					said, tone = said+" "+strings.Join(dropped, " "), core.ToneWarn
				}
				a.app.Notify(core.Note{Tone: tone, Title: w.T("Chats"), Text: said})
				return nil
			}})
	})
}

// react asks for a reaction to a message in a chat, and adds it or takes it away.
func (a botsAct) react(target string) {
	w := a.w
	a.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("React in %s", target), Action: w.T("React"), Close: close,
			Fields: []kit.Field{
				{Key: "emoji", Label: w.T("Reaction"), Hint: w.T("thumbsup"), Needed: true,
					Help: w.T("An emoji, or the name some chat apps give it.")},
				{Key: "message", Label: w.T("Message ID"), Help: w.T("Leave it out to react to the newest message someone wrote in the chat.")},
				{Key: "remove", Label: w.T("Take the reaction away"), Kind: kit.FieldToggle, Value: "false"},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				remove := values["remove"] == "true"
				done, err := core.Call(a.app, func(ctx context.Context, conn core.Conn) (*messagingv1.ReactResponse, error) {
					return messagingv1connect.NewMessagingServiceClient(conn).React(ctx, &messagingv1.ReactRequest{Target: target,
						MessageId: strings.TrimSpace(values["message"]), Emoji: strings.TrimSpace(values["emoji"]), Remove: remove,
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				said := w.T("Reacted to message %s in %s.", done.GetMessageId(), cmp.Or(done.GetTarget(), target))
				if remove {
					said = w.T("Took the reaction away from message %s in %s.", done.GetMessageId(), cmp.Or(done.GetTarget(), target))
				}
				a.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Chats"), Text: said})
				return nil
			}})
	})
}

// botsPath returns path whole on this computer: with "~" taken as the home folder, and joined to folder when it is relative.
func botsPath(path, folder string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, strings.TrimPrefix(path, "~"))
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(folder, path)
	}
	return filepath.Clean(path)
}
