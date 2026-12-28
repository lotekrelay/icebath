package hooks

import (
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// routePageProps are the props for routePage.
type routePageProps struct {
	desk
	name  string // Webhook name, or a new webhook's initial name
	mode  string
	tab   string // Tab to start on
	leave func() // Leaves the page
}

// routePage is an incoming webhook's page. It follows the webhook, updates when it changes and also shows its editor.
var routePage = component.New(func(c *state.Ctx, props routePageProps) element.Node {
	at, goTo := state.UseState(c, routePlace{Tab: props.tab, Name: props.name, Mode: props.mode})
	show := func(name string) { goTo(routePlace{Tab: tabOverview, Name: name}) }
	return kit.Load(useWebhooks(c, props.desk), func(r *webhooksv1.ListResponse) element.Node {
		if at.Mode == modeNew {
			return routeEditor(routeEditorProps{desk: props.desk, listed: r, name: at.Name, done: show, cancel: props.leave})
		}
		i := slices.IndexFunc(r.GetHooks(), func(h *webhooksv1.Hook) bool { return h.GetName() == at.Name })
		if i < 0 {
			return kit.Empty(kit.T("There is no webhook with the name %s.", at.Name), kit.Action{Label: kit.T("Back"), Do: props.leave})
		}
		h := r.GetHooks()[i]
		if at.Mode == modeEdit && fixed(h) == "" {
			cancel := func() { show(at.Name) }
			if props.mode == modeEdit {
				cancel = props.leave
			}
			return routeEditor(routeEditorProps{desk: props.desk, listed: r, hook: h, done: show, cancel: cancel})
		}
		words, tone := routeState(h)
		edit := func() { goTo(routePlace{Tab: tabOverview, Name: at.Name, Mode: modeEdit}) }
		return kit.Body(kit.BodyProps{Group: kit.T("This webhook"), Actions: routeActions(props.desk, h, true, edit, props.leave)},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.Strong(h.GetName()), kit.Badge(words, tone), kit.Quiet(h.GetDescription())),
			kit.Tabs(at.Tab,
				kit.Tab{ID: tabOverview, Label: kit.T("Overview"), Content: routeOverview(r, h)},
				kit.Tab{ID: tabSigning, Label: kit.T("Signing"), Content: routeSigning(r, h)},
				kit.Tab{ID: tabDeliveries, Label: kit.T("Deliveries"), Content: deliveriesTab(deliveriesProps{desk: props.desk, name: h.GetName()})},
			))
	})
})

// kindOf returns the details for a webhook kind. If the server does not list the kind, only its name is set.
func kindOf(r *webhooksv1.ListResponse, name string) *webhooksv1.Kind {
	for _, k := range r.GetKinds() {
		if k.GetName() == name {
			return k
		}
	}
	return &webhooksv1.Kind{Name: name, Title: name}
}

