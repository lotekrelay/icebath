package hooks

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the incoming webhooks view and on a webhook's page.
const (
	tabRoutes        = "webhooks"
	tabDeliveries    = "deliveries"
	tabSubscriptions = "subscriptions"
	tabListener      = "listener"
	tabOverview      = "overview"
	tabSigning       = "signing"
)

// settingListener is the settings section that turns receiving events on and off.
const settingListener = "webhook_listener"

// routePlace is a place in the incoming webhooks view that an argument opens.
type routePlace struct {
	Tab  string // Tab to start on, in the view or on a webhook's page
	Name string // Webhook to show instead of the tabs, or a new webhook's initial name
	Mode string // How to show that webhook. A new webhook can have an empty name.
}

// parseWebhooks reads the argument to /webhooks: a verb followed by a webhook name.
func parseWebhooks(arg string) routePlace {
	words := wordsOf(arg)
	name := strings.ToLower(wordAt(words, 1))
	page := func(tab, mode string) routePlace {
		if name == "" {
			return routePlace{Tab: tabRoutes}
		}
		return routePlace{Tab: tab, Name: name, Mode: mode}
	}
	switch strings.ToLower(wordAt(words, 0)) {
	case "show", "enable", "disable", "test", "remove", "rm", "delete":
		return page(tabOverview, modeShow)
	case "sign", "rotate":
		return page(tabSigning, modeShow)
	case "edit":
		return page(tabOverview, modeEdit)
	case "add", "create":
		return routePlace{Tab: tabOverview, Name: name, Mode: modeNew}
	case "events":
		if name == "" {
			return routePlace{Tab: tabDeliveries}
		}
		return page(tabDeliveries, modeShow)
	case "renew":
		return routePlace{Tab: tabSubscriptions}
	}
	return routePlace{Tab: tabRoutes}
}

// useWebhooks follows a profile's incoming webhooks and their listener.
func useWebhooks(c *state.Ctx, d desk) kit.Query[*webhooksv1.ListResponse] {
	return kit.UseFollow(c, func(ctx context.Context, each func(*webhooksv1.ListResponse)) *icebath.Follower {
		return d.env.Client.FollowWebhooks(ctx, &webhooksv1.ListRequest{Profile: d.profile}, each, icebath.FollowOptions{}).Follower
	}, d.profile)
}

// webhooksView is the incoming webhooks view. It shows its tabs, or a single webhook if the argument selects it.
var webhooksView = component.New(func(c *state.Ctx, arg string) element.Node {
	profile, rest := profileOf(arg)
	d := desk{env: kit.Use(c), profile: profile}
	at, goTo := state.UseState(c, parseWebhooks(rest))
	listed := useWebhooks(c, d)
	if at.Name != "" || at.Mode == modeNew {
		home := func() { goTo(routePlace{Tab: tabRoutes}) }
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{{Label: kit.T("All webhooks"), Key: "b", Do: home}}},
			routePage(routePageProps{desk: d, name: at.Name, mode: at.Mode, tab: at.Tab, leave: home}))
	}
	about := kit.T("Other services post events to these addresses. Each event starts the agent, sends a message or runs a scheduled job.")
	if profile != "" {
		about = kit.T("Incoming webhooks in the profile %s.", profile)
	}
	return kit.Body(kit.BodyProps{About: about}, kit.Load(listed, func(r *webhooksv1.ListResponse) element.Node {
		return kit.Tabs(at.Tab,
			kit.Tab{ID: tabRoutes, Label: kit.T("Webhooks"), Badge: count(len(r.GetHooks())),
				Content: routesTab(routesProps{desk: d, listed: r, reload: listed.Reload})},
			kit.Tab{ID: tabDeliveries, Label: kit.T("Deliveries"), Content: deliveriesTab(deliveriesProps{desk: d})},
			kit.Tab{ID: tabSubscriptions, Label: kit.T("Subscriptions"), Badge: count(len(r.GetOwners())),
				Content: ownersTab(ownersProps{desk: d, listed: r})},
			kit.Tab{ID: tabListener, Label: kit.T("Listener"), Content: listenerTab(ownersProps{desk: d, listed: r})},
		)
	}))
})

