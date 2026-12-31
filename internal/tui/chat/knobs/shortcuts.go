package knobs

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// owned is what the profile keeps for its conversations.
type owned struct {
	aliases  []*agentv1.ModelAlias
	commands []*agentv1.QuickCommand
	voices   []*agentv1.Personality
}

func readOwned(ctx context.Context, conn link.Conn, profileName string) (owned, error) {
	agent := agentv1connect.NewAgentServiceClient(conn)
	aliases, err := agent.Aliases(ctx, &agentv1.AliasesRequest{Profile: profileName})
	if err != nil {
		return owned{}, err
	}
	commands, err := agent.QuickCommands(ctx, &agentv1.QuickCommandsRequest{Profile: profileName})
	if err != nil {
		return owned{}, err
	}
	voices, err := agent.Personalities(ctx, &agentv1.PersonalitiesRequest{Profile: profileName})
	return owned{aliases.GetAliases(), commands.GetCommands(), voices.GetPersonalities()}, err
}

// has reports whether the profile keeps an entry of that name.
func (o owned) has(t target) bool {
	switch t.table {
	case shortcuts:
		return slices.ContainsFunc(o.aliases, func(a *agentv1.ModelAlias) bool { return a.GetName() == t.name })
	case quick:
		return slices.ContainsFunc(o.commands, func(q *agentv1.QuickCommand) bool { return "/"+q.GetName() == t.name })
	}
	return slices.ContainsFunc(o.voices, func(v *agentv1.Personality) bool { return v.GetName() == t.name })
}

// draft is an entry of one of the tables as a form holds it, with its fields by the key the server gives them.
type draft struct {
	table  knob
	was    string // The name it had, empty for a new one.
	name   string
	fields map[string]string
	keyed  bool // It has a secret the server keeps.
	worn   bool // It is the personality of this conversation.
}

// target names an entry of a table.
type target struct {
	table knob
	name  string
}

