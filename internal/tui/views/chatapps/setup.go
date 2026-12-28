package chatapps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// setupProps are the props of setupPage.
type setupProps struct {
	app  string
	set  map[string]string // Options to start with
	save bool              // Saves the files as soon as the material has loaded
}

// setupPage shows everything needed to create a chat app's bot at its vendor and connect it: the steps, options, files and commands. It
// loads the material again whenever an option or one of the app's settings changes.
var setupPage = component.New(func(c *state.Ctx, props setupProps) element.Node {
	env := kit.Use(c)
	k := useKnown(c)
	r, _ := k.row(props.app)
	title := kit.Or(r.link.GetTitle(), props.app)
	given := state.UseBinding(c, state.Default(maps.Clone(props.set)))
	// Typed values are sent after a short pause in typing.
	sent := state.UseDebounce(c, given.Get(), 400*time.Millisecond)
	changes := useSettings(c, r.made.GetSettings())
	// A save is only valid for the same options and settings.
	saved, setSaved := state.UseState(c, savedFiles{})
	made := kit.UseQuery(c, func(ctx context.Context) (*setupv1.MaterialResponse, error) {
		return setup(env).Material(ctx, &setupv1.MaterialRequest{App: props.app, Options: sent})
	}, props.app, sent, changes)
	// The tabs and their typed text stay while the material for other options is loading.
	made = useKept(c, made, props.app)
	shown := made
	if saved.of == made.Value && saved.made != nil {
		shown.Value = saved.made
	}
	save := func(ctx context.Context) error {
		answer, err := setup(env).Material(ctx, &setupv1.MaterialRequest{App: props.app, Options: given.Get(), Save: true})
		if err != nil {
			return err
		}
		setSaved(savedFiles{of: made.Value, made: answer})
		paths := make([]string, len(answer.GetFiles()))
		for i, f := range answer.GetFiles() {
			paths[i] = f.GetPath()
		}
		env.Notify(style.Success, kit.T("Saved on the server's computer"), strings.Join(paths, "\n"))
		return nil
	}
	first := state.UseRef(c, props.save)
	state.UseEffect(c, func() state.Cleanup {
		if first.Current && made.Loaded {
			first.Current = false
			env.Go(kit.T("Save the files"), save)
		}
		return nil
	}, state.On(made.Loaded))

	files := shown.Value.GetFiles()
	return kit.Body(kit.BodyProps{
		Group: kit.T("Set up %s", title),
		About: kit.T("Everything %s needs before the agent can answer there.", title),
		Actions: []kit.Action{
			{Label: kit.T("Save the files"), Key: "w", Primary: true, Hidden: len(files) == 0, Run: save},
			{Label: kit.T("Settings"), Key: "e", Hidden: r.link == nil, Do: func() { env.Open(kit.SettingsView, r.link.GetSection()) }},
			{Label: kit.T("Turn on"), Key: "o", Hidden: r.link == nil || !can(r, gatewayv1.AppAction_APP_ACTION_TURN_ON),
				Run: func(ctx context.Context) error { return turnOn(ctx, env, r) }},
			{Label: kit.T("Reload"), Key: "r", Do: made.Reload},
		},
	}, component.Col(component.Props{Key: "material", Style: kit.Fill}, kit.Load(shown, func(m *setupv1.MaterialResponse) element.Node {
		return kit.Tabs("",
			kit.Tab{ID: "steps", Label: kit.T("Steps"), Badge: count(len(m.GetSteps())), Content: steps(m.GetSteps())},
			kit.Tab{ID: "options", Label: kit.T("Options"), Badge: count(len(m.GetOptions())), Content: options(m.GetOptions(), given)},
			kit.Tab{ID: "files", Label: kit.T("Files"), Badge: count(len(files)), Content: filesTab(filesProps{files: files})},
			kit.Tab{ID: "commands", Label: kit.T("Commands"), Badge: count(len(m.GetCommands())), Content: commands(m.GetCommands())},
			kit.Tab{ID: "left", Label: kit.T("Left out"), Badge: count(len(m.GetLeftOut())), Content: leftOut(m.GetLeftOut())},
		)
	})))
})

// savedFiles is a save's answer, with the material that was shown at the time.
type savedFiles struct {
	of, made *setupv1.MaterialResponse
}

