// Package extensions has the views for extending icebath: a profile's extensions with their catalog, packs and projects, the
// widgets that extensions and the server show, and the agent's tools.
package extensions

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"

	icebath "github.com/lotekrelay/icebath-server/v2"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	group := kit.T("Extensions")
	return []kit.View{
		{
			ID: "extensions", Title: kit.T("Extensions"), Group: group,
			About:    kit.T("Find, install and manage extensions, packs and project extensions"),
			Aliases:  []string{"extension", "plugins"},
			Keywords: []string{"plugin", "catalog", "pack", "install", "update", "idle tasks", "add-on"},
			Render:   func(arg string) element.Node { return root(arg) },
		},
		{
			ID: kit.WidgetView, Title: kit.T("Widget"), Group: group,
			About:    kit.T("Small live views from extensions and icebath, such as the weather"),
			Keywords: []string{"widgets", "weather", "ticker", "pet"},
			Render:   func(arg string) element.Node { return widgetRoot(arg) },
		},
		{
			ID: "tools", Title: kit.T("Tools"), Group: group,
			About:    kit.T("See what the agent can do and where"),
			Keywords: []string{"toolset", "tool search", "place", "saved output", "environment"},
			Render:   func(arg string) element.Node { return toolsRoot(arg) },
		},
	}
}

// desk is the context that the package's views share: the client, and the profile from the view's argument.
type desk struct {
	env     *kit.Env
	profile string // Empty means the window's profile
}

func (d desk) api() extensionsv1connect.ExtensionServiceClient {
	return extensionsv1connect.NewExtensionServiceClient(d.env.Conn())
}

func (d desk) widgets() extensionsv1connect.WidgetServiceClient {
	return extensionsv1connect.NewWidgetServiceClient(d.env.Conn())
}

func (d desk) tools() toolsv1connect.ToolServiceClient {
	return toolsv1connect.NewToolServiceClient(d.env.Conn())
}

func (d desk) signIns() signinv1connect.SignInServiceClient {
	return signinv1connect.NewSignInServiceClient(d.env.Conn())
}

// open opens another view for the desk's profile.
func (d desk) open(view, arg string) {
	if d.profile != "" {
		arg = strings.TrimSpace("@" + d.profile + " " + arg)
	}
	d.env.Open(view, arg)
}

// about returns a view's description, and mentions the profile if the view shows a different one from the window.
func (d desk) about(said string) string {
	if d.profile != "" {
		return said + " " + kit.T("This page shows the profile %s.", d.profile)
	}
	return said
}

// splitProfile splits an argument into the profile from a leading @name and the rest.
func splitProfile(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}

// place is the starting point in the extensions view: one of its tabs, or a page.
type place struct {
	Page string // A page constant. Empty means the tabs.
	Tab  string // Tab to start on
	Ref  string // The extension, source, path or names that the page or tab shows
}

// The view's pages.
const (
	pageExtension = "extension"
	pageProject   = "project"
	pageReview    = "review"
	pagePack      = "pack"
	pagePresence  = "presence"
	pageValidate  = "validate"
)

// The tabs in the view and on an extension's page.
const (
	tabInstalled = "installed"
	tabCatalog   = "catalog"
	tabUpdates   = "updates"
	tabPacks     = "packs"
	tabProject   = "project"
	tabIdle      = "idle"
	tabSignIns   = "signins"
	tabEvents    = "events"
	tabOverview  = "overview"
)

