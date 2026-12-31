package messaging

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// chat is a chat of a chat app the agent knows.
type chat struct {
	*gatewayv1.Chat
	app, title, section string
	on                  bool // The app is connected.
}

func (c chat) key() string { return c.app + ":" + c.GetAddress() }

func (c chat) called() string { return flat(cmp.Or(c.GetTitle(), c.GetAddress())) }

// kinds are the server's words for a kind of chat, as a person says them.
var kinds = map[string]string{"dm": "direct chat", "group": "group", "channel": "channel"}

// known is what the page lists: the chats of every app that is on, and why those of an app could not be read.
type known struct {
	chats    []chat
	problems []string
}

// silences are how long the agent keeps quiet in a chat. Zero lasts until it is ended.
var silences = []struct {
	label string
	span  time.Duration
}{{"For an hour", time.Hour}, {"For a day", 24 * time.Hour}, {"For a week", 7 * 24 * time.Hour}, {"Until I end it", 0}}

type muting struct {
	app, chat string
	off       bool
	span      time.Duration
}

// home is a chat that becomes the home chat of its app, or the end of there being one when chat is empty.
type home struct{ section, title, chat string }

// appChats lists the chats of the chat apps: which the agent answers in, where results go, and the conversation each one is.
var appChats = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	nav, here, words := state.Use(c, shell.Current), state.Use(c, ui.Here), link.Words(c)
	links := useGateway(c)
	now, _ := links.Value()
	muted, mute := state.UseState[*chat](c, nil)
	writes, write := state.UseState[*chat](c, nil)
	brings, bring := state.UseState[*chat](c, nil)
	only, narrow := state.UseState(c, "")
	shell.UseVisit(c, v, func(v shell.Visit) {
		verb, app, _ := strings.Cut(v.Argument, " ")
		if verb == "chats" {
			narrow(app)
		}
	})

	var apps []chat // The apps that are on, without a chat.
	for _, app := range now.GetApps() {
		if app.GetState() != gatewayv1.State_STATE_OFF {
			apps = append(apps, chat{app: app.GetName(), title: app.GetTitle(), section: app.GetSection(), on: app.GetState() == gatewayv1.State_STATE_CONNECTED})
		}
	}
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (known, error) {
		var all known
		for _, app := range apps {
			got, err := gatewayv1connect.NewGatewayServiceClient(conn).Chats(ctx, &gatewayv1.ChatsRequest{App: app.app})
			if err != nil {
				all.problems = append(all.problems, "The chats of "+app.title+" could not be read. "+link.Sentence(err))
				continue
			}
			for _, one := range got.GetChats() {
				app.Chat = one
				all.chats = append(all.chats, app)
			}
		}
		return all, nil
	}, fmt.Sprint(apps)).On(c, "platforms")
	state.UseInterval(c, 4*often, list.Reload)

	quiet := link.Do(c, link.Act[muting]{Name: "Change where the agent answers", Done: func(muting, link.Outcome) { mute(nil); list.Reload() },
		Call: func(ctx context.Context, conn link.Conn, m muting) (link.Outcome, error) {
			done, err := gatewayv1connect.NewGatewayServiceClient(conn).Mute(ctx, &gatewayv1.MuteRequest{App: m.app, Chat: m.chat, Off: m.off, Duration: durationpb.New(m.span)})
			return link.Did(done.GetMessage()), err
		}})
	settle := link.Do(c, link.Act[home]{Name: "Change the home chat", Done: func(home, link.Outcome) { list.Reload() }, Call: func(ctx context.Context, conn link.Conn, h home) (link.Outcome, error) {
		service := configv1connect.NewConfigServiceClient(conn)
		all, err := service.List(ctx, &configv1.ListRequest{})
		if err != nil {
			return link.Outcome{}, err
		}
		// The home chat is the one setting of an app that picks a single chat.
		at := slices.IndexFunc(all.GetSettings(), func(x *configv1.Setting) bool {
			return x.GetSection() == h.section && x.GetPicker().GetKind() == "chat" && !x.GetPicker().GetMulti() && !x.GetInternal()
		})
		if at < 0 {
			return link.Outcome{Tone: link.Broke, Said: h.title + " has no home chat."}, nil
		}
		value, err := icebath.EncodeValue(h.chat)
		if err != nil {
			return link.Outcome{}, err
		}
		done, err := service.Set(ctx, &configv1.SetRequest{Key: all.GetSettings()[at].GetKey(), Value: value, Consented: link.Consented(ctx)})
		said := "Results of jobs and notices go there from now on."
		if h.chat == "" {
			said = h.title + " has no home chat any more."
		}
		return link.Did(cmp.Or(done.GetNote(), said)), err
	}})
	open := link.Do(c, link.Act[chat]{Name: "Open the conversation", Call: func(ctx context.Context, conn link.Conn, at chat) (link.Outcome, error) {
		id, thread, _ := strings.Cut(at.GetAddress(), ":")
		found, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Source: at.app, Limit: 200}})
		if err != nil {
			return link.Outcome{}, err
		}
		for _, s := range found.GetSessions() {
			if peer := s.GetPeer(); peer.GetChatId() == at.GetAddress() || peer.GetChatId() == id && peer.GetThreadId() == thread {
				if !nav.Chat(s.GetProfile(), s.GetId()) {
					return link.Outcome{Tone: link.Note, Said: "This window has no page for conversations."}, nil
				}
				return link.Outcome{}, nil
			}
		}
		return link.Outcome{Tone: link.Note, Said: "Nobody and the agent have talked there yet, so there is no conversation to open."}, nil
	}})

	commands := func(at chat) []ui.Command {
		all := []ui.Command{ui.Do("Open the conversation", "o", open, at)}
		if at.GetMuted() {
			all = append(all, ui.Do("Answer there again", "m", quiet, muting{at.app, at.GetAddress(), true, 0}))
		} else {
			all = append(all, ui.Can("Mute", "m", func() { mute(&at) }))
		}
		if at.on {
			all = append(all, ui.Can("Send a message", "w", func() { write(&at) }))
		}
		if at.GetHome() {
			if at.on {
				all = append(all, ui.Can("Go on with a conversation there", "b", func() { bring(&at) }))
			}
			return append(all, ui.Do("Not the home chat", "h", settle, home{at.section, at.title, ""}))
		}
		return append(all, ui.Do("Make it the home chat", "h", settle, home{at.section, at.title, at.GetAddress()}))
	}
	body := ui.Show(links, func(*gatewayv1.ListResponse) element.Node {
		return ui.Show(list, func(all known) element.Node {
			chats := all.chats
			var page []ui.Command
			var trouble []element.Node
			for _, problem := range all.problems {
				trouble = append(trouble, ui.Status(ui.Attention, problem))
			}
			if only != "" {
				chats = slices.DeleteFunc(slices.Clone(chats), func(at chat) bool { return at.app != only })
				page = append(page, ui.Can("Show every app", "a", func() { here.Come(); narrow("") }))
			}
			why, fill := "A chat shows here once somebody wrote to the agent there.", ui.Can("Chat apps", "g", func() { nav.Open("chatapps", only) })
			if len(apps) == 0 {
				why = "No chat app is on, so the agent is in no chat."
			}
			return component.Col(ui.Filling(component.Props{Gap: 1}), element.Fragment(trouble...), ui.Buttons(false, page...), ui.Browse(ui.Browser[chat]{Label: "Chats in apps", Items: chats, Key: chat.key, Commands: commands, Page: page,
				Group: func(at chat) string { return at.title }, Text: func(at chat) string { return at.key() },
				Row: func(at chat) ui.Row {
					row := ui.Row{State: ui.Good, Name: at.called(), About: cmp.Or(kinds[at.GetKind()], at.GetKind()), Status: "answers"}
					switch {
					case at.GetMuted():
						row.State, row.Status = ui.Off, "muted"
					case !at.on:
						row.State, row.Status = ui.Off, "not connected"
					}
					if at.GetHome() {
						row.About += ", home chat"
					}
					return row
				},
				Detail: func(at chat) element.Node {
					what := "The agent answers here."
					if at.GetMuted() {
						if what = "What people write here gets no answer until you end the silence. Slash commands still work."; at.GetMutedUntil() != nil {
							what = "What people write here gets no answer until " + when(words, at.GetMutedUntil()) + ". Slash commands still work."
						}
					}
					results := ""
					if at.GetHome() {
						results = "Results of jobs and notices go here"
					}
					return column(component.Text(what, ui.Prose), facts(ui.Fact{Label: "Chat app", Value: at.title}, ui.Fact{Label: "Kind", Value: cmp.Or(kinds[at.GetKind()], at.GetKind())},
						ui.Fact{Label: "Address", Value: clean(at.GetAddress())}, ui.Fact{Label: "Home chat", Value: results}))
				},
				Empty: nothing("No chats", why, fill)}))
		})
	})
	var dialog element.Node
	switch {
	case muted != nil:
		dialog = box("Mute "+muted.called()+"?", func() { mute(nil) }, lengths(lengthsProps{*muted, quiet, func() { mute(nil) }}))
	case writes != nil:
		dialog = message(messageProps{app: writes.app, title: writes.title, to: writes.key(), shut: func() { write(nil) }})
	case brings != nil:
		dialog = box("Go on with a conversation in "+brings.title, func() { bring(nil) }, handing(handingProps{*brings, func() { bring(nil) }}))
	}
	return element.Fragment(body, dialog)
})

