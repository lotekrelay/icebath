package views

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type localServersData struct {
	Rev     uint64
	Loading bool
	Servers []*llamacppv1.Other
	Err     string
}

// LocalServersPanelProps configures the list of llama.cpp servers icebath does not run.
type LocalServersPanelProps struct {
	Runtime   *rt.Runtime
	OnConnect func(connectTarget)
	OnChanged func()
	OnNotice  func(string)
}

// LocalServersPanel scans this computer for other llama.cpp servers and adds them as providers.
var LocalServersPanel = component.New(func(c *state.Ctx, p LocalServersPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(localServersData{Loading: true}))
	muRef := state.UseRef(c, &sync.Mutex{})
	seqRef := state.UseRef(c, &atomic.Uint64{})
	cancelRef := state.UseRef(c, context.CancelFunc(nil))
	data := state.Use(c, storeRef.Current)

	updateData := func(fn func(*localServersData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()
	scan := func() {
		if svcs == nil || svcs.LocalModels == nil {
			updateData(func(d *localServersData) { d.Loading = false })
			return
		}
		seq := seqRef.Current.Add(1)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		muRef.Current.Lock()
		prev := cancelRef.Current
		cancelRef.Current = cancel
		muRef.Current.Unlock()
		if prev != nil {
			prev()
		}
		updateData(func(d *localServersData) { d.Loading, d.Err = true, "" })
		go func() {
			defer cancel()
			resp, err := svcs.LocalModels.Servers(bg, &llamacppv1.ServersRequest{})
			if seqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *localServersData) {
				d.Loading = false
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Servers = resp.GetServers()
			})
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		scan()
		return func() {
			seqRef.Current.Add(1)
			muRef.Current.Lock()
			cancel := cancelRef.Current
			cancelRef.Current = nil
			muRef.Current.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	}, state.On(p.Runtime, shellSnap.Profile))

	add := func(srv *llamacppv1.Other) {
		if svcs == nil || svcs.Providers == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			if _, err := svcs.Providers.Add(bg, &providerv1.AddRequest{Spec: srv.GetSpec(), Title: srv.GetTitle(), BaseUrl: srv.GetAddress()}); err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			p.Runtime.RefreshProviders()
			if p.OnNotice != nil {
				p.OnNotice("Added provider " + srv.GetTitle())
			}
			p.OnChanged()
			scan()
		}()
	}

	var rows []element.Node
	for _, s := range data.Servers {
		srv := s
		meta := fmt.Sprintf("%s · %d loaded", kit.Plural(len(srv.GetModels()), "model", "models"), len(srv.GetLoaded()))
		if srv.GetKeyed() {
			meta = "API key required"
		}
		var acts []element.Node
		dot := t.FGSecondary
		if srv.GetProvider() != "" {
			dot = t.Success
			meta += " · added"
		} else {
			acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("local-srv-add-%d", srv.GetPort()), "Add", style.ToneAuto, func() {
				if srv.GetKeyed() {
					p.OnConnect(connectTarget{Spec: srv.GetSpec(), DisplayName: srv.GetTitle(), Mode: "key", NeedsAddress: true, DefaultURL: srv.GetAddress()})
					return
				}
				add(srv)
			}))
		}
		rows = append(rows, kit.DotListRow(t, dot, srv.GetAddress(), meta, strings.Join(srv.GetModels(), ", "), acts...))
	}
	switch {
	case data.Err != "":
		rows = append(rows, kit.StatusRow(t.Warning, t.FGSecondary, data.Err))
	case len(rows) == 0 && data.Loading:
		rows = append(rows, component.Text("Scanning local ports...", style.Style{FG: t.FGSecondary}))
	case len(rows) == 0:
		rows = append(rows, component.Text("No other servers found", style.Style{FG: t.FGSecondary}))
	}
	return kit.GroupCard(t, "Other llama.cpp servers", "", kit.SecondaryBtn("local-srv-scan", "Scan", style.ToneAuto, scan), rows...)
})

type hubData struct {
	Rev          uint64
	Searching    bool
	Words        string
	Repos        []*llamacppv1.Repo
	Err          string
	Repo         *llamacppv1.Repo
	License      string
	Files        *llamacppv1.FilesResponse
	FilesErr     string
	FilesLoading bool
}

// HubSearchPanelProps configures the catalog filter bar and its Hugging Face search.
type HubSearchPanelProps struct {
	Runtime     *rt.Runtime
	Filter      string
	OnFilter    func(string)
	OpenRepo    string
	OpenRepoSeq uint64
	OnNotice    func(string)
}

