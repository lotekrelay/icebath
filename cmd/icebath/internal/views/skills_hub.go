package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// skillsHubAsk is what the hub tab lists: the words searched for, the registry it keeps to, which stretch of the listing shows, and
// how often the user asked to refresh it.
type skillsHubAsk struct {
	query, source string
	page, n       int
}

// skillsHubRead is what the hub tab read: the skills that show, the listing they belong to, and the registries that answered so far.
type skillsHubRead struct {
	skills  []*skillsv1.HubSkill
	page    *skillsv1.BrowsePage
	counts  []*skillsv1.SourceCount
	loading bool
	ready   bool
	problem string
}

// skillsLook is what inspecting a hub skill found: the skill, the start of its instructions, and the search's lines.
type skillsLook struct {
	identifier string
	skill      *skillsv1.HubSkill
	preview    string
	lines      []*skillsv1.Line
}

// skillsHubTab lists the skills the hub registries offer, official ones first, searches them, and installs the skill the user picks.
var skillsHubTab = m.Component(func(c *m.Ctx, f skillsFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	link := kit.UseLink(c)
	clip := m.UseClipboard(c)
	ask, setAsk := m.UseState(c, skillsHubAsk{query: f.asked.query, source: cmp.Or(f.asked.source, "all"), page: 1})
	hub, setHub := m.UseUpdater(c, skillsHubRead{loading: true})
	chosen, setChosen := m.UseState(c, "")
	looking := m.UseDebounce(c, chosen, 300*time.Millisecond)
	m.UseEffect(c, func() m.Cleanup {
		if link.Phase != core.Connected {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		setHub(func(h skillsHubRead) skillsHubRead {
			h.loading, h.problem, h.counts = true, "", nil
			return h
		})
		asked, scope := ask, f.scope
		go skillsHubFetch(ctx, app, scope, asked, setHub)
		return cancel
	}, link.Epoch, link.Phase, f.asked.profile, ask)
	m.UseEffect(c, func() m.Cleanup {
		if f.install != "" {
			skillsAskInstall(nav, w, f, f.install, f.asked.name, f.asked.category)
		}
		return nil
	}, m.OnMount)
	look := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (skillsLook, error) {
		if looking == "" {
			return skillsLook{}, nil
		}
		stream, err := skillsv1connect.NewSkillsServiceClient(conn).Inspect(ctx, &skillsv1.InspectRequest{Scope: f.scope, Identifier: looking})
		if err != nil {
			return skillsLook{}, err
		}
		defer stream.Close()
		found := skillsLook{identifier: looking}
		last, err := skillsReceive(stream.Receive, func(line *skillsv1.Line) { found.lines = append(found.lines, line) }, skillsCut(w))
		if err != nil {
			return skillsLook{}, err
		}
		found.skill, found.preview = last.GetSkill(), last.GetPreview()
		return found, nil
	}, nil, looking, f.asked.profile)

	searching := strings.TrimSpace(ask.query) != ""
	limit := skillsHubSize * ask.page
	groups := map[string]int{}
	skills := slices.Clone(hub.skills)
	for _, skill := range skills {
		if _, seen := groups[skillsHubGroup(skill)]; !seen {
			groups[skillsHubGroup(skill)] = len(groups)
		}
	}
	slices.SortStableFunc(skills, func(a, b *skillsv1.HubSkill) int { return groups[skillsHubGroup(a)] - groups[skillsHubGroup(b)] })
	named := map[string]int{}
	for _, skill := range skills {
		named[skillsHubGroup(skill)+"\x00"+skill.GetName()]++
	}

	var notes []string
	switch {
	case searching && hub.ready:
		notes = append(notes, w.N(len(skills), "%d match for %s", "%d matches for %s", len(skills), ask.query))
	case hub.page != nil && hub.page.GetTotal() > 0:
		first := int(hub.page.GetStart())
		notes = append(notes, w.T("%s to %s out of %s skills, %s official", w.Number(first), w.Number(first+len(skills)-1), w.Number(hub.page.GetTotal()),
			w.Number(hub.page.GetOfficial())))
	}
	if ask.source != "all" {
		notes = append(notes, w.T("from %s", ask.source))
	}
	if hub.loading && !searching && len(hub.counts) > 0 {
		var counted []string
		for _, count := range hub.counts {
			counted = append(counted, count.GetSource()+" "+w.Number(count.GetCount()))
		}
		notes = append(notes, strings.Join(counted, ", "))
	}
	if late := hub.page.GetTimedOut(); len(late) > 0 && !searching {
		notes = append(notes, w.T("still answering: %s", w.List(late...)))
	}
	refresh := func() {
		f.listed.Reload()
		setAsk(skillsHubAsk{query: ask.query, source: ask.source, page: ask.page, n: ask.n + 1})
	}
	search := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Search the hub"), Value: ask.query, Hint: w.T("pdf, docker, design review"),
				About:  w.T("The hub registries are searched for these words, trusted sources first. Leave the field blank to list every skill."),
				Action: w.T("Search"), Close: close,
				Submit: func(_ context.Context, query string) error {
					setAsk(skillsHubAsk{query: strings.TrimSpace(query), source: ask.source, page: 1, n: ask.n + 1})
					return nil
				}})
		})
	}
	source := func() {
		options := []kit.Option{{Value: "all", Title: w.T("Every registry")}}
		counts := hub.page.GetCounts()
		if len(counts) == 0 {
			counts = hub.counts
		}
		for _, count := range counts {
			if count.GetSource() != "" && count.GetSource() != "all" {
				options = append(options, kit.Option{Value: count.GetSource(), Title: count.GetSource(), Badge: w.Number(count.GetCount())})
			}
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Registry to list skills from, or a provider to type"), Options: options, Current: ask.source,
				Custom: true, Close: close,
				Submit: func(_ context.Context, value string) error {
					setAsk(skillsHubAsk{query: ask.query, source: cmp.Or(strings.TrimSpace(value), "all"), page: 1, n: ask.n + 1})
					return nil
				}})
		})
	}
	next := kit.Action{Key: ">", Title: w.As("list", "next"), Off: off(hub.page.GetPage() >= hub.page.GetPages(), w.T("Already at the end of the list.")),
		Run: func() { setAsk(skillsHubAsk{query: ask.query, source: ask.source, page: ask.page + 1, n: ask.n + 1}) }}
	if searching {
		next.Title, next.Off = w.T("more matches"), off(len(skills) < limit, w.T("Every match shows already."))
	}
	page := f.page
	page.Busy = hub.loading && hub.ready
	page.Note = strings.Join(notes, "  ")
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("install a skill"), Run: func() { skillsAskInstall(nav, w, f, "", "", "") }},
		{Key: "f", Title: w.T("search"), Run: search},
		{Key: "w", Title: w.T("registry"), Run: source},
		next,
	}
	if !searching {
		page.Actions = append(page.Actions, kit.Action{Key: "<", Title: w.As("list", "previous"), Off: off(ask.page <= 1, w.T("Already at the start of the list.")),
			Run: func() { setAsk(skillsHubAsk{query: ask.query, source: ask.source, page: ask.page - 1, n: ask.n + 1}) }})
	}
	page.Actions = append(page.Actions,
		kit.Action{Key: "R", Title: w.T("refresh"), Run: refresh},
		kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("skills") }})

	empty := kit.EmptyProps{Loading: !hub.ready && hub.problem == "", Problem: hub.problem, Title: w.T("There are no hub skills here"),
		About: w.T("Try other words, another registry, or add a tap with skills."), Action: &kit.Action{Title: w.T("Search the hub"), Run: search}}
	if searching {
		empty.Title = w.T("No hub skill matches %s", ask.query)
	}
	return kit.Browse(kit.BrowseProps[*skillsv1.HubSkill]{
		Page: page, ID: "skills-hub", Items: skills, Empty: empty,
		Chosen: func(skill *skillsv1.HubSkill) { setChosen(skill.GetIdentifier()) },
		Row: func(skill *skillsv1.HubSkill) kit.Row {
			// The skills the hub ships itself all have the builtin trust level, which their heading says already, so only the others
			// show theirs. Two skills with one name in one group tell themselves apart by their repository.
			note := kit.OneLine(skill.GetDescription())
			if named[skillsHubGroup(skill)+"\x00"+skill.GetName()] > 1 && skill.GetRepo() != "" {
				note = strings.TrimSpace(skill.GetRepo() + "  " + note)
			}
			row := kit.Row{Key: skill.GetIdentifier(), Title: cmp.Or(skill.GetName(), skill.GetIdentifier()), Note: note,
				Plain: !skill.GetInstalled(), Tone: core.ToneGood, Group: skillsHubGroup(skill),
				Find: strings.Join(append([]string{skill.GetIdentifier(), skill.GetCategory(), skill.GetTrust(), skill.GetRepo()}, skill.GetTags()...), " ")}
			switch {
			case skill.GetInstalled():
				row.Badge = w.T("installed")
			case skill.GetTrust() != "builtin":
				row.Badge = skill.GetTrust()
			}
			return row
		},
		Detail: func(skill *skillsv1.HubSkill) m.Node {
			found := look.Value
			if found.identifier != skill.GetIdentifier() {
				found = skillsLook{}
			}
			var preview m.Node
			switch {
			case found.identifier != "" && found.preview != "":
				preview = kit.Prose(found.preview)
			case found.identifier != "":
				preview = kit.Quiet(th, w.T("There is no preview of this skill in the hub."))
			case look.Problem != "" && !look.Loading:
				preview = m.Text(look.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			default:
				preview = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Reading the skill")})
			}
			var warns, bads []string
			for _, line := range found.lines {
				switch line.GetTone() {
				case skillsv1.Tone_TONE_WARN:
					warns = append(warns, line.GetText())
				case skillsv1.Tone_TONE_BAD:
					bads = append(bads, line.GetText())
				}
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(skill.GetName(), skill.GetIdentifier()), skill.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Identifier"), Value: skill.GetIdentifier(), Code: true},
					{Name: w.T("Source"), Value: cmp.Or(skill.GetLabel(), skill.GetSource())},
					{Name: w.T("Trust"), Value: skill.GetTrust()},
					{Name: w.T("Category"), Value: skill.GetCategory()},
					{Name: w.T("Tags"), Value: strings.Join(skill.GetTags(), ", ")},
					{Name: w.T("Installed"), Value: skillsYes(w, skill.GetInstalled()), Tone: core.ToneGood},
				}),
				kit.Part(th, w.T("Details"), kit.Items(th, core.ToneInfo, skill.GetDetails()...)),
				kit.Part(th, w.T("Found while looking"), kit.Items(th, core.ToneError, bads...), kit.Items(th, core.ToneWarn, warns...)),
				kit.Part(th, w.As("noun", "Preview"), preview),
			)
		},
		Actions: func(skill *skillsv1.HubSkill) []kit.Action {
			id := skill.GetIdentifier()
			found := look.Value
			read := kit.Action{Key: "enter", Title: w.T("read"), Main: true, Off: w.T("The skill is still being read."), Run: func() {
				skillsRead(nav, cmp.Or(skill.GetName(), id), found.preview)
			}}
			switch {
			case found.identifier == id:
				read.Off = off(found.preview == "", w.T("There is no preview of this skill in the hub."))
			case look.Problem != "" && !look.Loading:
				read.Off = look.Problem
			}
			install := kit.Action{Key: "i", Title: w.T("install"), Run: func() {
				skillsInstall(nav, w, f.scope, &skillsv1.StageRequest{Identifier: id, Source: skill.GetSource()}, refresh)
			}}
			if skill.GetInstalled() {
				install.Title = w.T("reinstall")
				install.Run = func() {
					skillsInstall(nav, w, f.scope, &skillsv1.StageRequest{Identifier: id, Source: skill.GetSource(), Reinstall: true}, refresh)
				}
			}
			return []kit.Action{read, install, {Key: "c", Title: w.T("copy identifier"), Run: func() {
				clip.Copy(id)
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Skills"), Text: w.T("Copied %s.", id), Key: "skills-copy"})
			}}}
		},
	})
})

