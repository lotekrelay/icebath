package pets

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// installedTab shows the installed pets, the selected pet's picture, and the folders without a working pet.
var installedTab = component.New(func(c *state.Ctx, r *petv1.ListResponse) element.Node {
	env := kit.Use(c)
	selected := state.UseBinding(c, state.Default(""))
	var current *petv1.Pet
	for i, p := range r.GetPets() {
		if i == 0 || p.GetName() == selected.Get() {
			current = p
		}
	}
	open := func(p *petv1.Pet) {
		env.Push(titleOf(p), petPage(petPageProps{name: p.GetName(), leave: func() { env.Back() }}))
	}
	table := kit.Table(kit.TableProps[*petv1.Pet]{
		Label: kit.T("Installed pets"), Items: r.GetPets(), Key: (*petv1.Pet).GetName, Selected: selected,
		Empty:  kit.T("No pet is installed yet. Install a pet from the catalog or a file, or hatch your own."),
		Filter: len(r.GetPets()) > 8,
		Columns: []kit.Column[*petv1.Pet]{
			{Title: kit.T("Pet"), Width: style.Fr(2), Text: titleOf},
			{Title: kit.T("Name"), Width: style.Fr(2), Quiet: true, Text: (*petv1.Pet).GetName},
			{Title: kit.T("Origin"), Width: 12, Text: origin},
		},
		OnOpen: open,
		Actions: func(p *petv1.Pet) []kit.Action {
			return append([]kit.Action{{Label: kit.T("Show moves"), Key: "m", Do: func() { open(p) }}},
				petActions(env, p, func(p *petv1.Pet) { selected.Set(p.GetName()) }, nil)...)
		},
	})
	var side, broken element.Node
	if current != nil {
		side = component.Col(component.Props{Width: 30, FlexShrink: style.Off, Gap: 1},
			thumb(thumbProps{name: current.GetName(), revision: current.GetRevision(), title: titleOf(current)}).Key(current.GetName()),
			kit.Strong(titleOf(current)),
			kit.Quiet(current.GetDescription()),
		)
	}
	if len(r.GetBroken()) > 0 {
		broken = kit.Section(kit.T("Folders without a working pet"), kit.Table(kit.TableProps[*petv1.Broken]{
			Label: kit.T("Folders without a working pet"), Items: r.GetBroken(), Key: (*petv1.Broken).GetName, Rows: 3,
			Columns: []kit.Column[*petv1.Broken]{
				{Title: kit.T("Folder"), Width: 20, Text: (*petv1.Broken).GetName},
				{Title: kit.T("Problem"), Width: style.Fr(1), Text: (*petv1.Broken).GetWhy},
			},
		}))
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		beside("pets", table, side), broken,
		kit.Quiet(kit.T("The server keeps these pets in %s.", r.GetFolder())))
})

// origin returns a short label for a pet's origin.
func origin(p *petv1.Pet) string {
	switch {
	case p.GetHatched():
		return kit.T("Hatched")
	case p.GetDownloaded():
		return kit.T("Downloaded")
	}
	return kit.T("From a file")
}

// petActions returns the actions for an installed pet. They call renamed with the updated pet after a rename, and removed after the pet
// is removed. Either function can be nil.
func petActions(env *kit.Env, p *petv1.Pet, renamed func(p *petv1.Pet), removed func()) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Show as a widget"), Key: "w", Do: func() { showWidget(env, p.GetName()) }},
		{Label: kit.T("Rename"), Key: "e", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Rename %s", titleOf(p)), Label: kit.T("Title"), Value: titleOf(p), Yes: kit.T("Rename"),
				Hint: kit.T("The pet's folder is renamed to match the title if that name is free."),
				Submit: func(ctx context.Context, title string) error {
					answer, err := service(env).Rename(ctx, &petv1.RenameRequest{
						Name: p.GetName(), Title: title, RequestId: uuid.NewString(),
					})
					if err != nil {
						return err
					}
					env.Notify(style.Success, kit.T("Renamed"), kit.T("The pet's title is %s and its name is %s.",
						titleOf(answer.GetPet()), answer.GetPet().GetName()))
					if renamed != nil {
						renamed(answer.GetPet())
					}
					return nil
				},
			})
		}},
		{Label: kit.T("Export"), Key: "x", Do: func() { export(env, p) }},
		{
			Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove %s? This deletes its folder on the server, for every profile.", titleOf(p)),
			Run: func(ctx context.Context) error {
				answer, err := service(env).Remove(ctx, &petv1.NameRequest{Name: p.GetName()})
				if err != nil {
					return err
				}
				if answer.GetRemoved() {
					env.Done(kit.T("Removed %s", titleOf(p)))
				} else {
					env.Notify(style.Warning, kit.T("%s was already removed", titleOf(p)), "")
				}
				if removed != nil {
					removed()
				}
				return nil
			},
		},
	}
}

