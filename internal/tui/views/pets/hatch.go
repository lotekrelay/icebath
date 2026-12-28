package pets

import (
	"context"
	"strings"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// described returns the description in the /hatch argument, or an empty string when the argument is a verb for an existing hatch.
func described(arg string) string {
	arg = strings.TrimSpace(arg)
	verb, rest, _ := strings.Cut(arg, " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(verb) {
	case "status", "stop", "cancel", "discard", "another", "resume":
		if rest == "" {
			return ""
		}
	case "pick":
		if strings.Trim(rest, "0123456789") == "" {
			return ""
		}
	case "keep":
		return ""
	}
	return arg
}

// hatchView lists the running and earlier hatches, shows the selected hatch with its actions, and has the form that starts a new hatch.
var hatchView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	concept := described(arg)
	starting, setStarting := state.UseState(c, concept != "")
	active, setActive := state.UseState(c, false)
	selected := state.UseBinding(c, state.Default(""))
	listed := kit.UseQuery(c, func(ctx context.Context) (*petv1.HatchesResponse, error) {
		return service(env).Hatches(ctx, &petv1.HatchesRequest{Active: active})
	}, active)
	useSignals(c, topicHatches, listed.Reload)

	if starting {
		return startForm(startProps{concept: concept, cancel: func() { setStarting(false) }, started: func(h *petv1.Hatching) {
			selected.Set(h.GetId())
			listed.Reload()
			setStarting(false)
		}})
	}
	filter := kit.Action{Label: kit.T("Hide ended hatches"), Key: "o", Hidden: len(listed.Value.GetHatches()) == 0, Do: func() { setActive(true) }}
	if active {
		filter = kit.Action{Label: kit.T("Show ended hatches"), Key: "o", Do: func() { setActive(false) }}
	}
	fresh := kit.Action{Label: kit.T("Hatch a new pet"), Key: "n", Primary: true, Do: func() { setStarting(true) }}
	return kit.Body(kit.BodyProps{
		Actions: []kit.Action{
			fresh, filter,
			{Label: kit.T("Hatching costs"), Key: "q", Do: func() { showQuote(env) }},
			{Label: kit.T("Installed pets"), Key: "p", Do: func() { env.Open("pets", "") }},
			{Label: kit.T("Hatching settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, settingStyle) }},
		},
	}, kit.Load(listed, func(r *petv1.HatchesResponse) element.Node {
		all := r.GetHatches()
		if len(all) == 0 {
			if active {
				return kit.Empty(kit.T("No pet is being hatched."))
			}
			return kit.Empty(kit.T("No pet is being hatched. Describe a pet, choose from the looks an image service draws, " +
				"and it hatches with all its moves."))
		}
		current := newest(all)
		for _, h := range all {
			if h.GetId() == selected.Get() {
				current = h
			}
		}
		var table element.Node
		if len(all) > 1 {
			table = kit.Table(kit.TableProps[*petv1.Hatching]{
				Label: kit.T("Hatches"), Items: all, Key: (*petv1.Hatching).GetId, Rows: 4,
				Selected: state.Bind(current.GetId(), selected.Set),
				Columns: []kit.Column[*petv1.Hatching]{
					{Title: kit.T("Pet"), Width: 20, Text: (*petv1.Hatching).GetTitle},
					{Title: kit.T("State"), Width: 18, Text: func(h *petv1.Hatching) string { return stateOf(h).label },
						Tone: func(h *petv1.Hatching) style.Tone { return stateOf(h).tone }},
					{Title: kit.T("Started"), Width: 16, Text: func(h *petv1.Hatching) string { return kit.Short(h.GetCreated().AsTime()) }},
					{Title: kit.T("Description"), Width: style.Fr(1), Quiet: true, Text: (*petv1.Hatching).GetConcept},
				},
			})
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			table, hatchPanel(hatchProps{listed: current, reload: listed.Reload}).Key(current.GetId()))
	}))
})

// newest returns the hatch that the slash command acts on: the first hatch in the list that has not ended.
// If every hatch has ended, it returns the first hatch. The server lists new hatches first.
func newest(all []*petv1.Hatching) *petv1.Hatching {
	for _, h := range all {
		if !h.GetEnded() {
			return h
		}
	}
	return all[0]
}

// standing is the label and tone for a hatch's state.
type standing struct {
	label string
	tone  style.Tone
}

// stateOf returns the label and tone for a hatch's state.
func stateOf(h *petv1.Hatching) standing {
	switch h.GetState() {
	case "drawing":
		return standing{kit.T("Drawing looks"), style.Primary}
	case "picking":
		return standing{kit.T("Pick a look"), style.Warning}
	case "hatching":
		return standing{kit.T("Drawing moves"), style.Primary}
	case "ready":
		return standing{kit.T("Hatched"), style.Success}
	case "stopped":
		return standing{kit.T("Stopped"), style.Warning}
	case "failed":
		return standing{kit.T("Failed"), style.Danger}
	case "cancelled":
		return standing{kit.T("Cancelled"), style.Neutral}
	case "kept":
		return standing{kit.T("Kept"), style.Success}
	case "discarded":
		return standing{kit.T("Discarded"), style.Neutral}
	}
	return standing{kit.Humanize(h.GetState()), style.Neutral}
}

// useStyles returns the server's art styles for pets, read from the choices in the art style setting.
func useStyles(c *state.Ctx) []*configv1.Option {
	env := kit.Use(c)
	return kit.UseQuery(c, func(ctx context.Context) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(env.Conn()).Options(ctx, &configv1.OptionsRequest{Key: settingStyle})
	}).Value.GetOptions()
}

