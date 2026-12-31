package automations

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// settle is how long typing rests before the server is asked about it.
const settle = 300 * time.Millisecond

// refusal returns why the server refused a field of a form, nil for every other field. A form shows a refusal that names no field by itself.
func refusal[P any](d link.Doing[P, struct{}], field string) error {
	out, over := d.Outcome()
	if !over || out.OK() || out.Field != field {
		return nil
	}
	return errors.New(out.Said)
}

// failure is an error as the person reads it, nil for none.
func failure(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(link.Sentence(err))
}

// about puts the refusal of a save on the field it is about. A refusal says what is wrong and not where, so each check asks the server about
// one field and returns what is wrong with it.
func about(ctx context.Context, err error, checks map[string]func(context.Context) (string, error)) (link.Outcome, error) {
	for field, check := range checks {
		problem, failed := check(ctx)
		if failed == nil && problem != "" && strings.Contains(link.Sentence(err), strings.TrimSuffix(problem, ".")) {
			return link.Outcome{Tone: link.Broke, Said: problem, Field: field, Err: err}, nil
		}
	}
	return link.Outcome{}, err
}

// quoted puts the refusal of a save on the field whose text it repeats, such as a path that does not exist or a name that is taken. typed holds
// what the person typed by field. The longest text wins, since a path can hold a name.
func quoted(err error, typed map[string]string) (link.Outcome, error) {
	said, about, most := strings.ToLower(link.Sentence(err)), "", 1
	for field, text := range typed {
		if text = strings.ToLower(strings.TrimSpace(text)); len(text) > most && strings.Contains(said, text) {
			about, most = field, len(text)
		}
	}
	if about == "" {
		return link.Outcome{}, err
	}
	return link.Outcome{Tone: link.Broke, Said: link.Sentence(err), Field: about, Err: err}, nil
}

type askProps struct {
	title  string
	about  string // What it means, empty when the title says it.
	label  string
	hint   string
	start  string // What the field holds first.
	holder string // An example.
	yes    string // The label of the button.
	danger bool
	blank  bool // An empty text is an answer.
	long   bool // The text has several lines.
	send   func(ctx context.Context, text string) error
	shut   func()
}

// asks asks for one text in a dialog, which stays open with what was typed until the server takes it.
var asks = component.New(func(c *state.Ctx, p askProps) element.Node {
	return dialog(p.title, p.shut, func() element.Node {
		return component.Form(component.FormProps[string]{Field: component.Field[string]{Value: state.Default(p.start)}, Action: func(ctx context.Context, text string) error { return p.send(ctx, strings.TrimSpace(text)) },
			Render: func(text state.Binding[string]) element.Node {
				field := component.TextField{Placeholder: p.holder, Field: component.Field[string]{Props: component.Props{Label: p.label, AutoFocus: true}, Hint: p.hint, Required: !p.blank, Value: text}}
				input := component.Input(component.InputProps{TextField: field})
				if p.long {
					input = component.TextArea(component.TextAreaProps{TextField: field, Rows: 6, MaxRows: 12, ExternalEditor: true})
				}
				button := component.ButtonProps{Label: p.yes, Submit: true, Material: style.Solid, Tone: style.Primary, AlignSelf: style.Start}
				if p.danger {
					button.Material, button.Tone = style.MaterialAuto, style.Danger
				}
				var about element.Node
				if p.about != "" {
					about = ui.Quiet(p.about, ui.Prose)
				}
				return component.Col(component.Props{Gap: 1}, about, input, component.Button(button))
			}})
	})
})

func input(label, holder, hint string, value state.Binding[string], failed error) element.Node {
	return component.Input(component.InputProps{TextField: component.TextField{Placeholder: holder, Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value, Err: failed}}})
}

func check(label, hint string, value state.Binding[bool]) element.Node {
	return component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: label}, Hint: hint, Value: value}})
}

func count(label, hint string, value state.Binding[int32], least, most int32) element.Node {
	return component.NumberInput(component.NumberInputProps{Number: component.Number{Min: float64(least), Max: float64(most), Field: component.Field[float64]{
		Props: component.Props{Label: label}, Hint: hint, Value: value.Map(func(n int32) float64 { return float64(n) }, func(n float64) int32 { return int32(n) })}}})
}

