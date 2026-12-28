package bots

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// directory remembers the exact profiles and handles for bots on other connections, collected from the lists this program sends to the
// server and from the messages it takes. The roster shortens each handle as far as it stays unambiguous here, so it can differ from
// the bot's remote profile and handle. The server needs both whenever the list is replaced.
type directory struct {
	mu   sync.Mutex
	seen []*botsv1.Agent
}

// remember stores the exact profiles and handles for bots, replacing older entries.
func (d *directory) remember(agents ...*botsv1.Agent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range agents {
		d.seen = slices.DeleteFunc(d.seen, func(old *botsv1.Agent) bool {
			return strings.EqualFold(old.GetConnection(), a.GetConnection()) && strings.EqualFold(old.GetHandle(), a.GetHandle())
		})
		d.seen = append(d.seen, a)
	}
}

// agentOf converts a roster bot into the form the server accepts in a list. Exact is false when the remote profile and handle are only
// guesses from the roster.
func (d *directory) agentOf(b *botsv1.Bot) (agent *botsv1.Agent, exact bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	agent = &botsv1.Agent{
		Connection: b.GetLink(), ConnectionLabel: b.GetLinkLabel(), Title: b.GetTitle(), Description: b.GetDescription(), Online: b.Online,
	}
	name := strings.TrimSuffix(b.GetHandle(), "@"+b.GetLink())
	for _, old := range d.seen {
		if strings.EqualFold(old.GetConnection(), b.GetLink()) &&
			(strings.EqualFold(old.GetHandle(), name) || old.GetTitle() != "" && old.GetTitle() == b.GetTitle()) {
			agent.Profile, agent.Handle = old.GetProfile(), old.GetHandle()
			return agent, true
		}
	}
	agent.Profile, agent.Handle = profileOf(name), name
	return agent, false
}

// profileOf guesses a bot's profile from its handle. The default profile's bot is @icebath everywhere.
func profileOf(name string) string {
	if strings.EqualFold(name, "icebath") {
		return "default"
	}
	return name
}

// relayed is a bot on another connection.
type relayed struct {
	*botsv1.Agent
	bot   *botsv1.Bot // The bot's roster entry
	exact bool        // The profile and the handle are known, not guessed
}

// relayProps are the props for relayTab.
type relayProps struct {
	roster *botsv1.RosterResponse
	known  *directory
}

