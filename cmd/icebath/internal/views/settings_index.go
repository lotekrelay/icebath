package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
)

// settingsIndex is a profile's listing, arranged for the settings view levels.
type settingsIndex struct {
	// sections are the sections by key in lower case, order lists them the way the server does, and areas are the menu areas
	sections map[string]*configv1.Section
	order    []*configv1.Section
	areas    []*configv1.Section
	// inside are the sections a section level lists, by section key in lower case: the sections under it and under the sections
	// that join it, leaving out areas and sections that join another
	inside map[string][]*configv1.Section
	// settings are the settings and the entry fields by key in lower case, the first one listed when two keys match
	settings map[string]*configv1.Setting
	// placed are the settings a section lists, by the section key in lower case, in the order the server lists them
	placed map[string][]*configv1.Setting
	// fields are the entry fields the listing gives for each table, by table key in lower case
	fields map[string][]*configv1.Setting
	// groups are the titles of the menu groups by their ID
	groups map[string]string
	// scopes are the titles of the scopes
	scopes map[configv1.Scope]*configv1.ScopeTitle
	// troubled are the sections, in lower case, with an invalid setting value below them
	troubled map[string]bool
	// profile is the listed profile, and mask is what the server shows for a secret that is set
	profile, mask string
}

// settingsIndexOf arranges a listing for the view levels.
func settingsIndexOf(listed *configv1.ListResponse) *settingsIndex {
	h := &settingsIndex{sections: map[string]*configv1.Section{}, inside: map[string][]*configv1.Section{},
		settings: map[string]*configv1.Setting{}, placed: map[string][]*configv1.Setting{}, fields: map[string][]*configv1.Setting{},
		groups: map[string]string{}, scopes: map[configv1.Scope]*configv1.ScopeTitle{}, troubled: map[string]bool{},
		profile: listed.GetProfile(), mask: listed.GetMask()}
	for _, section := range listed.GetSections() {
		low := strings.ToLower(section.GetKey())
		if _, ok := h.sections[low]; ok {
			continue
		}
		h.sections[low] = section
		h.order = append(h.order, section)
		if section.GetArea() {
			h.areas = append(h.areas, section)
		}
	}
	for _, section := range h.order {
		if section.GetArea() || section.GetInto() != "" || section.GetParent() == "" {
			continue
		}
		if parent := h.joined(section.GetParent()); parent != nil {
			low := strings.ToLower(parent.GetKey())
			h.inside[low] = append(h.inside[low], section)
		}
	}
	for _, setting := range listed.GetSettings() {
		low := strings.ToLower(setting.GetKey())
		if _, ok := h.settings[low]; !ok {
			h.settings[low] = setting
		}
		place := setting.GetPlace()
		if of := setting.GetEntryOf(); of != "" {
			h.fields[strings.ToLower(of)] = append(h.fields[strings.ToLower(of)], setting)
			place = h.setting(of).GetPlace()
		} else {
			h.placed[strings.ToLower(place)] = append(h.placed[strings.ToLower(place)], setting)
		}
		if setting.GetInvalid() && !setting.GetInternal() {
			for _, level := range h.path(place) {
				if level.at == settingsSection {
					h.troubled[strings.ToLower(level.key)] = true
				}
			}
		}
	}
	for _, group := range listed.GetGroups() {
		h.groups[group.GetId()] = group.GetTitle()
	}
	for _, scope := range listed.GetScopes() {
		h.scopes[scope.GetScope()] = scope
	}
	return h
}

// section returns the section at key in any letter case, or nil when the listing lacks it.
func (h *settingsIndex) section(key string) *configv1.Section {
	return h.sections[strings.ToLower(key)]
}

// setting returns the setting or the entry field at key in any letter case, or nil when the listing lacks it.
func (h *settingsIndex) setting(key string) *configv1.Setting {
	return h.settings[strings.ToLower(key)]
}

// joined returns the section that shows the section at key on its level: the section itself, or the section it joins.
func (h *settingsIndex) joined(key string) *configv1.Section {
	at := h.section(key)
	for range len(h.order) {
		if at == nil || at.GetInto() == "" {
			return at
		}
		at = h.section(at.GetInto())
	}
	return at
}

// path returns the levels from the areas to the level of the section at key: the area first, each section inside the one before it,
// the section itself last, each level with the row chosen that opens the next one.
func (h *settingsIndex) path(key string) []settingsLevel {
	var path []settingsLevel
	at := h.joined(key)
	for range len(h.order) + 1 {
		if at == nil || slices.ContainsFunc(path, func(level settingsLevel) bool { return strings.EqualFold(level.key, at.GetKey()) }) {
			break
		}
		path = append(path, settingsLevel{at: settingsSection, key: at.GetKey()})
		if at.GetArea() || at.GetParent() == "" {
			break
		}
		at = h.joined(at.GetParent())
	}
	slices.Reverse(path)
	levels := []settingsLevel{{at: settingsAreas}}
	for _, level := range path {
		levels[len(levels)-1].chosen = "section:" + level.key
		levels = append(levels, level)
	}
	return levels
}