type lengthsProps struct {
	chat
	quiet link.Doing[muting, struct{}]
	shut  func()
}

// lengths asks for how long a chat is muted.
var lengths = component.New(func(c *state.Ctx, p lengthsProps) element.Node {
	all := make([]ui.Command, len(silences), len(silences)+1)
	for i, s := range silences {
		all[i] = ui.Do(s.label, "", p.quiet, muting{p.app, p.GetAddress(), false, s.span})
	}
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	return column(component.Text("What people write there is dropped without an answer. Slash commands still work.", ui.Prose),
		element.FragmentWithRef(first, ui.Buttons(false, append(all, ui.Can("Cancel", "", p.shut))...)))
})

type handingProps struct {
	chat
	shut func()
}

// stages say how a move to a chat app stands.
var stages = map[gatewayv1.HandoffStatus]struct {
	mark ui.State
	word string
}{
	gatewayv1.HandoffStatus_HANDOFF_STATUS_PENDING: {ui.Working, "It waits for the app to take it."}, gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING: {ui.Working, "It moves."},
	gatewayv1.HandoffStatus_HANDOFF_STATUS_COMPLETED: {ui.Good, "It goes on there."}, gatewayv1.HandoffStatus_HANDOFF_STATUS_FAILED: {ui.Failed, "It did not move."},
}

