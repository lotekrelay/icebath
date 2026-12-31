package automations

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// What a call of a webhook does, as the form asks it.
const (
	doesRun  = "run"
	doesJob  = "job"
	doesPass = "pass"
)

// route is a webhook while the person writes it. The options it leaves out keep what they are, and the browser has them all.
type route struct {
	name, about, does, prompt, job  string
	deliver, events, scheme, secret string
	unsigned                        bool
}

func routeOf(h *webhooksv1.Hook) route {
	r := route{name: h.GetName(), about: h.GetDescription(), does: doesRun, prompt: h.GetPrompt(), job: h.GetCronJob(), deliver: h.GetDeliver(), events: strings.Join(h.GetEvents(), ", "), scheme: h.GetScheme(), unsigned: h.GetUnsigned()}
	switch {
	case h.GetCronJob() != "":
		r.does = doesJob
	case h.GetDeliverOnly():
		r.does = doesPass
	}
	return r
}

// onto returns the webhook the route describes, with everything else as it is in h, since a save replaces every field.
func (r route) onto(h *webhooksv1.Hook) *webhooksv1.Hook {
	next := &webhooksv1.Hook{}
	if h != nil {
		next = proto.CloneOf(h)
	}
	next.Name, next.Description, next.Prompt, next.Scheme, next.Unsigned = strings.TrimSpace(r.name), strings.TrimSpace(r.about), r.prompt, r.scheme, r.unsigned
	next.Deliver, next.CronJob, next.DeliverOnly = r.deliver, "", r.does == doesPass
	if r.does == doesJob {
		next.CronJob, next.Deliver = r.job, "" // A schedule delivers where it says itself.
	}
	next.Events = nil
	for _, event := range strings.Split(r.events, ",") {
		if event = strings.TrimSpace(event); event != "" {
			next.Events = append(next.Events, event)
		}
	}
	return next
}

type hookFormProps struct {
	hook  *webhooksv1.Hook // The webhook to change, nil for a new one.
	known *webhooksv1.ListResponse
	shut  func()
	made  func(name, secret string)
}

// hookForm writes a webhook. A new one shows its secret once, when it is made.
var hookForm = component.New(func(c *state.Ctx, p hookFormProps) element.Node {
	was := p.hook
	save := link.Do(c, link.Act[route]{Name: "Save the webhook", Call: func(ctx context.Context, conn link.Conn, r route) (link.Outcome, error) {
		saved, err := webhooksv1connect.NewWebhooksServiceClient(conn).Save(ctx, &webhooksv1.SaveRequest{Original: was.GetName(), Revision: was.GetRevision(), Hook: r.onto(was), Secret: strings.TrimSpace(r.secret), RequestId: rand.Text()})
		if err != nil {
			out, err := about(ctx, err, map[string]func(context.Context) (string, error){"deliver": deliverable(conn, r.deliver)})
			if err != nil {
				return quoted(err, map[string]string{"name": strings.ReplaceAll(strings.TrimSpace(r.name), " ", "-")}) // The server writes a name with hyphens.
			}
			return out, nil
		}
		p.made(saved.GetHook().GetName(), saved.GetSecret())
		return link.Outcome{}, nil
	}})
	title := "New webhook"
	if was != nil {
		title = "Change " + was.GetName()
	}
	return dialog(title, p.shut, func() element.Node {
		return component.Form(component.FormProps[route]{Field: component.Field[route]{Value: state.Default(routeOf(was))}, Action: func(ctx context.Context, r route) error {
			if r.does == doesJob && r.job == "" {
				return errors.New("Choose the schedule that a call runs.")
			}
			return save.Submit(ctx, r)
		}, Render: func(v state.Binding[route]) element.Node {
			text := func(at func(*route) *string) state.Binding[string] { return v.Field(at) }
			now := v.Get()
			does := []component.Choice[string]{option(doesRun, "Run the agent", ""), option(doesPass, "Pass a message on, without the agent", "")}
			if len(p.known.GetJobs()) > 0 || now.does == doesJob {
				does = slices.Insert(does, 1, option(doesJob, "Run a schedule", ""))
			}
			fields := []element.Node{
				component.Input(component.InputProps{TextField: component.TextField{Placeholder: "new-issue", Field: component.Field[string]{Props: component.Props{Label: "Name", AutoFocus: true}, Required: true,
					Err:  refusal(save, "name"),
					Hint: "It is part of the address: small letters, digits, - and _.", Value: text(func(r *route) *string { return &r.name })}}}),
				choose("What a call does", "", text(func(r *route) *string { return &r.does }), nil, does...),
			}
			if now.does == doesJob {
				options := make([]component.Choice[string], len(p.known.GetJobs()))
				for i, j := range p.known.GetJobs() {
					options[i] = option(j.GetId(), first(cmp.Or(j.GetName(), j.GetId())), j.GetSchedule())
				}
				fields = append(fields, ui.Select(component.SelectProps[string]{Placeholder: "Choose one", Field: component.Field[string]{Props: component.Props{Label: "Schedule"}, Required: true, Value: text(func(r *route) *string { return &r.job })},
					Choices: component.Choices[string]{Options: options}}))
			} else {
				label, holder := "What the agent should do", "Read the issue {issue.title} and say who should take it"
				if now.does == doesPass {
					label, holder = "The message", "{sender.login} opened {issue.title}"
				}
				fields = append(fields, component.TextArea(component.TextAreaProps{TextField: component.TextField{Placeholder: holder, Field: component.Field[string]{Props: component.Props{Label: label},
					Hint: "Names in braces are filled in from the event. Left empty, the whole event goes along.", Value: text(func(r *route) *string { return &r.prompt })}}, Rows: 3, MaxRows: 8, ExternalEditor: true}),
					places(placesProps{label: "Where the result goes", unset: "icebath's notices", event: true, value: text(func(r *route) *string { return &r.deliver }), failed: refusal(save, "deliver")}))
			}
			schemes := []component.Choice[string]{}
			if now.scheme == "" {
				schemes = append(schemes, option("", "As icebath signs, for a caller you write", ""))
			}
			for _, s := range p.known.GetSchemes() {
				schemes = append(schemes, option(s.GetName(), s.GetTitle(), s.GetAbout()))
			}
			rest := []element.Node{input("Events", "Every kind", "The names the caller uses, with a comma between them.", text(func(r *route) *string { return &r.events }), nil),
				input("What it is for", "", "", text(func(r *route) *string { return &r.about }), nil),
				choose("How calls are signed", "", text(func(r *route) *string { return &r.scheme }), nil, schemes...),
				check("Take calls without a signature", "Only from the server's own computer.", v.Field(func(r *route) *bool { return &r.unsigned }))}
			if was == nil && !now.unsigned {
				rest = append(rest, component.Input(component.InputProps{Mask: '•', TextField: component.TextField{Placeholder: "The server makes one", Field: component.Field[string]{Props: component.Props{Label: "Secret"},
					Hint: "For a caller that has one already.", Value: text(func(r *route) *string { return &r.secret })}}}))
			}
			return component.Col(component.Props{Gap: 1}, append(fields, more(rest...), submit("Save"))...)
		}})
	})
})