// parse reads the /extensions argument: a verb and its arguments, an extension's name, or a source to install.
func parse(arg string) place {
	arg = strings.TrimSpace(arg)
	verb, rest, _ := strings.Cut(arg, " ")
	rest = strings.TrimSpace(rest)
	first, more, _ := strings.Cut(rest, " ")
	more = strings.TrimSpace(more)
	switch strings.ToLower(verb) {
	case "", "list", "help", "doctor":
		return place{Tab: tabInstalled}
	case "catalog":
		return place{Tab: tabCatalog}
	case "install", "add":
		if first == "" {
			return place{Tab: tabCatalog}
		}
		return place{Page: pageReview, Ref: first}
	case "updates":
		return place{Tab: tabUpdates}
	case "update":
		if first == "" || strings.EqualFold(first, "all") {
			return place{Tab: tabUpdates}
		}
		return place{Page: pageExtension, Ref: first}
	case "show", "on", "off", "remove", "verify", "restart":
		if first == "" {
			return place{Tab: tabInstalled}
		}
		return place{Page: pageExtension, Tab: tabOverview, Ref: first}
	case "idle":
		if first == "" {
			return place{Tab: tabIdle}
		}
		return place{Page: pageExtension, Tab: tabIdle, Ref: first}
	case "signins", "signin", "signout", "refresh":
		if first == "" {
			return place{Tab: tabSignIns}
		}
		name, _, _ := strings.Cut(first, ":")
		return place{Page: pageExtension, Tab: tabSignIns, Ref: name}
	case "presence":
		return place{Page: pagePresence, Ref: rest}
	case "validate":
		return place{Page: pageValidate, Ref: rest}
	case "pack", "packs":
		switch strings.ToLower(first) {
		case "", "list", "export", "remove":
			return place{Tab: tabPacks}
		case "show", "install":
			source, _, _ := strings.Cut(more, " ")
			if source == "" {
				return place{Tab: tabPacks}
			}
			return place{Page: pagePack, Ref: source}
		}
		return place{Page: pagePack, Ref: first}
	case "project", "projects":
		name, _, _ := strings.Cut(more, " ")
		if name == "" {
			return place{Tab: tabProject}
		}
		return place{Page: pageProject, Ref: name}
	}
	return place{Page: pageExtension, Tab: tabOverview, Ref: verb}
}

// useRelay runs a stream that emits values, and returns the latest value with a function that replaces it. A view uses the function
// to show the answer to its own call while it follows the same data.
func useRelay[V any](c *state.Ctx, run func(ctx context.Context, emit func(V)) error, deps ...any) (kit.Query[V], func(V)) {
	out := state.UseMemo(c, func() *atomic.Pointer[func(V)] { return &atomic.Pointer[func(V)]{} }, state.OnMount)
	got := kit.UseStream(c, func(ctx context.Context, emit func(V)) error {
		out.Store(&emit)
		err := run(ctx, emit)
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, deps...)
	return got, func(v V) {
		if emit := out.Load(); emit != nil {
			(*emit)(v)
		}
	}
}

// installed is a profile's extension list, kept up to date.
type installed struct {
	kit.Query[*extensionsv1.ListResponse]
	again func(ctx context.Context) error // Fetches the list right away
}

// find returns the extension with the given name, or nil.
func (i installed) find(name string) *extensionsv1.Extension {
	for _, e := range i.Value.GetExtensions() {
		if strings.EqualFold(e.GetName(), name) {
			return e
		}
	}
	return nil
}

// useInstalled follows a profile's extensions. The server sends the whole list again whenever anything about it changes.
func useInstalled(c *state.Ctx, d desk) installed {
	got, put := useRelay(c, func(ctx context.Context, emit func(*extensionsv1.ListResponse)) error {
		return d.env.Client.FollowExtensions(ctx, icebath.ListFollow{Profile: d.profile}, emit)
	}, d.profile)
	return installed{Query: got, again: func(ctx context.Context) error {
		answer, err := d.api().List(ctx, &extensionsv1.ListRequest{Profile: d.profile})
		if err == nil {
			put(answer)
		}
		return err
	}}
}

// root is the extensions view: its tabs, or the page from its argument.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	profile, rest := splitProfile(arg)
	d := desk{env: kit.Use(c), profile: profile}
	at, goTo := state.UseState(c, parse(rest))
	sent := state.UseRef(c, false)
	doctor := strings.EqualFold(strings.SplitN(rest+" ", " ", 2)[0], "doctor")
	state.UseEffect(c, func() state.Cleanup {
		// The extension checks are part of the doctor, which has its own view. The user returns here from it.
		if doctor && !sent.Current {
			sent.Current = true
			d.open("doctor", strings.TrimSpace("extensions "+strings.TrimSpace(rest[len("doctor"):])))
		}
		return nil
	}, state.OnMount)

	home := func() { goTo(place{Tab: tabInstalled}) }
	back := kit.Action{Label: kit.T("All extensions"), Key: "b", Do: home}
	var page element.Node
	switch at.Page {
	case pageExtension:
		page = extensionPage(extensionProps{desk: d, name: at.Ref, tab: at.Tab, leave: home, source: func() {
			goTo(place{Page: pageReview, Ref: at.Ref})
		}})
	case pageProject:
		page = projectPage(projectProps{desk: d, folder: projectFolder(d.env), ref: at.Ref})
	case pageReview:
		page = reviewPage(reviewProps{desk: d, load: inspecting(d, at.Ref, ""), leave: home})
	case pagePack:
		page = packReviewPage(packReviewProps{desk: d, source: at.Ref, leave: home})
	case pagePresence:
		page = presencePage(presenceProps{desk: d, names: strings.Fields(at.Ref)})
	case pageValidate:
		page = validatePage(validateProps{desk: d, path: at.Ref})
	}
	if page != nil {
		return component.Col(component.Props{Key: "page", Style: kit.Fill},
			kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, page))
	}
	return component.Col(component.Props{Key: "tabs", Style: kit.Fill}, parts(partsProps{desk: d, tab: at.Tab}))
})

