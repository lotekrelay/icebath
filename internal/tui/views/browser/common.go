package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// desk is a view's working context: the Env, and the profile that the view shows. An empty profile means the window's profile.
type desk struct {
	env     *kit.Env
	profile string
}

// save writes settings in one request and calls done once they are saved. If the server requires the user's consent first, save asks the
// user and writes the settings again after they agree.
func (d desk) save(ctx context.Context, title string, done func(), settings ...icebath.SettingValue) error {
	write := func(ctx context.Context, yes bool) error {
		saved, err := d.env.Client.SaveSettings(ctx, icebath.SettingsSave{Profile: d.profile, Values: settings, Consented: yes})
		if err != nil {
			return err
		}
		d.env.Notify(style.Success, title, kit.Or(saved.Note, kit.T("Saved.")))
		if done != nil {
			done()
		}
		return nil
	}
	err := write(ctx, false)
	if refusal, ok := icebath.RefusalOf(err); ok && refusal.Marked(icebath.DetailConfigConsent) {
		d.env.Confirm(kit.Confirmation{
			Title: title, Body: refusal.Message, Tone: style.Warning, Yes: kit.T("Turn it on"), No: kit.T("Leave it off"),
			Run: func(ctx context.Context) error { return write(ctx, true) },
		})
		return nil
	}
	return err
}

// settings opens the settings view at a section or a setting.
func (d desk) settings(key string) {
	if d.profile != "" {
		key = "@" + d.profile + " " + key
	}
	d.env.Open(kit.SettingsView, key)
}

// elsewhere reports whether the server runs on a different computer than this program.
func (d desk) elsewhere() bool {
	return !icebath.SameComputer(d.env.Client.Reach().Server)
}

// values are setting values as JSON, by key. A setting without a value is missing from the map. A section's value is an object with its
// saved settings.
type values map[string]string

// useSettings follows single settings and whole sections, and picks up changes from any source.
func useSettings(c *state.Ctx, d desk, keys ...string) values {
	followed := kit.UseStream(c, func(ctx context.Context, emit func(values)) error {
		current := values{}
		err := d.env.Client.FollowSettings(ctx, d.profile, keys, func(changes []icebath.Change) {
			next := maps.Clone(current)
			for _, change := range changes {
				if change.Found {
					next[change.Key] = change.JSON
				} else {
					delete(next, change.Key)
				}
			}
			current = next
			emit(next)
		})
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, d.profile, fmt.Sprint(keys))
	return followed.Value
}

// text returns a text setting's value, or an empty string.
func (v values) text(key string) string {
	return decoded[string](v.json(key))
}

// on reports whether a toggle is on.
func (v values) on(key string) bool {
	return decoded[bool](v.json(key))
}

// json returns a setting's value: either its own entry or the value inside its section.
func (v values) json(key string) string {
	if text, ok := v[key]; ok {
		return text
	}
	for section, text := range v {
		path, ok := strings.CutPrefix(key, section+".")
		if !ok {
			continue
		}
		for _, name := range strings.Split(path, ".") {
			text = string(decoded[map[string]json.RawMessage](text)[name])
		}
		return text
	}
	return ""
}

// stamp returns a text that changes whenever one of the values changes.
func (v values) stamp() string {
	return fmt.Sprint(map[string]string(v))
}

// decoded parses a JSON value as an R. It returns the zero value if that fails.
func decoded[R any](text string) R {
	var value, none R
	if json.Unmarshal([]byte(text), &value) != nil {
		return none
	}
	return value
}

// useChanged calls changed whenever stamp changes, except when it gets its first non-empty value.
func useChanged(c *state.Ctx, stamp string, changed func()) {
	last := state.UseRef(c, "")
	state.UseEffect(c, func() state.Cleanup {
		before := last.Current
		last.Current = stamp
		if before != "" && stamp != before {
			changed()
		}
		return nil
	}, state.On(stamp))
}

// useRow keeps a table's selected row, starting at the row with the key start, and returns that row for the content beside the table. It
// returns the first row while the selected row is missing.
func useRow[R any](c *state.Ctx, items []R, key func(R) string, start string) (state.Binding[string], *R) {
	selected, choose := state.UseState(c, start)
	for i := range items {
		if key(items[i]) == selected {
			return state.Bind(selected, choose), &items[i]
		}
	}
	if len(items) == 0 {
		return state.Bind("", choose), nil
	}
	return state.Bind("", choose), &items[0]
}

// column stacks children in the remaining space.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll stacks children in the remaining space, and scrolls when they need more.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// about shows which profile a view is for, unless that is the window's profile.
func about(profile string) element.Node {
	if profile == "" {
		return nil
	}
	return kit.Banner(style.Primary, kit.T("You are viewing the profile %s.", profile))
}

// yes returns a check mark if so is true, and an empty string otherwise.
func yes(so bool) string {
	if so {
		return "✓"
	}
	return ""
}

// yesNo returns the word for yes or no.
func yesNo(so bool) string {
	if so {
		return kit.T("Yes")
	}
	return kit.T("No")
}

// onOff returns the word for on or off.
func onOff(on bool) string {
	if on {
		return kit.T("On")
	}
	return kit.T("Off")
}

// good returns the success tone if well is true, and the warning tone otherwise.
func good(well bool) style.Tone {
	if well {
		return style.Success
	}
	return style.Warning
}
