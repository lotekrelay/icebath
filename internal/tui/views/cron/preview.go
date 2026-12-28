package cron

import (
	"context"
	"strings"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// scheduleForms returns a hint with examples of valid schedules.
func scheduleForms() string {
	return kit.T("For example, every 2h, weekdays at 9am, monday 17:30, 0 9 * * 1-5, in 30m or 2027-02-03T14:00.")
}

// previewProps are the props of preview.
type previewProps struct {
	schedule string
	zone     string // Time zone for the schedule. Empty means the profile's time zone.
	job      string // The job's ID, empty if the job is not saved yet
}

// preview shows a schedule's meaning and its next runs while the user types it.
var preview = component.New(func(c *state.Ctx, props previewProps) element.Node {
	env := kit.Use(c)
	written := state.UseDebounce(c, props, 250*time.Millisecond)
	read := kit.UseQuery(c, func(ctx context.Context) (*cronv1.PreviewResponse, error) {
		if strings.TrimSpace(written.schedule) == "" {
			return nil, nil
		}
		return service(env).Preview(ctx, &cronv1.PreviewRequest{Schedule: written.schedule, Timezone: written.zone, Job: written.job})
	}, written.schedule, written.zone, written.job)
	r := read.Value
	switch {
	case strings.TrimSpace(props.schedule) == "":
		return kit.Quiet(kit.T("The next runs show here once you enter a schedule."))
	case read.Err != nil:
		return kit.Toned(kit.Said(read.Err), style.Danger)
	case r == nil:
		return kit.Quiet(kit.T("Reading the schedule"))
	case r.GetProblem() != "":
		return kit.Toned(r.GetProblem(), style.Danger)
	}
	zone := time.Local
	if named, err := time.LoadLocation(written.zone); err == nil && written.zone != "" {
		zone = named
	}
	next := make([]string, len(r.GetNext()))
	for i, at := range r.GetNext() {
		t := at.AsTime().In(zone)
		next[i] = kit.Language().Day(t) + ", " + kit.When(t) + " " + t.Format("MST")
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Means"), Value: kit.Or(r.GetMeaning(), r.GetDisplay()), Tone: style.Success},
		kit.Fact{Label: kit.T("Next runs"), Value: kit.Or(strings.Join(next, "\n"), kit.T("None"))},
		kit.Fact{Label: kit.T("Note"), Value: r.GetNote()},
	)
})

// trySchedule is a page for trying out schedules without a job.
var trySchedule = component.New(func(c *state.Ctx, start string) element.Node {
	env := kit.Use(c)
	schedule := state.UseBinding(c, state.Default(start))
	zone := state.UseBinding(c, state.Default(""))
	return kit.Body(kit.BodyProps{About: kit.T("Enter a schedule to see what it means and when it would run.")},
		scroll(
			component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Schedule"), AutoFocus: true}, Hint: scheduleForms(), Value: schedule,
			}}}),
			zoneField(env, zone),
			preview(previewProps{schedule: schedule.Get(), zone: zone.Get()}),
		))
})

// zoneField edits a time zone and offers a list of the server's time zones.
func zoneField(env *kit.Env, zone state.Binding[string]) element.Node {
	return withPick(kit.T("Time zone"), kit.T("For example, Europe/Berlin. Leave empty to use the profile's time zone."), zone, func() {
		env.PickOption(kit.OptionPick{Title: kit.T("Time zone"), Key: "general.timezone",
			Pick: func(_ context.Context, o *configv1.Option) error {
				zone.Set(o.GetValue())
				return nil
			}})
	})
}

// withPick returns a text field with a button beside it that opens a list of choices.
func withPick(label, hint string, value state.Binding[string], pick func()) element.Node {
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value,
		}}}),
		// The top margin puts the button beside the text, one row below the label.
		component.Button(component.ButtonProps{Props: component.Props{
			Label: kit.T("Choose"), Tooltip: label, Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
			Listeners: kit.OnClick(pick),
		}}),
	)
}
