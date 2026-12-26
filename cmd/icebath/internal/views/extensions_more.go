package views

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	extensionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/extensions/v1"
	logsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// extensionsOffered is the catalog the view lists: its entries, its removed entries, and whether each picked entry's program is on
// the host.
type extensionsOffered struct {
	// answer is the catalog the server sent
	answer *extensionsv1.CatalogResponse
	// presence is the program presence the server reports for each entry picked for first-time users, by entry name
	presence map[string]*extensionsv1.Presence
}

// extensionsOffer is one catalog row: an entry, or a removed entry.
type extensionsOffer struct {
	// entry is the entry, and nil means a removed entry
	entry *extensionsv1.Entry
	// removed is the removed entry, and nil means a listed entry
	removed *extensionsv1.Removed
}

// extensionsCatalogTab lists the catalog by category with each entry's additions and needs and whether its program is on the server's
// computer, and installs the entry the user picks.
var extensionsCatalogTab = m.Component(func(c *m.Ctx, p extensionsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	d := p.do
	fresh, setFresh := m.UseState(c, 0)
	chosen, setChosen := m.UseState(c, "")
	offered := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (extensionsOffered, error) {
		service := d.service(conn)
		answer, err := service.Catalog(ctx, &extensionsv1.CatalogRequest{Profile: d.profile, Fresh: fresh > 0})
		if err != nil {
			return extensionsOffered{}, err
		}
		held := extensionsOffered{answer: answer, presence: map[string]*extensionsv1.Presence{}}
		if picked, err := service.Onboarding(ctx, &extensionsv1.OnboardingRequest{Profile: d.profile}); err == nil {
			for _, presence := range picked.GetEntries() {
				held.presence[presence.GetName()] = presence
			}
		}
		return held, nil
	}, []string{"extensions"}, fresh, p.turn)
	present := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*extensionsv1.Presence, error) {
		if chosen == "" || offered.Value.presence[chosen] != nil {
			return nil, nil
		}
		answer, err := d.service(conn).Presence(ctx, &extensionsv1.PresenceRequest{Profile: d.profile, Names: []string{chosen}})
		if err != nil || len(answer.GetEntries()) == 0 {
			return nil, err
		}
		return answer.GetEntries()[0], nil
	}, nil, chosen)

	answer := offered.Value.answer
	items := make([]extensionsOffer, 0, len(answer.GetEntries())+len(answer.GetRemoved()))
	for _, entry := range answer.GetEntries() {
		items = append(items, extensionsOffer{entry: entry})
	}
	for _, removed := range answer.GetRemoved() {
		items = append(items, extensionsOffer{removed: removed})
	}
	page := p.frame
	page.Busy = page.Busy || (offered.Loading && offered.Ready)
	page.Note = cmp.Or(answer.GetError(), w.N(len(answer.GetEntries()), "%d extension offered", "%d extensions offered", len(answer.GetEntries())))
	page.Actions = []kit.Action{
		{Key: "i", Title: w.T("install from elsewhere"), Run: d.chooser},
		{Key: "R", Title: w.T("refresh"), Run: func() { setFresh(fresh + 1) }},
	}
	problem := offered.Problem
	if problem == "" && offered.Ready && len(items) == 0 {
		problem = answer.GetError()
	}
	return kit.Browse(kit.BrowseProps[extensionsOffer]{
		Page:   page,
		ID:     "extensions-catalog",
		Items:  items,
		Choose: "entry:" + p.choose,
		Chosen: func(o extensionsOffer) { setChosen(o.entry.GetName()) },
		Empty: kit.EmptyProps{Loading: !offered.Ready && offered.Problem == "", Problem: problem, Title: w.T("The catalog lists nothing"),
			About:  w.T("This profile's catalog does not offer an extension right now. An extension still installs from an address, a folder or a pack."),
			Action: &kit.Action{Title: w.T("Install from elsewhere"), Run: d.chooser}},
		Row: func(o extensionsOffer) kit.Row {
			if o.removed != nil {
				return kit.Row{Key: "removed:" + o.removed.GetName(), Title: o.removed.GetName(), Note: o.removed.GetReason(), Tone: core.ToneWarn,
					Dim: true, Group: w.T("Removed from the catalog")}
			}
			e := o.entry
			row := kit.Row{Key: "entry:" + e.GetName(), Title: cmp.Or(e.GetTitle(), e.GetName()), Note: kit.OneLine(e.GetDescription()),
				Group: e.GetCategory(), Plain: true, Badge: e.GetTier(),
				Find: e.GetName() + " " + strings.Join(e.GetTags(), " ") + " " + strings.Join(e.GetTools(), " ")}
			switch {
			case e.GetInstalled():
				row.Plain, row.Tone, row.Badge = false, core.ToneGood, w.T("installed")
			case e.GetProblem() != "":
				row.Plain, row.Tone, row.Dim = false, core.ToneError, true
			case e.GetOnboarding():
				row.Badge = w.T("picked")
			}
			return row
		},
		Detail: func(o extensionsOffer) m.Node {
			if o.removed != nil {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, o.removed.GetName(), o.removed.GetReason()),
					kit.Facts([]kit.Fact{{Name: w.T("Removed"), Value: o.removed.GetDate()}}))
			}
			e := o.entry
			presence := offered.Value.presence[e.GetName()]
			if presence == nil && chosen == e.GetName() {
				presence = present.Value
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(e.GetTitle(), e.GetName()), e.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Cannot install"), Value: e.GetProblem(), Tone: core.ToneError},
					{Name: w.T("On the server"), Value: extensionsPresence(w, presence), Tone: extensionsPresenceTone(presence)},
					{Name: w.T("Disclosure"), Value: e.GetDisclosure(), Tone: core.ToneWarn},
					{Name: w.T("Name"), Value: e.GetName(), Code: true},
					{Name: w.T("Category"), Value: e.GetCategory()},
					{Name: w.T("Reviewed as"), Value: e.GetTier()},
					{Name: w.T("Version"), Value: e.GetVersion()},
					{Name: w.T("License"), Value: e.GetLicense()},
					{Name: w.T("Needs"), Value: strings.Join(e.GetNeeds(), ", ")},
					{Name: w.T("Systems"), Value: strings.Join(e.GetPlatforms(), ", ")},
					{Name: w.T("Repository"), Value: e.GetRepo(), Code: true},
					{Name: w.T("Docs"), Value: e.GetDocs(), Code: true},
					{Name: w.T("Tags"), Value: strings.Join(e.GetTags(), ", ")},
				}),
				kit.Part(th, w.T("Tools"), kit.Items(th, core.ToneInfo, e.GetTools()...)),
				kit.Part(th, w.T("Hooks"), kit.Items(th, core.ToneInfo, e.GetHooks()...)),
				kit.Part(th, w.T("Known issues"), kit.Items(th, core.ToneWarn, e.GetIssues()...)),
			)
		},
		Actions: func(o extensionsOffer) []kit.Action {
			if o.removed != nil {
				return nil
			}
			e := o.entry
			link := cmp.Or(e.GetDocs(), e.GetRepo())
			main := kit.Action{Key: "enter", Title: w.T("install"), Main: true, Off: off(e.GetProblem() != "", e.GetProblem()),
				Run: func() { d.inspect(e.GetName()) }}
			if e.GetInstalled() {
				main = kit.Action{Key: "enter", Title: w.T("show"), Main: true, Run: func() { d.show(extensionsInstalled, e.GetName()) }}
			}
			return []kit.Action{main,
				{Key: "o", Title: w.T("docs"), Off: off(link == "", w.T("The catalog does not list a website for it.")), Run: func() { d.nav.Link(link) }},
			}
		},
	})
})