// relayTab lets this client carry messages between this icebath and others. It shows how many messages are waiting, the taken messages
// that need an answer, and the bots on other connections. It can also bring in a message from another icebath.
var relayTab = component.New(func(c *state.Ctx, props relayProps) element.Node {
	env := kit.Use(c)
	counts := kit.UseFollow(c, func(ctx context.Context, each func(*botsv1.OutboxResponse)) *icebath.Follower {
		return env.Client.FollowOutbox(ctx, &botsv1.OutboxRequest{}, each, icebath.FollowOptions{}).Follower
	})
	auto, setAuto := state.UseState(c, false)
	taken, setTaken := state.UseState(c, []*botsv1.Envelope(nil))
	drain := func(ctx context.Context) error {
		answer, err := service(env).Drain(ctx, &botsv1.DrainRequest{})
		if err != nil {
			return err
		}
		for _, e := range answer.GetEnvelopes() {
			if e.GetTargetProfile() != "" {
				props.known.remember(&botsv1.Agent{
					Connection: e.GetTargetConnection(), Profile: e.GetTargetProfile(), Handle: e.GetTargetHandle(),
				})
			}
		}
		setTaken(answer.GetEnvelopes())
		return nil
	}
	now := counts.Value
	pending, claimed := now.GetPending(), now.GetClaimed()
	state.UseEffect(c, func() state.Cleanup {
		switch {
		case now == nil:
		case pending == 0 && claimed == 0:
			setTaken(nil)
		case pending == 0 || auto:
			// If nothing is pending, this only reloads the messages taken earlier. Otherwise it takes the new messages, because the
			// switch is on.
			env.Go(kit.T("Take waiting messages"), drain)
		}
		return nil
	}, state.On(now, auto))

	var agents []relayed
	for _, b := range props.roster.GetBots() {
		if b.GetLink() != "" {
			agent, exact := props.known.agentOf(b)
			agents = append(agents, relayed{Agent: agent, bot: b, exact: exact})
		}
	}
	standing, tone := kit.T("No messages are waiting for another connection."), style.Success
	if pending > 0 || claimed > 0 {
		tone = style.Warning
		var said []string
		if pending > 0 {
			said = append(said, kit.N(pending, "%d message is waiting to be taken.", "%d messages are waiting to be taken.", pending))
		}
		if claimed > 0 {
			said = append(said, kit.N(claimed, "%d message was taken and has no answer.", "%d messages were taken and have no answer.", claimed))
		}
		if n := now.GetStopping(); n > 0 {
			said = append(said, kit.N(n, "%d has a stop request from its sender.", "%d have stop requests from their senders.", n))
		}
		standing = strings.Join(said, " ")
	}
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("Bots here can message bots on other icebaths. A relay carries each message there and brings back the answer."),
		Actions: []kit.Action{
			{Label: kit.T("Take waiting messages"), Key: "t", Primary: pending > 0, Disabled: pending == 0, Run: drain},
			{Label: kit.T("Bring in a message"), Key: "i", Do: func() { deliver(env, props.roster) }},
			{Label: kit.T("Add a bot elsewhere"), Key: "a", Do: func() { edit(env, props.known, agents, -1) }},
		},
	},
		kit.Load(counts, func(*botsv1.OutboxResponse) element.Node {
			return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
				component.Col(component.Props{FlexShrink: style.Off},
					kit.Toned(standing, tone),
					component.Switch(component.ToggleProps{Field: component.Field[bool]{
						Props: component.Props{Label: kit.T("Take new messages automatically while this tab is open")}, Value: state.Bind(auto, setAuto),
					}})),
				envelopes(taken),
				kit.Section(kit.T("Bots on other connections"), kit.Table(kit.TableProps[relayed]{
					Label: kit.T("Bots on other connections"), Group: kit.T("Bot on another connection"), Items: agents, Rows: 5,
					Key:    func(r relayed) string { return r.GetConnection() + "/" + r.bot.GetHandle() },
					Empty:  kit.T("The relay does not reach any bots yet. Add a bot so that bots here can message it."),
					OnOpen: func(r relayed) { openBot(env, r.bot.GetHandle(), r.bot.GetName(), false) },
					Columns: []kit.Column[relayed]{
						{Title: kit.T("Bot"), Width: style.Fr(1), Text: func(r relayed) string { return r.bot.GetName() }},
						{Title: kit.T("Handle here"), Width: style.Fr(1), Quiet: true, Text: func(r relayed) string { return handle(r.bot.GetHandle()) }},
						{Title: kit.T("Connection"), Width: style.Fr(1), Text: func(r relayed) string { return placeOf(r.bot) }},
						{Title: kit.T("State"), Width: 10,
							Text: func(r relayed) string { said, _ := stateOf(r.bot); return said },
							Tone: func(r relayed) style.Tone { _, tone := stateOf(r.bot); return tone }},
					},
					Actions: func(r relayed) []kit.Action {
						i := slices.IndexFunc(agents, func(a relayed) bool { return a.bot == r.bot })
						return []kit.Action{
							{Label: kit.T("Change"), Key: "e", Do: func() { edit(env, props.known, agents, i) }},
							{
								Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
								Confirm: kit.T("Remove %s from the list? Bots here will not be able to message it.", handle(r.bot.GetHandle())),
								Run: func(ctx context.Context) error {
									return replace(ctx, env, props.known, slices.Delete(plain(agents), i, i+1))
								},
							},
						}
					},
				})),
			)
		}),
	)
})