// showWidget shows an installed pet in the server's pet widget.
func showWidget(env *kit.Env, name string) {
	env.Open(kit.WidgetView, "icebath\npet\n"+name)
}

// export asks for a path on this computer and saves a pet there as a zip archive.
func export(env *kit.Env, p *petv1.Pet) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Export %s", titleOf(p)), Label: kit.T("File on this computer"), Yes: kit.T("Save"),
		Hint:  kit.T("If you enter a folder, the zip is saved there under the pet's name. A path that starts with ~ is in your home folder."),
		Value: filepath.Join(env.Folder, p.GetName()+".zip"),
		Submit: func(ctx context.Context, value string) error {
			answer, err := service(env).Export(ctx, &petv1.NameRequest{Name: p.GetName()})
			if err != nil {
				return err
			}
			path := env.ExpandPath(value)
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				path = filepath.Join(path, filepath.Base(answer.GetFile()))
			}
			if err := writeNew(path, answer.GetData()); err != nil {
				return err
			}
			env.Notify(style.Success, kit.T("Saved"), path)
			return nil
		},
	})
}

// writeNew writes data to a new file. It returns an error if the file already exists.
func writeNew(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return errors.New(kit.T("A file already exists at %s. Choose another name.", path))
	}
	if err == nil {
		_, err = file.Write(data)
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		if failed, ok := errors.AsType[*fs.PathError](err); ok {
			err = failed.Err
		}
		return errors.New(kit.T("The file %s could not be written: %s.", path, err.Error()))
	}
	return nil
}

// refetch downloads pets again when their files are missing on the server, and logs the result for each pet.
func refetch(env *kit.Env) {
	env.Task(kit.Task{Title: kit.T("Fetch missing pets"), Run: func(ctx context.Context, log *kit.Log) error {
		log.Line(kit.T("The server is looking for downloaded pets with missing files. Files can be missing after you restore a backup."))
		log.Progress(kit.T("Downloading"), 0, 0)
		answer, err := service(env).Refetch(ctx, &petv1.RefetchRequest{RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		for _, name := range answer.GetFetched() {
			log.Say(style.Success, kit.T("Fetched %s.", name))
		}
		for _, failed := range answer.GetFailed() {
			log.Say(style.Danger, kit.T("%s could not be fetched: %s", failed.GetName(), failed.GetWhy()))
		}
		if len(answer.GetFetched())+len(answer.GetFailed()) == 0 {
			log.Say(style.Success, kit.T("No pet is missing."))
		}
		return nil
	}})
}

// thumbProps are the props for thumb.
type thumbProps struct {
	name     string // The pet's name
	revision string // The sheet's revision. A new revision reloads the picture.
	address  string // The sheet's address, for a pet that is not installed
	title    string // The pet's title
	missing  string // Text to show when there is no picture
}

// thumb shows the server's small picture for a pet.
var thumb = component.New(func(c *state.Ctx, props thumbProps) element.Node {
	env := kit.Use(c)
	made := kit.UseQuery(c, func(ctx context.Context) (*petv1.ThumbResponse, error) {
		return service(env).Thumb(ctx, &petv1.ThumbRequest{Name: props.name, Address: props.address})
	}, props.name, props.revision, props.address)
	switch {
	case made.Err != nil:
		return kit.Banner(style.Warning, kit.Said(made.Err))
	case !made.Loaded:
		return component.Spinner(component.SpinnerProps{Label: kit.T("Loading the picture")})
	case !made.Value.GetOk():
		return kit.Quiet(kit.Or(props.missing, kit.T("There is no picture of this pet.")))
	}
	return kit.Picture(made.Value.GetPng(), props.title, style.Style{Height: 12, Width: 26, FlexShrink: style.Off})
})
