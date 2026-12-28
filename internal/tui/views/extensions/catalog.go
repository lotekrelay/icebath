package extensions

import (
	"context"
	"strings"
	"time"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type catalogProps struct {
	desk
	marks string // Changes when an extension is added or removed, which changes the entries marked as installed
}

// catalogTab lists the catalog by category, next to the selected entry's details.
var catalogTab = component.New(func(c *state.Ctx, props catalogProps) element.Node {
	d := props.desk
	// The number of times the user asked to fetch the catalog again instead of using the server's copy, which it keeps for a day.
	fresh, setFresh := state.UseState(c, 0)
	selected, setSelected := state.UseState(c, "")
	read := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.CatalogResponse, error) {
		return d.api().Catalog(ctx, &extensionsv1.CatalogRequest{Profile: d.profile, Fresh: fresh > 0})
	}, d.profile, props.marks, fresh)
	entries := read.Value.GetEntries()
	var current *extensionsv1.Entry
	for _, e := range entries {
		if e.GetName() == selected {
			current = e
		}
	}
	if current == nil && len(entries) > 0 {
		current = entries[0]
	}
	review := func(e *extensionsv1.Entry) {
		d.env.Push(kit.T("Review"), reviewPage(reviewProps{desk: d, load: inspecting(d, e.GetName(), ""), leave: func() { d.env.Back() }}))
	}
	open := func(e *extensionsv1.Entry) {
		d.env.Push(e.GetTitle(), entryPage(entryProps{desk: d, entry: e, review: review}))
	}
	actions := []kit.Action{
		{Label: kit.T("Review and install"), Key: "i", Primary: true, Hidden: current == nil || current.GetInstalled(),
			Disabled: current.GetProblem() != "", Do: func() { review(current) }},
		{Label: kit.T("Show extension"), Key: "o", Hidden: !current.GetInstalled(),
			Do: func() { d.push(current.GetTitle(), current.GetName(), tabOverview) }},
	}
	actions = append(actions, sourceActions(d)...)
	actions = append(actions,
		kit.Action{Label: kit.T("Picks for new users"), Key: "p", Do: func() {
			d.env.Push(kit.T("Picks for new users"), presencePage(presenceProps{desk: d}))
		}},
		kit.Action{Label: kit.T("Removed"), Key: "t", Hidden: len(read.Value.GetRemoved()) == 0, Do: func() {
			d.env.Push(kit.T("Removed from the catalog"), removedPage(removedProps{removed: read.Value.GetRemoved()}))
		}},
		kit.Action{Label: kit.T("Refresh the catalog"), Key: "r", Disabled: read.Pending, Do: func() { setFresh(fresh + 1) }})
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Catalog"), Actions: actions},
		banner(style.Warning, read.Value.GetError()),
		kit.Load(read, func(r *extensionsv1.CatalogResponse) element.Node {
			if len(entries) == 0 {
				return kit.Empty(kit.T("The catalog is empty."))
			}
			all := component.List(component.ListProps[*extensionsv1.Entry]{
				Collection: component.Collection[*extensionsv1.Entry]{
					Props: component.Props{Label: kit.T("Catalog"), Style: kit.Fill},
					Items: entries, ItemKey: (*extensionsv1.Entry).GetName,
					ItemText: func(e *extensionsv1.Entry) string {
						return strings.Join([]string{e.GetTitle(), e.GetName(), e.GetDescription(), list(e.GetTags()), list(e.GetTools())},
							" ")
					},
					Selected: state.Bind(current.GetName(), setSelected), Filter: component.Filter{Show: true}, ScrollMargin: 1,
					OnActivate: func(e component.Entry[*extensionsv1.Entry]) { open(e.Item) },
				},
				Group: func(e *extensionsv1.Entry) string { return kit.Or(kit.Humanize(e.GetCategory()), kit.T("Other")) },
				Render: func(e component.Entry[*extensionsv1.Entry]) element.Node {
					label, tone := entryMark(e.Item)
					return component.Row(component.Props{Gap: 1},
						component.Text(e.Item.GetTitle(), style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero,
							TextWrap: style.WrapTruncate}),
						kit.Badge(label, tone))
				},
			})
			return kit.Split("extensions-catalog", 0.42, all, entryView(entryProps{desk: d, entry: current}).Key("entry"))
		}))
})