// routeOverview shows which events a webhook accepts and what it does with them.
func routeOverview(r *webhooksv1.ListResponse, h *webhooksv1.Hook) element.Node {
	tools := ""
	if h.GetRestricted() {
		tools = kit.Or(strings.Join(h.GetToolsets(), ", "), kit.T("None"))
	}
	group := ""
	if h.GetCoalesceKey() != "" {
		group = kit.T("Events with the same %s become one run.", h.GetCoalesceKey())
		if h.GetCoalesceWindow() > 0 {
			group += " " + kit.T("It starts %s after the last event.", seconds(h.GetCoalesceWindow()))
		}
		if h.GetCoalesceMaxWait() > 0 {
			group += " " + kit.T("It waits at most %s.", seconds(h.GetCoalesceMaxWait()))
		}
	}
	mirror := ""
	if h.GetMirror() {
		mirror = kit.T("The message becomes part of the chat that receives it, so a reply can refer to it.")
	}
	facts := kit.Facts(
		kit.Fact{Label: kit.T("Problem"), Value: h.GetProblem(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Cannot be changed"), Value: fixed(h), Tone: style.Warning},
		kit.Fact{Label: kit.T("Address"), Value: h.GetUrl()},
		kit.Fact{Label: kit.T("Kind"), Value: kindOf(r, h.GetKind()).GetTitle()},
		kit.Fact{Label: kit.T("Events"), Value: kit.Or(strings.Join(h.GetEvents(), ", "), kit.T("Every event"))},
		kit.Fact{Label: kit.T("Resources"), Value: strings.Join(h.GetResources(), "\n")},
		kit.Fact{Label: kit.T("Changes"), Value: strings.Join(h.GetChanges(), ", ")},
		kit.Fact{Label: kit.T("Includes the content"), Value: yes(h.GetResourceData())},
		kit.Fact{Label: kit.T("Each event"), Value: routeDoes(h)},
		kit.Fact{Label: kit.T("Job"), Value: kit.Or(h.GetCronTitle(), h.GetCronJob())},
		kit.Fact{Label: kit.T("Delivers to"), Value: h.GetDeliverShown(), Hint: h.GetDeliver()},
		kit.Fact{Label: kit.T("In the chat"), Value: mirror},
		kit.Fact{Label: kit.T("Skills"), Value: strings.Join(h.GetSkills(), ", ")},
		kit.Fact{Label: kit.T("Script"), Value: h.GetScript()},
		kit.Fact{Label: kit.T("Grouping"), Value: group},
		kit.Fact{Label: kit.T("Allowed tools"), Value: tools},
		kit.Fact{Label: kit.T("May write to"), Value: strings.Join(h.GetWritable(), "\n"), Tone: style.Warning},
		kit.Fact{Label: kit.T("Created by the agent"), Value: h.GetAgent()},
		kit.Fact{Label: kit.T("Created"), Value: when(h.GetCreated())},
		kit.Fact{Label: kit.T("Subscriptions"), Value: strings.Join(h.GetDetails(), "\n")},
	)
	var prompt, filters element.Node
	if h.GetPrompt() != "" {
		title := kit.T("Prompt")
		if h.GetDeliverOnly() {
			title = kit.T("Message")
		}
		prompt = kit.Section(title, component.Text(h.GetPrompt()))
	}
	if h.GetFilters() != "" {
		filters = kit.Section(kit.T("Filters"), code("json", indented(h.GetFilters())))
	}
	return scroll(facts, prompt, filters)
}

// routeSigning shows how a webhook's events prove that they come from their sender.
func routeSigning(r *webhooksv1.ListResponse, h *webhooksv1.Hook) element.Node {
	if h.GetUnsigned() {
		return scroll(kit.Banner(style.Warning, kit.T("This webhook accepts events without a signature, but only from this computer.")))
	}
	if len(h.GetSender()) == 0 {
		return scroll(kit.Quiet(kit.T("icebath signs these events, so the sender does not need any setup.")))
	}
	scheme, about, replay := h.GetScheme(), "", ""
	for _, s := range r.GetSchemes() {
		if s.GetName() == h.GetScheme() {
			scheme, about = s.GetTitle(), s.GetAbout()
			if s.GetReplayable() {
				replay = kit.T("The signature does not include the time, so someone who records an event could send it again.")
			}
		}
	}
	old := ""
	if h.GetPreviousUntil() != nil {
		old = kit.T("It still works until %s.", when(h.GetPreviousUntil()))
	}
	return scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("Signature"), Value: scheme},
			kit.Fact{Label: kit.T("Method"), Value: about},
			kit.Fact{Label: kit.T("Weakness"), Value: replay, Tone: style.Warning},
			kit.Fact{Label: kit.T("Old secret"), Value: old, Tone: style.Warning},
			kit.Fact{Label: kit.T("Address"), Value: h.GetUrl()},
		),
		senderView(h),
		kit.Quiet(kit.T("The secret is not shown again. Choose \"New secret\" to replace it.")),
	)
}

// deliveriesProps are the props for deliveriesTab.
type deliveriesProps struct {
	desk
	name string // Webhook to list deliveries for. Empty means all webhooks.
}

