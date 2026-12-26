package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
)

// settingsInside is how many sections and settings a section detail lists before it counts the rest.
const settingsInside = 12

// rows returns a level's rows and how many advanced settings it leaves out.
func (k settingsKit) rows(top settingsLevel, hits []*configv1.Hit) ([]settingsRow, int) {
	switch top.at {
	case settingsAreas:
		rows := make([]settingsRow, 0, len(k.held.areas))
		for _, area := range k.held.areas {
			rows = append(rows, settingsRow{kind: settingsRowSection, key: "section:" + area.GetKey(), section: area,
				group: cmp.Or(k.held.groups[area.GetGroup()], area.GetGroup())})
		}
		return rows, 0
	case settingsSection:
		return k.sectionRows(top.key)
	case settingsTable:
		return k.entryRows(top.key), 0
	case settingsEntry:
		return k.fieldRows(top.key, top.entry)
	case settingsFound:
		rows := make([]settingsRow, 0, len(hits))
		for _, hit := range hits {
			group := k.w.T("Settings")
			if hit.GetKind() == configv1.HitKind_HIT_KIND_SECTION {
				group = k.w.T("Sections")
			}
			rows = append(rows, settingsRow{kind: settingsRowHit, key: "hit:" + hit.GetKind().String() + ":" + hit.GetKey(), hit: hit, group: group})
		}
		return rows, 0
	}
	return nil, 0
}

// sectionRows returns a section level's rows: a link to the managing feature's own view, the sections inside it, its settings, then
// its advanced settings when they show.
func (k settingsKit) sectionRows(key string) ([]settingsRow, int) {
	w, h := k.w, k.held
	var heads, plain, deep []settingsRow
	for _, inner := range h.inside[strings.ToLower(key)] {
		heads = append(heads, settingsRow{kind: settingsRowSection, key: "section:" + inner.GetKey(), section: inner})
	}
	hidden := 0
	for _, setting := range h.placed[strings.ToLower(key)] {
		if setting.GetInternal() || setting.GetCoveredBy() != "" {
			continue
		}
		row := settingsRow{kind: settingsRowSetting, key: "setting:" + setting.GetKey(), setting: setting}
		switch {
		case setting.GetAdvanced() && !k.advanced:
			hidden++
		case setting.GetAdvanced():
			row.group = w.T("Advanced")
			deep = append(deep, row)
		default:
			plain = append(plain, row)
		}
	}
	section := h.section(key)
	domain := section.GetDomain()
	repeated := slices.ContainsFunc(slices.Concat(plain, deep), func(row settingsRow) bool {
		return row.setting.GetCustom() && settingsSame(row.setting.GetDomain(), domain)
	})
	if settingsManaged(domain) && !repeated {
		heads = append([]settingsRow{{kind: settingsRowDomain, key: "domain", section: section, domain: domain}}, heads...)
	}
	if len(heads) > 0 {
		for n := range plain {
			plain[n].group = w.T("Settings")
		}
	}
	return slices.Concat(heads, plain, deep), hidden
}

// entryRows returns a table level's rows: each entry by name, and an entry that has its own section as that section. A table that
// its feature manages shows a link to that feature's view.
func (k settingsKit) entryRows(key string) []settingsRow {
	h := k.held
	table := h.setting(key)
	if table == nil {
		return nil
	}
	if table.GetCustom() {
		return []settingsRow{{kind: settingsRowDomain, key: "domain", domain: table.GetDomain(), slash: table.GetSlash()}}
	}
	values := settingsMapping(table.GetValue())
	var rows []settingsRow
	for _, name := range h.entries(table) {
		if own := h.section(icebath.EntryKey(table.GetKey(), name)); own != nil {
			rows = append(rows, settingsRow{kind: settingsRowSection, key: "section:" + own.GetKey(), section: own})
			continue
		}
		rows = append(rows, settingsRow{kind: settingsRowEntry, key: "entry:" + name, table: table, entry: name, value: values[name]})
	}
	return rows
}

