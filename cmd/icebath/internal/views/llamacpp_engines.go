package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	packagesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	llamacppv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// llamacppAuto is the value of llamacpp.backend that lets icebath pick the best engine that runs.
const llamacppAuto = "auto"

// llamacppEngine is one row in the engine list: Automatic, or one engine on the ladder.
type llamacppEngine struct {
	// rung is the engine, nil for Automatic
	rung *llamacppv1.Rung
}

// llamacppEngines lists the engines that can run models on this computer, best first, and picks, installs, updates, removes and
// retries them.
var llamacppEngines = m.Component(func(c *m.Ctx, p llamacppProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	o := p.overview
	auto := o.GetChoice() == "" || strings.EqualFold(o.GetChoice(), llamacppAuto)
	var items []llamacppEngine
	if o != nil {
		items = append(items, llamacppEngine{})
		ladder := slices.Clone(o.GetLadder())
		slices.SortStableFunc(ladder, func(a, b *llamacppv1.Rung) int { return cmp.Compare(llamacppOut(a), llamacppOut(b)) })
		for _, rung := range ladder {
			items = append(items, llamacppEngine{rung: rung})
		}
	}
	problem := ""
	if o == nil {
		problem = p.problem
	}
	choose := func(backend string) {
		run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
			said, err := llamacppSet(ctx, conn, llamacppBackend, backend)
			llamacppSaid(app, said)
			return err
		})
	}
	installBest := func() { llamacppInstall(run, nav, w, o) }

	return kit.Browse(kit.BrowseProps[llamacppEngine]{
		Page:   p.frame(w, nav, run.Busy),
		ID:     "llamacpp-engines",
		Items:  items,
		Choose: cmp.Or(p.opening.choose, o.GetEngine()),
		Empty:  kit.EmptyProps{Loading: o == nil && problem == "", Problem: problem, Title: w.T("No engines")},
		Row: func(item llamacppEngine) kit.Row {
			// A mark says something: green for what is chosen or installed, and red for a failure. Other rows go without a mark.
			if item.rung == nil {
				row := kit.Row{Key: llamacppAuto, Title: w.T("Automatic"), Note: w.T("the best engine that runs here"), Plain: !auto}
				if auto {
					row.Badge, row.Tone = w.T("chosen"), core.ToneGood
				}
				return row
			}
			rung := item.rung
			row := kit.Row{Key: rung.GetBackend(), Title: kit.OneLine(cmp.Or(rung.GetTitle(), rung.GetBackend())), Note: kit.OneLine(rung.GetAbout()),
				Find: rung.GetBackend() + " " + rung.GetPackage() + " " + rung.GetWhy(), Group: w.T("Runs here")}
			switch {
			case rung.GetFailed() != "":
				row.Tone = core.ToneError
			case rung.GetOut():
				row.Plain, row.Dim, row.Group = true, true, w.T("Cannot run here")
			case rung.GetInstalled() != "":
				row.Tone = core.ToneGood
			default:
				row.Plain = true
			}
			switch {
			case rung.GetBackend() == o.GetEngine():
				row.Badge = w.T("in use")
			case !auto && strings.EqualFold(rung.GetBackend(), o.GetChoice()):
				row.Badge = w.T("chosen")
			case rung.GetFailed() != "":
				row.Badge = w.T("failed")
			case rung.GetInstalled() != "":
				row.Badge = rung.GetInstalled()
			}
			return row
		},
		Detail: func(item llamacppEngine) m.Node {
			if item.rung == nil {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, w.T("Automatic"), w.T("icebath starts the server on the best engine that is installed and runs here.")),
					kit.Facts([]kit.Fact{
						{Name: w.T("Chosen"), Value: llamacppYes(w, auto)},
						{Name: w.T("In use"), Value: strings.TrimSpace(o.GetEngine() + " " + o.GetEngineVersion()), Code: true},
					}),
				)
			}
			rung := item.rung
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(rung.GetTitle(), rung.GetBackend())), rung.GetAbout()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Last failure"), Value: rung.GetFailed(), Tone: core.ToneError},
					{Name: w.T("On this computer"), Value: rung.GetWhy(), Tone: llamacppToneIf(rung.GetOut(), core.ToneWarn)},
					{Name: w.T("Installed"), Value: rung.GetInstalled()},
					{Name: w.T("In use"), Value: llamacppYes(w, rung.GetBackend() == o.GetEngine())},
					{Name: w.T("Chosen"), Value: llamacppYes(w, !auto && strings.EqualFold(rung.GetBackend(), o.GetChoice()))},
					{Name: w.T("Engine"), Value: rung.GetBackend(), Code: true},
					{Name: w.T("Program"), Value: rung.GetPackage(), Code: true},
				}),
			)
		},
		Actions: func(item llamacppEngine) []kit.Action {
			if item.rung == nil {
				return []kit.Action{
					{Key: "enter", Title: w.T("use"), Main: true, Off: off(auto, w.T("icebath already picks the engine.")), Run: func() { choose(llamacppAuto) }},
					{Key: "i", Title: w.T("install best"), Run: installBest},
				}
			}
			rung := item.rung
			backend, pkg := rung.GetBackend(), rung.GetPackage()
			title := kit.OneLine(cmp.Or(rung.GetTitle(), backend))
			unpackaged := off(pkg == "", w.T("No icebath program installs this engine."))
			out := off(rung.GetOut(), cmp.Or(rung.GetWhy(), w.T("This engine cannot run on this computer.")))
			installed := rung.GetInstalled() != ""
			acts := []kit.Action{
				{Key: "enter", Title: w.T("use"), Main: true, Run: func() { choose(backend) },
					Off: cmp.Or(out, off(!auto && strings.EqualFold(backend, o.GetChoice()), w.T("This engine is chosen already.")))},
			}
			// An engine's actions follow its state: an engine that is not installed installs, and an installed engine updates and goes.
			if !installed {
				acts = append(acts, kit.Action{Key: "i", Title: w.T("install"), Off: cmp.Or(out, unpackaged), Run: func() {
					llamacppAsk(nav, w.T("Install %s?", title), pkg,
						w.T("icebath downloads this llama.cpp engine and installs it for the profile. It can take a few minutes."), w.T("Install"), func() {
							llamacppPackageTask(nav, w, w.T("Install %s", title), func(ctx context.Context, packages llamacppPackages) (llamacppEvents, error) {
								return packages.Install(ctx, &packagesv1.InstallRequest{Names: []string{pkg}})
							})
						})
				}})
			}
			if rung.GetFailed() != "" {
				acts = append(acts, kit.Action{Key: "t", Title: w.T("try again"), Run: func() {
					run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
						answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Retry(ctx, &llamacppv1.RetryRequest{Backend: backend})
						llamacppSaid(app, answer.GetSaid())
						return err
					})
				}})
			}
			if installed {
				acts = append(acts, kit.Action{Key: "u", Title: w.T("update"), Off: unpackaged, Run: func() {
					llamacppAsk(nav, w.T("Update %s?", title), w.T("%s, version %s", pkg, rung.GetInstalled()),
						w.T("icebath downloads the newest build of this engine and installs it instead of this one. The server restarts on it the next time it starts."),
						w.T("Update"), func() {
							llamacppPackageTask(nav, w, w.T("Update %s", title), func(ctx context.Context, packages llamacppPackages) (llamacppEvents, error) {
								return packages.Update(ctx, &packagesv1.UpdateRequest{Names: []string{pkg}})
							})
						})
				}})
			}
			if pkg != "" {
				acts = append(acts, kit.Action{Key: "o", Title: w.T("program"), Run: func() { nav.Open("programs", pkg) }})
			}
			if installed {
				acts = append(acts, kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Off: unpackaged, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", title), Detail: pkg, Danger: true, Action: w.T("Remove"), Close: close,
							About: w.T("Its program files are deleted from the host unless another profile uses them. The models stay."),
							Run: func(context.Context) error {
								llamacppPackageTask(nav, w, w.T("Remove %s", title), func(ctx context.Context, packages llamacppPackages) (llamacppEvents, error) {
									return packages.Remove(ctx, &packagesv1.RemoveRequest{Names: []string{pkg}})
								})
								return nil
							}})
					})
				}})
			}
			return acts
		},
	})
})

