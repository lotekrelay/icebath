package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	cronv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	runnerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	toolsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// cronField is one value a form in the automation views asks for: a kit form field, with the choices and the live answers that the
// kit's form lacks.
type cronField struct {
	// Field is how the kit's form asks for the value
	kit.Field
	// Custom lets a choice take a value the user types as well
	Custom bool
	// Many asks for any number of the field's options, kept as their values joined by commas
	Many bool
	// More folds the field away under more options until the user opens them
	More bool
	// Choices gives the field's options from the values the form has now, instead of Options
	Choices func(values map[string]string) []kit.Option
	// Below draws what the server says about the values the form has now, under the field
	Below func(values map[string]string) m.Node
	// When takes the values the form has now and shows the field only while it returns true. Nil always shows it
	When func(values map[string]string) bool
}

// cronFormProps give a cronForm its texts, fields and actions. Its texts are in the window's language already.
type cronFormProps struct {
	// Title says what the form makes or changes, and About explains it
	Title, About string
	// Fields are the values the form asks for, in order
	Fields []cronField
	// Action labels the button that sends the form
	Action string
	// Submit takes the values by field key. If it fails, the form stays open and shows what went wrong
	Submit func(ctx context.Context, values map[string]string) error
	// Close closes the form
	Close func()
}

// cronForm asks the user for several values in a dialog, like the kit's form, and also offers choices the user may type past,
// fields that take several choices at once, fields that show only when other values ask for them, fields folded under more options,
// and what the server says about the values while the user types them.
var cronForm = m.Component(func(c *m.Ctx, p cronFormProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	nav := kit.UseNav(c)
	handle := m.UseApp(c)
	win := m.UseWindowSize(c)
	values, update := m.UseUpdater(c, cronFirst(p.Fields))
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	// lacking is the needed field's key when that field was empty at the last attempt to send. Its row shows the reason.
	lacking, setLacking := m.UseState(c, "")
	more, setMore := m.UseState(c, false)
	set := func(key, value string) {
		update(func(old map[string]string) map[string]string {
			next := make(map[string]string, len(old)+1)
			maps.Copy(next, old)
			next[key] = value
			return next
		})
		setProblem("")
		setLacking("")
	}
	shown := func(field cronField) bool { return field.When == nil || field.When(values) }
	send := func() {
		if busy {
			return
		}
		for _, field := range p.Fields {
			if field.Needed && shown(field) && strings.TrimSpace(values[field.Key]) == "" {
				// The empty field says what it needs and takes the keys, as in every form of the client.
				setLacking(field.Key)
				if field.More {
					setMore(true)
				}
				handle.SetFocus("cron-form-" + field.Key)
				return
			}
		}
		setBusy(true)
		setProblem("")
		setLacking("")
		taken := maps.Clone(values)
		go func() {
			if err := p.Submit(app.Context(), taken); err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			p.Close()
		}()
	}

	rows := make([]m.Node, 0, len(p.Fields)+4)
	if p.About != "" {
		rows = append(rows, m.Text(p.About, m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	focused := false
	draw := func(field cronField) {
		key, value := field.Key, values[field.Key]
		id := "cron-form-" + key
		focus := !focused
		focused = true
		var control m.Node
		switch {
		case field.Many:
			options := cronChoices(field, values)
			known := make(map[string]string, len(options))
			for _, option := range options {
				known[option.Value] = cmp.Or(option.Title, option.Value)
			}
			picked := cronSplit(value)
			titles := make([]string, 0, len(picked))
			all := slices.Clone(options)
			for _, item := range picked {
				if _, ok := known[item]; !ok {
					all = append(all, kit.Option{Value: item, Title: item})
				}
				titles = append(titles, cmp.Or(known[item], item))
			}
			label, ink := strings.Join(titles, ", "), th.FG
			if label == "" {
				label, ink = cmp.Or(field.Hint, w.T("None picked")), kit.Faint(th)
			}
			title, about := field.Label, field.Help
			choose := func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Many(kit.ManyProps{Title: title, About: about, Options: all, Chosen: picked, Action: w.As("button", "Done"), Close: close,
						Submit: func(_ context.Context, chosen []string) error {
							set(key, strings.Join(chosen, ", "))
							return nil
						}})
				})
			}
			control = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2).Align(m.AlignCenter)},
				m.Text(label, m.NewStyle().Flex(1).MinW(0).FGColor(ink).WrapMode(m.WrapWord)),
				m.Button(m.ButtonProps{ID: id, AutoFocus: focus, Label: w.T("Choose"), Variant: m.ButtonFlat, Compact: true, OnClick: choose}))
		case field.Kind == kit.FieldToggle:
			on := value == "true"
			control = m.Switch(m.SwitchProps{ID: id, AutoFocus: focus, Checked: &on, Label: field.Label, OnChange: func(next bool) {
				set(key, cronBool(next))
			}})
		case field.Kind == kit.FieldChoice:
			options := cronChoices(field, values)
			choices := make([]m.Choice[string], 0, len(options)+1)
			listed := false
			for _, option := range options {
				listed = listed || option.Value == value
			}
			if field.Custom && value != "" && !listed {
				choices = append(choices, m.Choice[string]{Label: value, Value: value})
			}
			for _, option := range options {
				choices = append(choices, m.Choice[string]{Label: cmp.Or(option.Title, option.Value), Value: option.Value, Description: option.About,
					Badge: option.Badge, Group: option.Group, Disabled: option.Off})
			}
			control = m.Select(m.SelectProps[string]{ID: id, AutoFocus: focus, Options: choices, Value: &value, Compact: true,
				Filterable: field.Custom || len(choices) > 8, AllowCustom: field.Custom, Placeholder: field.Hint,
				OnCustom: func(typed string) { set(key, strings.TrimSpace(typed)) },
				OnChange: func(next string) { set(key, next) }, Style: m.NewStyle().WPct(100)})
		case field.Kind == kit.FieldLong:
			control = m.TextArea(m.TextAreaProps{ID: id, AutoFocus: focus, Value: &value, Placeholder: field.Hint, MinRows: 3, MaxRows: 10,
				SoftWrap: true, OnChange: func(next string) { set(key, next) }, Style: m.NewStyle().WPct(100)})
		default:
			control = m.Input(m.InputProps{ID: id, AutoFocus: focus, Value: &value, Placeholder: field.Hint, Password: field.Kind == kit.FieldSecret,
				OnChange: func(next string) { set(key, next) }, OnSubmit: func(string) { send() }, Style: m.NewStyle().WPct(100)})
		}
		part := make([]m.Node, 0, 4)
		if field.Kind != kit.FieldToggle || field.Many {
			// A needed field is marked beside its label before the user sends the form, as in every form of the client.
			label := []m.Span{m.S(field.Label, m.NewStyle().FGColor(th.FG))}
			if field.Needed {
				label = append(label, m.S("  "+w.T("required"), m.NewStyle().FGColor(kit.Faint(th))))
			}
			part = append(part, m.RichText(m.Props{Style: kit.Line()}, label...))
		}
		part = append(part, control)
		if key == lacking {
			part = append(part, m.Text(w.T("%s is needed.", field.Label), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
		}
		if field.Help != "" {
			part = append(part, m.Text(field.Help, m.NewStyle().FGColor(kit.Faint(th)).WrapMode(m.WrapWord)))
		}
		if field.Below != nil {
			part = append(part, field.Below(values))
		}
		rows = append(rows, m.Col(m.Props{Key: key, Style: m.NewStyle().WPct(100)}, part...))
	}
	folded := 0
	for _, field := range p.Fields {
		switch {
		case !shown(field):
		case field.More:
			folded++
		default:
			draw(field)
		}
	}
	if folded > 0 {
		label := w.N(folded, "%d more option", "%d more options", folded)
		if more {
			label = w.T("Fewer options")
		}
		rows = append(rows, m.Row(m.Props{Key: "more", Style: m.NewStyle().WPct(100)},
			m.Button(m.ButtonProps{ID: "cron-form-more", Label: label, Variant: m.ButtonFlat, Compact: true, OnClick: func() { setMore(!more) }})))
		if more {
			for _, field := range p.Fields {
				if field.More && shown(field) {
					draw(field)
				}
			}
		}
	}
	// Enter sends from a one-line field. A multi-line field keeps Enter for its text, so one key sends from any field, as in every form.
	long := false
	for _, field := range p.Fields {
		long = long || field.Kind == kit.FieldLong && shown(field) && (!field.More || more)
	}
	keys := func(ev *m.KeyEvent) {
		if ev.Matches(cronSend) {
			ev.StopPropagation()
			ev.PreventDefault()
			send()
		}
	}
	footer := make([]m.Node, 0, 4)
	if long {
		footer = append(footer, m.Text(w.T("%s sends", cronSend), kit.Line().FGColor(kit.Faint(th))))
	}
	footer = append(footer, m.Spacer(),
		m.Button(m.ButtonProps{ID: "cron-form-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: p.Close}),
		m.Button(m.ButtonProps{ID: "cron-form-yes", Label: p.Action, Variant: m.ButtonSolid, Compact: true, Loading: busy, OnClick: send}))
	// A failed send shows its reason above the buttons, where it stays in sight however far the fields scroll.
	var failed m.Node
	if problem != "" {
		failed = m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	wide := min(84, max(44, win.W-8))
	title, heading := kit.Headed(th, p.Title, wide)
	return m.Dialog(m.DialogProps{
		Open: true, Title: title, Width: wide, OnClose: p.Close, HideClose: true,
		Footer: m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, failed,
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, footer...)),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1), OnKeyDownCapture: keys}, heading,
		m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-14))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))))
})

