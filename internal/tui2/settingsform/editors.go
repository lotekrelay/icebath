package settingsform

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// room is how wide a field may get.
var room = style.Style{Width: style.Full, MaxWidth: 72}

// toggle turns a setting on and off.
var toggle = component.New(func(c *state.Ctx, p editorProps) element.Node {
	on := p.on(p.n, p.x)
	word := "Off"
	if on {
		word = "On"
	}
	if _, going := p.n.saving(p.x.GetKey()); !going {
		word = shown(p.x)
	}
	// Space turns it. Enter opened the setting, so a second Enter by habit changes nothing.
	hold := func(ev *event.KeyEvent) {
		if ev.Matches("enter") {
			ev.PreventDefault()
			ev.StopPropagation()
		}
	}
	return component.Switch(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: word, Tooltip: p.x.GetTitle(), OnKeyDown: hold},
		Value: state.Bind(on, func(next bool) { p.turn(p.x, next) })}})
})

// numeric reports whether a setting takes a number or a duration, which the server reads from typed text with its unit.
func numeric(x *configv1.Setting) bool {
	return x.GetKind() == configv1.Kind_KIND_NUMBER || x.GetKind() == configv1.Kind_KIND_DURATION
}

// text returns the value of a setting as a person types it. Zero stands for nothing where the server treats it so.
func text(x *configv1.Setting) string {
	if numeric(x) {
		input := cmp.Or(x.GetInput(), icebath.ValueText(x.GetValue()))
		if (x.GetEmpty() || x.GetUnlimited()) && icebath.ValueText(x.GetValue()) == "0" {
			return ""
		}
		return input
	}
	return icebath.ValueText(x.GetValue())
}

// typed edits a text, a number or a duration.
var typed = component.New(func(c *state.Ctx, p editorProps) element.Node {
	x := p.x
	kept := text(x)
	d, going := p.n.drafts[x.GetKey()]
	now := kept
	if going {
		now = d.text
	}
	long, lengthen := state.UseState(c, strings.Contains(now, "\n"))
	browsing, browse := state.UseState(c, false)
	l := state.Use(c, link.Current)
	tag := ""
	if numeric(x) {
		tag = x.GetInputTag()
	}
	said := useCheck(c, x, now, tag, going)
	save := func(string) {
		if now == kept {
			p.book.drop(x.GetKey())
			return
		}
		p.save(x, now, now, tag, nil)
	}
	// A bare number counts in the setting's unit. Text that names its unit, such as 1h, stands by itself.
	unit, hint := "", x.GetBounds()
	if _, err := strconv.ParseFloat(now, 64); err == nil && tag != "" {
		unit = tag
	} else if tag != "" && now == "" {
		hint = strings.TrimPrefix(hint+", in "+tag, ", ")
	}
	if numeric(x) && said.shown != "" && said.shown != now {
		hint = said.shown
	}
	problem := said.problem
	if v := p.n.verdicts[x.GetKey()]; v.bad && problem == "" {
		problem = v.text
	}
	field := component.TextField{Placeholder: x.GetZero(), OnSubmit: save, Field: component.Field[string]{
		Props: component.Props{Tooltip: x.GetTitle(), Style: room}, Value: state.Bind(now, func(next string) { p.book.write(x, next) }),
		Hint: hint, Err: wrongWith(problem)}}
	var input element.Node
	if long {
		input = component.TextArea(component.TextAreaProps{TextField: field, Rows: 6, MaxRows: 14, ExternalEditor: true,
			OnEditorError: func(err error) {
				l.Tell(link.Notice{ID: "editor", Tone: link.Broke, Title: "Your editor did not open", Body: err.Error()})
			}})
	} else {
		input = component.Input(component.InputProps{TextField: field, Suffix: unit})
	}
	var buttons []ui.Command
	if going {
		key := "enter"
		if long {
			key = "ctrl+enter"
		}
		buttons = append(buttons, ui.Can("Save", key, func() { save(now) }), ui.Can("Undo", "esc", func() { p.book.drop(x.GetKey()) }))
	}
	if !numeric(x) && x.GetPath() == nil && len(x.GetStarts()) == 0 && !long {
		buttons = append(buttons, ui.Can("Several lines", "", func() { lengthen(true) }))
	}
	if x.GetPath() != nil && !l.Here().Remote() {
		buttons = append(buttons, ui.Can("Browse", "", func() { browse(true) }))
	}
	var files element.Node
	if browsing {
		files = picker(pickerProps{x: x, at: now, done: func(path string) {
			if browse(false); path != "" {
				p.save(x, path, path, "", nil)
			}
		}})
	}
	return component.Col(component.Props{RowGap: style.Zero}, input, ui.Buttons(false, buttons...), files)
})

