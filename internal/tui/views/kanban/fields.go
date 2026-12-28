package kanban

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// textField edits one line of text.
func textField(label, hint, place string, value state.Binding[string]) element.Node {
	return component.Input(component.InputProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value}, Placeholder: place,
	}})
}

// linesField edits several lines of text.
func linesField(label, hint, place string, rows int, value state.Binding[string]) element.Node {
	return component.TextArea(component.TextAreaProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value}, Placeholder: place,
	}, Rows: rows, MaxRows: 12})
}

// switchField turns something on or off.
func switchField(label, hint string, value state.Binding[bool]) element.Node {
	return component.Switch(component.ToggleProps{Field: component.Field[bool]{
		Props: component.Props{Label: label}, Hint: hint, Value: value,
	}})
}

// chooseField picks one of several values. The none argument is the empty value's label.
func chooseField(label, hint, none string, value state.Binding[string], options []kit.Choice) element.Node {
	choices := []component.Choice[string]{{Item: component.Item{ID: "none:", Label: none}, Value: ""}}
	known := value.Get() == ""
	for _, o := range options {
		known = known || o.Value == value.Get()
		choices = append(choices, component.Choice[string]{
			Item: component.Item{ID: o.Value, Label: kit.Or(o.Label, o.Value), Description: o.About, Badge: o.Badge}, Value: o.Value,
		})
	}
	if !known {
		choices = append(choices, component.Choice[string]{Item: component.Item{Label: value.Get()}, Value: value.Get()})
	}
	return component.Select(component.SelectProps[string]{
		Field:   component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value},
		Choices: component.Choices[string]{Options: choices, Filter: component.Filter{Show: len(choices) > 8}},
	})
}

// pickField edits a text and has a button that offers choices for it.
func pickField(label, hint string, value state.Binding[string], pick func()) element.Node {
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value,
		}}}),
		// The button is in the same row as the text, below the label.
		component.Button(component.ButtonProps{Props: component.Props{
			Label: kit.T("Choose"), Tooltip: label, Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
			Listeners: kit.OnClick(pick),
		}}),
	)
}

// folderField edits a folder path on the server's computer. If the server runs on this computer, a button opens the file picker.
func (d desk) folderField(label, hint string, value state.Binding[string]) element.Node {
	if !d.near() {
		return textField(label, hint, "", value)
	}
	return pickField(label, hint, value, func() {
		d.env.PickFile(kit.FilePick{Title: label, Folder: true, Pick: func(_ context.Context, path string) error {
			value.Set(path)
			return nil
		}})
	})
}

// foldersField edits a list of folders on the server's computer, one per line.
func (d desk) foldersField(label, hint string, value state.Binding[string]) element.Node {
	area := component.TextArea(component.TextAreaProps{Rows: 2, MaxRows: 6, TextField: component.TextField{
		Field:       component.Field[string]{Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value},
		Placeholder: kit.T("One per line"),
	}})
	if !d.near() {
		return area
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, area, component.Button(component.ButtonProps{Props: component.Props{
		Label: kit.T("Add"), Tooltip: label, Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
		Listeners: kit.OnClick(func() {
			d.env.PickFile(kit.FilePick{Title: label, Folder: true, Pick: func(_ context.Context, path string) error {
				value.Update(func(now string) string { return addLine(now, path) })
				return nil
			}})
		}),
	}}))
}

// modelFields returns the controls for a task's model, provider and effort.
func (d desk) modelFields(name, provider, effort state.Binding[string]) []element.Node {
	return []element.Node{
		pickField(kit.T("Model"), kit.T("Leave it empty to use the profile's model. Choosing a model from the list also sets the provider."), name, func() {
			// The cron model setting has a matching provider setting, so the server includes each model's provider with the choice.
			d.env.PickOption(kit.OptionPick{Title: kit.T("Model"), Picks: "model", Key: "cron.model",
				Pick: func(_ context.Context, o *configv1.Option) error {
					name.Set(o.GetValue())
					if p := strings.Trim(o.GetSets()["cron.model_provider"], `"'`); p != "" {
						provider.Set(p)
					}
					return nil
				}})
		}),
		pickField(kit.T("Provider"), kit.T("Requires a model. Leave it empty to use the profile's provider."), provider, func() {
			d.env.PickOption(kit.OptionPick{Title: kit.T("Provider"), Picks: "provider", Pick: func(_ context.Context, o *configv1.Option) error {
				provider.Set(o.GetValue())
				return nil
			}})
		}),
		chooseField(kit.T("Effort"), kit.T("How much the model thinks."), kit.T("Profile default"), effort, efforts()),
	}
}