// useSettings returns a number that changes after each change to a setting in a section, no matter who made the change.
func useSettings(c *state.Ctx, section string) int {
	env := kit.Use(c)
	changes := kit.UseStream(c, func(ctx context.Context, emit func(int)) error {
		if section == "" {
			return nil
		}
		listed, err := configv1connect.NewConfigServiceClient(env.Conn()).List(ctx, &configv1.ListRequest{Bare: true})
		if err != nil {
			return err
		}
		var keys []string
		for _, s := range listed.GetSettings() {
			if strings.HasPrefix(s.GetKey(), section+".") {
				keys = append(keys, s.GetKey())
			}
		}
		n := 0
		return env.Client.FollowSettings(ctx, "", keys, func([]icebath.Change) {
			// The first call delivers the current values, which are not a change.
			if n++; n > 1 {
				emit(n)
			}
		})
	}, section)
	return changes.Value
}

// steps shows the steps in order, with links that can be opened.
func steps(all []string) element.Node {
	if len(all) == 0 {
		return kit.Empty(kit.T("There are no steps to follow."))
	}
	var b strings.Builder
	for i, step := range all {
		fmt.Fprintf(&b, "%d. %s\n\n", i+1, step)
	}
	return scroll(component.Markdown(component.MarkdownProps{Content: b.String()}))
}

// options is the form for the material's options. An empty option uses its default.
func options(all []*setupv1.MaterialOption, given state.Binding[map[string]string]) element.Node {
	if len(all) == 0 {
		return kit.Empty(kit.T("There are no options for this app."))
	}
	fields := make([]element.Node, len(all))
	for i, o := range all {
		key := o.GetKey()
		value, typed := given.Get()[key]
		if !typed {
			value = o.GetValue()
		}
		bound := state.Bind(value, func(next string) {
			given.Update(func(now map[string]string) map[string]string {
				all := maps.Clone(now)
				if all == nil {
					all = map[string]string{}
				}
				all[key] = next
				return all
			})
		})
		hint := joined(o.GetAbout(), bounds(o))
		if len(o.GetChoices()) > 0 {
			choices := make([]component.Choice[string], len(o.GetChoices()))
			for j, choice := range o.GetChoices() {
				choices[j] = component.Choice[string]{Value: choice.GetValue(), Item: component.Item{
					ID: choice.GetValue(), Label: kit.Or(choice.GetTitle(), choice.GetValue()), Description: choice.GetAbout(),
				}}
			}
			fields[i] = component.Select(component.SelectProps[string]{
				Field:   component.Field[string]{Props: component.Props{Key: key, Label: o.GetTitle()}, Hint: hint, Value: bound},
				Choices: component.Choices[string]{Options: choices, Filter: component.Filter{Show: len(choices) > 8}},
			})
			continue
		}
		fields[i] = component.Input(component.InputProps{TextField: component.TextField{
			Field:       component.Field[string]{Props: component.Props{Key: key, Label: o.GetTitle()}, Hint: hint, Value: bound},
			Placeholder: o.GetDefaultValue(), MaxLength: int(o.GetMost()),
		}})
	}
	return scroll(fields...)
}

// bounds describes how long an option's value has to be.
func bounds(o *setupv1.MaterialOption) string {
	least, most := o.GetLeast(), o.GetMost()
	switch {
	case least > 0 && most > 0:
		return kit.T("From %d to %d characters.", least, most)
	case least > 0:
		return kit.T("At least %d characters.", least)
	case most > 0:
		return kit.T("At most %d characters.", most)
	}
	return ""
}

// commands lists the bot's commands in the chat app.
func commands(all []*setupv1.MaterialCommand) element.Node {
	return kit.Table(kit.TableProps[*setupv1.MaterialCommand]{
		Label: kit.T("Commands"), Items: all, Key: (*setupv1.MaterialCommand).GetName, Filter: len(all) > 8,
		Empty: kit.T("The bot does not have its own commands in this app."),
		Columns: []kit.Column[*setupv1.MaterialCommand]{
			{Title: kit.T("Command"), Width: 20, Text: func(m *setupv1.MaterialCommand) string { return "/" + m.GetName() }},
			{Title: kit.T("Description"), Width: style.Fr(3), Text: (*setupv1.MaterialCommand).GetDescription},
			{Title: kit.T("Arguments"), Width: style.Fr(2), Quiet: true, Text: (*setupv1.MaterialCommand).GetUsage},
		},
	})
}

