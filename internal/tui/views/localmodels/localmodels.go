// Package localmodels has the views for running models on the server's computer. They cover llama.cpp with its engines, server,
// models and model catalog, and the Codex program, which can run a provider instead of icebath's own agent.
package localmodels

import (
	"context"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	return []kit.View{
		{
			ID: "llamacpp", Title: kit.T("Local models"), Group: kit.T("Models"),
			About:    kit.T("Models that run on the server's computer, with their engine and server"),
			Keywords: []string{"llama.cpp", "gguf", "local", "engine", "download", "hugging face", "gpu", "catalog"},
			Render:   func(arg string) element.Node { return root(newMemory(parse(arg))) },
		},
		{
			ID: "codex", Title: kit.T("Codex"), Group: kit.T("Models"),
			About:    kit.T("Run a provider through the Codex program instead of icebath's own agent"),
			Keywords: []string{"codex app", "app server", "runtime"},
			Render:   func(arg string) element.Node { return codexRoot(state.NewStore(parseCodex(arg))) },
		},
	}
}

// The server's names for local models.
const (
	jobOwner     = "local-models"          // Service that runs the server and the jobs
	serverUnit   = "server"                // The server's unit name in that service
	providerKind = "llamacpp"              // Provider kind for the server
	settingsKey  = "llamacpp"              // Settings section
	engineKey    = "llamacpp.backend"      // Setting that chooses the engine
	portsKey     = "llamacpp.detect_ports" // Setting with more ports to check for servers
	anyEngine    = "auto"                  // Value of engineKey for the best engine that works
)

// The view's tabs.
const (
	tabOverview = "overview"
	tabModels   = "models"
	tabCatalog  = "catalog"
	tabSearch   = "search"
	tabEngines  = "engines"
	tabJobs     = "jobs"
)

// place is the view's starting point, parsed from its argument. It is a tab with an optional selection, or a page instead of the tabs.
type place struct {
	tab     string
	ref     string // Row to select, or search words
	repo    string // Repository to show instead of the tabs
	servers bool   // Shows the other servers instead of the tabs
}

// memory is the user's position in the view. It outlives the components, so the user finds everything unchanged after closing a page
// that was opened on top of the view.
type memory struct {
	place  *state.Store[place]
	query  *state.Store[searching]
	models pick
	fits   pick
	repos  pick
	rungs  pick
	jobs   pick
}

// newMemory returns the state for a view that starts at a place.
func newMemory(at place) *memory {
	ref := func(tab string) string {
		if at.tab == tab {
			return at.ref
		}
		return ""
	}
	words := ref(tabSearch)
	return &memory{
		place: state.NewStore(at), query: state.NewStore(searching{typed: words, words: words}),
		models: newPick(ref(tabModels)), fits: newPick(ref(tabCatalog)), repos: newPick(""), rungs: newPick(ref(tabEngines)),
		jobs: newPick(ref(tabJobs)),
	}
}

// show opens a tab.
func (m *memory) show(tab string) {
	m.place.Set(place{tab: tab})
}

// parse returns the place to open for a /llamacpp argument, which is a verb and its own arguments, or a model ID.
func parse(arg string) place {
	arg = strings.TrimSpace(arg)
	verb, rest, _ := strings.Cut(arg, " ")
	rest = strings.TrimSpace(rest)
	word, _, _ := strings.Cut(rest, " ")
	switch strings.ToLower(verb) {
	case "", "status", "start", "stop", "restart":
		return place{tab: tabOverview}
	case "models", "load", "unload", "delete", "check", "choose":
		return place{tab: tabModels, ref: rest}
	case "use":
		if strings.Contains(word, "/") {
			return place{tab: tabCatalog, repo: word}
		}
		return place{tab: tabModels, ref: rest}
	case "catalog", "refresh":
		return place{tab: tabCatalog, ref: rest}
	case "search":
		return place{tab: tabSearch, ref: rest}
	case "files", "license", "download":
		if word == "" {
			return place{tab: tabSearch}
		}
		return place{tab: tabSearch, repo: word}
	case "servers", "add":
		return place{tab: tabOverview, ref: rest, servers: true}
	case "jobs", "pause", "resume", "remove":
		return place{tab: tabJobs, ref: rest}
	case "engine", "install", "retry":
		return place{tab: tabEngines, ref: rest}
	}
	return place{tab: tabModels, ref: arg}
}

// desk makes the local model views' server calls and shows the results.
type desk struct {
	env *kit.Env
}

func (d desk) models() llamacppv1connect.LocalModelsServiceClient {
	return llamacppv1connect.NewLocalModelsServiceClient(d.env.Conn())
}

func (d desk) runner() runnerv1connect.RunnerServiceClient {
	return runnerv1connect.NewRunnerServiceClient(d.env.Conn())
}

func (d desk) providers() providerv1connect.ProviderServiceClient {
	return providerv1connect.NewProviderServiceClient(d.env.Conn())
}

func (d desk) config() configv1connect.ConfigServiceClient {
	return configv1connect.NewConfigServiceClient(d.env.Conn())
}

