// Package settings is the settings view. It lists the server's sections and settings, each with its value and an editor for its kind.
// It also shows the keys file's variables, edits the settings files themselves, and checks the whole configuration. No setting is hard-
// coded: the server says which settings exist, which values they accept and who manages them.
package settings

import (
	"context"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The view's parts. The /settings command also uses the names files and check.
const (
	partSettings  = "settings"
	partVariables = "variables"
	partFiles     = "files"
	partCheck     = "check"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: kit.SettingsView, Title: kit.T("Settings"), Group: kit.T("Settings"),
		About:    kit.T("Change how icebath and the agent work"),
		Aliases:  []string{"config", "preferences"},
		Keywords: []string{"options", "configuration", "yaml", "env", "variables", "keys"},
		Render:   render,
	}}
}

// render returns the view for its argument: a section, setting or table entry key, a part's name, or words to search for. Another
// profile's name can come first, as in "@work agent".
func render(arg string) element.Node {
	arg, profile := strings.TrimSpace(arg), ""
	if strings.HasPrefix(arg, "@") {
		profile, arg, _ = strings.Cut(arg[1:], " ")
		arg = strings.TrimSpace(arg)
	}
	return view(viewProps{profile: profile, arg: arg})
}

type viewProps struct {
	profile string // Profile to show instead of the window's profile
	arg     string // Key, part or search words to open
}

var view = component.New(func(c *state.Ctx, props viewProps) element.Node {
	d := desk{env: kit.Use(c), profile: props.profile}
	all, listed := useCatalog(c, d, false)
	about := kit.T("Every icebath setting, its current value and its source.")
	if props.profile != "" {
		about = kit.T("Settings for the profile %s.", props.profile)
	}
	return kit.Body(kit.BodyProps{About: about},
		kit.Load(listed, func(*configv1.ListResponse) element.Node {
			return parts(partsProps{desk: d, all: all, arg: props.arg, reload: listed.Reload})
		}),
	)
})

type partsProps struct {
	desk
	all    *catalog
	arg    string
	reload func()
}

// parts shows the view's parts as tabs. It mounts after the settings are loaded, so that it can look up its argument in them.
var parts = component.New(func(c *state.Ctx, props partsProps) element.Node {
	aim := state.UseMemo(c, func() aim { return props.all.aim(props.arg) }, state.OnMount)
	return kit.Tabs(aim.part,
		kit.Tab{ID: partSettings, Label: kit.T("Settings"), Content: sections(sectionsProps{
			desk: props.desk, all: props.all, aim: aim, reload: props.reload,
		})},
		kit.Tab{ID: partVariables, Label: kit.T("Variables"), Content: variables(variablesProps{desk: props.desk})},
		kit.Tab{ID: partFiles, Label: kit.T("Files"), Content: files(filesProps{desk: props.desk})},
		kit.Tab{ID: partCheck, Label: kit.T("Check"), Content: check(checkProps{desk: props.desk})},
	)
})

// aim is the view's argument after it has been looked up.
type aim struct {
	part    string // Part to show
	section string // Section to show
	setting string // Setting or table entry to open
	search  string // Words to search for
}

// aim looks up the view's argument. If a setting and a section have the same key, the setting comes first, like on the server.
func (all *catalog) aim(arg string) aim {
	at := aim{part: partSettings}
	switch strings.ToLower(arg) {
	case "":
		return at
	case partFiles, partVariables, partCheck:
		at.part = strings.ToLower(arg)
		return at
	}
	if s := all.setting(arg); s != nil {
		if cover := all.setting(s.GetCoveredBy()); cover != nil {
			s = cover
		}
		at.section, at.setting = s.GetPlace(), s.GetKey()
		return at
	}
	if s := all.section(arg); s != nil {
		at.section = s.GetKey()
		if s.GetInto() != "" && len(all.placed[s.GetKey()]) == 0 {
			at.section = s.GetInto()
		}
		return at
	}
	if table, _ := all.tableOf(arg); table != nil {
		at.section, at.setting = table.GetPlace(), arg
		return at
	}
	at.search = arg
	return at
}

// useCatalog loads a profile's settings and reloads them when one of them changes. If entries is set, they include every table entry's
// fields.
func useCatalog(c *state.Ctx, d desk, entries bool) (*catalog, kit.Query[*configv1.ListResponse]) {
	listed := kit.UseQuery(c, func(ctx context.Context) (*configv1.ListResponse, error) {
		return d.api().List(ctx, &configv1.ListRequest{Profile: d.profile, Bare: true, Entries: entries})
	}, d.profile, entries)
	all := state.UseMemo(c, func() *catalog { return newCatalog(listed.Value) }, state.On(listed.Value))
	useChanges(c, d, all.top, listed.Reload)
	return all, listed
}

// column is the style for a column that fills the remaining room, without space between its rows.
var column = component.Props{Style: style.Merge(kit.Fill, style.Style{FlexDirection: style.Column})}