// Workspace kinds.
const (
	workScratch  = "scratch"
	workWorktree = "worktree"
	workFolder   = "dir"
)

// workspaceFields returns the controls for a task's workspace.
func (d desk) workspaceFields(none string, kind, path, branch state.Binding[string]) []element.Node {
	all := []element.Node{chooseField(kit.T("Workspace"), kit.T("Where the worker does the task."), none, kind, []kit.Choice{
		{Value: workScratch, Label: kit.T("Its own folder"), About: kit.T("Deleted when the task is done")},
		{Value: workWorktree, Label: kit.T("A git worktree"), About: kit.T("A repository branch that is kept")},
		{Value: workFolder, Label: kit.T("An existing folder"), About: kit.T("Shared with everything else that uses it")},
	})}
	switch kind.Get() {
	case workWorktree:
		all = append(all,
			d.folderField(kit.T("Repository"), kit.T("The full path on the server's computer. Leave it empty to use the board's or the project's repository."), path),
			textField(kit.T("Branch"), kit.T("Leave it empty to use a branch name based on the task."), "", branch))
	case workFolder:
		all = append(all, d.folderField(kit.T("Folder"),
			kit.T("The full path on the server's computer. Leave it empty to use the board's or the project's folder."), path))
	}
	return all
}

// workspaceText returns a workspace in the format that requests use.
func workspaceText(kind, path string) string {
	if path = strings.TrimSpace(path); path != "" && kind != "" && kind != workScratch {
		return kind + ":" + path
	}
	return kind
}

// sheetProps are the props for a sheet.
type sheetProps struct {
	fields []element.Node
	yes    string                          // Submit button label
	send   func(ctx context.Context) error // Sends the field values. If it fails, the sheet stays open and shows the error.
	shut   func()                          // Closes the dialog
}

// sheet is the content for a dialog with custom fields: the fields, the progress or error, and the buttons.
var sheet = component.New(func(c *state.Ctx, props sheetProps) element.Node {
	env := kit.Use(c)
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	send := func() {
		if busy {
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			err := props.send(env.Life())
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			props.shut()
		}()
	}
	kit.UseActions(c, props.yes, kit.Action{Label: props.yes, Key: "ctrl+s", Global: true, Do: send})
	var status element.Node
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Working")}})
	case failed != "":
		status = kit.Banner(style.Danger, failed)
	}
	return component.Col(component.Props{Gap: 1},
		component.Col(component.Props{Key: "fields", Gap: 1}, props.fields...),
		status,
		component.Row(component.Props{Gap: 1, JustifyContent: style.End},
			component.Button(component.ButtonProps{Props: component.Props{
				Label: kit.T("Cancel"), Style: style.Style{Height: 1}, Listeners: kit.OnClick(props.shut),
			}}),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: props.yes, Disabled: busy, Listeners: kit.OnClick(send),
				Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
			}}),
		),
	)
})

// taskSheetProps are the props for a sheet that changes one task.
type taskSheetProps struct {
	desk desk
	task *kanbanv1.Row
	kind string // Workspace kind to start from, instead of the task's current kind
	shut func()
}

// setModel opens the form for changing a task's model.
func (d desk) setModel(t *kanbanv1.Row) {
	d.env.Dialog(kit.Dialog{Title: kit.T("Model for %s", t.GetTitle()), Width: 84, Body: func(shut func()) element.Node {
		return modelSheet(taskSheetProps{desk: d, task: t, shut: shut})
	}})
}

