package settings

import (
	"context"
	"slices"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// typing is how long a field has to be idle before the server is asked about its text.
const typing = 250 * time.Millisecond

type sectionsProps struct {
	desk
	all    *catalog
	aim    aim
	reload func()
}

// sections shows the tree of sections and the selected section's settings. Search results replace both.
var sections = component.New(func(c *state.Ctx, props sectionsProps) element.Node {
	all := props.all
	section, setSection := state.UseState(c, firstSection(all, props.aim.section))
	expanded, setExpanded := state.UseStateFunc(c, func() []string {
		var keys []string
		for _, g := range all.groups {
			keys = append(keys, g.key)
		}
		return append(keys, all.path(section)...)
	})
	selected, setSelected := state.UseState(c, props.aim.setting)
	query, setQuery := state.UseState(c, props.aim.search)
	advanced, setAdvanced := state.UseState(c, false)
	internal, setInternal := state.UseState(c, false)
	changed, setChanged := state.UseState(c, false)
	list := state.UseRef(c, component.ListHandle{})
	search := state.UseRef(c, component.TextHandle{})
	tree := state.UseRef(c, component.ListHandle{})

	useChanges(c, props.desk, keysOf(all.placed[section]), props.reload)
	state.UseEffect(c, func() state.Cleanup {
		if props.aim.setting != "" {
			props.openKey(all, props.aim.setting, props.reload)
		}
		return nil
	}, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		tree.Current.ScrollToItem(section, style.Center)
		return nil
	}, state.OnMount)

	goTo := func(b *branch) {
		setQuery("")
		setSection(b.key)
		setSelected("")
		keys := slices.Clone(expanded)
		for _, key := range all.path(b.key) {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
		setExpanded(keys)
	}
	at := all.branches[section]
	reset := resettable(all.placed[section])
	kit.UseActions(c, kit.T("Settings"),
		kit.Action{Label: kit.T("Search"), Key: "f", Do: func() { search.Current.Focus() }},
		kit.Action{Label: either(advanced, kit.T("Hide advanced"), kit.T("Show advanced")), Key: "v", Do: func() { setAdvanced(!advanced) }},
		kit.Action{Label: either(changed, kit.T("Show all"), kit.T("Only changed")), Key: "c", Do: func() { setChanged(!changed) }},
		kit.Action{Label: either(internal, kit.T("Hide internal"), kit.T("Show internal")), Key: "i", Do: func() { setInternal(!internal) }},
		kit.Action{
			Label: kit.T("Reset this section"), Key: "z", Tone: style.Danger, Hidden: at == nil || at.section == nil || len(reset) == 0,
			Confirm: kit.N(len(reset), "Set the %d changed setting in %s back to its default?",
				"Set the %d changed settings in %s back to their defaults?", len(reset), sectionTitle(all, section)),
			Run: func(ctx context.Context) error {
				var values []icebath.SettingValue
				for _, s := range reset {
					for _, v := range resetting(s) {
						if !slices.ContainsFunc(values, func(have icebath.SettingValue) bool { return have.Key == v.Key }) {
							values = append(values, v)
						}
					}
				}
				return props.save(ctx, sectionTitle(all, section), "", values, props.reload)
			},
		},
		kit.Action{Label: kit.T("Look up a value"), Key: "l", Do: props.lookUp},
		kit.Action{Label: kit.T("Reload"), Key: "r", Do: props.reload},
	)

	hide := func(s *configv1.Setting) bool {
		return s.GetInternal() && !internal || s.GetAdvanced() && !advanced && !s.GetChanged() && s.GetKey() != selected || changed && !s.GetChanged()
	}
	body := component.Responsive(column, func(size style.Size) element.Node {
		sides := component.SplitPaneProps{
			Props: component.Props{ID: "settings-sections", Style: style.Merge(kit.Fill, style.Style{Surface: style.Surface{Material: style.Plain}})},
			Ratio: state.Default(0.3), MinFirst: 20, MinSecond: 30,
		}
		if size.W < 66 {
			sides.FlexDirection, sides.MinFirst, sides.MinSecond = style.Column, 4, 6
		}
		return component.SplitPane(sides,
			component.Tree(component.TreeProps[*branch]{
				Collection: component.Collection[*branch]{
					Props: component.Props{Label: kit.T("Sections"), AutoFocus: props.aim.search == "", Style: kit.Fill},
					Ref:   tree, Items: all.groups, ItemKey: func(b *branch) string { return b.key },
					ItemText: func(b *branch) string { return b.title }, ScrollMargin: 1,
					Selected: state.Bind(section, func(key string) {
						setSection(key)
						setSelected("")
					}),
					OnActivate: func(e component.Entry[*branch]) {
						if len(e.Item.below) == 0 {
							list.Current.Focus()
						}
					},
				},
				Children: func(b *branch) []*branch { return b.below },
				Expanded: state.Bind(expanded, setExpanded),
				Render:   func(e component.Entry[*branch]) element.Node { return twig(e.Item) },
			}),
			sectionPane(sectionPaneProps{
				desk: props.desk, all: all, at: at, group: groupOf(all, section), hide: hide, changed: changed,
				selected: state.Bind(selected, setSelected), list: list, open: goTo, reload: props.reload,
			}),
		)
	})
	if query != "" {
		body = found(foundProps{
			desk: props.desk, all: all, query: query, selected: state.Bind(selected, setSelected), list: list, open: goTo, reload: props.reload,
		})
	}
	return component.Col(column,
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
			component.Input(component.InputProps{TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{AutoFocus: props.aim.search != "", Style: style.Style{Height: 1, FlexGrow: 1}},
					Value: state.Bind(query, setQuery),
				},
				Ref: search, Placeholder: kit.T("Search every setting"),
				OnSubmit: func(string) { list.Current.Focus() },
			}}),
			kit.Buttons(
				kit.Action{Label: kit.T("Back to the sections"), Hidden: query == "", Do: func() { setQuery("") }},
				kit.Action{Label: either(advanced, kit.T("Hide advanced"), kit.T("Show advanced")), Key: "v", Hidden: query != "",
					Do: func() { setAdvanced(!advanced) }},
				kit.Action{Label: either(changed, kit.T("Show all"), kit.T("Only changed")), Key: "c", Hidden: query != "",
					Do: func() { setChanged(!changed) }},
			),
		),
		body,
	)
})