// extensionsPresence says whether the program a catalog extension drives is on the host, and nothing when it is unknown.
func extensionsPresence(w *lang.Language, presence *extensionsv1.Presence) string {
	switch presence.GetState() {
	case "present":
		return w.T("Its program is installed")
	case "missing_app", "app_not_running":
		return cmp.Or(presence.GetSentence(), w.T("Its program is missing"))
	}
	return ""
}

// extensionsPresenceTone returns the tone for a catalog extension's program presence.
func extensionsPresenceTone(presence *extensionsv1.Presence) core.Tone {
	switch presence.GetState() {
	case "present":
		return core.ToneGood
	case "missing_app", "app_not_running":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// extensionsPacksTab lists the profile's installed packs and their parts, and installs, exports and removes packs.
var extensionsPacksTab = m.Component(func(c *m.Ctx, p extensionsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	d := p.do
	packs := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*extensionsv1.PacksResponse, error) {
		return d.service(conn).Packs(ctx, &extensionsv1.PacksRequest{Profile: d.profile})
	}, []string{"extensions"}, p.turn)
	page := p.frame
	page.Busy = page.Busy || (packs.Loading && packs.Ready)
	page.Note = w.N(len(packs.Value.GetPacks()), "%d pack", "%d packs", len(packs.Value.GetPacks()))
	page.Actions = []kit.Action{
		{Key: "i", Title: w.T("install a pack"), Run: d.askPack},
		{Key: "x", Title: w.T("export this profile"), Run: d.exportPack},
		{Key: "s", Title: w.T("settings"), Run: func() { d.nav.Setting("extensions") }},
	}
	return kit.Browse(kit.BrowseProps[*extensionsv1.Pack]{
		Page:   page,
		ID:     "extensions-packs",
		Items:  packs.Value.GetPacks(),
		Choose: p.choose,
		Empty: kit.EmptyProps{Loading: !packs.Ready && packs.Problem == "", Problem: packs.Problem, Title: w.T("No packs installed"),
			About:  w.T("A pack installs several extensions with their settings and skills at once, as a team or a project shares them."),
			Action: &kit.Action{Title: w.T("Install a pack"), Run: d.askPack}},
		Row: func(pack *extensionsv1.Pack) kit.Row {
			row := kit.Row{Key: pack.GetName(), Title: pack.GetName(), Note: strings.TrimSpace(pack.GetVersion() + " " + pack.GetAuthor()), Tone: core.ToneGood}
			if gaps := len(pack.GetGaps()); gaps > 0 {
				row.Tone, row.Badge = core.ToneWarn, w.T("%d missing", gaps)
			}
			return row
		},
		Detail: func(pack *extensionsv1.Pack) m.Node {
			only := append(append([]string(nil), pack.GetOnly()...), pack.GetOnlySkills()...)
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, strings.TrimSpace(pack.GetName()+" "+pack.GetVersion()), pack.GetAuthor()),
				kit.Facts([]kit.Fact{
					{Name: w.T("From"), Value: pack.GetSource(), Code: true},
					{Name: w.T("Installed"), Value: extensionsWhen(w, pack.GetInstalled())},
				}),
				kit.Part(th, w.T("Missing or failed"), kit.Items(th, core.ToneWarn, pack.GetGaps()...)),
				kit.Part(th, w.T("Extensions"), kit.Items(th, core.ToneInfo, pack.GetParts()...)),
				kit.Part(th, w.T("Installed with it"), kit.Items(th, core.ToneGood, pack.GetBrought()...)),
				kit.Part(th, w.T("Skills"), kit.Items(th, core.ToneInfo, pack.GetSkills()...)),
				kit.Part(th, w.T("Settings it set"), kit.Items(th, core.ToneInfo, pack.GetSeeded()...)),
				kit.Part(th, w.T("Only in this pack"), kit.Items(th, core.ToneWarn, only...)),
			)
		},
		Actions: func(pack *extensionsv1.Pack) []kit.Action {
			name := pack.GetName()
			only := append(append([]string(nil), pack.GetOnly()...), pack.GetOnlySkills()...)
			remove := func(take bool) {
				about := w.T("The extensions and skills it installed stay.")
				if take {
					about = w.T("These go with it, as no other pack uses them: %s.", strings.Join(only, ", "))
				}
				d.nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the pack %s?", name), About: about, Action: w.T("Remove"), Danger: true,
						Close: close,
						Run: func(ctx context.Context) error {
							answer, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.RemovePackResponse, error) {
								return d.service(conn).RemovePack(ctx, &extensionsv1.RemovePackRequest{Profile: d.profile, Name: name, Take: take,
									RequestId: uuid.NewString()})
							})
							if err != nil {
								return err
							}
							d.reread()
							d.steps(w.T("The pack %s", name), answer.GetSteps())
							return nil
						}})
				})
			}
			return []kit.Action{
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { remove(false) }},
				{Key: "D", Title: w.T("remove with its parts"), Danger: true,
					Off: off(len(only) == 0, w.T("Every part of this pack is used elsewhere too.")), Run: func() { remove(true) }},
			}
		},
	})
})

