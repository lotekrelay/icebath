package views

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	connectorv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/connector/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/connector/v1/connectorv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// connectorView shows the relay connector link: the chat apps that reach this agent through the connector's shared bots, and the
// chat accounts linked to the agent there.
func connectorView() View {
	return View{
		Target: "connector", Title: "Connector", About: "Link chat accounts to this agent through a relay connector's shared bots",
		Group: GroupChannels, Words: "relay connector shared bot link code unlink accounts",
		Render: func(open Open) m.Node { return connectorPage(open) },
	}
}

// connectorLinked is one chat account linked to the agent, together with its chat app.
type connectorLinked struct {
	// app is the account's chat app
	app *connectorv1.App
	// account is the linked account
	account *connectorv1.Account
}

// connectorTitle returns the name a fronted chat app reads by.
func connectorTitle(app *connectorv1.App) string {
	return cmp.Or(app.GetLabel(), app.GetPlatform())
}

// connectorWhen returns a time the connector reported in the window's language. A missing time gives an empty text.
func connectorWhen(w *lang.Language, reported *timestamppb.Timestamp) string {
	if reported == nil {
		return ""
	}
	return w.When(kit.At(reported))
}

// connectorCan says what the connector does for a fronted chat app, one short phrase each.
func connectorCan(w *lang.Language, app *connectorv1.App) []string {
	var can []string
	for _, feature := range []struct {
		on   bool
		said string
	}{
		{app.GetDrafts(), w.T("Streams replies as drafts")},
		{app.GetEdits(), w.T("Streams replies by editing them")},
		{app.GetThreads(), w.T("Opens threads")},
		{app.GetContext(), w.T("Passes the surrounding group messages along")},
		{app.GetInChannel(), w.T("Lets a scheduled job post at the top of the chat and continue there")},
		{app.GetBlocks(), w.T("Draws block formatting")},
		{app.GetPiiSafe(), w.T("Hides personal details from session descriptions")},
	} {
		if feature.on {
			can = append(can, feature.said)
		}
	}
	return can
}

