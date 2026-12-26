package views

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	llamacppv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// llamacppLicense is the license a repository's model card declares, with the repository it belongs to.
type llamacppLicense struct {
	// repo is the repository
	repo string
	// text is the license identifier, empty when the card leaves the license out
	text string
}

// llamacppCatalog lists the catalog of models the host can run, best fitting first, with how each fits its memory, and
// downloads and uses them. It also searches Hugging Face for any other repository of GGUF models.
var llamacppCatalog = m.Component(func(c *m.Ctx, p llamacppProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	problem, setProblem := m.UseState(c, "")
	catalog, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*llamacppv1.CatalogResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowModelCatalog(ctx, &llamacppv1.CatalogRequest{}, each, llamacppWatch(setProblem)).Stop
	})
	repo, setRepo := m.UseState(c, p.opening.repo)
	license := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (llamacppLicense, error) {
		if repo == "" {
			return llamacppLicense{}, nil
		}
		answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).License(ctx, &llamacppv1.LicenseRequest{Repo: repo})
		return llamacppLicense{repo: repo, text: answer.GetLicense()}, err
	}, nil, repo)
	m.UseEffect(c, func() m.Cleanup {
		if !p.first() {
			return nil
		}
		switch {
		case p.opening.repo != "":
			llamacppPickBuild(nav, p.opening.repo)
		case p.opening.search != "":
			llamacppFind(nav, p.opening.search)
		}
		return nil
	}, m.OnMount)

	fits := slices.Clone(catalog.GetFits())
	slices.SortStableFunc(fits, func(a, b *llamacppv1.Fit) int {
		ranked, _ := llamacppFitRank(w, a)
		other, _ := llamacppFitRank(w, b)
		return cmp.Compare(ranked, other)
	})
	search := func() { llamacppFind(nav, "") }
	framed := p
	if !ready && problem == "" {
		framed.note = w.T("reading the catalog from Hugging Face, which can take minutes")
	}
	shown := ""
	if !ready {
		shown = problem
	}
	page := framed.frame(w, nav, run.Busy,
		kit.Action{Key: "n", Title: w.T("search Hugging Face"), Run: search},
		kit.Action{Key: "R", Title: w.T("refresh"), Run: func() {
			run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
				answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Refresh(ctx, &llamacppv1.RefreshRequest{})
				llamacppSaid(app, answer.GetSaid())
				return err
			})
		}},
	)

	return kit.Browse(kit.BrowseProps[*llamacppv1.Fit]{
		Page:   page,
		ID:     "llamacpp-catalog",
		Items:  fits,
		Choose: p.opening.choose,
		Chosen: func(fit *llamacppv1.Fit) { setRepo(fit.GetRepo()) },
		Empty: kit.EmptyProps{Loading: !ready && shown == "", Problem: shown, Title: w.T("No models in the catalog"),
			About:  w.T("The catalog comes from Hugging Face. Refresh it, or search Hugging Face for a model."),
			Action: &kit.Action{Title: w.T("Search Hugging Face"), Run: search}},
		Row: func(fit *llamacppv1.Fit) kit.Row {
			// The row says what a user weighs first, the download and the speed. The build is in the detail, and the heading says how
			// the model fits.
			_, group := llamacppFitRank(w, fit)
			var note []string
			for _, part := range []string{llamacppSize(w, fit.GetSize()), llamacppPace(w, fit.GetSpeed())} {
				if part != "" {
					note = append(note, part)
				}
			}
			row := kit.Row{Key: fit.GetId(), Title: kit.OneLine(cmp.Or(fit.GetName(), fit.GetId())), Group: group, Note: strings.Join(note, ", "),
				Tone: llamacppFitTone(fit), Dim: !fit.GetFits(), Find: fit.GetRepo() + " " + fit.GetQuant() + " " + fit.GetDescription()}
			switch {
			case fit.GetDownloaded() != "":
				row.Badge = w.T("downloaded")
			case fit.GetNeeds() != "":
				row.Badge = w.T("engine update")
			}
			return row
		},
		Detail: func(fit *llamacppv1.Fit) m.Node {
			licensed := ""
			if license.Value.repo == fit.GetRepo() && license.Ready {
				licensed = cmp.Or(license.Value.text, w.T("Not on the model card"))
			}
			var can []string
			if fit.GetSees() {
				can = append(can, w.T("reads images"))
			}
			window := ""
			if fit.GetWindow() > 0 {
				window = w.T("%s tokens", w.Number(fit.GetWindow()))
			}
			needs := ""
			if fit.GetNeeds() != "" {
				needs = w.T("Engine build %s or newer. Update the engine first.", fit.GetNeeds())
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(fit.GetName(), fit.GetId())), fit.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Recommended"), Value: fit.GetReason(), Tone: core.ToneGood},
					{Name: w.T("Fit"), Value: fit.GetWhy(), Tone: llamacppToneIf(!fit.GetFits() || fit.GetSpilled(), llamacppFitTone(fit))},
					{Name: w.T("Needs"), Value: needs, Tone: core.ToneWarn},
					{Name: w.T("Repository"), Value: fit.GetRepo(), Code: true},
					{Name: w.T("Quantization"), Value: fit.GetQuant()},
					{Name: w.As("noun", "Download"), Value: llamacppSize(w, fit.GetSize())},
					{Name: w.T("Context here"), Value: window},
					{Name: w.T("Speed"), Value: llamacppSpeed(w, fit.GetSpeed())},
					{Name: w.T("Can"), Value: w.List(can...)},
					{Name: w.T("License"), Value: licensed},
					{Name: w.T("Downloaded as"), Value: fit.GetDownloaded(), Code: true},
				}),
			)
		},
		Actions: func(fit *llamacppv1.Fit) []kit.Action {
			id, repo := fit.GetId(), fit.GetRepo()
			title := kit.OneLine(cmp.Or(fit.GetName(), id))
			build := strings.Join(slices.DeleteFunc([]string{fit.GetQuant(), llamacppSize(w, fit.GetSize())}, func(part string) bool { return part == "" }), ", ")
			// A download takes gigabytes of disk and a while, so the user sees where it goes and how much room is left before it starts.
			room := llamacppRoom(w, p.overview)
			use := func() {
				llamacppBegin(run, nav, "llama.cpp", func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error) {
					return service.Use(ctx, &llamacppv1.ModelRequest{Model: id, RequestId: uuid.NewString()})
				})
			}
			download := func() {
				llamacppBegin(run, nav, "llama.cpp", func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error) {
					return service.Download(ctx, &llamacppv1.DownloadRequest{Entry: id, RequestId: uuid.NewString()})
				})
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("use"), Main: true, Run: func() {
					about := w.T("New sessions start on this model, and icebath starts the server and loads it.")
					switch {
					case fit.GetDownloaded() == "":
						about = strings.TrimSpace(w.T("icebath downloads the model from Hugging Face, installs the engine when none is installed, "+
							"starts the server and loads the model. New sessions then start on it.") + " " + room)
					case p.overview.GetEngine() == "":
						about = w.T("icebath first installs the llama.cpp engine that runs best on this computer. " +
							"Then it starts the server and loads the model, and new sessions start on it.")
					}
					llamacppAsk(nav, w.T("Use %s?", title), build, about, w.T("Use"), use)
				}},
				{Key: "i", Title: w.T("download"), Off: off(fit.GetDownloaded() != "", w.T("This model is downloaded already, as %s.", fit.GetDownloaded())),
					Run: func() {
						llamacppAsk(nav, w.T("Download %s?", title), build,
							strings.TrimSpace(w.T("icebath downloads the model from Hugging Face. You can pause the download in Jobs and resume it later.")+" "+room),
							w.As("verb", "Download"), download)
					}},
				{Key: "b", Title: w.T("pick a build"), Run: func() { llamacppPickBuild(nav, repo) }},
				{Key: "o", Title: w.T("Hugging Face"), Run: func() { nav.Link(llamacppHub(repo)) }},
				{Key: "c", Title: w.T("copy repository"), Quiet: true, Run: func() {
					clip.Copy(repo)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: w.T("Copied %s.", repo)})
				}},
			}
		},
	})
})

