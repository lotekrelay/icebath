package views

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	monitoringv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

func metricValue(v float64, unit string) string {
	switch unit {
	case "bytes", "By":
		return kit.FormatBytes(int64(v))
	case "seconds", "s":
		return strconv.FormatFloat(v, 'g', 4, 64) + "s"
	}
	if v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func metricPoint(m *monitoringv1.Measure, pt *monitoringv1.Point) string {
	if m.GetKind() != "histogram" {
		return metricValue(pt.GetValue(), m.GetUnit())
	}
	var count uint64
	for _, b := range pt.GetBuckets() {
		count += b
	}
	if count == 0 {
		return "no samples"
	}
	return fmt.Sprintf("%s · avg %s", kit.Plural64(int64(count), "sample", "samples"), metricValue(pt.GetSum()/float64(count), m.GetUnit()))
}

func conHistogramBuckets(m *monitoringv1.Measure, pt *monitoringv1.Point) string {
	if m.GetKind() != "histogram" || len(pt.GetBuckets()) == 0 {
		return ""
	}
	buckets := pt.GetBuckets()
	bounds := pt.GetBounds()
	var parts []string
	for i, c := range buckets {
		if c == 0 {
			continue
		}
		if i < len(bounds) {
			parts = append(parts, fmt.Sprintf("≤%s:%d", metricValue(bounds[i], m.GetUnit()), c))
		} else {
			parts = append(parts, fmt.Sprintf("+Inf:%d", c))
		}
	}
	return strings.Join(parts, "  ")
}

func metricLabels(labels []*monitoringv1.Label) string {
	parts := make([]string, 0, len(labels))
	for _, l := range labels {
		s := l.GetName() + "=" + l.GetValue()
		if sent := l.GetSent(); sent != "" && sent != l.GetValue() {
			s += " (sent " + sent + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

func conEventLabels(labels []*monitoringv1.Label) string {
	parts := make([]string, 0, len(labels))
	for _, l := range labels {
		parts = append(parts, l.GetName()+"="+l.GetValue())
	}
	return strings.Join(parts, " ")
}

func conFormatTestSummary(title string, tried []*monitoringv1.Tried) string {
	if len(tried) == 0 {
		return title + ": no signals were tested."
	}
	okCount, skipCount, failCount := 0, 0, 0
	var details []string
	for _, tr := range tried {
		sig := tr.GetSignal()
		if sig == "" {
			sig = tr.GetExport()
		}
		switch {
		case tr.GetSkipped():
			skipCount++
			if tr.GetSaid() != "" {
				details = append(details, sig+": "+tr.GetSaid())
			}
		case tr.GetWent():
			okCount++
		default:
			failCount++
			if tr.GetSaid() != "" {
				details = append(details, sig+" failed: "+tr.GetSaid())
			} else {
				details = append(details, sig+" failed")
			}
		}
	}
	switch {
	case failCount > 0 && okCount > 0:
		return fmt.Sprintf("%s: %d passed, %d failed (%s)", title, okCount, failCount, strings.Join(details, "; "))
	case failCount > 0:
		return fmt.Sprintf("%s test failed: %s", title, strings.Join(details, "; "))
	case okCount == 0 && skipCount > 0:
		return fmt.Sprintf("%s skipped: %s", title, strings.Join(details, "; "))
	default:
		if skipCount > 0 {
			return fmt.Sprintf("%s test succeeded (%s sent, %d skipped)", title, kit.Plural(okCount, "signal", "signals"), skipCount)
		}
		return fmt.Sprintf("%s test succeeded (%s sent)", title, kit.Plural(okCount, "signal", "signals"))
	}
}

func conFormatFlushSummary(title string, flushed []*monitoringv1.Flushed) string {
	if len(flushed) == 0 {
		return title + ": nothing queued to flush."
	}
	okCount, skipCount, failCount := 0, 0, 0
	var notes []string
	for _, fl := range flushed {
		if fl.GetSaid() != "" {
			notes = append(notes, fl.GetSaid())
		}
		switch {
		case fl.GetSkipped():
			skipCount++
		case fl.GetWent():
			okCount++
		default:
			failCount++
		}
	}
	if len(notes) > 0 {
		return strings.Join(notes, " ")
	}
	switch {
	case failCount > 0:
		return fmt.Sprintf("Failed to flush %s.", title)
	case okCount == 0 && skipCount > 0:
		return fmt.Sprintf("%s flush skipped.", title)
	default:
		return "Flushed " + title
	}
}

type metricsPanelProps struct {
	Runtime *rt.Runtime
}

// metricsPanel lists the server's current metrics with a name filter.
var metricsPanel = component.New(func(c *state.Ctx, p metricsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	filter, setFilter := state.UseState(c, "")
	word := state.UseDebounce(c, strings.TrimSpace(filter), 200*time.Millisecond)
	reloads, setReloads := state.UseState(c, 0)
	resp, setResp := state.UseState[*monitoringv1.MeasuresResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	open, setOpen := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Monitoring == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Monitoring.Measures(bg, &monitoringv1.MeasuresRequest{Word: word})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, word, reloads))

	nodes := []element.Node{
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "mon-metric-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(filter, setFilter),
					},
					Placeholder: "Filter metrics...",
				},
				Prefix: "⌕ ",
			}),
			kit.SecondaryBtn("mon-metric-refresh", "Refresh", style.ToneAuto, func() { setReloads(reloads + 1) }),
		),
	}
	switch {
	case errText != "":
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case resp == nil:
		nodes = append(nodes, kit.LoadingRow(t, "Loading metrics..."))
	case len(resp.GetMeasures()) == 0:
		nodes = append(nodes, kit.EmptyState(t, "No metrics match", "", nil))
	default:
		var lines []element.Node
		for _, m := range resp.GetMeasures() {
			name := m.GetName()
			val := "no data"
			if n := len(m.GetPoints()); n == 1 {
				val = metricPoint(m, m.GetPoints()[0])
			} else if n > 1 {
				val = fmt.Sprintf("%d series", n)
			}
			lines = append(lines, component.Row(component.Props{Width: style.Full, Gap: 2, JustifyContent: style.SpaceBetween, FlexShrink: style.Off},
				kit.PlainBtn("mon-metric-"+name, name, t.Primary, true, func() { setOpen(name) }),
				component.Text(val, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			))
		}
		nodes = append(nodes, kit.GroupCard(t, "Metrics", fmt.Sprintf("%d", len(lines)), nil,
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...),
		))
	}
	for _, m := range resp.GetMeasures() {
		if open == "" || m.GetName() != open {
			continue
		}
		var body []element.Node
		if len(m.GetPoints()) == 0 {
			body = append(body, component.Text("No data recorded yet", style.Style{FG: t.FGSecondary}))
		}
		for idx, pt := range m.GetPoints() {
			if idx > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			labels := metricLabels(pt.GetLabels())
			if labels == "" {
				labels = "All"
			}
			row := component.Row(component.Props{Width: style.Full, Gap: 2, JustifyContent: style.SpaceBetween, FlexShrink: style.Off},
				component.Text(labels, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				component.Text(metricPoint(m, pt), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			)
			if bk := conHistogramBuckets(m, pt); bk != "" {
				body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
					row,
					component.Text("  buckets: "+bk, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				))
			} else {
				body = append(body, row)
			}
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "mon-metric-dialog",
			Title:    m.GetName(),
			Subtitle: strings.TrimSpace(m.GetAbout() + " (" + m.GetKind() + ")"),
			MaxWidth: 88,
			OnClose:  func() { setOpen("") },
			Actions: []element.Node{
				kit.PrimaryBtn("mon-metric-close", "Close", style.Primary, func() { setOpen("") }),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 0}, body...)))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

