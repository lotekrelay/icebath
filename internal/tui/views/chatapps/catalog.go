package chatapps

import (
	"context"
	"strings"

	"github.com/google/uuid"

	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// catalogProps are the props of catalogTab.
type catalogProps struct {
	known
	name  string                 // App to select first
	first *state.RefObject[bool] // True until one of the view's tables takes the focus
}

// catalogTab lists the chat apps that can be added from the catalog.
var catalogTab = component.New(func(c *state.Ctx, props catalogProps) element.Node {
	env := kit.Use(c)
	selected := state.UseBinding(c, state.Default(props.name))
	focus := useFocus(c, props.first)
	return kit.Load(props.setup, func(r *setupv1.ChatAppsResponse) element.Node {
		return kit.Table(kit.TableProps[*setupv1.CatalogApp]{
			Label: kit.T("Catalog"), Items: r.GetCatalog(), Key: (*setupv1.CatalogApp).GetName, Selected: selected,
			Filter: len(r.GetCatalog()) > 8, Focus: focus,
			Empty: kit.T("The catalog has no other chat apps for this profile."),
			Columns: []kit.Column[*setupv1.CatalogApp]{
				{Title: kit.T("Chat app"), Width: 20, Text: (*setupv1.CatalogApp).GetTitle},
				{Title: kit.T("Trust"), Width: 10, Text: func(a *setupv1.CatalogApp) string { return trust(a.GetBadge()) }},
				{Title: kit.T("State"), Width: 22, Text: catalogState, Tone: func(a *setupv1.CatalogApp) style.Tone {
					if a.GetBlocked() != "" {
						return style.Warning
					}
					return style.Neutral
				}},
				{Title: kit.T("Description"), Width: style.Fr(1), Quiet: true, Text: (*setupv1.CatalogApp).GetSummary},
			},
			OnOpen: func(a *setupv1.CatalogApp) { env.Push(a.GetTitle(), catalogPage(a)) },
			Actions: func(a *setupv1.CatalogApp) []kit.Action {
				return append(catalogActions(env, a), kit.Action{Label: kit.T("Check again"), Key: "r", Run: props.check})
			},
		})
	})
})

// trust returns the label for a catalog trust tier.
func trust(tier string) string {
	switch tier {
	case "official":
		return kit.T("Official")
	case "verified":
		return kit.T("Verified")
	}
	return kit.Humanize(tier)
}

// catalogState describes whether a catalog app can be added.
func catalogState(a *setupv1.CatalogApp) string {
	switch {
	case a.GetBlocked() != "":
		return kit.T("Cannot be added here")
	case a.GetInstalled():
		return kit.T("Installed, turned off")
	}
	return kit.T("Can be installed")
}

// catalogActions returns the actions available for a catalog app.
func catalogActions(env *kit.Env, a *setupv1.CatalogApp) []kit.Action {
	label, ask := kit.T("Install"), kit.T("Install %s on the server's computer and turn it on? It runs there with your permissions.", a.GetTitle())
	if a.GetInstalled() {
		label, ask = kit.T("Turn on"), kit.T("Turn on %s? It is already installed and runs with your permissions.", a.GetTitle())
	}
	return []kit.Action{
		{Label: label, Key: "i", Primary: true, Hidden: a.GetBlocked() != "", Do: func() {
			env.Confirm(kit.Confirmation{
				Title: a.GetTitle(), Body: joined(ask, a.GetDisclosure()), Yes: label, No: kit.T("Cancel"),
				Run: func(context.Context) error {
					install(env, a)
					return nil
				},
			})
		}},
		{Label: kit.T("Install as an extension"), Key: "i", Hidden: a.GetBlocked() == "", Do: func() {
			// The extensions view accepts the same argument as the slash command.
			if !env.Open("extensions", strings.TrimPrefix(a.GetInstall(), "/extensions ")) {
				env.RunCommand(a.GetInstall())
			}
		}},
		{Label: kit.T("Documentation"), Key: "l", Hidden: a.GetDocs() == "", Do: func() { env.OpenLink(a.GetDocs()) }},
	}
}

// install installs a catalog app and shows which chat apps it added.
func install(env *kit.Env, a *setupv1.CatalogApp) {
	env.Task(kit.Task{Title: kit.T("Install %s", a.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("Installing %s", a.GetTitle()), 0, 0)
		answer, err := setup(env).Install(ctx, &setupv1.InstallAppRequest{Name: a.GetName(), RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		tone := style.Success
		if answer.GetAlready() {
			tone = style.Neutral
		}
		log.Say(tone, kit.Or(answer.GetSaid(), kit.T("%s is installed and turned on.", answer.GetExtension())))
		for _, warning := range answer.GetWarnings() {
			log.Say(style.Warning, warning)
		}
		if len(answer.GetApps()) > 0 {
			log.Line(kit.T("Added: %s. Fill in the settings and turn it on under \"Apps\".", strings.Join(answer.GetApps(), ", ")))
		} else {
			log.Line(kit.T("Its chat apps show under \"Apps\" once the extension has started."))
		}
		return nil
	}})
}

// catalogPage shows all the catalog's information about an app.
var catalogPage = component.New(func(c *state.Ctx, a *setupv1.CatalogApp) element.Node {
	env := kit.Use(c)
	var blocked, more element.Node
	if a.GetBlocked() != "" {
		blocked = kit.Banner(style.Warning, a.GetBlocked())
	}
	if a.GetDisclosure() != "" {
		more = kit.Section(kit.T("Good to know"), component.Text(a.GetDisclosure()))
	}
	return kit.Body(kit.BodyProps{About: a.GetSummary(), Group: a.GetTitle(), Actions: catalogActions(env, a), Scroll: true},
		blocked,
		kit.Facts(
			kit.Fact{Label: kit.T("Name"), Value: a.GetName()},
			kit.Fact{Label: kit.T("Trust"), Value: trust(a.GetBadge())},
			kit.Fact{Label: kit.T("State"), Value: catalogState(a)},
			kit.Fact{Label: kit.T("Variables it reads"), Value: strings.Join(a.GetNeeds(), ", ")},
			kit.Fact{Label: kit.T("Documentation"), Value: a.GetDocs()},
			kit.Fact{Label: kit.T("Install command"), Value: a.GetInstall()},
		),
		more,
	)
})