// envelopes lists the taken messages that have no answer yet.
var envelopes = component.New(func(c *state.Ctx, all []*botsv1.Envelope) element.Node {
	env := kit.Use(c)
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{Style: kit.Fill},
		kit.Strong(kit.T("Taken but not answered")),
		kit.Table(kit.TableProps[*botsv1.Envelope]{
			Label: kit.T("Taken messages"), Group: kit.T("Taken message"), Items: all, Key: (*botsv1.Envelope).GetId, NoSort: true,
			OnOpen: func(e *botsv1.Envelope) { env.Push(kit.T("Taken message"), envelope(e)) },
			Columns: []kit.Column[*botsv1.Envelope]{
				{Title: kit.T("Sent"), Width: 15, Quiet: true, Text: func(e *botsv1.Envelope) string { return kit.Short(at(e.GetCreated())) }},
				{Title: kit.T("From"), Width: 12, Text: func(e *botsv1.Envelope) string { return handle(e.GetFromHandle()) }},
				{Title: kit.T("To"), Width: style.Fr(2), Text: targetOf},
				{Title: kit.T("Stop"), Width: 6, Tone: func(*botsv1.Envelope) style.Tone { return style.Warning }, Text: func(e *botsv1.Envelope) string {
					if e.GetStop() != "" {
						return kit.T("Yes")
					}
					return ""
				}},
				{Title: kit.T("Message"), Width: style.Fr(3), Text: (*botsv1.Envelope).GetMessage},
			},
			Actions: func(e *botsv1.Envelope) []kit.Action { return answers(env, e, nil) },
		}))
})

// targetOf returns the full handle for a taken message's target bot.
func targetOf(e *botsv1.Envelope) string {
	return handle(e.GetTargetHandle()) + "@" + e.GetTargetConnection()
}

// answers returns the actions that record a taken message's outcome. They call done afterwards, unless it is nil.
func answers(env *kit.Env, e *botsv1.Envelope, done func()) []kit.Action {
	send := func(ctx context.Context, m proto.Message) error {
		answer, err := service(env).Reply(ctx, m.(*botsv1.ReplyRequest))
		if err != nil {
			return err
		}
		said, tone := statusOf(answer.GetMessage())
		env.Notify(tone, kit.T("The answer was recorded"), said+".")
		if done != nil {
			done()
		}
		return nil
	}
	return []kit.Action{
		{Label: kit.T("Enter reply"), Key: "g", Primary: true, Do: func() {
			env.Ask(kit.T("Reply from %s", targetOf(e)), kit.FormProps{
				Message: &botsv1.ReplyRequest{Id: e.GetId()}, Only: []string{"reply"}, Lines: []string{"reply"}, Yes: kit.T("Record"),
				Hints: map[string]string{"reply": kit.T("The bot's answer. Leave it empty if the bot had nothing to say.")}, OnSubmit: send,
			})
		}},
		{Label: kit.T("Report a problem"), Key: "p", Do: func() {
			env.Ask(kit.T("Problem with %s", targetOf(e)), kit.FormProps{
				Message: &botsv1.ReplyRequest{Id: e.GetId(), Reason: "runtime_unavailable"}, Only: []string{"error", "reason"}, Yes: kit.T("Record"),
				Labels: map[string]string{"error": kit.T("What happened"), "reason": kit.T("Kind of problem")},
				Hints: map[string]string{
					"error":  kit.T("The sender will see this."),
					"reason": kit.T("This determines whether the sender can send the message again."),
				},
				Choices: map[string][]kit.Choice{"reason": problems()}, OnSubmit: send,
			})
		}},
		{Label: kit.T("Mark as stopped"), Key: "x", Tone: style.Warning, Hidden: e.GetStop() == "", Run: func(ctx context.Context) error {
			return send(ctx, &botsv1.ReplyRequest{Id: e.GetId(), Reason: "stopped"})
		}},
	}
}

