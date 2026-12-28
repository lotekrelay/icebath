package backup

import (
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1/migratev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// importer returns a client for the server's import service.
func importer(env *kit.Env) migratev1connect.MigrateServiceClient {
	return migratev1connect.NewMigrateServiceClient(env.Conn())
}

// Tab IDs in the import view.
const (
	tabApps    = "apps"
	tabImports = "imports"
	tabRenamed = "renamed"
)

// migrateStart is the import view's parsed argument.
type migrateStart struct {
	tab    string         // Tab to open first
	plan   *migratev1.Ask // Import to plan, or nil
	prompt string         // App to show the export prompt for, or empty
}

// parseMigrate parses the view's argument, which is the text after /migrate.
func parseMigrate(arg string) migrateStart {
	line := readLine(arg, "keys", "overwrite", "rename", "anyway", "run", "dry")
	if len(line.words) == 0 {
		return migrateStart{tab: tabApps}
	}
	verb, rest := strings.ToLower(line.words[0]), line.words[1:]
	switch verb {
	case "list", "ls":
		return migrateStart{tab: tabApps}
	case "again", "sync", "undo", "back", "imports":
		return migrateStart{tab: tabImports}
	case "clean":
		return migrateStart{tab: tabRenamed}
	case "prompt":
		if len(rest) > 0 {
			return migrateStart{tab: tabApps, prompt: strings.ToLower(rest[0])}
		}
		return migrateStart{tab: tabApps}
	case "plan", "show", "run", "import", "bring", "paste":
		if len(rest) == 0 {
			return migrateStart{tab: tabApps}
		}
	default:
		// An app name without a verb plans an import from that app.
		rest = line.words
	}
	wanted := &migratev1.Ask{
		Source: strings.ToLower(rest[0]), Place: line.value("place"), With: line.all("with"), Without: line.all("without"),
		Preset: line.value("preset"), Parts: line.all("part"), Keys: line.has("keys"), Into: line.value("into"), Anyway: line.has("anyway"),
	}
	if verb == "paste" {
		// Everything after the app's name is its reply, unchanged.
		_, after, _ := strings.Cut(arg, rest[0])
		wanted.Text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(after), "--run"))
	}
	switch {
	case line.has("overwrite"):
		wanted.Settle = settleReplace
	case line.has("rename"):
		wanted.Settle = settleRename
	}
	choices := map[string]*migratev1.Choice{}
	for _, key := range line.all("take") {
		choices[key] = &migratev1.Choice{Take: true, Settle: wanted.Settle}
	}
	for _, key := range line.all("leave") {
		choices[key] = &migratev1.Choice{}
	}
	for _, each := range line.all("settle") {
		if key, way, ok := strings.Cut(each, "="); ok {
			choices[key] = &migratev1.Choice{Take: way != settleKeep, Settle: way}
		}
	}
	if len(choices) > 0 {
		wanted.Choices = choices
	}
	return migrateStart{tab: tabApps, plan: wanted}
}

// record lists a profile's imports and the app folders that were renamed afterwards, newest first.
type record struct {
	imports []*migratev1.Imported
	renamed []*migratev1.Aside
}

// useRecord follows the profile's import record.
func useRecord(c *state.Ctx) kit.Query[*record] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(*record)) error {
		var imports []*migratev1.Imported
		var renamed []*migratev1.Aside
		tell := func() {
			now := &record{imports: slices.Clone(imports), renamed: slices.Clone(renamed)}
			slices.Reverse(now.imports)
			slices.Reverse(now.renamed)
			emit(now)
		}
		err := env.Client.FollowMigrations(ctx, &migratev1.WatchRequest{}, func(change icebath.ListChange[migratev1.Imported]) {
			imports = applied(imports, change, (*migratev1.Imported).GetId)
			tell()
		}, func(change icebath.ListChange[migratev1.Aside]) {
			// A renamed folder never changes and never leaves the record.
			renamed = applied(renamed, change, nil)
			tell()
		}, icebath.FollowOptions{}).Wait()
		if ctx.Err() != nil {
			return nil
		}
		return err
	})
}

