package views

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
)

// actions returns what the user can do with a row.
func (k settingsKit) actions(r settingsRow) []kit.Action {
	w := k.w
	switch r.kind {
	case settingsRowSection:
		section := r.section
		open := kit.Action{Key: "enter", Title: w.T("open"), Main: true,
			Run: func() { k.push(settingsLevel{at: settingsSection, key: section.GetKey()}) }}
		if settingsAway(section) {
			open.Run = func() { k.visit(section.GetDomain(), "") }
		}
		return []kit.Action{open, k.copyAction(section.GetKey())}
	case settingsRowDomain:
		domain, slash := r.domain, r.slash
		return []kit.Action{{Key: "enter", Title: w.T("open"), Main: true, Run: func() { k.visit(domain, slash) }}}
	case settingsRowSetting:
		return k.settingActions(r.setting)
	case settingsRowEntry:
		return k.entryActions(r)
	case settingsRowHit:
		hit := r.hit
		return []kit.Action{{Key: "enter", Title: w.T("go to"), Main: true, Run: func() { k.goTo(hit) }}, k.copyAction(hit.GetKey())}
	}
	return nil
}

// settingActions returns what the user can do with a setting or an entry field: change it the way its kind asks for, reset it, open
// the view its command opens, and copy its key.
func (k settingsKit) settingActions(s *configv1.Setting) []kit.Action {
	w := k.w
	key := s.GetKey()
	if s.GetCustom() {
		return []kit.Action{{Key: "enter", Title: w.T("open"), Main: true, Run: func() { k.visit(s.GetDomain(), s.GetSlash()) }}, k.copyAction(key)}
	}
	locked := s.GetLocked()
	var acts []kit.Action
	switch s.GetKind() {
	case configv1.Kind_KIND_TABLE:
		acts = append(acts, kit.Action{Key: "enter", Title: w.T("open"), Main: true, Run: func() { k.push(settingsLevel{at: settingsTable, key: key}) }})
	case configv1.Kind_KIND_TOGGLE:
		verb := w.T("turn on")
		if settingsOn(s) {
			verb = w.T("turn off")
		}
		flip := func() { k.flip(s) }
		acts = append(acts, kit.Action{Key: "enter", Also: []string{"space"}, Title: verb, Main: true, Off: locked, Run: flip})
	default:
		verb := w.T("edit")
		if s.GetPicks() != "" || s.GetKind() == configv1.Kind_KIND_CHOICE || len(s.GetOptions()) > 0 || len(s.GetNames()) > 0 {
			verb = w.T("choose")
		}
		acts = append(acts, kit.Action{Key: "enter", Title: verb, Main: true, Off: locked, Run: func() { k.edit(s) }})
	}
	if settingsFreeToo(s) {
		acts = append(acts, kit.Action{Key: "e", Title: w.T("edit as text"), Off: locked, Run: func() { k.lines(s) }})
	}
	acts = append(acts, kit.Action{Key: "d", Title: w.T("reset"), Danger: true,
		Off: cmp.Or(locked, off(!s.GetChanged(), w.T("The setting already has its default value."))), Run: func() { k.reset(s) }})
	if slash := s.GetSlash(); slash != "" && !settingsSelf(slash) {
		acts = append(acts, kit.Action{Key: "o", Title: w.T("open /%s", slash), Run: func() { k.visit(s.GetDomain(), slash) }})
	}
	return append(acts, k.copyAction(key))
}

// copyAction returns the action that copies a key to the clipboard.
func (k settingsKit) copyAction(key string) kit.Action {
	return kit.Action{Key: "c", Title: k.w.T("copy key"), Run: func() {
		k.clip(key)
		k.app.Notify(core.Note{Tone: core.ToneInfo, Title: k.w.T("Settings"), Text: k.w.T("Copied %s.", key), Key: "settings-copy"})
	}}
}

