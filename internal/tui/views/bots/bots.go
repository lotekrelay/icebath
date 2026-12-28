// Package bots is the view for bot teammates. It shows the roster with the bots on this server, on peers and on other connections, a
// conversation with each bot, all messages between bots, the deliveries to a bot's teammates, and the relay that carries messages to
// bots on other connections.
package bots

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1/botsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	known := &directory{}
	return []kit.View{{
		ID: "bots", Title: kit.T("Bots"), Group: kit.T("Chat apps"),
		About:    kit.T("Profiles that you and other profiles can message by name, and their messages to each other"),
		Keywords: []string{"bot", "teammate", "roster", "message", "delivery", "relay", "handle"},
		Render: func(arg string) element.Node {
			at := parse(arg)
			switch {
			case at.Bot != "" && at.Tab == "":
				return page(pageProps{ref: at.Bot, first: true})
			case at.Message != "":
				return message(messageProps{id: at.Message, first: true})
			}
			return root(rootProps{at: at, known: known})
		},
	}}
}

// The bot page and the message page open each other. They are assigned in init because Go does not allow package variables that
// initialize each other.
var (
	page    component.FC[pageProps]
	message component.FC[messageProps]
)

func init() {
	page, message = component.New(renderPage), component.New(renderMessage)
}

// place is the target that a /bots argument selects: a tab, a bot's page or a message's page.
type place struct {
	Tab     string // Tab to start on. Empty opens a page instead.
	Bot     string // Bot to open, or the bot to filter the tab by
	Message string // Message ID to open
}

// Tab IDs.
const (
	tabRoster     = "roster"
	tabMessages   = "messages"
	tabDeliveries = "deliveries"
	tabRelay      = "relay"
)

// parse reads the /bots argument, which is either a verb with its operands or a bot's handle. The server has already run the verb, so
// the view only shows the matching bot, message or tab.
func parse(arg string) place {
	words := split(arg)
	if len(words) == 0 {
		return place{Tab: tabRoster}
	}
	verb, rest := strings.ToLower(words[0]), words[1:]
	for len(rest) > 0 && strings.HasPrefix(rest[0], "--") {
		// The only option is the wait time in seconds for send, written --wait 30 or --wait=30.
		drop := 2
		if strings.Contains(rest[0], "=") {
			drop = 1
		}
		rest = rest[min(drop, len(rest)):]
	}
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch verb {
	case "list", "ls", "remove", "help":
		return place{Tab: tabRoster}
	case "messages", "resend":
		if verb == "resend" {
			first = "" // The operand is a message ID, and the resent message has a new ID.
		}
		return place{Tab: tabMessages, Bot: first}
	case "deliveries", "waiting":
		return place{Tab: tabDeliveries, Bot: first}
	case "message", "stop":
		if first != "" {
			return place{Message: first}
		}
		return place{Tab: tabMessages}
	case "show", "title", "chat", "fresh", "unpause", "add", "send", "dm":
		if first != "" {
			return place{Bot: first}
		}
		return place{Tab: tabRoster}
	}
	return place{Bot: strings.Join(words, " ")}
}

// split splits an argument into words. Quotes keep words together, following the server's rules.
func split(arg string) []string {
	var out []string
	var word strings.Builder
	var quote rune
	open := false
	for _, r := range arg {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case (r == '"' || r == '\'') && !open:
			quote, open = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if open {
				out = append(out, word.String())
				word.Reset()
				open = false
			}
		default:
			word.WriteRune(r)
			open = true
		}
	}
	if open {
		out = append(out, word.String())
	}
	return out
}

// service returns a client for the bots service.
func service(env *kit.Env) botsv1connect.BotsServiceClient {
	return botsv1connect.NewBotsServiceClient(env.Conn())
}

// held is the latest roster from the server and, when a bot is followed too, that bot's latest state.
type held struct {
	roster *botsv1.RosterResponse
	bot    *botsv1.BotResponse
}

// useBots follows the roster. If ref is set, it also follows that bot and its newest messages. The follower passes only the parts that
// changed, and useBots keeps the latest version of the others.
func useBots(c *state.Ctx, ref string, messages int32) kit.Query[held] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(held)) error {
		var now held
		err := env.Client.FollowBots(ctx, &botsv1.WatchRequest{Bot: ref, Messages: messages}, func(r *botsv1.WatchResponse) {
			if r.GetRoster() != nil {
				now.roster = r.GetRoster()
			}
			if r.GetBot() != nil {
				now.bot = r.GetBot()
			}
			emit(now)
		}, icebath.FollowOptions{}).Wait()
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, ref, messages)
}

// rootProps are the props for root.
type rootProps struct {
	at    place
	known *directory
}

// root shows the view's tabs, which share one roster follower.
var root = component.New(func(c *state.Ctx, props rootProps) element.Node {
	live := useBots(c, "", 0)
	return kit.Body(kit.BodyProps{}, kit.Load(live, func(now held) element.Node {
		return kit.Tabs(props.at.Tab,
			kit.Tab{ID: tabRoster, Label: kit.T("Bots"), Badge: count(len(now.roster.GetBots())), Content: rosterTab(now.roster)},
			kit.Tab{ID: tabMessages, Label: kit.T("Messages"), Content: messagesTab(messagesProps{ref: props.at.Bot, roster: now.roster})},
			kit.Tab{ID: tabDeliveries, Label: kit.T("Deliveries"), Content: deliveriesTab(deliveriesProps{ref: props.at.Bot, roster: now.roster})},
			kit.Tab{ID: tabRelay, Label: kit.T("Other connections"), Content: relayTab(relayProps{roster: now.roster, known: props.known})},
		)
	}))
})