// extensionsProjected is one project tab row: a project extension, a skipped project folder, or a decision kept for another project.
type extensionsProjected struct {
	// ext is the project extension, and nil means a skipped folder
	ext *extensionsv1.ProjectExtension
	// refused is the skipped folder, and nil means an extension
	refused *extensionsv1.ProjectRefused
	// other says the extension belongs to another project
	other bool
}

// extensionsProjectTab lists the window's project extensions, its skipped folders, and the decisions for other projects, and
// allows, turns, sets and forgets them.
var extensionsProjectTab = m.Component(func(c *m.Ctx, p extensionsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	d := p.do
	projects := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*extensionsv1.ProjectsResponse, error) {
		return d.service(conn).Projects(ctx, &extensionsv1.ProjectsRequest{Profile: d.profile, Folder: app.Folder})
	}, []string{"extensions", "projects"}, p.turn)
	listed := projects.Value
	var items []extensionsProjected
	for _, ext := range listed.GetExtensions() {
		items = append(items, extensionsProjected{ext: ext})
	}
	for _, refused := range listed.GetRefused() {
		items = append(items, extensionsProjected{refused: refused})
	}
	for _, ext := range listed.GetAgreed() {
		items = append(items, extensionsProjected{ext: ext, other: true})
	}
	page := p.frame
	page.Busy = page.Busy || (projects.Loading && projects.Ready)
	page.Note = kit.Tilde(listed.GetRoot())
	if projects.Ready && !listed.GetOn() {
		page.Note = w.T("Project extensions are off")
	}
	page.Actions = []kit.Action{{Key: "s", Title: w.T("settings"), Run: func() { d.nav.Setting("extensions.projects") }}}
	empty := kit.EmptyProps{Loading: !projects.Ready && projects.Problem == "", Problem: projects.Problem, Title: w.T("No project extensions"),
		About: w.T("A project can bring its own extensions in its folder. They load only after you allow them.")}
	if projects.Ready && !listed.GetOn() {
		empty.Title = w.T("Project extensions are off")
		empty.About = w.T("Turn them on to load the extensions your project folders bring, each after you allow it.")
		empty.Action = &kit.Action{Title: w.T("Turn on project extensions"), Run: func() { d.nav.Setting("extensions.projects") }}
	}
	change := func(call func(ctx context.Context, service extensionsProjects) error) {
		d.run.Do(w.T("Extensions"), func(ctx context.Context, conn core.Conn) error { return call(ctx, d.service(conn)) }, projects.Reload)
	}
	return kit.Browse(kit.BrowseProps[extensionsProjected]{
		Page:   page,
		ID:     "extensions-project",
		Items:  items,
		Choose: "here:" + p.choose,
		Empty:  empty,
		Row: func(x extensionsProjected) kit.Row {
			if x.refused != nil {
				return kit.Row{Key: "skip:" + x.refused.GetDir(), Title: kit.Tilde(x.refused.GetDir()), Note: x.refused.GetWhy(), Tone: core.ToneError,
					Dim: true, Group: w.T("Skipped")}
			}
			e := x.ext
			key, group := "here:"+e.GetName(), w.As("place", "In %s", kit.Tilde(cmp.Or(e.GetRoot(), listed.GetRoot())))
			if x.other {
				key, group = "other:"+e.GetDir(), w.T("Other projects")
			}
			return kit.Row{Key: key, Title: cmp.Or(e.GetTitle(), e.GetName()), Note: cmp.Or(e.GetWhy(), e.GetDescription()),
				Badge: extensionsProjectState(w, e.GetState()), Tone: extensionsProjectTone(e.GetState()), Dim: e.GetState() == "off", Group: group}
		},
		Detail: func(x extensionsProjected) m.Node {
			if x.refused != nil {
				return kit.Heading(th, kit.Tilde(x.refused.GetDir()), x.refused.GetWhy())
			}
			e := x.ext
			replaces := ""
			if e.GetReplaces() {
				replaces = w.T("In this project's sessions it replaces the profile's extension with the same name.")
			}
			runs := ""
			if e.GetRunning() {
				runs = w.T("Yes")
			}
			settings := make([]kit.Fact, 0, len(e.GetSettings()))
			for _, setting := range e.GetSettings() {
				value := setting.GetValue()
				if !setting.GetKept() {
					value = w.T("%s (default)", value)
				}
				settings = append(settings, kit.Fact{Name: cmp.Or(setting.GetTitle(), setting.GetKey()), Value: value})
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(e.GetTitle(), e.GetName()), e.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: extensionsProjectState(w, e.GetState()), Tone: extensionsProjectTone(e.GetState())},
					{Name: w.T("Why"), Value: e.GetWhy()},
					{Name: w.T("Name"), Value: e.GetName(), Code: true},
					{Name: w.T("Version"), Value: e.GetVersion()},
					{Name: w.As("verb", "Runs"), Value: runs},
					{Name: w.T("Replaces"), Value: replaces},
					{Name: w.T("Folder"), Value: kit.Tilde(e.GetDir()), Code: true},
					{Name: w.T("Project"), Value: kit.Tilde(e.GetRoot()), Code: true},
				}),
				kit.Part(th, w.T("It asks for"), kit.Items(th, core.ToneWarn, e.GetReview()...)),
				kit.Part(th, w.T("Settings"), extensionsFacts(settings)),
			)
		},
		Actions: func(x extensionsProjected) []kit.Action {
			if x.refused != nil {
				return nil
			}
			e := x.ext
			title, dir, state := cmp.Or(e.GetTitle(), e.GetName()), e.GetDir(), e.GetState()
			folder := app.Folder
			if x.other {
				folder = cmp.Or(e.GetRoot(), dir)
			}
			waiting := state == "waiting" || state == "changed"
			allow := func(on bool) {
				change(func(ctx context.Context, service extensionsProjects) error {
					_, err := service.AllowProject(ctx, &extensionsv1.ProjectExtensionRequest{Profile: d.profile, Folder: folder, Dir: dir, On: on})
					return err
				})
			}
			turn := w.T("turn off")
			if state != "on" {
				turn = w.T("turn on")
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("allow"), Main: waiting, Off: off(!waiting, w.T("It does not need approval now.")), Run: func() { allow(true) }},
				{Key: "x", Title: w.T("deny"), Off: off(!waiting, w.T("It does not need approval now.")), Run: func() { allow(false) }},
				{Key: "space", Title: turn, Off: off(state != "on" && state != "off", w.T("Allow it first.")), Run: func() {
					change(func(ctx context.Context, service extensionsProjects) error {
						_, err := service.TurnProject(ctx, &extensionsv1.TurnProjectRequest{Profile: d.profile, Dir: dir, On: state != "on"})
						return err
					})
				}},
				{Key: "e", Title: w.T("set"), Off: off(len(e.GetSettings()) == 0, w.T("It has no settings.")), Run: func() {
					d.projectSetting(e, folder, projects.Reload)
				}},
				{Key: "d", Title: w.T("forget"), Danger: true, Off: off(waiting, w.T("Nothing is decided for it yet.")), Run: func() {
					d.nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Forget your decision on %s?", title), Danger: true, Action: w.T("Forget"),
							About: w.T("The next session in the project asks you again before it loads the extension."), Close: close,
							Run: func(ctx context.Context) error {
								_, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.ProjectExtensionResponse, error) {
									return d.service(conn).ForgetProject(ctx, &extensionsv1.ProjectExtensionRequest{Profile: d.profile, Folder: folder,
										Dir: dir})
								})
								if err == nil {
									projects.Reload()
								}
								return err
							}})
					})
				}},
			}
		},
	})
})

