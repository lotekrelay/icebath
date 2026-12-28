package settings

import (
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type chooseProps struct {
	desk
	setting *configv1.Setting
	current []string               // Values that are chosen
	blank   bool                   // Offers an empty choice if the setting can be empty
	keep    bool                   // Keeps the list open after a choice, to choose more
	pick    func(*configv1.Option) // Called with the choice. Nil means the empty choice.
}

// choose lists a setting's choices. The server searches a long list, and typed text can be used exactly as entered if the setting
// allows it.
var choose = component.New(func(c *state.Ctx, props chooseProps) element.Node {
	s := props.setting
	query, setQuery := state.UseState(c, "")
	selected, setSelected := state.UseState(c, "")
	rested := state.UseDebounce(c, strings.TrimSpace(query), typing)
	listed := kit.UseQuery(c, func(ctx context.Context) (*configv1.OptionsResponse, error) {
		return props.api().Options(ctx, &configv1.OptionsRequest{Profile: props.profile, Key: s.GetKey(), Picks: s.GetPicks(), Query: rested})
	}, s.GetKey(), rested, props.profile)
	// The previous search's choices stay until the next search's choices arrive.
	last := state.UseRef[*configv1.OptionsResponse](c, nil)
	if listed.Loaded {
		last.Current = listed.Value
	}
	answer := last.Current
	if answer == nil {
		return kit.Load(listed, func(*configv1.OptionsResponse) element.Node { return nil })
	}

	const blankKey, typedKey = "\x00blank", "\x00typed"
	type option struct {
		*configv1.Option
		key string
	}
	var options []option
	if props.blank && query == "" && icebath.ValueText(s.GetDefaultValue()) == "" &&
		!slices.ContainsFunc(answer.GetOptions(), func(o *configv1.Option) bool { return o.GetValue() == "" }) {
		options = append(options, option{key: blankKey, Option: &configv1.Option{
			Title: kit.Or(s.GetZero(), kit.T("Not set")), Description: kit.T("Leave it without a value"),
			Current: slices.Contains(props.current, ""),
		}})
	}
	exact := false
	for _, o := range answer.GetOptions() {
		exact = exact || o.GetValue() == strings.TrimSpace(query)
		options = append(options, option{key: "=" + o.GetValue(), Option: o})
	}
	if typed := strings.TrimSpace(query); typed != "" && answer.GetAllowCustom() && !exact {
		options = append(options, option{key: typedKey, Option: &configv1.Option{Value: typed, Title: kit.T("Use \"%s\"", typed)}})
	}
	// Until the user moves the selection, the current choice is selected.
	for _, o := range options {
		if selected == "" && slices.Contains(props.current, o.GetValue()) {
			selected = o.key
		}
	}

	note := answer.GetNote()
	if answer.GetLocality() == configv1.PickerLocality_PICKER_LOCALITY_CLIENT_PREFERRED && !icebath.SameComputer(props.env.Client.Reach().Server) {
		note = joined(note, kit.T("These choices are on the server's computer, not on this computer."))
	}
	filter := s.GetPicker().GetSearchable() || answer.GetAllowCustom() || len(answer.GetOptions()) > 8 || query != ""
	high := min(max(len(options), 2), 9)
	if props.keep {
		high = min(high, 6)
	}
	if filter {
		high++
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		component.List(component.ListProps[option]{
			Collection: component.Collection[option]{
				Props:   component.Props{Label: s.GetTitle(), AutoFocus: true, Style: style.Style{Height: style.Cells(high), FlexShrink: style.Off}},
				Items:   options,
				ItemKey: func(o option) string { return o.key }, ItemText: func(o option) string { return o.GetTitle() },
				Selected: state.Bind(selected, setSelected),
				Filter: component.Filter{
					Show:  filter,
					Query: state.Bind(query, setQuery), Manual: true, Loading: listed.Pending,
					Placeholder: either(answer.GetAllowCustom(), kit.T("Press / to search or type a value"), kit.T("Press / to search")),
				},
				OnActivate: func(e component.Entry[option]) {
					switch {
					case e.Item.GetUnavailable():
						props.env.Notify(style.Warning, e.Item.GetTitle(), kit.Or(e.Item.GetDescription(), kit.T("You cannot choose this right now.")))
						return
					case e.Item.key == blankKey:
						props.pick(nil)
					default:
						props.pick(e.Item.Option)
					}
					if props.keep {
						setQuery("")
					}
				},
			},
			Group: func(o option) string { return o.GetGroup() },
			Render: func(e component.Entry[option]) element.Node {
				mark, tone := "  ", style.Neutral
				if slices.Contains(props.current, e.Item.GetValue()) && e.Item.key != typedKey {
					mark, tone = component.IconCheck.Glyph()+" ", style.Primary
				}
				if e.Item.GetUnavailable() {
					tone = style.Warning
				}
				said := strings.Join(strings.Fields(e.Item.GetDescription()), " ")
				return component.Row(component.Props{Gap: 1},
					component.Text(mark+kit.Or(e.Item.GetTitle(), e.Item.GetValue()), style.Style{FlexShrink: style.Off}),
					kit.Badge(e.Item.GetBadge(), tone),
					quietLine(said),
				)
			},
		}),
		kit.Quiet(note),
	)
})
