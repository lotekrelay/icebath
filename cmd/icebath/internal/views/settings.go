package views

import (
	"cmp"
	"context"
	"hash/maphash"
	"slices"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// settingsView shows the profile's settings the way the server describes them, area by area like a phone's settings, and the files
// that keep them.
func settingsView() View {
	return View{
		Target: "settings", Also: []string{"config", "preferences"}, Title: "Settings", About: "Change how icebath and the agent work",
		Group: GroupSystem, Words: "preferences configuration options keys variables files environment",
		Render: func(open Open) m.Node { return settingsPage(open) },
	}
}

// The settings view's tabs.
const (
	// settingsTabAll lists the settings level by level
	settingsTabAll = "settings"
	// settingsTabFiles lists the files that keep the settings, the problems their check finds and the profile's summary
	settingsTabFiles = "files"
)

// settingsAt says what a level of the settings view lists.
type settingsAt uint8

const (
	// settingsAreas lists the areas of the settings menu
	settingsAreas settingsAt = iota
	// settingsSection lists the sections inside a section, then its settings
	settingsSection
	// settingsTable lists a table setting's entries
	settingsTable
	// settingsEntry lists one table entry's fields
	settingsEntry
	// settingsFound lists the sections and settings a search found
	settingsFound
)

// settingsLevel is one level of the drill-down the settings view keeps.
type settingsLevel struct {
	// at says what the level lists
	at settingsAt
	// key is the section key or the table key
	key string
	// entry is the name of the table entry an entry level shows
	entry string
	// query is what a search level looks for
	query string
	// chosen is the level's chosen row key
	chosen string
	// fresh counts the times the level started over to choose a row the user did not choose
	fresh int
}

// id returns what tells the level from every other level, so the list of each level starts on its own.
func (l settingsLevel) id() string {
	return strings.Join([]string{strconv.Itoa(int(l.at)), l.key, l.entry, l.query, strconv.Itoa(l.fresh)}, "\x00")
}

// settingsKind says what a settings view row stands for.
type settingsKind uint8

const (
	// settingsRowSection is a section the row opens
	settingsRowSection settingsKind = iota
	// settingsRowDomain is a feature that manages a level's settings in its own view
	settingsRowDomain
	// settingsRowSetting is a setting, or a table entry's field
	settingsRowSetting
	// settingsRowEntry is one entry in a table setting
	settingsRowEntry
	// settingsRowHit is a section or a setting a search found
	settingsRowHit
)

// settingsRow is one row on a settings view level.
type settingsRow struct {
	// kind says what the row stands for, and key tells it from the other rows on its level
	kind settingsKind
	key  string
	// section is the section of a section row
	section *configv1.Section
	// setting is a setting row's setting or entry field
	setting *configv1.Setting
	// domain and slash are a domain row's feature and command
	domain *configv1.Domain
	slash  string
	// table and entry are the table and the name of the entry that an entry row or a field row stands for
	table *configv1.Setting
	entry string
	// value is an entry row's value in the table listing
	value any
	// hit is a hit row's search hit
	hit *configv1.Hit
	// group heads the rows that belong together
	group string
}

// settingsAimed is where a view argument leads: the levels to show, and whether they show the advanced settings.
type settingsAimed struct {
	levels   []settingsLevel
	advanced bool
}

// settingsKit is what every settings view row, detail and action works with.
type settingsKit struct {
	app *core.App
	w   *lang.Language
	th  m.Theme
	nav kit.Nav
	run kit.Run
	// profile is the profile the view shows the settings for, or empty to show the window's profile
	profile string
	// held is the profile's listing, arranged for the levels
	held *settingsIndex
	// here says the window runs on the server's computer
	here bool
	// advanced says the levels show the advanced settings, and setAdvanced changes it
	advanced    bool
	setAdvanced func(bool)
	// setLevels changes the drill-down
	setLevels func(func([]settingsLevel) []settingsLevel)
	// reread reads the settings and the files again
	reread func()
	// clip copies text to the clipboard
	clip func(text string)
}

// settingsPage draws the profile's settings level by level, from the menu areas down to one table entry, and on a second tab the
// files that keep them.
var settingsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	clip := m.UseClipboard(c)
	profile, target := settingsAim(open.Argument)
	tab, setTab := m.UseState(c, settingsTabFor(target))
	levels, setLevels := m.UseUpdater(c, []settingsLevel{{at: settingsAreas}})
	advanced, setAdvanced := m.UseState(c, false)
	pending, setPending := m.UseState(c, target != "" && settingsTabFor(target) == settingsTabAll)
	turn, setTurn := m.UseUpdater(c, 0)
	reread := m.UseCallback(c, func() { setTurn(func(n int) int { return n + 1 }) })
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.ListResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).List(ctx, &configv1.ListRequest{Profile: profile, Entries: true})
	}, []string{"skills", "extensions"}, turn)
	files := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (settingsFilesHeld, error) {
		return settingsFilesRead(ctx, conn, profile)
	}, nil, turn)
	held := m.UseMemo(c, func() *settingsIndex { return settingsIndexOf(listed.Value) }, listed.Value)
	top := levels[len(levels)-1]
	found := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (settingsFoundHeld, error) {
		query := strings.TrimSpace(top.query)
		if top.at != settingsFound || query == "" {
			return settingsFoundHeld{}, nil
		}
		answer, err := configv1connect.NewConfigServiceClient(conn).Find(ctx, &configv1.FindRequest{Profile: profile, Query: query})
		return settingsFoundHeld{query: top.query, hits: answer.GetHits()}, err
	}, nil, top.at, top.query, turn)

	// Another window, a file edit or this view changes a setting: the view follows the keys it shows and reads them again on a change.
	keys := m.UseMemo(c, func() []string { return settingsWatched(held, listed.Value, files.Value.check) }, held, files.Value.check)
	joined := m.UseMemo(c, func() string { return strings.Join(keys, "\n") }, held, files.Value.check)
	m.UseEffect(c, func() m.Cleanup {
		client := app.Client()
		if client == nil || link.Phase != core.Connected || len(keys) == 0 {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			seed := maphash.MakeSeed()
			seen := make(map[string]uint64, len(keys))
			_ = client.FollowSettings(ctx, profile, keys, func(changes []icebath.Change) {
				moved := false
				for _, change := range changes {
					sum := maphash.String(seed, strconv.FormatBool(change.Found)+"\x00"+change.JSON)
					if was, ok := seen[change.Key]; ok && was != sum {
						moved = true
					}
					seen[change.Key] = sum
				}
				if moved {
					reread()
				}
			})
		}()
		return cancel
	}, link.Epoch, link.Phase, joined, profile)

	// The window moves to another profile: the drill-down starts again from the areas of that profile.
	window := m.UseRef(c, link.Reach.Profile)
	m.UseEffect(c, func() m.Cleanup {
		if window.Current != link.Reach.Profile {
			window.Current = link.Reach.Profile
			if profile == "" {
				setLevels(func([]settingsLevel) []settingsLevel { return []settingsLevel{{at: settingsAreas}} })
			}
		}
		return nil
	}, link.Reach.Profile)

	// The argument opens a section, a setting, an entry or a search once the listing is there to find it in.
	m.UseEffect(c, func() m.Cleanup {
		if !pending || !listed.Ready {
			return nil
		}
		if aimed, ok := held.aim(target); ok {
			setLevels(func([]settingsLevel) []settingsLevel { return aimed.levels })
			if aimed.advanced {
				setAdvanced(true)
			}
			setPending(false)
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			aimed := held.look(ctx, app, profile, target)
			if ctx.Err() != nil {
				return
			}
			setLevels(func([]settingsLevel) []settingsLevel { return aimed.levels })
			if aimed.advanced {
				setAdvanced(true)
			}
			setPending(false)
		}()
		return cancel
	}, pending, listed.Ready)

	k := settingsKit{app: app, w: w, th: th, nav: nav, run: run, profile: profile, held: held, here: link.Reach.Local || link.Reach.Server == "",
		advanced: advanced, setAdvanced: setAdvanced, setLevels: setLevels, reread: reread, clip: clip.Copy}
	page := kit.PageProps{
		Tabs: []kit.Tab{
			{ID: settingsTabAll, Title: w.T("Settings")},
			{ID: settingsTabFiles, Title: w.T("Files"), Count: settingsAttention(files.Value)},
		},
		Tab: tab, OnTab: setTab, Busy: run.Busy || (listed.Loading && listed.Ready),
	}
	if tab == settingsTabFiles {
		page.Close = open.Close
		return k.filesTab(page, files, strings.EqualFold(target, "check"))
	}
	page.Close = func() {
		if len(levels) <= 1 {
			open.Close()
			return
		}
		k.pop()
	}
	if pending || !listed.Ready {
		page.Title = w.T("Settings")
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}
	return k.level(page, top, found, listed.Loading)
})

