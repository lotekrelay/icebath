package settingsform

import (
	"cmp"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
)

// schema is what the server says about the settings of a profile, in the order the form shows them.
type schema struct {
	list     *configv1.ListResponse
	sections map[string]*configv1.Section
	settings map[string]*configv1.Setting // By key, the declared fields of table entries included.
	rows     []row                        // Every setting that is listed, in order.
}

// row is a setting in a form.
type row struct {
	*configv1.Setting
	heading string // The titles of the sections it stands under.
	area    string // The key of the area it belongs to.
}

// read puts a listing in order: the groups as the server orders them, each area with its own settings first, then the sections under it.
func read(list *configv1.ListResponse) *schema {
	s := &schema{list: list, sections: map[string]*configv1.Section{}, settings: map[string]*configv1.Setting{}}
	in, under := map[string][]*configv1.Setting{}, map[string][]*configv1.Section{}
	for _, x := range list.GetSettings() {
		s.settings[x.GetKey()] = x
		if x.GetEntryOf() == "" && !x.GetInternal() {
			at := cmp.Or(x.GetPlace(), x.GetSection())
			in[at] = append(in[at], x)
		}
	}
	for _, x := range list.GetSections() {
		s.sections[x.GetKey()] = x
		if !x.GetArea() && x.GetInto() == "" {
			under[x.GetParent()] = append(under[x.GetParent()], x)
		}
	}
	placed := map[string]bool{}
	var place func(x *configv1.Section, area string)
	place = func(x *configv1.Section, area string) {
		if placed[x.GetKey()] {
			return
		}
		placed[x.GetKey()] = true
		heading := strings.Join(append(slices.Clone(x.GetTrail()), x.GetTitle()), " / ")
		for _, one := range in[x.GetKey()] {
			s.rows = append(s.rows, row{one, heading, area})
		}
		for _, inner := range under[x.GetKey()] {
			place(inner, area)
		}
	}
	for _, x := range s.areas() {
		place(x, x.GetKey())
	}
	// A section that no area leads to, and one the server did not list, still show.
	for _, x := range list.GetSections() {
		if !x.GetArea() {
			place(x, cmp.Or(x.GetAreaOf(), x.GetKey()))
		}
	}
	for _, x := range list.GetSettings() {
		at := cmp.Or(x.GetPlace(), x.GetSection())
		if s.sections[at] == nil && x.GetEntryOf() == "" && !x.GetInternal() {
			s.rows = append(s.rows, row{x, at, at})
		}
	}
	return s
}

// areas returns the areas in the order of their groups.
func (s *schema) areas() []*configv1.Section {
	var all []*configv1.Section
	for _, group := range s.list.GetGroups() {
		for _, x := range s.list.GetSections() {
			if x.GetArea() && x.GetGroup() == group.GetId() {
				all = append(all, x)
			}
		}
	}
	for _, x := range s.list.GetSections() {
		if x.GetArea() && !slices.Contains(all, x) {
			all = append(all, x)
		}
	}
	return all
}

// group returns the title of the group an area is in.
func (s *schema) group(area *configv1.Section) string {
	for _, group := range s.list.GetGroups() {
		if group.GetId() == area.GetGroup() {
			return group.GetTitle()
		}
	}
	return ""
}

// ordinary reports whether the setting stands in a list by itself: ConfigService edits it, and no other setting's choice sets it.
func ordinary(x *configv1.Setting) bool { return !x.GetCustom() && x.GetCoveredBy() == "" }

// kept returns the setting with key, and nil for a key the server does not list. A key may name a table's entry's field.
func (s *schema) kept(key string) *configv1.Setting {
	if x := s.settings[key]; x != nil {
		return x
	}
	for known, x := range s.settings {
		if strings.EqualFold(known, key) {
			return x
		}
	}
	if table, name, field := s.inside(key); table != nil {
		for _, x := range s.fields(table, name) {
			if x.GetKey() == icebath.EntryKey(table.GetKey(), name, some(field)...) {
				return x
			}
		}
	}
	return nil
}

func some(text string) []string {
	if text == "" {
		return nil
	}
	return []string{text}
}