// edit changes a setting the way its kind asks for: a picker when a feature lists the choices, a list of the declared choices, the
// lines of a free list, a masked field for a secret, and a field for text, a number or a length of time.
func (k settingsKit) edit(s *configv1.Setting) {
	switch {
	case s.GetPicks() != "" && (s.GetPicker().GetMulti() || s.GetKind() == configv1.Kind_KIND_LIST):
		k.nav.Ask(func(close func()) m.Node {
			return settingsManyPicker(settingsPickProps{kit: k, setting: s, close: close})
		})
	case s.GetPicks() != "":
		k.nav.Ask(func(close func()) m.Node { return settingsPicker(settingsPickProps{kit: k, setting: s, close: close}) })
	case s.GetKind() == configv1.Kind_KIND_LIST && (len(s.GetOptions()) > 0 || len(s.GetNames()) > 0):
		k.many(s)
	case s.GetKind() == configv1.Kind_KIND_LIST:
		k.lines(s)
	case len(s.GetOptions()) > 0 || len(s.GetNames()) > 0:
		k.choose(s)
	case s.GetSecret():
		k.secret(s)
	default:
		k.prompt(s)
	}
}

// flip turns a toggle on or off at once, and asks for the consent the toggle wants before it turns on.
func (k settingsKit) flip(s *configv1.Setting) {
	title := k.title(s)
	values := []icebath.SettingValue{{Key: s.GetKey(), Value: !settingsOn(s)}}
	if !settingsOn(s) && s.GetConsent() != "" {
		k.consent(title, s.GetConsent(), func() error { return k.write(title, values, true) })
		return
	}
	k.run.Do(k.w.T("Settings"), func(context.Context, core.Conn) error { return k.write(title, values, false) })
}

// choose picks one of the choices a setting declares, or one of the names it suggests while it takes any text.
func (k settingsKit) choose(s *configv1.Setting) {
	title := k.title(s)
	options := k.declared(s.GetOptions())
	custom := len(s.GetOptions()) == 0
	if custom {
		options = k.declared(s.GetNames())
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: title, Options: options, Current: icebath.ValueText(s.GetValue()), Custom: custom, Close: close,
			Submit: func(_ context.Context, value string) error {
				return k.write(title, []icebath.SettingValue{{Key: s.GetKey(), Value: value}}, false)
			}})
	})
}

// many picks any number of the items a list declares or suggests.
func (k settingsKit) many(s *configv1.Setting) {
	w, title := k.w, k.title(s)
	chosen := icebath.ValueList(s.GetValue())
	options := k.declared(append(slices.Clone(s.GetOptions()), s.GetNames()...))
	for _, value := range chosen {
		if !slices.ContainsFunc(options, func(option kit.Option) bool { return option.Value == value }) {
			options = append(options, kit.Option{Value: value, Title: value})
		}
	}
	about := s.GetDescription()
	if settingsFreeToo(s) {
		about = strings.TrimSpace(about + " " + w.T("Use edit as text on this setting to add custom items."))
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Many(kit.ManyProps{Title: title, About: about, Options: options, Chosen: chosen, Action: w.T("Save"), Close: close,
			Submit: func(_ context.Context, values []string) error {
				return k.write(title, []icebath.SettingValue{{Key: s.GetKey(), Value: settingsList(values)}}, false)
			}})
	})
}

// prompt asks for text, a number or a length of time in the form a user types it, and saves it as typed with the unit it is in.
func (k settingsKit) prompt(s *configv1.Setting) {
	w, title := k.w, k.title(s)
	value := settingsTyped(s)
	if s.GetEmpty() && value == "0" {
		value = ""
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: title, About: k.rules(s), Hint: k.hint(s), Value: value, Action: w.T("Save"), Close: close,
			Submit: func(_ context.Context, text string) error {
				return k.put(title, s.GetKey(), text, s.GetInputTag(), false)
			}})
	})
}

// secret asks for a new secret in a masked field, which never shows the secret stored.
func (k settingsKit) secret(s *configv1.Setting) {
	w, title := k.w, k.title(s)
	stored := w.T("No value is stored yet.")
	if icebath.ValueText(s.GetValue()) != "" {
		stored = w.T("A value is stored. What you type replaces it.")
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: title, About: strings.TrimSpace(s.GetDescription() + " " + stored), Hint: w.T("New value"),
			Secret: true, Action: w.T("Save"), Close: close,
			Submit: func(_ context.Context, text string) error {
				if strings.TrimSpace(text) == "" {
					return nil
				}
				return k.put(title, s.GetKey(), text, "", false)
			}})
	})
}