// watch opens a started job's page.
func (d desk) watch(job *runnerv1.Job) {
	if job.GetId() != "" {
		d.env.Push(jobTitle(job), jobPage(job.GetId()))
	}
}

// started opens the page for the job in a call's answer.
func (d desk) started(answer *llamacppv1.JobResponse, err error) error {
	if err == nil {
		d.watch(answer.GetJob())
	}
	return err
}

// said shows an action's result in a toast.
func (d desk) said(title string, answer *llamacppv1.ActionResponse, err error) error {
	if err == nil {
		d.env.Notify(good, title, answer.GetSaid())
	}
	return err
}

// live is an answer that the view follows and can also fetch immediately.
type live[R any] struct {
	kit.Query[*R]
	again kit.Action // Fetches the answer without waiting for a change
}

// asked is a fetched answer, together with the followed answer that was shown at the time.
type asked[R any] struct {
	after, answer *R
}

// useLive follows an answer. The again action calls read, and its result is shown until the server sends the next followed answer.
func useLive[R any](c *state.Ctx, label string, follow func(ctx context.Context, each func(*R)) *icebath.Follower,
	read func(ctx context.Context) (*R, error)) live[R] {
	followed := kit.UseFollow(c, follow)
	latest, setLatest := state.UseState(c, asked[R]{})
	shown := followed
	if latest.answer != nil && latest.after == followed.Value {
		shown.Value, shown.Loaded = latest.answer, true
	}
	return live[R]{Query: shown, again: kit.Action{Label: label, Key: "r", Run: func(ctx context.Context) error {
		if followed.Err != nil {
			followed.Reload()
		}
		answer, err := read(ctx)
		if err == nil {
			setLatest(asked[R]{after: followed.Value, answer: answer})
		}
		return err
	}}}
}

// useOverview follows the overview of local models. The server measures the computer again only when something else changes, so the
// again action requests a new measurement immediately.
func useOverview(c *state.Ctx) live[llamacppv1.OverviewResponse] {
	env := kit.Use(c)
	return useLive(c, kit.T("Reload"),
		func(ctx context.Context, each func(*llamacppv1.OverviewResponse)) *icebath.Follower {
			return env.Client.FollowLocalModels(ctx, &llamacppv1.OverviewRequest{}, each, icebath.FollowOptions{}).Follower
		},
		func(ctx context.Context) (*llamacppv1.OverviewResponse, error) {
			return desk{env}.models().Overview(ctx, &llamacppv1.OverviewRequest{})
		})
}

// root is the local models view. It shows the tabs, or a single page if the argument selects a repository or the other servers.
var root = component.New(func(c *state.Ctx, m *memory) element.Node {
	env := kit.Use(c)
	at, query := state.Use(c, m.place), state.Use(c, m.query)
	overview := useOverview(c)
	found := kit.UseQuery(c, func(ctx context.Context) (*llamacppv1.SearchResponse, error) {
		if query.words == "" {
			return nil, nil
		}
		return desk{env}.models().Search(ctx, &llamacppv1.SearchRequest{Words: query.words})
	}, query.words, query.asks)

	if at.repo != "" || at.servers {
		alone := serversPage(at.ref)
		if at.repo != "" {
			alone = repoPage(at.repo)
		}
		back := kit.Action{Label: kit.T("All local models"), Key: "b", Do: func() { m.show(at.tab) }}
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{back}}, alone)
	}
	return kit.Body(kit.BodyProps{}, kit.Load(overview.Query, func(r *llamacppv1.OverviewResponse) element.Node {
		return tabs(state.Bind(at.tab, m.show),
			kit.Tab{ID: tabOverview, Label: kit.T("Overview"),
				Content: overviewTab(overviewProps{overview: r, again: overview.again, show: m.show})},
			kit.Tab{ID: tabModels, Label: kit.T("Models"), Badge: count(len(r.GetModels())),
				Content: modelsTab(modelsProps{overview: r, again: overview.again, show: m.show, pick: m.models})},
			kit.Tab{ID: tabCatalog, Label: kit.T("Catalog"), Content: catalogTab(m.fits)},
			kit.Tab{ID: tabSearch, Label: kit.T("Search"),
				Content: searchTab(searchProps{query: m.query, found: found, pick: m.repos})},
			kit.Tab{ID: tabEngines, Label: kit.T("Engines"),
				Content: enginesTab(enginesProps{overview: r, again: overview.again, pick: m.rungs})},
			kit.Tab{ID: tabJobs, Label: kit.T("Jobs"), Badge: count(running(r.GetJobs())), Content: jobsTab(m.jobs)},
		)
	}))
})

// tabs shows a view's parts as tabs. The view controls the selected tab, so a button can switch to another tab.
func tabs(selected state.Binding[string], all ...kit.Tab) element.Node {
	panels := make([]component.Panel, len(all))
	for i, t := range all {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	return component.Tabs(component.TabsProps{Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: selected})
}

// requestID returns a new request ID, which keeps the server from doing the same request twice.
func requestID() string {
	return uuid.NewString()
}