// either returns yes if on is set, and no otherwise.
func either(on bool, yes, no string) string {
	if on {
		return yes
	}
	return no
}

// firstSection returns the section to start with: the requested section, or the first section in the tree.
func firstSection(all *catalog, asked string) string {
	if all.branches[asked] != nil {
		return asked
	}
	for _, g := range all.groups {
		for _, b := range g.below {
			return b.key
		}
	}
	return ""
}

// groupOf returns the group with a key, or nil.
func groupOf(all *catalog, key string) *branch {
	for _, g := range all.groups {
		if g.key == key {
			return g
		}
	}
	return nil
}

func sectionTitle(all *catalog, key string) string {
	return kit.Or(all.section(key).GetTitle(), key)
}

func keysOf(settings []*configv1.Setting) []string {
	keys := make([]string, len(settings))
	for i, s := range settings {
		keys[i] = s.GetKey()
	}
	return keys
}

// resettable returns the settings that differ from their defaults and can be reset here.
func resettable(settings []*configv1.Setting) []*configv1.Setting {
	var out []*configv1.Setting
	for _, s := range settings {
		if s.GetChanged() && s.GetSource() == configv1.Source_SOURCE_FILE && !s.GetCustom() && !s.GetInternal() && s.GetLocked() == "" {
			out = append(out, s)
		}
	}
	return out
}

// twig draws a section in the tree, with its number of settings and its number of changed settings.
func twig(b *branch) element.Node {
	if b.section == nil {
		return kit.Strong(b.title)
	}
	total := ""
	if n := b.section.GetTotal(); n > 0 {
		total = kit.Number(n)
	}
	marked := ""
	if n := b.section.GetChanged(); n > 0 {
		marked = kit.Number(n)
	}
	return component.Row(component.Props{Gap: 1},
		component.Text(b.title, style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate}),
		kit.Badge(marked, style.Primary),
		kit.Quiet(total),
	)
}

type sectionPaneProps struct {
	desk
	all       *catalog
	at, group *branch
	hide      func(*configv1.Setting) bool
	changed   bool
	selected  state.Binding[string]
	list      *state.RefObject[component.ListHandle]
	open      func(*branch)
	reload    func()
}