// settingsFoundHeld is what a search found, with the words it looked for.
type settingsFoundHeld struct {
	query string
	hits  []*configv1.Hit
}

// settingsAim splits the view argument into the profile that a leading "@profile" word gives, and the section, setting, entry or
// words after it.
func settingsAim(argument string) (profile, target string) {
	argument = strings.TrimSpace(argument)
	if rest, ok := strings.CutPrefix(argument, "@"); ok {
		name, after, _ := strings.Cut(rest, " ")
		return strings.TrimSpace(name), strings.TrimSpace(after)
	}
	return "", argument
}

// settingsTabFor returns the tab an argument opens: the files tab for the words files and check, and the settings tab otherwise.
func settingsTabFor(target string) string {
	if strings.EqualFold(target, "files") || strings.EqualFold(target, "check") {
		return settingsTabFiles
	}
	return settingsTabAll
}

// settingsWatched returns the keys the view follows: for each setting it lists, the shortest section key that starts its key, since
// that changes with every setting under it, or the setting key itself when no section key starts it, then the keys file variables
// the check reports.
func settingsWatched(held *settingsIndex, listed *configv1.ListResponse, check *configv1.CheckResponse) []string {
	seen := map[string]bool{}
	var keys []string
	add := func(key string) {
		low := strings.ToLower(key)
		if key != "" && !seen[low] {
			seen[low] = true
			keys = append(keys, key)
		}
	}
	for _, setting := range listed.GetSettings() {
		if setting.GetEntryOf() != "" || setting.GetInternal() {
			continue
		}
		key := setting.GetKey()
		segments := icebath.KeySegments(key)
		for n := 1; n < len(segments); n++ {
			if prefix := icebath.SettingKey(segments[:n]...); held.section(prefix) != nil {
				key = prefix
				break
			}
		}
		add(key)
	}
	for _, variable := range append(slices.Clone(check.GetRequired()), check.GetOptional()...) {
		add(variable.GetName())
	}
	slices.Sort(keys)
	return keys
}