// fieldRows returns a table entry level's rows: its declared fields, those outside every group first, then each field group under
// its title, and how many advanced fields it leaves out.
func (k settingsKit) fieldRows(key, name string) ([]settingsRow, int) {
	h := k.held
	table := h.setting(key)
	groups := table.GetEntry().GetGroups()
	loose := []settingsRow{}
	grouped := make([][]settingsRow, len(groups))
	hidden := 0
	for _, field := range h.fields[strings.ToLower(key)] {
		held := h.entryOf(key, field.GetKey())
		if held != name && !(table.GetEntry().GetIgnoreCase() && strings.EqualFold(held, name)) {
			continue
		}
		if field.GetInternal() || field.GetCoveredBy() != "" {
			continue
		}
		if field.GetAdvanced() && !k.advanced {
			hidden++
			continue
		}
		row := settingsRow{kind: settingsRowSetting, key: "setting:" + field.GetKey(), setting: field, table: table, entry: name}
		at := settingsGroupOf(groups, h.fieldPath(key, field.GetKey()))
		if at < 0 {
			loose = append(loose, row)
			continue
		}
		row.group = cmp.Or(groups[at].GetTitle(), groups[at].GetValue())
		grouped[at] = append(grouped[at], row)
	}
	return slices.Concat(append([][]settingsRow{loose}, grouped...)...), hidden
}

// row returns how a view row reads.
func (k settingsKit) row(r settingsRow) kit.Row {
	w := k.w
	switch r.kind {
	case settingsRowSection:
		section := r.section
		row := kit.Row{Key: r.key, Title: cmp.Or(section.GetTitle(), section.GetKey()), Note: kit.OneLine(section.GetDescription()),
			Group: r.group, Plain: true, Find: section.GetKey()}
		if k.held.troubled[strings.ToLower(section.GetKey())] {
			row.Plain, row.Tone = false, core.ToneWarn
		}
		switch {
		case settingsAway(section):
			row.Badge = w.T("opens view")
		case section.GetChanged() > 0:
			row.Badge = w.T("%d changed", section.GetChanged())
		}
		return row
	case settingsRowDomain:
		return kit.Row{Key: r.key, Title: cmp.Or(r.domain.GetLabel(), r.domain.GetDomain(), r.slash), Note: w.T("Managed in its own view"),
			Badge: w.T("opens view"), Group: r.group, Plain: true}
	case settingsRowSetting:
		s := r.setting
		row := kit.Row{Key: r.key, Title: k.title(s), Note: kit.OneLine(s.GetShown()), Group: r.group, Plain: true,
			Find: strings.Join(append([]string{s.GetKey(), s.GetDescription(), s.GetVariable(), s.GetSlash()}, s.GetEnv()...), " ")}
		switch {
		case s.GetInvalid():
			row.Plain, row.Tone, row.Badge = false, core.ToneError, w.T("invalid")
		case s.GetCustom():
			row.Badge = w.T("opens view")
		case s.GetLocked() != "":
			row.Badge, row.Dim = w.T("locked"), true
		case s.GetChanged():
			row.Badge = w.T("changed")
		}
		return row
	case settingsRowEntry:
		return kit.Row{Key: r.key, Title: k.entryTitle(r.table, r.entry), Note: kit.OneLine(k.entrySummary(r)), Plain: true, Find: r.entry}
	case settingsRowHit:
		hit := r.hit
		row := kit.Row{Key: r.key, Title: cmp.Or(hit.GetTitle(), hit.GetKey()), Note: kit.OneLine(hit.GetDescription()), Group: r.group,
			Plain: true, Find: hit.GetKey()}
		if where := k.held.section(hit.GetSection()); where != nil {
			row.Badge = where.GetTitle()
		}
		if hit.GetCustom() {
			row.Badge = w.T("opens view")
		}
		return row
	}
	return kit.Row{Key: r.key, Title: r.key, Plain: true}
}