// extensionsProjects is the part of the extension service that changes project extensions.
type extensionsProjects interface {
	AllowProject(context.Context, *extensionsv1.ProjectExtensionRequest) (*extensionsv1.ProjectExtensionResponse, error)
	TurnProject(context.Context, *extensionsv1.TurnProjectRequest) (*extensionsv1.ProjectExtensionResponse, error)
}

// projectSetting lets the user pick one project extension setting of e and set it, and then calls then.
func (d extensionsDo) projectSetting(e *extensionsv1.ProjectExtension, folder string, then func()) {
	w := d.w
	options := make([]kit.Option, 0, len(e.GetSettings()))
	for _, setting := range e.GetSettings() {
		options = append(options, kit.Option{Value: setting.GetKey(), Title: cmp.Or(setting.GetTitle(), setting.GetKey()), About: setting.GetAbout(),
			Badge: setting.GetValue()})
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("%s settings", cmp.Or(e.GetTitle(), e.GetName())), Options: options, Close: close,
			Submit: func(_ context.Context, key string) error {
				for _, setting := range e.GetSettings() {
					if setting.GetKey() != key {
						continue
					}
					d.nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: cmp.Or(setting.GetTitle(), key), About: setting.GetAbout(), Value: setting.GetTyped(),
							Hint: w.T("Leave it blank for the default"), Action: w.As("verb", "Set"), Close: close,
							Submit: func(ctx context.Context, value string) error {
								_, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.ProjectExtensionResponse, error) {
									return d.service(conn).SetProjectSetting(ctx, &extensionsv1.SetProjectSettingRequest{Profile: d.profile,
										Folder: folder, Dir: e.GetDir(), Key: key, Value: strings.TrimSpace(value)})
								})
								if err == nil {
									then()
								}
								return err
							}})
					})
				}
				return nil
			}})
	})
}

// extensionsProjectState returns a project extension's state in the window's language.
func extensionsProjectState(w *lang.Language, state string) string {
	switch state {
	case "on":
		return w.T("on")
	case "off":
		return w.T("off")
	case "waiting":
		return w.T("waits for you")
	case "changed":
		return w.T("changed")
	case "broken":
		return w.T("broken")
	}
	return state
}