func choose(label, hint string, value state.Binding[string], failed error, options ...component.Choice[string]) element.Node {
	return ui.Select(component.SelectProps[string]{Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value, Err: failed},
		Choices: component.Choices[string]{Options: options}})
}

// seek is [choose] with a filter, for what the server lists. The list opens before all of it arrived, so the filter is there from the start.
func seek(label, hint string, value state.Binding[string], failed error, options ...component.Choice[string]) element.Node {
	return ui.Select(component.SelectProps[string]{Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value, Err: failed},
		Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: true, Placeholder: "Filter"}}})
}

func option(value, label, about string) component.Choice[string] {
	return component.Choice[string]{Item: component.Item{ID: "value:" + value, Label: label, Description: about}, Value: value}
}

// offered is one of the choices the server lists.
func offered(o *configv1.Option) component.Choice[string] {
	choice := option(o.GetValue(), cmp.Or(o.GetTitle(), o.GetValue()), o.GetDescription())
	choice.Badge, choice.Group, choice.Disabled, choice.Keywords = o.GetBadge(), o.GetGroup(), o.GetUnavailable(), []string{o.GetValue()}
	return choice
}

// typed is what the choice of places holds for an address the person types, which no address can be.
const typed = "\x00"

type placesProps struct {
	label  string
	hint   string
	unset  string // What an empty value means.
	event  bool   // An address may name fields of an event in braces, which the feature fills in once the event came.
	failed error
	value  state.Binding[string] // Addresses with a comma between them, as the server keeps them.
}

// places asks where a result goes: one of the places the server offers, with the rest of its address where the place takes one, or several
// addresses that the person types. The server checks and labels them while the person types.
var places = component.New(func(c *state.Ctx, p placesProps) element.Node {
	value := p.value.Get()
	asked := state.UseDebounce(c, value, settle)
	picked, pick := state.UseState(c, "")
	chose, choice := state.UseState(c, false)
	options := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Picks: "deliver"})
	})
	targets := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*runnerv1.Target, error) {
		all, err := runnerv1connect.NewRunnerServiceClient(conn).Targets(ctx, &runnerv1.TargetsRequest{})
		return all.GetTargets(), err
	})
	checked := link.Load(c, func(ctx context.Context, conn link.Conn) (*runnerv1.CheckResponse, error) {
		return runnerv1connect.NewRunnerServiceClient(conn).Check(ctx, &runnerv1.CheckRequest{Addresses: asked})
	}, asked)
	all, _ := options.Value()
	kinds, _ := targets.Value()
	verdict, _ := checked.Value()

	// The server says which choice a saved address belongs to. What the person picks after that stands.
	at := picked
	if !chose {
		if at = verdict.GetMarks(); at == "" && value != "" {
			at = typed
		}
	}
	choices := []component.Choice[string]{option("", p.unset, "")}
	for _, o := range all.GetOptions() {
		choices = append(choices, offered(o))
	}
	choices = append(choices, option(typed, "Addresses I type", "Several, with a comma between them"))
	problem, note := p.failed, p.hint
	switch {
	case problem != nil || asked != value || checked.Refreshing():
	case p.event && strings.Contains(value, "{"):
		note = "The parts in braces come from the event."
	case checked.Err() != nil:
		problem = failure(checked.Err())
	case verdict.GetProblem() != "" && value != "" && strings.TrimPrefix(value, at) != "":
		problem = errors.New(verdict.GetProblem())
	case value != "" && len(verdict.GetAddresses()) > 0:
		var shown []string
		for _, a := range verdict.GetAddresses() {
			shown = append(shown, a.GetShown())
		}
		note = "Goes to " + reveal(strings.Join(shown, ", "))
	}
	turn := state.Bind(at, func(next string) {
		choice(true)
		pick(next)
		switch {
		case next == typed || strings.HasSuffix(next, ":"):
			p.value.Set("")
		default:
			p.value.Set(next)
		}
	})
	if at != typed && !strings.HasSuffix(at, ":") {
		return seek(p.label, note, turn, cmp.Or(problem, failure(options.Err())), choices...)
	}
	label, holder, before := "Addresses", "file:~/report.md, notice", ""
	if at != typed {
		before = at
		for _, t := range kinds {
			if t.GetKind()+":" == at {
				label, holder = t.GetTitle(), t.GetRest()
			}
		}
	}
	rest := p.value.Map(func(v string) string { return strings.TrimPrefix(v, before) }, func(v string) string {
		if v == "" {
			return ""
		}
		return before + v
	})
	return component.Col(component.Props{}, seek(p.label, "", turn, failure(options.Err()), choices...), input(label, holder, note, rest, problem))
})