// title returns what a setting is called, the last part of its key when it has no title.
func (k settingsKit) title(s *configv1.Setting) string {
	if title := s.GetTitle(); title != "" {
		return title
	}
	segments := icebath.KeySegments(s.GetKey())
	if len(segments) == 0 {
		return s.GetKey()
	}
	return segments[len(segments)-1]
}

// entryTitle returns what a table entry is called: the title the table gives its name, or the name itself.
func (k settingsKit) entryTitle(table *configv1.Setting, name string) string {
	for _, option := range table.GetEntry().GetNames() {
		if option.GetValue() == name {
			return cmp.Or(option.GetTitle(), name)
		}
	}
	return name
}

// entrySummary returns what an entry row says beside its name: the value itself for an entry that is one value, and otherwise the
// first field set to something other than its default.
func (k settingsKit) entrySummary(r settingsRow) string {
	if !settingsRecord(r.table) {
		return settingsText(r.value)
	}
	for _, field := range k.held.fields[strings.ToLower(r.table.GetKey())] {
		if k.held.entryOf(r.table.GetKey(), field.GetKey()) != r.entry || field.GetInternal() {
			continue
		}
		if source := field.GetSource(); source != configv1.Source_SOURCE_DEFAULT && source != configv1.Source_SOURCE_UNSPECIFIED {
			return k.title(field) + ": " + field.GetShown()
		}
	}
	return ""
}

// detail draws the chosen row beside the list.
func (k settingsKit) detail(r settingsRow) m.Node {
	switch r.kind {
	case settingsRowSection:
		return k.sectionDetail(r.section)
	case settingsRowDomain:
		return k.domainDetail(r)
	case settingsRowSetting:
		return settingsDetail(settingsDetailProps{kit: k, setting: r.setting})
	case settingsRowEntry:
		return k.entryDetail(r)
	case settingsRowHit:
		return k.hitDetail(r.hit)
	}
	return nil
}

// sectionDetail draws a section: what it is about, how many settings it has and how many differ from their defaults, and what is
// inside it.
func (k settingsKit) sectionDetail(section *configv1.Section) m.Node {
	w, th, h := k.w, k.th, k.held
	var inside []string
	for _, inner := range h.inside[strings.ToLower(section.GetKey())] {
		inside = append(inside, inner.GetTitle())
	}
	for _, setting := range h.placed[strings.ToLower(section.GetKey())] {
		if !setting.GetInternal() && setting.GetCoveredBy() == "" && !setting.GetAdvanced() {
			inside = append(inside, k.title(setting))
		}
	}
	if more := len(inside) - settingsInside; more > 0 {
		inside = append(inside[:settingsInside], w.T("%d more", more))
	}
	facts := []kit.Fact{
		{Name: w.T("Settings"), Value: settingsCount(w.Number, section.GetTotal())},
		{Name: w.T("Changed"), Value: settingsCount(w.Number, section.GetChanged())},
		{Name: w.T("Scope"), Value: h.scopes[section.GetScope()].GetTitle()},
		{Name: w.T("Managed in"), Value: settingsLabel(section.GetDomain())},
		{Name: w.As("identifier", "Key"), Value: section.GetKey(), Code: true},
	}
	if h.troubled[strings.ToLower(section.GetKey())] {
		facts = append(facts, kit.Fact{Name: w.T("Attention"), Value: w.T("A setting in it has an invalid value, so its default applies."),
			Tone: core.ToneWarn})
	}
	nodes := []m.Node{kit.Heading(th, cmp.Or(section.GetTitle(), section.GetKey()), section.GetDescription())}
	if settingsAway(section) {
		nodes = append(nodes, kit.Quiet(th, w.T("Managed in its own view.")))
	}
	nodes = append(nodes, kit.Facts(facts), kit.Quiet(th, h.scopes[section.GetScope()].GetDescription()),
		kit.Part(th, w.T("Inside"), kit.Items(th, core.ToneInfo, inside...)))
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
}