// leftOut lists the commands missing from the chat app's command list. Enter shows the full reason.
func leftOut(all []*setupv1.MaterialLeftOut) element.Node {
	return leftOutTab(all)
}

var leftOutTab = component.New(func(c *state.Ctx, all []*setupv1.MaterialLeftOut) element.Node {
	env := kit.Use(c)
	return kit.Table(kit.TableProps[*setupv1.MaterialLeftOut]{
		Label: kit.T("Commands left out"), Items: all, Key: (*setupv1.MaterialLeftOut).GetName, Filter: len(all) > 8,
		Empty: kit.T("No commands are left out."),
		Columns: []kit.Column[*setupv1.MaterialLeftOut]{
			{Title: kit.T("Command"), Width: 20, Text: func(m *setupv1.MaterialLeftOut) string { return "/" + m.GetName() }},
			{Title: kit.T("Why, and how to run it"), Width: style.Fr(1), Text: (*setupv1.MaterialLeftOut).GetReason},
		},
		OnOpen: func(m *setupv1.MaterialLeftOut) { env.Show("/"+m.GetName(), component.Text(m.GetReason())) },
	})
})

// filesProps are the props of filesTab.
type filesProps struct {
	files []*setupv1.MaterialFile
}

// filesTab shows the files to paste or upload at the vendor.
var filesTab = component.New(func(c *state.Ctx, props filesProps) element.Node {
	env := kit.Use(c)
	chosen, choose := state.UseState(c, "")
	if len(props.files) == 0 {
		return kit.Empty(kit.T("There are no files. Follow the steps to create the bot by hand."))
	}
	file := props.files[0]
	names := make([]kit.Action, 0, len(props.files))
	for _, f := range props.files {
		if f.GetName() == chosen {
			file = f
		}
	}
	for _, f := range props.files {
		names = append(names, kit.Action{Label: f.GetName(), Primary: f == file, Hidden: len(props.files) == 1, Do: func() { choose(f.GetName()) }})
	}
	content := []byte(file.GetText())
	if len(content) == 0 {
		content = file.GetData()
	}
	var body element.Node
	if file.GetText() != "" {
		body = component.ScrollView(component.ScrollViewProps{Props: component.Props{Key: file.GetName(), Style: kit.Fill}},
			component.CodeBlock(component.CodeBlockProps{Code: file.GetText(), Language: file.GetName()}))
	} else {
		body = kit.Quiet(kit.T("This file is not text. Save it and upload it at the vendor."))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Files"), Actions: append(names,
		kit.Action{Label: kit.T("Copy"), Key: "y", Hidden: file.GetText() == "" || !utf8.ValidString(file.GetText()),
			Do: func() { env.Copy(file.GetText()) }},
		kit.Action{Label: kit.T("Save on this computer"), Key: "s", Do: func() { saveHere(env, file.GetName(), content) }},
	)},
		kit.Facts(
			kit.Fact{Label: kit.T("File"), Value: file.GetName()},
			kit.Fact{Label: kit.T("Purpose"), Value: file.GetAbout()},
			kit.Fact{Label: kit.T("Kind"), Value: joined(file.GetContentType()+",", kit.Size(float64(len(content))))},
			kit.Fact{Label: kit.T("Saved as"), Value: file.GetPath(), Tone: style.Success, Hint: kit.T("On the server's computer")},
		),
		body,
	)
})

// saveHere asks for a folder on this computer and writes a file there. It never overwrites an existing file.
func saveHere(env *kit.Env, name string, content []byte) {
	env.PickFile(kit.FilePick{Title: kit.T("Choose a folder for %s", name), Folder: true, Pick: func(_ context.Context, folder string) error {
		path := filepath.Join(folder, filepath.Base(name))
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			return errors.New(kit.T("%s already exists. Choose another folder.", path))
		}
		if err == nil {
			_, err = file.Write(content)
			err = errors.Join(err, file.Close())
		}
		if err != nil {
			return errors.New(kit.T("The file could not be saved in %s. Choose a folder with write access.", folder))
		}
		env.Notify(style.Success, kit.T("Saved on this computer"), path)
		return nil
	}})
}
