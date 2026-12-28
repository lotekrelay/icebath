package settings

import (
	"context"
	"strings"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type filesProps struct{ desk }

// file is one of the settings files.
type file struct {
	title  string
	about  string
	path   string
	exists bool
	keys   bool // This is the keys file, with its secrets masked
}

// files shows where the settings are stored, and opens each file for editing as a whole.
var files = component.New(func(c *state.Ctx, props filesProps) element.Node {
	listed := kit.UseQuery(c, func(ctx context.Context) (*configv1.FilesResponse, error) {
		return props.api().Files(ctx, &configv1.FilesRequest{Profile: props.profile})
	}, props.profile)
	reload := kit.Action{Label: kit.T("Reload"), Key: "r", Do: listed.Reload}
	kit.UseActions(c, kit.T("Files"), reload)
	return kit.Load(listed, func(r *configv1.FilesResponse) element.Node {
		all := []file{{
			title: kit.T("Shared settings"), about: kit.T("Settings that every profile shares"), path: r.GetShared(), exists: r.GetSharedExists(),
		}}
		if r.GetOwn() != "" {
			all = append(all, file{
				title: kit.T("Profile settings"), about: kit.T("Settings only for the profile %s", r.GetProfile()), path: r.GetOwn(), exists: r.GetOwnExists(),
			})
		}
		all = append(all, file{
			title: kit.T("Keys file"), about: kit.T("Variables with keys and passwords"), path: r.GetEnv(), exists: r.GetEnvExists(), keys: true,
		})
		open := func(f file) {
			props.env.Push(f.title, fileEditor(fileEditorProps{desk: props.desk, file: f, done: listed.Reload}))
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			kit.Table(kit.TableProps[file]{
				Label: kit.T("Files"), Items: all, Key: func(f file) string { return f.path }, Rows: 3, NoSort: true, OnOpen: open,
				Columns: []kit.Column[file]{
					{Title: kit.T("File"), Width: 18, Text: func(f file) string { return f.title }},
					{Title: kit.T("State"), Width: 10, Text: func(f file) string {
						return either(f.exists, kit.T("Exists"), kit.T("Missing"))
					}, Tone: func(f file) style.Tone {
						if f.exists {
							return style.Success
						}
						return style.Warning
					}},
					{Title: kit.T("Path"), Width: style.Fr(1), Quiet: true, Text: func(f file) string { return f.path }},
				},
				Actions: func(f file) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Edit"), Key: "e", Primary: f.exists, Do: func() { open(f) }},
						{
							Label: kit.T("Create"), Key: "s", Primary: !f.exists, Hidden: f.exists,
							Run: func(ctx context.Context) error { return props.seed(ctx, f, listed.Reload) },
						},
						{Label: kit.T("Copy path"), Key: "p", Do: func() { props.env.Copy(f.path) }},
					}
				},
			}),
			component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}}, kit.Facts(
				kit.Fact{Label: kit.T("Profile"), Value: r.GetProfile()},
				kit.Fact{Label: kit.T("Computer"), Value: r.GetHost(), Hint: kit.T("The computer that has these files.")},
				kit.Fact{Label: kit.T("Remote Config"), Value: r.GetRemote()},
				kit.Fact{Label: kit.T("Settings backups"), Value: r.GetBackups()},
				kit.Fact{Label: kit.T("Managed by"), Value: r.GetManagedSystem(), Tone: style.Warning},
				kit.Fact{Label: kit.T("Administrator's folder"), Value: r.GetManagedDir()},
				kit.Fact{Label: kit.T("Administrator's settings"), Value: strings.Join(r.GetManagedKeys(), "\n")},
				kit.Fact{Label: kit.T("Administrator's variables"), Value: strings.Join(r.GetManagedEnv(), "\n")},
			)),
		)
	})
})