// llamacppFitRank orders the catalog's models by how well they fit this computer, and returns the model's group heading.
func llamacppFitRank(w *lang.Language, fit *llamacppv1.Fit) (int, string) {
	switch {
	case fit.GetRecommended():
		return 0, w.T("Recommended for this computer")
	case fit.GetFits() && !fit.GetSpilled():
		return 1, w.T("Fits this computer")
	case fit.GetFits():
		return 2, w.T("Fits, partly in system memory")
	}
	return 3, w.T("Too big for this computer")
}

// llamacppFitTone returns the tone of how a catalog model fits this computer.
func llamacppFitTone(fit *llamacppv1.Fit) core.Tone {
	switch {
	case !fit.GetFits():
		return core.ToneError
	case fit.GetSpilled():
		return core.ToneWarn
	}
	return core.ToneGood
}

// llamacppSpeed says how many tokens a second a model makes, and nothing when that is not known.
func llamacppSpeed(w *lang.Language, speed float64) string {
	if speed <= 0 {
		return ""
	}
	return w.T("%s tokens a second", w.Number(float64(int64(speed*10+0.5))/10))
}

// llamacppRoom says in a sentence where downloaded models go and how much room the disk there has, and nothing before the server
// said.
func llamacppRoom(w *lang.Language, o *llamacppv1.OverviewResponse) string {
	folder := kit.Tilde(o.GetFolder())
	switch {
	case folder == "":
		return ""
	case o.GetFree() > 0:
		return w.T("It goes to %s, on a disk with %s free.", folder, llamacppSize(w, o.GetFree()))
	}
	return w.T("It goes to %s.", folder)
}