// shortcutsView lists the profile's names for models, its quick commands and its personalities, and adds, changes, removes and uses them.
var shortcutsView = component.View(func(c *state.Ctx) element.Node {
	f := useFacts(c)
	open, edit := state.UseState[*draft](c, nil)
	changer := useChanger(c, f, false, func() {})
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (owned, error) { return readOwned(ctx, conn, f.profile) }, f.profile)
	state.UseEffect(c, func() state.Cleanup {
		if f.changes > 0 {
			listed.Reload()
		}
		return nil
	}, state.On(f.changes))

	remove := link.Do(c, link.Act[target]{Name: "Remove", Inline: true, Done: func(target, link.Outcome) { changer.clear(); listed.Reload(); f.refresh() },
		Ask: func(t target) *link.Question {
			noun := f.setting(t.table).GetEntry().GetNoun()
			return &link.Question{Title: "Remove the " + noun + " " + t.name + "?", Text: "Every conversation of the profile loses it. This cannot be undone.", Yes: "Remove", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
			gone, err := t.remove(ctx, conn, f.profile)
			if err != nil {
				return link.Outcome{}, err
			}
			left, err := readOwned(ctx, conn, f.profile)
			switch {
			case err != nil:
				return link.Outcome{}, err
			case left.has(t):
				return link.Judge(false, "It is still here.", "A settings file of your administrator keeps "+t.name+"."), nil
			case !gone:
				return link.Did("It was removed already."), nil
			}
			return link.Outcome{}, nil
		}})
	// The conversation goes on with its personality under the new name, once the change before it is over.
	renamed, follow := state.UseState(c, "")
	wear := state.UseEffectEvent(c, func() {
		if renamed != "" && !changer.pending() {
			follow("")
			changer.run(pick{knob: personality, value: renamed, reach: here})
		}
	})
	state.UseEffect(c, func() state.Cleanup { wear(); return nil }, state.On(renamed, changer.pending()))
	save := link.Do(c, link.Act[draft]{Name: "Save", Inline: true,
		Done: func(d draft, _ link.Outcome) {
			edit(nil)
			changer.clear() // What the change before said may no longer be so.
			listed.Reload()
			f.refresh()
			if name, moved := d.renamed(); moved && d.worn {
				follow(name)
			}
		},
		Call: func(ctx context.Context, conn link.Conn, d draft) (link.Outcome, error) {
			return link.Outcome{}, d.save(ctx, conn, f.profile, profiled(f.setting(personality)))
		}})

	if f.settings.Err() != nil {
		return ui.Show(f.settings, func(map[string]*configv1.Setting) element.Node { return nil })
	}
	all, has := listed.Value()
	if !has || f.setting(shortcuts) == nil {
		return ui.Show(listed, func(owned) element.Node {
			return ui.Show(f.settings, func(map[string]*configv1.Setting) element.Node { return nil })
		})
	}

	var items []entry
	add := func(table knob, name, value, about string, use ui.Command, fields map[string]string, keyed bool) {
		change := ui.Can("Edit", "e", func() {
			save.Clear()
			edit(&draft{table: table, was: name, name: name, fields: fields, keyed: keyed,
				worn: table == personalities && f.now(personality) == name})
		})
		items = append(items, entry{key: string(table) + ":" + name, group: f.setting(table).GetTitle(), name: name, value: value, about: about,
			commands: []ui.Command{use, change, ui.Do("Remove", "x", remove, target{table, name})}})
	}
	for _, a := range all.aliases {
		to := standsFor(a, f.provider())
		to.reach = here
		value := a.GetModel()
		if a.GetProvider() != "" {
			value += " on " + a.GetProvider()
		}
		run := ui.Can("Use here", "", func() { changer.run(to) })
		run.Busy = changer.pending()
		add(shortcuts, a.GetName(), value, "Answers this conversation with "+value+". Type /model "+a.GetName()+" to use it from the message field.",
			run,
			map[string]string{"model": a.GetModel(), "provider": a.GetProvider(), "base_url": a.GetBaseUrl(), "key_env": a.GetKeyEnv()}, a.GetHasApiKey())
	}
	for _, q := range all.commands {
		var kind string
		for _, field := range f.setting(quick).GetEntry().GetFields() {
			if field.GetKey() == "type" {
				kind = titled(field, q.GetType())
			}
		}
		add(quick, "/"+q.GetName(), cmp.Or(q.GetDescription(), q.GetCommand()), kind+": "+q.GetCommand(),
			ui.Can("Run", "", func() { f.chat.Say("/" + q.GetName()) }),
			map[string]string{"type": q.GetType(), "command": q.GetCommand(), "description": q.GetDescription()}, false)
	}
	inUse := f.now(personality)
	own := map[string]bool{}
	use := func(name string) ui.Command {
		command := ui.Can("Use here", "", func() { changer.run(pick{knob: personality, value: name, reach: here}) })
		command.Busy = changer.set.Pending()
		return command
	}
	for _, v := range all.voices {
		own[v.GetName()] = true
		about := strings.Join(slices.DeleteFunc([]string{v.GetSystemPrompt(), v.GetTone(), v.GetStyle()}, func(s string) bool { return s == "" }), "\n")
		add(personalities, v.GetName(), v.GetDescription(), about, use(v.GetName()),
			map[string]string{"description": v.GetDescription(), "system_prompt": v.GetSystemPrompt(), "tone": v.GetTone(), "style": v.GetStyle()}, false)
	}
	for _, o := range f.setting(personality).GetOptions() {
		if own[o.GetValue()] {
			continue
		}
		items = append(items, entry{key: string(personality) + ":" + o.GetValue(), group: "Personalities of icebath", name: o.GetTitle(), value: o.GetDescription(),
			about: "The profile keeps the choice for new conversations too.", commands: []ui.Command{use(o.GetValue())}})
	}
	for i := range items {
		if name, found := strings.CutPrefix(items[i].key, string(personalities)+":"); found && name == inUse || items[i].key == string(personality)+":"+inUse {
			items[i].tag = "in use"
		}
	}

	start := func(label, key string, table knob) ui.Command {
		return ui.Can(label, key, func() {
			save.Clear()
			fields := map[string]string{}
			for _, field := range f.setting(table).GetEntry().GetFields() {
				fields[field.GetKey()] = profiled(field)
			}
			edit(&draft{table: table, fields: fields})
		})
	}
	page := []ui.Command{start("New shortcut", "s", shortcuts), start("New quick command", "c", quick), start("New personality", "p", personalities)}
	var over element.Node
	if open != nil {
		over = editor(editorProps{*open, f, save, func() { edit(nil) }})
	}
	note := ui.Outcome(remove)
	if out, bad := changer.trouble(); bad {
		note = ui.Status(ui.StateOf(out.Tone), out.Text())
	} else if note == nil {
		note = ui.Outcome(changer.set)
	}
	return entries(entriesProps{label: "Shortcuts", items: items, page: page, over: over, note: note, old: []element.Node{old(listed), old(f.settings)}})
})

