package messaging

import (
	"cmp"
	"context"
	"strings"

	connectorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/connector/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/connector/v1/connectorv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// connector shows the bots a relay connector shares among several agents, and links chat accounts to this one with a code.
var connector = component.View(func(c *state.Ctx) element.Node {
	nav, words, l := state.Use(c, shell.Current), link.Words(c), state.Use(c, link.Current)
	who := useAccess(c)
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*connectorv1.StatusResponse, error) {
		return connectorv1connect.NewConnectorServiceClient(conn).Status(ctx, &connectorv1.StatusRequest{})
	})
	state.UseInterval(c, 4*often, list.Reload)
	linking, show := state.UseState[*connectorv1.RequestLinkResponse](c, nil)
	reload := func() { list.Reload(); who.Reload() }
	people, _ := who.Value()
	unlink := useRevoke(c, people, reload)
	mint := link.Do(c, link.Act[string]{Name: "Make a link code", Ask: func(string) *link.Question {
		return &link.Question{Title: "Make a link code?", Text: "The account that sends the code to the shared bot is linked to this agent, and can message it then.", Yes: "Make it", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, app string) (link.Outcome, error) {
		made, err := connectorv1connect.NewConnectorServiceClient(conn).RequestLink(ctx, &connectorv1.RequestLinkRequest{Platform: app})
		if err == nil {
			show(made)
		}
		return link.Outcome{}, err
	}})
	var dialog element.Node
	if linking != nil {
		shut := func() { show(nil); reload() }
		dialog = box("Send this to the shared bot", shut, linkCode(linkProps{linking, shut}))
	}
	setUp := ui.Can("Set it up", "s", func() { nav.Setting("gateway.connector") })
	return element.Fragment(ui.Show(list, func(now *connectorv1.StatusResponse) element.Node {
		if !now.GetConfigured() {
			why := "A relay connector lets several agents answer through one shared bot. Each person links their account to one agent with a code."
			return ui.Empty("No relay connector is set up", strings.Join(some(why, now.GetProblem()), "\n"), setUp)
		}
		mark, word := ui.Off, "Not connected"
		switch {
		case now.GetRevoked():
			mark, word = ui.Failed, "The connector took this agent's access back"
		case now.GetConnected():
			mark, word = ui.Good, "Connected"
		case now.GetPending():
			mark, word = ui.Attention, "Waits for its credentials"
		}
		var trouble, alone element.Node
		if now.GetProblem() != "" {
			trouble = ui.Status(ui.Attention, clean(now.GetProblem()))
		}
		if now.GetExclusive() {
			alone = ui.Quiet("The connector carries every chat of this profile, so other chat apps stay off.", ui.Prose)
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), component.Row(component.Props{ColumnGap: 3, FlexWrap: on, FlexShrink: off}, ui.Status(mark, "Relay connector: "+word), ui.Quiet("Accounts are kept by "+cmp.Or(clean(now.GetManagedBy()), "unknown"))), trouble, alone,
			ui.Browse(ui.Browser[*connectorv1.App]{Label: "Shared bots", Items: now.GetApps(), Key: (*connectorv1.App).GetPlatform, Page: []ui.Command{setUp},
				Row: func(app *connectorv1.App) ui.Row {
					state := ui.Off
					if len(app.GetAccounts()) > 0 {
						state = ui.Good
					}
					return ui.Row{State: state, Name: cmp.Or(clean(app.GetLabel()), titleOf(people, app.GetPlatform())), Status: counted(len(app.GetAccounts()))}
				},
				Commands: func(app *connectorv1.App) []ui.Command {
					all := []ui.Command{ui.Do("Link an account", "i", mint, app.GetPlatform())}
					if app.GetBotUrl() != "" {
						all = append(all, ui.Can("Open the bot", "l", func() { l.Follow(app.GetBotUrl()) }))
					}
					return all
				},
				Detail: func(app *connectorv1.App) element.Node {
					accounts := make([]element.Node, len(app.GetAccounts()))
					for i, a := range app.GetAccounts() {
						at := person{app.GetPlatform(), "", a.GetUserId(), a.GetName()}
						accounts[i] = component.Row(component.Props{Key: a.GetUserId(), ColumnGap: 2, FlexWrap: on}, ui.Status(ui.Good, called(a.GetName(), a.GetUserId())),
							ui.Quiet(strings.Join(some(clean(a.GetUserId()), ago(words, a.GetLinkedAt())), ", ")), ui.Button(ui.Do("Unlink", "", unlink, at), false))
					}
					if len(accounts) == 0 {
						accounts = append(accounts, ui.Quiet("No account is linked yet."))
					}
					limit := ""
					if app.GetLimit() > 0 {
						limit = words.Number(int(app.GetLimit())) + " " + app.GetUnit()
					}
					return column(section("Linked accounts", accounts...), facts(ui.Fact{Label: "Bot", Value: clean(app.GetBotUrl())}, ui.Fact{Label: "Longest message", Value: limit}, ui.Fact{Label: "Text format", Value: clean(app.GetDialect())},
						ui.Fact{Label: "It can", Value: words.List(abilities(app)...)}, ui.Fact{Label: "Actions", Value: clean(strings.Join(app.GetOps(), ", "))}, ui.Fact{Label: "Tells the agent", Value: clean(app.GetHint())}))
				},
				Empty: nothing("No shared bot yet", "The chat apps show once the connector answered.", setUp)}))
	}), dialog)
})