// lines edits a list as lines of text, one item on each line.
func (k settingsKit) lines(s *configv1.Setting) {
	w, title := k.w, k.title(s)
	records := settingsRecord(s)
	about := []string{s.GetDescription(), w.T("Write one item on each line.")}
	if records {
		about = append(about, w.T("Write each item the way the settings file writes a value, such as {name: value}."))
	}
	if s.GetOrdered() {
		about = append(about, w.T("Line order counts."))
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, About: strings.TrimSpace(strings.Join(about, " ")), Action: w.T("Save"), Close: close,
			Fields: []kit.Field{{Key: "items", Label: w.T("Items"), Kind: kit.FieldLong, Value: strings.Join(settingsItems(s.GetValue()), "\n"),
				Hint: s.GetZero()}},
			Submit: func(_ context.Context, values map[string]string) error {
				items := []any{}
				for line := range strings.Lines(values["items"]) {
					if line = strings.TrimSpace(line); line == "" {
						continue
					}
					if records {
						items = append(items, icebath.Encoded(line))
					} else {
						items = append(items, line)
					}
				}
				return k.write(title, []icebath.SettingValue{{Key: s.GetKey(), Value: items}}, false)
			}})
	})
}

// reset sets a setting back to its default, together with the settings its picker sets beside it.
func (k settingsKit) reset(s *configv1.Setting) {
	w, title := k.w, k.title(s)
	values := []icebath.SettingValue{{Key: s.GetKey(), Value: nil}}
	var beside []string
	for _, key := range s.GetPicker().GetBeside() {
		values = append(values, icebath.SettingValue{Key: key, Value: nil})
		beside = append(beside, k.held.titleOf(key))
	}
	var about string
	switch {
	case s.GetSecret():
		about = w.T("The stored secret is removed.")
	case s.GetKind() == configv1.Kind_KIND_TABLE:
		about = w.T("Every entry is removed and the default applies.")
	case s.GetDefaultShown() != "":
		about = w.T("The value %s is replaced by the default, %s.", s.GetShown(), s.GetDefaultShown())
	default:
		about = w.T("The value %s is removed.", s.GetShown())
	}
	if len(beside) > 0 {
		about += " " + w.T("%s goes back to its default too.", w.List(beside...))
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Reset %s?", title), About: about, Action: w.T("Reset"), Danger: true, Close: close,
			Run: func(context.Context) error { return k.write(title, values, false) }})
	})
}

// write saves values in one write: one value with ConfigService.Set, several with ConfigService.SetAll, so the settings a picker sets
// beside its own value go with it. A refusal that wants consent asks for it and saves again with it. title is what the change is
// called.
func (k settingsKit) write(title string, values []icebath.SettingValue, consented bool) error {
	client := k.app.Client()
	if client == nil {
		return core.ErrOffline
	}
	var note string
	var err error
	if len(values) == 1 {
		var encoded string
		if encoded, err = icebath.EncodeValue(values[0].Value); err == nil {
			var answer *configv1.SetResponse
			answer, err = core.Call(k.app, func(ctx context.Context, conn core.Conn) (*configv1.SetResponse, error) {
				return configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: values[0].Key, Value: encoded,
					Profile: k.profile, Tag: values[0].Tag, Consented: consented})
			})
			note = answer.GetNote()
		}
	} else {
		var saved *icebath.SavedSettings
		saved, err = core.Call(k.app, func(ctx context.Context, _ core.Conn) (*icebath.SavedSettings, error) {
			return client.SaveSettings(ctx, icebath.SettingsSave{Profile: k.profile, Values: values, Consented: consented})
		})
		if saved != nil {
			note = saved.Note
		}
	}
	if err != nil {
		if k.consenting(err, consented, title, func() error { return k.write(title, values, true) }) {
			return nil
		}
		return err
	}
	k.saved(note)
	return nil
}

