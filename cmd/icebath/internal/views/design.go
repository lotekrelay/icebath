package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	designv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/design/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/design/v1/designv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// designView shows the design skill packs, the engine their checks run with, where lint runs, and how the checks went.
func designView() View {
	return View{
		Target: "design", Title: "Design skills", About: "Design skill packs, the engine their checks run with, and where lint runs",
		Group: GroupExtend, Words: "design packs engine lint checks interface theme",
		Render: func(open Open) m.Node { return designPage(open) },
	}
}

// The kinds of row the design view lists.
const (
	designPack   = "pack"
	designEngine = "engine"
	designLint   = "lint"
	designChecks = "checks"
)

// designItem is one row in the design view: a pack, the engine, the lint, or the checks.
type designItem struct {
	kind string
	pack *designv1.Pack
}

// designKey returns what tells a design view row from the others.
func designKey(item designItem) string {
	if item.kind == designPack {
		return designPack + ":" + item.pack.GetName()
	}
	return item.kind
}

// designParse reads what /design was given, and returns the profile to act in and the key to choose.
func designParse(argument string) (profile, choose string) {
	words := strings.Fields(argument)
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) == 0 {
		return profile, ""
	}
	switch verb := strings.ToLower(words[0]); verb {
	case "", "status":
		return profile, ""
	case "on", "off":
		if len(words) > 1 {
			return profile, designPack + ":" + strings.ToLower(words[1])
		}
		return profile, ""
	case designEngine, designLint, designChecks:
		return profile, verb
	case "hallmark-install", "hallmark-install-hook":
		return profile, designLint
	default:
		return profile, designPack + ":" + verb
	}
}

// designSources words where the engine was found, by the source the server names.
func designSources(w *lang.Language, source string) string {
	switch source {
	case "named":
		return w.T("Set in the settings")
	case "bundled":
		return w.T("It comes with the skill")
	case "home":
		return w.T("It is installed in your home folder")
	case "cached":
		return w.T("A checked download kept from before")
	case "path":
		return w.T("It was found on the PATH")
	case "downloaded":
		return w.T("Downloaded and checked just now")
	}
	return source
}

// designOutcome returns the tone that shows a check outcome.
func designOutcome(outcome string) core.Tone {
	switch outcome {
	case "clean":
		return core.ToneGood
	case "found", "held":
		return core.ToneWarn
	case "failed":
		return core.ToneError
	}
	return core.ToneInfo
}