type monitoringEventsPanelProps struct {
	Runtime *rt.Runtime
}

// monitoringEventsPanel lists the server's recent telemetry events, newest first.
var monitoringEventsPanel = component.New(func(c *state.Ctx, p monitoringEventsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	reloads, setReloads := state.UseState(c, 0)
	resp, setResp := state.UseState[*monitoringv1.EventsResponse](c, nil)
	errText, setErrText := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Monitoring == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Monitoring.Events(bg, &monitoringv1.EventsRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, reloads))

	refresh := kit.SecondaryBtn("mon-events-refresh", "Refresh", style.ToneAuto, func() { setReloads(reloads + 1) })
	switch {
	case errText != "":
		return kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		)
	case resp == nil:
		return kit.LoadingRow(t, "Loading events...")
	case len(resp.GetEvents()) == 0:
		return kit.EmptyState(t, "No events yet", "Telemetry events recorded since the server started appear here.", refresh)
	}
	events := resp.GetEvents()
	lines := make([]element.Node, 0, len(events)*2)
	for i := len(events) - 1; i >= 0; i-- {
		if len(lines) > 0 {
			lines = append(lines, kit.Hairline(t, 0))
		}
		ev := events[i]
		dot := t.FGSecondary
		switch ev.GetSeverity() {
		case "warning":
			dot = t.Warning
		case "error":
			dot = t.Danger
		}
		parts := []string{ev.GetName()}
		if ev.GetCause() != "" {
			parts = append(parts, ev.GetCause())
		}
		if l := conEventLabels(ev.GetLabels()); l != "" {
			parts = append(parts, l)
		}
		for _, v := range ev.GetValues() {
			parts = append(parts, v.GetName()+"="+metricValue(v.GetValue(), ""))
		}
		lines = append(lines, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start, FlexShrink: style.Off},
			component.Text(ev.GetAt().AsTime().Local().Format("15:04:05"), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, kit.StatusRow(dot, t.FG, strings.Join(parts, " · "))),
		))
	}
	return kit.GroupCard(t, "Events", fmt.Sprintf("%d", len(events)), refresh,
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...),
	)
})