type whenProps struct {
	value  state.Binding[string]
	zone   string // The time zone it is read in, empty for the profile's.
	job    string // The job it belongs to, empty for a new one.
	failed error
}

// whenever asks when a schedule runs. The server reads it while the person types: what it means and when it runs next, or what is wrong.
var whenever = component.New(func(c *state.Ctx, p whenProps) element.Node {
	words := link.Words(c)
	value := strings.TrimSpace(p.value.Get())
	asked, zone := state.UseDebounce(c, value, settle), state.UseDebounce(c, p.zone, settle)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (*cronv1.PreviewResponse, error) {
		if asked == "" {
			return &cronv1.PreviewResponse{}, nil
		}
		return cronv1connect.NewCronServiceClient(conn).Preview(ctx, &cronv1.PreviewRequest{Schedule: asked, Timezone: zone, Job: p.job})
	}, asked, zone, p.job)
	now, _ := read.Value()
	failed, means := p.failed, []element.Node(nil)
	switch {
	case value == "" || asked != value || read.Refreshing():
	case read.Err() != nil:
		failed = cmp.Or(failed, failure(read.Err()))
	case now.GetProblem() != "":
		failed = errors.New(now.GetProblem())
	default:
		means = append(means, component.Text(now.GetMeaning(), ui.Prose))
		if len(now.GetNext()) == 0 {
			means = append(means, ui.Status(ui.Attention, "No run is left in this schedule."))
		}
		for _, t := range now.GetNext()[:min(len(now.GetNext()), 3)] {
			means = append(means, ui.Quiet(at(words, t), ui.Line))
		}
		if now.GetNote() != "" {
			means = append(means, ui.Quiet(now.GetNote(), ui.Prose))
		}
	}
	return component.Col(component.Props{}, component.Input(component.InputProps{TextField: component.TextField{Placeholder: "every weekday at 9am", Field: component.Field[string]{
		Props: component.Props{Label: "When it runs"}, Required: true, Err: failed, Hint: "Such as every 2h, in 30m, every weekday at 9am, 2027-02-03T14:00 or 0 9 * * 1-5.", Value: p.value}}}),
		component.Col(component.Props{Padding: style.Edges{Left: 2}}, means...))
})

// preview asks the server what is wrong with a schedule.
func preview(conn link.Conn, schedule, zone, job string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		got, err := cronv1connect.NewCronServiceClient(conn).Preview(ctx, &cronv1.PreviewRequest{Schedule: schedule, Timezone: zone, Job: job})
		return got.GetProblem(), err
	}
}

// deliverable asks the server what is wrong with addresses.
func deliverable(conn link.Conn, addresses string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		got, err := runnerv1connect.NewRunnerServiceClient(conn).Check(ctx, &runnerv1.CheckRequest{Addresses: addresses})
		return got.GetProblem(), err
	}
}