// llamacppOut orders the engines that run here before the ones that cannot.
func llamacppOut(rung *llamacppv1.Rung) int {
	if rung.GetOut() {
		return 1
	}
	return 0
}

// llamacppYes returns the word yes when holds is set, and nothing otherwise.
func llamacppYes(w *lang.Language, holds bool) string {
	if holds {
		return w.T("yes")
	}
	return ""
}

// llamacppPackages calls the service that installs the programs icebath runs.
type llamacppPackages = packagesv1connect.PackageServiceClient

// llamacppPackageTask runs a package operation that open starts, and shows each line it tells in a task dialog.
func llamacppPackageTask(nav kit.Nav, w *lang.Language, title string,
	open func(ctx context.Context, packages llamacppPackages) (llamacppEvents, error)) {
	nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: title, Close: close, Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
			stream, err := open(ctx, packagesv1connect.NewPackageServiceClient(conn))
			return llamacppDrain(w, stream, err, tell)
		}})
	})
}

// llamacppServers lists the other llama.cpp servers that run on the host, with the models they serve, and adds them to
// the profile as providers.
var llamacppServers = m.Component(func(c *m.Ctx, p llamacppProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*llamacppv1.ServersResponse, error) {
		return llamacppv1connect.NewLocalModelsServiceClient(conn).Servers(ctx, &llamacppv1.ServersRequest{})
	}, nil)
	look := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Look on another port"), Action: w.T("Add"), Close: close,
				About: w.T("icebath also checks this port on the host for a llama.cpp server."),
				Submit: func(ctx context.Context, typed string) error {
					port, err := strconv.Atoi(strings.TrimSpace(typed))
					if err != nil || port < 1 || port > 65535 {
						return errors.New(w.T("Type a port number from 1 to 65535."))
					}
					said, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
						return llamacppWatchPort(ctx, conn, port)
					})
					if err == nil {
						llamacppSaid(app, said)
						listed.Reload()
					}
					return err
				}})
		})
	}
	page := p.frame(w, nav, run.Busy || (listed.Loading && listed.Ready),
		kit.Action{Key: "n", Title: w.T("another port"), Run: look},
		kit.Action{Key: "R", Title: w.T("refresh"), Run: listed.Reload},
	)
	return kit.Browse(kit.BrowseProps[*llamacppv1.Other]{
		Page:   page,
		ID:     "llamacpp-servers",
		Items:  listed.Value.GetServers(),
		Choose: p.opening.choose,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No other llama.cpp servers"),
			About: w.T("A llama.cpp server you run yourself on the host shows here, and you can add it as a provider. " +
				"icebath looks on the usual port of llama-server and on the ports you add."),
			Action: &kit.Action{Title: w.T("Look on another port"), Run: look}},
		Row: func(server *llamacppv1.Other) kit.Row {
			row := kit.Row{Key: strconv.Itoa(int(server.GetPort())), Title: kit.OneLine(cmp.Or(server.GetAddress(), strconv.Itoa(int(server.GetPort())))),
				Note: w.N(len(server.GetModels()), "%d model", "%d models", len(server.GetModels())), Find: strings.Join(server.GetModels(), " ")}
			switch {
			case server.GetProvider() != "":
				row.Tone, row.Badge = core.ToneGood, w.T("added")
			case server.GetKeyed():
				row.Tone, row.Badge = core.ToneWarn, w.T("needs a key")
			}
			return row
		},
		Detail: func(server *llamacppv1.Other) m.Node {
			keyed := ""
			if server.GetKeyed() {
				keyed = w.T("The server needs an API key, so its models cannot be listed.")
			}
			nodes := []m.Node{
				kit.Heading(th, kit.OneLine(server.GetAddress()), server.GetKind()),
				kit.Facts([]kit.Fact{
					{Name: w.As("credential", "Key"), Value: keyed, Tone: core.ToneWarn},
					{Name: w.T("Provider"), Value: server.GetProvider(), Code: true},
					{Name: w.T("Address"), Value: server.GetAddress(), Code: true},
					{Name: w.T("Port"), Value: w.Number(server.GetPort())},
				}),
			}
			if part := kit.Part(th, w.T("In memory"), kit.Items(th, core.ToneGood, server.GetLoaded()...)); part != nil {
				nodes = append(nodes, part)
			}
			if part := kit.Part(th, w.T("Models"), kit.Items(th, core.ToneInfo, server.GetModels()...)); part != nil {
				nodes = append(nodes, part)
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(server *llamacppv1.Other) []kit.Action {
			port, provider := server.GetPort(), server.GetProvider()
			return []kit.Action{
				{Key: "enter", Title: w.T("add as provider"), Main: true,
					Off: off(provider != "", w.T("The profile has this server already, as the provider %s.", provider)), Run: func() {
						run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
							answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).AddServer(ctx, &llamacppv1.AddServerRequest{Port: port,
								RequestId: uuid.NewString()})
							llamacppSaid(app, answer.GetSaid())
							return err
						}, listed.Reload)
					}},
				{Key: "o", Title: w.T("provider"), Off: off(provider == "", w.T("The profile does not have this server yet.")),
					Run: func() { nav.Open("providers", provider) }},
				{Key: "c", Title: w.T("copy address"), Run: func() {
					clip.Copy(server.GetAddress())
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: w.T("Copied %s.", server.GetAddress())})
				}},
			}
		},
	})
})

// llamacppWatchPort adds port to the ports icebath looks for other llama.cpp servers on, and returns what the server said about the
// change. A port it looks on already changes nothing.
func llamacppWatchPort(ctx context.Context, conn core.Conn, port int) (string, error) {
	held, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: llamacppDetectPorts})
	if err != nil {
		return "", err
	}
	ports := []any{}
	for _, item := range icebath.ValueList(held.GetSetting().GetValue()) {
		number, err := strconv.Atoi(strings.TrimSpace(item))
		switch {
		case err != nil:
			if item != "" {
				ports = append(ports, item)
			}
		case number == port:
			return "", nil
		default:
			ports = append(ports, number)
		}
	}
	return llamacppSet(ctx, conn, llamacppDetectPorts, append(ports, port))
}
