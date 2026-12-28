package bots

import (
	"context"

	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// deliveriesPage shows a bot's deliveries to its teammates as a separate page.
var deliveriesPage = component.New(func(c *state.Ctx, ref string) element.Node {
	live := useBots(c, "", 0)
	return kit.Body(kit.BodyProps{}, kit.Load(live, func(now held) element.Node {
		return deliveriesTab(deliveriesProps{ref: ref, roster: now.roster})
	}))
})

// deliveriesProps are the props for deliveriesTab.
type deliveriesProps struct {
	ref    string                 // Bot to show deliveries for. Empty means this profile's bot.
	roster *botsv1.RosterResponse // The roster. It changes with every message, which reloads the deliveries.
}

// deliveriesTab lists a bot's unanswered messages to its teammates with the state of each delivery.
var deliveriesTab = component.New(func(c *state.Ctx, props deliveriesProps) element.Node {
	env := kit.Use(c)
	picked, setPicked := state.UseState(c, props.ref)
	var senders []component.Choice[string]
	ref := picked
	self, known := "", false
	for _, b := range props.roster.GetBots() {
		if remote(b) {
			continue
		}
		senders = append(senders, component.Choice[string]{
			Item: component.Item{ID: b.GetHandle(), Label: b.GetName(), Description: handle(b.GetHandle())}, Value: b.GetHandle(),
		})
		if b.GetSelf() {
			self = b.GetHandle()
		}
		known = known || b.GetHandle() == picked
	}
	if ref == "" {
		// Start with this profile's bot, or with the first bot in the roster if this profile is not a bot.
		ref = self
		if ref == "" && len(senders) > 0 {
			ref = senders[0].Value
		}
	} else if !known {
		senders = append(senders, component.Choice[string]{Item: component.Item{ID: "asked", Label: ref}, Value: ref})
	}
	listed := kit.UseQuery(c, func(ctx context.Context) (*botsv1.DeliveriesResponse, error) {
		if ref == "" {
			return nil, nil
		}
		return service(env).Deliveries(ctx, &botsv1.DeliveriesRequest{Bot: ref})
	}, ref, props.roster)
	about := kit.T("Unanswered messages from a bot to its teammates here. Failed messages stay listed for a day.")
	if len(senders) == 0 {
		return kit.Body(kit.BodyProps{Plain: true, About: about}, kit.Empty(kit.T("There are no bots here yet, so there are no deliveries.")))
	}
	return kit.Body(kit.BodyProps{
		Plain: true, About: about,
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: listed.Reload}},
	},
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Sent by"), FlexShrink: style.Off}, Value: state.Bind(ref, setPicked),
			},
			Choices: component.Choices[string]{Options: senders},
		}),
		kit.Load(listed, func(r *botsv1.DeliveriesResponse) element.Node {
			return kit.Table(kit.TableProps[*botsv1.Delivery]{
				Label: kit.T("Deliveries"), Group: kit.T("Delivery"), Items: r.GetDeliveries(), Key: (*botsv1.Delivery).GetId,
				Empty:  kit.T("No messages from %s are waiting for an answer.", handle(ref)),
				OnOpen: func(d *botsv1.Delivery) { openMessage(env, d.GetId()) },
				Columns: []kit.Column[*botsv1.Delivery]{
					{Title: kit.T("Teammate"), Width: 16, Text: func(d *botsv1.Delivery) string { return handle(d.GetTargetHandle()) }},
					{Title: kit.T("State"), Width: 20,
						Text: func(d *botsv1.Delivery) string { said, _ := deliveryOf(d); return said },
						Tone: func(d *botsv1.Delivery) style.Tone { _, tone := deliveryOf(d); return tone }},
					{Title: kit.T("Since"), Width: 15, Quiet: true, Text: func(d *botsv1.Delivery) string { return kit.Short(at(d.GetSince())) }},
					{Title: kit.T("Message"), Width: style.Fr(3), Text: (*botsv1.Delivery).GetPreview},
					{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: func(d *botsv1.Delivery) string {
						return whyOf(d.GetReason(), d.GetReasonWords(), d.GetError())
					}},
				},
				Actions: func(d *botsv1.Delivery) []kit.Action {
					failed, waits := d.GetState() == "failed", d.GetState() == "waiting_on_you"
					return []kit.Action{
						{Label: kit.T("Answer in its chat"), Key: "c", Primary: true, Hidden: !waits, Run: func(ctx context.Context) error {
							return openChat(ctx, env, d.GetTargetHandle())
						}},
						{
							Label: kit.T("Stop message"), Key: "x", Tone: style.Danger, Hidden: failed,
							Confirm: kit.T("Stop this message to %s? This ends any reply in progress. Work that is already done is not undone.",
								handle(d.GetTargetHandle())),
							Run: func(ctx context.Context) error {
								defer listed.Reload()
								return stop(ctx, env, d.GetId())
							},
						},
						{
							Label: kit.T("Send again"), Key: "g", Hidden: !failed || d.GetReason() == reasonUnknown,
							Run: func(ctx context.Context) error {
								defer listed.Reload()
								return resend(ctx, env, d.GetId(), nil)
							},
						},
					}
				},
			})
		}),
	)
})