// routesProps are the props for routesTab.
type routesProps struct {
	desk
	listed *webhooksv1.ListResponse
	reload func()
}

// routesTab is the incoming webhook table.
var routesTab = component.New(func(c *state.Ctx, props routesProps) element.Node {
	r := props.listed
	selected, _ := useRow(c, "", r.GetHooks(), (*webhooksv1.Hook).GetName)
	open := func(title string, p routePageProps) {
		p.desk, p.leave = props.desk, func() { props.env.Back() }
		props.env.Push(title, routePage(p))
	}
	var off element.Node
	if said, tone := listening(r.GetListener()); tone != style.Success {
		off = kit.Banner(tone, said)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("New webhook"), Key: "a", Primary: true, Do: func() { open(kit.T("New webhook"), routePageProps{mode: modeNew}) }},
		{Label: kit.T("Listener settings"), Key: "s", Do: func() { props.settings(settingListener) }},
		{Label: kit.T("Reload"), Key: "r", Run: func(ctx context.Context) error {
			if _, err := props.webhooks().List(ctx, &webhooksv1.ListRequest{Profile: props.profile}); err != nil {
				return err
			}
			props.reload()
			return nil
		}},
	}},
		off,
		component.Responsive(component.Props{Key: "webhooks", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*webhooksv1.Hook]{
				{Title: kit.T("State"), Width: 9, Text: func(h *webhooksv1.Hook) string { return first(routeState(h)) },
					Tone: func(h *webhooksv1.Hook) style.Tone { return second(routeState(h)) }},
				{Title: kit.T("Name"), Width: style.Fr(2), Text: (*webhooksv1.Hook).GetName},
				{Title: kit.T("Events"), Width: style.Fr(2), Text: routeEvents},
				{Title: kit.T("Action"), Width: 18, Text: routeDoes},
				{Title: kit.T("Delivers to"), Width: style.Fr(2), Text: (*webhooksv1.Hook).GetDeliverShown},
			}
			if size.W >= 90 {
				columns = append(columns, kit.Column[*webhooksv1.Hook]{Title: kit.T("About"), Width: style.Fr(2), Quiet: true,
					Text: (*webhooksv1.Hook).GetDescription})
			}
			return kit.Table(kit.TableProps[*webhooksv1.Hook]{
				Label: kit.T("Webhooks"), Items: r.GetHooks(), Key: (*webhooksv1.Hook).GetName, Selected: selected,
				Filter: len(r.GetHooks()) > 8, Columns: columns,
				Empty:  kit.T("There are no incoming webhooks. Add a webhook to get an address and a secret for the service that posts the events."),
				OnOpen: func(h *webhooksv1.Hook) { open(h.GetName(), routePageProps{name: h.GetName(), tab: tabOverview}) },
				Actions: func(h *webhooksv1.Hook) []kit.Action {
					return routeActions(props.desk, h, false, func() { open(h.GetName(), routePageProps{name: h.GetName(), mode: modeEdit}) }, nil)
				},
			})
		}),
	)
})

// listening returns whether events reach icebath and the tone for it.
func listening(l *webhooksv1.Listener) (string, style.Tone) {
	switch {
	case l.GetProblem() != "":
		return kit.T("The listener cannot receive events. %s", l.GetProblem()), style.Danger
	case !l.GetEnabled():
		return kit.T("The listener is turned off, so events do not arrive. Tests still work."), style.Warning
	case !l.GetListening():
		return kit.T("The listener is turned on, but no icebath on this computer is listening."), style.Warning
	case !l.GetServed():
		return kit.T("The listener receives events, but no icebath serves this profile, so they are not handled."), style.Warning
	}
	return kit.T("The listener receives events."), style.Success
}

