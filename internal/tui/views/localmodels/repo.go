package localmodels

import (
	"context"
	"strings"

	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// hubAddress is the base address for repository pages.
const hubAddress = "https://huggingface.co/"

// searching is the state of a Hugging Face search.
type searching struct {
	typed string // Text in the search field
	words string // Words in the last search
	asks  int    // Number of searches, so that submitting the same words searches again
}

// searchProps are the props of searchTab.
type searchProps struct {
	query *state.Store[searching]
	pick  pick
	found kit.Query[*llamacppv1.SearchResponse]
}

// searchTab searches Hugging Face for repositories with models that the engine can run.
var searchTab = component.New(func(c *state.Ctx, props searchProps) element.Node {
	env := kit.Use(c)
	d := desk{env}
	query := state.Use(c, props.query)
	selected := useRow(c, props.pick, props.found.Value.GetRepos(), (*llamacppv1.Repo).GetId, (*llamacppv1.Repo).GetId)
	open := func(repo string) { env.Push(repo, repoPage(repo)) }
	var busy element.Node
	if props.found.Pending && props.found.Loaded {
		busy = component.Spinner(component.SpinnerProps{Label: kit.T("Searching")})
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{{Label: kit.T("Open a repository"), Key: "o", Do: func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Open a repository"), Label: kit.T("Repository"), Placeholder: "vendor/model-a-GGUF", Yes: kit.T("Open"),
			Hint: kit.T("The repository's name on Hugging Face, or its page address."),
			Submit: func(_ context.Context, name string) error {
				open(repoName(name))
				return nil
			},
		})
	}}}},
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					Label: kit.T("Search Hugging Face"), AutoFocus: query.words == "", Style: style.Style{FlexShrink: style.Off},
				},
				Value: state.Bind(query.typed, func(typed string) { props.query.Set(searching{typed: typed, words: query.words, asks: query.asks}) }),
			},
			Placeholder: kit.T("Type words and press Enter"),
			OnSubmit: func(typed string) {
				props.query.Set(searching{typed: typed, words: strings.TrimSpace(typed), asks: query.asks + 1})
			},
		}}),
		busy,
		kit.Load(props.found, func(r *llamacppv1.SearchResponse) element.Node {
			if r == nil {
				return kit.Empty(kit.T("Search by model name or author. Only repositories with GGUF files are shown."))
			}
			return kit.Table(kit.TableProps[*llamacppv1.Repo]{
				Label: kit.T("Repositories"), Items: r.GetRepos(), Key: (*llamacppv1.Repo).GetId, Selected: selected,
				Empty: kit.T("Hugging Face has no GGUF model that matches \"%s\".", query.words),
				Columns: []kit.Column[*llamacppv1.Repo]{
					{Title: kit.T("Repository"), Width: style.Fr(1), Text: (*llamacppv1.Repo).GetId},
					{Title: kit.T("Downloads"), Width: 12, Align: style.End, Text: func(p *llamacppv1.Repo) string { return kit.Number(p.GetDownloads()) }},
					{Title: kit.T("Likes"), Width: 8, Align: style.End, Text: func(p *llamacppv1.Repo) string { return kit.Number(p.GetLikes()) }},
					{Title: kit.T("Changed"), Width: 16, Text: func(p *llamacppv1.Repo) string { return kit.Short(kit.Epoch(p.GetUpdatedUnix())) }},
					{Title: kit.T("Terms"), Width: 12, Tone: func(*llamacppv1.Repo) style.Tone { return style.Warning },
						Text: func(p *llamacppv1.Repo) string {
							if p.GetGated() {
								return kit.T("to accept")
							}
							return ""
						}},
				},
				OnOpen: func(p *llamacppv1.Repo) { open(p.GetId()) },
				Actions: func(p *llamacppv1.Repo) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Builds"), Key: "b", Primary: true, Do: func() { open(p.GetId()) }},
						{Label: kit.T("License"), Key: "i", Run: func(ctx context.Context) error { return d.license(ctx, p.GetId()) }},
						hubLink(env, p.GetId()),
					}
				},
			})
		}))
})

// repoName returns the repository name in typed, which can be a name or a page address.
func repoName(typed string) string {
	typed = strings.TrimSpace(typed)
	for _, before := range []string{"https://", "http://", "www.", "huggingface.co/", "hf.co/"} {
		typed = strings.TrimPrefix(typed, before)
	}
	if parts := strings.Split(strings.Trim(typed, "/"), "/"); len(parts) > 2 {
		return parts[0] + "/" + parts[1]
	}
	return strings.Trim(typed, "/")
}

// hubLink returns an action that opens a repository's page in this computer's browser.
func hubLink(env *kit.Env, repo string) kit.Action {
	return kit.Action{Label: kit.T("Open the page"), Key: "h", Do: func() { env.OpenLink(hubAddress + repo) }}
}