// settingsTop returns the level on top of the drill-down.
func settingsTop(levels []settingsLevel) settingsLevel {
	if len(levels) == 0 {
		return settingsLevel{at: settingsAreas}
	}
	return levels[len(levels)-1]
}

// push opens level over the one on top.
func (k settingsKit) push(level settingsLevel) {
	k.setLevels(func(at []settingsLevel) []settingsLevel {
		return append(slices.Clone(at), level)
	})
}

// pop goes back to the level under the one on top.
func (k settingsKit) pop() {
	k.setLevels(func(at []settingsLevel) []settingsLevel {
		if len(at) <= 1 {
			return at
		}
		return slices.Clone(at[:len(at)-1])
	})
}

// mark keeps key as the row chosen on the level on top.
func (k settingsKit) mark(key string) {
	k.setLevels(func(at []settingsLevel) []settingsLevel {
		n := len(at) - 1
		if n < 0 || at[n].chosen == key {
			return at
		}
		next := slices.Clone(at)
		next[n].chosen = key
		return next
	})
}

// focus starts the level on top over with the row key chosen, after a change gave the row its key.
func (k settingsKit) focus(key string) {
	k.setLevels(func(at []settingsLevel) []settingsLevel {
		n := len(at) - 1
		if n < 0 {
			return at
		}
		next := slices.Clone(at)
		next[n].chosen = key
		next[n].fresh++
		return next
	})
}