// HubSearchPanel renders the catalog filter, Hugging Face results, and the build picker of one repository.
var HubSearchPanel = component.New(func(c *state.Ctx, p HubSearchPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(hubData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	searchSeqRef := state.UseRef(c, &atomic.Uint64{})
	repoSeqRef := state.UseRef(c, &atomic.Uint64{})
	data := state.Use(c, storeRef.Current)

	updateData := func(fn func(*hubData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()
	search := func() {
		words := strings.TrimSpace(p.Filter)
		if words == "" || svcs == nil || svcs.LocalModels == nil || data.Searching {
			return
		}
		seq := searchSeqRef.Current.Add(1)
		updateData(func(d *hubData) { *d = hubData{Rev: d.Rev, Searching: true, Words: words} })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
			defer cancel()
			resp, err := svcs.LocalModels.Search(bg, &llamacppv1.SearchRequest{Words: words})
			if searchSeqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *hubData) {
				d.Searching = false
				d.Repos = resp.GetRepos()
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				}
			})
		}()
	}

	openRepo := func(repo *llamacppv1.Repo) {
		if repo == nil || repo.GetId() == "" || svcs == nil || svcs.LocalModels == nil {
			return
		}
		seq := repoSeqRef.Current.Add(1)
		updateData(func(d *hubData) {
			d.Repo, d.License, d.Files, d.FilesErr, d.FilesLoading = repo, "", nil, "", true
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.LocalModels.License(bg, &llamacppv1.LicenseRequest{Repo: repo.GetId()})
			if repoSeqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *hubData) {
				if d.Repo != repo || err != nil {
					return
				}
				d.License = resp.GetLicense()
				if d.License == "" {
					d.License = "Unspecified"
				}
			})
		}()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 90*time.Second)
			defer cancel()
			resp, err := svcs.LocalModels.Files(bg, &llamacppv1.FilesRequest{Repo: repo.GetId()})
			if repoSeqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *hubData) {
				if d.Repo != repo {
					return
				}
				d.FilesLoading, d.Files = false, resp
				if err != nil {
					d.FilesErr = rt.DescribeError(err).Message
				}
			})
		}()
	}
	closeRepo := func() {
		repoSeqRef.Current.Add(1)
		updateData(func(d *hubData) { d.Repo = nil })
	}

	state.UseEffect(c, func() state.Cleanup {
		if p.OpenRepoSeq > 0 && strings.TrimSpace(p.OpenRepo) != "" {
			openRepo(&llamacppv1.Repo{Id: strings.TrimSpace(p.OpenRepo)})
		}
		return nil
	}, state.On(p.OpenRepo, p.OpenRepoSeq))

	download := func(repo string, paths []string) {
		if svcs == nil || svcs.LocalModels == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			_, err := svcs.LocalModels.Download(bg, &llamacppv1.DownloadRequest{Repo: repo, Paths: paths})
			if err != nil {
				updateData(func(d *hubData) { d.FilesErr = rt.DescribeError(err).Message })
				return
			}
			closeRepo()
			if p.OnNotice != nil {
				p.OnNotice("Started download: " + repo)
			}
		}()
	}

	bar := []element.Node{component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: "local-catalog-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				Value: state.Bind(p.Filter, p.OnFilter),
			},
			Placeholder: "Filter local models...",
			OnSubmit:    func(string) { search() },
		},
		Prefix: "⌕ ",
	})}
	if data.Searching {
		bar = append(bar, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	}
	bar = append(bar, kit.SecondaryBtn("local-hub-search", "Search Hugging Face", style.ToneAuto, search))
	nodes := []element.Node{component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, bar...)}

	if data.Words != "" && !data.Searching {
		var rows []element.Node
		for _, r := range data.Repos {
			repo := r
			downloads := fmt.Sprintf("%d", repo.GetDownloads())
			if n := repo.GetDownloads(); n >= 1_000_000 {
				downloads = fmt.Sprintf("%.1fM", float64(n)/1e6)
			} else if n >= 10_000 {
				downloads = fmt.Sprintf("%dK", n/1000)
			}
			meta := fmt.Sprintf("%s downloads · %d likes", downloads, repo.GetLikes())
			if repo.GetUpdatedUnix() > 0 {
				meta += " · " + time.Unix(repo.GetUpdatedUnix(), 0).Format("Jan 2006")
			}
			if repo.GetGated() {
				meta += " · license required"
			}
			rows = append(rows, kit.ListRow(t, repo.GetId(), meta, "",
				kit.SecondaryBtn("local-hub-files-"+repo.GetId(), "Builds", style.ToneAuto, func() { openRepo(repo) })))
		}
		if data.Err != "" {
			rows = append(rows, kit.StatusRow(t.Warning, t.FGSecondary, data.Err))
		} else if len(rows) == 0 {
			rows = append(rows, component.Text("No repositories match \""+data.Words+"\"", style.Style{FG: t.FGSecondary}))
		}
		nodes = append(nodes, kit.GroupCard(t, "Hugging Face", data.Words,
			kit.PlainBtn("local-hub-clear", "Clear", t.FGSecondary, false, func() {
				searchSeqRef.Current.Add(1)
				updateData(func(d *hubData) { *d = hubData{Rev: d.Rev} })
			}), rows...))
	}

	if repo := data.Repo; repo != nil {
		license := data.License
		if license == "" {
			license = data.Files.GetLicense()
		}
		sub := ""
		if license != "" {
			sub = "License: " + license
		}
		var body []element.Node
		if repo.GetGated() {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, "Accept the license on huggingface.co before downloading"))
		}
		for i, b := range data.Files.GetBuilds() {
			build := b
			dot := t.Success
			if !build.GetFits() {
				dot = t.Danger
			}
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			body = append(body, kit.DotListRow(t, dot, build.GetQuant(), kit.FormatBytes(build.GetSize()), build.GetFit(),
				kit.SecondaryBtn(fmt.Sprintf("local-hub-dl-%d", i), "Download", style.ToneAuto, func() { download(repo.GetId(), build.GetPaths()) })))
		}
		switch {
		case data.FilesErr != "":
			body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.FilesErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		case data.FilesLoading:
			body = append(body, kit.LoadingRow(t, "Loading builds..."))
		case len(data.Files.GetBuilds()) == 0:
			body = append(body, component.Text("No GGUF builds in this repository", style.Style{FG: t.FGSecondary}))
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "local-hub-dialog",
			Title:    repo.GetId(),
			Subtitle: sub,
			MaxWidth: 76,
			OnClose:  closeRepo,
			Actions:  []element.Node{kit.SecondaryBtn("local-hub-close", "Close", style.ToneAuto, closeRepo)},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

// modelsLlamaProvider finds the configured llamacpp provider that supports Load/Unload, if any.
func modelsLlamaProvider(data modelsData) string {
	for _, pr := range data.Providers.GetProviders() {
		if pr.GetLoads() && pr.GetSpec() == "llamacpp" && !pr.GetDisabled() {
			return pr.GetName()
		}
	}
	return ""
}

// localModelOptions lists the extra actions of a downloaded model.
func localModelOptions(p ModelsViewProps, data modelsData, mdl *llamacppv1.Model, reload func()) ([]kit.SplitOption, bool) {
	svcs := p.Runtime.Services()
	if svcs == nil || svcs.LocalModels == nil || svcs.Providers == nil {
		return nil, false
	}
	mid := mdl.GetId()
	run := func(fn func(context.Context) (string, error)) func() {
		return func() {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
				defer cancel()
				said, err := fn(bg)
				if err != nil {
					said = rt.DescribeError(err).Message
				}
				if said != "" && p.OnNotice != nil {
					p.OnNotice(said)
				}
			}()
		}
	}

	var opts []kit.SplitOption
	if data.Local.GetPrimary() != mid {
		opts = append(opts, kit.SplitOption{ID: "default", Label: "Set as default", Run: run(func(bg context.Context) (string, error) {
			resp, err := svcs.LocalModels.Choose(bg, &llamacppv1.ModelRequest{Model: mid})
			if err == nil {
				p.Runtime.RefreshProviders()
				reload()
			}
			return resp.GetSaid(), err
		})})
	}
	opts = append(opts, kit.SplitOption{ID: "verify", Label: "Verify files", Run: run(func(bg context.Context) (string, error) {
		resp, err := svcs.LocalModels.Check(bg, &llamacppv1.ModelRequest{Model: mid})
		return "Verifying " + resp.GetJob().GetTitle(), err
	})})
	pname := modelsLlamaProvider(data)
	hasLoader := pname != ""
	if hasLoader {
		loaded := false
		for _, l := range data.Local.GetLoaded() {
			loaded = loaded || l.GetId() == mid
		}
		if loaded {
			opts = append(opts, kit.SplitOption{ID: "unload", Label: "Unload", Run: run(func(bg context.Context) (string, error) {
				resp, err := svcs.Providers.Unload(bg, &providerv1.UnloadRequest{Provider: pname, Model: mid})
				return resp.GetSaid(), err
			})})
		} else {
			opts = append(opts, kit.SplitOption{ID: "load", Label: "Load", Run: run(func(bg context.Context) (string, error) {
				_, err := svcs.Providers.Load(bg, &providerv1.LoadRequest{Provider: pname, Model: mid})
				return "Loading " + mid, err
			})})
		}
	}
	return opts, hasLoader
}