// routeState returns whether a webhook accepts events and the tone for it.
func routeState(h *webhooksv1.Hook) (string, style.Tone) {
	switch {
	case h.GetProblem() != "":
		return kit.T("Problem"), style.Danger
	case h.GetDisabled():
		return kit.T("Off"), style.Neutral
	}
	return kit.T("On"), style.Success
}

// routeEvents lists the events that a webhook accepts.
func routeEvents(h *webhooksv1.Hook) string {
	return kit.Or(strings.Join(slices.Concat(h.GetEvents(), h.GetResources()), ", "), kit.T("Every event"))
}

// routeDoes says what a webhook does with an event.
func routeDoes(h *webhooksv1.Hook) string {
	switch {
	case h.GetCronJob() != "":
		return kit.T("Runs a job")
	case h.GetDeliverOnly():
		return kit.T("Sends a message")
	}
	return kit.T("Starts the agent")
}

// fixed returns the reason why a webhook cannot be changed here. It returns an empty string when the webhook is editable.
func fixed(h *webhooksv1.Hook) string {
	if h.GetManaged() != "" {
		return h.GetManaged()
	}
	if h.GetDeclared() {
		return kit.T("It is defined in the settings at %s. Change it there.", h.GetSetting())
	}
	return ""
}

// routeActions returns the actions for an incoming webhook. The webhook's page sets all to show every action. The function edit opens
// the webhook's editor, and leave is called after the webhook is removed.
func routeActions(d desk, h *webhooksv1.Hook, all bool, edit, leave func()) []kit.Action {
	name, still := h.GetName(), fixed(h) != ""
	turn := kit.T("Turn off")
	if h.GetDisabled() {
		turn = kit.T("Turn on")
	}
	return []kit.Action{
		{Label: kit.T("Test"), Key: "t", Do: func() { testRoute(d, h) }},
		{Label: kit.T("Edit"), Key: "e", Hidden: still, Do: edit},
		{Label: turn, Key: "o", Hidden: still, Run: func(ctx context.Context) error {
			next := proto.CloneOf(h)
			next.Disabled = !h.GetDisabled()
			_, err := d.webhooks().Save(ctx, &webhooksv1.SaveRequest{
				Profile: d.profile, Original: name, Hook: next, Revision: h.GetRevision(), RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			if next.GetDisabled() {
				d.env.Done(kit.T("%s refuses events", name))
			} else {
				d.env.Done(kit.T("%s accepts events", name))
			}
			return nil
		}},
		{Label: kit.T("New secret"), Key: "n", Hidden: still || h.GetUnsigned(), Confirm: kit.T(
			"Give %s a new secret? The sender has to use it afterwards. The old secret still works for a while, so you have time to update the sender.", name),
			Run: func(ctx context.Context) error {
				answer, err := d.webhooks().Rotate(ctx, &webhooksv1.NameRequest{Profile: d.profile, Name: name, RequestId: uuid.NewString()})
				if err == nil {
					showSecret(d.env, answer)
				}
				return err
			}},
		{Label: kit.T("Copy the address"), Key: "y", Hidden: !all || h.GetUrl() == "", Do: func() { d.env.Copy(h.GetUrl()) }},
		{Label: kit.T("Renew"), Key: "u", Hidden: h.GetRenewalOwner() == "", Run: func(ctx context.Context) error {
			return renew(ctx, d, h.GetRenewalOwner())
		}},
		{Label: kit.T("Open in the settings"), Key: "s", Hidden: !all || h.GetSetting() == "", Do: func() { d.settings(h.GetSetting()) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: still, Confirm: kit.T(
			"Remove the webhook %s? Its address stops working, its secret and deliveries are deleted, and its runs are stopped.", name),
			Run: func(ctx context.Context) error {
				_, err := d.webhooks().Remove(ctx, &webhooksv1.NameRequest{Profile: d.profile, Name: name, RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				d.env.Done(kit.T("%s is removed", name))
				if leave != nil {
					leave()
				}
				return nil
			}},
	}
}

// showSecret shows a webhook's secret and explains how the sender uses it. The server sends the secret only once.
func showSecret(env *kit.Env, r *webhooksv1.SaveResponse) {
	h := r.GetHook()
	secret := r.GetSecret()
	if secret == "" {
		env.Done(kit.T("%s has a new secret", h.GetName()))
		return
	}
	env.Show(kit.T("Secret for %s", h.GetName()), component.Col(component.Props{Gap: 1},
		kit.Banner(style.Warning, kit.T("Copy the secret and give it to the sender. It is not shown again.")),
		kit.Facts(kit.Fact{Label: kit.T("Secret"), Value: secret}, kit.Fact{Label: kit.T("Address"), Value: h.GetUrl()}),
		kit.Buttons(kit.Action{Label: kit.T("Copy the secret"), Primary: true, Do: func() { env.Copy(secret) }},
			kit.Action{Label: kit.T("Copy the address"), Do: func() { env.Copy(h.GetUrl()) }}),
		senderView(h),
	))
}

// senderView explains how a sender signs its events for a webhook.
func senderView(h *webhooksv1.Hook) element.Node {
	if len(h.GetSender()) == 0 {
		return nil
	}
	all := make([]element.Node, len(h.GetSender()))
	for i, line := range h.GetSender() {
		all[i] = component.Text(line)
	}
	return kit.Section(kit.T("Sender setup"), all...)
}

// testRoute asks for a sample event, posts it to a webhook and shows the answer and the resulting delivery.
func testRoute(d desk, h *webhooksv1.Hook) {
	title := kit.T("Test %s", h.GetName())
	d.env.Ask(title, kit.FormProps{
		Message: &webhooksv1.TestRequest{Profile: d.profile, Name: h.GetName()},
		Only:    []string{"event", "payload"}, Lines: []string{"payload"}, Yes: kit.T("Send"),
		Labels: map[string]string{"event": kit.T("Event"), "payload": kit.T("Content")},
		Hints: map[string]string{
			"event":   kit.T("The event's type. Leave it empty for the first type that the webhook accepts."),
			"payload": kit.T("The event's content as JSON. Leave it empty for a small sample. The test does everything that a real event does."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.webhooks().Test(ctx, m.(*webhooksv1.TestRequest))
			if err != nil {
				return err
			}
			tone := style.Success
			if answer.GetStatus() >= 300 {
				tone = style.Danger
			}
			facts := []kit.Fact{
				{Label: kit.T("HTTP status"), Value: numberText(answer.GetStatus()), Tone: tone},
				{Label: kit.T("Answer"), Value: answer.GetAnswer()},
				{Label: kit.T("Note"), Value: answer.GetNote()},
			}
			var made element.Node
			// The test's answer is useful without the delivery, so it shows even when the deliveries cannot be read.
			if past, err := d.webhooks().Deliveries(ctx, &webhooksv1.DeliveriesRequest{Profile: d.profile, Name: h.GetName()}); err == nil &&
				len(past.GetDeliveries()) > 0 {
				made = kit.Section(kit.T("Resulting delivery"), kit.Facts(deliveryFacts(past.GetDeliveries()[0])...))
			}
			d.env.Show(title, component.Col(component.Props{Gap: 1}, kit.Facts(facts...), made))
			return nil
		},
	})
}

// listenerTab shows whether events reach icebath, and where.
var listenerTab = component.New(func(c *state.Ctx, props ownersProps) element.Node {
	l := props.listed.GetListener()
	said, tone := listening(l)
	where := ""
	if l.GetListening() {
		where = kit.T("Another icebath on this computer")
		if l.GetHere() {
			where = kit.T("This server")
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Listener settings"), Key: "s", Primary: !l.GetEnabled(), Do: func() { props.settings(settingListener) }},
		{Label: kit.T("Webhook settings"), Key: "w", Do: func() { props.settings("webhooks") }},
	}},
		kit.Banner(tone, said),
		kit.Facts(
			kit.Fact{Label: kit.T("Turned on"), Value: kit.Or(yes(l.GetEnabled()), kit.T("No"))},
			kit.Fact{Label: kit.T("Listening"), Value: kit.Or(where, kit.T("Nothing"))},
			kit.Fact{Label: kit.T("Local address"), Value: l.GetAddress()},
			kit.Fact{Label: kit.T("Webhook addresses"), Value: l.GetBase(), Hint: kit.T("Every webhook address starts with this.")},
			kit.Fact{Label: kit.T("Handles events"), Value: kit.Or(yes(l.GetServed()), kit.T("No"))},
		),
		kit.Quiet(kit.T(
			"One listener receives the events for every profile. Other computers can reach it only through a tunnel or a proxy. Enter that address in the settings.")),
	)
})

// ownersProps are the props for ownersTab and listenerTab.
type ownersProps struct {
	desk
	listed *webhooksv1.ListResponse
}

// ownersTab lists everything that keeps subscriptions with other services, and renews them.
var ownersTab = component.New(func(c *state.Ctx, props ownersProps) element.Node {
	owners := props.listed.GetOwners()
	return kit.Body(kit.BodyProps{Plain: true,
		About: kit.T(
			"Some services, such as Microsoft Graph, send events only while a subscription is active. icebath renews subscriptions automatically, and you can renew them here right away."),
		Actions: []kit.Action{{Label: kit.T("Renew all"), Key: "a", Primary: true, Disabled: len(owners) == 0,
			Run: func(ctx context.Context) error { return renew(ctx, props.desk, "") }}},
	},
		kit.Table(kit.TableProps[*webhooksv1.Owner]{
			Label: kit.T("Subscriptions"), Items: owners, Key: (*webhooksv1.Owner).GetKey,
			Empty: kit.T("There are no subscriptions in this profile."),
			Columns: []kit.Column[*webhooksv1.Owner]{
				{Title: kit.T("For"), Width: style.Fr(2), Text: (*webhooksv1.Owner).GetTitle},
				{Title: kit.T("Webhook"), Width: style.Fr(2), Text: func(o *webhooksv1.Owner) string {
					for _, h := range props.listed.GetHooks() {
						if h.GetRenewalOwner() == o.GetKey() {
							return h.GetName()
						}
					}
					return "-"
				}},
			},
			Actions: func(o *webhooksv1.Owner) []kit.Action {
				return []kit.Action{{Label: kit.T("Renew"), Key: "u", Run: func(ctx context.Context) error {
					return renew(ctx, props.desk, o.GetKey())
				}}}
			},
		}),
	)
})

// renew renews an owner's subscriptions and shows the results. An empty owner renews all subscriptions.
func renew(ctx context.Context, d desk, owner string) error {
	answer, err := d.webhooks().Renew(ctx, &webhooksv1.RenewRequest{Profile: d.profile, Owner: owner, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	list := func(label string, all []string, tone style.Tone) kit.Fact {
		return kit.Fact{Label: label, Value: strings.Join(all, "\n"), Tone: tone}
	}
	var details element.Node
	if all := answer.GetHook().GetDetails(); len(all) > 0 {
		details = kit.Section(answer.GetHook().GetName(), component.Text(strings.Join(all, "\n")))
	}
	d.env.Show(kit.T("Subscriptions renewed"), component.Col(component.Props{Gap: 1},
		component.Text(answer.GetSaid()),
		kit.Facts(
			list(kit.T("Renewed"), answer.GetRenewed(), style.Success),
			list(kit.T("Created again"), answer.GetCreated(), style.Success),
			list(kit.T("Removed"), answer.GetRemoved(), style.Neutral),
			list(kit.T("Missing"), answer.GetLost(), style.Warning),
			list(kit.T("Problems"), answer.GetProblems(), style.Danger),
		), details))
	return nil
}
