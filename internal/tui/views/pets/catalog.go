package pets

import (
	"context"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pet"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// catalogTab shows the pets in the profile's catalog. Its search field starts with the given words.
var catalogTab = component.New(func(c *state.Ctx, words string) element.Node {
	env := kit.Use(c)
	query, setQuery := state.UseState(c, words)
	asked := state.UseDebounce(c, strings.TrimSpace(query), 300*time.Millisecond)
	selected := state.UseBinding(c, state.Default(""))
	busy, setBusy := state.UseState(c, "")
	// Set for a single call that reads the catalog again instead of using the copy the server caches for a few minutes.
	fresh := state.UseMemo(c, func() *atomic.Bool { return &atomic.Bool{} }, state.OnMount)
	listed := kit.UseQuery(c, func(ctx context.Context) (*petv1.IndexResponse, error) {
		return service(env).Index(ctx, &petv1.IndexRequest{Query: asked, Fresh: fresh.Swap(false)})
	}, asked)
	useSignals(c, topicPets, listed.Reload)

	entries := listed.Value.GetEntries()
	var current *petv1.Entry
	for i, e := range entries {
		if i == 0 || e.GetName() == selected.Get() {
			current = e
		}
	}
	install := func(e *petv1.Entry, force bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			setBusy(entryTitle(e))
			defer setBusy("")
			answer, err := service(env).Install(ctx, &petv1.InstallRequest{
				Entry: e.GetName(), Force: force, RequestId: uuid.NewString(),
			})
			if err == nil {
				tellInstalled(env, answer.GetPet())
			}
			return err
		}
	}
	open := func(e *petv1.Entry) {
		if e.GetInstalled() {
			env.Push(entryTitle(e), petPage(petPageProps{name: e.GetName(), leave: func() { env.Back() }}))
			return
		}
		env.Confirm(kit.Confirmation{
			Title: kit.T("Install %s", entryTitle(e)), Yes: kit.T("Install"), No: kit.T("Cancel"), Run: install(e, false),
			Body: kit.T("The server downloads the pet from the catalog and makes it available in every profile."),
		})
	}

	var above, side element.Node
	if busy != "" {
		above = component.Spinner(component.SpinnerProps{Label: kit.T("Installing %s", busy)})
	}
	if current != nil {
		picture := kit.Quiet(kit.T("Install the pet to see it."))
		if current.GetInstalled() {
			picture = thumb(thumbProps{name: current.GetName(), title: entryTitle(current)}).Key(current.GetName())
		}
		side = component.Col(component.Props{Width: 30, FlexShrink: style.Off, Gap: 1},
			picture, kit.Strong(entryTitle(current)),
			kit.Facts(
				kit.Fact{Label: kit.T("Name"), Value: current.GetName()},
				kit.Fact{Label: kit.T("Kind"), Value: current.GetKind()},
				kit.Fact{Label: kit.T("By"), Value: current.GetBy()},
				kit.Fact{Label: kit.T("Curated"), Value: yes(current.GetCurated())},
				kit.Fact{Label: kit.T("Installed"), Value: yes(current.GetInstalled())},
			))
	}
	empty := kit.T("The catalog is empty.")
	if asked != "" {
		empty = kit.T("No pet in the catalog matches \"%s\".", asked)
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off, AlignItems: style.Center},
			component.Input(component.InputProps{TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Search the catalog"), Style: kit.Fill}, Value: state.Bind(query, setQuery),
				},
				Placeholder: kit.T("Part of a name or title"),
			}}),
			reread(kit.Action{Label: kit.T("Refresh the catalog"), Key: "r", Do: func() {
				fresh.Store(true)
				listed.Reload()
			}})),
		above,
		kit.Load(listed, func(r *petv1.IndexResponse) element.Node {
			return component.Col(component.Props{Style: kit.Fill},
				beside("catalog", kit.Table(kit.TableProps[*petv1.Entry]{
					Label: kit.T("Pets in the catalog"), Items: r.GetEntries(), Key: (*petv1.Entry).GetName, Selected: selected,
					Empty: empty, OnOpen: open,
					Columns: []kit.Column[*petv1.Entry]{
						{Title: kit.T("Pet"), Width: style.Fr(3), Text: entryTitle},
						{Title: kit.T("Kind"), Width: 12, Quiet: true, Text: (*petv1.Entry).GetKind},
						{Title: kit.T("By"), Width: style.Fr(2), Quiet: true, Text: (*petv1.Entry).GetBy},
						{Title: kit.T("State"), Width: 10, Text: entryState,
							Tone: func(*petv1.Entry) style.Tone { return style.Success }},
					},
					Actions: func(e *petv1.Entry) []kit.Action {
						return []kit.Action{
							{Label: kit.T("Install"), Key: "i", Primary: true, Hidden: e.GetInstalled(), Disabled: busy != "",
								Run: install(e, false)},
							{Label: kit.T("Show moves"), Key: "m", Hidden: !e.GetInstalled(), Do: func() { open(e) }},
							{Label: kit.T("Install again"), Key: "i", Hidden: !e.GetInstalled(), Disabled: busy != "", Run: install(e, true),
								Confirm: kit.T("Download %s again? This replaces the installed pet's files.", entryTitle(e))},
						}
					},
				}), side),
				kit.Quiet(kit.N(len(r.GetEntries()), "%d pet from %s", "%d pets from %s", len(r.GetEntries()), r.GetIndex())),
			)
		}),
	)
})

