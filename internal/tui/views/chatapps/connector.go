package chatapps

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1/accessv1connect"
	connectorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/connector/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/connector/v1/connectorv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// connectorSection is the settings section for the connector.
const connectorSection = "gateway.connector"

// relayed is a linked chat account with its chat app.
type relayed struct {
	app     *connectorv1.App
	account *connectorv1.Account
}

// connector returns the relay connector's client.
func connector(env *kit.Env) connectorv1connect.ConnectorServiceClient {
	return connectorv1connect.NewConnectorServiceClient(env.Conn())
}

// appLabel returns the display name for one of the connector's chat apps.
func appLabel(app *connectorv1.App) string {
	return kit.Or(app.GetLabel(), kit.Humanize(app.GetPlatform()))
}

// connectorView shows the link to the relay connector, its chat apps, and the accounts linked through it.
var connectorView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	words := split(arg)
	at := func(i int) string {
		if i < len(words) {
			return words[i]
		}
		return ""
	}
	verb := strings.ToLower(at(0))
	status := kit.UseQuery(c, func(ctx context.Context) (*connectorv1.StatusResponse, error) {
		return connector(env).Status(ctx, &connectorv1.StatusRequest{})
	})
	// The server does not stream the link's status, so it is polled every few seconds.
	state.UseInterval(c, 15*time.Second, status.Reload)
	apps := status.Value.GetApps()
	link := func() { linkAccount(env, apps, "", status.Reload) }

	first := state.UseRef(c, true)
	opened := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if !status.Loaded || opened.Current {
			return nil
		}
		opened.Current = true
		switch verb {
		case "link":
			linkAccount(env, apps, strings.ToLower(at(1)), status.Reload)
		case "code":
			checkCode(env, at(1), status.Reload)
		}
		return nil
	}, state.On(status.Loaded))

	start := "apps"
	if verb == "unlink" {
		start = "accounts"
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("A relay connector lets people reach the agent through shared bots, so the agent does not need its own bot."),
		Actions: []kit.Action{
			{Label: kit.T("Link an account"), Key: "a", Primary: true, Do: link},
			{Label: kit.T("Check a code"), Key: "c", Do: func() { checkCode(env, "", status.Reload) }},
			{Label: kit.T("Settings"), Key: "e", Do: func() { env.Open(kit.SettingsView, connectorSection) }},
			{Label: kit.T("Reload"), Key: "r", Do: status.Reload},
		},
	}, component.Col(component.Props{Key: "status", Style: kit.Fill}, kit.Load(status, func(r *connectorv1.StatusResponse) element.Node {
		var accounts []relayed
		for _, app := range r.GetApps() {
			for _, account := range app.GetAccounts() {
				accounts = append(accounts, relayed{app, account})
			}
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			component.Col(component.Props{Key: "said", FlexShrink: style.Off}, linkSays(r)...),
			component.Col(component.Props{Key: "tabs", Style: kit.Fill}, kit.Tabs(start,
				kit.Tab{ID: "apps", Label: kit.T("Shared chat apps"), Badge: count(len(r.GetApps())),
					Content: relayTab(relayProps{apps: r.GetApps(), configured: r.GetConfigured(), first: first, done: status.Reload})},
				kit.Tab{ID: "accounts", Label: kit.T("Linked accounts"), Badge: count(len(accounts)),
					Content: accountsTab(accountsProps{accounts: accounts, start: at(1) + "/" + at(2), first: first, done: status.Reload})},
			)),
		)
	})))
})

