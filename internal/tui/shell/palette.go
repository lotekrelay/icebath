package shell

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// typing is how long the palette waits for more typing before it asks the server.
const typing = 180 * time.Millisecond

// foundMost is how many settings and how many chats a search shows.
const foundMost = 12

// palette finds pages, settings, chats and commands.
var palette = component.New(func(c *state.Ctx, w *window) element.Node {
	if !state.Use(c, w.open).palette {
		return nil
	}
	return finder(w)
})

var finder = component.New(func(c *state.Ctx, w *window) element.Node {
	query, setQuery := state.UseState(c, "")
	words := strings.TrimSpace(query)
	asked := state.UseDebounce(c, words, typing)
	settings, titles, chats := useSearch(c, asked)
	commands := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*slashv1.Command, error) {
		listed, err := slashv1connect.NewSlashServiceClient(conn).List(ctx, &slashv1.ListRequest{Surface: icebath.KindTUI})
		return listed.GetCommands(), err
	})
	newest, _ := recent(c).Value()
	slash, _ := commands.Value()

	var all []component.Command
	if words == "" {
		all = slices.Concat(w.waitingRows(c), w.recentRows(c), chatRows(Nav{w}, newest), w.placeRows())
	} else {
		all = slices.Concat(ranked(w.pageRows(slash), words), ranked(windowRows(c), words),
			settingRows(Nav{w}, settings), brokenRow("Settings", settings), foundRows(Nav{w}, titles, chats), brokenRow("Chats", titles),
			brokenRow("Messages", chats),
			ranked(w.slashRows(slash), words), brokenRow("Commands", commands))
	}
	busy := words != "" && (asked != words || settings.Phase() == link.Loading || titles.Phase() == link.Loading || chats.Phase() == link.Loading)
	if all == nil {
		all = []component.Command{} // Without a list the palette shows every command there is, and nothing was found.
	}
	return ui.Palette(component.CommandPaletteProps{
		Label: "Search", Open: state.Bind(true, func(on bool) { w.open.Set(overlays{palette: on}) }), Commands: all, Grouped: true, MaxRows: 14,
		Filter: component.Filter{Query: state.Bind(query, setQuery), Manual: true, Loading: busy, Placeholder: "Pages, settings, chats and commands"},
	})
})

// useSearch is a hook that asks the server for the settings, the chats whose name or first message holds the words, and the chats that hold
// them anywhere.
func useSearch(c *state.Ctx, words string) (link.Data[[]*configv1.Hit], link.Data[[]*sessionsv1.Session], link.Data[[]*sessionsv1.Hit]) {
	settings := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*configv1.Hit, error) {
		if words == "" {
			return nil, nil
		}
		found, err := configv1connect.NewConfigServiceClient(conn).Find(ctx, &configv1.FindRequest{Query: words})
		return found.GetHits(), err
	}, words)
	titles := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Session, error) {
		if words == "" {
			return nil, nil
		}
		listed, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Search: words, Limit: foundMost}})
		return listed.GetSessions(), err
	}, words)
	chats := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Hit, error) {
		if words == "" {
			return nil, nil
		}
		found, err := sessionsv1connect.NewSessionServiceClient(conn).Search(ctx, &sessionsv1.SearchRequest{Query: words, Limit: 4 * foundMost})
		return found.GetHits(), err
	}, words)
	return settings, titles, chats
}

// brokenRow says that a search failed, so its results never pass for none.
func brokenRow[T any](what string, found link.Data[T]) []component.Command {
	if found.Err() == nil {
		return nil
	}
	return []component.Command{{ID: "broken:" + what, Label: what + " could not be searched", Description: link.Sentence(found.Err()),
		Group: what, Run: found.Reload}}
}

// ranked returns the rows that hold every word, those with it in their name first. A description counts only for whole words, so loose
// matches do not fill the list.
func ranked(rows []component.Command, words string) []component.Command {
	type scored struct {
		component.Command
		score int
	}
	var kept []scored
	for _, row := range rows {
		label, all := strings.ToLower(row.Label), strings.ToLower(strings.Join(row.Keywords, " "))
		score, fits := 0, true
		for _, word := range strings.Fields(strings.ToLower(words)) {
			switch {
			case strings.HasPrefix(strings.TrimPrefix(label, "/"), strings.TrimPrefix(word, "/")):
				score += 8
			case strings.Contains(label, word):
				score += 4
			case strings.Contains(all, word):
				score += 2
			case strings.Contains(" "+strings.ToLower(row.Description)+" ", " "+word+" "):
				score++
			default:
				fits = false
			}
		}
		if fits {
			kept = append(kept, scored{row, score})
		}
	}
	slices.SortStableFunc(kept, func(a, b scored) int { return b.score - a.score })
	found := make([]component.Command, len(kept))
	for i, row := range kept {
		found[i] = row.Command
	}
	return found
}

// windowRows are the commands of the page on screen and of the window.
func windowRows(c *state.Ctx) []component.Command {
	var all []component.Command
	for _, k := range ui.Commands(c) {
		if k.Run != nil && k.Label != "Search" {
			k.Group = cmp.Or(k.Group, "This page")
			all = append(all, k)
		}
	}
	return all
}

func (w *window) waitingRows(c *state.Ctx) []component.Command {
	var all []component.Command
	for _, r := range state.Use(c, w.link.Waiting()) {
		all = append(all, component.Command{ID: r.Key, Label: ask(r), Group: "Waiting for you", Run: func() { w.ask(r.Key) }})
	}
	return all
}