// problems returns the reasons the server accepts for an unanswered message. The message can be sent again after any reason in the first
// group.
func problems() []kit.Choice {
	safe, unsure, bad := kit.T("It never arrived"), kit.T("It may have arrived"), kit.T("It arrived")
	return []kit.Choice{
		{Group: safe, Value: "runtime_unavailable", Label: kit.T("The connection could not run the bot")},
		{Group: safe, Value: "runtime_offline", Label: kit.T("The bot is offline")},
		{Group: safe, Value: "target_busy", Label: kit.T("The bot stayed busy")},
		{Group: safe, Value: "queued_expired", Label: kit.T("The message expired")},
		{Group: safe, Value: "no_bot", Label: kit.T("The profile is not a bot")},
		{Group: safe, Value: "unknown_profile", Label: kit.T("The profile does not exist")},
		{Group: safe, Value: "loop_guard", Label: kit.T("The loop guard blocked it")},
		{Group: safe, Value: "invalid_params", Label: kit.T("The connection rejected it as invalid")},
		{Group: unsure, Value: reasonUnknown, Label: kit.T("The outcome is unknown")},
		{Group: unsure, Value: "delivery_timeout", Label: kit.T("The answer never came")},
		{Group: unsure, Value: "cut_off", Label: kit.T("The reply was cut off")},
		{Group: bad, Value: "stopped", Label: kit.T("It was stopped")},
		{Group: bad, Value: "unknown", Label: kit.T("The reply failed")},
	}
}

// envelope is a taken message's page. It shows the details a relay needs to deliver the message to its bot.
var envelope = component.New(func(c *state.Ctx, e *botsv1.Envelope) element.Node {
	env := kit.Use(c)
	actions := append(answers(env, e, func() { env.Back() }),
		kit.Action{Label: kit.T("Copy message"), Key: "y", Do: func() { env.Copy(e.GetMessage()) }},
		kit.Action{Label: kit.T("Copy all as JSON"), Key: "j", Do: func() {
			env.Copy(protojson.MarshalOptions{Multiline: true, UseProtoNames: true}.Format(e))
		}})
	var stopped element.Node
	if e.GetStop() != "" {
		stopped = kit.Banner(style.Warning, kit.T("The sender asked to stop this message: %s", e.GetStop()))
	}
	expects := kit.T("Yes")
	if e.GetQuiet() {
		expects = kit.T("No")
	}
	return kit.Body(kit.BodyProps{
		Scroll: true, Actions: actions, Group: kit.T("Taken message"),
		About: kit.T("Deliver this message to its bot, for example with \"Bring in a message\" on the other icebath. Then enter the reply here."),
	},
		stopped,
		kit.Facts(
			kit.Fact{Label: kit.T("From"), Value: sum(e.GetFromName(), handle(e.GetFromHandle()))},
			kit.Fact{Label: kit.T("To"), Value: targetOf(e)},
			kit.Fact{Label: kit.T("Remote profile"), Value: e.GetTargetProfile()},
			kit.Fact{Label: kit.T("Message ID"), Value: e.GetId()},
			kit.Fact{Label: kit.T("Sent"), Value: kit.When(at(e.GetCreated()))},
			kit.Fact{Label: kit.T("Expects a reply"), Value: expects},
			kit.Fact{Label: kit.T("Exchange so far"), Value: kit.N(e.GetHops(), "%d step", "%d steps", e.GetHops())},
		),
		kit.Section(kit.T("Message"), component.Selectable(component.SelectableProps{}, component.Text(e.GetMessage()))))
})

