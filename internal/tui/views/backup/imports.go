package backup

import (
	"context"
	"strings"

	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// importsProps are the props of importsTab.
type importsProps struct {
	record  kit.Query[*record]
	sources []*migratev1.Source
	kept    *shelf
}

// importsTab lists the profile's imports and updates while they run.
var importsTab = component.New(func(c *state.Ctx, props importsProps) element.Node {
	env := kit.Use(c)
	// Comparing reads the other apps' files, so it only runs when the user asks for it.
	look, setLook := state.UseState(c, false)
	places := steady(c, kit.UseQuery(c, func(ctx context.Context) (*migratev1.ImportsResponse, error) {
		return importer(env).Imports(ctx, &migratev1.ImportsRequest{Look: look})
	}, look, props.record.Value))
	standings := map[string]*migratev1.Standing{}
	var latest []*migratev1.Imported
	for _, s := range places.Value.GetImports() {
		standings[s.GetLast().GetId()] = s
		if s.GetLast().GetPlace() != "" && s.GetLast().GetState() != "undone" {
			latest = append(latest, s.GetLast())
		}
	}
	compare := kit.Action{Label: kit.T("Compare with the apps"), Key: "l", Do: func() { setLook(true) }}
	if look {
		compare.Do = places.Reload
	}
	var working, failed element.Node
	if look && places.Pending {
		working = component.Spinner(component.SpinnerProps{Label: kit.T("Comparing with the other apps' files")})
	}
	if places.Err != nil {
		failed = kit.Banner(style.Warning, kit.Said(places.Err))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		compare,
		{Label: kit.T("Import all changes"), Key: "a", Disabled: len(latest) == 0,
			Confirm: kit.T("Import all changes that the apps have made since their last import? Items that you have changed here are not overwritten."),
			Do:      func() { again(env, props.kept, latest) }},
	}}, working, failed, hold(kit.Load(props.record, func(r *record) element.Node {
		return lead(kit.Table(kit.TableProps[*migratev1.Imported]{
			Label: kit.T("Imports"), Items: r.imports, Key: (*migratev1.Imported).GetId, Filter: len(r.imports) > 8,
			Selected: first(r.imports, (*migratev1.Imported).GetId),
			Empty:    kit.T("Nothing has been imported into this profile. Choose an app on the \"Apps\" tab to begin."),
			Columns: []kit.Column[*migratev1.Imported]{
				{Title: kit.T("App"), Width: 14, Text: (*migratev1.Imported).GetTitle},
				{Title: kit.T("When"), Width: 15, Text: func(i *migratev1.Imported) string { return kit.Short(at(i.GetAt())) }},
				{Title: kit.T("State"), Width: 11, Text: func(i *migratev1.Imported) string { return firstOf(importState(i)) },
					Tone: func(i *migratev1.Imported) style.Tone { return toneOf(importState(i)) }},
				{Title: kit.T("Items"), Width: style.Fr(1), Text: importCounts},
				{Title: kit.T("Since then"), Width: style.Fr(1), Quiet: true, Text: func(i *migratev1.Imported) string {
					if !look {
						return "-"
					}
					return sinceWords(standings[i.GetId()])
				}},
			},
			OnOpen: func(i *migratev1.Imported) {
				env.Push(i.GetTitle(), importPage(importProps{imported: i, kept: props.kept}))
			},
			Actions: func(i *migratev1.Imported) []kit.Action {
				s := sourceNamed(props.sources, i.GetSource())
				return []kit.Action{
					{Label: kit.T("Import the changes"), Key: "g", Hidden: i.GetPlace() == "" || i.GetState() == "undone",
						Do: func() { again(env, props.kept, []*migratev1.Imported{i}) }},
					undoAction(env, props.kept, i),
					{Label: kit.T("Rename its folder"), Key: "c", Hidden: !s.GetCleans() || i.GetPlace() == "", Run: func(ctx context.Context) error {
						return clean(ctx, env, props.kept, i.GetSource(), i.GetTitle(), i.GetPlace())
					}},
				}
			},
		}))
	})))
})

// importState describes an import's progress.
func importState(i *migratev1.Imported) (string, style.Tone) {
	switch i.GetState() {
	case "running":
		return kit.T("Running"), style.Primary
	case "done":
		if i.GetFailed() > 0 {
			return kit.T("With errors"), style.Warning
		}
		return kit.T("Done"), style.Success
	case "undone":
		return kit.T("Undone"), style.Neutral
	}
	return kit.Humanize(i.GetState()), style.Neutral
}

// importCounts describes how many items were imported, left out and failed.
func importCounts(i *migratev1.Imported) string {
	all := []string{kit.T("%s imported", kit.Number(i.GetLanded()))}
	if n := i.GetLeft(); n > 0 {
		all = append(all, kit.T("%s left out", kit.Number(n)))
	}
	if n := i.GetFailed(); n > 0 {
		all = append(all, kit.T("%s failed", kit.Number(n)))
	}
	return strings.Join(all, ", ")
}