// connectorPage draws the fronted chat apps and the connector's features for each, the chat accounts linked to the agent, and the
// link's state, and makes link codes, checks them and unlinks accounts.
var connectorPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	words := strings.Fields(open.Argument)
	verb := ""
	if len(words) > 0 {
		verb, words = strings.ToLower(words[0]), words[1:]
	}
	first := "apps"
	switch verb {
	case "status", "code":
		first = "status"
	case "unlink":
		first = "accounts"
	}
	tab, setTab := m.UseState(c, first)
	acted := m.UseRef(c, false)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*connectorv1.StatusResponse, error) {
		return connectorv1connect.NewConnectorServiceClient(conn).Status(ctx, &connectorv1.StatusRequest{})
	}, []string{"platforms"})

	link := status.Value
	apps := link.GetApps()
	var linked []connectorLinked
	for _, fronted := range apps {
		for _, account := range fronted.GetAccounts() {
			linked = append(linked, connectorLinked{app: fronted, account: account})
		}
	}
	tell := func(tone core.Tone, text string) {
		if text != "" {
			app.Notify(core.Note{Tone: tone, Title: w.T("Connector"), Text: text, Key: "connector"})
		}
	}
	// state reads whether the link code is still waiting, and returns the connector's refusal as an error.
	state := func(ctx context.Context, code string) (string, error) {
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*connectorv1.LinkStateResponse, error) {
			return connectorv1connect.NewConnectorServiceClient(conn).LinkState(ctx, &connectorv1.LinkStateRequest{Code: code})
		})
		if err != nil {
			return "", err
		}
		if answer.GetState() == "refused" {
			return "", errors.New(cmp.Or(answer.GetReason(), w.T("The connector refused the code.")))
		}
		return answer.GetState(), nil
	}
	request := func(fronted *connectorv1.App) {
		platform, title := fronted.GetPlatform(), connectorTitle(fronted)
		run.Do(w.T("Connector"), func(ctx context.Context, conn core.Conn) error {
			code, err := connectorv1connect.NewConnectorServiceClient(conn).RequestLink(ctx, &connectorv1.RequestLinkRequest{Platform: platform,
				RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			nav.Ask(func(close func()) m.Node {
				return chatappsReveal(chatappsRevealProps{title: w.T("Link an account on %s", title), value: code.GetCommand(),
					link: code.GetBotUrl(), checking: w.T("Check"), close: close,
					about: w.T("Send this message to the shared bot in a direct chat, from the account to link. Then check here."),
					facts: []kit.Fact{
						{Name: w.As("one-time code", "Code"), Value: code.GetCode(), Code: true},
						{Name: w.T("Expires"), Value: connectorWhen(w, code.GetExpiresAt())},
					},
					check: func(ctx context.Context) error {
						now, err := state(ctx, code.GetCode())
						if err != nil {
							return err
						}
						if now == "pending" {
							return errors.New(w.T("The code is still waiting for the shared bot. Send the message, then recheck."))
						}
						tell(core.ToneGood, w.T("The code was used or expired. The accounts linked on %s show here.", title))
						status.Reload()
						return nil
					}})
			})
			return nil
		})
	}
	// requestAny makes a link code on the one fronted app, or asks which app when the agent fronts several.
	requestAny := func(platform string) {
		for _, fronted := range apps {
			if strings.EqualFold(fronted.GetPlatform(), platform) {
				request(fronted)
				return
			}
		}
		if len(apps) == 1 {
			request(apps[0])
			return
		}
		options := make([]kit.Option, 0, len(apps))
		for _, fronted := range apps {
			options = append(options, kit.Option{Value: fronted.GetPlatform(), Title: connectorTitle(fronted), About: fronted.GetBotUrl()})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Which chat app gets the account"), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					for _, fronted := range apps {
						if fronted.GetPlatform() == value {
							request(fronted)
						}
					}
					return nil
				}})
		})
	}
	check := func(code string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Check a link code"), Value: code, Hint: w.T("Link code"), Action: w.T("Check"), Close: close,
				About: w.T("Says whether a code still waits to be sent to the shared bot."),
				Submit: func(ctx context.Context, typed string) error {
					now, err := state(ctx, strings.TrimSpace(typed))
					if err != nil {
						return err
					}
					if now == "pending" {
						tell(core.ToneInfo, w.T("The code still waits to be sent to the shared bot."))
						return nil
					}
					tell(core.ToneInfo, w.T("The code is no longer active: it was used or it expired."))
					status.Reload()
					return nil
				}})
		})
	}
	unlink := func(item connectorLinked) {
		platform, user := item.app.GetPlatform(), item.account.GetUserId()
		name := cmp.Or(item.account.GetName(), user)
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Unlink %s?", name), Danger: true, Action: w.T("Unlink"), Close: close,
				About: w.T("The account can no longer reach this agent through the shared bot on %s.", connectorTitle(item.app)),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*connectorv1.UnlinkResponse, error) {
						return connectorv1connect.NewConnectorServiceClient(conn).Unlink(ctx, &connectorv1.UnlinkRequest{Platform: platform, UserId: user,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					if answer.GetUnlinked() {
						tell(core.ToneGood, w.T("Unlinked %s.", name))
					} else {
						tell(core.ToneWarn, w.T("That account was not linked through the connector."))
					}
					status.Reload()
					return nil
				}})
		})
	}

	// Once the link was read, a /connector verb that does something opens its dialog: link, code or unlink.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !status.Ready {
			return nil
		}
		acted.Current = true
		switch verb {
		case "link":
			if len(apps) > 0 {
				platform := ""
				if len(words) > 0 {
					platform = words[0]
				}
				requestAny(platform)
			}
		case "code":
			if link.GetConfigured() {
				check(strings.Join(words, ""))
			}
		case "unlink":
			if len(words) > 1 {
				for _, item := range linked {
					if strings.EqualFold(item.app.GetPlatform(), words[0]) && item.account.GetUserId() == words[1] {
						unlink(item)
					}
				}
			}
		}
		return nil
	}, status.Ready)

	note := ""
	switch {
	case !status.Ready:
	case !link.GetConfigured():
		note = w.T("Not set up")
	case link.GetConnected():
		note = w.T("Connected")
	default:
		note = w.T("Not connected")
	}
	page := kit.PageProps{Title: w.T("Connector"), Note: note, Tab: tab, OnTab: setTab, Close: open.Close,
		Busy: run.Busy || status.Loading && status.Ready,
		Tabs: []kit.Tab{
			{ID: "apps", Title: w.T("Chat apps"), Count: len(apps)},
			{ID: "accounts", Title: w.T("Accounts"), Count: len(linked)},
			{ID: "status", Title: w.T("Status")},
		}}
	settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("gateway.connector") }}
	again := kit.Action{Key: "R", Title: w.T("refresh"), Run: status.Reload}
	unready := off(status.Ready && !link.GetConfigured(), w.T("Set up the connector first. Its address goes in the connector settings."))
	linkAct := kit.Action{Key: "n", Title: w.T("link account"), Run: func() { requestAny("") },
		Off: cmp.Or(unready, off(len(apps) == 0, w.T("The agent does not front any chat app through the connector yet.")))}
	checkAct := kit.Action{Key: "t", Title: w.T("check code"), Off: unready, Run: func() { check("") }}
	loading := !status.Ready && status.Problem == ""
	unset := kit.EmptyProps{Loading: loading, Problem: status.Problem, Title: w.T("No connector is set up"),
		About:  w.T("A relay connector brings chats from shared bots to this agent. Set its address in the connector settings."),
		Action: &kit.Action{Title: w.T("Open the settings"), Run: settings.Run}}

	switch tab {
	case "accounts":
		page.Actions = []kit.Action{linkAct, again, settings}
		empty := unset
		if link.GetConfigured() {
			empty = kit.EmptyProps{Title: w.T("No account is linked yet"),
				About:  w.T("Link a chat account with a one-time code. Its owner sends the code to the shared bot."),
				Action: &kit.Action{Title: w.T("Link an account"), Run: linkAct.Run}}
			if len(apps) == 0 {
				empty.About = w.T("Accounts link through a chat app the connector fronts, and it fronts none yet. The settings list the fronted apps.")
				empty.Action = &kit.Action{Title: w.T("Open the settings"), Run: settings.Run}
			}
		}
		choose := ""
		if verb == "unlink" && len(words) > 1 {
			choose = strings.ToLower(words[0]) + "\x00" + words[1]
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[connectorLinked]{
			Page: page, ID: "connector-accounts", Items: linked, Choose: choose, Empty: empty,
			Row: func(item connectorLinked) kit.Row {
				return kit.Row{Key: item.app.GetPlatform() + "\x00" + item.account.GetUserId(),
					Title: kit.OneLine(cmp.Or(item.account.GetName(), item.account.GetUserId())), Note: item.account.GetUserId(),
					Group: connectorTitle(item.app), Plain: true}
			},
			Detail: func(item connectorLinked) m.Node {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(cmp.Or(item.account.GetName(), item.account.GetUserId())),
						w.T("Reaches this agent through the shared bot on %s", connectorTitle(item.app))),
					kit.Facts([]kit.Fact{
						{Name: w.T("User ID"), Value: item.account.GetUserId(), Code: true},
						{Name: w.T("Name"), Value: item.account.GetName()},
						{Name: w.T("Linked"), Value: connectorWhen(w, item.account.GetLinkedAt())},
						{Name: w.T("Chat app"), Value: connectorTitle(item.app)},
					}))
			},
			Actions: func(item connectorLinked) []kit.Action {
				return []kit.Action{{Key: "d", Title: w.T("unlink"), Danger: true, Run: func() { unlink(item) }}}
			},
		})).Key("accounts")
	case "status":
		page.Actions = []kit.Action{linkAct, checkAct, settings, again}
		if !status.Ready || !link.GetConfigured() {
			return m.Fragment(kit.Page(page, kit.Empty(unset))).Key("status")
		}
		heading, tone := w.T("The connector link is down"), core.ToneError
		if link.GetConnected() {
			heading, tone = w.T("The connector link is up"), core.ToneGood
		}
		manager := link.GetManagedBy()
		switch manager {
		case "connector":
			manager = w.T("The connector")
		case "unknown":
			manager = w.T("The connector did not say")
		}
		return m.Fragment(kit.Page(page, kit.Scroll("connector-status",
			kit.Heading(th, heading, link.GetProblem()),
			kit.Facts([]kit.Fact{
				{Name: w.T("State"), Value: note, Tone: tone},
				{Name: w.T("Accounts linked by"), Value: manager},
				{Name: w.T("Every chat"), Value: chatappsWhen(link.GetExclusive(), w.T("Every chat comes through the connector, so the agent's own chat app connections stay off"))},
				{Name: w.T("Revoked"), Value: chatappsWhen(link.GetRevoked(), w.T("The connector revoked this agent's credentials. The link stays off until new ones arrive.")),
					Tone: core.ToneError},
				{Name: w.T("Credentials"), Value: chatappsWhen(link.GetPending(), w.T("Not received yet")), Tone: core.ToneWarn},
				{Name: w.T("Chat apps"), Value: w.Number(len(apps))},
				{Name: w.T("Accounts"), Value: w.Number(len(linked))},
			}),
			kit.Buttons("connector-act", page.Actions...),
		))).Key("status")
	}

	// Each fronted app links an account itself, so the tab offers the link that asks for an app only while its list has no app.
	page.Actions = []kit.Action{checkAct, again, settings}
	if len(apps) == 0 {
		page.Actions = []kit.Action{linkAct, checkAct, again, settings}
	}
	empty := unset
	if link.GetConfigured() {
		empty = kit.EmptyProps{Title: w.T("No chat app is fronted yet"),
			About:  w.T("The connector chooses which chat app each chat comes through until the settings list fronted apps."),
			Action: &kit.Action{Title: w.T("Open the settings"), Run: settings.Run}}
	}
	return m.Fragment(kit.Browse(kit.BrowseProps[*connectorv1.App]{
		Page: page, ID: "connector-apps", Items: apps, Empty: empty,
		Row: func(fronted *connectorv1.App) kit.Row {
			tone := core.ToneWarn
			if link.GetConnected() {
				tone = core.ToneGood
			}
			return kit.Row{Key: fronted.GetPlatform(), Title: connectorTitle(fronted), Tone: tone, Find: fronted.GetPlatform(),
				Note: w.N(len(fronted.GetAccounts()), "%d account linked", "%d accounts linked", len(fronted.GetAccounts()))}
		},
		Detail: func(fronted *connectorv1.App) m.Node {
			limit := ""
			if fronted.GetLimit() > 0 {
				limit = w.N(fronted.GetLimit(), "%d character", "%d characters", fronted.GetLimit())
				if fronted.GetUnit() == "utf16" {
					limit = w.N(fronted.GetLimit(), "%d UTF-16 unit", "%d UTF-16 units", fronted.GetLimit())
				}
			}
			names := make([]string, 0, len(fronted.GetAccounts()))
			for _, account := range fronted.GetAccounts() {
				names = append(names, kit.OneLine(cmp.Or(account.GetName(), account.GetUserId())))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, connectorTitle(fronted), fronted.GetBotUrl()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Chat app"), Value: fronted.GetPlatform(), Code: true},
					{Name: w.T("Shared bot"), Value: fronted.GetBotUrl(), Code: true},
					{Name: w.T("Longest message"), Value: limit},
					{Name: w.T("Formatting"), Value: fronted.GetDialect()},
					{Name: w.T("Operations"), Value: strings.Join(fronted.GetOps(), ", ")},
					{Name: w.T("Formatting hint"), Value: fronted.GetHint()},
				}),
				kit.Part(th, w.T("Connector features"), kit.Items(th, core.ToneGood, connectorCan(w, fronted)...)),
				kit.Part(th, w.T("Linked accounts"), kit.Items(th, core.ToneInfo, names...)),
			)
		},
		Actions: func(fronted *connectorv1.App) []kit.Action {
			bot := fronted.GetBotUrl()
			return []kit.Action{
				{Key: "enter", Also: []string{"n"}, Title: w.T("link account"), Main: true, Run: func() { request(fronted) }},
				{Key: "o", Title: w.T("open bot"), Off: off(bot == "", w.T("The connector did not give an address for this bot.")), Run: func() { nav.Link(bot) }},
				{Key: "c", Title: w.T("copy bot address"), Off: off(bot == "", w.T("The connector did not give an address for this bot.")), Run: func() {
					clip.Copy(bot)
					tell(core.ToneGood, w.T("Copied %s.", bot))
				}},
			}
		},
	})).Key("apps")
})
