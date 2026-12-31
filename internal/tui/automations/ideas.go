package automations

import (
	"cmp"
	"context"
	"crypto/rand"
	"maps"
	"slices"
	"strings"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type ideasProps struct {
	data jobsData
	made func(id string) // Shows a schedule that was just made.
}

// idea is a row of the Ideas list: a schedule that was suggested, or a template to fill in.
type idea struct {
	suggested *cronv1.Suggestion
	template  *cronv1.Blueprint
}

func (i idea) key() string {
	if i.suggested != nil {
		return "suggested/" + i.suggested.GetId()
	}
	return "template/" + i.template.GetKey()
}

func (i idea) group() string {
	if i.suggested != nil {
		return "Suggested"
	}
	return "Templates: " + cmp.Or(i.template.GetCategoryTitle(), i.template.GetCategory())
}

// ideas lists the schedules the server and the agent suggest, and the templates to make one from.
var ideas = component.New(func(c *state.Ctx, p ideasProps) element.Node {
	filling, fill := state.UseState[*cronv1.Blueprint](c, nil)
	templates := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*cronv1.Blueprint, error) {
		all, err := cronv1connect.NewCronServiceClient(conn).Blueprints(ctx, &cronv1.BlueprintsRequest{})
		return all.GetBlueprints(), err
	})
	accept := link.Do(c, link.Act[string]{Name: "Add the schedule", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		saved, err := cronv1connect.NewCronServiceClient(conn).Accept(ctx, &cronv1.SuggestionRequest{Id: id, RequestId: rand.Text()})
		if err != nil {
			return link.Outcome{}, err
		}
		p.made(saved.GetJob().GetId())
		return madeOf(saved), nil
	}})
	dismiss := link.Do(c, link.Act[string]{Name: "Dismiss the idea", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		_, err := cronv1connect.NewCronServiceClient(conn).Dismiss(ctx, &cronv1.SuggestionRequest{Id: id, RequestId: rand.Text()})
		return link.Outcome{}, err
	}, Ask: func(string) *link.Question {
		return &link.Question{Title: "Dismiss this idea?", Text: "It is not offered again.", Yes: "Dismiss"}
	}})
	look := link.Do(c, link.Act[struct{}]{Name: "Look for ideas", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		got, err := cronv1connect.NewCronServiceClient(conn).Catalog(ctx, &cronv1.CatalogRequest{RequestId: rand.Text()})
		if len(got.GetAdded()) == 0 {
			return link.Outcome{Tone: link.Note, Said: "The server has no idea it did not offer before."}, err
		}
		return link.Outcome{}, err
	}})
	clear := link.Do(c, link.Act[struct{}]{Name: "Clear the ideas that were taken", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		got, err := cronv1connect.NewCronServiceClient(conn).ClearSuggestions(ctx, &cronv1.ClearSuggestionsRequest{RequestId: rand.Text()})
		said := "The server kept no idea that was taken."
		if got.GetCleared() > 0 {
			said = "The ideas that were taken are cleared. The schedules made from them stay."
		}
		return link.Outcome{Tone: link.Note, Said: said}, err
	}})
	page := []ui.Command{ui.Do("Look for ideas", "l", look, struct{}{}), ui.Do("Clear taken ones", "c", clear, struct{}{})}
	var form element.Node
	if filling != nil {
		form = blueprintForm(blueprintProps{of: filling, shut: func() { fill(nil) }, made: p.made})
	}
	return ui.Show(p.data, func(l *cronv1.ListResponse) element.Node {
		return ui.Show(templates, func(all []*cronv1.Blueprint) element.Node {
			var items []idea
			for _, s := range l.GetSuggestions() {
				items = append(items, idea{suggested: s})
			}
			for _, b := range all {
				items = append(items, idea{template: b})
			}
			return ui.Page([]element.Node{ui.Buttons(false, page...)}, ui.Browse(ui.Browser[idea]{Label: "Ideas", Items: items, Key: idea.key, Group: idea.group, Page: page,
				Row: func(i idea) ui.Row {
					if i.suggested != nil {
						return ui.Row{Name: first(i.suggested.GetTitle()), About: i.suggested.GetMeaning(), Status: "suggested"}
					}
					return ui.Row{Name: i.template.GetTitle(), About: i.template.GetDescription()}
				},
				Text: func(i idea) string { return i.suggested.GetDescription() + " " + i.suggested.GetPrompt() },
				Commands: func(i idea) []ui.Command {
					if i.suggested != nil {
						return []ui.Command{ui.Do("Add this schedule", "a", accept, i.suggested.GetId()), ui.Do("Dismiss", "d", dismiss, i.suggested.GetId())}
					}
					return []ui.Command{ui.Can("Fill it in", "a", func() { fill(i.template) })}
				},
				Detail: func(i idea) element.Node {
					var facts sheet
					if s := i.suggested; s != nil {
						facts.add("When", s.GetMeaning(), s.GetSchedule())
						facts.add("Suggested by", map[string]string{"catalog": "icebath", "agent": "The agent"}[s.GetSource()])
						return stack(prose(s.GetDescription()), ui.Sheet(facts...), part("What it asks for", prose(s.GetPrompt())))
					}
					b := i.template
					var asked []string
					for _, s := range b.GetSlots() {
						asked = append(asked, s.GetLabel())
					}
					facts.add("Asks for", strings.Join(asked, ", "))
					facts.add("Skills", strings.Join(b.GetSkills(), ", "))
					facts.add("From", b.GetPlugin())
					return stack(prose(b.GetDescription()), ui.Sheet(facts...))
				},
				Empty: ui.Empty("No ideas", "The server has no template and suggests nothing now.", page[0])}), form)
		})
	})
})