func (w *window) recentRows(c *state.Ctx) []component.Command {
	var all []component.Command
	for _, page := range state.Use(c, w.history).recent {
		if page != w.history.Get().at().page && len(all) < 5 {
			all = append(all, component.Command{ID: "recent:" + page.ID, Label: page.Title, Description: w.registry.of[page.ID].Title,
				Group: "Recent pages", Run: func() { Nav{w}.Go(page.ID) }})
		}
	}
	return all
}

func (w *window) placeRows() []component.Command {
	var all []component.Command
	for _, place := range w.registry.places {
		var pages []string
		for _, page := range place.Pages {
			pages = append(pages, page.Title)
		}
		all = append(all, component.Command{ID: "place:" + place.ID, Label: place.Title, Description: strings.Join(pages, ", "), Group: "Places",
			Run: func() { Nav{w}.Go(place.Pages[0].ID) }})
	}
	return all
}

// pageRows lists every page with the slash command that opens it.
func (w *window) pageRows(slash []*slashv1.Command) []component.Command {
	lines := map[*Page][]string{}
	for _, k := range slash {
		if page, _, ok := w.registry.resolve(k.GetUiAction()); ok && opensPage(k) {
			lines[page] = append(lines[page], "/"+k.GetName())
		}
	}
	var all []component.Command
	for _, page := range w.registry.pages {
		row := component.Command{ID: "page:" + page.ID, Label: page.Title, Description: w.registry.of[page.ID].Title, Group: "Pages",
			Keywords: slices.Concat(page.Aliases, page.Targets, lines[page]), Run: func() { Nav{w}.Go(page.ID) }}
		if own := "/" + page.ID; slices.Contains(lines[page], own) {
			row.Badge = own
		} else if len(lines[page]) > 0 {
			row.Badge = lines[page][0]
		}
		all = append(all, row)
	}
	return all
}

// opensPage reports whether a command is another way to a page. The command of a widget is not: the page that shows widgets opens on the
// widget only through what the server answers the command with.
func opensPage(k *slashv1.Command) bool {
	return k.GetUiAction() != nil && k.GetUiAction().GetKind() != slashv1.UiActionKind_UI_ACTION_KIND_OPEN_WIDGET
}

// slashRows lists the commands that no page takes. The conversation answers them.
func (w *window) slashRows(slash []*slashv1.Command) []component.Command {
	var all []component.Command
	for _, k := range slash {
		if _, _, taken := w.registry.resolve(k.GetUiAction()); taken && opensPage(k) {
			continue
		}
		line := "/" + k.GetName()
		run := line
		if k.GetArgumentRequired() {
			run += " "
		}
		all = append(all, component.Command{ID: line, Label: line, Description: k.GetHelp(), Group: cmp.Or(k.GetGroup(), "Commands"),
			Keywords: k.GetAliases(), Run: func() { Nav{w}.Say(run) }})
	}
	return all
}

func chatRows(nav Nav, chats []*sessionsv1.Session) []component.Command {
	var all []component.Command
	for _, chat := range chats {
		if nav.w.registry.console != nil {
			all = append(all, component.Command{ID: "chat:" + chat.GetId(), Label: called(chat), Description: chat.GetDirectory(), Group: "Recent chats",
				Run: func() { nav.Chat(chat.GetProfile(), chat.GetId()) }})
		}
	}
	return all
}

// settingRows lists the settings and sections the server found, by the rank it gives them: an exact title first.
func settingRows(nav Nav, found link.Data[[]*configv1.Hit]) []component.Command {
	hits, _ := found.Value()
	hits = slices.SortedStableFunc(slices.Values(hits), func(a, b *configv1.Hit) int { return int(a.GetRank() - b.GetRank()) })
	var all []component.Command
	for _, hit := range hits[:min(len(hits), foundMost)] {
		if _, ok := nav.w.registry.Area(hit.GetKey()); ok {
			all = append(all, component.Command{ID: "setting:" + hit.GetKey(), Label: hit.GetTitle(), Description: hit.GetDescription(), Group: "Settings",
				Run: func() { nav.Setting(hit.GetKey()) }})
		}
	}
	return all
}

// foundRows lists the chats that hold the words, those with them in the name first and each chat once.
func foundRows(nav Nav, named link.Data[[]*sessionsv1.Session], said link.Data[[]*sessionsv1.Hit]) []component.Command {
	chats, _ := named.Value()
	hits, _ := said.Value()
	var all []component.Command
	seen := map[string]bool{}
	for _, chat := range chats {
		if nav.w.registry.console != nil {
			seen[chat.GetId()] = true
			all = append(all, component.Command{ID: "hit:" + chat.GetId(), Label: called(chat), Description: chat.GetPreview(), Group: "Chats",
				Run: func() { nav.Chat(chat.GetProfile(), chat.GetId()) }})
		}
	}
	plain := strings.NewReplacer(">>>", "", "<<<", "", "\n", " ")
	for _, hit := range hits {
		if nav.w.registry.console == nil || seen[hit.GetSessionId()] || len(all) == foundMost {
			continue
		}
		seen[hit.GetSessionId()] = true
		all = append(all, component.Command{ID: "hit:" + hit.GetSessionId(), Label: cmp.Or(hit.GetTitle(), "Untitled chat"),
			Description: plain.Replace(hit.GetSnippet()), Group: "Chats",
			Run: func() { nav.Chat("", hit.GetSessionId()) }})
	}
	return all
}
