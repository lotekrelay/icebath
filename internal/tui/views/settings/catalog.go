package settings

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// catalog is the server's list of settings, by key and as a tree of sections.
type catalog struct {
	list     *configv1.ListResponse
	sections map[string]*configv1.Section   // By key in lowercase
	settings map[string]*configv1.Setting   // By key in lowercase, including table entry fields
	placed   map[string][]*configv1.Setting // Each section's settings, followed by settings from the sections that join it
	fields   map[string][]*configv1.Setting // The entry fields for each table, by table key
	groups   []*branch                      // The tree: groups with their areas
	branches map[string]*branch             // The tree's sections, by key
	top      []string                       // Top-level section keys. Watching them covers every setting.
}

// branch is a group or a section in the tree of sections.
type branch struct {
	key     string
	title   string
	section *configv1.Section // Nil for a group
	up      *branch
	below   []*branch
}

// newCatalog organizes the server's list.
func newCatalog(list *configv1.ListResponse) *catalog {
	all := &catalog{
		list: list, sections: map[string]*configv1.Section{}, settings: map[string]*configv1.Setting{},
		placed: map[string][]*configv1.Setting{}, fields: map[string][]*configv1.Setting{}, branches: map[string]*branch{},
	}
	order := map[string]int{}
	for i, s := range list.GetSections() {
		all.sections[strings.ToLower(s.GetKey())], order[s.GetKey()] = s, i
		if s.GetParent() == "" {
			all.top = append(all.top, s.GetKey())
		}
	}
	for _, s := range list.GetSettings() {
		if low := strings.ToLower(s.GetKey()); all.settings[low] == nil {
			all.settings[low] = s
		}
		if s.GetEntryOf() != "" {
			all.fields[s.GetEntryOf()] = append(all.fields[s.GetEntryOf()], s)
			continue
		}
		// A setting that another setting's picker sets is shown and changed together with that setting.
		if s.GetCoveredBy() == "" {
			all.placed[s.GetPlace()] = append(all.placed[s.GetPlace()], s)
		}
	}
	for place, settings := range all.placed {
		rank := func(s *configv1.Setting) int {
			if s.GetSection() == place {
				return -1
			}
			return order[s.GetSection()]
		}
		slices.SortStableFunc(settings, func(a, b *configv1.Setting) int { return rank(a) - rank(b) })
	}
	all.grow()
	return all
}

// grow builds the tree of sections: the groups, their areas, and the other sections below those. It omits empty sections, for example
// when all their settings are shown in another section.
func (all *catalog) grow() {
	groups := map[string]*branch{}
	for _, g := range all.list.GetGroups() {
		b := &branch{key: "group:" + g.GetId(), title: g.GetTitle()}
		groups[g.GetId()] = b
		all.groups = append(all.groups, b)
	}
	for _, s := range all.list.GetSections() {
		all.branches[s.GetKey()] = &branch{key: s.GetKey(), title: s.GetTitle(), section: s}
	}
	for _, s := range all.list.GetSections() {
		b := all.branches[s.GetKey()]
		if !s.GetArea() {
			b.up = all.branches[kit.Or(s.GetInto(), s.GetParent())]
		}
		if b.up == nil || b.up == b {
			b.up = groups[s.GetGroup()]
		}
		if b.up == nil {
			b.up = &branch{key: "group:" + s.GetGroup(), title: kit.Or(s.GetGroup(), kit.T("More"))}
			groups[s.GetGroup()] = b.up
			all.groups = append(all.groups, b.up)
		}
		b.up.below = append(b.up.below, b)
	}
	var prune func(b *branch) bool
	prune = func(b *branch) bool {
		b.below = slices.DeleteFunc(b.below, func(b *branch) bool { return !prune(b) })
		return len(b.below) > 0 || b.section != nil && len(all.placed[b.key]) > 0
	}
	all.groups = slices.DeleteFunc(all.groups, func(b *branch) bool { return !prune(b) })
}

// path returns the branch keys above a section. Those branches must be open to show the section in the tree.
func (all *catalog) path(section string) []string {
	var keys []string
	if b := all.branches[section]; b != nil {
		for up := b.up; up != nil; up = up.up {
			keys = append(keys, up.key)
		}
	}
	return keys
}

// setting returns the setting or table entry field with a key in any letter case, or nil.
func (all *catalog) setting(key string) *configv1.Setting {
	return all.settings[strings.ToLower(key)]
}

// section returns the section with a key in any letter case, or nil.
func (all *catalog) section(key string) *configv1.Section {
	return all.sections[strings.ToLower(key)]
}

// titleOf returns a setting's title by key, or the key itself if there is no title.
func (all *catalog) titleOf(key string) string {
	return kit.Or(all.setting(key).GetTitle(), key)
}

// scope returns the title and description for a scope, or nil.
func (all *catalog) scope(scope configv1.Scope) *configv1.ScopeTitle {
	for _, s := range all.list.GetScopes() {
		if s.GetScope() == scope {
			return s
		}
	}
	return nil
}