// deliveriesTab lists the events that arrived and follows new events.
var deliveriesTab = component.New(func(c *state.Ctx, props deliveriesProps) element.Node {
	followed := kit.UseFollow(c, func(ctx context.Context, each func(*webhooksv1.DeliveriesResponse)) *icebath.Follower {
		return props.env.Client.FollowWebhookDeliveries(ctx, &webhooksv1.DeliveriesRequest{Profile: props.profile, Name: props.name}, each,
			icebath.FollowOptions{}).Follower
	}, props.profile, props.name)
	return kit.Load(followed, func(r *webhooksv1.DeliveriesResponse) element.Node {
		columns := []kit.Column[*webhooksv1.Delivery]{
			{Title: kit.T("Arrived"), Width: 17, Text: func(d *webhooksv1.Delivery) string { return kit.Short(local(d.GetAt())) }},
			{Title: kit.T("Webhook"), Width: style.Fr(2), Text: (*webhooksv1.Delivery).GetHook},
			{Title: kit.T("Event"), Width: style.Fr(2), Text: (*webhooksv1.Delivery).GetEvent},
			{Title: kit.T("Outcome"), Width: 12, Text: func(d *webhooksv1.Delivery) string { return first(deliveryState(d.GetStatus())) },
				Tone: func(d *webhooksv1.Delivery) style.Tone { return second(deliveryState(d.GetStatus())) }},
			{Title: kit.T("Reason"), Width: style.Fr(4), Text: (*webhooksv1.Delivery).GetReason, Quiet: true},
		}
		if props.name != "" {
			columns = slices.Delete(columns, 1, 2)
		}
		open := func(d *webhooksv1.Delivery) {
			props.env.Show(kit.T("Event for %s", d.GetHook()), kit.Facts(deliveryFacts(d)...))
		}
		return kit.Table(kit.TableProps[*webhooksv1.Delivery]{
			Label: kit.T("Deliveries"), Items: r.GetDeliveries(), Key: (*webhooksv1.Delivery).GetId, Columns: columns,
			Filter: len(r.GetDeliveries()) > 8, Empty: kit.T("No event has arrived yet."), OnOpen: open,
			Actions: func(d *webhooksv1.Delivery) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Details"), Key: "v", Do: func() { open(d) }},
					{Label: kit.T("Open the chat"), Key: "c", Hidden: d.GetRun() == "", Run: func(ctx context.Context) error {
						return openRun(ctx, props.desk, d)
					}},
				}
			},
		})
	})
})

// openRun finds the run that an event started and opens its session in the chat.
func openRun(ctx context.Context, d desk, event *webhooksv1.Delivery) error {
	answer, err := runnerv1connect.NewRunnerServiceClient(d.env.Conn()).Runs(ctx, &runnerv1.RunsRequest{
		Profile: d.profile, Source: "webhook", Origin: event.GetHook(), Limit: 500,
	})
	if err != nil {
		return err
	}
	for _, run := range answer.GetRuns() {
		if run.GetAttempt().GetRun() != event.GetRun() {
			continue
		}
		if id := kit.Or(run.GetSession().GetId(), run.GetAttempt().GetSession()); id != "" {
			d.env.OpenSession(id, d.profile)
			return nil
		}
	}
	d.env.Notify(style.Warning, kit.T("There is no chat to open"), kit.T("The run has no chat, or its chat was deleted."))
	return nil
}

// deliveryState returns an event's outcome in words and the tone for it.
func deliveryState(status string) (string, style.Tone) {
	switch status {
	case "received":
		return kit.T("Received"), style.Neutral
	case "accepted":
		return kit.T("Accepted"), style.Success
	case "delivered":
		return kit.T("Delivered"), style.Success
	case "coalesced":
		return kit.T("Grouped"), style.Neutral
	case "held":
		return kit.T("Waiting"), style.Warning
	case "ignored":
		return kit.T("Ignored"), style.Neutral
	case "duplicate":
		return kit.T("Duplicate"), style.Neutral
	case "refused":
		return kit.T("Refused"), style.Danger
	case "failed":
		return kit.T("Failed"), style.Danger
	}
	return kit.Humanize(status), style.Neutral
}

// deliveryFacts lists everything known about an event that arrived.
func deliveryFacts(d *webhooksv1.Delivery) []kit.Fact {
	words, tone := deliveryState(d.GetStatus())
	old := ""
	if d.GetPrevious() {
		old = kit.T("It was signed with the old secret. Give the new secret to the sender.")
	}
	return []kit.Fact{
		{Label: kit.T("Outcome"), Value: words, Tone: tone},
		{Label: kit.T("Reason"), Value: d.GetReason()},
		{Label: kit.T("Event"), Value: d.GetEvent()},
		{Label: kit.T("Arrived"), Value: when(d.GetAt())},
		{Label: kit.T("HTTP status"), Value: numberText(d.GetCode())},
		{Label: kit.T("Signature"), Value: kit.Or(d.GetScheme(), kit.T("None"))},
		{Label: kit.T("Secret"), Value: old, Tone: style.Warning},
		{Label: kit.T("Run"), Value: d.GetRun()},
		{Label: kit.T("Delivery"), Value: d.GetId()},
	}
}