type pickerProps struct {
	x    *configv1.Setting
	at   string
	done func(path string)
}

// picker finds a file or a folder on this computer, which is the server's computer too.
var picker = component.New(func(c *state.Ctx, p pickerProps) element.Node {
	dir := p.at
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	if _, err := os.Stat(dir); !filepath.IsAbs(p.at) || err != nil {
		dir, _ = os.UserHomeDir()
	}
	pick := map[configv1.PathKind]component.Pick{configv1.PathKind_PATH_KIND_FOLDER: component.PickDirs, configv1.PathKind_PATH_KIND_UNSPECIFIED: component.PickAny}[p.x.GetPath().GetKind()]
	return ui.Dialog(component.DialogProps{Title: p.x.GetTitle(), Width: style.Clamp(40, style.Full-6, 84), Open: state.Bind(true, func(bool) { p.done("") })},
		component.FilePicker(component.FilePickerProps{Dir: state.Default(dir), Pick: pick, Field: component.Field[string]{
			Props: component.Props{AutoFocus: true, Height: 14}, Value: state.Bind("", p.done)}}))
})

// secret replaces a secret. What is saved never shows, and never stands in the field.
var secret = component.New(func(c *state.Ctx, p editorProps) element.Node {
	x := p.x
	d := p.n.drafts[x.GetKey()]
	standing, hint := ui.Status(ui.Off, cmp.Or(x.GetZero(), "Not set")), "Type the value"
	if set(x) {
		standing, hint = ui.Status(ui.Good, "Set"), "Type a new value to replace it"
	}
	save := func(string) {
		if d.text != "" {
			p.save(x, d.text, d.text, "", nil)
		}
	}
	var buttons element.Node
	if d.text != "" {
		buttons = ui.Buttons(false, ui.Can("Save", "enter", func() { save("") }), ui.Can("Undo", "esc", func() { p.book.drop(x.GetKey()) }))
	}
	return component.Col(component.Props{}, standing,
		component.Input(component.InputProps{Mask: '•', TextField: component.TextField{Placeholder: hint, OnSubmit: save, Field: component.Field[string]{
			Props: component.Props{Tooltip: x.GetTitle(), Style: room}, Value: state.Bind(d.text, func(next string) { p.book.write(x, next) }), Hint: x.GetBounds(), Err: p.refused()}}}), buttons)
})

// useOptions is a hook that reads the choices for a setting.
func useOptions(c *state.Ctx, x *configv1.Setting) link.Data[*configv1.OptionsResponse] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Key: x.GetKey()})
	}, x.GetKey(), x.GetValue())
}

// optionOf returns a choice as a control lists it.
func optionOf(o *configv1.Option) component.Choice[string] {
	return component.Choice[string]{Item: component.Item{ID: "value:" + o.GetValue(), Label: cmp.Or(o.GetTitle(), o.GetValue()), Description: o.GetDescription(),
		Badge: o.GetBadge(), Group: o.GetGroup(), Disabled: o.GetUnavailable(), Keywords: []string{o.GetValue()}}, Value: o.GetValue()}
}

// choice picks one of the values the server lists, or types one where the server takes that.
var choice = component.New(func(c *state.Ctx, p editorProps) element.Node {
	x := p.x
	return ui.Show(useOptions(c, x), func(all *configv1.OptionsResponse) element.Node {
		options := make([]component.Choice[string], 0, len(all.GetOptions())+1)
		sets := map[string]map[string]string{}
		blank := false
		for _, o := range all.GetOptions() {
			options, sets[o.GetValue()] = append(options, optionOf(o)), o.GetSets()
			blank = blank || o.GetValue() == ""
		}
		if x.GetEmpty() && !blank {
			options = append([]component.Choice[string]{{Item: component.Item{ID: "none", Label: cmp.Or(x.GetZero(), "Not set")}}}, options...)
		}
		now := icebath.ValueText(x.GetValue())
		if value, going := p.n.saving(x.GetKey()); going {
			now, _ = value.(string)
		}
		pick := func(value string) {
			if value == "" && icebath.ValueText(x.GetDefaultValue()) == "" {
				p.reset(x)
				return
			}
			p.save(x, "", value, "", sets[value])
		}
		choices := component.Choices[string]{Options: options, Filter: component.Filter{Show: len(options) > 8 || all.GetAllowCustom(), Placeholder: "Filter"}}
		if all.GetAllowCustom() {
			choices.OnCustom, choices.Filter.Placeholder = pick, "Filter, or type a value"
		}
		var about, note element.Node
		for _, o := range all.GetOptions() {
			if o.GetValue() == now && o.GetDescription() != "" && o.GetDescription() != o.GetTitle() {
				about = ui.Quiet(o.GetDescription(), ui.Prose)
			}
		}
		if all.GetNote() != "" {
			note = ui.Status(ui.Attention, all.GetNote())
		}
		return component.Col(component.Props{}, landing(landingProps{p.desk, x.GetKey(), ui.Select(component.SelectProps[string]{Choices: choices, Placeholder: cmp.Or(now, x.GetZero()),
			Field: component.Field[string]{Value: state.Bind(now, pick), Props: component.Props{Tooltip: x.GetTitle(), Style: room}, Hint: x.GetBounds()}})}), about, note)
	})
})