// put saves typed text to a key, which the server reads by the setting's kind, with tag giving the unit for a bare number. A refusal
// that wants consent asks for it and saves again with it.
func (k settingsKit) put(title, key, text, tag string, consented bool) error {
	answer, err := core.Call(k.app, func(ctx context.Context, conn core.Conn) (*configv1.PutResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Put(ctx, &configv1.PutRequest{Key: key, Value: text, Profile: k.profile, Tag: tag,
			Consented: consented})
	})
	if err != nil {
		if k.consenting(err, consented, title, func() error { return k.put(title, key, text, tag, true) }) {
			return nil
		}
		return err
	}
	k.saved(answer.GetNote())
	if warning := strings.TrimSpace(answer.GetWarning()); warning != "" {
		k.app.Notify(core.Note{Tone: core.ToneWarn, Title: k.w.T("Settings"), Text: warning, Key: "settings-warning"})
	}
	return nil
}

// unset removes the value a key has: a table entry, a keys file variable, or a key nothing reads.
func (k settingsKit) unset(key string) error {
	answer, err := core.Call(k.app, func(ctx context.Context, conn core.Conn) (*configv1.UnsetResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Unset(ctx, &configv1.UnsetRequest{Key: key, Profile: k.profile,
			RequestId: uuid.NewString()})
	})
	if err != nil {
		return err
	}
	note := answer.GetNote()
	if !answer.GetFound() && note == "" {
		note = k.w.T("%s has no value to remove.", key)
	}
	k.saved(note)
	return nil
}

// consenting asks for the consent a refusal wants and reports whether it asked: again saves once more with the consent given.
func (k settingsKit) consenting(err error, consented bool, title string, again func() error) bool {
	refusal, ok := icebath.RefusalOf(err)
	if consented || !ok || !refusal.Marked(icebath.DetailConfigConsent) {
		return false
	}
	k.consent(title, refusal.Message, again)
	return true
}

// consent asks the user to confirm text before a setting turns on, and then saves with again.
func (k settingsKit) consent(title, text string, again func() error) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Turn on %s?", title), About: text, Action: w.T("Turn on"), Close: close,
			Run: func(context.Context) error { return again() }})
	})
}

// saved tells the note the server answered a change with, and reads the settings again.
func (k settingsKit) saved(note string) {
	if note = strings.TrimSpace(note); note != "" {
		k.app.Notify(core.Note{Tone: core.ToneGood, Title: k.w.T("Settings"), Text: note, Key: "settings"})
	}
	k.reread()
}

// visit opens the managing feature's view for a setting: the view its command opens, otherwise the view named for its domain, and
// otherwise the view named for the first part of the domain. When the client has no such view it runs the command, and without a
// command it searches the palette for the feature.
func (k settingsKit) visit(domain *configv1.Domain, slash string) {
	slash = strings.TrimPrefix(strings.TrimSpace(slash), "/")
	name := domain.GetDomain()
	head, _, _ := strings.Cut(name, ".")
	for _, target := range []string{slash, name, head} {
		if target != "" && !settingsSelf(target) && k.nav.Open(target, domain.GetResource()) {
			return
		}
	}
	if slash != "" {
		k.nav.Command("/" + slash)
		return
	}
	k.nav.Palette(cmp.Or(domain.GetLabel(), name))
}

// declared returns a setting's choices the way a picker lists them.
func (k settingsKit) declared(options []*configv1.Option) []kit.Option {
	out := make([]kit.Option, 0, len(options))
	for _, option := range options {
		if slices.ContainsFunc(out, func(held kit.Option) bool { return held.Value == option.GetValue() }) {
			continue
		}
		out = append(out, kit.Option{Value: option.GetValue(), Title: cmp.Or(option.GetTitle(), option.GetValue()), About: option.GetDescription(),
			Badge: option.GetBadge(), Group: option.GetGroup(), Off: option.GetUnavailable()})
	}
	return out
}

// offered returns the choices ConfigService.Options answered, the way a picker lists them, and the value of the choice in force. In a
// window on another computer, the choices from the server's computer go under a heading for that computer.
func (k settingsKit) offered(answer *configv1.OptionsResponse, s *configv1.Setting) ([]kit.Option, string) {
	options := k.declared(answer.GetOptions())
	if answer.GetLocality() == configv1.PickerLocality_PICKER_LOCALITY_CLIENT_PREFERRED && !k.here {
		for n := range options {
			if options[n].Group == "" {
				options[n].Group = k.w.T("On the server's computer")
			}
		}
	}
	current := ""
	for _, option := range answer.GetOptions() {
		if option.GetCurrent() {
			current = option.GetValue()
			break
		}
	}
	if current == "" {
		current = icebath.ValueText(s.GetValue())
	}
	return options, current
}