// sinceWords describes what has changed in the app since an import.
func sinceWords(s *migratev1.Standing) string {
	switch {
	case s == nil:
		// Only the last import from each place is compared.
		return "-"
	case s.GetGone() != "":
		return s.GetGone()
	}
	var all []string
	if n := s.GetChanged(); n > 0 {
		all = append(all, kit.T("%s changed", kit.Number(n)))
	}
	if n := s.GetFresh(); n > 0 {
		all = append(all, kit.T("%s new", kit.Number(n)))
	}
	if n := s.GetEdited(); n > 0 {
		all = append(all, kit.T("%s changed in both", kit.Number(n)))
	}
	if len(all) == 0 {
		return kit.T("Nothing new")
	}
	return strings.Join(all, ", ")
}

// importProps are the props of importPage.
type importProps struct {
	imported *migratev1.Imported // The import's state when the page opened
	kept     *shelf
}

// importPage shows an import's details and keeps them up to date.
var importPage = component.New(func(c *state.Ctx, props importProps) element.Node {
	env := kit.Use(c)
	i := props.imported
	for _, now := range useRecord(c).Value.all() {
		if now.GetId() == i.GetId() {
			i = now
		}
	}
	words, tone := importState(i)
	return kit.Body(kit.BodyProps{Group: kit.T("Import"), Actions: []kit.Action{
		{Label: kit.T("Import the changes"), Key: "g", Hidden: i.GetPlace() == "" || i.GetState() == "undone",
			Do: func() { again(env, props.kept, []*migratev1.Imported{i}) }},
		undoAction(env, props.kept, i),
		{Label: kit.T("Show the snapshot"), Key: "s", Hidden: i.GetSnapshot() == "", Do: func() { env.Open("snapshot", i.GetSnapshot()) }},
		{Label: kit.T("Copy the folder"), Key: "c", Hidden: i.GetFolder() == "", Do: func() { env.Copy(i.GetFolder()) }},
	}}, scroll(kit.Facts(
		kit.Fact{Label: kit.T("App"), Value: i.GetTitle()},
		kit.Fact{Label: kit.T("From"), Value: kit.Or(plain(i.GetPlace()), kit.T("A pasted export"))},
		kit.Fact{Label: kit.T("State"), Value: words, Tone: tone},
		kit.Fact{Label: kit.T("When"), Value: moment(i.GetAt())},
		kit.Fact{Label: kit.T("Undone"), Value: moment(i.GetUndone())},
		kit.Fact{Label: kit.T("Items"), Value: importCounts(i)},
		kit.Fact{Label: kit.T("With keys"), Value: yesNo(i.GetKeys())},
		kit.Fact{Label: kit.T("Snapshot before import"), Value: kit.Or(i.GetSnapshot(), kit.T("No snapshot was taken"))},
		kit.Fact{Label: kit.T("Report and saved files"), Value: plain(i.GetFolder())},
	)))
})

// renamedProps are the props of renamedTab.
type renamedProps struct {
	record  kit.Query[*record]
	sources []*migratev1.Source
}

// renamedTab lists the app folders that were renamed after an import.
var renamedTab = component.New(func(c *state.Ctx, props renamedProps) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("After an import, you can use \"Rename its folder\" on an app so that nothing uses its old data by mistake. To use the app again, give the folder its old name back."),
	}, kit.Load(props.record, func(r *record) element.Node {
		return lead(kit.Table(kit.TableProps[*migratev1.Aside]{
			Label: kit.T("Renamed folders"), Items: r.renamed, Key: (*migratev1.Aside).GetTo, Selected: first(r.renamed, (*migratev1.Aside).GetTo),
			Empty: kit.T("No folders have been renamed."),
			Columns: []kit.Column[*migratev1.Aside]{
				{Title: kit.T("App"), Width: 14, Text: func(a *migratev1.Aside) string {
					return kit.Or(sourceNamed(props.sources, a.GetSource()).GetTitle(), a.GetSource())
				}},
				{Title: kit.T("Folder"), Width: style.Fr(1), Text: func(a *migratev1.Aside) string { return plain(a.GetFrom()) }},
				{Title: kit.T("Renamed to"), Width: style.Fr(1), Text: func(a *migratev1.Aside) string { return lastName(a.GetTo()) }},
				{Title: kit.T("When"), Width: 15, Quiet: true, Text: func(a *migratev1.Aside) string { return kit.Short(at(a.GetAt())) }},
			},
			OnOpen: func(a *migratev1.Aside) {
				env.Show(kit.T("Renamed folder"), kit.Facts(
					kit.Fact{Label: kit.T("Folder"), Value: plain(a.GetFrom())},
					kit.Fact{Label: kit.T("Renamed to"), Value: plain(a.GetTo())},
					kit.Fact{Label: kit.T("When"), Value: moment(a.GetAt())},
				))
			},
			Actions: func(a *migratev1.Aside) []kit.Action {
				return []kit.Action{{Label: kit.T("Copy the new path"), Key: "c", Do: func() { env.Copy(a.GetTo()) }}}
			},
		}))
	}))
})

// lastName returns the last part of a folder path on the server's computer, which can use different separators than this computer.
func lastName(path string) string {
	path = plain(path)
	return path[strings.LastIndexAny(path, `/\`)+1:]
}