// extensionsProjectTone returns the tone for a project extension's state.
func extensionsProjectTone(state string) core.Tone {
	switch state {
	case "on":
		return core.ToneGood
	case "waiting", "changed":
		return core.ToneWarn
	case "broken":
		return core.ToneError
	}
	return core.ToneInfo
}

// extensionsSignInsTab lists the OAuth clients the extensions declare with the state of each sign-in, and signs in, refreshes and
// signs out.
var extensionsSignInsTab = m.Component(func(c *m.Ctx, p extensionsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	d := p.do
	signIns := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*extensionsv1.SignInsResponse, error) {
		return d.service(conn).SignIns(ctx, &extensionsv1.SignInsRequest{Profile: d.profile})
	}, []string{"extensions"}, p.turn)
	titles := map[string]string{}
	for _, e := range p.followed.list.GetExtensions() {
		titles[e.GetName()] = cmp.Or(e.GetTitle(), e.GetName())
	}
	choose := p.choose
	if !strings.Contains(choose, ":") {
		for _, signIn := range signIns.Value.GetSignIns() {
			if signIn.GetExtension() == choose {
				choose = signIn.GetExtension() + ":" + signIn.GetId()
				break
			}
		}
	}
	page := p.frame
	page.Busy = page.Busy || (signIns.Loading && signIns.Ready)
	page.Note = w.N(len(signIns.Value.GetSignIns()), "%d sign-in", "%d sign-ins", len(signIns.Value.GetSignIns()))
	page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: signIns.Reload}}
	return m.Box(m.Props{Key: strconv.FormatBool(signIns.Ready), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*extensionsv1.ExtensionSignIn]{
		Page:   page,
		ID:     "extensions-signins",
		Items:  signIns.Value.GetSignIns(),
		Choose: choose,
		Empty: kit.EmptyProps{Loading: !signIns.Ready && signIns.Problem == "", Problem: signIns.Problem, Title: w.T("No sign-ins"),
			About:  w.T("An extension that works with your account, such as a calendar or a mailbox, signs in to it here."),
			Action: &kit.Action{Title: w.T("Open the catalog"), Run: func() { d.show(extensionsCatalog, "") }}},
		Row: func(s *extensionsv1.ExtensionSignIn) kit.Row {
			return kit.Row{Key: s.GetExtension() + ":" + s.GetId(), Title: s.GetId(), Note: cmp.Or(s.GetDetail(), s.GetAuthorizeHost()),
				Badge: extensionsSignInState(w, s.GetState()), Tone: extensionsSignInTone(s.GetState()), Dim: s.GetState() == "signed_out",
				Group: cmp.Or(titles[s.GetExtension()], s.GetExtension())}
		},
		Detail: func(s *extensionsv1.ExtensionSignIn) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, s.GetExtension()+":"+s.GetId(), cmp.Or(titles[s.GetExtension()], s.GetExtension())),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: extensionsSignInState(w, s.GetState()), Tone: extensionsSignInTone(s.GetState())},
					{Name: w.T("Problem"), Value: s.GetDetail(), Tone: core.ToneWarn},
					{Name: w.T("Expires"), Value: extensionsWhen(w, s.GetExpires())},
					{Name: w.T("Sign-in site"), Value: s.GetAuthorizeHost(), Code: true},
					{Name: w.T("Token from"), Value: s.GetTokenHost(), Code: true},
					{Name: w.T("Token goes to"), Value: strings.Join(s.GetHosts(), ", "), Code: true},
					{Name: w.T("Access"), Value: strings.Join(s.GetScopes(), ", ")},
				}),
			)
		},
		Actions: func(s *extensionsv1.ExtensionSignIn) []kit.Action {
			extension, id := s.GetExtension(), s.GetId()
			signedOut := s.GetState() == "signed_out"
			return []kit.Action{
				{Key: "enter", Also: []string{"a"}, Title: w.T("sign in"), Main: s.GetState() != "signed_in", Run: func() { d.signIn(extension, id) }},
				{Key: "u", Title: w.T("refresh"), Off: off(s.GetState() != "signed_in", w.T("Only a signed-in account can be refreshed.")),
					Run: func() {
						d.run.Do(w.T("Extensions"), func(ctx context.Context, conn core.Conn) error {
							_, err := d.service(conn).RefreshSignIn(ctx, &extensionsv1.SignInGrantRequest{Profile: d.profile, Extension: extension, Id: id})
							return err
						}, signIns.Reload)
					}},
				{Key: "d", Title: w.T("sign out"), Danger: true, Off: off(signedOut, w.T("You are not signed in to it.")), Run: func() {
					d.nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Sign out of %s?", extension+":"+id), Danger: true, Action: w.T("Sign out"),
							About: w.T("Your saved sign-in is removed, and the extension can no longer reach the account until you sign in again."),
							Close: close,
							Run: func(ctx context.Context) error {
								_, err := core.Call(d.app, func(_ context.Context, conn core.Conn) (*extensionsv1.ExtensionSignIn, error) {
									return d.service(conn).SignOut(ctx, &extensionsv1.SignInGrantRequest{Profile: d.profile, Extension: extension, Id: id})
								})
								if err == nil {
									signIns.Reload()
								}
								return err
							}})
					})
				}},
			}
		},
	}))
})

// extensionsSignInState returns a sign-in's state in the window's language.
func extensionsSignInState(w *lang.Language, state string) string {
	switch state {
	case "signed_in":
		return w.T("signed in")
	case "signed_out":
		return w.T("signed out")
	case "revoked":
		return w.T("revoked")
	case "changed":
		return w.T("sign in again")
	}
	return state
}