// domainDetail draws the feature that manages a level's settings in its own view.
func (k settingsKit) domainDetail(r settingsRow) m.Node {
	w, th, d := k.w, k.th, r.domain
	about := ""
	if r.section != nil {
		about = r.section.GetDescription()
	}
	slash := ""
	if r.slash != "" {
		slash = "/" + r.slash
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(d.GetLabel(), d.GetDomain(), r.slash), about),
		kit.Quiet(th, w.T("Managed in its own view.")),
		kit.Facts([]kit.Fact{
			{Name: w.As("subject", "About"), Value: d.GetResource()},
			{Name: w.T("Command"), Value: slash, Code: true},
			{Name: w.T("Service"), Value: d.GetService(), Code: true},
			{Name: w.As("request", "Calls"), Value: strings.Join(d.GetRpcs(), ", "), Code: true},
		}),
	)
}

// entryDetail draws one table entry: the value each field has, or its one value.
func (k settingsKit) entryDetail(r settingsRow) m.Node {
	w, th, h := k.w, k.th, k.held
	about := ""
	for _, option := range r.table.GetEntry().GetNames() {
		if option.GetValue() == r.entry {
			about = option.GetDescription()
		}
	}
	var facts []kit.Fact
	if settingsRecord(r.table) {
		for _, field := range h.fields[strings.ToLower(r.table.GetKey())] {
			if h.entryOf(r.table.GetKey(), field.GetKey()) == r.entry && !field.GetInternal() {
				facts = append(facts, kit.Fact{Name: k.title(field), Value: field.GetShown(), Tone: settingsTone(field)})
			}
		}
	} else {
		facts = append(facts, kit.Fact{Name: w.T("Value"), Value: settingsText(r.value)})
	}
	facts = append(facts, kit.Fact{Name: w.As("identifier", "Key"), Value: icebath.EntryKey(r.table.GetKey(), r.entry), Code: true})
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, k.entryTitle(r.table, r.entry), about),
		kit.Facts(facts),
	)
}

// hitDetail draws a section or a setting a search found, and where it sits.
func (k settingsKit) hitDetail(hit *configv1.Hit) m.Node {
	w, th, h := k.w, k.th, k.held
	where := ""
	if section := h.section(hit.GetSection()); section != nil {
		where = strings.Join(append(slices.Clone(section.GetTrail()), section.GetTitle()), " › ")
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(hit.GetTitle(), hit.GetKey()), hit.GetDescription()),
		kit.Facts([]kit.Fact{
			{Name: w.T("In"), Value: where},
			{Name: w.As("identifier", "Key"), Value: hit.GetKey(), Code: true},
		}),
	)
}

// settingsDetailProps give a setting detail the setting it draws.
type settingsDetailProps struct {
	kit     settingsKit
	setting *configv1.Setting
}

