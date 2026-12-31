package automations

import (
	"context"
	"crypto/rand"
	"strings"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// plan is a schedule while the person writes it. The options it leaves out keep what they are, and the browser has them all.
type plan struct {
	name, prompt, schedule, zone string
	deliver, failures            string
	missed                       string
	model                        model
	attach                       bool
}

func planOf(j *cronv1.Job) plan {
	return plan{name: j.GetName(), prompt: j.GetPrompt(), schedule: j.GetSchedule(), zone: j.GetTimezone(), deliver: j.GetDeliver(), failures: j.GetFailureDeliver(),
		missed: j.GetCatchUp(), model: model{j.GetProvider(), j.GetModel()}, attach: j.GetAttach()}
}

// changes returns what the plan sets that was does not have, so a save never writes over what another client changed meanwhile.
func (p plan) changes(was plan) *cronv1.Changes {
	changed := func(now, before string) *string {
		if now = strings.TrimSpace(now); now == strings.TrimSpace(before) {
			return nil
		}
		return &now
	}
	all := &cronv1.Changes{Name: changed(p.name, was.name), Prompt: changed(p.prompt, was.prompt), Schedule: changed(p.schedule, was.schedule), Timezone: changed(p.zone, was.zone),
		Deliver: changed(p.deliver, was.deliver), FailureDeliver: changed(p.failures, was.failures), CatchUp: changed(p.missed, was.missed)}
	if p.model != was.model {
		all.Model, all.Provider = &p.model.name, &p.model.provider
	}
	if p.attach != was.attach {
		all.Attach = &p.attach
	}
	return all
}

type scheduleFormProps struct {
	job  *cronv1.Job // The schedule to change, nil for a new one.
	shut func()
	made func(id string)
}

// scheduleForm writes a schedule. It stays open with what was typed until the server takes it, and shows a refusal on the field it is about.
var scheduleForm = component.New(func(c *state.Ctx, p scheduleFormProps) element.Node {
	l := state.Use(c, link.Current)
	was, id := planOf(p.job), p.job.GetId()
	save := link.Do(c, link.Act[plan]{Name: "Save the schedule", Call: func(ctx context.Context, conn link.Conn, v plan) (link.Outcome, error) {
		saved, err := cronv1connect.NewCronServiceClient(conn).Save(ctx, &cronv1.SaveRequest{Id: id, Changes: v.changes(was), RequestId: rand.Text()})
		if err != nil {
			return about(ctx, err, map[string]func(context.Context) (string, error){"schedule": preview(conn, strings.TrimSpace(v.schedule), strings.TrimSpace(v.zone), id),
				"deliver": deliverable(conn, v.deliver), "failures": deliverable(conn, v.failures)})
		}
		p.shut() // The dialog is gone before the schedule opens, so the keyboard can follow.
		p.made(saved.GetJob().GetId())
		out := link.Outcome{Said: first(saved.GetJob().GetTitle()) + ": " + saved.GetJob().GetMeaning()}
		if len(saved.GetNotices()) > 0 {
			out.Tone, out.Detail = link.Warned, strings.Join(saved.GetNotices(), "\n")
		}
		return out, nil
	}, Done: func(_ plan, out link.Outcome) {
		l.Tell(link.Notice{Tone: out.Tone, Title: "Schedule saved", Body: out.Text()})
	}})
	title := "New schedule"
	if p.job != nil {
		title = "Change " + first(p.job.GetTitle())
	}
	return dialog(title, p.shut, func() element.Node {
		return component.Form(component.FormProps[plan]{Field: component.Field[plan]{Value: state.Default(was)}, Action: save.Submit, Render: func(v state.Binding[plan]) element.Node {
			text := func(at func(*plan) *string) state.Binding[string] { return v.Field(at) }
			return component.Col(component.Props{Gap: 1},
				component.TextArea(component.TextAreaProps{TextField: component.TextField{Placeholder: "Read the open issues and say which need me today", Field: component.Field[string]{
					Props: component.Props{Label: "What the agent should do", AutoFocus: true}, Hint: "Each run starts from this alone. Ctrl+Enter saves, and Ctrl+G opens your editor.", Value: text(func(v *plan) *string { return &v.prompt })}},
					Rows: 3, MaxRows: 8, ExternalEditor: true}),
				whenever(whenProps{value: text(func(v *plan) *string { return &v.schedule }), zone: strings.TrimSpace(v.Get().zone), job: id, failed: refusal(save, "schedule")}),
				places(placesProps{label: "Where the result goes", unset: "icebath's notices", value: text(func(v *plan) *string { return &v.deliver }), failed: refusal(save, "deliver")}),
				more(input("Name", "The start of what it does", "", text(func(v *plan) *string { return &v.name }), nil),
					places(placesProps{label: "Where failures are reported", unset: "Where the result goes", value: text(func(v *plan) *string { return &v.failures }), failed: refusal(save, "failures")}),
					input("Time zone", "The profile's", "A name such as Europe/Berlin.", text(func(v *plan) *string { return &v.zone }), nil),
					choose("Runs missed while icebath is off", "", text(func(v *plan) *string { return &v.missed }), nil,
						option("", "As the settings say", ""), option("run", "Run once when it is back", ""), option("skip", "Skip them", "")),
					modelField(modelProps{unset: "The model for schedules", value: v.Field(func(v *plan) *model { return &v.model })}),
					check("All runs share one conversation", "Each run then sees what the ones before it said.", v.Field(func(v *plan) *bool { return &v.attach }))), submit("Save"))
		}})
	})
})