// extensionsSignInTone returns the tone for a sign-in's state.
func extensionsSignInTone(state string) core.Tone {
	switch state {
	case "signed_in":
		return core.ToneGood
	case "revoked", "changed":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// signIn signs in to the OAuth client id of extension in a dialog that follows the sign-in to its end.
func (d extensionsDo) signIn(extension, id string) {
	d.nav.Ask(func(close func()) m.Node {
		return extensionsSigning(extensionsSigningProps{do: d, extension: extension, id: id, close: close})
	})
}

// extensionsSigningProps configure one extension sign-in dialog.
type extensionsSigningProps struct {
	// do is how the view acts
	do extensionsDo
	// extension and id give the OAuth client
	extension, id string
	// close closes the dialog
	close func()
}

// extensionsSigned is how far one sign-in came.
type extensionsSigned struct {
	// open is the address to open and what the sign-in sends where, nil until the server sent it
	open *extensionsv1.SignInOpen
	// done is the sign-in's final state, nil until it ended
	done *extensionsv1.ExtensionSignIn
	// problem says why the sign-in failed
	problem string
}

// extensionsSigning runs one extension sign-in: it opens the sign-in page in the user's browser, and when the server runs on another
// computer it takes the address the browser ended on, which completes the sign-in there. Closing it before the end cancels the sign-in.
var extensionsSigning = m.Component(func(c *m.Ctx, p extensionsSigningProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	d := p.do
	signed, setSigned := m.UseUpdater(c, extensionsSigned{})
	pasted, setPasted := m.UseState(c, "")
	sending, setSending := m.UseState(c, false)
	said, setSaid := m.UseState(c, "")
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			conn, err := app.Conn()
			if err != nil {
				setSigned(func(s extensionsSigned) extensionsSigned { s.problem = app.Say(err); return s })
				return
			}
			stream, err := d.service(conn).SignIn(ctx, &extensionsv1.SignInRequest{Profile: d.profile, Extension: p.extension, Id: p.id,
				Remote: !d.here})
			if err != nil {
				if ctx.Err() == nil {
					setSigned(func(s extensionsSigned) extensionsSigned { s.problem = app.Say(err); return s })
				}
				return
			}
			defer stream.Close()
			for {
				step, err := stream.Receive()
				if err != nil {
					if ctx.Err() == nil && !errors.Is(err, io.EOF) {
						setSigned(func(s extensionsSigned) extensionsSigned { s.problem = app.Say(err); return s })
					}
					return
				}
				switch {
				case step.GetOpen() != nil:
					open := step.GetOpen()
					setSigned(func(s extensionsSigned) extensionsSigned { s.open = open; return s })
					d.nav.Link(open.GetUrl())
				case step.GetDone() != nil:
					done := step.GetDone()
					setSigned(func(s extensionsSigned) extensionsSigned { s.done = done; return s })
					d.reread()
					return
				}
			}
		}()
		return cancel
	}, m.OnMount)

	flow := signed.open.GetFlowId()
	ended := signed.done != nil || signed.problem != ""
	leave := func() {
		if !ended && flow != "" {
			go func() {
				_, _ = core.Call(app, func(ctx context.Context, conn core.Conn) (*extensionsv1.CancelSignInResponse, error) {
					return d.service(conn).CancelSignIn(ctx, &extensionsv1.CancelSignInRequest{Profile: d.profile, FlowId: flow})
				})
			}()
		}
		p.close()
	}
	complete := func() {
		if sending || strings.TrimSpace(pasted) == "" || flow == "" {
			return
		}
		setSending(true)
		setSaid("")
		text := strings.TrimSpace(pasted)
		go func() {
			_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*extensionsv1.CompleteSignInResponse, error) {
				return d.service(conn).CompleteSignIn(ctx, &extensionsv1.CompleteSignInRequest{Profile: d.profile, FlowId: flow, Pasted: text,
					RequestId: uuid.NewString()})
			})
			setSending(false)
			if err != nil {
				setSaid(app.Say(err))
			}
		}()
	}

	rows := make([]m.Node, 0, 8)
	switch {
	case signed.problem != "":
		rows = append(rows, m.Text(signed.problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case signed.done != nil:
		tone := extensionsSignInTone(signed.done.GetState())
		text := extensionsSignInState(w, signed.done.GetState())
		if signed.done.GetState() == "signed_in" {
			text = w.T("You are signed in.")
		}
		rows = append(rows, m.Text(text, m.NewStyle().FGColor(kit.Tone(th, tone)).WrapMode(m.WrapWord)))
		rows = append(rows, kit.Quiet(th, signed.done.GetDetail()))
	case signed.open == nil:
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Asking the server where to sign in")}))
	default:
		open := signed.open
		rows = append(rows, kit.Quiet(th, cmp.Or(open.GetText(), w.T("Your browser opens where you sign in. Finish the sign-in there."))))
		rows = append(rows, kit.Block(th, open.GetUrl()))
		rows = append(rows, kit.Buttons("signin-link",
			kit.Action{Title: w.T("Open the link again"), Run: func() { d.nav.Link(open.GetUrl()) }},
			kit.Action{Title: w.T("Copy the address"), Run: func() { clip.Copy(open.GetUrl()) }}))
		if !d.here {
			rows = append(rows,
				m.Text(w.T("The server runs on another computer, so your browser cannot reach it to finish the sign-in. When the browser ends on an address that does not load, copy that address and paste it here."),
					m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
				m.Input(m.InputProps{ID: "signin-pasted", AutoFocus: true, Value: &pasted, Placeholder: cmp.Or(open.GetRedirectUri(), w.T("The address")),
					Error: said, OnChange: func(next string) { setPasted(next); setSaid("") }, OnSubmit: func(string) { complete() },
					Style: m.NewStyle().WPct(100)}))
		}
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Waiting for the sign-in to finish")}))
	}
	buttons := []m.Node{}
	if ended {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "signin-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true,
			OnClick: p.close}))
	} else {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "signin-cancel", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: leave}))
		if !d.here && signed.open != nil {
			buttons = append(buttons, m.Button(m.ButtonProps{ID: "signin-finish", Label: w.T("Finish"), Variant: m.ButtonSolid, Compact: true,
				Loading: sending, OnClick: complete}))
		}
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Sign in to %s", p.extension+":"+p.id), Width: kit.DialogWidth(win.W, 84), OnClose: leave,
		HideClose: true, Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)}, buttons...)},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// extensionsIdleTab lists the extensions' idle tasks with their last and next runs, and pauses and resumes them.