// remove takes the entry out of the profile and reports whether it was there.
func (t target) remove(ctx context.Context, conn link.Conn, profileName string) (bool, error) {
	agent := agentv1connect.NewAgentServiceClient(conn)
	switch t.table {
	case shortcuts:
		done, err := agent.RemoveAlias(ctx, &agentv1.RemoveAliasRequest{Profile: profileName, Name: t.name})
		return done.GetRemoved(), err
	case quick:
		done, err := agent.RemoveQuickCommand(ctx, &agentv1.RemoveQuickCommandRequest{Profile: profileName, Name: t.name})
		return done.GetRemoved(), err
	}
	done, err := agent.RemovePersonality(ctx, &agentv1.RemovePersonalityRequest{Profile: profileName, Name: t.name})
	return done.GetRemoved(), err
}

// renamed returns the name the entry gets, as the server keeps it, and whether an entry of that name takes the place of one with another.
func (d draft) renamed() (name string, moved bool) {
	name = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d.name), "/"))
	return name, d.was != "" && name != strings.TrimPrefix(d.was, "/")
}

// save stores the entry. The server has no way to rename one, so an entry with a new name is stored under it and the old one removed after.
// inUse is the profile's personality, which follows its new name.
func (d draft) save(ctx context.Context, conn link.Conn, profileName, inUse string) error {
	agent := agentv1connect.NewAgentServiceClient(conn)
	name, moved := d.renamed()
	keyed := false // As the server says now, since the list on screen can be older.
	if moved || d.was == "" {
		all, err := readOwned(ctx, conn, profileName)
		if err != nil {
			return err
		}
		shown := name
		if d.table == quick {
			shown = "/" + name
		}
		if all.has(target{d.table, shown}) {
			return errors.New("There is one called " + shown + " already. Give this one another name.")
		}
		keyed = slices.ContainsFunc(all.aliases, func(a *agentv1.ModelAlias) bool { return a.GetName() == d.was && a.GetHasApiKey() })
	}
	if keyed && moved && d.table == shortcuts && d.fields["api_key"] == "" {
		return errors.New("The server never hands out the key of " + d.was + ", so it cannot move to the new name. Type the key again.")
	}
	name = strings.TrimSpace(d.name) // The server's refusal of a name repeats it as it was typed.
	var err error
	switch d.table {
	case shortcuts:
		_, err = agent.SaveAlias(ctx, &agentv1.SaveAliasRequest{Profile: profileName, Alias: &agentv1.ModelAlias{Name: name, Model: d.fields["model"], Provider: d.fields["provider"],
			BaseUrl: d.fields["base_url"], ApiKey: d.fields["api_key"], KeyEnv: d.fields["key_env"]}})
	case quick:
		_, err = agent.SaveQuickCommand(ctx, &agentv1.SaveQuickCommandRequest{Profile: profileName, Command: &agentv1.QuickCommand{Name: name, Type: d.fields["type"],
			Command: d.fields["command"], Description: d.fields["description"]}})
	case personalities:
		_, err = agent.SavePersonality(ctx, &agentv1.SavePersonalityRequest{Profile: profileName, Personality: &agentv1.Personality{Name: name, Description: d.fields["description"],
			SystemPrompt: d.fields["system_prompt"], Tone: d.fields["tone"], Style: d.fields["style"]}})
	}
	if err != nil || !moved {
		return err
	}
	if _, err = (target{d.table, d.was}).remove(ctx, conn, profileName); err == nil && d.table == personalities && inUse == d.was {
		to, _ := d.renamed()
		_, err = configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: keys[personality], Profile: profileName, Value: quoted(to)})
	}
	return err
}

type editorProps struct {
	draft draft
	facts facts
	save  link.Doing[draft, struct{}]
	close func()
}