// searchFor opens a search for words over the level on top, instead of a search that shows.
func (k settingsKit) searchFor(words string) {
	k.setLevels(func(at []settingsLevel) []settingsLevel {
		next := slices.Clone(at)
		if settingsTop(next).at == settingsFound {
			next = next[:len(next)-1]
		}
		return append(next, settingsLevel{at: settingsFound, query: words})
	})
}

// level draws the level on top: its rows, the chosen row's detail and the keys that act on it.
func (k settingsKit) level(page kit.PageProps, top settingsLevel, found kit.Load[settingsFoundHeld], loading bool) m.Node {
	var hits []*configv1.Hit
	searching := top.at == settingsFound && (found.Value.query != top.query || found.Loading && !found.Ready)
	if top.at == settingsFound && found.Value.query == top.query {
		hits = found.Value.hits
	}
	rows, hidden := k.rows(top, hits)
	deep := hidden
	for _, row := range rows {
		if row.setting.GetAdvanced() && row.kind == settingsRowSetting {
			deep++
		}
	}
	page.Title, page.Note = k.heading(top, hidden)
	page.Actions = k.levelActions(top, deep)
	empty := k.empty(top, hidden, loading, searching, found.Problem)
	return m.Box(m.Props{Key: top.id(), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[settingsRow]{
		Page: page, ID: "settings", Items: rows, Choose: top.chosen, Empty: empty,
		Row: k.row, Detail: k.detail, Actions: k.actions,
		Chosen: func(row settingsRow) { k.mark(row.key) },
	}))
}

// heading returns the title of a level and the quiet line beside it: the titles above it, and how many advanced settings it hides.
func (k settingsKit) heading(top settingsLevel, hidden int) (title, note string) {
	w, h := k.w, k.held
	var parts []string
	switch top.at {
	case settingsAreas:
		title = w.T("Settings")
		if h.profile != "" {
			parts = append(parts, w.T("Profile %s", h.profile))
		}
		changed := int32(0)
		for _, area := range h.areas {
			changed += area.GetChanged()
		}
		if changed > 0 {
			parts = append(parts, w.N(changed, "%d setting changed", "%d settings changed", changed))
		}
	case settingsSection:
		section := h.section(top.key)
		title = cmp.Or(section.GetTitle(), top.key)
		parts = append(parts, strings.Join(section.GetTrail(), " › "))
	case settingsTable:
		table := h.setting(top.key)
		title = k.title(table)
		parts = append(parts, strings.Join(h.trail(table), " › "))
	case settingsEntry:
		table := h.setting(top.key)
		title = k.entryTitle(table, top.entry)
		parts = append(parts, strings.Join(append(h.trail(table), k.title(table)), " › "))
	case settingsFound:
		title = w.As("noun", "Search")
		parts = append(parts, w.T("Settings that match %s", top.query))
	}
	if hidden > 0 {
		parts = append(parts, w.N(hidden, "%d advanced setting hidden", "%d advanced settings hidden", hidden))
	}
	kept := slices.DeleteFunc(parts, func(part string) bool { return strings.TrimSpace(part) == "" })
	return title, strings.Join(kept, " · ")
}