// entryMark returns a one-word label for an entry, and its tone.
func entryMark(e *extensionsv1.Entry) (string, style.Tone) {
	switch {
	case e.GetInstalled():
		return kit.T("Installed"), style.Success
	case e.GetProblem() != "":
		return kit.T("Unsupported"), style.Neutral
	case e.GetOnboarding():
		return kit.T("Pick"), style.Primary
	}
	return kit.Humanize(e.GetTier()), style.Neutral
}

type entryProps struct {
	desk
	entry  *extensionsv1.Entry
	review func(*extensionsv1.Entry)
}

// entryPage shows a catalog entry on its own page.
var entryPage = component.New(func(c *state.Ctx, props entryProps) element.Node {
	e := props.entry
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Review and install"), Key: "i", Primary: true, Disabled: e.GetInstalled() || e.GetProblem() != "",
			Do: func() { props.review(e) }},
		{Label: kit.T("Documentation"), Key: "h", Hidden: e.GetDocs() == "", Do: func() { props.env.OpenLink(e.GetDocs()) }},
		{Label: kit.T("Source code"), Key: "g", Hidden: e.GetRepo() == "", Do: func() { props.env.OpenLink(e.GetRepo()) }},
	}}, entryView(props))
})

// entryView shows a catalog entry's details, and whether the server's computer has the program it needs.
var entryView = component.New(func(c *state.Ctx, props entryProps) element.Node {
	d, e := props.desk, props.entry
	// The server reads the entry's manifest for this, so the call waits until the user stays on the entry.
	name := state.UseDebounce(c, e.GetName(), 300*time.Millisecond)
	there := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.PresenceResponse, error) {
		return d.api().Presence(ctx, &extensionsv1.PresenceRequest{Profile: d.profile, Names: []string{name}})
	}, d.profile, name)
	program := kit.Fact{Label: kit.T("Program"), Value: kit.T("Checking")}
	switch {
	case there.Err != nil && !there.Pending:
		program.Value, program.Tone = kit.Said(there.Err), style.Warning
	case there.Loaded && !there.Pending && name == e.GetName():
		program.Value = kit.T("Unknown")
		for _, p := range there.Value.GetEntries() {
			words, tone := presenceWords(p.GetState())
			program.Value, program.Tone = strings.TrimSpace(words+". "+p.GetSentence()), tone
		}
	}
	return scroll(
		component.Row(component.Props{Gap: 1}, kit.Strong(e.GetTitle()), kit.Quiet(e.GetVersion()),
			kit.Badge(kit.Humanize(e.GetTier()), style.Primary)),
		banner(style.Warning, e.GetProblem()),
		component.Text(e.GetDescription()),
		kit.Facts(
			program,
			kit.Fact{Label: kit.T("Tools"), Value: list(e.GetTools())},
			kit.Fact{Label: kit.T("Hooks"), Value: list(e.GetHooks())},
			kit.Fact{Label: kit.T("Needs"), Value: list(e.GetNeeds())},
			kit.Fact{Label: kit.T("Runs on"), Value: systems(e.GetPlatforms())},
			kit.Fact{Label: kit.T("Disclosure"), Value: e.GetDisclosure()},
			kit.Fact{Label: kit.T("Included with icebath"), Value: yes(e.GetDefault())},
			kit.Fact{Label: kit.T("License"), Value: e.GetLicense()},
			kit.Fact{Label: kit.T("Tags"), Value: list(e.GetTags())},
			kit.Fact{Label: kit.T("Source code"), Value: e.GetRepo()},
			kit.Fact{Label: kit.T("Documentation"), Value: e.GetDocs()},
			kit.Fact{Label: kit.T("Name"), Value: e.GetName()},
		),
		sectionOf(kit.T("Known issues"), bullets(e.GetIssues())),
	)
})

type presenceProps struct {
	desk
	names []string // Catalog names to check. Empty means the picks for new users.
}