// rules says what a typed value of a setting has to be, after what the setting does.
func (k settingsKit) rules(s *configv1.Setting) string {
	w := k.w
	parts := []string{s.GetDescription()}
	if bounds := s.GetBounds(); bounds != "" {
		parts = append(parts, w.T("Allowed: %s.", bounds))
	}
	if tag := s.GetInputTag(); tag != "" && tag != s.GetCounts() {
		parts = append(parts, w.T("A bare number counts in %s.", tag))
	}
	if counts := s.GetCounts(); counts != "" {
		parts = append(parts, w.T("It counts %s.", counts))
	}
	if starts := s.GetStarts(); len(starts) > 0 {
		parts = append(parts, w.T("It starts with %s.", w.Either(starts...)))
	}
	if path := k.path(s.GetPath()); path != "" {
		parts = append(parts, w.T("%s.", path))
	}
	if s.GetKind() == configv1.Kind_KIND_DURATION && s.GetInputTag() == "" {
		parts = append(parts, w.T("A length of time, such as 90s or 1h."))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

// hint returns the text an empty field for a setting shows: the server's words for the empty value, and otherwise that leaving it
// blank removes the limit or picks the default, or the default itself.
func (k settingsKit) hint(s *configv1.Setting) string {
	w := k.w
	switch {
	case s.GetZero() != "":
		return s.GetZero()
	case s.GetUnlimited():
		return w.T("Leave blank to remove the limit")
	case s.GetNullable():
		return w.T("Leave blank for the default")
	case s.GetDefaultShown() != "":
		return w.T("Default: %s", s.GetDefaultShown())
	}
	return ""
}

// settingsPickProps give a setting picker its setting and the way to close it.
type settingsPickProps struct {
	kit     settingsKit
	setting *configv1.Setting
	close   func()
}

// settingsPicker picks one choice for a setting from what ConfigService.Options lists, asking again with the words typed when the list
// is long, and saves the choice with the values it sets beside it in one write.
var settingsPicker = m.Component(func(c *m.Ctx, p settingsPickProps) m.Node {
	k, s := p.kit, p.setting
	query, setQuery := m.UseState(c, "")
	typed := m.UseDebounce(c, strings.TrimSpace(query), 200*time.Millisecond)
	searchable := s.GetPicker().GetSearchable()
	asked := ""
	if searchable {
		asked = typed
	}
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Profile: k.profile, Key: s.GetKey(), Query: asked})
	}, nil, asked)
	options, current := k.offered(listed.Value, s)
	custom := s.GetPicker().GetAllowCustom()
	if listed.Ready {
		custom = listed.Value.GetAllowCustom()
	}
	var find func(string)
	if searchable {
		find = setQuery
	}
	return kit.Pick(kit.PickProps{
		Title: k.title(s), Options: options, Current: current, Loading: listed.Loading && !listed.Ready,
		Problem: listed.Problem, About: listed.Value.GetNote(), Custom: custom, Find: find, Close: p.close,
		Submit: func(_ context.Context, value string) error {
			values := []icebath.SettingValue{{Key: s.GetKey(), Value: value}}
			for _, option := range listed.Value.GetOptions() {
				if option.GetValue() == value {
					values = append(values, settingsBeside(option, s.GetKey(), nil)...)
					break
				}
			}
			return k.write(k.title(s), values, false)
		},
	})
})

