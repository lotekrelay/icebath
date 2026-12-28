package runs

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// targetsProps are the props of targetsTab.
type targetsProps struct {
	profile   string
	addresses string // Addresses to check at first
}

// targetsTab lists the kinds of delivery destinations, and checks addresses while the user types.
var targetsTab = component.New(func(c *state.Ctx, props targetsProps) element.Node {
	env := kit.Use(c)
	addresses := state.UseBinding(c, state.Default(props.addresses))
	kinds := kit.UseQuery(c, func(ctx context.Context) (*runnerv1.TargetsResponse, error) {
		return runner(env).Targets(ctx, &runnerv1.TargetsRequest{Profile: props.profile})
	}, props.profile)
	use := func(address string) { addresses.Set(addAddress(addresses.Get(), address)) }
	choose := func() {
		env.Go(kit.T("Choose a destination"), func(ctx context.Context) error {
			answer, err := configv1connect.NewConfigServiceClient(env.Conn()).Options(ctx, &configv1.OptionsRequest{
				Profile: props.profile, Picks: "deliver",
			})
			if err != nil {
				return err
			}
			options := make([]kit.Choice, len(answer.GetOptions()))
			for i, o := range answer.GetOptions() {
				options[i] = kit.Choice{Value: o.GetValue(), Label: o.GetTitle(), About: o.GetDescription(), Badge: o.GetBadge(),
					Group: o.GetGroup(), Disabled: o.GetUnavailable()}
			}
			env.Choose(kit.Choosing{Title: kit.T("Choose a destination"), Options: options, Custom: answer.GetAllowCustom(),
				Pick: func(_ context.Context, value string) error {
					use(value)
					return nil
				}})
			return nil
		})
	}
	return column(
		withPick(kit.T("Addresses to check"), kit.T("Separate addresses with commas, like in the settings for a scheduled job or a webhook."),
			"notice, file:~/digest.md", addresses, choose),
		check(checkProps{profile: props.profile, addresses: addresses.Get()}),
		kit.Load(kinds, func(r *runnerv1.TargetsResponse) element.Node {
			return kit.Table(kit.TableProps[*runnerv1.Target]{
				Label: kit.T("Kinds of destinations"), Items: r.GetTargets(), Key: (*runnerv1.Target).GetKind,
				Selected: firstRow(r.GetTargets(), (*runnerv1.Target).GetKind),
				Columns: []kit.Column[*runnerv1.Target]{
					{Title: kit.T("Destination"), Width: 14, Text: (*runnerv1.Target).GetTitle},
					{Title: kit.T("Address"), Width: style.Fr(2), Text: targetForm},
					{Title: kit.T("Description"), Width: style.Fr(3), Quiet: true, Text: (*runnerv1.Target).GetAbout},
				},
				OnOpen: func(t *runnerv1.Target) { use(targetStart(t)) },
				Actions: func(t *runnerv1.Target) []kit.Action {
					return []kit.Action{{Label: kit.T("Add to the addresses"), Key: "a", Do: func() { use(targetStart(t)) }}}
				},
			})
		}))
})

// targetStart returns the start of an address for a kind of destination.
func targetStart(t *runnerv1.Target) string {
	if t.GetRest() == "" {
		return t.GetKind()
	}
	return t.GetKind() + ":"
}

// targetForm returns the address format for a kind of destination.
func targetForm(t *runnerv1.Target) string {
	if t.GetRest() == "" {
		return t.GetKind()
	}
	return t.GetKind() + ":<" + t.GetRest() + ">"
}

// addAddress adds an address to a comma-separated list. If the list already has the address, it moves to the end.
func addAddress(list, address string) string {
	var all []string
	for _, a := range strings.Split(list, ",") {
		if a = strings.TrimSpace(a); a != "" && a != address {
			all = append(all, a)
		}
	}
	return strings.Join(append(all, address), ", ")
}

// checkProps are the props of check.
type checkProps struct{ profile, addresses string }