type scrapeTokenDialogProps struct {
	Runtime  *rt.Runtime
	Address  string
	HasToken bool
	OnClose  func()
	OnNotice func(string)
}

// scrapeTokenDialog shows the bearer token Prometheus sends to /metrics, requiring confirmation before creating a new one.
var scrapeTokenDialog = component.New(func(c *state.Ctx, p scrapeTokenDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	confirmed, setConfirmed := state.UseState(c, p.HasToken)
	resp, setResp := state.UseState[*monitoringv1.TokenResponse](c, nil)
	errText, setErrText := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		if !confirmed {
			return nil
		}
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Monitoring == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Monitoring.Token(bg, &monitoringv1.TokenRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, confirmed))

	if !confirmed {
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mon-token-confirm",
			Title:        "Create metrics bearer token?",
			Message:      "Creates and saves a bearer token in .env that grants read access to /metrics across all profiles on this server.",
			ConfirmLabel: "Create token",
			ConfirmTone:  style.Primary,
			OnCancel:     p.OnClose,
			OnConfirm:    func() { setConfirmed(true) },
		})
	}

	var body, acts []element.Node
	switch {
	case errText != "":
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case resp == nil:
		body = append(body, kit.LoadingRow(t, "Loading token..."))
	default:
		field := func(label, value string) {
			if value != "" {
				body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
					component.Text(label, style.Style{FG: t.FGSecondary}),
					component.Text(value, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				))
			}
		}
		field("Address", p.Address)
		field("Bearer token", resp.GetToken())
		field("Saved in .env as", resp.GetVariable())
		acts = append(acts, kit.PrimaryBtn("mon-token-copy", "Copy token", style.Primary, func() {
			conCopyNotice(curApp, resp.GetToken(), "Copied token", p.OnNotice)
		}))
	}
	if len(acts) > 0 {
		acts = append([]element.Node{kit.SecondaryBtn("mon-token-close", "Close", style.ToneAuto, p.OnClose)}, acts...)
	} else {
		acts = []element.Node{kit.PrimaryBtn("mon-token-close", "Close", style.Primary, p.OnClose)}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "mon-token-dialog",
		Title:    "Metrics token",
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