// reread shows a button and registers its key, for an action that belongs to one part of a view.
var reread = component.New(func(c *state.Ctx, a kit.Action) element.Node {
	kit.UseActions(c, kit.T("Catalog"), a)
	return kit.Buttons(a)
})

// entryTitle returns a catalog pet's title, or its name if it has no title.
func entryTitle(e *petv1.Entry) string {
	return kit.Or(e.GetTitle(), e.GetName())
}

// entryState returns "Installed" for an installed catalog pet, and an empty string otherwise.
func entryState(e *petv1.Entry) string {
	if e.GetInstalled() {
		return kit.T("Installed")
	}
	return ""
}

// yes returns "Yes" when so is true, and an empty string otherwise.
func yes(so bool) string {
	if so {
		return kit.T("Yes")
	}
	return ""
}

// tellInstalled shows a toast with the installed pet's title and name.
func tellInstalled(env *kit.Env, p *petv1.Pet) {
	env.Notify(style.Success, kit.T("Installed %s", titleOf(p)), kit.T("Its name is %s.", p.GetName()))
}

// petFiles lists the file extensions that a pet can have when it is installed from a file.
var petFiles = []string{".zip", ".webp", ".png", ".gif", ".jpg", ".jpeg"}

// askInstall opens the dialog that installs a pet from an address, a file on this computer or a catalog name. The field starts with
// the text in from.
func askInstall(env *kit.Env, from string) {
	env.Dialog(kit.Dialog{Title: kit.T("Install a pet"), Width: 76, Body: func(shut func()) element.Node {
		return installBody(installProps{from: from, shut: shut})
	}})
}

// installProps are the props of installBody.
type installProps struct {
	from string // Initial text in the field
	shut func() // Closes the dialog
}

// installBody is the content of askInstall's dialog.
var installBody = component.New(func(c *state.Ctx, props installProps) element.Node {
	env := kit.Use(c)
	from, setFrom := state.UseState(c, props.from)
	shown, setShown := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	from = strings.TrimSpace(from)
	send := func() {
		if busy || from == "" {
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			answer, err := env.Client.InstallPet(env.Life(), "", from, env.Folder)
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			tellInstalled(env, answer.GetPet())
			props.shut()
		}()
	}
	address := strings.HasPrefix(strings.ToLower(from), "https://") || strings.HasPrefix(strings.ToLower(from), "http://")
	var picture, status element.Node
	if shown != "" && shown == from {
		picture = thumb(thumbProps{
			name: previewName(shown), address: shown, title: kit.T("The pet at this address"),
			missing: kit.T("There is no picture to show. The server only shows sprite sheets from the catalog's host."),
		}).Key(shown)
	}
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Label: kit.T("Installing")})
	case failed != "":
		status = kit.Banner(style.Danger, failed)
	}
	return component.Col(component.Props{Gap: 1},
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Address, file or name"), AutoFocus: true}, Value: state.Bind(from, setFrom),
				Hint: kit.T("A web address for a zip, a pet.json or a sprite sheet, a file on this computer, or a name from the catalog."),
			},
			Placeholder: "https://",
			OnSubmit:    func(string) { send() },
		}}),
		picture, status,
		kit.Buttons(
			kit.Action{Label: kit.T("Install"), Primary: true, Disabled: busy || from == "", Do: send},
			kit.Action{Label: kit.T("Choose a file"), Disabled: busy, Do: func() {
				env.PickFile(kit.FilePick{Title: kit.T("Pet file"), Extensions: petFiles, Pick: func(_ context.Context, path string) error {
					setFrom(path)
					return nil
				}})
			}},
			kit.Action{Label: kit.T("Show the picture"), Hidden: !address, Do: func() { setShown(from) }},
			kit.Action{Label: kit.T("Cancel"), Do: props.shut},
		),
	)
})

// previewName returns the name to use when requesting a picture for a sheet's address. It differs from every installed pet's name,
// because the server would otherwise show the installed pet's picture instead.
func previewName(address string) string {
	base := path.Base(address)
	return "preview-of-" + pet.Slug(strings.TrimSuffix(base, path.Ext(base)))
}