// presencePage shows whether the server's computer has the programs that catalog extensions need.
var presencePage = component.New(func(c *state.Ctx, props presenceProps) element.Node {
	d := props.desk
	asked, setAsked := state.UseState(c, strings.Join(props.names, " "))
	found := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.PresenceResponse, error) {
		if asked == "" {
			return d.api().Onboarding(ctx, &extensionsv1.OnboardingRequest{Profile: d.profile})
		}
		return d.api().Presence(ctx, &extensionsv1.PresenceRequest{Profile: d.profile, Names: strings.Fields(asked)})
	}, d.profile, asked)
	about := kit.T("Catalog extensions that are picked for new users and can run on the server's computer.")
	if asked != "" {
		about = kit.T("See whether the server's computer has the programs these extensions need.")
	}
	return kit.Body(kit.BodyProps{About: about, Group: kit.T("Programs"), Actions: []kit.Action{
		{Label: kit.T("Check others"), Key: "l", Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Check for programs"), Label: kit.T("Extensions"), Yes: kit.T("Check"),
				Value: asked, Optional: true,
				Hint: kit.T("Enter catalog names separated by spaces. Leave it empty to check the picks for new users."),
				Submit: func(_ context.Context, names string) error {
					setAsked(strings.Join(strings.Fields(names), " "))
					return nil
				},
			})
		}},
		{Label: kit.T("Check again"), Key: "r", Do: found.Reload},
	}},
		kit.Load(found, func(r *extensionsv1.PresenceResponse) element.Node {
			return kit.Table(kit.TableProps[*extensionsv1.Presence]{
				Label: kit.T("Extensions and their programs"), Items: r.GetEntries(), Key: (*extensionsv1.Presence).GetName,
				Empty: kit.T("The catalog does not have any of these for this computer."),
				Columns: []kit.Column[*extensionsv1.Presence]{
					{Title: kit.T("Extension"), Width: style.Fr(2), Text: (*extensionsv1.Presence).GetTitle},
					{Title: kit.T("Program"), Width: 13, Text: func(p *extensionsv1.Presence) string {
						words, _ := presenceWords(p.GetState())
						return words
					}, Tone: func(p *extensionsv1.Presence) style.Tone {
						_, tone := presenceWords(p.GetState())
						return tone
					}},
					{Title: kit.T("Missing"), Width: style.Fr(3), Text: (*extensionsv1.Presence).GetSentence},
					{Title: kit.T("Description"), Width: style.Fr(3), Quiet: true, Text: (*extensionsv1.Presence).GetDescription},
				},
				OnOpen: func(p *extensionsv1.Presence) {
					words, tone := presenceWords(p.GetState())
					d.env.Show(p.GetTitle(), kit.Facts(
						kit.Fact{Label: kit.T("Program"), Value: words, Tone: tone},
						kit.Fact{Label: kit.T("Missing"), Value: p.GetSentence()},
						kit.Fact{Label: kit.T("Description"), Value: p.GetDescription()},
						kit.Fact{Label: kit.T("Disclosure"), Value: p.GetDisclosure()},
						kit.Fact{Label: kit.T("Trust"), Value: kit.Humanize(p.GetTier())},
						kit.Fact{Label: kit.T("Runs on"), Value: systems(p.GetPlatforms())},
						kit.Fact{Label: kit.T("Name"), Value: p.GetName()},
					))
				},
				Actions: func(p *extensionsv1.Presence) []kit.Action {
					return []kit.Action{{Label: kit.T("Review and install"), Key: "i", Do: func() {
						d.env.Push(kit.T("Review"), reviewPage(reviewProps{desk: d, load: inspecting(d, p.GetName(), ""),
							leave: func() { d.env.Back() }}))
					}}}
				},
			})
		}))
})

type removedProps struct {
	removed []*extensionsv1.Removed
}

// removedPage lists the extensions that were removed from the catalog, with the reasons. The server refuses to install them.
var removedPage = component.New(func(c *state.Ctx, props removedProps) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{About: kit.T("These extensions were removed from the catalog, and icebath does not install " +
		"them.")},
		kit.Table(kit.TableProps[*extensionsv1.Removed]{
			Label: kit.T("Removed from the catalog"), Items: props.removed, Key: (*extensionsv1.Removed).GetName,
			Columns: []kit.Column[*extensionsv1.Removed]{
				{Title: kit.T("Extension"), Width: style.Fr(1), Text: (*extensionsv1.Removed).GetName},
				{Title: kit.T("When"), Width: 12, Text: (*extensionsv1.Removed).GetDate},
				{Title: kit.T("Why"), Width: style.Fr(3), Text: (*extensionsv1.Removed).GetReason},
			},
			OnOpen: func(r *extensionsv1.Removed) { env.Show(r.GetName(), component.Text(r.GetReason())) },
		}))
})