// cronSend is the key that sends a form from any of its fields, the same key the kit's forms take.
const cronSend = "ctrl+s"

// cronFirst returns the values a form has when it opens, by field key.
func cronFirst(fields []cronField) map[string]string {
	first := make(map[string]string, len(fields))
	for _, field := range fields {
		first[field.Key] = field.Value
	}
	return first
}

// cronChoices returns a field's options for the values the form has now.
func cronChoices(field cronField, values map[string]string) []kit.Option {
	if field.Choices != nil {
		return field.Choices(values)
	}
	return field.Options
}

// cronBool writes a switch the way a form keeps it.
func cronBool(on bool) string {
	if on {
		return "true"
	}
	return "false"
}

// cronPreviewProps give the schedule preview its schedule, its zone and its job.
type cronPreviewProps struct {
	// Schedule is what the user typed, Timezone the zone to read it in, and Job the job's ID, blank for a new job
	Schedule, Timezone, Job string
}

// cronPreview draws what a schedule means and when it fires next, the way the server reads it, while the user types it.
var cronPreview = m.Component(func(c *m.Ctx, p cronPreviewProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	asked := m.UseDebounce(c, strings.TrimSpace(p.Schedule)+"\x00"+strings.TrimSpace(p.Timezone), 300*time.Millisecond)
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (cronFor[*cronv1.PreviewResponse], error) {
		schedule, zone, _ := strings.Cut(asked, "\x00")
		if schedule == "" {
			return cronFor[*cronv1.PreviewResponse]{key: asked}, nil
		}
		answer, err := cronv1connect.NewCronServiceClient(conn).Preview(ctx, &cronv1.PreviewRequest{Schedule: schedule, Timezone: zone, Job: p.Job})
		return cronFor[*cronv1.PreviewResponse]{key: asked, value: answer}, err
	}, nil, asked)
	schedule, _, _ := strings.Cut(asked, "\x00")
	answer := read.Value.value
	faint := m.NewStyle().FGColor(kit.Faint(th)).WrapMode(m.WrapWord)
	switch {
	case strings.TrimSpace(p.Schedule) == "" || schedule == "":
		return m.Fragment()
	case read.Problem != "":
		return m.Text(read.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case read.Value.key != asked || answer == nil:
		return m.Text(w.T("Reading the schedule"), faint)
	case answer.GetProblem() != "":
		return m.Text(answer.GetProblem(), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	next := make([]string, 0, len(answer.GetNext()))
	for _, at := range answer.GetNext() {
		next = append(next, cronAt(w, at))
	}
	rows := []m.Node{m.Text(cmp.Or(answer.GetMeaning(), answer.GetDisplay()), m.NewStyle().FGColor(th.Success).WrapMode(m.WrapWord))}
	if display := answer.GetDisplay(); display != "" && display != schedule && display != answer.GetMeaning() {
		rows = append(rows, m.Text(w.T("Written as %s", display), faint))
	}
	if len(next) > 0 {
		rows = append(rows, m.Text(w.T("Runs next"), faint), kit.Items(th, core.ToneInfo, next...))
	}
	if answer.GetNote() != "" {
		rows = append(rows, m.Text(answer.GetNote(), faint))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
})

// cronExplainerProps give the schedule explainer the way to close it.
type cronExplainerProps struct {
	// Close closes the explainer
	Close func()
}

// cronExplainer draws a field for a schedule and shows what the schedule means and when it would fire, without making a job, like
// /cron explain.
var cronExplainer = m.Component(func(c *m.Ctx, p cronExplainerProps) m.Node {
	w := kit.UseWords(c)
	zones := cronZoneOptions(c)
	return cronForm(cronFormProps{
		Title: w.T("Explain a schedule"), Action: w.As("button", "Done"), Close: p.Close,
		About: w.T("Type a schedule in any form a job takes to see what it means and when it would run."),
		Fields: []cronField{
			{Field: kit.Field{Key: "schedule", Label: w.T("Schedule"), Hint: "0 9 * * 1-5"},
				Below: func(values map[string]string) m.Node {
					return cronPreview(cronPreviewProps{Schedule: values["schedule"], Timezone: values["timezone"]})
				}},
			{Field: kit.Field{Key: "timezone", Label: w.T("Time zone"), Kind: kit.FieldChoice, Hint: w.T("The profile's time zone"),
				Options: append([]kit.Option{{Value: "", Title: w.T("The profile's time zone")}}, zones...)}, Custom: true},
		},
		Submit: func(context.Context, map[string]string) error { return nil },
	})
})

// cronCheckProps give the address check the addresses to check.
type cronCheckProps struct {
	// Addresses are what the user typed, and Nothing says where results go while there is no address
	Addresses, Nothing string
}

// cronCheck draws where a list of delivery addresses sends results, and which address the server cannot deliver to, while the user
// types them.
var cronCheck = m.Component(func(c *m.Ctx, p cronCheckProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	asked := m.UseDebounce(c, strings.TrimSpace(p.Addresses), 300*time.Millisecond)
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (cronFor[*runnerv1.CheckResponse], error) {
		if asked == "" {
			return cronFor[*runnerv1.CheckResponse]{key: asked}, nil
		}
		answer, err := runnerv1connect.NewRunnerServiceClient(conn).Check(ctx, &runnerv1.CheckRequest{Addresses: asked})
		return cronFor[*runnerv1.CheckResponse]{key: asked, value: answer}, err
	}, nil, asked)
	faint := m.NewStyle().FGColor(kit.Faint(th)).WrapMode(m.WrapWord)
	answer := read.Value.value
	switch {
	case strings.TrimSpace(p.Addresses) == "" || asked == "":
		return m.Text(p.Nothing, faint)
	case read.Problem != "":
		return m.Text(read.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case read.Value.key != asked || answer == nil:
		return m.Text(w.T("Checking the addresses"), faint)
	}
	rows := make([]m.Node, 0, len(answer.GetAddresses())+1)
	for n, address := range answer.GetAddresses() {
		shown := cmp.Or(address.GetShown(), address.GetAddress())
		if address.GetProblem() != "" {
			rows = append(rows, m.Box(m.Props{Key: strconv.Itoa(n)}, kit.Items(th, core.ToneError, w.T("%[1]s: %[2]s", shown, address.GetProblem()))))
			continue
		}
		rows = append(rows, m.Box(m.Props{Key: strconv.Itoa(n)}, kit.Items(th, core.ToneGood, w.T("Goes to %s", shown))))
	}
	if answer.GetProblem() != "" && len(rows) == 0 {
		rows = append(rows, m.Text(answer.GetProblem(), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
})

// cronDeliverOptions reads the places results can go to, from the deliver picker: origin, local and every home chat, the
// registered targets, and each chat a connected chat app reaches.
func cronDeliverOptions(c *m.Ctx) []kit.Option {
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Picks: "deliver"})
	}, []string{"platforms"})
	return cronOptions(listed.Value.GetOptions())
}

// cronZoneOptions reads the time zones that the time zone setting offers.
func cronZoneOptions(c *m.Ctx) []kit.Option {
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Key: "general.timezone"})
	}, nil)
	return cronOptions(listed.Value.GetOptions())
}