// linkSays describes the connector link's status and any problems with it.
func linkSays(r *connectorv1.StatusResponse) []element.Node {
	var all []element.Node
	add := func(tone style.Tone, said string) { all = append(all, kit.Banner(tone, said)) }
	switch {
	case !r.GetConfigured():
		return []element.Node{kit.Banner(style.Neutral, kit.T("No connector is set up for this profile. Fill in its address in the settings, and turn on \"Connector\" under \"Chat apps\"."))}
	case r.GetRevoked():
		add(style.Danger, kit.T("The connector has revoked this agent's credentials. The link stays off until the agent gets new credentials."))
	case r.GetPending():
		add(style.Warning, kit.T("The connector has not given this agent its credentials yet."))
	case r.GetConnected():
		add(style.Success, kit.T("The link to the connector is up."))
	default:
		add(style.Warning, kit.T("The link to the connector is down."))
	}
	if r.GetProblem() != "" {
		add(style.Warning, r.GetProblem())
	}
	if r.GetExclusive() {
		add(style.Neutral, kit.T("The connector handles all of this profile's chats, so the profile's own chat app connections stay off."))
	}
	switch r.GetManagedBy() {
	case "", "connector":
	case "unknown":
		add(style.Neutral, kit.T("The connector does not say who manages the linked accounts."))
	default:
		add(style.Neutral, kit.T("Accounts are linked through %s.", r.GetManagedBy()))
	}
	return all
}

// relayProps are the props of relayTab.
type relayProps struct {
	apps       []*connectorv1.App
	configured bool                   // Whether a connector is set up
	first      *state.RefObject[bool] // True until one of the view's tables takes the focus
	done       func()
}

// relayTab lists the chat apps where the connector has a shared bot.
var relayTab = component.New(func(c *state.Ctx, props relayProps) element.Node {
	env := kit.Use(c)
	focus := useFocus(c, props.first)
	empty := kit.T("The connector chooses the chat app for each chat. To link accounts, list the chat apps in its settings.")
	if !props.configured {
		empty = kit.T("The chat apps show here once a connector is set up.")
	}
	return kit.Table(kit.TableProps[*connectorv1.App]{
		Label: kit.T("Shared chat apps"), Items: props.apps, Key: (*connectorv1.App).GetPlatform, Focus: focus, Empty: empty,
		Columns: []kit.Column[*connectorv1.App]{
			{Title: kit.T("Chat app"), Width: 20, Text: appLabel},
			{Title: kit.T("Accounts"), Width: 10, Align: style.End, Text: func(a *connectorv1.App) string { return kit.Number(len(a.GetAccounts())) }},
			{Title: kit.T("Longest message"), Width: 22, Text: limit},
			{Title: kit.T("Shared bot"), Width: style.Fr(1), Quiet: true, Text: (*connectorv1.App).GetBotUrl},
		},
		OnOpen: func(a *connectorv1.App) { env.Push(appLabel(a), relayPage(a)) },
		Actions: func(a *connectorv1.App) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Link an account here"), Key: "l", Do: func() { linkAccount(env, props.apps, a.GetPlatform(), props.done) }},
				{Label: kit.T("Open the bot"), Key: "o", Hidden: a.GetBotUrl() == "", Do: func() { env.OpenLink(a.GetBotUrl()) }},
			}
		},
	})
})

// limit describes the maximum message length on a chat app. It returns an empty string until the connector reports a limit.
func limit(a *connectorv1.App) string {
	switch {
	case a.GetLimit() == 0:
		return ""
	case a.GetUnit() == "utf16":
		return kit.T("%s UTF-16 units", kit.Number(a.GetLimit()))
	}
	return kit.N(a.GetLimit(), "%s character", "%s characters", kit.Number(a.GetLimit()))
}

// relayPage shows the connector's features on a chat app.
var relayPage = component.New(func(c *state.Ctx, a *connectorv1.App) element.Node {
	can := func(able bool) string {
		if able {
			return kit.T("Yes")
		}
		return kit.T("No")
	}
	ops := make([]string, len(a.GetOps()))
	for i, op := range a.GetOps() {
		ops[i] = kit.Humanize(op)
	}
	return kit.Body(kit.BodyProps{Scroll: true}, kit.Facts(
		kit.Fact{Label: kit.T("Chat app"), Value: appLabel(a)},
		kit.Fact{Label: kit.T("Shared bot"), Value: a.GetBotUrl()},
		kit.Fact{Label: kit.T("Linked accounts"), Value: kit.Number(len(a.GetAccounts()))},
		kit.Fact{Label: kit.T("Longest message"), Value: limit(a)},
		kit.Fact{Label: kit.T("Formatting"), Value: kit.Humanize(a.GetDialect())},
		kit.Fact{Label: kit.T("Supported actions"), Value: strings.Join(ops, ", ")},
		kit.Fact{Label: kit.T("Shows replies as drafts"), Value: can(a.GetDrafts())},
		kit.Fact{Label: kit.T("Edits replies as they grow"), Value: can(a.GetEdits())},
		kit.Fact{Label: kit.T("Opens threads"), Value: can(a.GetThreads())},
		kit.Fact{Label: kit.T("Block formatting"), Value: can(a.GetBlocks())},
		kit.Fact{Label: kit.T("Surrounding messages"), Value: can(a.GetContext()), Hint: kit.T("In a group, the agent also gets the messages around a message meant for it.")},
		kit.Fact{Label: kit.T("Scheduled jobs in the chat"), Value: can(a.GetInChannel()), Hint: kit.T("A scheduled job can write directly in the chat, outside a thread, and continue there.")},
		kit.Fact{Label: kit.T("Hides personal details"), Value: can(a.GetPiiSafe())},
		kit.Fact{Label: kit.T("Note for the agent"), Value: a.GetHint()},
	))
})

