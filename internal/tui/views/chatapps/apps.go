package chatapps

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// appsProps are the props of appsTab.
type appsProps struct {
	known
	name  string                 // Chat app to select first
	first *state.RefObject[bool] // True until one of the view's tables takes the focus
}

// appsTab is the table of chat apps and their connection states.
var appsTab = component.New(func(c *state.Ctx, props appsProps) element.Node {
	env := kit.Use(c)
	r := props.links.Value
	start := ""
	if first, ok := props.row(props.name); ok {
		start = first.name
	}
	selected := state.UseBinding(c, state.Default(start))
	focus := useFocus(c, props.first)
	said := kit.T("%s, %s.",
		kit.N(r.GetConnected(), "%d chat app is connected", "%d chat apps are connected", r.GetConnected()),
		kit.N(r.GetEnabled(), "%d is turned on", "%d are turned on", r.GetEnabled()))
	open := func(r row) { env.Push(r.link.GetTitle(), appPage(r.name)) }
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		kit.Quiet(said),
		component.Responsive(component.Props{Key: "apps", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[row]{
				{Title: kit.T("Chat app"), Width: 20, Text: func(r row) string { return r.link.GetTitle() }},
				{Title: kit.T("Status"), Width: 20, Text: func(r row) string { return r.link.GetStanding() }, Tone: tone},
				{Title: kit.T("Details"), Width: style.Fr(3), Quiet: true, Text: says},
			}
			if size.W >= 96 {
				columns = slices.Insert(columns, 2, kit.Column[row]{Title: kit.T("Home chat"), Width: style.Fr(1),
					Text: func(r row) string { return r.made.GetHome() }})
			}
			return kit.Table(kit.TableProps[row]{
				Label: kit.T("Chat apps"), Items: props.rows, Key: func(r row) string { return r.name }, Selected: selected, Filter: true, Focus: focus,
				Empty: kit.T("This profile has no chat apps."), Columns: columns, OnOpen: open,
				Actions: func(r row) []kit.Action {
					return append(appActions(env, r, false),
						kit.Action{Label: kit.T("Check again"), Key: "r", Run: props.check})
				},
			})
		}),
	)
})

// tone returns the tone for a chat app's state.
func tone(r row) style.Tone {
	switch {
	case r.link.GetState() == gatewayv1.State_STATE_FAILED:
		return style.Danger
	case r.link.GetWaits():
		return style.Warning
	case r.link.GetState() == gatewayv1.State_STATE_CONNECTED:
		return style.Success
	case r.link.GetState() == gatewayv1.State_STATE_CONNECTING, r.link.GetState() == gatewayv1.State_STATE_ELSEWHERE:
		return style.Primary
	}
	return style.Neutral
}

// says returns the most important text about a chat app: the server's note, the problem, the missing settings, the account, or the
// description.
func says(r row) string {
	missing := ""
	if r.link.GetState() == gatewayv1.State_STATE_INCOMPLETE {
		missing = r.made.GetMissing()
	}
	account := ""
	if r.link.GetAccount() != "" {
		account = kit.T("Signed in as %s", r.link.GetAccount())
	}
	return kit.Or(r.link.GetNote(), r.link.GetProblem(), missing, account, r.link.GetAbout())
}

// can reports whether a chat app offers an action in its current state.
func can(r row, action gatewayv1.AppAction) bool {
	return slices.Contains(r.link.GetActions(), action)
}

// appActions returns the actions available for a chat app in its current state. The table offers the common actions, and an app's page
// offers all of them.
func appActions(env *kit.Env, r row, all bool) []kit.Action {
	app, title := r.link, r.link.GetTitle()
	failing := app.GetState() == gatewayv1.State_STATE_FAILED
	link := firstLink(app.GetNote())
	return []kit.Action{
		{Label: kit.T("Open the link"), Key: "l", Primary: true, Hidden: link == "", Do: func() { env.OpenLink(link) }},
		{Label: kit.T("Fix"), Key: "f", Primary: true, Hidden: !can(r, gatewayv1.AppAction_APP_ACTION_FIX), Do: func() { fix(env, app) }},
		{Label: kit.T("Turn on"), Key: "o", Primary: all, Hidden: !can(r, gatewayv1.AppAction_APP_ACTION_TURN_ON),
			Run: func(ctx context.Context) error { return turnOn(ctx, env, r) }},
		{Label: kit.T("Turn off"), Key: "o", Tone: style.Danger, Hidden: !can(r, gatewayv1.AppAction_APP_ACTION_TURN_OFF),
			Confirm: kit.T("Turn off %s? The agent stops replying there. Its settings are kept.", title),
			Run: func(ctx context.Context) error {
				_, err := gateway(env).Turn(ctx, &gatewayv1.TurnRequest{App: r.name})
				if err == nil {
					env.Done(kit.T("%s is turned off", title))
				}
				return err
			}},
		{Label: kit.T("Reconnect"), Key: "c", Hidden: !can(r, gatewayv1.AppAction_APP_ACTION_RECONNECT),
			Run: func(ctx context.Context) error {
				_, err := gateway(env).Reconnect(ctx, &gatewayv1.ReconnectRequest{App: r.name, RequestId: uuid.NewString()})
				if err == nil {
					env.Done(kit.T("%s is reconnecting", title))
				}
				return err
			}},
		{Label: kit.T("Stop retrying"), Key: "p", Hidden: !failing || app.GetPaused(),
			Run: func(ctx context.Context) error { return pause(ctx, env, app, true) }},
		{Label: kit.T("Resume retrying"), Key: "p", Hidden: !app.GetPaused(),
			Run: func(ctx context.Context) error { return pause(ctx, env, app, false) }},
		{Label: kit.T("Set up"), Key: "u", Hidden: !r.made.GetMaterial(), Do: func() {
			env.Push(kit.T("Set up %s", title), setupPage(setupProps{app: r.name}))
		}},
		{Label: kit.T("Settings"), Key: "e", Do: func() { env.Open(kit.SettingsView, kit.Or(app.GetSection(), r.made.GetSettings())) }},
		{Label: kit.T("Home chat"), Key: "h", Hidden: !all, Do: func() { pickHome(env, r) }},
		{Label: kit.T("Hand off the session"), Key: "m", Hidden: !all || app.GetState() == gatewayv1.State_STATE_OFF, Do: func() {
			handOver(env, r, nil)
		}},
	}
}