// skillsHubGroup returns the heading that lists a hub skill: the name of its source.
func skillsHubGroup(skill *skillsv1.HubSkill) string {
	return cmp.Or(skill.GetLabel(), skill.GetSource())
}

// skillsHubFetch reads what the hub tab asks for, searching the registries for words or reading a stretch of their listing, and keeps
// each answer with set as it arrives.
func skillsHubFetch(ctx context.Context, app *core.App, scope *skillsv1.Scope, ask skillsHubAsk, set func(func(skillsHubRead) skillsHubRead)) {
	fail := func(err error) {
		if ctx.Err() == nil {
			set(func(h skillsHubRead) skillsHubRead {
				h.loading, h.problem = false, app.Say(err)
				return h
			})
		}
	}
	conn, err := app.Conn()
	if err != nil {
		fail(err)
		return
	}
	client := skillsv1connect.NewSkillsServiceClient(conn)
	if strings.TrimSpace(ask.query) != "" {
		answer, err := client.Search(ctx, &skillsv1.SearchRequest{Scope: scope, Query: ask.query, Source: ask.source,
			Limit: int32(skillsHubSize * ask.page)})
		if err != nil {
			fail(err)
			return
		}
		if ctx.Err() == nil {
			set(func(h skillsHubRead) skillsHubRead {
				h.loading, h.ready, h.problem, h.skills, h.page = false, true, "", answer.GetSkills(), nil
				return h
			})
		}
		return
	}
	stream, err := client.Browse(ctx, &skillsv1.BrowseRequest{Scope: scope, Page: int32(ask.page), Size: skillsHubSize, Source: ask.source})
	if err != nil {
		fail(err)
		return
	}
	defer stream.Close()
	got := false
	for {
		answer, err := stream.Receive()
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, io.EOF) {
			set(func(h skillsHubRead) skillsHubRead {
				h.loading, h.ready = false, true
				if !got {
					h.skills, h.page = nil, nil
				}
				return h
			})
			return
		}
		if err != nil {
			fail(err)
			return
		}
		if counted := answer.GetAnswered(); counted != nil {
			set(func(h skillsHubRead) skillsHubRead {
				h.counts = append(slices.Clone(h.counts), counted)
				return h
			})
		}
		if listed := answer.GetPage(); listed != nil {
			got = true
			set(func(h skillsHubRead) skillsHubRead {
				h.loading, h.ready, h.problem, h.page, h.skills, h.counts = false, true, "", listed, listed.GetSkills(), listed.GetCounts()
				return h
			})
		}
	}
}