// tableOf returns the table that contains a key, and the key's remaining segments inside that table, or nil.
func (all *catalog) tableOf(key string) (*configv1.Setting, []string) {
	segments := icebath.KeySegments(key)
	for n := len(segments) - 1; n > 0; n-- {
		s := all.setting(icebath.SettingKey(segments[:n]...))
		if s.GetKind() == configv1.Kind_KIND_TABLE {
			return s, segments[n:]
		}
	}
	return nil, nil
}

// find returns the setting with a key, or nil. It also finds values inside a table that the server does not list separately: an entry's
// value if the entry has no fields, or a mapping inside that value.
func (all *catalog) find(key string) *configv1.Setting {
	if s := all.setting(key); s != nil {
		return s
	}
	table, rest := all.tableOf(key)
	for table != nil {
		name, value, ok := entryNamed(table, rest[0])
		if !ok {
			return nil
		}
		if hasFields(table) {
			// A field that the table does not declare is inside the entry.
			if len(rest) < 2 {
				return nil
			}
			inside, _ := value.(map[string]any)
			if value, ok = inside[rest[1]]; !ok {
				return nil
			}
			table, rest = loose(icebath.EntryKey(table.GetKey(), name, icebath.SettingKey(rest[1])), rest[1], value, table), rest[1:]
		} else {
			table = valueOf(table, name, value)
		}
		if len(rest) == 1 {
			return table
		}
		if table.GetKind() != configv1.Kind_KIND_TABLE {
			return nil
		}
		rest = rest[1:]
	}
	return nil
}

// entriesOf returns a table's entries by name.
func entriesOf(table *configv1.Setting) map[string]any {
	decoded, err := icebath.DecodeValue(table.GetValue())
	if err != nil {
		return nil
	}
	entries, _ := decoded.(map[string]any)
	return entries
}

// entryNamed returns a table's entry by name, along with the name's exact spelling in the table.
func entryNamed(table *configv1.Setting, name string) (string, any, bool) {
	entries := entriesOf(table)
	if value, ok := entries[name]; ok {
		return name, value, true
	}
	if table.GetEntry().GetIgnoreCase() {
		for written, value := range entries {
			if strings.EqualFold(written, name) {
				return written, value, true
			}
		}
	}
	return "", nil, false
}

// single returns the field that represents an entry's whole value, or nil if the entries have named fields or no fields at all.
func single(table *configv1.Setting) *configv1.Setting {
	if fields := table.GetEntry().GetFields(); len(fields) == 1 && fields[0].GetKey() == "" {
		return fields[0]
	}
	return nil
}

// hasFields reports whether a table's entries have named fields.
func hasFields(table *configv1.Setting) bool {
	return len(table.GetEntry().GetFields()) > 0 && single(table) == nil
}

// valueOf returns an entry's value as a separate setting, for a table with single-value entries.
func valueOf(table *configv1.Setting, name string, value any) *configv1.Setting {
	key := icebath.EntryKey(table.GetKey(), name)
	field := single(table)
	if field == nil {
		return loose(key, name, value, table)
	}
	s := proto.Clone(field).(*configv1.Setting)
	s.Secret = s.GetSecret() || table.GetSecret()
	s.Input = said(value)
	return dressed(s, key, name, value, table)
}

// loose returns an undeclared value as a setting, with a kind that matches the value.
func loose(key, name string, value any, table *configv1.Setting) *configv1.Setting {
	s := &configv1.Setting{Kind: configv1.Kind_KIND_TEXT, Secret: table.GetSecret()}
	switch value.(type) {
	case bool:
		s.Kind = configv1.Kind_KIND_TOGGLE
	case int, int64, uint64, float64:
		s.Kind, s.Input = configv1.Kind_KIND_NUMBER, said(value)
	case []any:
		s.Kind = configv1.Kind_KIND_LIST
	case map[string]any:
		s.Kind = configv1.Kind_KIND_TABLE
	}
	return dressed(s, key, name, value, table)
}

// dressed fills in the properties that a value inside a table gets from the table.
func dressed(s *configv1.Setting, key, name string, value any, table *configv1.Setting) *configv1.Setting {
	s.Key, s.Title, s.EntryOf, s.Section = key, name, table.GetKey(), table.GetSection()
	s.Value, _ = icebath.EncodeValue(value)
	s.Shown, s.Source, s.Changed = said(value), table.GetSource(), true
	s.Locked, s.Scope, s.Apply = table.GetLocked(), table.GetScope(), table.GetApply()
	if s.Domain == nil {
		s.Domain = table.GetDomain()
	}
	// A feature that manages a table also manages the table's single-value entries.
	s.Custom = s.GetCustom() || table.GetCustom()
	return s
}

// said returns a decoded value as a line of text.
func said(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	encoded, err := icebath.EncodeValue(value)
	if err != nil || value == nil {
		return ""
	}
	return encoded
}
