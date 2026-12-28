package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// stored returns the client for the stored sessions.
func stored(env *kit.Env) sessionsv1connect.SessionServiceClient {
	return sessionsv1connect.NewSessionServiceClient(env.Conn())
}

// splitProfile splits a view's argument into the profile from a leading @name and the rest.
func splitProfile(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}

// parse reads a view's argument the same way the server reads a slash command: words in quotes stay together, --name is an option, and
// an option listed in valued takes a value.
func parse(line string, valued ...string) asked {
	out := asked{options: map[string][]string{}}
	words, err := strs.Chat(line)
	if err != nil {
		// An unclosed quote is part of its word.
		for _, w := range strings.Fields(line) {
			words = append(words, strs.Word{Text: w})
		}
	}
	for i := 0; i < len(words); i++ {
		name, option := strings.CutPrefix(words[i].Text, "--")
		if !option || name == "" {
			out.words = append(out.words, words[i].Text)
			continue
		}
		name, value, given := strings.Cut(name, "=")
		if !given && slices.Contains(valued, name) && i+1 < len(words) {
			i++
			value = words[i].Text
		}
		out.options[name] = append(out.options[name], value)
	}
	return out
}

// aboutProfile shows a view's profile when it differs from the window's profile.
func aboutProfile(profile string) element.Node {
	if profile == "" {
		return nil
	}
	return kit.Banner(style.Primary, kit.T("This view shows the profile %s.", profile))
}

// here reports whether the server runs on this computer, so that the user can access its files directly.
func here(env *kit.Env) bool {
	return icebath.SameComputer(env.Client.Reach().Server)
}

// serverFolder returns this program's folder when the server runs on this computer, and an empty string otherwise.
func serverFolder(env *kit.Env) string {
	if here(env) {
		return env.Folder
	}
	return ""
}

// serverPath resolves a typed path on the server's computer. When the server runs on this computer, the path can be relative to the
// program's folder.
func serverPath(env *kit.Env, path string) string {
	if path = strings.TrimSpace(path); path != "" && here(env) {
		return env.ExpandPath(path)
	}
	return path
}

// zone returns this computer's time zone name, such as Europe/Berlin, or an empty string when it is unknown.
func zone() string {
	if name := os.Getenv("TZ"); name != "" {
		return strings.TrimPrefix(name, ":")
	}
	path, err := filepath.EvalSymlinks("/etc/localtime")
	if err != nil {
		return ""
	}
	_, name, _ := strings.Cut(filepath.ToSlash(path), "/zoneinfo/")
	return name
}

// line returns text as a single line.
func line(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// sum joins the parts that are not empty into one line, separated by dots.
func sum(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · ")
}

// titleOf returns a session's title, or the start of its first message when it has no title.
func titleOf(s *sessionsv1.Session) string {
	return kit.Or(line(s.GetTitle()), line(s.GetPreview()), kit.T("Untitled session"))
}

// sourceOf returns the label for a session source from the server.
func sourceOf(name string) string {
	switch name {
	case "":
		return kit.T("Unknown")
	case "tui":
		return kit.T("Terminal")
	case "cli", "oneshot":
		return kit.T("Command line")
	case "webapp":
		return kit.T("Web")
	case "acp":
		return kit.T("Editor")
	case "local":
		return kit.T("An icebath client")
	case "cron":
		return kit.T("Scheduled job")
	case "kanban":
		return kit.T("Task board")
	}
	return kit.Humanize(name)
}

// at converts a time from the server to this computer's time zone. An unset timestamp becomes the zero time.
func at(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime().Local()
}

// usedAt returns when a session was last used.
func usedAt(s *sessionsv1.Session) time.Time {
	if s.GetUpdated() != nil {
		return at(s.GetUpdated())
	}
	return at(s.GetCreated())
}

// moment returns a time as a date followed by its age, or an empty string when the time is not set.
func moment(t *timestamppb.Timestamp) string {
	if t == nil {
		return ""
	}
	return kit.T("%s (%s)", kit.When(at(t)), kit.Ago(at(t)))
}

// count formats a number with the window language's digit grouping. Zero becomes a dash.
func count(n int64) string {
	if n == 0 {
		return "-"
	}
	return kit.Number(n)
}

// dollars formats an amount of money. Small amounts get more digits.
func dollars(amount float64) string {
	switch {
	case amount == 0:
		return "-"
	case amount < 1:
		return "$" + strconv.FormatFloat(amount, 'f', 4, 64)
	}
	return "$" + strconv.FormatFloat(amount, 'f', 2, 64)
}

// percent formats a share as a percentage.
func percent(share float64) string {
	return strconv.FormatFloat(share, 'f', 1, 64) + "%"
}

// toneOf returns the tone for a line from a session store task.
func toneOf(t sessionsv1.Tone) style.Tone {
	switch t {
	case sessionsv1.Tone_TONE_GOOD:
		return style.Success
	case sessionsv1.Tone_TONE_WARN:
		return style.Warning
	case sessionsv1.Tone_TONE_BAD:
		return style.Danger
	}
	return style.ToneAuto
}

// bar returns a bar made from block characters. Its length is proportional to value, and a value equal to most fills the full width.
func bar(value, most int64, wide int) string {
	if value <= 0 || most <= 0 {
		return ""
	}
	return strings.Repeat("█", max(1, int(float64(value)/float64(most)*float64(wide)+0.5)))
}

// spark returns numbers as a small bar chart with one character per number.
func spark(values []int64) string {
	most := int64(0)
	for _, v := range values {
		most = max(most, v)
	}
	var out strings.Builder
	for _, v := range values {
		if v <= 0 || most == 0 {
			out.WriteRune('·')
			continue
		}
		out.WriteRune([]rune("▁▂▃▄▅▆▇█")[min(7, int(float64(v)/float64(most)*8))])
	}
	return out.String()
}

// column is a box that fills its space and stacks its children vertically with a blank line between them.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll stacks nodes vertically and lets them scroll in the remaining space.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// said shows a sentence on a line. It returns nil when the text is empty.
func said(tone style.Tone, text string) element.Node {
	if text == "" {
		return nil
	}
	return kit.Banner(tone, text)
}

// useReload calls reload whenever a value in deps changes after the component mounts.
func useReload(c *state.Ctx, reload func(), deps ...any) {
	mounted := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if mounted.Current {
			reload()
		}
		mounted.Current = true
		return nil
	}, state.On(deps...))
}