// trail returns the titles above the level of a table setting: the titles above its section, then the title of the section.
func (h *settingsIndex) trail(table *configv1.Setting) []string {
	section := h.section(table.GetPlace())
	if section == nil {
		return nil
	}
	return append(slices.Clone(section.GetTrail()), section.GetTitle())
}

// titleOf returns the title of the setting at key, or the key when the listing has no such setting.
func (h *settingsIndex) titleOf(key string) string {
	return cmp.Or(h.setting(key).GetTitle(), key)
}

// entryOf returns the name of the table entry a field key belongs to, with table the table key.
func (h *settingsIndex) entryOf(table, key string) string {
	segments := icebath.KeySegments(key)
	if n := len(icebath.KeySegments(table)); len(segments) > n {
		return segments[n]
	}
	return ""
}

// fieldPath returns a field key within its entry, group and field joined by a dot, with table the table key.
func (h *settingsIndex) fieldPath(table, key string) string {
	segments := icebath.KeySegments(key)
	if n := len(icebath.KeySegments(table)); len(segments) > n+1 {
		return strings.Join(segments[n+1:], ".")
	}
	return ""
}

// entries returns a table setting's entry names in name order: the names its value lists, and the names of the entries the listing
// gives fields for.
func (h *settingsIndex) entries(table *configv1.Setting) []string {
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		if strings.TrimSpace(name) != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for name := range settingsMapping(table.GetValue()) {
		add(name)
	}
	for _, field := range h.fields[strings.ToLower(table.GetKey())] {
		add(h.entryOf(table.GetKey(), field.GetKey()))
	}
	slices.Sort(names)
	return names
}

// under returns the table setting a key leads into, and the name of the entry the key gives, spelled the way the table spells it.
func (h *settingsIndex) under(key string) (*configv1.Setting, string, bool) {
	segments := icebath.KeySegments(key)
	for n := len(segments) - 1; n >= 1; n-- {
		table := h.setting(icebath.SettingKey(segments[:n]...))
		if table == nil || table.GetKind() != configv1.Kind_KIND_TABLE {
			continue
		}
		for _, name := range h.entries(table) {
			if name == segments[n] || table.GetEntry().GetIgnoreCase() && strings.EqualFold(name, segments[n]) {
				return table, name, true
			}
		}
		return nil, "", false
	}
	return nil, "", false
}

// aim returns where target leads by the listing only: a setting or an entry field opens its level with it chosen, a section opens its
// level, and an entry opens its own level or its table with it chosen.
func (h *settingsIndex) aim(target string) (settingsAimed, bool) {
	if target == "" {
		return settingsAimed{levels: []settingsLevel{{at: settingsAreas}}}, true
	}
	if setting := h.setting(target); setting != nil {
		return h.aimSetting(setting), true
	}
	if section := h.section(target); section != nil {
		return h.aimSection(section), true
	}
	if table, name, ok := h.under(target); ok {
		return h.aimEntry(table, name), true
	}
	return settingsAimed{}, false
}

// aimSection returns the levels that show a section: the section's level, or, when the section's settings join another level, that
// level with the section's first setting chosen.
func (h *settingsIndex) aimSection(section *configv1.Section) settingsAimed {
	levels := h.path(section.GetKey())
	joined := h.joined(section.GetKey())
	if joined == nil || strings.EqualFold(joined.GetKey(), section.GetKey()) {
		return settingsAimed{levels: levels}
	}
	prefix := strings.ToLower(section.GetKey()) + "."
	var first *configv1.Setting
	for _, setting := range h.placed[strings.ToLower(joined.GetKey())] {
		if setting.GetInternal() || setting.GetCoveredBy() != "" || !strings.HasPrefix(strings.ToLower(setting.GetKey()), prefix) {
			continue
		}
		if first == nil || first.GetAdvanced() && !setting.GetAdvanced() {
			first = setting
		}
	}
	if first == nil {
		return settingsAimed{levels: levels}
	}
	levels[len(levels)-1].chosen = "setting:" + first.GetKey()
	return settingsAimed{levels: levels, advanced: first.GetAdvanced()}
}