// modelSheet asks for the model that a task uses, starting with its next attempt.
var modelSheet = component.New(func(c *state.Ctx, props taskSheetProps) element.Node {
	d, t := props.desk, props.task
	name := state.UseBinding(c, state.Default(t.GetModel()))
	provider := state.UseBinding(c, state.Default(t.GetProvider()))
	effort := state.UseBinding(c, state.Default(t.GetEffort()))
	fields := append([]element.Node{kit.Quiet(kit.T("The next attempt at the task uses this model. A running attempt keeps its current model."))},
		d.modelFields(name, provider, effort)...)
	return sheet(sheetProps{fields: fields, yes: kit.T("Save"), shut: props.shut, send: func(ctx context.Context) error {
		model, from, think := strings.TrimSpace(name.Get()), strings.TrimSpace(provider.Get()), effort.Get()
		answer, err := d.client().SetModel(ctx, &kanbanv1.SetModelRequest{
			Board: d.board, Id: t.GetId(), Model: &model, Provider: &from, Effort: &think, RequestId: uuid.NewString(),
		})
		return d.told(answer.GetMessage(), err)
	}})
})

// setWorkspace opens the form for changing a task's workspace. The form starts from kind, or from the task's current kind if kind is
// empty.
func (d desk) setWorkspace(t *kanbanv1.Row, kind string) {
	d.env.Dialog(kit.Dialog{Title: kit.T("Workspace for %s", t.GetTitle()), Width: 84, Body: func(shut func()) element.Node {
		return workspaceSheet(taskSheetProps{desk: d, task: t, kind: kind, shut: shut})
	}})
}

// workspaceSheet asks for the workspace that a task uses, starting with its next attempt.
var workspaceSheet = component.New(func(c *state.Ctx, props taskSheetProps) element.Node {
	d, t := props.desk, props.task
	kind := state.UseBinding(c, state.Default(kit.Or(props.kind, t.GetWorkspaceKind(), workScratch)))
	path := state.UseBinding(c, state.Default(t.GetWorkspacePath()))
	branch := state.UseBinding(c, state.Default(t.GetBranch()))
	fields := append([]element.Node{kit.Quiet(kit.T("The next attempt at the task uses this workspace."))},
		d.workspaceFields(kit.T("Not set"), kind, path, branch)...)
	return sheet(sheetProps{fields: fields, yes: kit.T("Save"), shut: props.shut, send: func(ctx context.Context) error {
		request := &kanbanv1.SetWorkspaceRequest{Board: d.board, Id: t.GetId(), Workspace: workspaceText(kind.Get(), path.Get())}
		if kind.Get() == workWorktree {
			request.Branch = strings.TrimSpace(branch.Get())
		}
		answer, err := d.client().SetWorkspace(ctx, request)
		return d.told(answer.GetMessage(), err)
	}})
})

// readFile reads a file that the user picked on this computer.
func readFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New(kit.T("%s is not a file that can be sent.", path))
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New(kit.T("The file %s could not be read. Check that it exists and that you have permission to read it.", path))
	}
	if len(content) == 0 {
		return nil, errors.New(kit.T("The file %s is empty.", path))
	}
	return content, nil
}

// writeFile writes a file on this computer and returns its path. If path is a folder, the file is written there as name. It never
// overwrites a file: if the name is taken, the new file gets a number.
func writeFile(path, name string, content []byte) (string, error) {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, fileName(name))
	}
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	for n := 1; ; n++ {
		if n > 1 {
			path = stem + "-" + strconv.Itoa(n) + ext
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err == nil {
			_, err = f.Write(content)
			if shut := f.Close(); err == nil {
				err = shut
			}
			if err != nil {
				_ = os.Remove(path)
			}
		}
		if err != nil {
			return "", errors.New(kit.T("The file %s could not be written. Check that its folder exists, that you have permission to write to it and that there is enough free space.", path))
		}
		return path, nil
	}
}

// fileName turns a name from the server into a valid file name on any computer.
func fileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	if strings.Trim(name, ". ") == "" {
		return "file"
	}
	return name
}

// keep asks for a location on this computer and writes a file there.
func (d desk) keep(name string, content []byte) {
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Save %s", name), Label: kit.T("Save as"), Value: filepath.Join(d.env.Folder, fileName(name)), Yes: kit.T("Save"),
		Hint: kit.T("The path to a file or a folder on this computer. If the file already exists, it is kept and the new file gets a number."),
		Submit: func(_ context.Context, path string) error {
			path, err := writeFile(d.env.ExpandPath(path), name, content)
			if err == nil {
				d.env.Notify(style.Success, kit.T("Saved"), path)
			}
			return err
		},
	})
}
