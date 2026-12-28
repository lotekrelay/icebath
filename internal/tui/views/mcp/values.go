package mcp

import (
	"context"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// valuesProps are the props of valuesTab.
type valuesProps struct {
	desk   desk
	listed *mcpv1.ListResponse
	row    string // Value to select first
}

// value is a value that server settings refer to as ${NAME}.
type value struct {
	name  string
	saved bool     // It is saved in the profile
	set   bool     // It has a value, from the profile or from the environment
	users []string // Servers that use it
}

// valuesOf returns the values that a profile has saved and the values that its servers use. It does not know which of them are set.
func valuesOf(r *mcpv1.ListResponse) []value {
	found := map[string]*value{}
	at := func(name string) *value {
		if found[name] == nil {
			found[name] = &value{name: name}
		}
		return found[name]
	}
	for _, name := range r.GetKept() {
		at(name).saved = true
	}
	for _, s := range r.GetServers() {
		for _, name := range s.GetValues() {
			v := at(name)
			v.users = append(v.users, s.GetName())
		}
	}
	all := make([]value, 0, len(found))
	for _, v := range found {
		all = append(all, *v)
	}
	slices.SortFunc(all, func(a, b value) int { return strings.Compare(a.name, b.name) })
	return all
}

// valuesTab lists the values. It shows only their names, never their contents.
var valuesTab = component.New(func(c *state.Ctx, props valuesProps) element.Node {
	d := props.desk
	selected, choose := state.UseState(c, props.row)
	names := make([]string, 0, len(props.listed.GetKept()))
	for _, v := range valuesOf(props.listed) {
		names = append(names, v.name+" "+strings.Join(v.users, " "))
	}
	looked := asked(c, kit.UseQuery(c, func(ctx context.Context) ([]value, error) {
		listed, err := d.api().List(ctx, &mcpv1.ListRequest{Profile: d.profile})
		if err != nil {
			return nil, err
		}
		all := valuesOf(listed)
		for i := range all {
			answer, err := d.api().HasValue(ctx, &mcpv1.HasValueRequest{Profile: d.profile, Name: all[i].name})
			if err != nil {
				return nil, err
			}
			all[i].set = answer.GetSet()
		}
		return all, nil
	}, d.profile), strings.Join(names, "\n"))
	known := looked.Value
	var problem element.Node
	if looked.Err != nil {
		problem = kit.Banner(style.Warning, kit.Said(looked.Err))
	}
	return kit.Body(kit.BodyProps{Plain: true,
		About: kit.T("Keys and other values that server settings refer to as ${NAME}. The settings file keeps only the reference."),
		Actions: []kit.Action{
			{Label: kit.T("Save a value"), Key: "a", Primary: true, Do: func() { d.setValue("") }},
			{Label: kit.T("Look up a value"), Key: "l", Do: d.lookUp},
		}},
		problem, kit.Table(kit.TableProps[value]{
			Label: kit.T("Values"), Items: known, Key: func(v value) string { return v.name }, Filter: len(known) > 8,
			Selected: state.Bind(selected, choose), Empty: kit.T("No values are saved, and the servers do not use any."),
			Columns: []kit.Column[value]{
				{Title: kit.T("Name"), Width: style.Fr(2), Text: func(v value) string { return v.name }},
				{Title: kit.T("State"), Width: 20, Text: value.words, Tone: value.tone},
				{Title: kit.T("Used by"), Width: style.Fr(3), Quiet: true, Text: func(v value) string { return strings.Join(v.users, ", ") }},
			},
			OnOpen: func(v value) { d.setValue(v.name) },
			Actions: func(v value) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Set"), Key: "e", Do: func() { d.setValue(v.name) }},
					{Label: kit.T("Clear"), Key: "d", Tone: style.Danger, Disabled: !v.saved,
						Confirm: kit.T("Clear %s? The value is deleted, and servers that use it no longer get it.", v.name),
						Run: func(ctx context.Context) error {
							_, err := d.api().SetValue(ctx, &mcpv1.SetValueRequest{Profile: d.profile, Name: v.name})
							if err == nil {
								changed()
								d.env.Done(kit.T("%s is cleared", v.name))
							}
							return err
						}},
				}
			},
		}))
})

// words describes where a value comes from.
func (v value) words() string {
	switch {
	case v.saved && v.set:
		return kit.T("Saved")
	case v.set:
		return kit.T("In the environment")
	}
	return kit.T("Not set")
}

// tone returns the tone for a value's state.
func (v value) tone() style.Tone {
	if v.set {
		return style.Success
	}
	return style.Warning
}

// setValue asks for a value and saves it. If the name is empty, it asks for the name too.
func (d desk) setValue(name string) {
	saved := func(ctx context.Context, request *mcpv1.SetValueRequest) error {
		if _, err := d.api().SetValue(ctx, request); err != nil {
			return err
		}
		changed()
		d.env.Notify(style.Success, kit.T("%s is saved", request.GetName()), kit.T("Server settings refer to it as ${%s}.", request.GetName()))
		return nil
	}
	hint := kit.T("It is saved in the profile's keys file and is not shown again.")
	if name == "" {
		d.env.Ask(kit.T("Save a value"), kit.FormProps{
			Message: &mcpv1.SetValueRequest{Profile: d.profile}, Secret: []string{"value"}, Yes: kit.T("Save"), Tone: style.Primary,
			Labels:   map[string]string{"name": kit.T("Name"), "value": kit.T("Value")},
			Hints:    map[string]string{"name": kit.T("Letters, digits and _, such as GITHUB_TOKEN."), "value": hint},
			OnSubmit: func(ctx context.Context, m proto.Message) error { return saved(ctx, m.(*mcpv1.SetValueRequest)) },
		})
		return
	}
	d.env.Prompt(kit.Prompt{Title: kit.T("Set %s", name), Label: kit.T("Value"), Hint: hint, Secret: true, Yes: kit.T("Save"),
		Submit: func(ctx context.Context, text string) error {
			return saved(ctx, &mcpv1.SetValueRequest{Profile: d.profile, Name: name, Value: text})
		},
	})
}

// lookUp asks for a name and shows whether it has a value, in the profile or in the environment.
func (d desk) lookUp() {
	d.env.Prompt(kit.Prompt{Title: kit.T("Look up a value"), Label: kit.T("Name"), Placeholder: "GITHUB_TOKEN", Yes: kit.T("Look up"),
		Hint: kit.T("Shows whether the value is set in the profile or in the server's environment, but never the value itself."),
		Submit: func(ctx context.Context, name string) error {
			name = strings.TrimSpace(name)
			answer, err := d.api().HasValue(ctx, &mcpv1.HasValueRequest{Profile: d.profile, Name: name})
			if err != nil {
				return err
			}
			if answer.GetSet() {
				d.env.Notify(style.Success, name, kit.T("It is set."))
			} else {
				d.env.Notify(style.Warning, name, kit.T("It is not set."))
			}
			return nil
		},
	})
}
