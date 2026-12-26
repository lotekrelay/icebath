package views

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	migratev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/migrate/v1/migratev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// migrateView imports settings and data from other agent apps: it shows what was found to import from, each import's plan, and the
// imports made so far.
func migrateView() View {
	return View{
		Target: "migrate", Title: "Import from other apps", About: "Bring settings, keys, memory, skills and tool servers over from another agent app",
		Group: GroupSystem, Words: "migrate import move switch bring settings agent app undo",
		Render: func(open Open) m.Node { return migratePage(open) },
	}
}

// migrateRecord is the profile's import record, kept up to date: every import, and every source folder a cleanup renamed.
type migrateRecord struct {
	// imports are the imports in record order, and cleaned the renamed folders
	imports []*migratev1.Imported
	cleaned []*migratev1.Aside
}

// migrateEntry is a row in the imports tab: an import, or a renamed source folder.
type migrateEntry struct {
	// imported is the import, and nil on a folder row
	imported *migratev1.Imported
	// aside is the renamed folder, and nil on an import row
	aside *migratev1.Aside
}

// migratePlanning is an import plan the view shows: the app it reads, the ask that plans it, and the edits the opening words asked
// for once the plan was read.
type migratePlanning struct {
	// source is the app the import reads
	source *migratev1.Source
	// ask plans the import
	ask *migratev1.Ask
	// edits are the item edits to make once the first plan was read
	edits []migrateEdit
}