// conversation asks for one of the conversations of the profile, the last used first.
var conversation = component.New(func(c *state.Ctx, p conversationProps) element.Node {
	words := link.Words(c)
	all := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Session, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Limit: 200}})
		return got.GetSessions(), err
	}).On(c, link.TopicSessions)
	return ui.Show(all, func(all []*sessionsv1.Session) element.Node {
		var options []component.Choice[string]
		for _, s := range all {
			o := option(s.GetId(), first(cmp.Or(s.GetTitle(), s.GetPreview(), s.GetId())), "")
			o.Badge, o.Keywords = away(words, s.GetUpdated()), []string{s.GetPreview(), s.GetId()}
			options = append(options, o)
		}
		now := p.value.Get()
		if now != "" && !slices.ContainsFunc(all, func(s *sessionsv1.Session) bool { return s.GetId() == now }) {
			options = append(options, option(now, cmp.Or(p.title, now), ""))
		}
		if len(options) == 0 {
			return ui.Status(ui.Attention, "This profile has no conversation yet. Send a message in Chat first, and it can repeat here.")
		}
		return ui.Select(component.SelectProps[string]{Placeholder: "Choose one", Field: component.Field[string]{Props: component.Props{Label: "Conversation"}, Required: true, Value: p.value},
			Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: true, Placeholder: "Filter"}}})
	})
})

type conversationProps struct {
	title string // What the chosen one is called when the list leaves it out.
	value state.Binding[string]
}

// modelSetting is the setting whose choices list the models a job can use.
const modelSetting = "cron.model"

// model is a model with the provider it belongs to. The zero model follows what the feature uses by itself.
type model struct{ provider, name string }

// modelChosen returns the model a choice stands for. The server declares which keys a choice sets beside its own (Picker.beside) and gives the
// value of each in the choice (Option.sets), and only what is named in both is taken. A choice that leaves a declared key out is held back
// here, with why, since its provider would be a guess.
func modelChosen(o *configv1.Option, beside []string) (model, error) {
	name := cmp.Or(o.GetTitle(), o.GetValue())
	if len(beside) == 0 {
		return model{}, fmt.Errorf("The server does not say which provider %s belongs to, so it was not chosen.", name)
	}
	raw, named := o.GetSets()[beside[0]]
	if !named {
		return model{}, fmt.Errorf("The server does not say which provider %s belongs to: its answer leaves out %s. It was not chosen.", name, beside[0])
	}
	return model{icebath.ValueText(raw), o.GetValue()}, nil
}

type modelProps struct {
	unset  string // What no model of its own means.
	value  state.Binding[model]
	failed error
}

// modelField asks for a model of a provider, or none.
var modelField = component.New(func(c *state.Ctx, p modelProps) element.Node {
	held, hold := state.UseState[error](c, nil)
	type known struct {
		options []*configv1.Option
		beside  []string
	}
	all := link.Load(c, func(ctx context.Context, conn link.Conn) (known, error) {
		config := configv1connect.NewConfigServiceClient(conn)
		setting, err := config.Get(ctx, &configv1.GetRequest{Key: modelSetting})
		if err != nil {
			return known{}, err
		}
		got, err := config.Options(ctx, &configv1.OptionsRequest{Key: modelSetting})
		return known{got.GetOptions(), setting.GetSetting().GetPicker().GetBeside()}, err
	})
	got, _ := all.Value()
	now := p.value.Get()
	const own = "\x00own"
	at, options := "", []component.Choice[string]{option("", p.unset, "")}
	for i, o := range got.options {
		if o.GetValue() == "" {
			continue
		}
		choice := offered(o)
		choice.ID, choice.Value = fmt.Sprint(i), fmt.Sprint(i) // Two providers can have a model of the same name.
		options = append(options, choice)
		if m, err := modelChosen(o, got.beside); err == nil && m == now {
			at = choice.Value
		}
	}
	if now != (model{}) && at == "" {
		at, options = own, append(options, option(own, strings.TrimSpace(now.name+" "+now.provider), ""))
	}
	return seek("Model", "", state.Bind(at, func(next string) {
		var i int
		hold(nil)
		switch _, err := fmt.Sscan(next, &i); {
		case next == "":
			p.value.Set(model{})
		case err == nil && i < len(got.options):
			m, err := modelChosen(got.options[i], got.beside)
			if err != nil {
				hold(err)
				return
			}
			p.value.Set(m)
		}
	}), cmp.Or(p.failed, held, failure(all.Err())), options...)
})

// lines are the lines of a text without the empty ones.
func lines(text string) []string {
	var all []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			all = append(all, line)
		}
	}
	return all
}