// cronOptions turns the choices a server picker gives into form options.
func cronOptions(options []*configv1.Option) []kit.Option {
	out := make([]kit.Option, 0, len(options))
	for _, option := range options {
		out = append(out, kit.Option{Value: option.GetValue(), Title: option.GetTitle(), About: kit.OneLine(option.GetDescription()),
			Badge: option.GetBadge(), Group: option.GetGroup(), Off: option.GetUnavailable()})
	}
	return out
}

// cronModel is one model a ready provider offers.
type cronModel struct {
	// provider is the provider's name, and group is the heading for its models
	provider, group string
	// id is the model's ID, title what the user reads, and about one line about it
	id, title, about string
	// efforts are the reasoning efforts the model offers, weakest first
	efforts []string
}

// cronModels reads what every ready provider offers, the way the model picker lists it.
func cronModels(c *m.Ctx) []cronModel {
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]cronModel, error) {
		service := providerv1connect.NewProviderServiceClient(conn)
		providers, err := service.List(ctx, &providerv1.ListRequest{})
		if err != nil {
			return nil, err
		}
		var all []cronModel
		for _, provider := range providers.GetProviders() {
			if provider.GetDisabled() || provider.GetHidden() || !provider.GetReady() {
				continue
			}
			answer, err := service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName(), Cached: true})
			if err == nil && (answer.GetFallback() || len(answer.GetModels()) == 0) {
				answer, err = service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName()})
			}
			if err != nil {
				continue
			}
			details := make(map[string]*providerv1.Model, len(answer.GetDetails()))
			for _, detail := range answer.GetDetails() {
				details[detail.GetId()] = detail
			}
			for _, id := range answer.GetModels() {
				detail := details[id]
				all = append(all, cronModel{provider: provider.GetName(), group: cmp.Or(provider.GetDisplayName(), provider.GetName()), id: id,
					title: cmp.Or(detail.GetTitle(), id), about: kit.OneLine(detail.GetDescription()), efforts: detail.GetEfforts()})
			}
		}
		return all, nil
	}, nil)
	return listed.Value
}