// accountsProps are the props of accountsTab.
type accountsProps struct {
	accounts []relayed
	start    string                 // Key for the account to select first
	first    *state.RefObject[bool] // True until one of the view's tables takes the focus
	done     func()
}

// accountsTab lists the chat accounts linked to the agent, with an action to unlink an account.
var accountsTab = component.New(func(c *state.Ctx, props accountsProps) element.Node {
	env := kit.Use(c)
	selected := state.UseBinding(c, state.Default(props.start))
	focus := useFocus(c, props.first)
	name := func(r relayed) string { return kit.Or(r.account.GetName(), r.account.GetUserId()) }
	return kit.Table(kit.TableProps[relayed]{
		Label: kit.T("Linked accounts"), Items: props.accounts, Selected: selected, Filter: len(props.accounts) > 8, Focus: focus,
		Key:   func(r relayed) string { return r.app.GetPlatform() + "/" + r.account.GetUserId() },
		Empty: kit.T("No chat account is linked to this agent."),
		Columns: []kit.Column[relayed]{
			{Title: kit.T("Name"), Width: style.Fr(2), Text: name},
			{Title: kit.T("Chat app"), Width: 18, Text: func(r relayed) string { return appLabel(r.app) }},
			{Title: kit.T("User ID"), Width: style.Fr(2), Quiet: true, Text: func(r relayed) string { return r.account.GetUserId() }},
			{Title: kit.T("Linked"), Width: 18, Text: func(r relayed) string { return kit.Short(local(r.account.GetLinkedAt())) }},
		},
		Actions: func(r relayed) []kit.Action {
			return []kit.Action{{Label: kit.T("Unlink"), Key: "d", Tone: style.Danger,
				Confirm: kit.T("Unlink %s? The account cannot message the agent on %s until it is linked again.", name(r), appLabel(r.app)),
				Run: func(ctx context.Context) error {
					answer, err := accessv1connect.NewAccessServiceClient(env.Conn()).Revoke(ctx, &accessv1.PersonRequest{
						Platform: r.app.GetPlatform(), User: r.account.GetUserId(), RequestId: uuid.NewString(),
					})
					if err != nil {
						return err
					}
					title, tone := kit.T("%s is unlinked", name(r)), style.Success
					left := joined(append([]string{answer.GetStill()}, answer.GetProblems()...)...)
					if left != "" {
						tone = style.Warning
					}
					env.Notify(tone, title, left)
					props.done()
					return nil
				}}}
		},
	})
})

