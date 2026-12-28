package storage

import (
	"context"
	"strings"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// overview shows the number of sessions in the profile, their sources and the store's health.
var overview = component.New(func(c *state.Ctx, s *storing) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.StatsResponse, error) {
		return stored(env).Stats(ctx, &sessionsv1.StatsRequest{Profile: s.profile})
	})
	run := func(id string) func() {
		return func() { runUpkeep(env, s.profile, taskNamed(id), nil, read.Reload) }
	}
	return kit.Body(kit.BodyProps{Plain: true, Scroll: true, Actions: []kit.Action{
		{Label: kit.T("Check the store"), Key: "c", Primary: true, Do: func() {
			runUpkeep(env, s.profile, taskNamed("repair"), &sessionsv1.MaintainRequest{CheckOnly: true}, read.Reload)
		}},
		{Label: kit.T("Compact"), Key: "o", Do: run("optimize")},
		{Label: kit.T("Clean up"), Key: "p", Do: func() { env.Open("autoprune", "") }},
		{Label: kit.T("Copy the path"), Key: "y", Hidden: read.Value.GetPath() == "", Do: func() { env.Copy(read.Value.GetPath()) }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}},
		kit.Load(read, func(r *sessionsv1.StatsResponse) element.Node {
			return component.Col(component.Props{Gap: 1},
				storeProblems(r),
				kit.Facts(
					kit.Fact{Label: kit.T("Profile"), Value: r.GetProfile()},
					kit.Fact{Label: kit.T("Sessions"), Value: kit.Number(r.GetSessions())},
					kit.Fact{Label: kit.T("Messages"), Value: kit.Number(r.GetMessages())},
				),
				sources(r.GetSources()),
				kit.Section(kit.T("The store for all profiles"), kit.Facts(
					kit.Fact{Label: kit.T("Size"), Value: kit.Size(float64(r.GetBytes()))},
					kit.Fact{Label: kit.T("Location"), Value: r.GetPath()},
					kit.Fact{Label: kit.T("Journal"), Value: journal(r.GetJournalMode())},
					kit.Fact{Label: kit.T("Write-ahead log"), Value: optionalSize(r.WalSizeBytes)},
					kit.Fact{Label: kit.T("Free space in the file"), Value: freeInside(r)},
					kit.Fact{Label: kit.T("Search index"), Value: searchIndex(r)},
					kit.Fact{Label: kit.T("Exports folder"), Value: r.GetExports()},
					kit.Fact{Label: kit.T("Features"), Value: abilities(r.GetCapabilities())},
				)),
				kit.Section(kit.T("All details from the server"), kit.Detail(kit.DetailProps{
					Message: r,
					Skip: []string{"profile", "sessions", "messages", "sources", "bytes", "path", "journal_mode", "exports", "capabilities",
						"wal_size_bytes", "indexing"},
				})),
			)
		}),
	)
})

// storeProblems shows the store's problems and how to fix them, or a note that the store is healthy.
func storeProblems(r *sessionsv1.StatsResponse) element.Node {
	var all []element.Node
	add := func(tone style.Tone, text string) { all = append(all, kit.Banner(tone, text)) }
	if h := r.GetHealth(); h.GetStatus() == "ok" && h.GetState() != "corrupt" {
		add(style.Success, kit.T("The store can be read and is healthy."))
	} else {
		add(style.Danger, kit.T("The store has a problem: %s. Check it here, and repair it under \"Upkeep\".",
			strings.TrimSuffix(kit.Or(h.GetDetail(), h.GetState(), h.GetStatus()), ".")))
	}
	switch {
	case r.GetIndexing() != nil:
		add(style.Primary, kit.T("The search index is being rebuilt, %d%% done.", r.GetIndexing().GetPercent()))
	case r.GetRebuild().GetPending() || r.GetSearchTeardownPending():
		add(style.Warning, kit.T("The search index rebuild is unfinished. Run \"Rebuild the search index\" under \"Upkeep\" to finish it."))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// sources shows the number of sessions from each source as bars.
func sources(all []*sessionsv1.SourceCount) element.Node {
	most := int64(0)
	for _, s := range all {
		most = max(most, s.GetSessions())
	}
	if most == 0 {
		return nil
	}
	facts := make([]kit.Fact, 0, len(all))
	for _, s := range all {
		if s.GetSessions() > 0 {
			facts = append(facts, kit.Fact{Label: sourceOf(s.GetSource()), Node: barLine(s.GetSessions(), most, kit.Number(s.GetSessions()))})
		}
	}
	return kit.Section(kit.T("Session sources"), kit.Facts(facts...))
}

// barLine is a bar followed by its text.
func barLine(value, most int64, text string) element.Node {
	return component.Row(component.Props{Gap: 1}, kit.Toned(bar(value, most, 24), style.Primary), component.Text(text))
}

// journal returns the label for the store's journal mode.
func journal(mode string) string {
	if strings.EqualFold(mode, "wal") {
		return kit.T("Write-ahead log")
	}
	return kit.T("Rollback journal")
}

// optionalSize returns a size as text, or an empty string when the size is unknown.
func optionalSize(bytes *int64) string {
	if bytes == nil {
		return ""
	}
	return kit.Size(float64(*bytes))
}

// freeInside returns the amount of unused space in the store's file. Compacting the store frees this space.
func freeInside(r *sessionsv1.StatsResponse) string {
	if r.FreelistCount == nil || r.PageSize == nil {
		return ""
	}
	return kit.Size(float64(r.GetFreelistCount() * r.GetPageSize()))
}

// searchIndex describes the search index's state.
func searchIndex(r *sessionsv1.StatsResponse) string {
	switch {
	case r.GetSearchTablesUnknown():
		return kit.T("Could not be read")
	case len(r.GetSearchTables()) == 0:
		return kit.T("None")
	}
	return strings.Join(r.GetSearchTables(), ", ")
}

// abilities lists the store's features.
func abilities(a *sessionsv1.Capabilities) string {
	var all []string
	add := func(has bool, name string) {
		if has {
			all = append(all, name)
		}
	}
	add(a.GetFullText(), kit.T("word search"))
	add(a.GetSubstring(), kit.T("search inside words"))
	add(a.GetCrossProcess(), kit.T("use by several programs"))
	add(a.GetRemote(), kit.T("remote storage"))
	add(a.GetReopen(), kit.T("persistence across restarts"))
	add(a.GetAdmissions(), kit.T("interrupted turns"))
	add(a.GetAdmin(), kit.T("upkeep"))
	return strings.Join(all, ", ")
}