// list edits a list: its items in order, and what adds one.
var list = component.New(func(c *state.Ctx, p editorProps) element.Node {
	x := p.x
	items := p.items(p.n, x)
	at, choose := state.UseState(c, "0")
	d := p.n.drafts[x.GetKey()]
	put := func(typed string, next []any) { p.put(x, typed, next) }
	index, _ := strconv.Atoi(at)
	index = min(index, len(items)-1)

	named := chosen(x)
	options := useNamed(c, x, named)
	titles := map[string]string{}
	for _, o := range options.GetOptions() {
		titles[o.GetValue()] = o.GetTitle()
	}
	add := func(value string) {
		if value = strings.TrimSpace(value); value == "" {
			return
		}
		next := slices.Clone(items)
		if d.item > 0 && d.item <= len(next) {
			next[d.item-1] = value
		} else {
			next = append(next, value)
		}
		put(d.text, next)
	}
	remove := func() {
		if index >= 0 {
			put("", slices.Delete(slices.Clone(items), index, index+1))
		}
	}
	move := func(by int) {
		if to := index + by; x.GetOrdered() && index >= 0 && to >= 0 && to < len(items) {
			next := slices.Clone(items)
			next[index], next[to] = next[to], next[index]
			choose(strconv.Itoa(to))
			put("", next)
		}
	}
	keys := func(ev *event.KeyEvent) {
		switch {
		case ev.Matches("delete"), ev.Matches("backspace"):
			remove()
		case ev.Matches("shift+up"):
			move(-1)
		case ev.Matches("shift+down"):
			move(1)
		default:
			return
		}
		ev.PreventDefault()
		ev.StopPropagation()
	}
	var held element.Node = ui.Quiet(cmp.Or(x.GetZero(), "No items"))
	if len(items) > 0 {
		hint := "Delete takes the item out"
		if x.GetOrdered() {
			hint += ", Shift+Up and Shift+Down move it"
		}
		if !named {
			hint = "Enter changes the item. " + hint
		}
		lines := make([]string, len(items))
		for i, one := range items {
			lines[i], _ = icebath.EncodeValue(one)
			lines[i] = cmp.Or(icebath.ValueText(lines[i]), lines[i])
		}
		held = component.Col(component.Props{}, component.List(component.ListProps[string]{Label: x.GetTitle() + " items", Items: lines, MaxHeight: 8, OnKeyDown: keys,
			Selected: state.Bind(strconv.Itoa(max(index, 0)), choose),
			OnActivate: func(e component.Entry[string]) {
				if !named {
					p.book.change(x, e.Item, e.Index+1)
				}
			},
			Render: func(e component.Entry[string]) element.Node {
				place := ""
				if x.GetOrdered() {
					place = strconv.Itoa(e.Index+1) + ". "
				}
				title := titles[e.Item]
				if title == e.Item {
					title = ""
				}
				return component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, component.Text(place+cmp.Or(title, e.Item), ui.Line))
			}}), ui.Quiet(hint+".", ui.Prose))
	}
	var more element.Node
	switch {
	case !named:
		more = enter(enterProps{editorProps: p, add: add})
	case options == nil:
		more = component.Spinner(component.SpinnerProps{Label: "Loading"})
	default:
		more = landing(landingProps{p.desk, x.GetKey(), offer(p, options, items, add)})
	}
	return component.Col(component.Props{Gap: 1}, more, held)
})

// change starts to change an item of a list.
func (b book) change(x *configv1.Setting, text string, item int) {
	b.write(x, text)
	b.Update(func(n notes) notes {
		d := n.drafts[x.GetKey()]
		d.item = item
		n.drafts = with(n.drafts, x.GetKey(), d)
		return n
	})
}

