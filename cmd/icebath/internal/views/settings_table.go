package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
)

// entryActions returns what the user can do with a table entry: open its fields or change its one value, rename it, delete it and
// copy its key.
func (k settingsKit) entryActions(r settingsRow) []kit.Action {
	w, table, name := k.w, r.table, r.entry
	locked := table.GetLocked()
	open := kit.Action{Key: "enter", Title: w.T("edit"), Main: true, Off: locked, Run: func() { k.editEntry(table, name, r.value) }}
	if settingsRecord(table) {
		open = kit.Action{Key: "enter", Title: w.T("open"), Main: true,
			Run: func() { k.push(settingsLevel{at: settingsEntry, key: table.GetKey(), entry: name}) }}
	}
	return []kit.Action{open,
		{Key: "r", Title: w.T("rename"), Off: locked, Run: func() { k.renameEntry(table, name) }},
		{Key: "d", Title: w.T("delete"), Danger: true, Off: locked, Run: func() { k.deleteEntry(table, name, false) }},
		k.copyAction(icebath.EntryKey(table.GetKey(), name)),
	}
}

// editEntry changes the one value of an entry: a toggle flips at once, a choice opens its choices, and any other value opens a field,
// masked for a secret.
func (k settingsKit) editEntry(table *configv1.Setting, name string, value any) {
	w := k.w
	key := icebath.EntryKey(table.GetKey(), name)
	title := w.T("%s in %s", k.entryTitle(table, name), k.title(table))
	field := settingsScalar(table)
	secret := table.GetSecret() || field.GetSecret()
	switch {
	case field.GetKind() == configv1.Kind_KIND_TOGGLE:
		on, _ := value.(bool)
		values := []icebath.SettingValue{{Key: key, Value: !on}}
		if !on && field.GetConsent() != "" {
			k.consent(title, field.GetConsent(), func() error { return k.write(title, values, true) })
			return
		}
		k.run.Do(w.T("Settings"), func(context.Context, core.Conn) error { return k.write(title, values, false) })
	case len(field.GetOptions()) > 0 && !secret:
		options := k.declared(field.GetOptions())
		k.nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: title, Options: options, Current: settingsText(value), Close: close,
				Submit: func(_ context.Context, picked string) error {
					return k.write(title, []icebath.SettingValue{{Key: key, Value: picked}}, false)
				}})
		})
	default:
		about := cmp.Or(field.GetDescription(), table.GetDescription())
		shown := settingsText(value)
		if secret {
			shown = ""
			about = strings.TrimSpace(about + " " + w.T("A value is stored. What you type replaces it."))
		} else if field == nil {
			about = strings.TrimSpace(about + " " + w.T("Type text, or a list or a mapping such as [a, b] or {key: value}."))
		}
		k.nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: title, About: about, Hint: field.GetZero(), Value: shown, Secret: secret, Action: w.T("Save"),
				Close: close,
				Submit: func(_ context.Context, text string) error {
					if secret && strings.TrimSpace(text) == "" {
						return nil
					}
					return k.put(title, key, text, field.GetInputTag(), false)
				}})
		})
	}
}

// renameEntry gives a table entry another name, keeping every field and secret it has: one of the names the table allows when it
// lists them, and a name the user types otherwise.
func (k settingsKit) renameEntry(table *configv1.Setting, name string) {
	w := k.w
	title := w.T("Rename %s", k.entryTitle(table, name))
	rename := func(to string) error {
		if to = strings.TrimSpace(to); to == "" || to == name {
			return nil
		}
		if problem, err := k.validName(table.GetKey(), to, name); err != nil || problem != "" {
			return settingsErr(err, problem)
		}
		answer, err := core.Call(k.app, func(ctx context.Context, conn core.Conn) (*configv1.RenameResponse, error) {
			return configv1connect.NewConfigServiceClient(conn).Rename(ctx, &configv1.RenameRequest{Profile: k.profile,
				Key: icebath.EntryKey(table.GetKey(), name), To: to, RequestId: uuid.NewString()})
		})
		if err != nil {
			return err
		}
		k.saved(answer.GetNote())
		k.focus("entry:" + to)
		return nil
	}
	if names := k.free(table, name); len(table.GetEntry().GetNames()) > 0 {
		k.nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: title, Options: names, Current: name, Close: close,
				Submit: func(_ context.Context, to string) error { return rename(to) }})
		})
		return
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: title, Hint: cmp.Or(table.GetEntry().GetName(), w.T("New name")), Value: name, Action: w.T("Rename"),
			Close: close, Submit: func(_ context.Context, to string) error { return rename(to) }})
	})
}

// deleteEntry removes an entry and every value it has from a table, after the user confirms. leave goes back from the level of the
// entry once it is gone.
func (k settingsKit) deleteEntry(table *configv1.Setting, name string, leave bool) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete %s?", k.entryTitle(table, name)), Detail: k.title(table),
			About: w.T("Removes this entry and all of its values, including secrets."), Action: w.T("Delete"), Danger: true,
			Close: close,
			Run: func(context.Context) error {
				if err := k.unset(icebath.EntryKey(table.GetKey(), name)); err != nil {
					return err
				}
				if leave {
					k.pop()
				}
				return nil
			}})
	})
}