// landing records whether the focus has moved to the content since a page with tabs appeared.
type landing struct {
	done bool
}

// landings provides the surrounding page's landing. It is nil on a page without tabs.
var landings = state.NewContext[*landing](nil)

// focused moves the focus to the first focusable element in its child, once when the child appears. The focus stays where it is when the
// user has switched tabs with the keyboard or is typing in a field.
var focused = component.View(func(c *state.Ctx) element.Node {
	inside := state.UseRef(c, element.FragmentHandle{})
	env, page := kit.Use(c), state.Use(c, landings)
	state.UseEffect(c, func() state.Cleanup {
		role := ""
		if p := env.Program(); p != nil {
			role = p.Read(app.ActiveElement).Role()
		}
		if role == "textbox" || role == "tab" && page != nil && page.done {
			return nil
		}
		if page != nil {
			page.done = true
		}
		inside.Current.Focus()
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, element.Children(c)...)
})

// tabsProps are the props of tabs.
type tabsProps struct {
	at  *state.Store[string] // Open tab's ID
	all []kit.Tab
}

// tabs is kit.Tabs with the open tab kept in a store, so the same tab is open when the user returns from a page on top.
var tabs = component.New(func(c *state.Ctx, props tabsProps) element.Node {
	page := state.UseMemo(c, func() *landing { return &landing{} }, state.OnMount)
	panels := make([]component.Panel, len(props.all))
	for i, t := range props.all {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	return element.Provide(landings, page, component.Tabs(component.TabsProps{
		Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: state.Use(c, props.at.Binding()),
	}))
})

// rowsOf returns a table selection that is kept in a store. It starts on the first row, so the row's keys work right away. When the
// selected row disappears, the selection moves to the row in its place.
func rowsOf[R any](c *state.Ctx, store *state.Store[string], rows []R, key func(R) string) state.Binding[string] {
	last := state.UseRef(c, 0)
	selected := state.Use(c, store.Binding())
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = key(r)
	}
	state.UseEffect(c, func() state.Cleanup {
		if len(keys) == 0 {
			return nil
		}
		if at := slices.Index(keys, store.Get()); at >= 0 {
			last.Current = at
		} else {
			store.Set(keys[min(last.Current, len(keys)-1)])
		}
		return nil
	}, state.On(strings.Join(keys, "\n"), selected.Get()))
	return selected
}

// pickSession asks for a session in a profile and passes it to pick. The user can also type an ID, an ID prefix or a title, and the
// server finds the session.
func pickSession(env *kit.Env, title, profile string, pick func(ctx context.Context, s *sessionsv1.Session) error) {
	env.Go(title, func(ctx context.Context) error {
		listed, err := stored(env).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Profile: profile, Limit: 200, IncludeArchived: true}})
		if err != nil {
			return err
		}
		options := make([]kit.Choice, len(listed.GetSessions()))
		for i, s := range listed.GetSessions() {
			options[i] = kit.Choice{Value: s.GetId(), Label: titleOf(s), About: sum(sourceOf(s.GetSource()), kit.Ago(usedAt(s)))}
		}
		env.Choose(kit.Choosing{Title: title, Options: options, Custom: true, Pick: func(ctx context.Context, value string) error {
			found, err := stored(env).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: value, Profile: profile})
			if err != nil {
				return err
			}
			return pick(ctx, found.GetSession())
		}})
		return nil
	})
}

// chosen identifies the session selected in part of a view.
type chosen struct {
	id, title string
}

// chosenOf returns the chosen value for a session.
func chosenOf(s *sessionsv1.Session) chosen {
	return chosen{id: s.GetId(), title: titleOf(s)}
}

// sessionColumns returns the columns for a sessions table.
func sessionColumns(wide bool) []kit.Column[*sessionsv1.Session] {
	all := []kit.Column[*sessionsv1.Session]{
		{Title: kit.T("Session"), Width: style.Fr(3), Text: titleOf},
		{Title: kit.T("From"), Width: 16, Text: func(s *sessionsv1.Session) string { return sourceOf(s.GetSource()) }},
		{Title: kit.T("Messages"), Width: 11, Align: style.End, Text: func(s *sessionsv1.Session) string { return count(s.GetMessages()) }},
		{Title: kit.T("Last used"), Width: 18, Text: func(s *sessionsv1.Session) string { return kit.Short(usedAt(s)) }},
	}
	if wide {
		all = append(all, kit.Column[*sessionsv1.Session]{Title: kit.T("Folder"), Width: style.Fr(2), Quiet: true,
			Text: (*sessionsv1.Session).GetDirectory})
	}
	return all
}

// period describes the number of days that a view covers.
func period(days int32) string {
	if days == 1 {
		return kit.T("Today")
	}
	return kit.N(days, "The last %d day", "The last %d days", days)
}