var extensionsIdleTab = m.Component(func(c *m.Ctx, p extensionsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	d := p.do
	tasks := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*extensionsv1.IdleTasksResponse, error) {
		return d.service(conn).IdleTasks(ctx, &extensionsv1.IdleTasksRequest{Profile: d.profile})
	}, []string{"extensions"}, p.turn)
	choose := ""
	for _, task := range tasks.Value.GetTasks() {
		if task.GetExtension() == p.choose {
			choose = task.GetExtension() + "\x00" + task.GetTask()
			break
		}
	}
	page := p.frame
	page.Busy = page.Busy || (tasks.Loading && tasks.Ready)
	page.Note = w.N(len(tasks.Value.GetTasks()), "%d idle task", "%d idle tasks", len(tasks.Value.GetTasks()))
	page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: tasks.Reload}}
	return m.Box(m.Props{Key: strconv.FormatBool(tasks.Ready), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*extensionsv1.IdleTaskState]{
		Page:   page,
		ID:     "extensions-idle",
		Items:  tasks.Value.GetTasks(),
		Choose: choose,
		Empty: kit.EmptyProps{Loading: !tasks.Ready && tasks.Problem == "", Problem: tasks.Problem, Title: w.T("No idle tasks"),
			About:  w.T("An extension can run a task while you are away, such as tidying an index or reading a feed. Its tasks show here."),
			Action: &kit.Action{Title: w.T("Open the catalog"), Run: func() { d.show(extensionsCatalog, "") }}},
		Row: func(t *extensionsv1.IdleTaskState) kit.Row {
			row := kit.Row{Key: t.GetExtension() + "\x00" + t.GetTask(), Title: t.GetTask(), Note: cmp.Or(t.GetAbout(), t.GetSummary()),
				Badge: extensionsIdleStatus(w, t.GetStatus()), Tone: extensionsIdleTone(t.GetStatus()), Group: t.GetExtension(),
				Dim: t.GetPaused() || !t.GetRegistered()}
			if t.GetPaused() {
				row.Badge = w.T("paused")
			}
			return row
		},
		Detail: func(t *extensionsv1.IdleTaskState) m.Node {
			runs := w.T("Its extension does not run right now")
			if t.GetRegistered() {
				runs = w.T("Its extension runs")
			}
			last := extensionsWhen(w, t.GetLast())
			if last != "" && t.GetTook() > 0 {
				last = w.T("%s, took %s", last, kit.Took(time.Duration(t.GetTook()*float64(time.Second))))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, t.GetTask(), t.GetAbout()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Extension"), Value: t.GetExtension()},
					{Name: w.T("State"), Value: runs},
					{Name: w.T("Paused"), Value: extensionsYes(w, t.GetPaused())},
					{Name: w.T("Last run"), Value: last},
					{Name: w.T("Outcome"), Value: extensionsIdleStatus(w, t.GetStatus()), Tone: extensionsIdleTone(t.GetStatus())},
					{Name: w.As("noun", "Runs"), Value: w.Number(t.GetRuns())},
					{Name: w.T("Next run"), Value: extensionsWhen(w, t.GetNext())},
					{Name: w.T("Error"), Value: t.GetError(), Tone: core.ToneError},
				}),
				kit.Part(th, w.T("Last summary"), kit.Quiet(th, t.GetSummary())),
			)
		},
		Actions: func(t *extensionsv1.IdleTaskState) []kit.Action {
			title := w.T("pause")
			if t.GetPaused() {
				title = w.T("resume")
			}
			extension, task, paused := t.GetExtension(), t.GetTask(), !t.GetPaused()
			return []kit.Action{{Key: "space", Title: title, Main: true, Run: func() {
				d.run.Do(w.T("Extensions"), func(ctx context.Context, conn core.Conn) error {
					_, err := d.service(conn).PauseIdleTask(ctx, &extensionsv1.PauseIdleTaskRequest{Profile: d.profile, Extension: extension,
						Task: task, Paused: paused})
					return err
				}, tasks.Reload)
			}}}
		},
	}))
})

// extensionsIdleStatus says how an idle task's last run ended, by its status.
func extensionsIdleStatus(w *lang.Language, status string) string {
	switch status {
	case "ok":
		return w.T("worked")
	case "error":
		return w.T("failed")
	case "seeded":
		return w.T("not run yet")
	}
	return status
}

// extensionsIdleTone returns the tone for an idle task's last run.
func extensionsIdleTone(status string) core.Tone {
	switch status {
	case "ok":
		return core.ToneGood
	case "error":
		return core.ToneError
	}
	return core.ToneInfo
}