// llamacppPace says how many tokens a second a model makes, rounded for a list row, and nothing when that is not known.
func llamacppPace(w *lang.Language, speed float64) string {
	if speed >= 10 {
		return w.T("%s tokens a second", w.Number(int64(speed+0.5)))
	}
	return llamacppSpeed(w, speed)
}

// llamacppHub returns a Hugging Face repository's address.
func llamacppHub(repo string) string {
	return "https://huggingface.co/" + strings.TrimPrefix(repo, "/")
}

// llamacppFind shows the search of Hugging Face, with words searched for already when they are given.
func llamacppFind(nav kit.Nav, words string) {
	nav.Ask(func(close func()) m.Node { return llamacppSearch(llamacppSearchProps{words: words, close: close}) })
}

// llamacppSearchProps configure the Hugging Face search.
type llamacppSearchProps struct {
	// words are searched for when the search opens
	words string
	// close closes the search
	close func()
}

// llamacppSearch searches Hugging Face for repositories of GGUF models while the user types, and shows the builds of the one they pick.
// A repository typed out in full is picked as typed.
var llamacppSearch = m.Component(func(c *m.Ctx, p llamacppSearchProps) m.Node {
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	query, setQuery := m.UseState(c, p.words)
	asked := m.UseDebounce(c, strings.TrimSpace(query), 400*time.Millisecond)
	found := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*llamacppv1.Repo, error) {
		if asked == "" {
			return nil, nil
		}
		answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Search(ctx, &llamacppv1.SearchRequest{Words: asked})
		return answer.GetRepos(), err
	}, nil, asked)
	options := make([]kit.Option, 0, len(found.Value))
	for _, repo := range found.Value {
		about := w.T("%s downloads, %s likes", kit.Short(repo.GetDownloads()), kit.Short(repo.GetLikes()))
		if updated := repo.GetUpdatedUnix(); updated > 0 {
			about = w.T("%s, changed %s", about, kit.Since(w, time.Unix(updated, 0)))
		}
		badge := ""
		if repo.GetGated() {
			badge = w.T("terms to accept")
		}
		options = append(options, kit.Option{Value: repo.GetId(), Title: repo.GetId(), About: about, Badge: badge})
	}
	problem := found.Problem
	if problem == "" && found.Ready && !found.Loading && asked != "" && len(options) == 0 {
		problem = w.T("Hugging Face has no GGUF models that match. Type a repository in full to pick it as typed.")
	}
	return kit.Pick(kit.PickProps{
		Title: w.T("Search Hugging Face"), Options: options, Loading: found.Loading || asked != strings.TrimSpace(query), Problem: problem,
		Custom: true, Find: setQuery, Close: p.close,
		Submit: func(_ context.Context, repo string) error {
			llamacppPickBuild(nav, repo)
			return nil
		},
	})
})

