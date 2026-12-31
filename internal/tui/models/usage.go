package models

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func width(n int) style.Style { return style.Style{Width: style.Cells(n), FlexShrink: off} }

// spans are the periods the page adds up, in days, each with its key.
var spans = []struct {
	days  int32
	label string
	key   string
}{{1, "Today", "t"}, {7, "7 days", "w"}, {30, "30 days", "m"}}

// usage shows how much of each account's limit is spent, and what the models cost.
var usage = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	days, set := state.UseState(c, int32(7))
	pane := state.UseRef[*element.Host](c, nil)
	ui.UseArrival(c, func() ui.Target { return pane.Current })
	limits := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*providerv1.AccountUsage, error) {
		service := providerv1connect.NewProviderServiceClient(conn)
		listed, err := service.List(ctx, &providerv1.ListRequest{})
		if err != nil {
			return nil, err
		}
		var all []*providerv1.AccountUsage
		for _, p := range listed.GetProviders() {
			if !p.GetUsage() || !p.GetReady() {
				continue
			}
			got, err := service.Usage(ctx, &providerv1.UsageRequest{Provider: p.GetName()})
			told := got.GetUsage()
			if err != nil {
				told = &providerv1.AccountUsage{Unavailable: link.Sentence(err)}
			}
			if told != nil {
				told.Provider = p.GetDisplayName()
				all = append(all, told)
			}
		}
		return all, nil
	}).On(c, topic)
	spent := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.InsightsResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Insights(ctx, &sessionsv1.InsightsRequest{Days: days})
	}, days).On(c, link.TopicSessions)
	commands := []ui.Command{ui.Can("Read again", "r", func() { limits.Reload(); spent.Reload() })}
	for _, s := range spans {
		k := ui.Can(s.label, s.key, func() { set(s.days) })
		k.Disabled = s.days == days
		commands = append(commands, k)
	}
	ui.UseCommands(c, commands...)
	return ui.Page([]element.Node{ui.Buttons(false, commands[1:]...), ui.Buttons(false, commands[0])},
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Ref: pane, Label: "Usage and cost", Style: fill}}, component.Col(component.Props{Gap: 1, FlexShrink: off},
			ui.Heading("Limits"), signin.Steady("limits", limits, func(all []*providerv1.AccountUsage) element.Node {
				if len(all) == 0 {
					return ui.Quiet("None of the connected providers reports a limit.")
				}
				each := make([]element.Node, len(all))
				for i, u := range all {
					each[i] = component.Col(component.Props{}, component.Text(u.GetProvider()), windows(words, u))
				}
				return component.Col(component.Props{Gap: 1}, each...)
			}),
			ui.Heading("What the chats used"), signin.Steady("spent"+strconv.Itoa(int(days)), spent, func(i *sessionsv1.InsightsResponse) element.Node { return totals(i) }))), ui.InBrowser("Charts by day and task", "b", "usage", ""))
})

// windows shows the windows of an account's limit, each as a bar where the provider gives a share.
func windows(words *lang.Language, u *providerv1.AccountUsage) element.Node {
	var parts []element.Node
	if u.GetPlan() != "" {
		parts = append(parts, ui.Quiet("Plan: "+u.GetPlan()))
	}
	if u.GetUnavailable() != "" {
		parts = append(parts, ui.Status(ui.Attention, u.GetUnavailable()))
	}
	for _, w := range u.GetWindows() {
		note := w.GetDetail()
		if w.GetResets() != nil {
			if note != "" {
				note += ", "
			}
			note += "starts over in " + words.Span(max(time.Until(w.GetResets().AsTime()), 0).Round(time.Minute))
		}
		var bar element.Node
		if w.Used != nil {
			bar = component.Progress(component.ProgressProps{Props: component.Props{Label: w.GetLabel(), Style: width(24)}, Value: min(w.GetUsed(), 100), Max: 100, ShowPercent: true})
		}
		parts = append(parts, component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, component.Text(w.GetLabel(), ui.Line, width(20)), bar, ui.Quiet(note, ui.Line)))
	}
	for _, line := range u.GetDetails() {
		parts = append(parts, ui.Quiet(line, ui.Prose))
	}
	return component.Col(component.Props{FlexShrink: off}, parts...)
}

func calls(n int64) string {
	if n == 1 {
		return "1 call"
	}
	return strconv.FormatInt(n, 10) + " calls"
}

func dollars(n float64) string { return fmt.Sprintf("$%.2f", n) }

// totals shows what a period came to, then each model's part in it.
func totals(i *sessionsv1.InsightsResponse) element.Node {
	if i.GetCalls() == 0 {
		return ui.Quiet("No chat used a model in this period.")
	}
	cost := ui.Fact{Label: "Estimated cost", Value: dollars(i.GetCost())}
	if i.GetActual() > 0 {
		cost.Notes = append(cost.Notes, dollars(i.GetActual())+" billed, where the provider says so.")
	}
	if i.GetUnpriced() > 0 {
		cost.Notes = append(cost.Notes, "Left out for want of a known price: "+calls(i.GetUnpriced())+".")
	}
	if i.GetIncluded() > 0 {
		cost.Notes = append(cost.Notes, "Covered by a subscription: "+calls(i.GetIncluded())+".")
	}
	facts := []ui.Fact{cost, {Label: "Chats", Value: strconv.FormatInt(i.GetSessions(), 10)}, {Label: "Model calls", Value: strconv.FormatInt(i.GetCalls(), 10)},
		{Label: "Tokens", Value: setup.Count(i.GetInput()) + " in, " + setup.Count(i.GetOutput()) + " out, " + setup.Count(i.GetCached()) + " from the cache"}}
	rows := []element.Node{ui.Sheet(facts...)}
	var each []element.Node
	for _, m := range i.GetModels() {
		each = append(each, component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, component.Text(cmp.Or(m.GetModel(), "Not recorded"), ui.Line, width(30)),
			component.Text(dollars(m.GetCost()), width(9)), ui.Quiet(setup.Count(m.GetInput())+" in, "+setup.Count(m.GetOutput())+" out, "+calls(m.GetCalls()), ui.Line)))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: off}, append(rows, component.Col(component.Props{}, each...))...)
}