// inside splits a key that goes into a table: the table, the name of the entry, and the field of the entry, empty for the entry itself.
// table is nil for any other key.
func (s *schema) inside(key string) (table *configv1.Setting, name, field string) {
	for i := len(key) - 1; i > 0; i-- {
		if key[i] != '.' || key[i-1] == '\\' {
			continue
		}
		x := s.settings[key[:i]]
		if x == nil || x.GetKind() != configv1.Kind_KIND_TABLE {
			continue
		}
		parts := icebath.KeySegments(key[i+1:])
		if len(parts) == 0 {
			return nil, "", ""
		}
		return x, parts[0], strings.TrimPrefix(strings.TrimPrefix(key[i+1:], icebath.SettingKey(parts[0])), ".")
	}
	return nil, "", ""
}

// entries returns the names of the entries of a table, in order.
func entries(table *configv1.Setting) []string {
	value, _ := icebath.DecodeValue(table.GetValue())
	all, _ := value.(map[string]any)
	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// fields returns the settings of an entry: the declared fields as the server listed them, and otherwise as the table's schema declares
// them with the value the table holds. An entry that is one value is a single field with the entry's own key.
func (s *schema) fields(table *configv1.Setting, name string) []*configv1.Setting {
	value, _ := icebath.DecodeValue(table.GetValue())
	all, _ := value.(map[string]any)
	entry := all[name]
	var fields []*configv1.Setting
	for _, declared := range table.GetEntry().GetFields() {
		key := icebath.EntryKey(table.GetKey(), name, some(declared.GetKey())...)
		if x := s.settings[key]; x != nil {
			fields = append(fields, x)
			continue
		}
		x := proto.CloneOf(declared)
		held := entry
		for _, part := range icebath.KeySegments(declared.GetKey()) {
			inner, _ := held.(map[string]any)
			held = inner[part]
		}
		x.Value, x.Shown = x.GetDefaultValue(), cmp.Or(x.GetDefaultShown(), x.GetZero())
		if held != nil {
			x.Value, _ = icebath.EncodeValue(held)
			x.Shown, x.Changed = said(x), x.GetValue() != x.GetDefaultValue()
		}
		if x.GetKind() == configv1.Kind_KIND_NUMBER || x.GetKind() == configv1.Kind_KIND_DURATION {
			x.Input = icebath.ValueText(x.GetValue())
		}
		x.Key, x.EntryOf, x.Custom, x.Locked = key, table.GetKey(), table.GetCustom(), table.GetLocked()
		x.Title = cmp.Or(x.GetTitle(), name)
		// The keys a choice sets beside this one stand in the same entry.
		if x.GetPicker() != nil {
			for i, beside := range x.GetPicker().GetBeside() {
				if s.settings[beside] == nil {
					x.Picker.Beside[i] = icebath.EntryKey(table.GetKey(), name, beside)
				}
			}
		}
		fields = append(fields, x)
	}
	return fields
}

// said writes the value of a field the server did not put in words: the title of a choice, or the text itself.
func said(x *configv1.Setting) string {
	if x.GetSecret() {
		return "Set"
	}
	text := icebath.ValueText(x.GetValue())
	if items := icebath.ValueList(x.GetValue()); items != nil {
		text = strings.Join(items, ", ")
	}
	for _, o := range x.GetOptions() {
		if o.GetValue() == text {
			return o.GetTitle()
		}
	}
	return cmp.Or(text, x.GetZero(), x.GetValue())
}

// heading returns the title of the group of fields a field stands in, empty when it stands in none.
func heading(table *configv1.Setting, name string, x *configv1.Setting) string {
	field := strings.TrimPrefix(x.GetKey(), icebath.EntryKey(table.GetKey(), name)+".")
	title := ""
	for _, group := range table.GetEntry().GetGroups() {
		if strings.HasPrefix(field, group.GetValue()+".") {
			title = group.GetTitle()
		}
	}
	return title
}

// set reports whether a secret has a value.
func set(x *configv1.Setting) bool { return icebath.ValueText(x.GetValue()) != "" }

// words returns everything the filter finds a row by.
func (r row) words() string {
	parts := []string{r.GetTitle(), r.GetDescription(), r.heading, r.GetKey(), r.GetHelp(), r.GetSlash(), strings.Join(r.GetEnv(), " ")}
	if !r.GetSecret() {
		parts = append(parts, r.GetShown())
	}
	return strings.ToLower(strings.Join(parts, "\n"))
}