// deliver asks for a message from a bot on another connection, delivers it to a bot here, and opens the message's page.
func deliver(env *kit.Env, now *botsv1.RosterResponse) {
	var here []kit.Choice
	for _, b := range now.GetBots() {
		if !remote(b) {
			here = append(here, kit.Choice{Value: b.GetHandle(), Label: b.GetName(), About: handle(b.GetHandle())})
		}
	}
	if len(here) == 0 {
		env.Notify(style.Neutral, kit.T("There are no bots here yet"), kit.T("Add a bot first, then bring in the message."))
		return
	}
	env.Ask(kit.T("Bring in a message"), kit.FormProps{
		Message: &botsv1.DeliverRequest{Id: newID(), Bot: here[0].Value}, Yes: kit.T("Deliver"), Lines: []string{"text"},
		Choices: map[string][]kit.Choice{"bot": here},
		Labels: map[string]string{
			"id": kit.T("Message ID"), "bot": kit.T("To the bot"), "text": kit.T("Message"), "from_handle": kit.T("Sender's handle"),
			"from_name": kit.T("Sender's name"), "from_connection": kit.T("Sender's connection"),
			"hops": kit.T("Exchange steps so far"), "wait": kit.T("Seconds to wait for the reply"),
		},
		Hints: map[string]string{
			"id": kit.T("The message's ID on the other icebath. The bot gets each ID only once."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := service(env).Deliver(ctx, m.(*botsv1.DeliverRequest))
			if err != nil {
				return err
			}
			if answer.GetExisted() {
				env.Notify(style.Neutral, kit.T("The bot already has this message"), "")
			}
			openMessage(env, answer.GetMessage().GetId())
			return nil
		},
	})
}

// plain returns the bots in the form the server accepts.
func plain(all []relayed) []*botsv1.Agent {
	out := make([]*botsv1.Agent, len(all))
	for i, a := range all {
		out[i] = a.Agent
	}
	return out
}

// edit shows a form for the bot at index i, or for a new bot if i is negative, and sends the whole updated list to the server.
func edit(env *kit.Env, known *directory, all []relayed, i int) {
	title, agent := kit.T("Add a bot elsewhere"), &botsv1.Agent{}
	hint := kit.T("The bot's profile on the other icebath.")
	if i >= 0 {
		title, agent = kit.T("Change %s", handle(all[i].bot.GetHandle())), all[i].Agent
		if !all[i].exact {
			hint = kit.T("The roster does not include the profile. This is a guess from the handle, so check it.")
		}
	}
	env.Ask(title, kit.FormProps{
		Message: agent, Profile: true, Yes: kit.T("Save"),
		Labels: map[string]string{
			"profile": kit.T("Remote profile"), "handle": kit.T("Remote handle"), "connection": kit.T("Connection ID"),
			"connection_label": kit.T("Connection name"), "online": kit.T("Online"),
		},
		Hints: map[string]string{
			"profile": hint, "handle": kit.T("If you leave it empty, the bot uses its profile name."),
			"connection":       kit.T("A short name for the other icebath. Use letters, digits, _ and -."),
			"connection_label": kit.T("A display name for that icebath."), "title": kit.T("A display name for the bot. It is optional."),
			"description": kit.T("The bot's strengths. The bots here read this description."),
			"online":      kit.T("Messages to an offline bot are refused immediately. Leave this unset if you do not know."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			next := plain(all)
			if i >= 0 {
				next[i] = m.(*botsv1.Agent)
			} else {
				next = append(next, m.(*botsv1.Agent))
			}
			return replace(ctx, env, known, next)
		},
	})
}

// linkable reports whether the server accepts name as a profile, handle or connection name.
func linkable(name string) bool {
	if name == "" || len(name) > 64 || name[0] == '_' || name[0] == '-' {
		return false
	}
	return !strings.ContainsFunc(name, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-'
	})
}

// replace replaces the server's list of bots on other connections. The server silently skips bots with invalid names, so replace checks
// every name first.
func replace(ctx context.Context, env *kit.Env, known *directory, all []*botsv1.Agent) error {
	seen := map[string]bool{}
	for _, a := range all {
		a.Profile, a.Connection = strings.TrimSpace(a.GetProfile()), strings.TrimSpace(a.GetConnection())
		a.Handle = strings.TrimPrefix(strings.TrimSpace(a.GetHandle()), "@")
		if a.Handle == "" {
			a.Handle = a.Profile
			if a.Profile == "default" {
				a.Handle = "icebath"
			}
		}
		if !linkable(a.GetProfile()) || !linkable(a.GetHandle()) || !linkable(a.GetConnection()) {
			return errors.New(kit.T("The profile, handle and connection each need a name with up to 64 letters, digits, _ and -."))
		}
		key := strings.ToLower(a.GetConnection() + "/" + a.GetProfile())
		if seen[key] {
			return errors.New(kit.T("The list already has the profile %s on the connection %s.", a.GetProfile(), a.GetConnection()))
		}
		seen[key] = true
	}
	answer, err := service(env).Sync(ctx, &botsv1.SyncRequest{Agents: all})
	if err != nil {
		return err
	}
	known.remember(all...)
	env.Done(kit.N(answer.GetCount(), "The relay reaches %d bot", "The relay reaches %d bots", answer.GetCount()))
	return nil
}