// seed creates a missing file.
func (d desk) seed(ctx context.Context, f file, done func()) error {
	answer, err := d.api().Seed(ctx, &configv1.SeedRequest{Profile: d.profile, Path: f.path, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	said := kit.T("Created %s.", f.path)
	if !answer.GetSeeded() {
		said = kit.T("The file already exists.")
	}
	d.env.Notify(style.Success, f.title, said)
	done()
	return nil
}

type fileEditorProps struct {
	desk
	file file
	done func()
}

// fileEditor edits one of the files as a whole.
var fileEditor = component.New(func(c *state.Ctx, props fileEditorProps) element.Node {
	read := kit.UseQuery(c, func(ctx context.Context) (*configv1.ReadResponse, error) {
		return props.api().Read(ctx, &configv1.ReadRequest{Profile: props.profile, Path: props.file.path})
	}, props.file.path, props.profile)
	result, setResult := state.UseState[*configv1.WriteResponse](c, nil)
	// Each answer gets its own form, which starts with the text that was read.
	type load struct {
		answer *configv1.ReadResponse
		number int
	}
	last := state.UseRef(c, load{})
	if last.Current.answer != read.Value {
		last.Current = load{answer: read.Value, number: last.Current.number + 1}
	}
	// The answer for a missing file without text is empty. Everywhere else, an empty answer means that no answer has arrived yet.
	switch {
	case read.Err != nil:
		return kit.Failed(read.Err, read.Reload)
	case read.Value == nil:
		return kit.Loading("")
	}
	return element.Fragment(fileForm(fileFormProps{
		fileEditorProps: props, stored: read.Value, reload: read.Reload, result: result, setResult: setResult,
	})).Key(kit.Number(last.Current.number))
})

type fileFormProps struct {
	fileEditorProps
	stored    *configv1.ReadResponse
	reload    func()
	result    *configv1.WriteResponse // The last write's result
	setResult func(*configv1.WriteResponse)
}

var fileForm = component.New(func(c *state.Ctx, props fileFormProps) element.Node {
	f := props.file
	stored, setStored := state.UseState(c, props.stored.GetText())
	text, setText := state.UseState(c, stored)
	exists, setExists := state.UseState(c, props.stored.GetExists())
	send := useSending(c)
	changed := text != stored

	write := func(ctx context.Context) error {
		answer, err := props.api().Write(ctx, &configv1.WriteRequest{
			Profile: props.profile, Path: f.path, Text: text, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		props.setResult(answer)
		setExists(true)
		setStored(text)
		if answer.GetProblem() == "" && answer.GetChanged() == 0 {
			props.env.Notify(style.Success, f.title, kit.T("Saved %s.", f.path))
		}
		props.done()
		if f.keys && answer.GetProblem() == "" {
			// The server masks newly typed secrets, so the text is read again.
			props.reload()
		}
		return nil
	}
	save := func() {
		send.run(func(ctx context.Context) error {
			latest, err := props.api().Read(ctx, &configv1.ReadRequest{Profile: props.profile, Path: f.path})
			if err != nil {
				return err
			}
			if latest.GetText() == stored {
				return write(ctx)
			}
			props.env.Confirm(kit.Confirmation{
				Title: f.title, Tone: style.Danger, Yes: kit.T("Save mine"), No: kit.T("Go back"),
				Body: kit.T("The file has changed since you opened it. Saving replaces those changes with your text."), Run: write,
			})
			return nil
		})
	}
	about := kit.T("%s. Ctrl+G opens it in your editor.", f.path)
	if f.keys {
		about = joined(about, kit.T("Secrets are masked. Leave a mask unchanged to keep its secret."))
	}
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: send.busy || !changed, Do: save},
		{Label: kit.T("Show changes"), Key: "alt+d", Global: true, Disabled: !changed, Do: func() {
			props.env.Show(kit.T("Changes to %s", f.title), component.DiffView(component.DiffViewProps{Old: stored, New: text, FileName: f.path}))
		}},
		{
			Label: kit.T("Reload"), Key: "alt+r", Global: true, Confirm: either(changed, kit.T("Discard your changes?"), ""),
			Do: props.reload,
		},
		{Label: kit.T("Create with defaults"), Hidden: exists, Run: func(ctx context.Context) error {
			return props.seed(ctx, f, func() {
				props.reload()
				props.done()
			})
		}},
	}},
		writeResult(props.result),
		props.refused(send.err, nil, func() {}),
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: f.title, AutoFocus: true, Style: kit.Fill}, Value: state.Bind(text, setText),
				},
				Placeholder: either(exists, kit.T("The file is empty."), kit.T("The file is missing. Saving creates it.")),
			},
			Lines: component.Lines{LineNumbers: true}, ExternalEditor: true,
			OnEditorError: func(err error) { props.env.Fail(f.title, err) },
		}),
	)
})

// writeResult shows a write's result: how many variables it changed, and any problems in the saved text.
func writeResult(r *configv1.WriteResponse) element.Node {
	if r == nil {
		return nil
	}
	var said []element.Node
	if names := r.GetChangedNames(); len(names) > 0 {
		said = append(said, kit.Banner(style.Success, kit.N(r.GetChanged(), "%d variable changed: %s.", "%d variables changed: %s.",
			r.GetChanged(), kit.Language().List(names...))))
	}
	for _, problem := range strings.Split(r.GetProblem(), "\n") {
		if problem = strings.TrimSpace(problem); problem != "" {
			said = append(said, kit.Banner(style.Warning, kit.T("The file was saved, but part of it cannot be read: %s", problem)))
		}
	}
	return component.Col(component.Props{FlexShrink: style.Off}, said...)
}