// linkAccount gets a code that links an account when that account sends it to a chat app's shared bot. It asks for the app if platform
// is empty, unless there is only one app.
func linkAccount(env *kit.Env, apps []*connectorv1.App, platform string, done func()) {
	get := func(ctx context.Context, platform string) error {
		code, err := connector(env).RequestLink(ctx, &connectorv1.RequestLinkRequest{Platform: platform, RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		showCode(env, code, done)
		return nil
	}
	if platform == "" && len(apps) == 1 {
		platform = apps[0].GetPlatform()
	}
	switch {
	case platform != "":
		env.Go(kit.T("Link an account"), func(ctx context.Context) error { return get(ctx, platform) })
	case len(apps) == 0:
		env.Prompt(kit.Prompt{
			Title: kit.T("Link an account"), Label: kit.T("Chat app"), Placeholder: "telegram", Yes: kit.T("Get a code"),
			Hint: kit.T("Enter a chat app where the connector has a shared bot."), Submit: get,
		})
	default:
		options := make([]kit.Choice, len(apps))
		for i, a := range apps {
			options[i] = kit.Choice{Value: a.GetPlatform(), Label: appLabel(a), About: a.GetBotUrl()}
		}
		env.Choose(kit.Choosing{Title: kit.T("Choose where to link the account"), Options: options, Pick: get})
	}
}

// showCode shows a code for linking an account and whether it was used.
func showCode(env *kit.Env, code *connectorv1.RequestLinkResponse, done func()) {
	env.Dialog(kit.Dialog{Title: kit.T("Link an account"), Width: 76, Body: func(shut func()) element.Node {
		return codeBody(codeProps{code: code, shut: shut, done: done})
	}})
}

// checkCode asks for a code and shows whether it is still waiting.
func checkCode(env *kit.Env, code string, done func()) {
	if code != "" {
		showCode(env, &connectorv1.RequestLinkResponse{Code: code}, done)
		return
	}
	env.Prompt(kit.Prompt{
		Title: kit.T("Check a code"), Label: kit.T("Code"), Yes: kit.T("Check"), Hint: kit.T("A code for linking an account."),
		Submit: func(_ context.Context, code string) error {
			showCode(env, &connectorv1.RequestLinkResponse{Code: strings.TrimSpace(code)}, done)
			return nil
		},
	})
}

// codeProps are the props of codeBody.
type codeProps struct {
	code *connectorv1.RequestLinkResponse // Code to show. A typed code has only its text.
	shut func()
	done func() // Called when the code has been used
}

// codeBody shows the text to send to the shared bot, and polls the connector until the code is used.
var codeBody = component.New(func(c *state.Ctx, props codeProps) element.Node {
	env := kit.Use(c)
	code := props.code
	asked := kit.UseQuery(c, func(ctx context.Context) (*connectorv1.LinkStateResponse, error) {
		return connector(env).LinkState(ctx, &connectorv1.LinkStateRequest{Code: code.GetCode()})
	}, code.GetCode())
	stage := asked.Value.GetState()
	pace := 3 * time.Second
	if stage == "inactive" || stage == "refused" {
		pace = 0
	}
	state.UseInterval(c, pace, asked.Reload)
	state.UseEffect(c, func() state.Cleanup {
		if stage == "inactive" {
			props.done()
		}
		return nil
	}, state.On(stage))

	var what, status element.Node
	if code.GetCommand() != "" {
		what = component.Text(kit.T("Send this to the shared bot in a direct message, from the account you want to link:"))
	}
	switch {
	case asked.Err != nil:
		status = kit.Banner(style.Danger, kit.Said(asked.Err))
	case stage == "pending":
		status = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Waiting for the code to reach the shared bot")}})
	case stage == "refused":
		status = kit.Banner(style.Danger, kit.Or(asked.Value.GetReason(), kit.T("The connector refused the code.")))
	case stage == "inactive":
		status = kit.Banner(style.Success, kit.T("The code is no longer active. It was used, or it has expired."))
	default:
		status = kit.Loading("")
	}
	return component.Col(component.Props{Gap: 1},
		what,
		kit.Strong(kit.Or(code.GetCommand(), code.GetCode())),
		kit.Facts(
			kit.Fact{Label: kit.T("Chat app"), Value: kit.Humanize(code.GetPlatform())},
			kit.Fact{Label: kit.T("Shared bot"), Value: code.GetBotUrl()},
			kit.Fact{Label: kit.T("Expires"), Value: when(code.GetExpiresAt())},
		),
		status,
		kit.Buttons(
			kit.Action{Label: kit.T("Copy"), Primary: true, Do: func() { env.Copy(kit.Or(code.GetCommand(), code.GetCode())) }},
			kit.Action{Label: kit.T("Open the bot"), Hidden: code.GetBotUrl() == "", Do: func() { env.OpenLink(code.GetBotUrl()) }},
			kit.Action{Label: kit.T("Close"), Do: props.shut},
		),
	)
})