// levelActions returns what the user can do on a level as a whole: search every setting, show or hide the advanced settings, add an
// entry to a table, delete the entry that shows.
func (k settingsKit) levelActions(top settingsLevel, deep int) []kit.Action {
	w := k.w
	acts := []kit.Action{{Key: "f", Title: w.T("find"), Run: k.find}}
	if deep > 0 && (top.at == settingsSection || top.at == settingsEntry) {
		title := w.T("show advanced")
		if k.advanced {
			title = w.T("hide advanced")
		}
		acts = append(acts, kit.Action{Key: "v", Title: title, Run: func() { k.setAdvanced(!k.advanced) }})
	}
	switch top.at {
	case settingsTable:
		if table := k.held.setting(top.key); table != nil && !table.GetCustom() {
			acts = append(acts, kit.Action{Key: "n", Title: w.T("add"), Off: table.GetLocked(), Run: func() { k.addEntry(table) }})
		}
	case settingsEntry:
		if table := k.held.setting(top.key); table != nil && !table.GetCustom() {
			name := top.entry
			acts = append(acts, kit.Action{Key: "D", Title: w.T("delete entry"), Danger: true, Off: table.GetLocked(),
				Run: func() { k.deleteEntry(table, name, true) }})
		}
	}
	return acts
}

// empty returns what a level with no rows says.
func (k settingsKit) empty(top settingsLevel, hidden int, loading, searching bool, problem string) kit.EmptyProps {
	w := k.w
	switch top.at {
	case settingsSection:
		if hidden > 0 {
			return kit.EmptyProps{Title: w.T("Only advanced settings"), About: w.T("This section has only advanced settings."),
				Action: &kit.Action{Title: w.T("Show them"), Run: func() { k.setAdvanced(true) }}}
		}
		return kit.EmptyProps{Title: w.T("Nothing to change here"), About: k.held.section(top.key).GetDescription()}
	case settingsTable:
		table := k.held.setting(top.key)
		empty := kit.EmptyProps{Title: w.T("Nothing in %s yet", k.title(table)), About: table.GetDescription()}
		if table != nil && !table.GetCustom() && table.GetLocked() == "" {
			empty.Action = &kit.Action{Title: w.T("Add %s", cmp.Or(table.GetEntry().GetNoun(), w.T("an entry"))), Run: func() { k.addEntry(table) }}
		}
		return empty
	case settingsEntry:
		return kit.EmptyProps{Loading: loading, Title: w.T("No fields"), About: w.T("This entry declares nothing to set.")}
	case settingsFound:
		return kit.EmptyProps{Loading: searching && problem == "", Problem: problem, Title: w.T("Nothing matches %s", top.query),
			About: w.T("Try other words, or look through the areas.")}
	}
	return kit.EmptyProps{Title: w.T("No settings"), About: w.T("The server has no settings for this profile.")}
}

// find asks for words and searches every section and setting for them.
func (k settingsKit) find() {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Find settings"), Hint: w.T("Words to look for"), Action: w.T("Find"), Close: close,
			Submit: func(_ context.Context, words string) error {
				if words = strings.TrimSpace(words); words != "" {
					k.searchFor(words)
				}
				return nil
			}})
	})
}

// goTo opens the section or the setting a search found: its level over the search, with the setting chosen.
func (k settingsKit) goTo(hit *configv1.Hit) {
	key := hit.GetKey()
	if setting := k.held.setting(key); hit.GetCustom() && setting != nil {
		k.visit(setting.GetDomain(), setting.GetSlash())
		return
	}
	over := func(aimed settingsAimed) {
		if aimed.advanced {
			k.setAdvanced(true)
		}
		k.push(settingsTop(aimed.levels))
	}
	if aimed, ok := k.held.aim(key); ok {
		over(aimed)
		return
	}
	k.run.Do(k.w.T("Settings"), func(ctx context.Context, _ core.Conn) error {
		over(k.held.look(ctx, k.app, k.profile, key))
		return nil
	})
}
