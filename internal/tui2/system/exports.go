package system

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	monitoringv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1/monitoringv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// exports lists every way telemetry leaves the server, with what each sends and how its delivery goes.
var exports = component.View(func(c *state.Ctx) element.Node {
	nav, words := state.Use(c, shell.Current), link.Words(c)
	token, reveal := state.UseState[*monitoringv1.TokenResponse](c, nil)
	overview := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*monitoringv1.OverviewResponse), opts icebath.FollowOptions) error {
		return w.FollowMonitoring(ctx, nil, emit, opts).Wait()
	})
	turn := link.Do(c, link.Act[*monitoringv1.Export]{Name: "Turn the export on or off",
		Ask: func(e *monitoringv1.Export) *link.Question {
			yes := "Turn on"
			if e.GetEnabled() {
				yes = "Turn off"
			}
			return &link.Question{Title: yes + " " + e.GetTitle() + "?", Text: e.GetConfirm(), Yes: yes, Danger: !e.GetEnabled()}
		},
		Call: func(ctx context.Context, conn link.Conn, e *monitoringv1.Export) (link.Outcome, error) {
			saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: e.GetSetting(), Value: strconv.FormatBool(!e.GetEnabled()),
				Profile: e.GetProfile(), Consented: link.Consented(ctx)})
			return link.Did(saved.GetNote()), err
		}})
	test := link.Do(c, link.Act[string]{Name: "Send a test", Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		done, err := monitoringv1connect.NewMonitoringServiceClient(conn).Test(ctx, &monitoringv1.TestRequest{Export: name})
		all := make([]verdict, len(done.GetTried()))
		for i, t := range done.GetTried() {
			all[i] = verdict{t.GetWent(), t.GetSkipped(), t.GetSignal() + ": " + t.GetSaid()}
		}
		return judge(all), err
	}})
	flush := link.Do(c, link.Act[string]{Name: "Send what is queued", Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		done, err := monitoringv1connect.NewMonitoringServiceClient(conn).Flush(ctx, &monitoringv1.FlushRequest{Export: name})
		all := make([]verdict, len(done.GetFlushed()))
		for i, f := range done.GetFlushed() {
			all[i] = verdict{f.GetWent(), f.GetSkipped(), f.GetSaid()}
		}
		return judge(all), err
	}})
	show := link.Do(c, link.Act[struct{}]{Name: "Show the token", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		given, err := monitoringv1connect.NewMonitoringServiceClient(conn).Token(ctx, &monitoringv1.TokenRequest{})
		if err == nil {
			reveal(given)
		}
		return link.Outcome{}, err
	}})

	return ui.Show(overview, func(o *monitoringv1.OverviewResponse) element.Node {
		return ui.Browse(ui.Browser[*monitoringv1.Export]{
			Label: "Exports", Items: o.GetExports(), Key: func(e *monitoringv1.Export) string { return e.GetName() + "/" + e.GetProfile() },
			Row: func(e *monitoringv1.Export) ui.Row {
				at := marks[e.GetMark()]
				if at == ui.Plain && !e.GetOn() {
					at = ui.Off
				}
				return ui.Row{State: at, Name: e.GetTitle(), Status: e.GetHeadline()}
			},
			Page: []ui.Command{ui.Do("Test every export", "shift+t", test, "")},
			Commands: func(e *monitoringv1.Export) []ui.Command {
				label := "Turn on"
				if e.GetEnabled() {
					label = "Turn off"
				}
				all := []ui.Command{ui.Do(label, "", turn, e)}
				if e.GetScrape() != nil {
					all = append(all, ui.Do("Show the token", "t", show, struct{}{}))
				} else {
					all = append(all, ui.Do("Send a test", "e", test, e.GetName()), ui.Do("Send what is queued", "q", flush, e.GetName()))
				}
				if _, ok := nav.Registry().Area(e.GetSetting()); ok {
					all = append(all, ui.Can("Settings", "i", func() { nav.Setting(e.GetSetting()) }))
				}
				return all
			},
			Detail: func(e *monitoringv1.Export) element.Node { return exportDetail(words, o, e, token) },
		})
	})
})

// verdict is how one part of a request went, as the server said it.
type verdict struct {
	went, skipped bool
	said          string
}