// madeOf says that a schedule was made, with what the server warns about.
func madeOf(saved *cronv1.SaveResponse) link.Outcome {
	out := link.Outcome{Said: first(saved.GetJob().GetTitle()) + ": " + saved.GetJob().GetMeaning()}
	if len(saved.GetNotices()) > 0 {
		out.Tone, out.Detail = link.Warned, strings.Join(saved.GetNotices(), "\n")
	}
	return out
}

type blueprintProps struct {
	of   *cronv1.Blueprint
	shut func()
	made func(id string)
}

// filled is a template while the person fills it in.
type filled struct {
	name, deliver string
	values        map[string]string
}

// blueprintForm asks for what a template leaves open and makes a schedule from it.
var blueprintForm = component.New(func(c *state.Ctx, p blueprintProps) element.Node {
	l := state.Use(c, link.Current)
	start := filled{deliver: p.of.GetDeliver(), values: map[string]string{}}
	for _, s := range p.of.GetSlots() {
		start.values[s.GetName()] = s.GetDefault()
	}
	key := p.of.GetKey()
	save := link.Do(c, link.Act[*filled]{Name: "Make the schedule", Call: func(ctx context.Context, conn link.Conn, f *filled) (link.Outcome, error) {
		saved, err := cronv1connect.NewCronServiceClient(conn).Fill(ctx, &cronv1.FillRequest{Key: key, Values: f.values, Deliver: f.deliver, Name: strings.TrimSpace(f.name), RequestId: rand.Text()})
		if err != nil {
			return about(ctx, err, map[string]func(context.Context) (string, error){"deliver": deliverable(conn, f.deliver)})
		}
		p.shut()
		p.made(saved.GetJob().GetId())
		return madeOf(saved), nil
	}, Done: func(_ *filled, out link.Outcome) {
		l.Tell(link.Notice{Tone: out.Tone, Title: "Schedule made", Body: out.Text()})
	}})
	return dialog(p.of.GetTitle(), p.shut, func() element.Node {
		return component.Form(component.FormProps[filled]{Field: component.Field[filled]{Value: state.Default(start)}, Action: func(ctx context.Context, f filled) error { return save.Submit(ctx, &f) },
			Render: func(f state.Binding[filled]) element.Node {
				fields := []element.Node{ui.Quiet(p.of.GetDescription(), ui.Prose)}
				for i, s := range p.of.GetSlots() {
					value := f.Map(func(f filled) string { return f.values[s.GetName()] }, func(v string) filled {
						next := f.Get()
						next.values = maps.Clone(next.values)
						next.values[s.GetName()] = v
						return next
					})
					if s.GetStrict() && len(s.GetOptions()) > 0 {
						options := make([]component.Choice[string], 0, len(s.GetOptions())+1)
						if s.GetOptional() && !slices.Contains(s.GetOptions(), "") {
							options = append(options, option("", "None", ""))
						}
						for _, o := range s.GetOptions() {
							options = append(options, option(o, o, ""))
						}
						fields = append(fields, choose(s.GetLabel(), s.GetHelp(), value, nil, options...))
						continue
					}
					fields = append(fields, component.Input(component.InputProps{Suggestions: s.GetOptions(), TextField: component.TextField{Placeholder: s.GetDefault(), Field: component.Field[string]{
						Props: component.Props{Label: s.GetLabel(), AutoFocus: i == 0}, Hint: s.GetHelp(), Required: !s.GetOptional() && s.GetDefault() == "", Value: value}}}))
				}
				return component.Col(component.Props{Gap: 1}, append(fields,
					places(placesProps{label: "Where the result goes", unset: "icebath's notices", value: f.Field(func(f *filled) *string { return &f.deliver }), failed: refusal(save, "deliver")}),
					input("Name", p.of.GetTitle(), "", f.Field(func(f *filled) *string { return &f.name }), nil), submit("Make the schedule"))...)
			}})
	})
})