// llamacppPickBuild shows the builds of a Hugging Face repository to download one of.
func llamacppPickBuild(nav kit.Nav, repo string) {
	nav.Ask(func(close func()) m.Node { return llamacppBuilds(llamacppBuildsProps{repo: repo, close: close}) })
}

// llamacppBuildsProps configure the picker that lists a repository's builds.
type llamacppBuildsProps struct {
	// repo is the Hugging Face repository
	repo string
	// close closes the picker
	close func()
}

// llamacppBuilds lists the builds in a Hugging Face repository, how each fits this computer, and the license, and downloads the build
// the user picks.
var llamacppBuilds = m.Component(func(c *m.Ctx, p llamacppBuildsProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*llamacppv1.FilesResponse, error) {
		return llamacppv1connect.NewLocalModelsServiceClient(conn).Files(ctx, &llamacppv1.FilesRequest{Repo: p.repo})
	}, nil, p.repo)
	overview := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*llamacppv1.OverviewResponse, error) {
		return llamacppv1connect.NewLocalModelsServiceClient(conn).Overview(ctx, &llamacppv1.OverviewRequest{})
	}, nil)
	builds := slices.Clone(listed.Value.GetBuilds())
	slices.SortStableFunc(builds, func(a, b *llamacppv1.Build) int {
		return cmp.Compare(llamacppBuildRank(a), llamacppBuildRank(b))
	})
	var options []kit.Option
	if len(builds) > 0 {
		options = append(options, kit.Option{Value: "", Title: w.T("The build that fits best"), About: w.T("icebath picks the build this computer runs best")})
	}
	for _, build := range builds {
		group := w.T("Fits this computer")
		if !build.GetFits() {
			group = w.T("Too big for this computer")
		}
		options = append(options, kit.Option{Value: strings.Join(build.GetPaths(), "\n"), Title: build.GetQuant(), About: kit.OneLine(build.GetFit()),
			Badge: llamacppSize(w, build.GetSize()), Group: group})
	}
	title := w.T("Download from %s", p.repo)
	if license := listed.Value.GetLicense(); license != "" {
		title = w.T("Download from %s, license %s", p.repo, license)
	}
	problem := listed.Problem
	if problem == "" && listed.Ready && len(builds) == 0 {
		problem = w.T("This repository has no build icebath can run.")
	}
	return kit.Pick(kit.PickProps{
		Title: title, Options: options, Loading: !listed.Ready && listed.Problem == "", Problem: problem, Close: p.close,
		Submit: func(_ context.Context, value string) error {
			var paths []string
			if value != "" {
				paths = strings.Split(value, "\n")
			}
			// A build the user picked shows with its size before the download. The server picks the best fitting build itself.
			detail := w.T("The build that fits this computer best")
			for _, build := range builds {
				if value != "" && strings.Join(build.GetPaths(), "\n") == value {
					detail = strings.Join(slices.DeleteFunc([]string{build.GetQuant(), llamacppSize(w, build.GetSize())},
						func(part string) bool { return part == "" }), ", ")
				}
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Download from %s?", p.repo), Detail: detail, Action: w.As("verb", "Download"), Close: close,
					About: strings.TrimSpace(w.T("icebath downloads the build from Hugging Face. You can pause the download in Jobs and resume it later.") + " " +
						llamacppRoom(w, overview.Value)),
					Run: func(ctx context.Context) error {
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*llamacppv1.JobResponse, error) {
							return llamacppv1connect.NewLocalModelsServiceClient(conn).Download(ctx, &llamacppv1.DownloadRequest{Repo: p.repo, Paths: paths,
								RequestId: uuid.NewString()})
						})
						if err != nil {
							return err
						}
						if job := answer.GetJob(); job.GetId() != "" {
							llamacppShowJob(nav, job)
						}
						return nil
					}})
			})
			return nil
		},
	})
})

// llamacppBuildRank orders the builds of a repository: the ones that fit this computer first.
func llamacppBuildRank(build *llamacppv1.Build) int {
	if build.GetFits() {
		return 0
	}
	return 1
}