// settingsManyPicker picks any number of choices for a list setting from what ConfigService.Options lists, and saves them with the
// values the choices set beside them in one write.
var settingsManyPicker = m.Component(func(c *m.Ctx, p settingsPickProps) m.Node {
	k, s := p.kit, p.setting
	w := kit.UseWords(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Profile: k.profile, Key: s.GetKey()})
	}, nil)
	if !listed.Ready {
		// The picker that waits and the one that picks are two dialogs, so the second starts from the choices the server marked.
		return kit.Many(kit.ManyProps{Title: k.title(s), Loading: listed.Problem == "", Problem: listed.Problem, Action: w.T("Save"),
			Close: p.close, Submit: func(context.Context, []string) error { return nil }}).Key("waiting")
	}
	options, _ := k.offered(listed.Value, s)
	chosen := icebath.ValueList(s.GetValue())
	for _, option := range listed.Value.GetOptions() {
		if option.GetCurrent() && !slices.Contains(chosen, option.GetValue()) {
			chosen = append(chosen, option.GetValue())
		}
	}
	about := strings.TrimSpace(s.GetDescription() + " " + listed.Value.GetNote())
	if settingsFreeToo(s) {
		about = strings.TrimSpace(about + " " + w.T("Use edit as text on this setting to add custom items."))
	}
	return kit.Many(kit.ManyProps{Title: k.title(s), About: about, Options: options, Chosen: chosen, Action: w.T("Save"), Close: p.close,
		Submit: func(_ context.Context, values []string) error {
			saved := []icebath.SettingValue{{Key: s.GetKey(), Value: settingsList(values)}}
			taken := map[string]bool{strings.ToLower(s.GetKey()): true}
			for _, option := range listed.Value.GetOptions() {
				if slices.Contains(values, option.GetValue()) {
					saved = append(saved, settingsBeside(option, s.GetKey(), taken)...)
				}
			}
			return k.write(k.title(s), saved, false)
		}})
})

// settingsBeside returns the values a choice sets beside its own, in key order, leaving out the setting key itself and the keys in
// taken, and adds the keys it returns to taken.
func settingsBeside(option *configv1.Option, key string, taken map[string]bool) []icebath.SettingValue {
	var values []icebath.SettingValue
	for _, other := range slices.Sorted(maps.Keys(option.GetSets())) {
		low := strings.ToLower(other)
		if strings.EqualFold(other, key) || taken[low] {
			continue
		}
		if taken != nil {
			taken[low] = true
		}
		values = append(values, icebath.SettingValue{Key: other, Value: icebath.Encoded(option.GetSets()[other])})
	}
	return values
}

// settingsOn reports whether a toggle is on.
func settingsOn(s *configv1.Setting) bool {
	return icebath.ValueText(s.GetValue()) == "true"
}

// settingsSelf reports whether a command opens the settings view itself.
func settingsSelf(name string) bool {
	switch strings.ToLower(strings.TrimPrefix(name, "/")) {
	case "settings", "config", "preferences":
		return true
	}
	return false
}

// settingsFreeToo reports whether a list setting also takes items that are not among the choices it offers, which only editing its
// lines adds.
func settingsFreeToo(s *configv1.Setting) bool {
	if s.GetKind() != configv1.Kind_KIND_LIST {
		return false
	}
	return s.GetPicks() != "" && s.GetPicker().GetAllowCustom() || s.GetPicks() == "" && len(s.GetOptions()) == 0 && len(s.GetNames()) > 0
}

// settingsTyped returns a setting value in the form a user types: a number or a length of time in its unit, text unchanged, and a
// list or a mapping in the grammar ConfigService.Set takes.
func settingsTyped(s *configv1.Setting) string {
	if input := s.GetInput(); input != "" {
		return input
	}
	decoded, err := icebath.DecodeValue(s.GetValue())
	if err != nil {
		return s.GetValue()
	}
	switch v := decoded.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any, map[string]any:
		return s.GetValue()
	}
	return icebath.ValueText(s.GetValue())
}

// settingsItems returns a list value's items as lines: text unchanged, and a record in the grammar ConfigService.Set takes.
func settingsItems(value string) []string {
	decoded, err := icebath.DecodeValue(value)
	if err != nil {
		return nil
	}
	items, _ := decoded.([]any)
	lines := make([]string, 0, len(items))
	for _, item := range items {
		if text := settingsText(item); text != "" {
			lines = append(lines, text)
		}
	}
	return lines
}

// settingsList returns picked values as the list a setting takes, an empty list when nothing is picked.
func settingsList(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