// abilities says what a shared bot can do, as the connector told it.
func abilities(app *connectorv1.App) []string {
	var all []string
	for _, a := range []struct {
		is   bool
		what string
	}{{app.GetDrafts() || app.GetEdits(), "show a reply as it is written"}, {app.GetThreads(), "open threads"}, {app.GetContext(), "read what was said around a message in groups"}, {app.GetInChannel(), "post job results in the chat"},
		{app.GetBlocks(), "format with blocks"}, {app.GetPiiSafe(), "keep personal details from the agent"}} {
		if a.is {
			all = append(all, a.what)
		}
	}
	return all
}

type linkProps struct {
	*connectorv1.RequestLinkResponse
	shut func()
}

// linkCode shows a code that links an account, until it was used or ran out.
var linkCode = component.New(func(c *state.Ctx, p linkProps) element.Node {
	copied, l := useCopy(c), state.Use(c, link.Current)
	standing := link.Load(c, func(ctx context.Context, conn link.Conn) (*connectorv1.LinkStateResponse, error) {
		return connectorv1connect.NewConnectorServiceClient(conn).LinkState(ctx, &connectorv1.LinkStateRequest{Code: p.GetCode()})
	}, p.GetCode())
	state.UseInterval(c, often, standing.Reload)
	line := cmp.Or(p.GetCommand(), p.GetCode())
	var left, bot element.Node
	if p.GetExpiresAt() != nil {
		left = until(untilProps{p.GetExpiresAt().AsTime(), "The code runs out in", "The code ran out."})
	}
	commands := []ui.Command{ui.Can("Copy it", "", func() { copied("the message", line) })}
	if p.GetBotUrl() != "" {
		bot = ui.Quiet("The bot is at "+clean(p.GetBotUrl())+".", ui.Prose)
		commands = append(commands, ui.Can("Open the bot", "", func() { l.Follow(p.GetBotUrl()) }))
	}
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	return column(component.Text("Send this from the account to link:", ui.Prose), component.CodeBlock(component.CodeBlockProps{Code: clean(line), Language: "text"}), left, bot,
		ui.Show(standing, func(s *connectorv1.LinkStateResponse) element.Node {
			switch s.GetState() {
			case "pending":
				return ui.Status(ui.Working, "It waits for the message.")
			case "inactive":
				return ui.Status(ui.Good, "The code was used, or it ran out.")
			}
			return ui.Status(ui.Failed, cmp.Or(clean(s.GetReason()), "The connector refused the code."))
		}), element.FragmentWithRef(first, ui.Buttons(false, append(commands, ui.Can("Close", "", p.shut))...)))
})

func counted(accounts int) string {
	if accounts == 0 {
		return "no accounts"
	}
	return plural(accounts, "account", "accounts")
}
