// Package pets provides the companion pet views. They show the server's pets with their pictures and moves, install more pets from the
// catalog, and hatch a new pet from a description.
package pets

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1/petv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: "pets", Title: kit.T("Pets"), Group: kit.T("Companions"),
		About:    kit.T("The server's companion pets and a catalog for installing more"),
		Keywords: []string{"pet", "companion", "sprite", "petdex", "catalog"},
		Render:   func(arg string) element.Node { return petsView(arg) },
	}, {
		ID: "hatch", Title: kit.T("Hatch a pet"), Group: kit.T("Companions"),
		About:    kit.T("Draw a new companion pet from a description"),
		Keywords: []string{"pet", "companion", "draw", "looks", "egg"},
		Render:   func(arg string) element.Node { return hatchView(arg) },
	}}
}

// Topics in the server's change signals that make these views reload.
const (
	topicPets    = "pet"
	topicHatches = "hatches"
)

// Settings that these views open.
const (
	settingPet     = "widgets.pet.name"
	settingService = "widgets.pet.hatch.service"
	settingStyle   = "widgets.pet.hatch.style"
)

// service returns a client for the server's pet service.
func service(env *kit.Env) petv1connect.PetServiceClient {
	return petv1connect.NewPetServiceClient(env.Conn())
}

// useSignals calls reload whenever the server signals a change to a topic. Every stream's first signal also triggers a reload, which
// covers any changes made while the stream was disconnected.
func useSignals(c *state.Ctx, topic string, reload func()) {
	env := kit.Use(c)
	told := kit.UseFollow(c, func(ctx context.Context, each func(*agentv1.Change)) *icebath.Follower {
		return env.Client.FollowChanges(ctx, &agentv1.ChangesRequest{Topics: []string{topic}}, each, icebath.FollowOptions{})
	}, topic)
	state.UseEffect(c, func() state.Cleanup {
		if told.Value != nil {
			reload()
		}
		return nil
	}, state.On(told.Value))
}

// usePets returns the installed pets and reloads them whenever a pet changes.
func usePets(c *state.Ctx) kit.Query[*petv1.ListResponse] {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*petv1.ListResponse, error) {
		return service(env).List(ctx, &petv1.ListRequest{})
	})
	useSignals(c, topicPets, listed.Reload)
	return listed
}

// Tab IDs in petsView.
const (
	tabInstalled = "installed"
	tabCatalog   = "catalog"
)

// place is the result from parsing the /pets argument.
type place struct {
	Tab     string // Tab to open first
	Pet     string // The pet's name or title, followed by any remaining text from the argument
	One     bool   // Shows the only installed pet, because the argument does not include a name
	Words   string // Search words for the catalog
	Install string // Address, file or name to install after the user confirms
}

// parse reads the /pets argument, which is either a verb and its own argument or a pet's name.
func parse(arg string) place {
	arg = strings.TrimSpace(arg)
	verb, rest, _ := strings.Cut(arg, " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(verb) {
	case "", "list", "status":
		return place{Tab: tabInstalled}
	case "index", "gallery", "browse", "all":
		return place{Tab: tabCatalog, Words: rest}
	case "install", "add":
		return place{Tab: tabCatalog, Install: rest}
	case "info", "export":
		return place{Tab: tabInstalled, Pet: rest, One: rest == ""}
	case "rename", "remove", "uninstall":
		return place{Tab: tabInstalled, Pet: rest}
	}
	return place{Tab: tabInstalled, Pet: arg}
}

// named returns the pet with a name or title that matches the start of text, or nil. The longest match wins.
func named(pets []*petv1.Pet, text string) *petv1.Pet {
	words := strings.Fields(text)
	for n := len(words); n > 0; n-- {
		ref := strings.Join(words[:n], " ")
		for _, p := range pets {
			if strings.EqualFold(p.GetName(), ref) || strings.EqualFold(p.GetTitle(), ref) {
				return p
			}
		}
	}
	return nil
}

// titleOf returns a pet's title, or its name if it has no title.
func titleOf(p *petv1.Pet) string {
	return kit.Or(p.GetTitle(), p.GetName())
}

// petsView shows the installed pets and the catalog. If its argument includes a pet's name, it shows that pet's page instead.
var petsView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at, goTo := state.UseState(c, parse(arg))
	listed := usePets(c)
	state.UseEffect(c, func() state.Cleanup {
		if at.Install != "" {
			askInstall(env, at.Install)
		}
		return nil
	}, state.OnMount)

	// The name of the pet on the open page. It is looked up only once, because the page itself follows a renamed pet.
	opened := state.UseRef(c, "")
	if at.Pet != "" || at.One {
		home := func() {
			opened.Current = ""
			goTo(place{Tab: tabInstalled})
		}
		back := kit.Action{Label: kit.T("All pets"), Key: "b", Do: home}
		return kit.Load(listed, func(r *petv1.ListResponse) element.Node {
			found := named(r.GetPets(), at.Pet)
			if at.One && len(r.GetPets()) == 1 {
				found = r.GetPets()[0]
			}
			switch {
			case opened.Current != "":
			case found == nil && at.One:
				return kit.Body(kit.BodyProps{Actions: []kit.Action{back}},
					kit.Empty(kit.T("Choose a pet to show from the list of all pets.")))
			case found == nil:
				return kit.Body(kit.BodyProps{Actions: []kit.Action{back}},
					kit.Empty(kit.T("No pet with the name \"%s\" is installed.", at.Pet)))
			default:
				opened.Current = found.GetName()
			}
			return petPage(petPageProps{name: opened.Current, back: &back, leave: home})
		})
	}

	return kit.Body(kit.BodyProps{
		About: kit.T("A pet keeps you company in a widget and shows what the agent is doing. All profiles share the same pets."),
		Actions: []kit.Action{
			{Label: kit.T("Install a pet"), Key: "a", Primary: true, Do: func() { askInstall(env, "") }},
			{Label: kit.T("Hatch a pet"), Key: "h", Do: func() { env.Open("hatch", "") }},
			{Label: kit.T("Hatching costs"), Key: "q", Do: func() { showQuote(env) }},
			{Label: kit.T("Fetch missing pets"), Key: "f", Do: func() { refetch(env) }},
			{Label: kit.T("Pet settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, settingPet) }},
		},
	}, kit.Load(listed, func(r *petv1.ListResponse) element.Node {
		return kit.Tabs(at.Tab,
			kit.Tab{ID: tabInstalled, Label: kit.T("Installed"), Badge: kit.Number(len(r.GetPets())), Content: installedTab(r)},
			kit.Tab{ID: tabCatalog, Label: kit.T("Catalog"), Content: catalogTab(at.Words)},
		)
	}))
})

// beside shows side next to a table if there is room for both, and only the table otherwise.
func beside(key string, table, side element.Node) element.Node {
	return component.Responsive(component.Props{Key: key, Style: kit.Fill}, func(size style.Size) element.Node {
		shown := side
		if size.W < 70 {
			shown = nil
		}
		return component.Row(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 2})}, table, shown)
	})
}
