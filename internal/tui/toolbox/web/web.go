// Package web is the Web search page of the Toolbox: the services that search the web and read pages for the agent.
package web

import (
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	webv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1/webv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "web", Title: "Web search", Aliases: []string{"search the web", "read pages", "search engine"},
		Areas: []string{"web", "tools.web", "tools.x_search"},
		View:  func(v shell.Visit) element.Node { return view(v) }}
}

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	return ui.Parts("Web search", kit.UseTabs(c, v, "main", func(shell.Visit) string { return "main" }),
		ui.Part{ID: "main", Label: "Services", Content: kit.Tab("main", services())},
		settingsform.Part("web", v))
})

// choice is a service to use for something, or a plan of it.
type choice struct {
	backend string
	use     webv1.Use
	plan    string
}

var services = component.View(func(c *state.Ctx) element.Node {
	l, nav := state.Use(c, link.Current), state.Use(c, shell.Current)
	signing, sign := state.UseState(c, "") // The kind of provider to sign in to.
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*webv1.ListResponse, error) {
		return webv1connect.NewWebServiceClient(conn).List(ctx, &webv1.ListRequest{})
	})
	choose := link.Do(c, link.Act[choice]{Name: "Choose the web service",
		Done: func(choice, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, x choice) (link.Outcome, error) {
			done, err := webv1connect.NewWebServiceClient(conn).Choose(ctx, &webv1.ChooseRequest{Backend: x.backend, Use: x.use, Plan: x.plan})
			return link.Did(done.GetNote()), err
		}})
	var dialog element.Node
	if signing != "" {
		dialog = signin.Dialog(signin.DialogProps{Close: func() { sign("") }, Props: signin.Props{Subject: icebath.SignInSubject{Kind: icebath.SignInProviderKind, Name: signing},
			Done: func(*icebath.SignedIn) { listed.Reload() }}})
	}
	return element.Fragment(dialog, ui.Show(listed, func(all *webv1.ListResponse) element.Node {
		var page []ui.Command
		if chosen(all) {
			page = append(page, ui.Do("Back to automatic", "a", choose, choice{use: webv1.Use_USE_BOTH}))
		}
		mark := ui.Good
		if !all.GetAvailable() {
			mark = ui.Failed
		}
		return ui.Page([]element.Node{ui.Status(mark, all.GetServing()), ui.Buttons(false, page...)}, ui.Browse(ui.Browser[*webv1.Backend]{
			Label: "Web services", Items: ordered(all.GetBackends()), Key: (*webv1.Backend).GetName, Page: page, Group: group, Row: row,
			Text: func(b *webv1.Backend) string { return b.GetDescription() },
			Commands: func(b *webv1.Backend) []ui.Command {
				return slices.Concat(commands(b, choose), needs(b, nav, l, sign))
			},
			Detail: detail}))
	}))
})

// chosen reports whether a service is chosen for anything, and not left to the server, which has words of its own for that in the setting.
func chosen(all *webv1.ListResponse) bool {
	return slices.ContainsFunc(all.GetBackends(), func(b *webv1.Backend) bool {
		return slices.Contains([]string{all.GetBackend(), all.GetSearchBackend(), all.GetExtractBackend()}, b.GetName())
	})
}

// ordered puts what serves now first, then what can, and keeps the server's order within each.
func ordered(all []*webv1.Backend) []*webv1.Backend {
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b *webv1.Backend) int { return rank(a) - rank(b) })
	return all
}

func rank(b *webv1.Backend) int {
	switch {
	case b.GetSearching() || b.GetReading():
		return 0
	case b.GetUsable():
		return 1
	}
	return 2
}

func group(b *webv1.Backend) string {
	return []string{"In use", "Can be used", "Needs something first"}[rank(b)]
}

func row(b *webv1.Backend) ui.Row {
	r := ui.Row{Name: kit.Plain(b.GetTitle()), About: kit.Plain(b.GetDescription()), Status: b.GetState()}
	switch {
	case rank(b) == 0 && !b.GetUsable():
		r.State = ui.Failed
	case rank(b) == 0:
		r.State = ui.Good
	case rank(b) == 2:
		r.State = ui.Off
	}
	return r
}