// turnOn turns a chat app on. If settings are missing, it shows a message and offers to open them.
func turnOn(ctx context.Context, env *kit.Env, r row) error {
	_, err := gateway(env).Turn(ctx, &gatewayv1.TurnRequest{App: r.name, On: true})
	if refusal, ok := icebath.RefusalOf(err); ok && refusal.Code == connect.CodeFailedPrecondition {
		env.Confirm(kit.Confirmation{
			Title: kit.T("%s needs its settings first", r.link.GetTitle()), Body: refusal.Message, Tone: style.Warning,
			Yes: kit.T("Open the settings"), No: kit.T("Close"),
			Run: func(context.Context) error {
				env.Open(kit.SettingsView, kit.Or(r.link.GetSection(), r.made.GetSettings()))
				return nil
			},
		})
		return nil
	}
	if err == nil {
		env.Done(kit.T("%s is turned on", r.link.GetTitle()))
	}
	return err
}

// pause stops or resumes reconnecting a chat app after a failure.
func pause(ctx context.Context, env *kit.Env, app *gatewayv1.App, paused bool) error {
	answer, err := gateway(env).Pause(ctx, &gatewayv1.PauseRequest{App: app.GetName(), Paused: paused, RequestId: uuid.NewString()})
	if err == nil {
		env.Notify(style.Success, app.GetTitle(), answer.GetMessage())
	}
	return err
}

// fix asks the server's confirmation question, then fixes a chat app and shows the progress.
func fix(env *kit.Env, app *gatewayv1.App) {
	env.Confirm(kit.Confirmation{
		Title: kit.T("Fix %s", app.GetTitle()), Yes: kit.T("Fix it"), No: kit.T("Cancel"),
		Body: kit.Or(app.GetFixAsk(), kit.T("Do what %s needs, then reconnect it?", app.GetTitle())),
		Run: func(context.Context) error {
			env.Task(kit.Task{Title: kit.T("Fix %s", app.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Fixing %s", app.GetTitle()), 0, 0)
				stream, err := gateway(env).Fix(ctx, &gatewayv1.FixRequest{App: app.GetName(), Consented: true})
				if err != nil {
					return err
				}
				return kit.Each(stream, func(m *gatewayv1.FixResponse) {
					if m.GetProgress() != "" {
						log.Line(m.GetProgress())
					}
					if m.GetSaid() != "" {
						log.Say(style.Success, m.GetSaid())
					}
				})
			}})
			return nil
		},
	})
}

// addresses finds the web addresses in a text.
var addresses = regexp.MustCompile(`https?://[^\s<>"')\]]+`)

// firstLink returns the first web address in a text, without any punctuation after it.
func firstLink(said string) string {
	return strings.TrimRight(addresses.FindString(said), ".,;:!?")
}

// homeKey returns the key for an app's home chat setting.
func homeKey(r row) string {
	return kit.Or(r.link.GetSection(), r.made.GetSettings()) + ".home_channel"
}

// pickHome asks for an app's home chat and saves it.
func pickHome(env *kit.Env, r row) {
	env.PickOption(kit.OptionPick{
		Title: kit.T("Home chat for %s", r.link.GetTitle()), Picks: "chat:" + r.name, Key: homeKey(r),
		Pick: func(ctx context.Context, o *configv1.Option) error { return setHome(ctx, env, r, o.GetValue()) },
	})
}

// setHome saves an app's home chat. An empty address removes it.
func setHome(ctx context.Context, env *kit.Env, r row, address string) error {
	if _, err := env.Client.SaveSettings(ctx, icebath.SettingsSave{
		Values: []icebath.SettingValue{{Key: homeKey(r), Value: address}},
	}); err != nil {
		return err
	}
	said := kit.T("%s sends scheduled jobs and notices to %s.", r.link.GetTitle(), address)
	if address == "" {
		said = kit.T("%s has no home chat.", r.link.GetTitle())
	}
	env.Notify(style.Success, kit.T("Home chat saved"), said)
	return nil
}