// designPage draws the design packs with the engine, the lint and the checks under them, and turns packs on and off, installs the
// engine and sets where lint runs.
var designPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	profile, choose := designParse(open.Argument)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*designv1.StatusResponse, error) {
		return designv1connect.NewDesignServiceClient(conn).Status(ctx, &designv1.StatusRequest{Profile: profile})
	}, nil, profile)
	held := status.Value
	client := func(conn core.Conn) designv1connect.DesignServiceClient {
		return designv1connect.NewDesignServiceClient(conn)
	}

	items := make([]designItem, 0, len(held.GetPacks())+3)
	on := 0
	for _, pack := range held.GetPacks() {
		items = append(items, designItem{kind: designPack, pack: pack})
		if pack.GetOn() {
			on++
		}
	}
	if status.Ready {
		items = append(items, designItem{kind: designEngine}, designItem{kind: designLint}, designItem{kind: designChecks})
	}
	tallies := func(prefix string) []m.Node {
		var nodes []m.Node
		for _, tally := range held.GetTallies() {
			if prefix == "" || strings.HasPrefix(tally.GetCheck(), prefix) {
				nodes = append(nodes, kit.Items(th, designOutcome(tally.GetOutcome()), cmp.Or(tally.GetSaid(), tally.GetCheck()+" "+tally.GetOutcome())))
			}
		}
		return nodes
	}
	engine := func(install bool) {
		title := w.T("Check the engine")
		if install {
			title = w.T("Install the engine")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: title, Close: close, Done: status.Reload,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					answer, err := client(conn).Engine(ctx, &designv1.EngineRequest{Profile: profile, Install: install, RequestId: uuid.NewString()})
					if err != nil {
						return "", err
					}
					found := answer.GetEngine()
					for _, passed := range found.GetPassed() {
						tell(passed)
					}
					if found.GetError() != "" {
						return "", errors.New(found.GetError())
					}
					return strings.TrimSpace(w.T("The engine is %s.", kit.Tilde(found.GetProgram())) + " " + designVersion(w, found)), nil
				}})
		})
	}
	install := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Install the lint pack"), Action: w.T("Install"), Close: close,
				About: w.T("The pack's themes and references are checked first, then the pack is turned on for this profile. Node is installed when the pack's scripts need it."),
				Fields: []kit.Field{
					{Key: "dry", Kind: kit.FieldToggle, Value: "false", Label: w.T("Only check, and change nothing")},
					{Key: "force", Kind: kit.FieldToggle, Value: "false", Label: w.T("Turn the pack on even when a check fails")},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					line := "hallmark-install"
					if values["dry"] == "true" {
						line += " --dry-run"
					}
					if values["force"] == "true" {
						line += " --force"
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Task(kit.TaskProps{Title: w.T("Install the lint pack"), Close: close, Done: status.Reload,
							Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
								answer, err := client(conn).Command(ctx, &designv1.CommandRequest{Profile: profile, Line: line, RequestId: uuid.NewString()})
								if err != nil {
									return "", err
								}
								tell(answer.GetSaid())
								return "", nil
							}})
					})
					return nil
				}})
		})
	}
	lint := func(everywhere bool, projects []string) {
		run.Do(w.T("Design"), func(ctx context.Context, conn core.Conn) error {
			_, err := client(conn).Lint(ctx, &designv1.LintRequest{Profile: profile, Everywhere: everywhere, Projects: projects})
			return err
		}, status.Reload)
	}
	edit := func() {
		nav.Ask(func(close func()) m.Node {
			everywhere := "false"
			if held.GetLintEverywhere() {
				everywhere = "true"
			}
			return kit.Form(kit.FormProps{Title: w.T("Where lint runs"), Action: w.T("Save"), Close: close,
				About: w.T("Lint checks the pages and styles the agent writes against the design rules, and reports what it finds without blocking the edit."),
				Fields: []kit.Field{
					{Key: "everywhere", Kind: kit.FieldToggle, Value: everywhere, Label: w.T("Lint in every project")},
					{Key: "projects", Kind: kit.FieldLong, Value: strings.Join(held.GetLintProjects(), "\n"), Label: w.T("Projects"),
						Help: w.T("One project folder in each line. This window works in %s.", kit.Tilde(app.Folder))},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					var projects []string
					for _, line := range strings.Split(values["projects"], "\n") {
						if folder := strings.TrimSpace(line); folder != "" && !slices.Contains(projects, folder) {
							projects = append(projects, folder)
						}
					}
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*designv1.LintResponse, error) {
						return client(conn).Lint(ctx, &designv1.LintRequest{Profile: profile, Everywhere: values["everywhere"] == "true", Projects: projects})
					})
					if err == nil {
						status.Reload()
					}
					return err
				}})
		})
	}

	return kit.Browse(kit.BrowseProps[designItem]{
		Page: kit.PageProps{Title: w.T("Design skills"), Close: open.Close, Busy: run.Busy || status.Loading && status.Ready,
			Note: w.T("%d of %d packs on", on, len(held.GetPacks())),
			Actions: []kit.Action{
				{Key: "R", Title: w.T("refresh"), Run: status.Reload},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("skills.design") }},
			}},
		ID: "design", Items: items, Choose: choose,
		Empty: kit.EmptyProps{Loading: !status.Ready && status.Problem == "", Problem: status.Problem, Title: w.T("No design packs"),
			About: w.T("Design packs are skills that help the agent design, critique and polish interfaces.")},
		Row: func(item designItem) kit.Row {
			group := w.T("Engine, lint and checks")
			switch item.kind {
			case designPack:
				pack := item.pack
				return kit.Row{Key: designKey(item), Title: cmp.Or(pack.GetTitle(), pack.GetName()), Note: kit.OneLine(pack.GetAbout()),
					Badge: pack.GetVersion(), Tone: core.ToneGood, Plain: !pack.GetOn(), Dim: !pack.GetOn(), Group: w.T("Packs"),
					Find: pack.GetName() + " " + strings.Join(pack.GetSkills(), " ")}
			case designEngine:
				found := held.GetEngine()
				row := kit.Row{Key: designKey(item), Title: w.T("Engine"), Note: kit.Tilde(found.GetProgram()), Badge: found.GetVersion(),
					Tone: core.ToneGood, Group: group}
				switch {
				case found.GetProgram() == "":
					row.Tone, row.Note = core.ToneWarn, w.T("not installed")
				case found.GetError() != "":
					row.Tone, row.Note = core.ToneError, kit.OneLine(found.GetError())
				}
				return row
			case designLint:
				row := kit.Row{Key: designKey(item), Title: w.T("Lint"), Tone: core.ToneGood, Group: group}
				switch {
				case held.GetLintEverywhere():
					row.Note = w.T("every project")
				case len(held.GetLintProjects()) > 0:
					row.Note = w.N(len(held.GetLintProjects()), "%d project", "%d projects", len(held.GetLintProjects()))
				default:
					row.Note, row.Plain, row.Dim = w.T("off"), true, true
				}
				return row
			}
			row := kit.Row{Key: designKey(item), Title: w.T("Checks"), Note: w.T("off"), Plain: true, Dim: true, Group: group}
			if held.GetChecks() {
				row.Note, row.Tone, row.Plain, row.Dim = w.N(len(held.GetTallies()), "on, %d result", "on, %d results", len(held.GetTallies())),
					core.ToneGood, false, false
			}
			return row
		},
		Detail: func(item designItem) m.Node {
			var nodes []m.Node
			switch item.kind {
			case designPack:
				pack := item.pack
				var commands []string
				for _, skill := range pack.GetSkills() {
					commands = append(commands, "/"+skill)
				}
				nodes = append(nodes,
					kit.Heading(th, cmp.Or(pack.GetTitle(), pack.GetName()), pack.GetAbout()),
					kit.Facts([]kit.Fact{
						{Name: w.T("State"), Value: w.OnOff(pack.GetOn()), Tone: designOn(pack.GetOn())},
						{Name: w.T("Name"), Value: pack.GetName(), Code: true},
						{Name: w.T("Version"), Value: pack.GetVersion()},
						{Name: w.T("Author"), Value: pack.GetAuthor()},
						{Name: w.T("License"), Value: pack.GetLicense()},
						{Name: w.T("Website"), Value: pack.GetHomepage(), Code: true},
					}),
					kit.Part(th, w.T("Commands"), kit.Items(th, core.ToneInfo, commands...)),
					kit.Part(th, w.T("Check results"), tallies(pack.GetName()+"_")...))
			case designEngine:
				found := held.GetEngine()
				// An engine that is not installed yet needs the user to install it, which is not a failure.
				problemTone := core.ToneError
				if found.GetProgram() == "" {
					problemTone = core.ToneWarn
				}
				nodes = append(nodes,
					kit.Heading(th, w.T("Engine"), w.T("The program the design checks run with, on the files the agent writes.")),
					kit.Facts([]kit.Fact{
						{Name: w.T("Program"), Value: kit.Tilde(found.GetProgram()), Code: true},
						{Name: w.T("Version"), Value: found.GetVersion()},
						{Name: w.T("Found"), Value: designSources(w, found.GetSource())},
						{Name: w.As("version", "Pinned"), Value: found.GetPinned()},
						{Name: w.As("noun", "Download"), Value: found.GetAsset(), Code: true},
						{Name: w.T("Kept in"), Value: kit.Tilde(found.GetCache()), Code: true},
						{Name: w.T("Problem"), Value: found.GetError(), Tone: problemTone},
					}),
					kit.Part(th, w.T("Passed over"), kit.Items(th, core.ToneWarn, found.GetPassed()...)))
			case designLint:
				where := w.T("In the projects listed below")
				if held.GetLintEverywhere() {
					where = w.T("In every project")
				}
				node := kit.Tilde(held.GetNode())
				nodeTone := core.ToneInfo
				if node == "" {
					node, nodeTone = w.T("Not installed. Installing the lint pack installs it."), core.ToneWarn
				}
				nodes = append(nodes,
					kit.Heading(th, w.T("Lint"), w.T("Lint checks the pages and styles the agent writes against the design rules, and reports what it finds without blocking the edit.")),
					kit.Facts([]kit.Fact{
						{Name: w.As("verb", "Runs"), Value: where},
						{Name: w.T("Node"), Value: node, Tone: nodeTone, Code: held.GetNode() != ""},
					}),
					kit.Part(th, w.T("Projects"), kit.Items(th, core.ToneGood, held.GetLintProjects()...)))
			default:
				nodes = append(nodes,
					kit.Heading(th, w.T("Checks"), w.T("Design checks run on the files the agent writes, and before a reply ends.")),
					kit.Facts([]kit.Fact{
						{Name: w.T("State"), Value: w.OnOff(held.GetChecks()), Tone: designOn(held.GetChecks())},
						{Name: w.T("Packs folder"), Value: kit.Tilde(held.GetFolder()), Code: true},
						{Name: w.T("Node"), Value: kit.Tilde(held.GetNode()), Code: true},
					}),
					kit.Part(th, w.T("Results"), tallies("")...),
					kit.Part(th, w.T("Set by the environment"), kit.Items(th, core.ToneWarn, held.GetOverrides()...)))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(item designItem) []kit.Action {
			switch item.kind {
			case designPack:
				pack := item.pack
				name, lit := pack.GetName(), pack.GetOn()
				turn := kit.Action{Key: "space", Title: w.T("turn on"), Main: true}
				if lit {
					turn.Title = w.T("turn off")
				}
				turn.Run = func() {
					run.Do(w.T("Design"), func(ctx context.Context, conn core.Conn) error {
						_, err := client(conn).Pack(ctx, &designv1.PackRequest{Profile: profile, Name: name, On: !lit})
						return err
					}, status.Reload)
				}
				acts := []kit.Action{turn}
				if home := pack.GetHomepage(); home != "" {
					acts = append(acts, kit.Action{Key: "o", Title: w.T("website"), Run: func() { nav.Link(home) }})
				}
				return acts
			case designEngine:
				program := held.GetEngine().GetProgram()
				acts := []kit.Action{
					{Key: "i", Title: w.T("install"), Main: program == "", Run: func() { engine(true) }},
					{Key: "t", Title: w.T("check"), Main: program != "", Run: func() { engine(false) }},
					{Key: "e", Title: w.T("edit setting"), Run: func() { nav.Setting("skills.design.impeccable_engine") }},
				}
				if program != "" {
					acts = append(acts, kit.Action{Key: "c", Title: w.T("copy path"), Run: func() {
						clip.Copy(program)
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Design"), Text: w.T("Copied the engine's path."), Key: "design-copy"})
					}})
				}
				return acts
			case designLint:
				projects := held.GetLintProjects()
				here := kit.Action{Key: "space", Title: w.T("lint here"), Off: off(app.Folder == "", w.T("This window works in no folder."))}
				if slices.Contains(projects, app.Folder) {
					here.Title = w.T("stop linting here")
					here.Run = func() {
						lint(held.GetLintEverywhere(), slices.DeleteFunc(slices.Clone(projects), func(folder string) bool { return folder == app.Folder }))
					}
				} else {
					here.Run = func() { lint(held.GetLintEverywhere(), append(slices.Clone(projects), app.Folder)) }
				}
				return []kit.Action{
					{Key: "e", Title: w.T("edit"), Main: true, Run: edit},
					here,
					{Key: "i", Title: w.T("install the lint pack"), Run: install},
				}
			}
			return []kit.Action{{Key: "e", Title: w.T("edit setting"), Main: true, Run: func() { nav.Setting("skills.design.impeccable_hooks") }}}
		},
	})
})

// designOn returns the tone for a state that is on or off.
func designOn(on bool) core.Tone {
	if on {
		return core.ToneGood
	}
	return core.ToneInfo
}

// designVersion words the engine's version and the version its skill pins.
func designVersion(w *lang.Language, found *designv1.Engine) string {
	switch {
	case found.GetVersion() != "" && found.GetPinned() != "":
		return w.T("It reports version %s, and the skill pins %s.", found.GetVersion(), found.GetPinned())
	case found.GetVersion() != "":
		return w.T("It reports version %s.", found.GetVersion())
	}
	return ""
}