// cronSkillOptions reads the skills the profile can load, under their categories.
func cronSkillOptions(c *m.Ctx) []kit.Option {
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*skillsv1.ListResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).List(ctx, &skillsv1.ListRequest{})
	}, []string{"skills"})
	options := make([]kit.Option, 0, len(listed.Value.GetSkills()))
	for _, skill := range listed.Value.GetSkills() {
		options = append(options, kit.Option{Value: skill.GetName(), Title: skill.GetName(), About: kit.OneLine(skill.GetDescription()),
			Group: cmp.Or(skill.GetCategoryTitle(), skill.GetCategory())})
	}
	return options
}

// cronToolsetOptions reads the profile's toolsets.
func cronToolsetOptions(c *m.Ctx) []kit.Option {
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*toolsv1.ListResponse, error) {
		return toolsv1connect.NewToolServiceClient(conn).List(ctx, &toolsv1.ListRequest{})
	}, nil)
	options := make([]kit.Option, 0, len(listed.Value.GetSets()))
	for _, set := range listed.Value.GetSets() {
		options = append(options, kit.Option{Value: set.GetName(), Title: cmp.Or(set.GetTitle(), set.GetName()), About: kit.OneLine(set.GetAbout())})
	}
	return options
}

// cronPinNow is the model choice that pins a job to today's main model.
const cronPinNow = "\x01"

// cronEditorProps give the job form the job to change and the jobs around it.
type cronEditorProps struct {
	// Job is the job to change, or nil when the form makes a new job
	Job *cronv1.Job
	// Jobs are the profile's jobs, for the context a job takes from others
	Jobs []*cronv1.Job
	// Done hears the saved job's ID
	Done func(job string)
	// Close closes the form
	Close func()
}