// editor edits an entry with the fields the server declares for its table. It stays open while the server refuses.
var editor = component.New(func(c *state.Ctx, p editorProps) element.Node {
	table := p.facts.setting(p.draft.table)
	title := "New " + table.GetEntry().GetNoun()
	if p.draft.was != "" {
		title = "Edit " + p.draft.was
	}
	models := link.Load(c, func(ctx context.Context, conn link.Conn) (shelf, error) {
		if p.draft.table != shortcuts {
			return shelf{}, nil
		}
		return readModels(ctx, conn, p.facts.profile, false)
	}, p.draft.table, p.facts.profile)
	known, _ := models.Value()
	fields := table.GetEntry().GetFields()
	rare := func(field *configv1.Setting) bool { return field.GetAdvanced() }
	more, open := state.UseState(c, slices.ContainsFunc(fields, func(field *configv1.Setting) bool { return rare(field) && p.draft.fields[field.GetKey()] != "" }))
	refused, over := p.save.Outcome()
	whole := more || p.draft.keyed || over && !refused.OK() // A refusal can concern a field that was out of view.
	return ui.Dialog(component.DialogProps{Title: title, NoClose: true, Width: style.Clamp(40, style.Full-6, 72), Open: state.Bind(true, func(bool) { p.close() })},
		component.Form(component.FormProps[draft]{Value: state.Default(p.draft), Action: p.save.Submit, Render: func(value state.Binding[draft]) element.Node {
			now := value.Get()
			nodes := []element.Node{component.Input(component.InputProps{Label: cmp.Or(table.GetEntry().GetName(), "Name"), Required: true, AutoFocus: true,
				Value: value.Field(func(d *draft) *string { return &d.name })})}
			for _, field := range fields {
				if rare(field) && !whole {
					continue
				}
				at := state.Bind(now.fields[field.GetKey()], func(next string) {
					value.Update(func(d draft) draft {
						d.fields = maps.Clone(d.fields)
						d.fields[field.GetKey()] = next
						return d
					})
				})
				nodes = append(nodes, control(field, at, known, now.keyed))
			}
			if slices.ContainsFunc(fields, rare) && !whole {
				nodes = append(nodes, component.Row(component.Props{}, ui.Button(ui.Can("More fields", "", func() { open(true) }), false)))
			}
			// The fields scroll in a low window, so that the buttons and what the server says about the entry stay in view.
			rows := max(p.facts.chat.Rows-9, 5)
			return component.Col(component.Props{Gap: 1}, component.ScrollView(component.ScrollViewProps{TabIndex: -1, MaxHeight: style.Cells(rows)}, component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, nodes...)),
				component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, component.Button(component.ButtonProps{Label: "Save", Submit: true, Material: style.Solid, Tone: style.Primary}),
					ui.Button(ui.Can("Cancel", "", p.close), false)))
		}}))
})

// control returns the input a field declares: its choices, its secret, or text.
func control(field *configv1.Setting, at state.Binding[string], known shelf, keyed bool) element.Node {
	label, hint := field.GetTitle(), strings.TrimSpace(field.GetDescription()+" "+field.GetHelp())
	kind, _, _ := strings.Cut(field.GetPicks(), ":")
	switch {
	case len(field.GetOptions()) > 0:
		var options []component.Choice[string]
		for _, o := range field.GetOptions() {
			options = append(options, component.Choice[string]{Item: component.Item{Label: o.GetTitle(), Description: o.GetDescription()}, Value: o.GetValue()})
		}
		return component.RadioGroup(component.RadioGroupProps[string]{Label: label, Options: options, Value: at})
	case kind == "provider":
		options := []component.Choice[string]{{Item: component.Item{Label: "The provider in use"}}}
		for _, one := range known.choices {
			if !slices.ContainsFunc(options, func(o component.Choice[string]) bool { return o.Value == one.pick.provider }) {
				options = append(options, component.Choice[string]{Item: component.Item{Label: one.group}, Value: one.pick.provider})
			}
		}
		if value := at.Get(); !slices.ContainsFunc(options, func(o component.Choice[string]) bool { return o.Value == value }) {
			options = append(options, component.Choice[string]{Item: component.Item{Label: value}, Value: value})
		}
		return ui.Select(component.SelectProps[string]{Label: label, Hint: hint, Options: options, Value: at})
	case field.GetSecret():
		if keyed {
			hint = "The server keeps the key it has when this stays empty."
		}
		return component.Input(component.InputProps{Label: label, Hint: hint, Mask: '•', Value: at})
	case kind == "model":
		var names []string
		for _, one := range known.choices {
			names = append(names, one.pick.value)
		}
		return component.Input(component.InputProps{Label: label, Hint: hint, Required: field.GetNeed(), Suggestions: names, Value: at})
	}
	return component.TextArea(component.TextAreaProps{SubmitOnEnter: true, Rows: 1, MaxRows: 6,
		TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Required: field.GetNeed(), Value: at}}})
}