// judge adds up verdicts: a failed part makes the whole a failure, and a skipped one makes it worth reading.
func judge(all []verdict) link.Outcome {
	out := link.Outcome{}
	var said []string
	for _, v := range all {
		said = append(said, v.said)
		switch {
		case v.skipped && out.Tone != link.Broke:
			out.Tone = link.Warned
		case !v.went && !v.skipped:
			out.Tone = link.Broke
		}
	}
	out.Said = strings.Join(said, "\n")
	return out
}

func exportDetail(words *lang.Language, o *monitoringv1.OverviewResponse, e *monitoringv1.Export, token *monitoringv1.TokenResponse) element.Node {
	var parts []element.Node
	for _, problem := range e.GetProblems() {
		parts = append(parts, ui.Status(ui.Failed, problem))
	}
	for _, warning := range e.GetWarnings() {
		parts = append(parts, ui.Status(ui.Attention, warning))
	}
	if e.GetOff() != "" {
		parts = append(parts, component.Text(e.GetOff(), ui.Prose))
	}
	parts = append(parts, component.Col(component.Props{}, ui.Heading("What leaves this computer"), component.Text(e.GetLeaves(), ui.Prose)))
	var facts []ui.Fact
	add := func(label, value string) { facts = append(facts, ui.Fact{Label: label, Value: value}) }
	if s := e.GetScrape(); s != nil {
		add("Read at", cmp.Or(s.GetAt(), "Nowhere, because the server listens on no address"))
		add("Who may read it", map[string]string{"token": "Whoever has the token", "local": "This computer", "open": "Anyone who reaches it"}[s.GetAccess()])
		if token != nil {
			facts = append(facts, ui.Fact{Label: "Token", Value: token.GetToken(), Notes: []string{"Kept in " + token.GetVariable() + "."}})
		}
	}
	if e.GetInterval() != nil {
		add("Sends every", words.Span(e.GetInterval().AsDuration()))
		add("Queued", fmt.Sprintf("%d of %d", e.GetQueued(), e.GetQueue()))
		add("Waiting to be sent again", strconv.Itoa(int(e.GetRetrying())))
		add("Kept on disk", strconv.Itoa(int(e.GetSpooled())))
		add("Dropped", strconv.FormatInt(e.GetDropped(), 10))
	}
	for _, f := range e.GetFacts() {
		add(f.GetName(), f.GetValue())
	}
	for _, s := range e.GetSignals() {
		f := ui.Fact{Label: s.GetName(), Value: cmp.Or(s.GetWhere(), "Nowhere"), State: ui.Off, Notes: []string{fmt.Sprintf("%d accepted, %d refused, %d lost, %d failed sends", s.GetTaken(), s.GetRefused(), s.GetLost(), s.GetFailures())}}
		if s.GetSent() && e.GetOn() {
			f.State = ui.Good
		}
		if s.GetFailure() != "" {
			f.State, f.Notes = ui.Failed, append([]string{s.GetFailure()}, f.Notes...)
		}
		if s.GetLast() != nil {
			f.Notes = append(f.Notes, "Last delivered "+words.Ago(time.Since(s.GetLast().AsTime())))
		}
		facts = append(facts, f)
	}
	parts = append(parts, ui.Sheet(facts...))
	var sent []ui.Fact
	for _, a := range o.GetResource() {
		sent = append(sent, ui.Fact{Label: a.GetKey(), Value: a.GetValue()})
	}
	for _, id := range o.GetIds() {
		sent = append(sent, ui.Fact{Label: id.GetWhat(), Value: id.GetId()})
	}
	for _, left := range o.GetUnsent() {
		sent = append(sent, ui.Fact{Label: "Left out", Value: left, State: ui.Attention})
	}
	parts = append(parts, component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("Sent with everything"), ui.Sheet(sent...)))
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