// cronEditor draws the form that makes a scheduled job or changes one: its schedule, what the schedule means and when it fires, its
// prompt, where it delivers, and every other setting a job has, folded under more options.
var cronEditor = m.Component(func(c *m.Ctx, p cronEditorProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	deliver := cronDeliverOptions(c)
	zones := cronZoneOptions(c)
	models := cronModels(c)
	skills := cronSkillOptions(c)
	toolsets := cronToolsetOptions(c)
	job := p.Job
	creating := job == nil
	first := cronValues(job)

	modelOptions := []kit.Option{
		{Value: "", Title: w.T("As the job settings choose"), About: w.T("Follows the model the job settings choose for jobs")},
		{Value: cronPinNow, Title: w.T("Today's main model"), About: w.T("Keep the job on that model when the main model changes")},
	}
	pinned := first["model"]
	known := pinned == "" || pinned == cronPinNow
	for _, model := range models {
		value := model.provider + "\x00" + model.id
		known = known || value == pinned
		modelOptions = append(modelOptions, kit.Option{Value: value, Title: model.title, About: model.about, Group: model.group})
	}
	if !known {
		modelOptions = append(modelOptions, kit.Option{Value: pinned, Title: job.GetModel(), Group: job.GetProvider()})
	}
	others := make([]kit.Option, 0, len(p.Jobs))
	for _, other := range p.Jobs {
		if other.GetId() != job.GetId() {
			others = append(others, kit.Option{Value: other.GetId(), Title: kit.OneLine(other.GetTitle()), About: kit.OneLine(other.GetMeaning())})
		}
	}
	defaulted := func(options ...kit.Option) []kit.Option {
		return append([]kit.Option{{Value: "", Title: w.T("Default")}}, options...)
	}
	scripted := func(values map[string]string) bool { return strings.TrimSpace(values["script"]) != "" }
	scored := func(values map[string]string) bool { return strings.TrimSpace(values["criteria"]) != "" }
	nothing := w.T("Results go to the chat the job was set up from, or to icebath notices when there is none.")

	fields := []cronField{
		{Field: kit.Field{Key: "name", Label: w.T("Name"), Hint: w.T("Morning digest"), Value: first["name"],
			Help: w.T("Leave it blank to use the job's prompt as its name.")}},
		{Field: kit.Field{Key: "schedule", Label: w.T("Schedule"), Hint: w.T("every day at 9am"), Value: first["schedule"], Needed: true,
			Help: w.T("A time, an interval such as every 2h, days and times, or a cron expression.")},
			Below: func(values map[string]string) m.Node {
				return cronPreview(cronPreviewProps{Schedule: values["schedule"], Timezone: values["timezone"], Job: job.GetId()})
			}},
		{Field: kit.Field{Key: "prompt", Label: w.T("Prompt"), Kind: kit.FieldLong, Value: first["prompt"],
			Hint: w.T("Summarize what changed in my inbox overnight"), Help: w.T("The task each run gives the agent.")}},
		{Field: kit.Field{Key: "deliver", Label: w.T("Deliver to"), Kind: kit.FieldChoice, Options: deliver, Value: first["deliver"],
			Hint: w.T("The chat where it was made"),
			Help: w.T("Pick a place, or type addresses separated by commas.")}, Custom: true,
			Below: func(values map[string]string) m.Node {
				return cronCheck(cronCheckProps{Addresses: values["deliver"], Nothing: nothing})
			}},
		{Field: kit.Field{Key: "skills", Label: w.T("Skills"), Options: skills, Value: first["skills"], Help: w.T("Each run loads these skills, in order.")},
			Many: true},
		{Field: kit.Field{Key: "failure", Label: w.T("Failures go to"), Kind: kit.FieldChoice, Options: deliver, Value: first["failure"],
			Hint: w.T("Where results go")}, Custom: true, More: true,
			Below: func(values map[string]string) m.Node {
				return cronCheck(cronCheckProps{Addresses: values["failure"], Nothing: w.T("Failure notices go where results go.")})
			}},
		{Field: kit.Field{Key: "model", Label: w.T("Model"), Kind: kit.FieldChoice, Options: modelOptions, Value: first["model"],
			Hint: w.T("As the job settings choose")}, Custom: true, More: true},
		{Field: kit.Field{Key: "effort", Label: w.T("Reasoning effort"), Kind: kit.FieldChoice, Value: first["effort"], Hint: w.T("Default")},
			Custom: true, More: true,
			Choices: func(values map[string]string) []kit.Option {
				var efforts []kit.Option
				for _, model := range models {
					if model.provider+"\x00"+model.id == values["model"] {
						for _, effort := range model.efforts {
							efforts = append(efforts, kit.Option{Value: effort, Title: effort})
						}
					}
				}
				return defaulted(efforts...)
			}},
		{Field: kit.Field{Key: "speed", Label: w.T("Speed"), Kind: kit.FieldChoice, Value: first["speed"], Options: defaulted(
			kit.Option{Value: "normal", Title: w.T("Normal")}, kit.Option{Value: "slow", Title: w.T("Slow")},
			kit.Option{Value: "fast", Title: w.T("Fast")}, kit.Option{Value: "ultrafast", Title: w.T("Ultrafast")})}, More: true},
		{Field: kit.Field{Key: "script", Label: w.T("Script"), Value: first["script"], Hint: "digest.py",
			Help: w.T("A script in the profile's scripts folder that runs before each run.")}, More: true},
		{Field: kit.Field{Key: "interpreter", Label: w.T("Interpreter"), Value: first["interpreter"], Hint: "python3",
			Help: w.T("Only when the file name does not say how to run the script.")}, More: true, When: scripted},
		{Field: kit.Field{Key: "alone", Label: w.T("Deliver the script's output without running the agent"), Kind: kit.FieldToggle,
			Value: first["alone"]}, More: true, When: scripted},
		{Field: kit.Field{Key: "criteria", Label: w.T("Score items by"), Kind: kit.FieldLong, Value: first["criteria"],
			Hint: w.T("Posts about releases or security fixes"),
			Help: w.T("A rule in plain words. Each JSON item the script prints is scored against it, and only items that pass are kept.")},
			More: true, When: scripted},
		{Field: kit.Field{Key: "threshold", Label: w.T("Lowest score kept"), Value: first["threshold"], Hint: "7",
			Help: w.T("From 0 to 10.")}, More: true, When: scored},
		{Field: kit.Field{Key: "format", Label: w.T("Kept items as"), Kind: kit.FieldChoice, Value: first["format"],
			Options: []kit.Option{{Value: "", Title: w.T("Text")}, {Value: "json", Title: "JSON"}}}, More: true, When: scored},
		{Field: kit.Field{Key: "monitor", Label: w.T("Watch for changes"), Value: first["monitor"], Hint: "https://example.com/status",
			Help: w.T("A web address or a script. A run starts only when what it returns changes.")}, More: true},
		{Field: kit.Field{Key: "context", Label: w.T("Context from"), Options: others, Value: first["context"],
			Help: w.T("The newest output from each job you pick goes into every run.")}, Many: true, More: true},
		{Field: kit.Field{Key: "continuity", Label: w.T("Each run reads what the run before it answered"), Kind: kit.FieldToggle,
			Value: first["continuity"]}, More: true},
		{Field: kit.Field{Key: "times", Label: w.T("Runs at most"), Value: first["times"], Hint: w.T("No limit"),
			Help: w.T("The job completes after this many runs.")}, More: true},
		{Field: kit.Field{Key: "restricted", Label: w.T("Limit the toolsets runs may use"), Kind: kit.FieldToggle, Value: first["restricted"]},
			More: true},
		{Field: kit.Field{Key: "toolsets", Label: w.T("Toolsets"), Options: toolsets, Value: first["toolsets"],
			Help: w.T("If you pick nothing, runs have no tools.")}, Many: true, More: true,
			When: func(values map[string]string) bool { return values["restricted"] == "true" }},
		{Field: kit.Field{Key: "workdir", Label: w.T("Folder"), Value: first["workdir"], Hint: "~/projects/site",
			Help: w.T("Where runs start. Blank starts them in the profile's folder.")}, More: true},
		{Field: kit.Field{Key: "writable", Label: w.T("Writable folders"), Value: first["writable"], Hint: "~/notes, ~/drafts",
			Help: w.T("Folders runs may change without asking, separated by commas.")}, More: true},
		{Field: kit.Field{Key: "timezone", Label: w.T("Time zone"), Kind: kit.FieldChoice, Options: defaulted(zones...), Value: first["timezone"],
			Hint: w.T("The profile's time zone")}, Custom: true, More: true},
		{Field: kit.Field{Key: "grace", Label: w.T("Late start"), Value: first["grace"], Hint: "10m",
			Help: w.T("How late a run may start before it is skipped. Blank takes the default.")}, More: true},
		{Field: kit.Field{Key: "catchup", Label: w.T("Missed runs"), Kind: kit.FieldChoice, Value: first["catchup"], Options: defaulted(
			kit.Option{Value: "run", Title: w.T("Run a missed run once")}, kit.Option{Value: "skip", Title: w.T("Skip missed runs")}),
			Help: w.T("For runs that came due while icebath was not running.")}, More: true},
		{Field: kit.Field{Key: "attach", Label: w.T("Every run shares one session you can open"), Kind: kit.FieldToggle, Value: first["attach"]},
			More: true},
		{Field: kit.Field{Key: "limit", Label: w.T("Time limit"), Value: first["limit"], Hint: "30m",
			Help: w.T("How long a run may take at most. Leave it blank for no limit.")}, More: true},
		{Field: kit.Field{Key: "wrap", Label: w.T("Heading"), Kind: kit.FieldChoice, Value: first["wrap"], Options: defaulted(
			kit.Option{Value: "on", Title: w.T("On")}, kit.Option{Value: "off", Title: w.T("Off")}),
			Help: w.T("Whether delivered results start with the job's name.")}, More: true},
		{Field: kit.Field{Key: "mirror", Label: w.T("Chat conversation"), Kind: kit.FieldChoice, Value: first["mirror"], Options: defaulted(
			kit.Option{Value: "on", Title: w.T("On")}, kit.Option{Value: "off", Title: w.T("Off")}),
			Help: w.T("Whether a chat that gets the result also adds it to its conversation, so a reply there picks up from it.")}, More: true},
	}
	if creating {
		fields = append(fields,
			cronField{Field: kit.Field{Key: "paused", Label: w.T("Start paused, to look it over first"), Kind: kit.FieldToggle, Value: "false"},
				More: true},
			cronField{Field: kit.Field{Key: "reason", Label: w.T("Why it starts paused"), Hint: w.T("Waiting for the new feed")}, More: true,
				When: func(values map[string]string) bool { return values["paused"] == "true" }})
	}
	title, action := w.T("New scheduled job"), w.T("Create")
	if !creating {
		title, action = w.T("Edit %s", cmp.Or(job.GetTitle(), job.GetId())), w.T("Save")
	}
	return cronForm(cronFormProps{
		Title: title, Action: action, Fields: fields, Close: p.Close,
		About: w.T("A job runs its prompt on its schedule and delivers what it finds."),
		Submit: func(_ context.Context, values map[string]string) error {
			changes, err := cronChanges(w, values, first, creating)
			if err != nil {
				return err
			}
			answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*cronv1.SaveResponse, error) {
				return cronv1connect.NewCronServiceClient(conn).Save(ctx, &cronv1.SaveRequest{Id: job.GetId(), Changes: changes, RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			cronSaid(app, w.T("Scheduled jobs"), w.T("Saved %s.", cmp.Or(answer.GetJob().GetTitle(), answer.GetJob().GetId())))
			cronWarn(app, w.T("Scheduled jobs"), answer.GetNotices())
			if p.Done != nil {
				p.Done(answer.GetJob().GetId())
			}
			return nil
		},
	})
})

// cronValues returns the job form's starting values for job, and blank values for a new job.
func cronValues(job *cronv1.Job) map[string]string {
	model := ""
	if job.GetModel() != "" || job.GetProvider() != "" {
		model = job.GetProvider() + "\x00" + job.GetModel()
	}
	threshold, times := "", ""
	if n := job.GetTriage().GetThreshold(); n > 0 {
		threshold = strconv.Itoa(int(n))
	}
	if n := job.GetRepeatTimes(); n > 0 {
		times = strconv.Itoa(int(n))
	}
	return map[string]string{
		"name": job.GetName(), "schedule": job.GetSchedule(), "prompt": job.GetPrompt(), "deliver": job.GetDeliver(),
		"failure": job.GetFailureDeliver(), "skills": strings.Join(job.GetSkills(), ", "), "model": model, "effort": job.GetEffort(),
		"speed": job.GetSpeed(), "script": job.GetScript(), "interpreter": job.GetInterpreter(), "alone": cronBool(job.GetNoAgent()),
		"criteria": job.GetTriage().GetCriteria(), "threshold": threshold, "format": job.GetTriage().GetFormat(), "monitor": job.GetMonitor(),
		"context": strings.Join(job.GetContextFrom(), ", "), "continuity": cronBool(job.GetContinuity()), "times": times,
		"restricted": cronBool(job.GetRestricted()), "toolsets": strings.Join(job.GetToolsets(), ", "), "workdir": job.GetWorkdir(),
		"writable": strings.Join(job.GetWritable(), ", "), "timezone": job.GetTimezone(), "grace": cronLength(job.GetGrace()),
		"catchup": job.GetCatchUp(), "attach": cronBool(job.GetAttach()), "limit": cronLength(job.GetLimit()), "wrap": job.GetWrap(),
		"mirror": job.GetMirror(),
	}
}

// cronChanges returns the changes a job form asks for: every value that differs from the first values, or for a new job
// every value the user gave.
func cronChanges(w *lang.Language, values, first map[string]string, creating bool) (*cronv1.Changes, error) {
	moved := func(key string) bool {
		if creating {
			value := strings.TrimSpace(values[key])
			return value != "" && value != "false"
		}
		return values[key] != first[key]
	}
	text := func(key string) *string {
		value := strings.TrimSpace(values[key])
		return &value
	}
	flag := func(key string) *bool {
		on := values[key] == "true"
		return &on
	}
	names := func(key string) *cronv1.Names { return &cronv1.Names{Names: cronSplit(values[key])} }
	changes := &cronv1.Changes{}
	if moved("name") {
		changes.Name = text("name")
	}
	if moved("schedule") {
		changes.Schedule = text("schedule")
	}
	if moved("prompt") {
		changes.Prompt = text("prompt")
	}
	if moved("deliver") {
		changes.Deliver = text("deliver")
	}
	if moved("failure") {
		changes.FailureDeliver = text("failure")
	}
	if moved("skills") {
		changes.Skills = names("skills")
	}
	if moved("model") {
		switch value := values["model"]; value {
		case cronPinNow:
			changes.Pinned = new(true)
		default:
			provider, model, found := strings.Cut(value, "\x00")
			if !found {
				provider, model = "", strings.TrimSpace(value)
			}
			changes.Model, changes.Provider = &model, &provider
			if model == "" && provider == "" {
				changes.Pinned = new(false)
			}
		}
	}
	if moved("effort") {
		changes.Effort = text("effort")
	}
	if moved("speed") {
		changes.Speed = text("speed")
	}
	if moved("script") {
		changes.Script = text("script")
	}
	if moved("interpreter") {
		changes.Interpreter = text("interpreter")
	}
	if moved("alone") {
		changes.NoAgent = flag("alone")
	}
	if moved("criteria") || moved("threshold") || moved("format") {
		threshold := 0
		if given := strings.TrimSpace(values["threshold"]); given != "" {
			n, err := strconv.Atoi(given)
			if err != nil || n < 0 || n > 10 {
				return nil, errors.New(w.T("The lowest score kept is a whole number from 0 to 10."))
			}
			threshold = n
		}
		changes.Triage = &cronv1.Triage{Criteria: strings.TrimSpace(values["criteria"]), Threshold: int32(threshold), Format: values["format"]}
	}
	if moved("monitor") {
		changes.Monitor = text("monitor")
	}
	if moved("context") {
		changes.ContextFrom = names("context")
	}
	if moved("continuity") {
		changes.Continuity = flag("continuity")
	}
	if moved("times") {
		times := int32(0)
		if given := strings.TrimSpace(values["times"]); given != "" {
			n, err := strconv.ParseInt(given, 10, 32)
			if err != nil || n < 0 {
				return nil, errors.New(w.T("Runs at most takes a whole number, such as 10."))
			}
			times = int32(n)
		}
		changes.RepeatTimes = &times
	}
	if moved("restricted") || moved("toolsets") {
		changes.Toolsets = &cronv1.Toolsets{Restricted: values["restricted"] == "true", Names: cronSplit(values["toolsets"])}
	}
	if moved("workdir") {
		changes.Workdir = text("workdir")
	}
	if moved("writable") {
		changes.Writable = names("writable")
	}
	if moved("timezone") {
		changes.Timezone = text("timezone")
	}
	for _, key := range []string{"grace", "limit"} {
		if !moved(key) {
			continue
		}
		seconds, ok := cronSeconds(values[key])
		if !ok {
			return nil, errors.New(w.T("Write a length of time as seconds or as a duration, such as 90, 10m or 1h30m."))
		}
		if key == "grace" {
			changes.Grace = &seconds
		} else {
			changes.Limit = &seconds
		}
	}
	if moved("catchup") {
		changes.CatchUp = text("catchup")
	}
	if moved("attach") {
		changes.Attach = flag("attach")
	}
	if moved("wrap") {
		changes.Wrap = text("wrap")
	}
	if moved("mirror") {
		changes.Mirror = text("mirror")
	}
	if creating && values["paused"] == "true" {
		changes.Paused = new(true)
		changes.PausedReason = text("reason")
	}
	return changes, nil
}

// cronSeconds reads a length of time written as a whole number of seconds or as a duration such as 10m, with nothing read as zero.
func cronSeconds(text string) (int64, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, true
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil && n >= 0 {
		return n, true
	}
	if length, err := time.ParseDuration(text); err == nil && length >= 0 {
		return int64(length / time.Second), true
	}
	return 0, false
}

// cronLength writes a number of seconds in the largest unit that divides it evenly: hours, minutes or seconds. It writes nothing for zero.
func cronLength(seconds int64) string {
	switch {
	case seconds <= 0:
		return ""
	case seconds%3600 == 0:
		return strconv.FormatInt(seconds/3600, 10) + "h"
	case seconds%60 == 0:
		return strconv.FormatInt(seconds/60, 10) + "m"
	}
	return strconv.FormatInt(seconds, 10) + "s"
}

// cronFillerProps give the blueprint form its blueprint.
type cronFillerProps struct {
	// Blueprint is the blueprint to fill
	Blueprint *cronv1.Blueprint
	// Done hears the new job's ID
	Done func(job string)
	// Close closes the form
	Close func()
}

// cronFiller draws the form that makes a job from a blueprint: a field for each value the blueprint asks for, its name, and where it
// delivers.
var cronFiller = m.Component(func(c *m.Ctx, p cronFillerProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	deliver := cronDeliverOptions(c)
	blueprint := p.Blueprint
	title := cmp.Or(blueprint.GetTitle(), blueprint.GetKey())
	fields := []cronField{{Field: kit.Field{Key: "name", Label: w.T("Name"), Hint: title}}}
	for _, slot := range blueprint.GetSlots() {
		field := cronField{Field: kit.Field{Key: "slot:" + slot.GetName(), Label: cmp.Or(slot.GetLabel(), slot.GetName()), Help: slot.GetHelp(),
			Value: slot.GetDefault(), Needed: !slot.GetOptional()}}
		if options := slot.GetOptions(); len(options) > 0 {
			field.Kind, field.Custom = kit.FieldChoice, !slot.GetStrict()
			for _, option := range options {
				field.Options = append(field.Options, kit.Option{Value: option, Title: option})
			}
		}
		switch slot.GetKind() {
		case "time":
			field.Hint = "09:00"
		case "weekdays":
			field.Hint = w.T("weekdays")
		}
		fields = append(fields, field)
	}
	// The hint and the note put the blueprint's destination in words. The origin address reads as the chat where the job was made.
	hint, nothing := w.T("The chat where it was made"), w.T("Results go to the chat the job was set up from, or to icebath notices when there is none.")
	if sends := blueprint.GetDeliver(); sends != "" && sends != "origin" {
		hint, nothing = sends, w.T("Results go where the blueprint sends them: %s.", sends)
	}
	fields = append(fields, cronField{Field: kit.Field{Key: "deliver", Label: w.T("Deliver to"), Kind: kit.FieldChoice, Options: deliver, Hint: hint,
		Help: w.T("Pick a place, or type addresses separated by commas.")}, Custom: true,
		Below: func(values map[string]string) m.Node {
			return cronCheck(cronCheckProps{Addresses: values["deliver"], Nothing: nothing})
		}})
	return cronForm(cronFormProps{
		Title: w.T("Set up %s", title), About: blueprint.GetDescription(), Fields: fields, Action: w.T("Create"), Close: p.Close,
		Submit: func(_ context.Context, values map[string]string) error {
			slots := map[string]string{}
			for _, slot := range blueprint.GetSlots() {
				if value := strings.TrimSpace(values["slot:"+slot.GetName()]); value != "" {
					slots[slot.GetName()] = value
				}
			}
			answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*cronv1.SaveResponse, error) {
				return cronv1connect.NewCronServiceClient(conn).Fill(ctx, &cronv1.FillRequest{Key: blueprint.GetKey(), Values: slots,
					Deliver: strings.TrimSpace(values["deliver"]), Name: strings.TrimSpace(values["name"]), RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			cronSaid(app, w.T("Scheduled jobs"), w.T("Created %s.", cmp.Or(answer.GetJob().GetTitle(), title)))
			cronWarn(app, w.T("Scheduled jobs"), answer.GetNotices())
			if p.Done != nil {
				p.Done(answer.GetJob().GetId())
			}
			return nil
		},
	})
})