// aimSetting returns the levels that show a setting with it chosen. A table entry field shows on its entry level, and a setting
// that another setting sets beside its own value shows that other setting chosen.
func (h *settingsIndex) aimSetting(setting *configv1.Setting) settingsAimed {
	if of := setting.GetEntryOf(); of != "" {
		table := h.setting(of)
		if table == nil {
			return settingsAimed{levels: []settingsLevel{{at: settingsAreas}}}
		}
		aimed := h.aimEntry(table, h.entryOf(table.GetKey(), setting.GetKey()))
		if last := len(aimed.levels) - 1; aimed.levels[last].at == settingsEntry {
			aimed.levels[last].chosen = "setting:" + setting.GetKey()
		}
		aimed.advanced = aimed.advanced || setting.GetAdvanced()
		return aimed
	}
	if covered := h.setting(setting.GetCoveredBy()); covered != nil && covered != setting {
		setting = covered
	}
	levels := h.path(setting.GetPlace())
	if !setting.GetInternal() {
		levels[len(levels)-1].chosen = "setting:" + setting.GetKey()
	}
	return settingsAimed{levels: levels, advanced: setting.GetAdvanced()}
}

// aimEntry returns the levels that show a table entry by name: the section made for the entry, the entry level for an entry with
// fields, and the table with the entry chosen otherwise.
func (h *settingsIndex) aimEntry(table *configv1.Setting, name string) settingsAimed {
	if own := h.section(icebath.EntryKey(table.GetKey(), name)); own != nil {
		return settingsAimed{levels: h.path(own.GetKey())}
	}
	aimed := h.aimSetting(table)
	aimed.levels = append(aimed.levels, settingsLevel{at: settingsTable, key: table.GetKey(), chosen: "entry:" + name})
	if settingsRecord(table) {
		aimed.levels = append(aimed.levels, settingsLevel{at: settingsEntry, key: table.GetKey(), entry: name})
	}
	return aimed
}

// look returns where target leads when the listing does not tell: the setting or the entry field ConfigService.Get finds for it,
// otherwise the section titled target, and otherwise a search for its words.
func (h *settingsIndex) look(ctx context.Context, app *core.App, profile, target string) settingsAimed {
	var answer *configv1.GetResponse
	conn, err := app.Conn()
	if err == nil {
		answer, err = configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: target, Profile: profile})
	}
	if got := answer.GetSetting(); err == nil && got != nil {
		if known := h.setting(got.GetKey()); known != nil {
			return h.aimSetting(known)
		}
		if table := h.setting(got.GetEntryOf()); table != nil {
			aimed := h.aimEntry(table, h.entryOf(table.GetKey(), got.GetKey()))
			if last := len(aimed.levels) - 1; aimed.levels[last].at == settingsEntry {
				aimed.levels[last].chosen = "setting:" + got.GetKey()
			}
			return aimed
		}
		if place := got.GetPlace(); place != "" && h.section(place) != nil {
			levels := h.path(place)
			levels[len(levels)-1].chosen = "setting:" + got.GetKey()
			return settingsAimed{levels: levels, advanced: got.GetAdvanced()}
		}
	}
	for _, section := range h.order {
		if strings.EqualFold(strings.TrimSpace(section.GetTitle()), strings.TrimSpace(target)) {
			return h.aimSection(section)
		}
	}
	return settingsAimed{levels: []settingsLevel{{at: settingsAreas}, {at: settingsFound, query: target}}}
}

// settingsMapping returns the entries a table value lists, by name, or nil when the value is not a mapping.
func settingsMapping(value string) map[string]any {
	decoded, err := icebath.DecodeValue(value)
	if err != nil {
		return nil
	}
	mapping, _ := decoded.(map[string]any)
	return mapping
}

// settingsRecord reports whether a table's entries are records with declared fields, which get a level each.
func settingsRecord(table *configv1.Setting) bool {
	return slices.ContainsFunc(table.GetEntry().GetFields(), func(field *configv1.Setting) bool { return field.GetKey() != "" })
}

// settingsScalar returns the declared field a table gives each entry when every entry is one value, or nil when the entries are
// records or the table has no schema.
func settingsScalar(table *configv1.Setting) *configv1.Setting {
	for _, field := range table.GetEntry().GetFields() {
		if field.GetKey() == "" {
			return field
		}
	}
	return nil
}

// settingsGroupOf returns the index of the entry group a field path sits in, the innermost group when groups nest, and -1 when the
// field is outside every group.
func settingsGroupOf(groups []*configv1.Option, path string) int {
	at, longest := -1, 0
	low := strings.ToLower(path)
	for n, group := range groups {
		value := strings.ToLower(group.GetValue())
		if value != "" && strings.HasPrefix(low, value+".") && len(value) > longest {
			at, longest = n, len(value)
		}
	}
	return at
}