// skillsAskInstall asks which skill to install, from the hub or from an address, with the name and the category to give it, and shows
// the install.
func skillsAskInstall(nav kit.Nav, w *lang.Language, f skillsFrame, identifier, name, category string) {
	options := []kit.Option{{Value: "", Title: w.T("The skill's own category")}}
	for _, listed := range f.listed.Value.GetCategories() {
		if listed.GetName() != "" {
			options = append(options, kit.Option{Value: listed.GetName(), Title: cmp.Or(listed.GetTitle(), listed.GetName())})
		}
	}
	if category != "" && !slices.ContainsFunc(options, func(option kit.Option) bool { return option.Value == category }) {
		options = append(options, kit.Option{Value: category, Title: category})
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Install a skill"), Action: w.T("Install"), Close: close,
			About: w.T("The skill is scanned for security problems before it installs. A skill the scan has questions about waits for you to confirm it."),
			Fields: []kit.Field{
				{Key: "identifier", Label: w.T("Skill"), Value: identifier, Needed: true, Hint: "owner/repo/skill",
					Help: w.T("A hub identifier, a short name, or a web address that ends in SKILL.md.")},
				{Key: "name", Label: w.T("Name"), Value: name, Help: w.T("Only for a skill at an address without a usable name.")},
				{Key: "category", Label: w.T("Category"), Kind: kit.FieldChoice, Value: category, Options: options},
				{Key: "force", Kind: kit.FieldToggle, Value: "false",
					Label: w.T("Install even when the scan advises caution, and replace an installed copy")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				skillsInstall(nav, w, f.scope, &skillsv1.StageRequest{Identifier: strings.TrimSpace(values["identifier"]),
					Name: strings.TrimSpace(values["name"]), Category: values["category"], Force: values["force"] == "true"}, f.listed.Reload)
				return nil
			}})
	})
}