// commands returns the uses a service can be chosen for, and its other plans.
func commands(b *webv1.Backend, choose link.Doing[choice, struct{}]) []ui.Command {
	var all []ui.Command
	if !b.GetUsable() {
		return nil
	}
	name, turns := b.GetName(), b.GetRotating() // One that takes turns can still be chosen to do it alone.
	if b.GetSearch() && b.GetExtract() && (turns || !b.GetSearching() || !b.GetReading()) {
		all = append(all, ui.Do("Use for both", "b", choose, choice{backend: name, use: webv1.Use_USE_BOTH}))
	}
	if b.GetSearch() && (turns || !b.GetSearching()) {
		all = append(all, ui.Do("Use for searching", "s", choose, choice{backend: name, use: webv1.Use_USE_SEARCH}))
	}
	if b.GetExtract() && (turns || !b.GetReading()) {
		all = append(all, ui.Do("Use for reading pages", "r", choose, choice{backend: name, use: webv1.Use_USE_PAGES}))
	}
	now := plan(b)
	for _, p := range b.GetPlans() {
		if now != "" && p.GetTier() != "" && p.GetTier() != now && (b.GetReady() || p.GetNeeds() == webv1.Needs_NEEDS_NOTHING) {
			all = append(all, ui.Do("Use the "+strings.ToLower(p.GetTitle()), "p", choose, choice{backend: name, plan: p.GetTier()}))
			break
		}
	}
	return all
}

// plan returns the tier of the plan a service works on. Left to itself it pays once it has what it needs for that.
func plan(b *webv1.Backend) string {
	switch {
	case len(b.GetPlans()) < 2 || !b.GetUsable():
		return ""
	case b.GetTier() != "auto":
		return b.GetTier()
	case b.GetReady():
		return "paid"
	}
	return "free"
}

// needs returns what gives a service what it lacks: its key or its address in the settings, or a sign-in.
func needs(b *webv1.Backend, nav shell.Nav, l *link.Link, sign func(string)) []ui.Command {
	var all []ui.Command
	has := func(label string) bool {
		return slices.ContainsFunc(all, func(k ui.Command) bool { return k.Label == label })
	}
	add := func(label, key string, run func()) {
		if !has(label) {
			all = append(all, ui.Can(label, key, run))
		}
	}
	for _, p := range b.GetPlans() {
		switch p.GetNeeds() {
		case webv1.Needs_NEEDS_API_KEY:
			add("Set its API key", "y", func() { nav.Setting(p.GetKey()) })
		case webv1.Needs_NEEDS_ADDRESS:
			add("Set its address", "y", func() { nav.Setting(p.GetKey()) })
		case webv1.Needs_NEEDS_SIGN_IN:
			if p.GetSignIn() != "" {
				add("Sign in", "i", func() { sign(p.GetSignIn()) })
			}
		}
		if p.GetLink() != "" {
			add("Get what it needs", "o", func() { l.Follow(p.GetLink()) })
		}
	}
	if b.GetSection() != "" && len(all) == 0 {
		add("Its settings", "y", func() { nav.Setting(b.GetSection()) })
	}
	return all
}

func detail(b *webv1.Backend) element.Node {
	does, now := uses(b.GetSearch(), b.GetExtract()), uses(b.GetSearching(), b.GetReading())
	facts := []ui.Fact{{Label: "What it can do", Value: does}}
	if now != "" && now != does {
		facts = append(facts, ui.Fact{Label: "Does for the agent", Value: now, State: ui.Good})
	}
	if b.GetRotating() {
		facts = append(facts, ui.Fact{Label: "Automatic", Value: "Takes its turn with the other free services"})
	}
	if b.GetExplicit() {
		facts = append(facts, ui.Fact{Label: "Automatic", Value: "Never, only when you choose it"})
	}
	for i, p := range b.GetPlans() {
		f := ui.Fact{Value: p.GetTitle()}
		if i == 0 {
			f.Label = "Plans"
		}
		if p.GetTier() != "" && p.GetTier() == plan(b) {
			f.State = ui.Good
			f.Notes = append(f.Notes, "In use")
		}
		for _, note := range []string{p.GetBadge(), p.GetDescription(), wants(p)} {
			if note != "" {
				f.Notes = append(f.Notes, note)
			}
		}
		facts = append(facts, f)
	}
	return kit.Stack(component.Text(kit.Plain(b.GetDescription()), ui.Prose), ui.Sheet(facts...))
}

// uses says what a service does in words, and nothing when it does neither.
func uses(searches, reads bool) string {
	switch {
	case searches && reads:
		return "Searches and reads pages"
	case searches:
		return "Searches"
	case reads:
		return "Reads pages"
	}
	return ""
}

// wants says what a plan needs.
func wants(p *webv1.Plan) string {
	return map[webv1.Needs]string{webv1.Needs_NEEDS_API_KEY: "Needs an API key", webv1.Needs_NEEDS_ADDRESS: "Needs the address of your server",
		webv1.Needs_NEEDS_SIGN_IN: "Needs a sign-in", webv1.Needs_NEEDS_NOTHING: "Needs nothing"}[p.GetNeeds()]
}
