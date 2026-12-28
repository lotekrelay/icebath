package providers

import (
	"context"
	"fmt"
	"math"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// usage shows the current account's usage and limits from the provider's report.
var usage = component.New(func(c *state.Ctx, props oneProps) element.Node {
	d, p := props.desk, props.provider
	asked := read(c, d, func(ctx context.Context) (*providerv1.UsageResponse, error) {
		return d.api().Usage(ctx, &providerv1.UsageRequest{Provider: p.GetName(), Profile: d.profile})
	}, p.GetName())
	u := asked.Value.GetUsage()
	if u == nil {
		u = p.GetAccountUsage()
	}
	var above, content element.Node
	switch {
	case asked.Err != nil:
		above = kit.Banner(style.Danger, kit.Said(asked.Err))
	case asked.Pending:
		above = component.Spinner(component.SpinnerProps{Label: kit.T("Checking the provider")})
	}
	switch {
	case u != nil:
		content = scroll(usageRows(u)...)
	case asked.Pending || asked.Err != nil:
	case !p.GetUsage():
		content = kit.Quiet(kit.T("This kind of provider does not report account usage."))
	default:
		content = kit.Quiet(kit.T("The provider did not report any usage. Usage is only available with a connected account."))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Refresh"), Key: "r", Disabled: asked.Pending, Do: asked.Reload},
		{Label: kit.T("Show the raw data"), Key: "j", Hidden: u.GetRawJson() == "", Do: func() {
			d.env.Show(kit.T("Raw usage data"), component.CodeBlock(component.CodeBlockProps{Code: u.GetRawJson(), Language: "json"}))
		}},
	}}, above, content)
})

// usageRows shows an account's usage: its plan, and the used percentage for each time window.
func usageRows(u *providerv1.AccountUsage) []element.Node {
	var wrong element.Node
	if u.GetUnavailable() != "" {
		wrong = kit.Banner(style.Warning, u.GetUnavailable())
	}
	rows := []element.Node{wrong, kit.Facts(
		kit.Fact{Label: kit.T("Report"), Value: u.GetTitle()},
		kit.Fact{Label: kit.T("Plan"), Value: u.GetPlan()},
		kit.Fact{Label: kit.T("Updated"), Value: when(u.GetFetched())},
	)}
	for i, w := range u.GetWindows() {
		label := w.GetLabel()
		if w.GetModel() {
			label = kit.T("%s, for some models", label)
		}
		used := kit.T("not reported")
		tone := style.Neutral
		if w.Used != nil {
			used, tone = percent(w.GetUsed()), usedTone(w.GetUsed())
		}
		if w.GetResets() != nil {
			used = kit.T("%s, resets %s", used, when(w.GetResets()))
		}
		var bar element.Node
		if u.GetBars() && w.Used != nil {
			bar = component.Progress(component.ProgressProps{
				Props: component.Props{Label: label, Style: style.Style{MaxWidth: 60, Surface: style.Surface{Tone: tone}}}, Value: w.GetUsed(), Max: 100,
			})
		}
		rows = append(rows, component.Col(component.Props{Key: fmt.Sprintf("window:%d", i)},
			component.Row(component.Props{Gap: 1}, kit.Strong(label), kit.Toned(used, tone)), bar, kit.Quiet(w.GetDetail())))
	}
	for i, line := range u.GetDetails() {
		rows = append(rows, component.Text(line).Key(fmt.Sprintf("detail:%d", i)))
	}
	return rows
}

// percent formats a window's used percentage.
func percent(used float64) string {
	return kit.T("%s%% used", kit.Number(math.Round(used)))
}

// usedTone returns the tone for a window's used percentage.
func usedTone(used float64) style.Tone {
	switch {
	case used >= 95:
		return style.Danger
	case used >= 75:
		return style.Warning
	}
	return style.Success
}