// skillsTapsTab lists the GitHub repositories the hub lists skills from beside its registries, and adds and removes them.
var skillsTapsTab = m.Component(func(c *m.Ctx, f skillsFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	taps := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*skillsv1.TapsResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).Taps(ctx, &skillsv1.TapsRequest{Scope: f.scope})
	}, nil, f.asked.profile)
	tap := func(ctx context.Context, request *skillsv1.TapRequest) (*skillsv1.TapResponse, error) {
		return core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.TapResponse, error) {
			request.Scope = f.scope
			return skillsv1connect.NewSkillsServiceClient(conn).Tap(ctx, request)
		})
	}
	add := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Add a tap"), Action: w.T("Add"), Close: close,
				About: w.T("The hub lists the skills in this GitHub repository beside the skills its registries offer."),
				Fields: []kit.Field{
					{Key: "repo", Label: w.T("Repository"), Hint: "owner/name", Needed: true},
					{Key: "path", Label: w.T("Folder with the skills"), Hint: "skills/", Help: w.T("Leave it blank for the skills folder.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					repo := strings.TrimSpace(values["repo"])
					answer, err := tap(ctx, &skillsv1.TapRequest{Repo: repo, Path: strings.TrimSpace(values["path"])})
					if err != nil {
						return err
					}
					if !answer.GetChanged() {
						return errors.New(w.T("%s is a tap already.", repo))
					}
					skillsTell(app, core.ToneGood, w.T("Added the tap %s. The hub lists its skills now.", repo))
					taps.Reload()
					return nil
				}})
		})
	}
	page := f.page
	page.Busy = taps.Loading && taps.Ready
	page.Note = w.N(len(taps.Value.GetTaps()), "%d tap", "%d taps", len(taps.Value.GetTaps()))
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("add"), Run: add},
		{Key: "R", Title: w.T("refresh"), Run: taps.Reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("skills") }},
	}
	return kit.Browse(kit.BrowseProps[*skillsv1.SkillTap]{
		Page: page, ID: "skills-taps", Items: taps.Value.GetTaps(), Choose: f.choose,
		Empty: kit.EmptyProps{Loading: !taps.Ready && taps.Problem == "", Problem: taps.Problem, Title: w.T("No taps yet"),
			About:  w.T("A tap is a GitHub repository with skills in it, which the hub lists beside its registries."),
			Action: &kit.Action{Title: w.T("Add a tap"), Run: add}},
		Row: func(entry *skillsv1.SkillTap) kit.Row {
			return kit.Row{Key: entry.GetRepo(), Title: entry.GetRepo(), Note: entry.GetPath(), Plain: true}
		},
		Detail: func(entry *skillsv1.SkillTap) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, entry.GetRepo(), w.T("The hub lists the skills in this GitHub repository.")),
				kit.Facts([]kit.Fact{
					{Name: w.T("Folder"), Value: entry.GetPath(), Code: true},
					{Name: w.T("Address"), Value: "https://github.com/" + entry.GetRepo(), Code: true},
				}),
			)
		},
		Actions: func(entry *skillsv1.SkillTap) []kit.Action {
			repo := entry.GetRepo()
			return []kit.Action{
				{Key: "enter", Title: w.T("open"), Main: true, Run: func() { nav.Link("https://github.com/" + repo) }},
				{Key: "c", Title: w.T("copy repository"), Run: func() {
					clip.Copy(repo)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Skills"), Text: w.T("Copied %s.", repo), Key: "skills-copy"})
				}},
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the tap %s?", repo), Danger: true, Action: w.T("Remove"), Close: close,
							About: w.T("Its skills leave the hub. The skills you installed from it stay installed."),
							Run: func(ctx context.Context) error {
								answer, err := tap(ctx, &skillsv1.TapRequest{Repo: repo, Remove: true})
								if err != nil {
									return err
								}
								if !answer.GetChanged() {
									return errors.New(w.T("%s is not a tap, so nothing changed.", repo))
								}
								skillsTell(app, core.ToneGood, w.T("Removed the tap %s. Its skills left the hub.", repo))
								taps.Reload()
								return nil
							}})
					})
				}},
			}
		},
	})
})