// check shows each address's destination, or the reason why it cannot receive deliveries.
var check = component.New(func(c *state.Ctx, props checkProps) element.Node {
	env := kit.Use(c)
	written := state.UseDebounce(c, strings.TrimSpace(props.addresses), 300*time.Millisecond)
	checked := kit.UseQuery(c, func(ctx context.Context) (*runnerv1.CheckResponse, error) {
		if written == "" {
			return nil, nil
		}
		return runner(env).Check(ctx, &runnerv1.CheckRequest{Profile: props.profile, Addresses: written})
	}, props.profile, written)
	r := checked.Value
	switch {
	case strings.TrimSpace(props.addresses) == "":
		return kit.Quiet(kit.T("Enter an address to see whether results can be delivered there."))
	case checked.Err != nil:
		return kit.Toned(kit.Said(checked.Err), style.Danger)
	case r == nil:
		return kit.Quiet(kit.T("Checking the addresses"))
	}
	facts := make([]kit.Fact, 0, len(r.GetAddresses())+1)
	for _, a := range r.GetAddresses() {
		f := kit.Fact{Label: a.GetAddress(), Value: kit.T("Results can go to %s.", kit.Or(a.GetShown(), a.GetAddress())), Tone: style.Success}
		if a.GetProblem() != "" {
			f.Value, f.Tone = a.GetProblem(), style.Danger
		}
		facts = append(facts, f)
	}
	if len(facts) == 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Problem"), Value: r.GetProblem(), Tone: style.Danger})
	}
	return kit.Facts(append(facts, kit.Fact{Label: kit.T("Listed as"), Value: r.GetMarks(),
		Hint: kit.T("The matching choice in the list of destinations.")})...)
})

// goneProps are the props of goneTab.
type goneProps struct {
	profile  string
	gone     kit.Query[*runnerv1.DeadTargetsResponse]
	selected string // Destination to select at first, or to suggest for reviving
}

// goneTab lists the destinations that deliveries skip because they were permanently refused there.
var goneTab = component.New(func(c *state.Ctx, props goneProps) element.Node {
	env := kit.Use(c)
	revive := func(ctx context.Context, target string) error {
		answer, err := runner(env).Revive(ctx, &runnerv1.ReviveRequest{Profile: props.profile, Target: target, RequestId: uuid.NewString()})
		if err == nil {
			env.Notify(style.Success, target, answer.GetDone())
			props.gone.Reload()
		}
		return err
	}
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("A chat is marked as gone after it is deleted, or after the bot is removed or blocked there. Deliveries skip it until the mark expires or you revive it."),
		Actions: []kit.Action{
			{Label: kit.T("Revive an address"), Key: "a", Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Revive an address"), Label: kit.T("Address"), Value: props.selected, Yes: kit.T("Revive"),
					Hint:   kit.T("The address for a destination marked as gone, such as telegram:12345."),
					Submit: revive,
				})
			}},
			{Label: kit.T("Reload"), Key: "r", Do: props.gone.Reload},
		},
	},
		kit.Load(props.gone, func(r *runnerv1.DeadTargetsResponse) element.Node {
			all := r.GetTargets()
			selected := firstRow(all, (*runnerv1.DeadTarget).GetKey)
			for _, t := range all {
				if props.selected != "" && (t.GetKey() == props.selected || t.GetAddress() == props.selected) {
					selected = state.Default(t.GetKey())
				}
			}
			return lead(len(all), kit.Table(kit.TableProps[*runnerv1.DeadTarget]{
				Label: kit.T("Gone destinations"), Items: all, Key: (*runnerv1.DeadTarget).GetKey, Selected: selected,
				Empty: kit.T("No destination is marked as gone."),
				Columns: []kit.Column[*runnerv1.DeadTarget]{
					{Title: kit.T("Destination"), Width: style.Fr(2), Text: (*runnerv1.DeadTarget).GetKey},
					{Title: kit.T("Marked"), Width: 17, Text: func(t *runnerv1.DeadTarget) string { return short(t.GetMarked()) }},
					{Title: kit.T("Next try"), Width: 17, Text: func(t *runnerv1.DeadTarget) string { return short(t.GetExpires()) }},
					{Title: kit.T("Why"), Width: style.Fr(3), Quiet: true, Text: (*runnerv1.DeadTarget).GetReason},
				},
				OnOpen: func(t *runnerv1.DeadTarget) {
					env.Show(t.GetKey(), kit.Facts(
						kit.Fact{Label: kit.T("Why"), Value: t.GetReason(), Tone: style.Danger},
						kit.Fact{Label: kit.T("Address"), Value: t.GetAddress()},
						kit.Fact{Label: kit.T("Kind"), Value: t.GetKind()},
						kit.Fact{Label: kit.T("Chat"), Value: t.GetChat()},
						kit.Fact{Label: kit.T("Marked"), Value: when(t.GetMarked())},
						kit.Fact{Label: kit.T("Next try"), Value: when(t.GetExpires())},
					))
				},
				Actions: func(t *runnerv1.DeadTarget) []kit.Action {
					return []kit.Action{{Label: kit.T("Revive"), Key: "v", Tone: style.Success,
						Run: func(ctx context.Context) error { return revive(ctx, t.GetKey()) }}}
				},
			}))
		}))
})