// settingsDetail draws one setting or entry field: what it does, its value and default, where the value comes from, when a change
// applies, what holds it back, and what the server resolves its value to.
var settingsDetail = m.Component(func(c *m.Ctx, p settingsDetailProps) m.Node {
	k, s := p.kit, p.setting
	w, th := k.w, k.th
	resolved := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.ValueResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Value(ctx, &configv1.ValueRequest{Key: s.GetKey(), Profile: k.profile})
	}, nil, s.GetKey(), s.GetValue())
	nodes := []m.Node{kit.Heading(th, k.title(s), s.GetDescription()), kit.Quiet(th, s.GetHelp())}
	if s.GetCustom() {
		nodes = append(nodes, kit.Quiet(th, w.T("Managed in its own view.")))
	}
	nodes = append(nodes, kit.Facts(k.facts(s, resolved.Value)))
	if kind := s.GetKind(); kind == configv1.Kind_KIND_LIST || kind == configv1.Kind_KIND_TABLE {
		if text := strings.TrimSpace(resolved.Value.GetYaml()); strings.Contains(text, "\n") {
			nodes = append(nodes, kit.Part(th, w.T("Value"), kit.Block(th, text)))
		}
	}
	if consent := s.GetConsent(); consent != "" {
		nodes = append(nodes, kit.Part(th, w.T("Before it turns on"), kit.Quiet(th, consent)))
	}
	if options := s.GetOptions(); len(options) > 0 {
		lines := make([]string, 0, len(options))
		for _, option := range options {
			line := cmp.Or(option.GetTitle(), option.GetValue())
			if about := option.GetDescription(); about != "" {
				line += ": " + about
			}
			lines = append(lines, line)
		}
		nodes = append(nodes, kit.Part(th, w.T("Choices"), kit.Items(th, core.ToneInfo, lines...)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
})

// facts returns the facts about a setting, with value the value the server resolves it to.
func (k settingsKit) facts(s *configv1.Setting, value *configv1.ValueResponse) []kit.Fact {
	w, h := k.w, k.held
	resolves := ""
	if strings.Contains(s.GetValue(), "${") {
		if text := strings.TrimSpace(value.GetYaml()); !strings.Contains(text, "\n") {
			resolves = text
		}
	}
	missing := ""
	if s.GetSource() != configv1.Source_SOURCE_ENVIRONMENT {
		missing = s.GetVariable()
	}
	invalid := ""
	if s.GetInvalid() {
		invalid = w.T("The value in the file or in the environment is invalid, so the default applies.")
	}
	from := s.GetFrom()
	if from == "computer" {
		from = w.T("This computer's own setting")
	}
	allowed := s.GetBounds()
	if starts := s.GetStarts(); len(starts) > 0 {
		allowed = strings.TrimSpace(strings.Join([]string{allowed, w.T("starts with %s", w.Either(starts...))}, " "))
	}
	need, order := "", ""
	if s.GetNeed() {
		need = w.T("Every entry fills it in")
	}
	if s.GetOrdered() {
		order = w.T("Item order counts")
	}
	var beside []string
	for _, key := range s.GetPicker().GetBeside() {
		beside = append(beside, h.titleOf(key))
	}
	covered := ""
	if key := s.GetCoveredBy(); key != "" {
		covered = h.titleOf(key)
	}
	slash := ""
	if s.GetSlash() != "" {
		slash = "/" + s.GetSlash()
	}
	return []kit.Fact{
		{Name: w.T("Value"), Value: s.GetShown(), Tone: settingsTone(s)},
		{Name: w.T("Default"), Value: s.GetDefaultShown()},
		{Name: w.T("Comes from"), Value: k.source(s)},
		{Name: w.T("Resolves to"), Value: resolves},
		{Name: w.T("Applies"), Value: k.applies(s.GetApply())},
		{Name: w.T("Scope"), Value: h.scopes[s.GetScope()].GetTitle()},
		{Name: w.T("Locked"), Value: s.GetLocked(), Tone: core.ToneWarn},
		{Name: w.T("Invalid"), Value: invalid, Tone: core.ToneError},
		{Name: w.T("Variables not set"), Value: missing, Tone: core.ToneWarn},
		{Name: w.T("Variables"), Value: strings.Join(s.GetEnv(), ", "), Code: true},
		{Name: w.T("Falls back to"), Value: from},
		{Name: w.T("Allowed"), Value: allowed},
		{Name: w.T("Counts"), Value: s.GetCounts()},
		{Name: w.T("Unit"), Value: s.GetUnit()},
		{Name: w.T("Path"), Value: k.path(s.GetPath())},
		{Name: w.T("Required"), Value: need},
		{Name: w.T("Order"), Value: order},
		{Name: w.T("Skill"), Value: s.GetSkill()},
		{Name: w.T("Set with"), Value: w.List(beside...)},
		{Name: w.T("Chosen with"), Value: covered},
		{Name: w.T("Managed in"), Value: settingsLabel(s.GetDomain())},
		{Name: w.T("Command"), Value: slash, Code: true},
		{Name: w.As("identifier", "Key"), Value: s.GetKey(), Code: true},
		{Name: w.As("remark", "Note"), Value: value.GetNote(), Tone: core.ToneWarn},
	}
}

// source says where the value of a setting comes from.
func (k settingsKit) source(s *configv1.Setting) string {
	w := k.w
	switch s.GetSource() {
	case configv1.Source_SOURCE_DEFAULT:
		return w.T("The default")
	case configv1.Source_SOURCE_FILE:
		return w.T("The settings file")
	case configv1.Source_SOURCE_ENVIRONMENT:
		return w.T("The environment variable %s", s.GetVariable())
	case configv1.Source_SOURCE_MANAGED:
		return w.T("Your administrator")
	}
	return ""
}

// applies says when a change to a setting takes effect.
func (k settingsKit) applies(apply configv1.Apply) string {
	w := k.w
	switch apply {
	case configv1.Apply_APPLY_NEXT_MESSAGE:
		return w.T("From your next message")
	case configv1.Apply_APPLY_NEW_SESSIONS:
		return w.T("In new sessions")
	case configv1.Apply_APPLY_RESTART:
		return w.T("After icebath restarts")
	}
	return ""
}

// path says what kind of path a setting takes, and whether it has to exist on the server's computer.
func (k settingsKit) path(path *configv1.Path) string {
	w := k.w
	if path == nil {
		return ""
	}
	exists := path.GetExists()
	switch path.GetKind() {
	case configv1.PathKind_PATH_KIND_FILE:
		if exists {
			return w.T("A file that exists on the server's computer")
		}
		return w.T("A file")
	case configv1.PathKind_PATH_KIND_FOLDER:
		if exists {
			return w.T("A folder that exists on the server's computer")
		}
		return w.T("A folder")
	case configv1.PathKind_PATH_KIND_PROGRAM:
		if exists {
			return w.T("A program found on the server's computer")
		}
		return w.T("A program, by its path or by its name")
	}
	if exists {
		return w.T("A path that exists on the server's computer")
	}
	return w.T("A path")
}

// settingsTone returns the tone for a setting value: an error tone for an invalid value.
func settingsTone(s *configv1.Setting) core.Tone {
	if s.GetInvalid() {
		return core.ToneError
	}
	return core.ToneInfo
}

// settingsCount returns a count in words, and nothing for zero.
func settingsCount(number func(any) string, count int32) string {
	if count <= 0 {
		return ""
	}
	return number(count)
}

// settingsLabel returns the name of the feature a domain belongs to, or nothing when no feature view manages the domain.
func settingsLabel(domain *configv1.Domain) string {
	if !settingsManaged(domain) {
		return ""
	}
	return cmp.Or(domain.GetLabel(), domain.GetDomain())
}

// settingsManaged reports whether a feature with its own service manages the settings that carry a domain.
func settingsManaged(domain *configv1.Domain) bool {
	return domain.GetDomain() != "" && domain.GetService() != "" && domain.GetService() != configv1connect.ConfigServiceName
}

// settingsSame reports whether two domains are the same feature about the same thing.
func settingsSame(a, b *configv1.Domain) bool {
	return a.GetDomain() != "" && strings.EqualFold(a.GetDomain(), b.GetDomain()) && a.GetResource() == b.GetResource()
}

// settingsAway reports whether only the managing feature's view changes a section: its domain writes nothing through ConfigService, and
// it has no setting a user edits here.
func settingsAway(section *configv1.Section) bool {
	return settingsManaged(section.GetDomain()) && !section.GetDomain().GetConfigWrite() && section.GetTotal() == 0
}

// settingsText returns a table entry value in the form a user reads and types: text unchanged, and anything else in the grammar
// ConfigService.Set takes.
func settingsText(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	}
	text, err := icebath.EncodeValue(value)
	if err != nil {
		return ""
	}
	return text
}