// migratePage lists the apps to import from and the imports made so far, and opens an import's plan.
var migratePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	clip := m.UseClipboard(c)
	tab, setTab := m.UseState(c, "apps")
	planning, setPlanning := m.UseState(c, (*migratePlanning)(nil))
	looked, setLooked := m.UseState(c, map[string]*migratev1.Standing(nil))
	asked := m.UseRef(c, false)
	record, listed := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(migrateRecord)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		var mu sync.Mutex
		var held migrateRecord
		return client.FollowMigrations(ctx, &migratev1.WatchRequest{},
			func(change icebath.ListChange[migratev1.Imported]) {
				mu.Lock()
				defer mu.Unlock()
				held = migrateRecord{imports: migrateChange(held.imports, change, (*migratev1.Imported).GetId), cleaned: held.cleaned}
				each(held)
			},
			func(change icebath.ListChange[migratev1.Aside]) {
				mu.Lock()
				defer mu.Unlock()
				held = migrateRecord{imports: held.imports, cleaned: migrateChange(held.cleaned, change, migrateAsideID)}
				each(held)
			}, icebath.FollowOptions{}).Stop
	})
	marks := make([]string, 0, len(record.imports))
	for _, imported := range record.imports {
		marks = append(marks, imported.GetId()+":"+imported.GetState())
	}
	sources := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*migratev1.SourcesResponse, error) {
		return migratev1connect.NewMigrateServiceClient(conn).Sources(ctx, &migratev1.SourcesRequest{})
	}, nil, strings.Join(marks, ","))

	here := link.Reach.Server == "" || link.Reach.Local
	named := map[string]*migratev1.Source{}
	for _, source := range sources.Value.GetSources() {
		named[source.GetName()] = source
	}

	plan := func(source *migratev1.Source, ask *migratev1.Ask, edits []migrateEdit) {
		if ask == nil {
			ask = &migratev1.Ask{}
		}
		ask.Source = source.GetName()
		setPlanning(&migratePlanning{source: source, ask: ask, edits: edits})
	}
	paste := func(source *migratev1.Source, text string, edits []migrateEdit) {
		title := cmp.Or(source.GetTitle(), source.GetName())
		about := w.T("Ask %s for an export using its export prompt, then paste the full reply here.", title)
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Export from %s", title), About: about, Action: w.As("verb", "Plan"), Close: close,
				Fields: []kit.Field{{Key: "text", Label: w.As("noun", "Export"), Kind: kit.FieldLong, Value: text, Needed: true}},
				Submit: func(_ context.Context, values map[string]string) error {
					plan(source, &migratev1.Ask{Text: values["text"]}, edits)
					return nil
				}})
		})
	}
	// start plans an import from source: from its one place, from a place the user picks, or from a folder the user names.
	start := func(source *migratev1.Source) {
		title := cmp.Or(source.GetTitle(), source.GetName())
		places := source.GetPlaces()
		switch {
		case !here && source.GetPasted():
			paste(source, "", nil)
		case len(places) == 1:
			plan(source, &migratev1.Ask{Place: places[0].GetPath()}, nil)
		case len(places) > 1:
			options := make([]kit.Option, 0, len(places))
			for _, place := range places {
				badge := ""
				if last := place.GetLast(); last != nil {
					badge = w.T("imported %s", kit.Since(w, kit.At(last.GetAt())))
				}
				options = append(options, kit.Option{Value: place.GetPath(), Title: cmp.Or(place.GetLabel(), kit.Tilde(place.GetPath())),
					About: kit.Tilde(place.GetPath()), Badge: badge})
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Pick(kit.PickProps{Title: w.T("Import from which %s setup?", title), Options: options, Custom: true, Close: close,
					Submit: func(_ context.Context, path string) error {
						plan(source, &migratev1.Ask{Place: path}, nil)
						return nil
					}})
			})
		default:
			nav.Ask(func(close func()) m.Node {
				return kit.Prompt(kit.PromptProps{Title: w.T("Where is %s set up?", title), Hint: w.T("A folder on the server host"),
					About:  w.T("icebath did not find a %s setup in the usual places. Which folder does it keep its settings in?", title),
					Action: w.As("verb", "Plan"), Close: close,
					Submit: func(_ context.Context, path string) error {
						plan(source, &migratev1.Ask{Place: strings.TrimSpace(path)}, nil)
						return nil
					}})
			})
		}
	}
	look := func() {
		run.Do(w.T("Check for changes"), func(ctx context.Context, conn core.Conn) error {
			answer, err := migratev1connect.NewMigrateServiceClient(conn).Imports(ctx, &migratev1.ImportsRequest{Look: true})
			if err != nil {
				return err
			}
			found := make(map[string]*migratev1.Standing, len(answer.GetImports()))
			changed := 0
			for _, standing := range answer.GetImports() {
				found[standing.GetLast().GetId()] = standing
				if standing.GetChanged()+standing.GetFresh()+standing.GetEdited() > 0 {
					changed++
				}
			}
			setLooked(found)
			app.Notify(core.Note{Tone: core.ToneInfo, Title: w.As("noun", "Import"), Key: "migrate",
				Text: w.N(changed, "%d import has changes at its source.", "%d imports have changes at their source.", changed)})
			return nil
		})
	}
	// again asks before it brings what changed at an import's source into the profile, since that writes to the profile, and imports it.
	again := func(source, place, title string) {
		about := w.T("What changed at the source since the last import comes into the profile, the way the last import took it. " +
			"The import can be undone afterwards.")
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Import the changes from %s?", title), Detail: kit.Tilde(place), Action: w.As("verb", "Import"),
				About: about, Close: close,
				Run: func(context.Context) error {
					migrateRun(nav, w, w.T("Importing changes from %s", title), false, sources.Reload,
						func(ctx context.Context, service migratev1connect.MigrateServiceClient, anyway bool) (migrateReceive, func() error, error) {
							stream, err := service.Again(ctx, &migratev1.AgainRequest{Source: source, Place: place, Anyway: anyway})
							return stream.Receive, stream.Close, err
						})
					return nil
				}})
		})
	}
	undo := func(imported *migratev1.Imported) {
		id, title := imported.GetId(), cmp.Or(imported.GetTitle(), imported.GetSource())
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Undo this import?"), Danger: true, Action: w.T("Undo"), Close: close,
				Detail: w.T("%s, %s", title, kit.Since(w, kit.At(imported.GetAt()))),
				About:  w.T("Everything it brought leaves the profile again, except items you changed since."),
				Run: func(context.Context) error {
					migrateRun(nav, w, w.T("Undoing the import from %s", title), true, sources.Reload,
						func(ctx context.Context, service migratev1connect.MigrateServiceClient, _ bool) (migrateReceive, func() error, error) {
							stream, err := service.Undo(ctx, &migratev1.UndoRequest{Id: id})
							return stream.Receive, stream.Close, err
						})
					return nil
				}})
		})
	}
	clean := func(source *migratev1.Source, place string) {
		title := cmp.Or(source.GetTitle(), source.GetName())
		name := source.GetName()
		run.Do(w.T("Rename folder"), func(ctx context.Context, conn core.Conn) error {
			preview, err := migratev1connect.NewMigrateServiceClient(conn).Clean(ctx, &migratev1.CleanRequest{Source: name, Place: place, Dry: true,
				Anyway: true})
			if err != nil {
				return err
			}
			migrateCleaning(nav, w, app, title, name, place, preview, false)
			return nil
		})
	}

	// The view acts once on its opening words, which follow the /migrate usage.
	m.UseEffect(c, func() m.Cleanup {
		if asked.Current || !sources.Ready {
			return nil
		}
		asked.Current = true
		opening := migrateRead(open.Argument)
		source := named[opening.program]
		if source == nil {
			for _, each := range sources.Value.GetSources() {
				if strings.EqualFold(each.GetTitle(), opening.program) {
					source = each
				}
			}
		}
		if opening.program != "" && source == nil {
			app.Notify(core.Note{Tone: core.ToneWarn, Title: w.As("noun", "Import"), Key: "migrate",
				Text: w.T("There is no app called %s to import from.", opening.program)})
		}
		switch opening.verb {
		case "plan", "show", "run", "import", "bring":
			if source != nil {
				if opening.ask.GetPlace() == "" && len(source.GetPlaces()) > 0 {
					opening.ask.Place = source.GetPlaces()[0].GetPath()
				}
				plan(source, opening.ask, opening.edits)
			}
		case "paste":
			if source != nil {
				paste(source, opening.text, opening.edits)
			}
		case "prompt":
			if source != nil && source.GetPrompt() != "" {
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Export prompt for %s", source.GetTitle()), Text: source.GetPrompt(), Close: close})
				})
			}
		case "again", "sync":
			setTab("imports")
			if source != nil {
				if place := migrateImported(source); place != nil {
					again(source.GetName(), place.GetPath(), source.GetTitle())
				}
			}
		case "undo", "back":
			setTab("imports")
			for n := len(record.imports) - 1; n >= 0 && source != nil; n-- {
				if imported := record.imports[n]; imported.GetSource() == source.GetName() && imported.GetState() == "done" {
					undo(imported)
					break
				}
			}
		case "clean":
			if source != nil && len(source.GetPlaces()) > 0 {
				clean(source, source.GetPlaces()[0].GetPath())
			}
		}
		return nil
	}, sources.Ready)

	if planning != nil {
		return migratePlan(migratePlanProps{planning: planning, close: func() { setPlanning(nil) }, imported: func() {
			setPlanning(nil)
			setTab("imports")
			sources.Reload()
		}})
	}

	found := 0
	listedSources := slices.Clone(sources.Value.GetSources())
	slices.SortStableFunc(listedSources, func(a, b *migratev1.Source) int {
		return migrateFound(b) - migrateFound(a)
	})
	for _, source := range listedSources {
		if len(source.GetPlaces()) > 0 {
			found++
		}
	}
	tabs := []kit.Tab{{ID: "apps", Title: w.T("Apps"), Count: found}, {ID: "imports", Title: w.T("Imports"), Count: len(record.imports)}}
	page := kit.PageProps{Title: w.T("Import from other apps"), Close: open.Close, Tabs: tabs, Tab: tab, OnTab: setTab,
		Busy: run.Busy || (sources.Loading && sources.Ready),
		Note: w.N(found, "%d app found", "%d apps found", found),
		Actions: []kit.Action{
			{Key: "t", Title: w.T("check for changes"), Run: look, Off: off(len(record.imports) == 0, w.T("Nothing was imported yet."))},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("migrate") }},
			{Key: "R", Title: w.T("refresh"), Run: sources.Reload},
		}}

	if tab == "imports" {
		entries := make([]migrateEntry, 0, len(record.imports)+len(record.cleaned))
		for n := len(record.imports) - 1; n >= 0; n-- {
			entries = append(entries, migrateEntry{imported: record.imports[n]})
		}
		for n := len(record.cleaned) - 1; n >= 0; n-- {
			entries = append(entries, migrateEntry{aside: record.cleaned[n]})
		}
		grouped := len(record.imports) > 0 && len(record.cleaned) > 0
		return kit.Browse(kit.BrowseProps[migrateEntry]{
			Page: page, ID: "migrate-imports", Items: entries,
			Empty: kit.EmptyProps{Loading: !listed, Title: w.T("Nothing imported yet"),
				About:  w.T("Imports from other agent apps show here. Each one lists what it brought and can be undone."),
				Action: &kit.Action{Title: w.T("show the apps"), Run: func() { setTab("apps") }}},
			Row: func(entry migrateEntry) kit.Row {
				if entry.aside != nil {
					group := ""
					if grouped {
						group = w.T("Folders renamed")
					}
					aside := entry.aside
					return kit.Row{Key: migrateAsideID(aside), Title: w.T("%s folder", cmp.Or(named[aside.GetSource()].GetTitle(), aside.GetSource())),
						Note: kit.Tilde(aside.GetTo()), Badge: kit.Since(w, kit.At(aside.GetAt())), Plain: true, Group: group}
				}
				group := ""
				if grouped {
					group = w.T("Imports")
				}
				return migrateImportRow(w, entry.imported, group)
			},
			Detail: func(entry migrateEntry) m.Node {
				if entry.aside != nil {
					aside := entry.aside
					return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
						kit.Heading(th, w.T("%s folder", cmp.Or(named[aside.GetSource()].GetTitle(), aside.GetSource())),
							w.T("A cleanup renamed this folder, so the app no longer finds its setup there.")),
						kit.Facts([]kit.Fact{
							{Name: w.T("Was"), Value: kit.Tilde(aside.GetFrom()), Code: true},
							{Name: w.T("Now"), Value: kit.Tilde(aside.GetTo()), Code: true},
							{Name: w.T("Renamed"), Value: kit.Since(w, kit.At(aside.GetAt()))},
						}))
				}
				return migrateImportDetail(th, w, entry.imported, looked[entry.imported.GetId()])
			},
			Actions: func(entry migrateEntry) []kit.Action {
				if entry.aside != nil {
					to := entry.aside.GetTo()
					return []kit.Action{{Key: "c", Title: w.T("copy path"), Run: func() { clip.Copy(to) }}}
				}
				imported := entry.imported
				state := imported.GetState()
				title := cmp.Or(imported.GetTitle(), imported.GetSource())
				folder := imported.GetFolder()
				return []kit.Action{
					{Key: "enter", Title: w.T("import changes"), Main: true,
						Run: func() { again(imported.GetSource(), imported.GetPlace(), title) },
						Off: cmp.Or(off(state != "done", w.T("Only a finished import can bring the changes made since.")),
							off(imported.GetPlace() == "", w.T("A pasted export cannot be re-imported automatically. Paste a new export instead.")))},
					{Key: "d", Title: w.T("undo"), Danger: true, Run: func() { undo(imported) },
						Off: off(state != "done", w.T("Only a finished import can be undone."))},
					{Key: "c", Title: w.T("copy folder"), Run: func() { clip.Copy(folder) },
						Off: off(folder == "", w.T("This import did not save any files."))},
				}
			},
		})
	}

	return kit.Browse(kit.BrowseProps[*migratev1.Source]{
		Page: page, ID: "migrate-apps", Items: listedSources,
		Empty: kit.EmptyProps{Loading: !sources.Ready && sources.Problem == "", Problem: sources.Problem, Title: w.T("No apps to import from"),
			About: w.T("No other agent app is known to this icebath.")},
		Row: func(source *migratev1.Source) kit.Row {
			row := kit.Row{Key: source.GetName(), Title: cmp.Or(source.GetTitle(), source.GetName()), Find: source.GetName() + " " + source.GetAbout(),
				Tone: core.ToneGood, Group: w.T("Found on this host")}
			places := source.GetPlaces()
			switch {
			case len(places) == 1:
				row.Note = kit.Tilde(places[0].GetPath())
			case len(places) > 1:
				row.Note = w.N(len(places), "%d setup", "%d setups", len(places))
			default:
				row.Note, row.Tone, row.Dim, row.Group = kit.OneLine(source.GetAbout()), core.ToneInfo, true, w.T("Other apps")
				if source.GetPasted() {
					row.Dim = false
				}
			}
			if last := migrateImported(source); last != nil {
				row.Badge = w.T("imported")
			}
			return row
		},
		Detail: func(source *migratev1.Source) m.Node {
			var standings []*migratev1.Standing
			for _, place := range source.GetPlaces() {
				if standing := looked[place.GetLast().GetId()]; standing != nil {
					standings = append(standings, standing)
				}
			}
			return migrateSourceDetail(th, w, source, standings)
		},
		Actions: func(source *migratev1.Source) []kit.Action {
			title := cmp.Or(source.GetTitle(), source.GetName())
			prompt := source.GetPrompt()
			last := migrateImported(source)
			places := source.GetPlaces()
			acts := []kit.Action{{Key: "enter", Title: w.T("plan an import"), Main: true, Run: func() { start(source) }}}
			if source.GetPasted() {
				acts = append(acts, kit.Action{Key: "p", Title: w.T("paste an export"), Run: func() { paste(source, "", nil) }})
			}
			if prompt != "" {
				acts = append(acts,
					kit.Action{Key: "o", Title: w.T("export prompt"), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Show(kit.ShowProps{Title: w.T("Export prompt for %s", title), Text: prompt, Close: close})
						})
					}},
					kit.Action{Key: "c", Title: w.T("copy prompt"), Run: func() { clip.Copy(prompt) }})
			}
			acts = append(acts, kit.Action{Key: "u", Title: w.T("import changes"), Off: off(last == nil, w.T("Nothing was imported from %s yet.", title)),
				Run: func() { again(source.GetName(), last.GetPath(), title) }})
			if source.GetCleans() {
				acts = append(acts, kit.Action{Key: "r", Title: w.T("rename folder"), Off: off(len(places) == 0, w.T("No %s folder was found.", title)),
					Run: func() { clean(source, places[0].GetPath()) }})
			}
			return acts
		},
	})
})