// metrics lists the server's own measurements, with what each label turns into when it is exported.
var metrics = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	measured := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*monitoringv1.Measure, error) {
		all, err := monitoringv1connect.NewMonitoringServiceClient(conn).Measures(ctx, &monitoringv1.MeasuresRequest{})
		return all.GetMeasures(), err
	})
	state.UseInterval(c, readEvery, measured.Reload)
	return ui.Show(measured, func(all []*monitoringv1.Measure) element.Node {
		return ui.Browse(ui.Browser[*monitoringv1.Measure]{Label: "Metrics", Items: all, Key: (*monitoringv1.Measure).GetName,
			Row: func(m *monitoringv1.Measure) ui.Row {
				value := plural(len(m.GetPoints()), "series", "series")
				if len(m.GetPoints()) == 0 {
					value = "nothing yet"
				}
				if len(m.GetPoints()) == 1 && len(m.GetPoints()[0].GetBuckets()) == 0 {
					value = amount(words, m.GetPoints()[0].GetValue(), m.GetUnit())
				}
				return ui.Row{Name: m.GetName(), About: m.GetAbout(), Status: value}
			},
			Detail: func(m *monitoringv1.Measure) element.Node {
				facts := []ui.Fact{{Label: "Kind", Value: m.GetKind()}}
				for _, p := range m.GetPoints() {
					f := ui.Fact{Label: labelled(p.GetLabels()), Value: amount(words, p.GetValue(), m.GetUnit())}
					if len(p.GetBuckets()) > 0 {
						f.Notes = []string{"Sum " + amount(words, p.GetSum(), m.GetUnit())}
					}
					facts = append(facts, f)
				}
				return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, component.Text(m.GetAbout(), ui.Prose), ui.Sheet(facts...))
			},
			Empty: ui.Empty("No metrics", "The server has measured nothing yet.", ui.Can("Read them again", "r", measured.Reload))})
	})
})

// amount writes a measured value with its unit, which the server gives in the short forms of OpenTelemetry.
func amount(words *lang.Language, value float64, unit string) string {
	switch unit {
	case "By":
		return words.Size(value)
	case "s":
		return words.Span(time.Duration(value * float64(time.Second)).Round(time.Millisecond))
	case "1":
		unit = ""
	}
	return strings.TrimSpace(strconv.FormatFloat(math.Round(value*1000)/1000, 'f', -1, 64) + " " + strings.Trim(unit, "{}"))
}

// labelled writes the labels of a point, with the exported form of each value that is sent in another form.
func labelled(labels []*monitoringv1.Label) string {
	all := make([]string, len(labels))
	for i, l := range labels {
		all[i] = l.GetName() + " " + l.GetValue()
		if l.GetSent() != l.GetValue() {
			all[i] += " (sent as " + l.GetSent() + ")"
		}
	}
	return cmp.Or(strings.Join(all, ", "), "Value")
}

// events lists what the server recorded about itself lately, the newest first.
var events = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	recorded := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*monitoringv1.Event, error) {
		all, err := monitoringv1connect.NewMonitoringServiceClient(conn).Events(ctx, &monitoringv1.EventsRequest{})
		return all.GetEvents(), err
	})
	state.UseInterval(c, readEvery, recorded.Reload)
	return ui.Show(recorded, func(all []*monitoringv1.Event) element.Node {
		type happened struct {
			*monitoringv1.Event
			key string
		}
		items := make([]happened, len(all))
		for i, e := range all {
			items[len(all)-1-i] = happened{e, e.GetName() + e.GetAt().AsTime().String()}
		}
		return ui.Browse(ui.Browser[happened]{Label: "Events", Items: items, Key: func(e happened) string { return e.key },
			Row: func(e happened) ui.Row {
				return ui.Row{State: map[string]ui.State{"warning": ui.Attention, "error": ui.Failed}[e.GetSeverity()], Name: e.GetName(), About: e.GetCause(),
					Status: words.Ago(time.Since(e.GetAt().AsTime()))}
			},
			Detail: func(e happened) element.Node {
				facts := []ui.Fact{{Label: "When", Value: words.When(e.GetAt().AsTime().Local())}, {Label: "Severity", Value: e.GetSeverity()}}
				for _, l := range e.GetLabels() {
					facts = append(facts, ui.Fact{Label: l.GetName(), Value: l.GetValue()})
				}
				for _, v := range e.GetValues() {
					facts = append(facts, ui.Fact{Label: v.GetName(), Value: amount(words, v.GetValue(), "")})
				}
				return ui.Sheet(facts...)
			},
			Empty: ui.Empty("No events", "The server has recorded nothing about itself since it started.", ui.Can("Read them again", "r", recorded.Reload))})
	})
})