// extensionsYes returns yes in the window's language when yes is set, and an empty string otherwise.
func extensionsYes(w *lang.Language, yes bool) string {
	if yes {
		return w.T("Yes")
	}
	return ""
}

// extensionsEventsTab lists the events extensions sent while the view was open, latest first, each with its payload.
var extensionsEventsTab = m.Component(func(c *m.Ctx, p extensionsTab) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	clip := m.UseClipboard(c)
	events := make([]*extensionsv1.ExtensionEvent, 0, len(p.heard.events))
	for n := len(p.heard.events) - 1; n >= 0; n-- {
		events = append(events, p.heard.events[n])
	}
	page := p.frame
	page.Note = w.N(len(events), "%d event", "%d events", len(events))
	if p.heard.dropped > 0 {
		page.Note = w.T("%s, %s skipped because they came too fast", page.Note, w.Number(p.heard.dropped))
	}
	page.Actions = []kit.Action{{Key: "x", Title: w.T("clear"), Off: off(len(events) == 0, w.T("No event was heard.")), Run: p.clear}}
	return kit.Browse(kit.BrowseProps[*extensionsv1.ExtensionEvent]{
		Page:  page,
		ID:    "extensions-events",
		Items: events,
		Empty: kit.EmptyProps{Title: w.T("No events yet"),
			About: w.T("Extensions send events to icebath clients when something happens. Each event shows here while the view is open.")},
		Row: func(e *extensionsv1.ExtensionEvent) kit.Row {
			return kit.Row{Key: strconv.FormatInt(e.GetAt().AsTime().UnixNano(), 10) + ":" + strconv.FormatUint(e.GetSequence(), 10), Title: cmp.Or(e.GetName(), e.GetExtension()+"."+e.GetEvent()),
				Note: kit.Since(w, memoryAt(e.GetAt())), Badge: e.GetExtension(), Plain: true}
		},
		Detail: func(e *extensionsv1.ExtensionEvent) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, e.GetEvent(), e.GetExtension()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Name"), Value: e.GetName(), Code: true},
					{Name: w.T("At"), Value: extensionsWhen(w, e.GetAt())},
					{Name: w.T("Number"), Value: w.Number(e.GetSequence())},
					{Name: w.T("Skipped before it"), Value: extensionsCount(w, e.GetDropped()), Tone: core.ToneWarn},
				}),
				kit.Part(th, w.T("Payload"), kit.Block(th, extensionsPayload(e))),
			)
		},
		Actions: func(e *extensionsv1.ExtensionEvent) []kit.Action {
			return []kit.Action{{Key: "c", Title: w.T("copy payload"), Run: func() {
				clip.Copy(extensionsPayload(e))
				p.do.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Extensions"), Text: w.T("Copied the payload."), Key: "extensions-copy"})
			}}}
		},
	})
})

// extensionsPayload returns what an event carries as indented JSON.
func extensionsPayload(e *extensionsv1.ExtensionEvent) string {
	data, err := json.MarshalIndent(e.GetPayload().AsMap(), "", "  ")
	if err != nil {
		return ""
	}
	return string(data)
}

// extensionsCount returns a count in the window's language, and an empty string for zero.
func extensionsCount(w *lang.Language, count uint64) string {
	if count == 0 {
		return ""
	}
	return w.Number(count)
}

// extensionsLogProps configure one extension's log dialog.
type extensionsLogProps struct {
	// name is the extension's name, which its log records carry, and title what the user reads
	name, title string
	// close closes the dialog
	close func()
}

// extensionsLog follows the server's log records about one extension while they are written.
var extensionsLog = m.Component(func(c *m.Ctx, p extensionsLogProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	lines, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func([]string)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		var held []string
		return client.FollowLog(ctx, &logsv1.ReadRequest{Filter: &logsv1.Filter{Search: p.name}, Count: 300}, func(change icebath.LogChange) {
			if change.Over {
				held = nil
			}
			if change.Dropped > 0 && change.Dropped <= len(held) {
				held = held[change.Dropped:]
			}
			for _, record := range change.Records {
				held = append(held, extensionsRecord(w, record))
			}
			each(append([]string(nil), held...))
		}, icebath.LogOptions{Keep: 2000}).Stop
	}, p.name)
	var body m.Node = m.Stream(m.StreamProps{ID: "extension-log", Lines: lines, SoftWrap: true, Searchable: true, AutoFocus: true,
		Style: m.NewStyle().WPct(100).H(max(6, win.H-12))})
	switch {
	case !ready:
		body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Reading the log")})
	case len(lines) == 0:
		body = m.Text(w.T("No log record mentions %s yet. Records show here once they are written.", p.title),
			m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("%s log", p.title), Width: kit.DialogWidth(win.W, 120), OnClose: p.close}, body)
})

// extensionsRecord writes one log record on one line: its time, its level and what it says, with its fields after it.
func extensionsRecord(w *lang.Language, record *logsv1.Record) string {
	parts := make([]string, 0, 4+len(record.GetFields()))
	if record.GetTime().IsValid() {
		parts = append(parts, w.Clock(kit.At(record.GetTime())))
	}
	if record.GetLevel() != "" {
		parts = append(parts, record.GetLevel())
	}
	parts = append(parts, kit.OneLine(record.GetMessage()))
	for _, field := range record.GetFields() {
		parts = append(parts, field.GetName()+"="+kit.OneLine(field.GetValue()))
	}
	return strings.Join(parts, " ")
}

// extensionsFacts draws facts as a sheet, and nothing when there are none, so a part without them is left out.
func extensionsFacts(facts []kit.Fact) m.Node {
	if len(facts) == 0 {
		return nil
	}
	return kit.Facts(facts)
}