// sectionPane shows a section: its description, its manager, its settings, and the sections below it.
var sectionPane = component.New(func(c *state.Ctx, props sectionPaneProps) element.Node {
	var rows []row
	below, note := []*branch(nil), ""
	title, said := "", ""
	manage := kit.Action{Hidden: true}
	switch {
	case props.at != nil && props.at.section != nil:
		s := props.at.section
		title, said, below = s.GetTitle(), sentence(s.GetDescription()), props.at.below
		if len(s.GetTrail()) > 0 {
			title = s.GetTrail()[len(s.GetTrail())-1] + " / " + title
		}
		if scope := props.all.scope(s.GetScope()); scope != nil {
			said = joined(said, kit.T("Applies to: %s.", lower(scope.GetTitle())))
		}
		if s.GetDomain() != nil {
			manage = props.feature(s.GetDomain(), "")
			manage.Key = "m"
			said = joined(said, kit.T("Managed with: %s.", s.GetDomain().GetLabel()))
		}
		hidden := 0
		for _, setting := range props.all.placed[s.GetKey()] {
			if props.hide(setting) {
				if !setting.GetInternal() {
					hidden++
				}
				continue
			}
			heading := ""
			if setting.GetSection() != s.GetKey() {
				heading = props.all.section(setting.GetSection()).GetTitle()
			}
			rows = append(rows, row{key: setting.GetKey(), heading: heading, setting: setting})
		}
		switch {
		case hidden > 0 && props.changed:
			note = kit.N(hidden, "%d setting is not changed. Press c to show it.", "%d settings are not changed. Press c to show them.", hidden)
		case hidden > 0:
			note = kit.N(hidden, "%d advanced setting is hidden. Press v to show it.",
				"%d advanced settings are hidden. Press v to show them.", hidden)
		}
	case props.group != nil:
		title, below = props.group.title, props.group.below
	default:
		return kit.Empty(kit.T("Choose a section."))
	}
	kit.UseActions(c, kit.T("Settings"), manage)
	for _, b := range below {
		if props.changed && b.section.GetChanged() == 0 {
			continue
		}
		heading := ""
		if len(rows) > 0 || props.group == nil {
			heading = kit.T("Sections in %s", title)
		}
		rows = append(rows, row{key: "section:" + b.key, heading: heading, branch: b})
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.Edges{Left: 1}})},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(title), component.Spacer(), kit.Buttons(manage)),
		kit.Quiet(said),
		settingRows(rowsProps{
			desk: props.desk, all: props.all, label: title, rows: rows, note: note,
			empty:    either(props.changed, kit.T("Nothing has been changed here."), kit.T("There are no settings to show here.")),
			selected: props.selected, ref: props.list, open: props.open, reload: props.reload,
		}),
	)
})

// sentence returns a description from the server with a period at its end.
func sentence(said string) string {
	if said == "" || said[len(said)-1] == '.' {
		return said
	}
	return said + "."
}

type foundProps struct {
	desk
	all      *catalog
	query    string
	selected state.Binding[string]
	list     *state.RefObject[component.ListHandle]
	open     func(*branch)
	reload   func()
}

// found shows the sections and settings that match a search, best matches first.
var found = component.New(func(c *state.Ctx, props foundProps) element.Node {
	query := state.UseDebounce(c, props.query, typing)
	hits := kit.UseQuery(c, func(ctx context.Context) (*configv1.FindResponse, error) {
		return props.api().Find(ctx, &configv1.FindRequest{Profile: props.profile, Query: query})
	}, query, props.profile, props.all.list)
	return kit.Load(hits, func(r *configv1.FindResponse) element.Node {
		var rows []row
		for _, hit := range r.GetHits() {
			switch hit.GetKind() {
			case configv1.HitKind_HIT_KIND_SECTION:
				if b := props.all.branches[hit.GetKey()]; b != nil {
					rows = append(rows, row{key: "section:" + hit.GetKey(), heading: kit.T("Sections"), branch: b})
				}
			case configv1.HitKind_HIT_KIND_SETTING:
				if s := props.all.setting(hit.GetKey()); s != nil {
					rows = append(rows, row{key: hit.GetKey(), heading: kit.T("Settings"), setting: s})
				}
			}
		}
		return settingRows(rowsProps{
			desk: props.desk, all: props.all, label: kit.T("Search results"), rows: rows, empty: kit.T("No settings match your search."),
			note:     kit.N(len(rows), "%d match.", "%d matches.", len(rows)),
			selected: props.selected, ref: props.list, open: props.open, reload: props.reload,
		})
	})
})