// useNamed is a hook that reads the choices for the items of a list, and nothing for a list of free text.
func useNamed(c *state.Ctx, x *configv1.Setting, named bool) *configv1.OptionsResponse {
	got := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.OptionsResponse, error) {
		if !named {
			return nil, nil
		}
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Key: x.GetKey()})
	}, x.GetKey(), named)
	value, _ := got.Value()
	if value == nil && got.Err() != nil {
		return &configv1.OptionsResponse{AllowCustom: true, Note: "The choices could not be read. " + link.Sentence(got.Err())}
	}
	return value
}

// offer lists the choices that are not in a list yet, to add one.
func offer(p editorProps, all *configv1.OptionsResponse, held []any, add func(string)) element.Node {
	x := p.x
	var options []component.Choice[string]
	for _, o := range all.GetOptions() {
		if !slices.Contains(held, any(o.GetValue())) {
			options = append(options, optionOf(o))
		}
	}
	choices := component.Choices[string]{Options: options, Filter: component.Filter{Show: true, Placeholder: "Filter"}}
	if all.GetAllowCustom() {
		choices.OnCustom, choices.Filter.Placeholder = add, "Filter, or type a value"
	}
	var note element.Node
	if all.GetNote() != "" {
		note = ui.Status(ui.Attention, all.GetNote())
	}
	return component.Col(component.Props{}, ui.Select(component.SelectProps[string]{Choices: choices, Placeholder: "New " + cmp.Or(x.GetEntry().GetNoun(), "item"),
		Field: component.Field[string]{Value: state.Bind("\x00", add), Props: component.Props{Tooltip: "Add to " + x.GetTitle(), Style: room}, Hint: x.GetBounds()}}), note)
}

type enterProps struct {
	editorProps
	add func(value string)
}

// enter types an item to add to a list, or changes one.
var enter = component.New(func(c *state.Ctx, p enterProps) element.Node {
	x := p.x
	d, going := p.n.drafts[x.GetKey()]
	noun := cmp.Or(x.GetEntry().GetNoun(), "item")
	label, act := "New "+noun, "Add"
	about := "Add to " + x.GetTitle()
	if d.item > 0 {
		label, act = "Change "+noun+" "+strconv.Itoa(d.item), "Save"
		about = label
	}
	field := state.UseRef(c, component.TextHandle{})
	state.UseLayoutEffect(c, func() state.Cleanup {
		if d.item > 0 {
			field.Current.Focus() // The person picked the item to change.
		}
		return nil
	}, state.On(d.item))
	var buttons element.Node
	if going {
		buttons = ui.Buttons(false, ui.Can(act, "enter", func() { p.add(d.text) }), ui.Can("Undo", "esc", func() { p.book.drop(x.GetKey()) }))
	}
	return component.Col(component.Props{}, component.Input(component.InputProps{TextField: component.TextField{Ref: field, Placeholder: label, OnSubmit: p.add,
		Field: component.Field[string]{Value: state.Bind(d.text, func(next string) { p.book.write(x, next) }), Props: component.Props{Tooltip: about, Style: room}, Hint: x.GetBounds(), Err: p.refused()}}}), buttons)
})

// written edits a value without a declared shape as the text the settings file holds.
var written = component.New(func(c *state.Ctx, p editorProps) element.Node {
	x := p.x
	d, going := p.n.drafts[x.GetKey()]
	now := x.GetValue()
	if going {
		now = d.text
	}
	problem, set := state.UseState(c, "")
	if v := p.n.verdicts[x.GetKey()]; v.bad && problem == "" {
		problem = v.text
	}
	save := func(string) {
		value, err := icebath.DecodeValue(now)
		if err != nil {
			set(err.Error())
			return
		}
		set("")
		p.save(x, now, value, "", nil)
	}
	var buttons element.Node
	if going {
		buttons = ui.Buttons(false, ui.Can("Save", "ctrl+enter", func() { save(now) }), ui.Can("Undo", "esc", func() { p.book.drop(x.GetKey()) }))
	}
	return component.Col(component.Props{}, component.TextArea(component.TextAreaProps{Rows: 6, MaxRows: 14, ExternalEditor: true, TextField: component.TextField{OnSubmit: save,
		Field: component.Field[string]{Props: component.Props{Tooltip: x.GetTitle(), Style: room}, Value: state.Bind(now, func(next string) { p.book.write(x, next) }),
			Hint: "YAML, such as {name: value}", Err: wrongWith(problem)}}}), buttons)
})
