package pets

import (
	"context"

	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// extent sets how much a hatch draws: the number of first looks, and whether to draw the looking poses. The zero value uses the settings.
type extent struct {
	Looks   int  // The number of first looks to choose from. Zero uses the setting.
	Looking want // Whether to draw the looking poses
}

// want is a yes or no answer that can also defer to the settings.
type want int

const (
	wantSetting want = iota
	wantYes
	wantNo
)

// flag returns the answer's value for a request. Nil means that the setting decides.
func (w want) flag() *bool {
	if w == wantSetting {
		return nil
	}
	yes := w == wantYes
	return &yes
}

// mostLooks is the maximum number of first looks that the server draws.
const mostLooks = 4

// extentFields returns the fields that edit an extent.
func extentFields(value state.Binding[extent]) []element.Node {
	looks := []component.Choice[int]{{Item: component.Item{Label: kit.T("Use the setting")}, Value: 0}}
	for n := 1; n <= mostLooks; n++ {
		looks = append(looks, component.Choice[int]{Item: component.Item{Label: kit.N(n, "%d look", "%d looks", n)}, Value: n})
	}
	return []element.Node{
		component.Select(component.SelectProps[int]{
			Field: component.Field[int]{
				Props: component.Props{Label: kit.T("First looks")}, Value: value.Field(func(e *extent) *int { return &e.Looks }),
				Hint: kit.T("How many looks to choose from. The image service charges for each picture."),
			},
			Choices: component.Choices[int]{Options: looks},
		}),
		component.Select(component.SelectProps[want]{
			Field: component.Field[want]{
				Props: component.Props{Label: kit.T("Looking poses")}, Value: value.Field(func(e *extent) *want { return &e.Looking }),
				Hint: kit.T("Also draws the pet looking in 16 directions."),
			},
			Choices: component.Choices[want]{Options: []component.Choice[want]{
				{Item: component.Item{Label: kit.T("Use the setting")}, Value: wantSetting},
				{Item: component.Item{Label: kit.T("Draw them")}, Value: wantYes},
				{Item: component.Item{Label: kit.T("Skip them")}, Value: wantNo},
			}},
		}),
	}
}

// quote shows a hatch's image service, the number of pictures to draw and the price per picture, or the reason why hatching is
// unavailable.
var quote = component.New(func(c *state.Ctx, e extent) element.Node {
	env := kit.Use(c)
	asked := kit.UseQuery(c, func(ctx context.Context) (*petv1.QuoteResponse, error) {
		return service(env).Quote(ctx, &petv1.QuoteRequest{Looks: int32(e.Looks), Looking: e.Looking.flag()})
	}, e)
	switch {
	case asked.Err != nil:
		return kit.Failed(asked.Err, asked.Reload)
	case !asked.Loaded:
		return kit.Loading(kit.T("Loading the cost"))
	}
	q := asked.Value
	pictures := kit.Number(q.GetLeast())
	if q.GetMost() > q.GetLeast() {
		pictures = kit.T("%d to %d", q.GetLeast(), q.GetMost())
	}
	var problem, price element.Node
	if q.GetProblem() != "" {
		problem = component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
			kit.Banner(style.Warning, q.GetProblem()),
			kit.Buttons(
				kit.Action{Label: kit.T("Set up an image service"), Do: func() { env.Open("images", "") }},
				kit.Action{Label: kit.T("Choose the service for hatching"), Do: func() { env.Open(kit.SettingsView, settingService) }},
				kit.Action{Label: kit.T("Check again"), Do: asked.Reload},
			))
	} else {
		price = kit.Facts(
			kit.Fact{Label: kit.T("Image service"), Value: kit.Or(q.GetTitle(), q.GetService())},
			kit.Fact{Label: kit.T("Model"), Value: q.GetModel()},
			kit.Fact{Label: kit.T("Price per picture"), Value: kit.Or(q.GetPrice(), kit.T("The service does not list a price."))},
		)
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
		problem, price, kit.Facts(kit.Fact{Label: kit.T("Pictures to draw"), Value: pictures}))
})

// showQuote opens a dialog with a hatch's cost, based on the options the user picks.
func showQuote(env *kit.Env) {
	env.Dialog(kit.Dialog{Title: kit.T("Hatching costs"), Width: 76, Body: func(func()) element.Node { return quoteBody() }})
}

// quoteBody is the content of showQuote's dialog.
var quoteBody = component.View(func(c *state.Ctx) element.Node {
	value := state.UseBinding(c, state.Default(extent{}))
	return component.Col(component.Props{Gap: 1}, append(extentFields(value), quote(value.Get()))...)
})