// applied returns the list with a follower's change applied. If id is nil, items are only added.
func applied[R any](list []*R, change icebath.ListChange[R], id func(*R) string) []*R {
	at := -1
	if id != nil {
		at = slices.IndexFunc(list, func(item *R) bool { return id(item) == change.ID })
	}
	switch change.Kind {
	case icebath.ListReplaced:
		return slices.Clone(change.Items)
	case icebath.ListRemoved:
		if at >= 0 {
			return slices.Delete(slices.Clone(list), at, at+1)
		}
		return list
	}
	if at < 0 {
		return append(slices.Clone(list), change.Item)
	}
	list = slices.Clone(list)
	list[at] = change.Item
	return list
}

// useSources fetches the apps the server supports for imports and their data locations. It fetches again when deps change.
func useSources(c *state.Ctx, deps ...any) kit.Query[*migratev1.SourcesResponse] {
	env := kit.Use(c)
	return steady(c, kit.UseQuery(c, func(ctx context.Context) (*migratev1.SourcesResponse, error) {
		return importer(env).Sources(ctx, &migratev1.SourcesRequest{})
	}, deps...))
}

// sourceNamed returns the app with the given name, or nil.
func sourceNamed(all []*migratev1.Source, name string) *migratev1.Source {
	for _, s := range all {
		if s.GetName() == name {
			return s
		}
	}
	return nil
}

// migrations is the import view. It shows its tabs, or a plan or an export prompt if the argument asks for it.
var migrations = component.New(func(c *state.Ctx, props viewProps) element.Node {
	start := state.UseMemo(c, func() migrateStart { return parseMigrate(props.arg) }, state.OnMount)
	at, setAt := state.UseState(c, start)
	kept := useRecord(c)
	sources := useSources(c, kept.Value)

	back := kit.Action{Label: kit.T("All apps"), Key: "b", Do: func() { setAt(migrateStart{tab: tabApps}) }}
	switch {
	case at.plan != nil:
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{back}}, planPage(planProps{ask: at.plan, kept: props.kept}))
	case at.prompt != "":
		return kit.Load(sources, func(r *migratev1.SourcesResponse) element.Node {
			s := sourceNamed(r.GetSources(), at.prompt)
			switch {
			case s == nil:
				return kit.Empty(kit.T("icebath does not know an app named \"%s\".", at.prompt), back)
			case s.GetPrompt() == "":
				return kit.Empty(kit.T("%s does not need an export. The server reads its files directly.", s.GetTitle()), back)
			}
			return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{back}}, exportPage(exportProps{source: s, kept: props.kept}))
		})
	}
	return kit.Body(kit.BodyProps{}, tabs(state.Bind(at.tab, func(next string) { setAt(migrateStart{tab: next}) }),
		kit.Tab{ID: tabApps, Label: kit.T("Apps"), Content: appsTab(appsProps{sources: sources, kept: props.kept})},
		kit.Tab{ID: tabImports, Label: kit.T("Imports"), Badge: count(len(kept.Value.all())),
			Content: importsTab(importsProps{record: kept, sources: sources.Value.GetSources(), kept: props.kept})},
		kit.Tab{ID: tabRenamed, Label: kit.T("Renamed folders"), Badge: count(len(kept.Value.folders())),
			Content: renamedTab(renamedProps{record: kept, sources: sources.Value.GetSources()})},
	))
})

// all returns the record's imports. The record can be nil while it loads.
func (r *record) all() []*migratev1.Imported {
	if r == nil {
		return nil
	}
	return r.imports
}

// folders returns the record's renamed folders. The record can be nil while it loads.
func (r *record) folders() []*migratev1.Aside {
	if r == nil {
		return nil
	}
	return r.renamed
}