// draft is the user's input for a new hatch.
type draft struct {
	Concept, Title, Style string
	Extent                extent
}

// startProps are the props of startForm.
type startProps struct {
	concept string                  // Initial description
	started func(h *petv1.Hatching) // Called with the hatch after it starts
	cancel  func()                  // Leaves the form
}

// startForm asks for the new pet's description, shows the cost, and starts the hatch.
var startForm = component.New(func(c *state.Ctx, props startProps) element.Node {
	env := kit.Use(c)
	value := state.UseBinding(c, state.Default(draft{Concept: props.concept}))
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	d := value.Get()
	styles := []component.Choice[string]{{Item: component.Item{ID: "none", Label: kit.T("Use the setting")}}}
	for _, o := range useStyles(c) {
		styles = append(styles, component.Choice[string]{
			Item: component.Item{Label: kit.Or(o.GetTitle(), o.GetValue()), Description: o.GetDescription()}, Value: o.GetValue(),
		})
	}
	send := func() {
		if busy {
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			answer, err := service(env).Hatch(env.Life(), &petv1.HatchRequest{
				Concept: d.Concept, Title: d.Title, Style: d.Style, Looks: int32(d.Extent.Looks), Looking: d.Extent.Looking.flag(),
				RequestId: uuid.NewString(),
			})
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			props.started(answer.GetHatch())
		}()
	}
	var status element.Node
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Label: kit.T("Starting the hatch")})
	case failed != "":
		status = kit.Banner(style.Danger, failed)
	}
	fields := []element.Node{
		component.TextArea(component.TextAreaProps{Rows: 2, MaxRows: 6, TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Description"), AutoFocus: true},
				Value: value.Field(func(d *draft) *string { return &d.Concept }),
			},
			Placeholder: kit.T("A sleepy fox in a scarf"),
		}}),
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Title")}, Value: value.Field(func(d *draft) *string { return &d.Title }),
				Hint: kit.T("The pet's title. If you leave it empty, the title comes from the description."),
			},
		}}),
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Art style")}, Value: value.Field(func(d *draft) *string { return &d.Style }),
			},
			Choices: component.Choices[string]{Options: styles},
		}),
	}
	fields = append(fields, extentFields(value.Field(func(d *draft) *extent { return &d.Extent }))...)
	return kit.Body(kit.BodyProps{
		About: kit.T("An image service draws a few looks for the pet. After you pick a look, it draws all the moves."),
		Actions: []kit.Action{
			{Label: kit.T("Hatch"), Key: "ctrl+s", Global: true, Primary: true, Disabled: busy || strings.TrimSpace(d.Concept) == "", Do: send},
			{Label: kit.T("Cancel"), Key: "b", Do: props.cancel},
		},
	},
		component.Col(component.Props{FlexShrink: style.Off}, status),
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
			component.Col(component.Props{Gap: 1}, append(fields, kit.Section(kit.T("Cost"), quote(d.Extent)))...)),
	)
})
