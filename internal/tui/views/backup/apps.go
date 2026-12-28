package backup

import (
	"context"
	"sort"

	icebath "github.com/lotekrelay/icebath-server/v2"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// origin is a row in the app table: another agent app at one of the locations where the server found its data.
type origin struct {
	source *migratev1.Source
	place  *migratev1.Place // Nil when nothing was found
}

// key identifies an app at a location.
func (a origin) key() string { return a.source.GetName() + "\x00" + a.place.GetPath() }

// appsProps are the props of appsTab.
type appsProps struct {
	sources kit.Query[*migratev1.SourcesResponse]
	kept    *shelf
}

// appsTab lists the apps the server supports for imports. Apps with data on the server's computer come first.
var appsTab = component.New(func(c *state.Ctx, props appsProps) element.Node {
	env := kit.Use(c)
	plan := func(a origin) {
		if a.place == nil && a.source.GetPrompt() != "" {
			env.Push(a.source.GetTitle(), exportPage(exportProps{source: a.source, kept: props.kept}))
			return
		}
		pushPlan(env, props.kept, a.source.GetTitle(), &migratev1.Ask{Source: a.source.GetName(), Place: a.place.GetPath()})
	}
	return kit.Body(kit.BodyProps{
		Plain:   true,
		About:   kit.T("Choose an app to see what you can import from it. Nothing is imported until you have seen the plan."),
		Actions: []kit.Action{{Label: kit.T("Search again"), Key: "r", Do: props.sources.Reload}},
	}, kit.Load(props.sources, func(r *migratev1.SourcesResponse) element.Node {
		var rows []origin
		for _, s := range r.GetSources() {
			for _, p := range s.GetPlaces() {
				rows = append(rows, origin{source: s, place: p})
			}
			if len(s.GetPlaces()) == 0 {
				rows = append(rows, origin{source: s})
			}
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].place != nil && rows[j].place == nil })
		return lead(kit.Table(kit.TableProps[origin]{
			Label: kit.T("Apps"), Items: rows, Key: origin.key, Selected: first(rows, origin.key), OnOpen: plan,
			Empty: kit.T("This server has no importers."),
			Columns: []kit.Column[origin]{
				{Title: kit.T("App"), Width: 14, Text: func(a origin) string { return a.source.GetTitle() }},
				{Title: kit.T("Found"), Width: style.Fr(3), Text: foundAt, Tone: func(a origin) style.Tone {
					if a.place == nil {
						return style.Neutral
					}
					return style.Success
				}},
				{Title: kit.T("Imported"), Width: 15, Text: func(a origin) string { return kit.Short(at(a.place.GetLast().GetAt())) }},
				{Title: kit.T("What can be imported"), Width: style.Fr(2), Quiet: true, Text: func(a origin) string { return a.source.GetAbout() }},
			},
			Actions: func(a origin) []kit.Action { return appActions(env, props.kept, a) },
		}))
	}))
})

// foundAt describes where an app's data is.
func foundAt(a origin) string {
	switch {
	case a.place != nil:
		return kit.Or(plain(a.place.GetPath()), a.place.GetLabel())
	case a.source.GetPasted():
		return kit.T("From an export")
	}
	return kit.T("Not found")
}

// appActions returns an app's actions.
func appActions(env *kit.Env, kept *shelf, a origin) []kit.Action {
	s, last := a.source, a.place.GetLast()
	return []kit.Action{
		{Label: kit.T("Plan the import"), Key: "p", Primary: true, Hidden: a.place == nil, Do: func() {
			pushPlan(env, kept, s.GetTitle(), &migratev1.Ask{Source: s.GetName(), Place: a.place.GetPath()})
		}},
		{Label: kit.T("Read another folder"), Key: "o", Do: func() { askPlace(env, kept, s) }},
		{Label: kit.T("Get an export"), Key: "x", Hidden: s.GetPrompt() == "", Do: func() {
			env.Push(s.GetTitle(), exportPage(exportProps{source: s, kept: kept}))
		}},
		{Label: kit.T("Paste an export"), Key: "v", Hidden: !s.GetPasted(), Do: func() { askPaste(env, kept, s) }},
		{Label: kit.T("Import the changes"), Key: "g", Hidden: last == nil || last.GetPlace() == "",
			Do: func() { again(env, kept, []*migratev1.Imported{last}) }},
		undoAction(env, kept, last),
		{Label: kit.T("Rename its folder"), Key: "c", Hidden: !s.GetCleans() || a.place == nil, Run: func(ctx context.Context) error {
			return clean(ctx, env, kept, s.GetName(), s.GetTitle(), a.place.GetPath())
		}},
	}
}

// undoAction undoes an import after a confirmation.
func undoAction(env *kit.Env, kept *shelf, i *migratev1.Imported) kit.Action {
	return kit.Action{Label: kit.T("Undo the import"), Key: "u", Tone: style.Danger, Hidden: i == nil || i.GetState() == "undone",
		Confirm: kit.T("Undo the import from %s at %s? Everything the import added is removed, and everything it replaced is restored. Items that you have changed since then stay.",
			i.GetTitle(), kit.When(at(i.GetAt()))),
		Do: func() { undo(env, kept, i) }}
}

// pushPlan opens an import's plan.
func pushPlan(env *kit.Env, kept *shelf, title string, wanted *migratev1.Ask) {
	env.Push(kit.T("Import from %s", title), planPage(planProps{ask: wanted, kept: kept}))
}

// askPlace asks for an app's data folder and plans an import from there.
func askPlace(env *kit.Env, kept *shelf, s *migratev1.Source) {
	open := func(_ context.Context, path string) error {
		pushPlan(env, kept, s.GetTitle(), &migratev1.Ask{Source: s.GetName(), Place: path})
		return nil
	}
	if icebath.SameComputer(env.Client.Reach().Server) {
		env.PickFile(kit.FilePick{Title: kit.T("%s folder", s.GetTitle()), Folder: true, Pick: open})
		return
	}
	env.Prompt(kit.Prompt{Title: kit.T("%s folder", s.GetTitle()), Label: kit.T("Path on the server's computer"), Yes: kit.T("Open"), Submit: open})
}

// askPaste asks for the app's reply with its export and plans an import from it.
func askPaste(env *kit.Env, kept *shelf, s *migratev1.Source) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Paste an export from %s", s.GetTitle()), Label: kit.T("Export"), Lines: true, Yes: kit.T("Plan the import"),
		Hint: kit.T("The app's whole reply, or the text in its export file."),
		Submit: func(_ context.Context, text string) error {
			pushPlan(env, kept, s.GetTitle(), &migratev1.Ask{Source: s.GetName(), Text: text})
			return nil
		},
	})
}

// exportProps are the props of exportPage.
type exportProps struct {
	source *migratev1.Source
	kept   *shelf
}

// exportPage shows the prompt that makes an app write an export.
var exportPage = component.New(func(c *state.Ctx, props exportProps) element.Node {
	env := kit.Use(c)
	s := props.source
	return kit.Body(kit.BodyProps{
		Group: kit.T("Export"),
		About: kit.T("Send this prompt to %s. Then paste its reply here, or save its export file on the server's computer.", s.GetTitle()),
		Actions: []kit.Action{
			{Label: kit.T("Copy the prompt"), Key: "c", Primary: true, Do: func() { env.Copy(s.GetPrompt()) }},
			{Label: kit.T("Paste the reply"), Key: "v", Hidden: !s.GetPasted(), Do: func() { askPaste(env, props.kept, s) }},
		},
	}, scroll(component.Selectable(component.SelectableProps{}, component.Text(s.GetPrompt()))))
})
