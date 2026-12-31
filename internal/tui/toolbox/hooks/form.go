package hooks

import (
	"cmp"
	"context"
	"crypto/rand"
	"strings"
	"time"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type formProps struct {
	listing *hooksv1.ListResponse
	hook    *hooksv1.Hook // The hook to change, nil for a new one.
	shut    func()
	made    func(event, command string)
}

// draft is a shell hook while the person writes it.
type draft struct {
	event, command, matcher string
	timeout                 int32
	closed, allow           bool
}

func draftOf(h *hooksv1.Hook) draft {
	return draft{event: h.GetEvent(), command: h.GetCommand(), matcher: h.GetMatcher(), timeout: h.GetTimeout(), closed: h.GetFailClosed()}
}

// edit returns the request that turns was into d, and false when nothing is different.
func (d draft) edit(was *hooksv1.Hook) (*hooksv1.EditRequest, bool) {
	r := &hooksv1.EditRequest{Event: was.GetEvent(), Command: was.GetCommand(), To: d.command, Matcher: d.matcher, Timeout: d.timeout, FailClosed: d.closed, RequestId: rand.Text()}
	for _, field := range []struct {
		name    string
		changed bool
	}{{"command", d.command != was.GetCommand()}, {"matcher", d.matcher != was.GetMatcher()}, {"timeout", d.timeout != was.GetTimeout()}, {"fail_closed", d.closed != was.GetFailClosed()}} {
		if field.changed {
			r.Fields = append(r.Fields, field.name)
		}
	}
	if d.event != was.GetEvent() {
		r.EventTo = d.event
	}
	return r, len(r.Fields) > 0 || r.EventTo != ""
}

// hookForm writes a shell hook.
var hookForm = component.New(func(c *state.Ctx, p formProps) element.Node {
	tell := kit.UseTell(c)
	by := points(p.listing)
	save := link.Do(c, link.Act[draft]{Name: "Save the hook", Call: func(ctx context.Context, conn link.Conn, d draft) (link.Outcome, error) {
		client := hooksv1connect.NewHooksServiceClient(conn)
		if !by[d.event].GetTool() {
			d.matcher = ""
		}
		if !by[d.event].GetBlocking() {
			d.closed = false
		}
		var done *hooksv1.ChangeResponse
		var err error
		if p.hook == nil {
			done, err = client.Add(ctx, &hooksv1.AddRequest{Event: d.event, Command: d.command, Matcher: d.matcher, Timeout: d.timeout, FailClosed: d.closed, Allow: d.allow, RequestId: rand.Text()})
		} else if request, differs := d.edit(p.hook); differs {
			done, err = client.Edit(ctx, request)
		}
		if err == nil {
			tell("Hook saved", changed(done))
		}
		return link.Outcome{}, err
	}})
	title, yes, start := "Add a hook", "Add", draft{}
	if p.hook != nil {
		title, yes, start = "Change the hook", "Save", draftOf(p.hook)
	}
	return kit.Ask(kit.AskProps[draft]{Title: title, Yes: yes, Start: start, Shut: p.shut,
		Send: func(ctx context.Context, d draft) error {
			d.command, d.matcher = strings.TrimSpace(d.command), strings.TrimSpace(d.matcher)
			if d.event == "" {
				return link.Outcome{Tone: link.Broke, Said: "Choose what the hook runs on."}
			}
			err := save.Submit(ctx, d)
			if err == nil {
				p.made(d.event, d.command)
			}
			return err
		},
		Fields: func(d state.Binding[draft]) element.Node {
			now := d.Get()
			point := by[now.event]
			var events []component.Choice[string]
			for _, e := range p.listing.GetDescribed() {
				if !e.GetShell() {
					continue
				}
				o := kit.Option(e.GetName(), cmp.Or(e.GetTitle(), e.GetName()), e.GetAbout())
				o.Group, o.Keywords = e.GetGroup(), []string{e.GetName()}
				events = append(events, o)
			}
			fields := []element.Node{
				kit.Entry{Label: "Command", Example: "~/bin/guard.sh", First: true, Needed: true, Hint: "It runs on the server's computer and gets the event as JSON on its input."}.In(d.Field(func(d *draft) *string { return &d.command })),
				kit.Choose("Runs", point.GetAbout(), d.Field(func(d *draft) *string { return &d.event }), nil, events...),
			}
			if p.hook == nil {
				fields = append(fields[:1], kit.Tick("Let it run", "Without this it waits until you allow it.", d.Field(func(d *draft) *bool { return &d.allow })), fields[1])
			}
			if point != nil && len(point.GetSites()) == 0 {
				fields = append(fields, ui.Status(ui.Attention, "Nothing in this icebath sends this event, so the hook would never run."))
			}
			if point.GetTool() {
				fields = append(fields, component.Col(component.Props{FlexShrink: style.Off},
					kit.Entry{Label: "For the tools", Example: "Every tool", Hint: "Names with | between them, or a pattern such as web_.*"}.In(d.Field(func(d *draft) *string { return &d.matcher })),
					covers(coverProps{now.event, strings.TrimSpace(now.matcher)})))
			}
			if point.GetBlocking() {
				fields = append(fields, kit.Tick("Stop what it guards when it fails", "Without it, a hook that breaks or takes too long stops nothing.", d.Field(func(d *draft) *bool { return &d.closed })))
			}
			fields = append(fields, component.NumberInput(component.NumberInputProps{Number: component.Number{Max: 3600, Field: component.Field[float64]{Props: component.Props{Label: "Seconds it may take", Style: style.Style{Width: 36}},
				Hint: "0 takes the server's default.", Value: d.Field(func(d *draft) *int32 { return &d.timeout }).Map(func(n int32) float64 { return float64(n) }, func(n float64) int32 { return int32(n) })}}}))
			return component.Col(component.Props{Gap: 1}, fields...)
		}})
})

type coverProps struct{ event, matcher string }

// covers says which tools a matcher covers, as the server reads it, or what is wrong with it.
var covers = component.New(func(c *state.Ctx, p coverProps) element.Node {
	words := link.Words(c)
	p.matcher = state.UseDebounce(c, p.matcher, 300*time.Millisecond)
	matched := link.Load(c, func(ctx context.Context, conn link.Conn) (*hooksv1.MatchResponse, error) {
		return hooksv1connect.NewHooksServiceClient(conn).Match(ctx, &hooksv1.MatchRequest{Event: p.event, Matcher: p.matcher})
	}, p.event, p.matcher)
	m, ok := matched.Value()
	switch {
	case matched.Err() != nil:
		return ui.Status(ui.Failed, link.Sentence(matched.Err()))
	case !ok:
		return ui.Status(ui.Working, "Asking which tools that covers")
	case !m.GetValid():
		return ui.Status(ui.Failed, kit.Plain(m.GetProblem()))
	}
	var some []string
	n := 0
	for _, t := range m.GetTools() {
		if t.GetNamed() || t.GetCovered() {
			if n++; n <= 5 {
				some = append(some, kit.Plain(t.GetTitle()))
			}
		}
	}
	switch {
	case p.matcher == "" || p.matcher == "*":
		return ui.Status(ui.Good, "It covers every tool.")
	case n == 0:
		return ui.Status(ui.Attention, "It covers none of the "+words.Number(len(m.GetTools()))+" tools of this profile.")
	}
	text := strings.Join(some, ", ")
	if n > len(some) {
		text += " and " + words.Number(n-len(some)) + " more"
	}
	if n == 1 {
		return ui.Status(ui.Good, "It covers one tool: "+text)
	}
	return ui.Status(ui.Good, "It covers "+words.Number(n)+" tools: "+text)
})
