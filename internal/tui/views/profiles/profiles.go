// Package profiles has the views for profiles, languages, the server and PATH. They manage the profiles in the settings folder with
// their launchers, personas and distributions, the window's language, the server for each profile's clients, and how shells find icebath.
package profiles

import (
	"context"
	"strings"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The view IDs.
const (
	viewProfiles = "profiles"
	viewLanguage = "language"
	viewServer   = "server"
	viewPath     = "path"
)

// Views returns this package's views.
func Views() []kit.View {
	group := kit.T("Settings")
	return []kit.View{
		{
			ID: viewProfiles, Title: kit.T("Profiles"), Group: group,
			About:    kit.T("Separate sets of settings, keys and sessions, and this window's current profile"),
			Aliases:  []string{"launchers", "export"},
			Keywords: []string{"profile", "switch", "persona", "soul", "distribution", "import", "alias", "launcher", "archive"},
			Render:   func(arg string) element.Node { return profilesView(arg) },
		},
		{
			ID: viewLanguage, Title: kit.T("Language"), Group: group,
			About:    kit.T("This window's language and all available translations"),
			Keywords: []string{"languages", "translation", "translate", "locale", "catalog"},
			Render:   func(arg string) element.Node { return languageView(strings.TrimSpace(arg)) },
		},
		{
			ID: viewServer, Title: kit.T("Server"), Group: group,
			About:    kit.T("This window's server, and how to connect to another server"),
			Keywords: []string{"remote", "connect", "link", "password", "address", "viewers", "machine", "capabilities"},
			Render:   func(arg string) element.Node { return serverView(arg) },
		},
		{
			ID: viewPath, Title: kit.T("PATH"), Group: group,
			About:    kit.T("How shells on the server's computer find icebath"),
			Keywords: []string{"shell", "path", "setup", "bin"},
			Render:   func(arg string) element.Node { return pathView(strings.TrimSpace(arg)) },
		},
	}
}

// service returns the client for the server's profile service.
func service(env *kit.Env) profilev1connect.ProfileServiceClient {
	return profilev1connect.NewProfileServiceClient(env.Conn())
}

// The pages in the profiles view.
const (
	pageTabs    = ""
	pageProfile = "profile"
	pageCreate  = "create"
	pageInstall = "install"
)

// The tabs in the profiles view and on a profile's page.
const (
	tabList         = "profiles"
	tabLaunchers    = "launchers"
	tabCleanup      = "cleanup"
	tabOverview     = "overview"
	tabPersona      = "persona"
	tabOptions      = "options"
	tabDistribution = "distribution"
	tabExport       = "export"
)

// place is a location in the profiles view.
type place struct {
	page    string // pageTabs, or one of the other pages
	tab     string // Tab to start on, in the view or on a profile's page
	name    string // Profile or launcher to show. Empty on a profile's page means the window's profile.
	create  draft  // Initial values for a new profile
	install source // Distribution to install
}

// parse reads the view's argument: the arguments for /profiles, /launchers or /export, or a profile's name.
func parse(arg string) place {
	var words []string
	flags := map[string]bool{}
	from := ""
	fields := strings.Fields(arg)
	for i := 0; i < len(fields); i++ {
		word := strings.Trim(fields[i], `"'`)
		flag, ok := strings.CutPrefix(word, "--")
		if !ok {
			words = append(words, word)
			continue
		}
		name, value, given := strings.Cut(flag, "=")
		flags[name] = true
		if name == "from" {
			if !given && i+1 < len(fields) {
				i++
				value = strings.Trim(fields[i], `"'`)
			}
			from = value
		}
	}
	word := func(n int) string {
		if n < len(words) {
			return strings.TrimPrefix(words[n], "@")
		}
		return ""
	}
	switch strings.ToLower(word(0)) {
	case "", "list", "help":
		return place{tab: tabList}
	case "launchers":
		return place{tab: tabLaunchers}
	case "add", "remove":
		return place{tab: tabLaunchers, name: kit.Or(word(2), word(1))}
	case "export", "save":
		return place{page: pageProfile, tab: tabExport, name: word(1)}
	case "show", "start", "rename", "delete", "switch":
		return place{page: pageProfile, tab: tabOverview, name: word(1)}
	case "update":
		return place{page: pageProfile, tab: tabDistribution, name: word(1)}
	case "create":
		d := draft{Name: word(1), From: from, Channels: flags["channels"], Sync: flags["sync-imports"], NoSkills: flags["no-skills"]}
		switch {
		case flags["all"]:
			d.Start = startAll
		case flags["clone"] || from != "":
			d.Start = startSettings
		}
		switch {
		case flags["no-credentials"]:
			d.SignIns = signInsNone
		case flags["isolated"]:
			d.SignIns = signInsCopy
		}
		return place{page: pageCreate, create: d}
	case "install":
		address := ""
		if len(words) > 1 {
			address = words[1]
		}
		return place{page: pageInstall, install: source{address: address, name: word(2)}}
	}
	return place{page: pageProfile, tab: tabOverview, name: word(0)}
}

// profilesView shows the profiles tabs, or the page that its argument selects.
var profilesView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at := parse(arg)
	home := func() { env.Open(viewProfiles, "") }
	back := kit.Action{Label: kit.T("All profiles"), Key: "b", Do: home}
	switch at.page {
	case pageProfile:
		return profilePage(pageProps{name: at.name, tab: at.tab, leave: home, home: true})
	case pageCreate:
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{back}},
			creator(creatorProps{start: at.create, done: func(name string) { env.Open(viewProfiles, "show "+name) }}))
	case pageInstall:
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{back}},
			installer(installerProps{start: at.install, done: func(name string) { env.Open(viewProfiles, "show "+name) }}))
	}
	return tabsView(at)
})

// tabsView shows the profile list, the launcher list and the unfinished cleanup.
var tabsView = component.New(func(c *state.Ctx, at place) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*profilev1.ListResponse, error) {
		return service(env).List(ctx, &profilev1.ListRequest{})
	})
	launchers := kit.UseQuery(c, func(ctx context.Context) (*profilev1.AliasesResponse, error) {
		return service(env).Aliases(ctx, &profilev1.AliasesRequest{})
	})
	reload := func() {
		listed.Reload()
		launchers.Reload()
	}
	left := leftovers(listed.Value)
	return kit.Body(kit.BodyProps{}, kit.Tabs(at.tab,
		kit.Tab{ID: tabList, Label: kit.T("Profiles"), Badge: count(len(listed.Value.GetProfiles())),
			Content: listTab(listProps{listed: listed, reload: reload})},
		kit.Tab{ID: tabLaunchers, Label: kit.T("Launchers"), Badge: count(len(launchers.Value.GetAliases())),
			Content: launchersTab(launchersProps{listed: launchers, profiles: listed.Value.GetProfiles(), name: at.name, reload: reload})},
		kit.Tab{ID: tabCleanup, Label: kit.T("Unfinished cleanup"), Badge: count(len(left)),
			Content: cleanupTab(cleanupProps{listed: listed, left: left, reload: reload})},
	))
})