// addEntry asks for a new table entry's name, and for each value the entry has to have, checks the name, and saves the entry. A name
// the table allows is picked from its list. An entry with fields opens next, so the user goes on to set the rest.
func (k settingsKit) addEntry(table *configv1.Setting) {
	w := k.w
	entry := table.GetEntry()
	title := w.T("Add %s", cmp.Or(entry.GetNoun(), w.T("entry")))
	label := cmp.Or(entry.GetName(), w.T("Name"))
	record := settingsRecord(table)
	var needed []*configv1.Setting
	var asked []kit.Field
	switch scalar := settingsScalar(table); {
	case record:
		for _, field := range entry.GetFields() {
			if field.GetNeed() && !field.GetInternal() && field.GetKey() != "" {
				needed = append(needed, field)
				asked = append(asked, k.field("field:"+field.GetKey(), field, table.GetSecret()))
			}
		}
	case scalar != nil:
		asked = append(asked, k.field("value", scalar, table.GetSecret()))
	default:
		asked = append(asked, kit.Field{Key: "value", Label: w.T("Value"), Hint: "{key: value}",
			Help: w.T("Type text, or a list or a mapping such as [a, b] or {key: value}.")})
	}
	// create checks the name, saves the entry with the values typed for it, and shows it.
	create := func(name string, values map[string]string) error {
		name = strings.TrimSpace(name)
		if problem, err := k.validName(table.GetKey(), name, ""); err != nil || problem != "" {
			return settingsErr(err, problem)
		}
		key := icebath.EntryKey(table.GetKey(), name)
		if !record {
			if err := k.put(title, key, values["value"], settingsScalar(table).GetInputTag(), false); err != nil {
				return err
			}
			k.focus("entry:" + name)
			return nil
		}
		mapping := map[string]any{}
		for _, field := range needed {
			var value any = values["field:"+field.GetKey()]
			if field.GetKind() == configv1.Kind_KIND_TOGGLE {
				value = values["field:"+field.GetKey()] == "true"
			}
			settingsPlace(mapping, strings.Split(field.GetKey(), "."), value)
		}
		if err := k.write(title, []icebath.SettingValue{{Key: key, Value: mapping}}, false); err != nil {
			return err
		}
		k.push(settingsLevel{at: settingsEntry, key: table.GetKey(), entry: name})
		return nil
	}
	free := k.free(table, "")
	named := len(entry.GetNames()) > 0
	if len(asked) == 0 {
		k.nav.Ask(func(close func()) m.Node {
			if named {
				return kit.Pick(kit.PickProps{Title: title, Options: free, Close: close,
					Submit: func(_ context.Context, name string) error { return create(name, nil) }})
			}
			return kit.Prompt(kit.PromptProps{Title: title, About: table.GetDescription(), Hint: label, Action: w.T("Add"), Close: close,
				Submit: func(_ context.Context, name string) error { return create(name, nil) }})
		})
		return
	}
	fields := append([]kit.Field{{Key: "name", Label: label, Needed: true}}, asked...)
	if named {
		fields[0].Kind, fields[0].Options = kit.FieldChoice, free
		if len(free) > 0 {
			fields[0].Value = free[0].Value
		}
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, About: table.GetDescription(), Fields: fields, Action: w.T("Add"), Close: close,
			Submit: func(_ context.Context, values map[string]string) error { return create(values["name"], values) }})
	})
}

// field returns the form field that asks for a declared entry field value, by its kind.
func (k settingsKit) field(key string, s *configv1.Setting, secret bool) kit.Field {
	field := kit.Field{Key: key, Label: k.title(s), Help: s.GetDescription(), Hint: s.GetDefaultShown(), Needed: true}
	switch {
	case s.GetKind() == configv1.Kind_KIND_TOGGLE:
		field.Kind, field.Value, field.Needed = kit.FieldToggle, icebath.ValueText(s.GetDefaultValue()), false
		if field.Value != "true" {
			field.Value = "false"
		}
	case len(s.GetOptions()) > 0:
		field.Kind, field.Options = kit.FieldChoice, k.declared(s.GetOptions())
		field.Value = icebath.ValueText(s.GetDefaultValue())
	case secret || s.GetSecret():
		field.Kind, field.Hint = kit.FieldSecret, ""
	}
	return field
}

// free returns the names a table allows that no entry has yet, keeping the name keep.
func (k settingsKit) free(table *configv1.Setting, keep string) []kit.Option {
	taken := k.held.entries(table)
	var options []kit.Option
	for _, option := range k.declared(table.GetEntry().GetNames()) {
		if option.Value == keep || !slices.ContainsFunc(taken, func(name string) bool {
			return name == option.Value || table.GetEntry().GetIgnoreCase() && strings.EqualFold(name, option.Value)
		}) {
			options = append(options, option)
		}
	}
	return options
}

// validName asks the server whether a new entry in the table at table, or the entry from when it is renamed, can take name, and
// returns what is wrong with the name, or nothing when it is fine.
func (k settingsKit) validName(table, name, from string) (string, error) {
	answer, err := core.Call(k.app, func(ctx context.Context, conn core.Conn) (*configv1.ValidateResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Validate(ctx, &configv1.ValidateRequest{Profile: k.profile, Key: table,
			Input: &configv1.ValidateRequest_Name{Name: name}, From: from})
	})
	return answer.GetProblem(), err
}

// settingsPlace puts value into mapping at path, making a mapping for each group on the way.
func settingsPlace(mapping map[string]any, path []string, value any) {
	if len(path) == 0 {
		return
	}
	if len(path) == 1 {
		mapping[path[0]] = value
		return
	}
	inner, ok := mapping[path[0]].(map[string]any)
	if !ok {
		inner = map[string]any{}
		mapping[path[0]] = inner
	}
	settingsPlace(inner, path[1:], value)
}

// settingsErr returns err, or problem as an error when err is nil.
func settingsErr(err error, problem string) error {
	if err != nil {
		return err
	}
	return errors.New(problem)
}
