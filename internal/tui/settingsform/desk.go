package settingsform

import (
	"cmp"
	"maps"
	"slices"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// desk is what the parts of a form share.
type desk struct {
	*schema
	book   book
	nav    shell.Nav
	here   ui.Trail
	page   string
	wide   bool
	aim    string // The setting whose editor takes the keyboard next.
	settle func() // Says that it did.
	reload func()
}

func (d desk) at(wide bool) desk {
	d.wide = wide
	return d
}

// editable reports whether ConfigService changes the setting for this window.
func editable(x *configv1.Setting) bool { return !x.GetCustom() && x.GetLocked() == "" }

// save writes a value to a setting, with what the choice sets beside it. typed is the draft that it saves.
func (d desk) save(x *configv1.Setting, typed string, value any, tag string, sets map[string]string) {
	ch := d.change(x, typed, value)
	ch.values[0].Tag = tag
	d.beside(ch, sets)
	d.book.save(ch)
}

// put saves the items of a list. The field that adds to it is free at once for the next item, and gets its text back when the server
// refuses it.
func (d desk) put(x *configv1.Setting, typed string, items []any) {
	ch := d.change(x, typed, items)
	ch.drops = typed != ""
	d.book.save(ch)
}

// reset takes a setting back to its default, with the settings its choice set beside it.
func (d desk) reset(x *configv1.Setting) { d.book.save(d.back(x)) }

func (d desk) back(x *configv1.Setting) *change {
	sets := map[string]string{}
	for _, key := range x.GetPicker().GetBeside() {
		sets[key] = icebath.ResetValue
	}
	ch := d.change(x, "", nil)
	ch.drops = true
	d.beside(ch, sets)
	return ch
}

// change returns the change that gives a setting a value.
func (d desk) change(x *configv1.Setting, typed string, value any) *change {
	ch := &change{key: x.GetKey(), title: x.GetTitle(), typed: typed, was: x.GetValue(), item: d.book.Get().drafts[x.GetKey()].item,
		values: []icebath.SettingValue{{Key: x.GetKey(), Value: value}}, touches: []touch{{x, value}}, marked: d.marked(x)}
	if in := d.sections[cmp.Or(x.GetPlace(), x.GetSection())]; in != nil && x.GetKind() == configv1.Kind_KIND_TOGGLE {
		ch.title = in.GetTitle() + ", " + x.GetTitle() // Many are called "Enabled".
	}
	return ch
}

// marked reports whether some change of a setting, or of the table it is a field of, needs the person's consent.
func (d desk) marked(x *configv1.Setting) bool {
	return x.GetConsent() != "" || x.GetEntryOf() != "" && d.kept(x.GetEntryOf()).GetConsent() != ""
}

// beside adds what a choice sets in other settings to a change.
func (d desk) beside(ch *change, sets map[string]string) {
	for _, key := range slices.Sorted(maps.Keys(sets)) {
		ch.values = append(ch.values, icebath.SettingValue{Key: key, Value: icebath.Encoded(sets[key])})
		if x := d.kept(key); x != nil {
			value, _ := icebath.DecodeValue(sets[key])
			ch.touches, ch.marked = append(ch.touches, touch{x, value}), ch.marked || d.marked(x)
		}
	}
}

// tableWith returns what the value of a table becomes with one entry changed. Nil takes the entry out.
func tableWith(table *configv1.Setting, name string, entry any) map[string]any {
	value, _ := icebath.DecodeValue(table.GetValue())
	all, _ := value.(map[string]any)
	if entry == nil {
		return without(all, name)
	}
	return with(all, name, entry)
}

// on returns whether a switch is on, as the newest change leaves it.
func (d desk) on(n notes, x *configv1.Setting) bool {
	if value, going := n.saving(x.GetKey()); going {
		on, _ := value.(bool)
		return on
	}
	return icebath.ValueText(x.GetValue()) == "true"
}

func (d desk) turn(x *configv1.Setting, on bool) { d.save(x, "", on, "", nil) }

// items returns the items of a list, as the newest change leaves them. Each keeps the type it has in the settings file.
func (d desk) items(n notes, x *configv1.Setting) []any {
	if value, going := n.saving(x.GetKey()); going {
		if items, ok := value.([]any); ok {
			return items
		}
	}
	value, _ := icebath.DecodeValue(x.GetValue())
	items, _ := value.([]any)
	return items
}

// commands returns what can be done with a setting besides editing it.
func (d desk) commands(x *configv1.Setting) []ui.Command {
	var all []ui.Command
	switch {
	case x.GetCustom():
		// The service that manages the setting has a page, or a slash command.
		domain := x.GetDomain()
		if page, ok := d.nav.Registry().Target(domain.GetDomain()); ok && domain.GetDomain() != "" {
			all = append(all, ui.Can("Open "+cmp.Or(domain.GetLabel(), page.Title), "o", func() { d.nav.Open(domain.GetDomain(), domain.GetResource()) }))
		} else if x.GetSlash() != "" {
			all = append(all, ui.Can("Run /"+x.GetSlash(), "o", func() { d.nav.Say("/" + x.GetSlash()) }))
		}
	case x.GetLocked() != "":
	case x.GetSecret():
		if set(x) {
			all = append(all, ui.Can("Remove the saved value", "r", func() {
				d.book.remove(d.back(x), link.Question{Title: "Remove " + x.GetTitle() + "?",
					Text: x.GetDescription() + "\nThe saved value cannot be shown, so keep a copy of it if you need it again.", Yes: "Remove", Danger: true})
			}))
		}
	case x.GetChanged() || x.GetInvalid():
		all = append(all, ui.Can("Back to the default", "r", func() { d.reset(x) }))
	}
	return all
}