type partsProps struct {
	desk
	tab string // Tab to start on
}

// parts shows the view's tabs. It listens to extension events as long as it is shown, regardless of the open tab.
var parts = component.New(func(c *state.Ctx, props partsProps) element.Node {
	d := props.desk
	now := useInstalled(c, d)
	names, setNames := state.UseState(c, "")
	heard := useEvents(c, d, names)
	outdated := 0
	for _, e := range now.Value.GetExtensions() {
		if e.GetUpdate() != nil {
			outdated++
		}
	}
	return kit.Body(kit.BodyProps{About: d.about(kit.T("Extensions add tools, commands, widgets and more to icebath."))},
		kit.Load(now.Query, func(r *extensionsv1.ListResponse) element.Node {
			marks := marksOf(r)
			return kit.Tabs(props.tab,
				kit.Tab{ID: tabInstalled, Label: kit.T("Installed"), Badge: count(len(r.GetExtensions())),
					Content: installedTab(installedProps{desk: d, now: now})},
				kit.Tab{ID: tabCatalog, Label: kit.T("Catalog"), Content: catalogTab(catalogProps{desk: d, marks: marks})},
				kit.Tab{ID: tabUpdates, Label: kit.T("Updates"), Badge: count(outdated),
					Content: updatesTab(installedProps{desk: d, now: now})},
				kit.Tab{ID: tabPacks, Label: kit.T("Packs"), Content: packsTab(packsProps{desk: d, marks: marks})},
				kit.Tab{ID: tabProject, Label: kit.T("Project"), Content: projectTab(d)},
				kit.Tab{ID: tabIdle, Label: kit.T("Idle tasks"), Content: idleTab(aboutProps{desk: d, marks: marks})},
				kit.Tab{ID: tabSignIns, Label: kit.T("Sign-ins"), Content: signInsTab(aboutProps{desk: d, marks: marks})},
				kit.Tab{ID: tabEvents, Label: kit.T("Events"), Content: eventsTab(eventsProps{heard: heard, names: names,
					setNames: setNames})},
			)
		}))
})

// aboutProps are the props for a list about all extensions or a single one.
type aboutProps struct {
	desk
	extension string // Extension name. Empty means all extensions.
	marks     string // Changes whenever the extensions change, which reloads the list
}

// marksOf returns a text that changes whenever an extension is added or removed, or its version or state changes.
func marksOf(r *extensionsv1.ListResponse) string {
	var all []string
	for _, e := range r.GetExtensions() {
		all = append(all, strings.Join([]string{e.GetName(), e.GetVersion(), e.GetCommit(), e.GetStanding().String()}, "/"))
	}
	slices.Sort(all)
	return strings.Join(all, " ")
}
