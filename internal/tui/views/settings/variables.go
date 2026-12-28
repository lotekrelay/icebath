package settings

import (
	"context"
	"slices"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type variablesProps struct{ desk }

// variable is a variable that the settings or the providers read, or that the keys file has.
type variable struct {
	*configv1.Variable
	required bool
	stored   bool   // The keys file has it
	locked   string // Reason it cannot be changed here
}

// variableList is a profile's variables, with the path to its keys file.
type variableList struct {
	path string
	all  []variable
}

// variables shows the variables in the keys file and the variables that something reads, and lets the user set and remove them.
var variables = component.New(func(c *state.Ctx, props variablesProps) element.Node {
	listed := kit.UseQuery(c, func(ctx context.Context) (*variableList, error) { return props.readVariables(ctx) }, props.profile)
	var names []string
	if listed.Value != nil {
		for _, v := range listed.Value.all {
			names = append(names, v.GetName())
		}
	}
	useChanges(c, props.desk, names, listed.Reload)
	return kit.Load(listed, func(list *variableList) element.Node {
		return variableTable(variableTableProps{desk: props.desk, list: list, reload: listed.Reload})
	})
})

// readVariables combines the check's report on variables with the names in the keys file.
func (d desk) readVariables(ctx context.Context) (*variableList, error) {
	files, err := d.api().Files(ctx, &configv1.FilesRequest{Profile: d.profile})
	if err != nil {
		return nil, err
	}
	found, err := d.api().Check(ctx, &configv1.CheckRequest{Profile: d.profile})
	if err != nil {
		return nil, err
	}
	file, err := d.api().Read(ctx, &configv1.ReadRequest{Profile: d.profile, Path: files.GetEnv()})
	if err != nil {
		return nil, err
	}
	stored := namesIn(file.GetText())
	list := &variableList{path: files.GetEnv()}
	known := map[string]bool{}
	add := func(v *configv1.Variable, required bool) {
		if known[v.GetName()] {
			return
		}
		known[v.GetName()] = true
		one := variable{Variable: v, required: required, stored: slices.Contains(stored, v.GetName())}
		if slices.Contains(files.GetManagedEnv(), v.GetName()) {
			one.locked = kit.T("Your administrator sets this variable.")
		}
		list.all = append(list.all, one)
	}
	for _, v := range found.GetRequired() {
		add(v, true)
	}
	for _, v := range found.GetOptional() {
		add(v, false)
	}
	for _, name := range slices.Concat(stored, files.GetManagedEnv()) {
		add(&configv1.Variable{Name: name, Set: true}, false)
	}
	rank := func(v variable) int {
		switch {
		case v.required && !v.GetSet():
			return 0
		case v.stored:
			return 1
		case v.GetSet():
			return 2
		}
		return 3
	}
	slices.SortStableFunc(list.all, func(a, b variable) int { return rank(a) - rank(b) })
	return list, nil
}

// namesIn returns the variable names that a keys file's text sets.
func namesIn(text string) []string {
	var names []string
	for _, line := range strings.Split(text, "\n") {
		name, _, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
		if name = strings.TrimSpace(name); ok && name != "" && !strings.HasPrefix(name, "#") && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

type variableTableProps struct {
	desk
	list   *variableList
	reload func()
}

var variableTable = component.New(func(c *state.Ctx, props variableTableProps) element.Node {
	env := props.env
	selected, setSelected := state.UseState(c, "")
	add := addVariable(props.desk, func(name string) {
		setSelected(name)
		props.reload()
	})
	reload := kit.Action{Label: kit.T("Reload"), Key: "r", Do: props.reload}
	kit.UseActions(c, kit.T("Variables"), add, reload)
	set := func(v variable) {
		hint := v.GetPrompt()
		if len(v.GetSettings()) > 0 {
			hint = joined(sentence(hint), kit.T("Used by %s.", kit.Language().List(v.GetSettings()...)))
		}
		env.Prompt(kit.Prompt{
			Title: v.GetName(), Label: kit.T("Value"), Hint: hint, Secret: v.GetSecret(), Yes: kit.T("Save"),
			Submit: func(ctx context.Context, value string) error {
				return props.put(ctx, v.GetName(), v.GetName(), value, "", props.reload)
			},
		})
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		kit.Quiet(kit.T("Variables keep keys and passwords out of the settings files. They are stored in %s.", props.list.path)),
		kit.Buttons(add, reload),
		kit.Table(kit.TableProps[variable]{
			Label: kit.T("Variables"), Items: props.list.all, Key: func(v variable) string { return v.GetName() }, Filter: true,
			Selected: state.Bind(selected, setSelected),
			Empty:    kit.T("No variables are set, and none are needed."),
			Columns: []kit.Column[variable]{
				{Title: kit.T("Name"), Width: style.Fr(3), Text: func(v variable) string { return v.GetName() }},
				{Title: kit.T("State"), Width: 14, Text: stateText, Tone: stateTone},
				{Title: kit.T("Purpose"), Width: style.Fr(4), Quiet: true, Text: func(v variable) string {
					return kit.Or(v.GetAbout(), strings.Join(v.GetSettings(), ", "))
				}},
			},
			OnOpen: func(v variable) {
				if v.locked == "" {
					set(v)
				}
			},
			Actions: func(v variable) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Set"), Key: "e", Primary: true, Disabled: v.locked != "", Do: func() { set(v) }},
					{
						Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: !v.stored, Disabled: v.locked != "",
						Confirm: kit.T("Remove %s from the keys file? Its value will be lost.", v.GetName()),
						Run:     func(ctx context.Context) error { return props.unset(ctx, v.GetName(), v.GetName(), props.reload) },
					},
					{Label: kit.T("Value in use"), Key: "u", Do: func() { props.showValue(v.GetName()) }},
					{Label: kit.T("Get a key"), Key: "o", Hidden: v.GetSignupUrl() == "", Do: func() { env.OpenLink(v.GetSignupUrl()) }},
				}
			},
		}),
	)
})

// stateText says whether a variable is set, and where.
func stateText(v variable) string {
	switch {
	case v.locked != "":
		return kit.T("Administrator")
	case v.stored:
		return kit.T("In the file")
	case v.GetSet():
		return kit.T("Environment")
	case v.required:
		return kit.T("Missing")
	}
	return kit.T("Not set")
}

func stateTone(v variable) style.Tone {
	switch {
	case v.stored, v.GetSet():
		return style.Success
	case v.required:
		return style.Danger
	}
	return style.Neutral
}

// addVariable returns the action that sets a new variable and calls done with its name.
func addVariable(d desk, done func(name string)) kit.Action {
	return kit.Action{Label: kit.T("Add a variable"), Key: "a", Primary: true, Do: func() {
		d.env.Dialog(kit.Dialog{Title: kit.T("Add a variable"), Width: 72, Body: func(shut func()) element.Node {
			return fenced(nil, variableForm(variableFormProps{desk: d, shut: shut, done: done}))
		}})
	}}
}

type variableFormProps struct {
	desk
	shut func()
	done func(name string)
}

var variableForm = component.New(func(c *state.Ctx, props variableFormProps) element.Node {
	name, setName := state.UseState(c, "")
	value, setValue := state.UseState(c, "")
	send := useSending(c)
	upper := strings.ToUpper(strings.TrimSpace(name))
	verdict := useCheck(c, props.desk, upper, draft{typed: true, text: value}, upper != "" && value != "")
	save := func() {
		if upper == "" || value == "" {
			return
		}
		send.run(func(ctx context.Context) error {
			return props.put(ctx, upper, upper, value, "", func() {
				props.shut()
				props.done(upper)
			})
		})
	}
	field := func(label, hint, value string, set func(string), focus bool) component.TextField {
		return component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: label, AutoFocus: focus}, Hint: hint, Value: state.Bind(value, set), Required: true,
			},
			OnSubmit: func(string) { save() },
		}
	}
	said := element.Node(nil)
	if r := verdict.Value; r.GetProblem() != "" {
		said = kit.Toned(r.GetProblem(), style.Danger)
	}
	return component.Col(component.Props{Gap: 1},
		component.Input(component.InputProps{TextField: field(kit.T("Name"), kit.T("Uppercase letters, digits and underscores, such as MY_API_KEY."), name, setName, true)}),
		component.Input(component.InputProps{TextField: field(kit.T("Value"), "", value, setValue, false), Mask: '•'}),
		said,
		props.refused(send.err, nil, props.shut),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End}, busyMark(send.busy), kit.Buttons(
			kit.Action{Label: kit.T("Close"), Do: props.shut},
			kit.Action{Label: kit.T("Save"), Primary: true, Tone: style.Primary, Disabled: send.busy || upper == "" || value == "", Do: save},
		)),
	)
})