// migrateCleaning shows what renaming an app's folder moves where, renames it once the user agrees, and asks to go ahead anyway
// when the app runs.
func migrateCleaning(nav kit.Nav, w *lang.Language, app *core.App, title, source, place string, preview *migratev1.CleanResponse,
	anyway bool) {
	detail := w.T("%s becomes %s", kit.Tilde(place), kit.Tilde(preview.GetTo()))
	if place == "" {
		detail = w.T("The folder becomes %s", kit.Tilde(preview.GetTo()))
	}
	if held := preview.GetHeld(); len(held) > 0 {
		detail = w.T("%s, with %s inside.", detail, w.List(held...))
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Rename this %s folder?", title), Action: w.T("Rename"), Close: close, Detail: detail,
			About: w.T("The app no longer finds its setup there, so nothing imports it twice by mistake. Nothing is deleted."),
			Run: func(ctx context.Context) error {
				answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*migratev1.CleanResponse, error) {
					return migratev1connect.NewMigrateServiceClient(conn).Clean(ctx, &migratev1.CleanRequest{Source: source, Place: place,
						Anyway: anyway, RequestId: uuid.NewString()})
				})
				if core.Code(err) == connect.CodeAborted && !anyway {
					refusal := app.Say(err)
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Go ahead while the app runs?"), Detail: refusal, Action: w.T("Go ahead"),
							Close: close, About: w.T("The app may write to the folder while icebath renames it."),
							Run: func(context.Context) error {
								migrateCleaning(nav, w, app, title, source, place, preview, true)
								return nil
							}})
					})
					return nil
				}
				if err != nil {
					return err
				}
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.As("noun", "Import"), Key: "migrate", Text: w.T("The folder is now %s.", kit.Tilde(answer.GetTo()))})
				return nil
			}})
	})
}