// handing moves a conversation of this icebath to the home chat of an app.
var handing = component.New(func(c *state.Ctx, p handingProps) element.Node {
	words := link.Words(c)
	moving, move := state.UseState(c, "")
	talks := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Session, error) {
		all, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Limit: 60, Picker: true}})
		return all.GetSessions(), err
	})
	start := link.Do(c, link.Act[string]{Name: "Move the conversation", Inline: true, Call: func(ctx context.Context, conn link.Conn, session string) (link.Outcome, error) {
		done, err := gatewayv1connect.NewGatewayServiceClient(conn).Handoff(ctx, &gatewayv1.HandoffRequest{Session: session, App: p.app})
		if err == nil {
			move(cmp.Or(done.GetSession(), session))
		}
		return link.Did(done.GetMessage()), err
	}})
	stage := link.Load(c, func(ctx context.Context, conn link.Conn) (*gatewayv1.HandoffStateResponse, error) {
		if moving == "" {
			return nil, nil
		}
		return gatewayv1connect.NewGatewayServiceClient(conn).HandoffState(ctx, &gatewayv1.HandoffStateRequest{Session: moving})
	}, moving)
	state.UseInterval(c, 2*time.Second, stage.Reload)
	stop := link.Do(c, link.Act[string]{Name: "Stop the move", Inline: true, Done: func(string, link.Outcome) { stage.Reload() }, Call: func(ctx context.Context, conn link.Conn, session string) (link.Outcome, error) {
		done, err := gatewayv1connect.NewGatewayServiceClient(conn).HandoffFail(ctx, &gatewayv1.HandoffFailRequest{Session: session, Error: "You stopped the move."})
		if err == nil && !done.GetFailed() {
			return link.Outcome{Tone: link.Note, Said: "The app took it already."}, nil
		}
		return link.Did("It stays here."), err
	}})
	var going element.Node
	if now, ok := stage.Value(); ok && moving != "" {
		at := stages[now.GetState()]
		var end element.Node
		if now.GetState() == gatewayv1.HandoffStatus_HANDOFF_STATUS_PENDING {
			end = ui.Buttons(false, ui.Do("Stop the move", "", stop, moving))
		}
		if at.word != "" {
			going = column(ui.Status(at.mark, strings.TrimSpace(at.word+" "+clean(now.GetError()))), end)
		}
	}
	return ui.Show(talks, func(all []*sessionsv1.Session) element.Node {
		if len(all) == 0 {
			return column(ui.Quiet("There is no conversation to move yet."), ui.Buttons(false, ui.Can("Close", "", p.shut)))
		}
		options := make([]component.Choice[string], len(all))
		for i, s := range all {
			options[i] = component.Choice[string]{Item: component.Item{ID: s.GetId(), Label: flat(cmp.Or(s.GetTitle(), s.GetPreview(), s.GetId())), Description: ago(words, s.GetUpdated())}, Value: s.GetId()}
		}
		return component.Form(component.FormProps[string]{Field: component.Field[string]{Value: state.Default(all[0].GetId())}, Action: start.Submit, Render: func(picked state.Binding[string]) element.Node {
			return column(component.Text("It moves to "+p.called()+", the home chat, and goes on there.", ui.Prose),
				ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: true}}, Field: component.Field[string]{Props: component.Props{Label: "Conversation", AutoFocus: true}, Value: picked}}),
				went(start), going, ui.Outcome(stop), sends(sendsProps{yes: "Move it there", busy: start.Pending(), shut: p.shut}))
		}})
	})
})