// repoPage is the page for a Hugging Face repository. It shows the license, and the builds with how well each one fits the server's
// computer.
func repoPage(repo string) *element.Element {
	return element.New(renderRepoPage, repo)
}

func renderRepoPage(c *state.Ctx, repo string) element.Node {
	env := kit.Use(c)
	d := desk{env}
	files := kit.UseQuery(c, func(ctx context.Context) (*llamacppv1.FilesResponse, error) {
		return d.models().Files(ctx, &llamacppv1.FilesRequest{Repo: repo})
	}, repo)
	download := func(paths []string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			return d.started(d.models().Download(ctx, &llamacppv1.DownloadRequest{Repo: repo, Paths: paths, RequestId: requestID()}))
		}
	}
	nothing := files.Loaded && len(files.Value.GetBuilds()) == 0
	actions := []kit.Action{
		{Label: kit.T("Use the best build"), Key: "u", Primary: true, Disabled: nothing,
			Confirm: kit.T("Download the build of %s that fits best, make it the default for new sessions and load it?", repo),
			Run:     func(ctx context.Context) error { return d.use(ctx, repo) }},
		{Label: kit.T("Download the best build"), Key: "a", Disabled: nothing, Run: download(nil)},
		{Label: kit.T("License"), Key: "i", Run: func(ctx context.Context) error { return d.license(ctx, repo) }},
		hubLink(env, repo),
		{Label: kit.T("Reload"), Key: "r", Do: files.Reload},
	}
	license := ""
	if files.Loaded {
		license = kit.T("License: %s", kit.Or(files.Value.GetLicense(), kit.T("not stated")))
	}
	return page(repo, "", style.Neutral, license, actions, kit.Load(files, func(r *llamacppv1.FilesResponse) element.Node {
		return kit.Table(kit.TableProps[*llamacppv1.Build]{
			Label: kit.T("Builds"), Items: r.GetBuilds(), Key: buildKey, NoSort: true,
			Empty: kit.T("This repository has no model file that the engine can run."),
			Columns: []kit.Column[*llamacppv1.Build]{
				{Title: kit.T("Weights"), Width: 14, Text: (*llamacppv1.Build).GetQuant},
				{Title: kit.T("Download"), Width: 11, Align: style.End, Text: func(b *llamacppv1.Build) string { return size(b.GetSize()) }},
				{Title: kit.T("On this computer"), Width: style.Fr(2), Text: (*llamacppv1.Build).GetFit, Tone: func(b *llamacppv1.Build) style.Tone {
					if b.GetFits() {
						return style.Success
					}
					return style.Danger
				}},
				{Title: kit.T("Files"), Width: style.Fr(2), Quiet: true, Text: func(b *llamacppv1.Build) string { return list(b.GetPaths()...) }},
			},
			OnOpen: func(b *llamacppv1.Build) {
				env.Show(kit.T("%s of %s", b.GetQuant(), repo), kit.Facts(
					kit.Fact{Label: kit.T("Download"), Value: size(b.GetSize())},
					kit.Fact{Label: kit.T("On this computer"), Value: b.GetFit()},
					kit.Fact{Label: kit.T("Files"), Value: strings.Join(b.GetPaths(), "\n")},
				))
			},
			Actions: func(b *llamacppv1.Build) []kit.Action {
				ask := ""
				if !b.GetFits() {
					ask = kit.T("Download this build (%s)? It does not fit in the memory on the server's computer, so it cannot run there.",
						kit.Size(float64(b.GetSize())))
				}
				return []kit.Action{{Label: kit.T("Download this build"), Key: "w", Confirm: ask, Run: download(b.GetPaths())}}
			},
		})
	}))
}

// buildKey returns a key that identifies a build within its repository.
func buildKey(b *llamacppv1.Build) string {
	return b.GetQuant() + "\x00" + strings.Join(b.GetPaths(), "\x00")
}

// license shows a repository's license.
func (d desk) license(ctx context.Context, repo string) error {
	answer, err := d.models().License(ctx, &llamacppv1.LicenseRequest{Repo: repo})
	if err != nil {
		return err
	}
	said := kit.T("The repository does not state a license. Read its page before you use the model.")
	if answer.GetLicense() != "" {
		said = kit.T("The license is %s. Read it on the repository's page before you use the model.", answer.GetLicense())
	}
	d.env.Show(kit.T("%s license", repo), component.Col(component.Props{Gap: 1}, component.Text(said),
		kit.Buttons(kit.Action{Label: kit.T("Open the page"), Do: func() { d.env.OpenLink(hubAddress + repo) }})))
	return nil
}
