package views

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// mcpCatalog draws the catalog tab: the servers icebath knows how to install, what each needs, and which are installed.
var mcpCatalog = m.Component(func(c *m.Ctx, p mcpTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	catalog := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*mcpv1.CatalogResponse, error) {
		return mcpService(conn).Catalog(ctx, &mcpv1.CatalogRequest{Profile: p.profile})
	}, nil, p.profile)
	again := func() {
		catalog.Reload()
		p.listed.Reload()
	}
	entries := slices.Clone(catalog.Value.GetEntries())
	slices.SortStableFunc(entries, func(a, b *mcpv1.Entry) int { return mcpEntryRank(a) - mcpEntryRank(b) })

	// ask asks for the values entry needs, when it needs any, and passes them to then.
	ask := func(entry *mcpv1.Entry, title, action string, then func(ctx context.Context, values map[string]string) error) {
		specs := entry.GetRequires()
		if len(specs) == 0 {
			run.Do(w.T("Catalog"), func(ctx context.Context, _ core.Conn) error { return then(ctx, nil) })
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: title, Action: action, Close: close, Fields: mcpSpecFields(w, specs, nil),
				About: w.T("The values %s asks for. Those that are secret are kept in the profile's keys file.", entry.GetName()),
				Submit: func(ctx context.Context, values map[string]string) error {
					return then(ctx, mcpSpecValues(specs, values))
				}})
		})
	}
	edit := func(entry *mcpv1.Entry, settings string) {
		nav.Ask(func(close func()) m.Node {
			return mcpSettings(mcpSettingsProps{Profile: p.profile, Name: entry.GetName(), Named: true, Settings: settings, Done: again, Close: close})
		})
	}
	preview := func(entry *mcpv1.Entry) {
		ask(entry, w.T("Preview %s", entry.GetName()), w.T("Show"), func(ctx context.Context, values map[string]string) error {
			built, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.InstallConfigResponse, error) {
				return mcpService(conn).InstallConfig(ctx, &mcpv1.InstallConfigRequest{Profile: p.profile, Entry: entry.GetName(), Values: values})
			})
			if err != nil {
				return err
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: w.T("Settings for %s", entry.GetName()), Text: mcpPretty(built.GetSettings()), Close: close})
			})
			return nil
		})
	}
	customize := func(entry *mcpv1.Entry) {
		name := entry.GetName()
		ask(entry, w.T("Change %s before it is saved", name), w.T("Next"), func(ctx context.Context, values map[string]string) error {
			if !entry.GetFromSource() {
				built, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.InstallConfigResponse, error) {
					return mcpService(conn).InstallConfig(ctx, &mcpv1.InstallConfigRequest{Profile: p.profile, Entry: name, Values: values})
				})
				if err == nil {
					edit(entry, built.GetSettings())
				}
				return err
			}
			// An entry that installs from source is cloned first, so its settings point at the install folder. Cloning runs its setup
			// steps on the server host, so confirm first.
			settings := ""
			clone := func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Task(kit.TaskProps{Title: w.T("Cloning %s", name), Close: close,
						Done: func() { edit(entry, settings) },
						Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
							tell(w.T("Cloning %s and running its setup steps.", name))
							cloned, err := mcpService(conn).GitInstall(ctx, &mcpv1.GitInstallRequest{Profile: p.profile, Entry: name,
								RequestId: uuid.NewString()})
							if err != nil {
								return "", err
							}
							for line := range strings.Lines(cloned.GetOutput()) {
								tell(strings.TrimRight(line, "\r\n"))
							}
							if failure := cloned.GetError(); failure != "" {
								return "", errors.New(mcpCloneWords(w, cloned.GetClass(), failure))
							}
							built, err := mcpService(conn).InstallConfig(ctx, &mcpv1.InstallConfigRequest{Profile: p.profile, Entry: name,
								InstallDir: cloned.GetDir(), Values: values})
							if err != nil {
								return "", err
							}
							settings = built.GetSettings()
							return w.T("Cloned into %s.", kit.Tilde(cloned.GetDir())), nil
						}})
				})
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Clone %s?", name), Detail: entry.GetSource(), Action: w.T("Clone"), Close: close,
					About: w.T("icebath clones its source into a new folder on the server host and runs its setup steps there. Then you can change " +
						"its settings before saving."),
					Run: func(context.Context) error {
						clone()
						return nil
					}})
			})
			return nil
		})
	}

	return kit.Browse(kit.BrowseProps[*mcpv1.Entry]{
		Page: mcpFrame(w, p, run.Busy || (catalog.Loading && catalog.Ready),
			w.N(len(entries), "%d entry", "%d entries", len(entries)), []kit.Action{
				{Key: "R", Title: w.T("refresh"), Quiet: true, Run: again},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.mcp") }},
			}),
		ID:     "mcp-catalog",
		Items:  entries,
		Choose: p.place.item,
		Empty: kit.EmptyProps{Loading: !catalog.Ready && catalog.Problem == "", Problem: catalog.Problem, Title: w.T("The catalog has no entries"),
			About: w.T("The catalog lists MCP servers icebath knows how to install. A server you know yourself is added on the servers tab.")},
		Row: func(entry *mcpv1.Entry) kit.Row {
			row := kit.Row{Key: entry.GetName(), Title: entry.GetName(), Note: mcpBrief(entry.GetDescription(), 120), Tone: core.ToneInfo,
				Group: mcpEntryGroup(w, entry), Find: entry.GetUrl() + " " + entry.GetCommand() + " " + entry.GetProvider()}
			switch {
			case entry.GetProblem() != "":
				row.Tone, row.Dim, row.Badge = core.ToneError, true, w.T("unavailable")
			case entry.GetInstalled() && entry.GetEnabled():
				row.Tone, row.Badge = core.ToneGood, w.T("installed")
			case entry.GetInstalled():
				row.Badge = w.T("installed, off")
			case len(mcpRequired(entry.GetMissing())) > 0:
				row.Badge = w.T("needs values")
			case entry.GetFromSource():
				row.Badge = w.T("from source")
			}
			return row
		},
		Detail: func(entry *mcpv1.Entry) m.Node { return mcpEntryDetail(th, w, entry) },
		Actions: func(entry *mcpv1.Entry) []kit.Action {
			name := entry.GetName()
			blocked := off(entry.GetProblem() != "", w.T("This entry cannot be installed now."))
			install := w.T("install")
			if entry.GetInstalled() {
				install = w.T("install again")
			}
			return []kit.Action{
				{Key: "enter", Title: install, Main: true, Off: blocked, Run: func() { mcpInstall(nav, w, p.profile, entry, nil, nil, "", func(string) { again() }) }},
				{Key: "E", Title: w.T("change first"), Off: blocked, Run: func() { customize(entry) }},
				{Key: "p", Title: w.T("preview"), Off: blocked, Run: func() { preview(entry) }},
				{Key: "o", Title: w.T("documentation"), Off: off(entry.GetSource() == "", w.T("There is no documentation address.")),
					Run: func() { nav.Link(entry.GetSource()) }},
				{Key: "v", Title: w.T("show the server"), Quiet: !entry.GetInstalled(), Off: off(!entry.GetInstalled(), w.T("It is not installed.")),
					Run: func() { p.move(mcpPlace{tab: mcpTabServers, item: name}) }},
			}
		},
	})
})

// mcpEntryDetail draws what a catalog entry installs: what it runs or reaches, how it signs in, the values it asks for, and what to
// know once it is installed.
func mcpEntryDetail(th m.Theme, w *lang.Language, entry *mcpv1.Entry) m.Node {
	sign := ""
	switch entry.GetAuth() {
	case "api_key":
		sign = w.T("A key you give it")
	case "oauth":
		sign = w.T("OAuth, through the browser")
	case "none":
		sign = w.T("None")
	}
	if provider := entry.GetProvider(); provider != "" {
		sign = strings.TrimSpace(sign + "  " + w.T("through %s", provider))
	}
	installed := ""
	switch {
	case entry.GetInstalled() && entry.GetEnabled():
		installed = w.T("Yes, and on")
	case entry.GetInstalled():
		installed = w.T("Yes, and off")
	}
	facts := []kit.Fact{
		{Name: w.T("Installed"), Value: installed, Tone: core.ToneGood},
		{Name: w.T("Cannot be installed"), Value: entry.GetProblem(), Tone: core.ToneError},
		{Name: w.T("Needs"), Value: off(entry.GetFuture(), w.T("A newer icebath")), Tone: core.ToneWarn},
		{Name: w.T("Reached"), Value: mcpTransportWords(w, entry.GetTransport())},
		{Name: w.T("Address"), Value: entry.GetUrl(), Code: true},
		{Name: w.T("Command"), Value: mcpCommandLine(entry.GetCommand(), entry.GetArgs()), Code: true},
		{Name: w.T("Sign-in"), Value: sign},
		{Name: w.T("Hosted connector"), Value: entry.GetConnectorSlug(), Code: true},
		{Name: w.T("Installs from"), Value: off(entry.GetFromSource(), w.T("Its source, cloned into its own folder"))},
		{Name: w.T("Turns on"), Value: w.List(entry.GetDefaultEnabled()...)},
		{Name: w.T("Leaves off"), Value: w.List(entry.GetDefaultExcluded()...)},
		{Name: w.T("Documentation"), Value: entry.GetSource(), Code: true},
		{Name: w.T("Read from"), Value: kit.Tilde(entry.GetManifest()), Code: true},
	}
	asks := make([]string, 0, len(entry.GetRequires()))
	for _, spec := range entry.GetRequires() {
		line := spec.GetName()
		if prompt := spec.GetPrompt(); prompt != "" {
			line += "  " + kit.OneLine(prompt)
		}
		var marks []string
		if spec.GetRequired() {
			marks = append(marks, w.T("needed"))
		}
		if spec.GetSecret() {
			marks = append(marks, w.T("secret"))
		}
		if value := spec.GetDefault(); value != "" {
			marks = append(marks, w.T("%s by default", value))
		}
		if len(marks) > 0 {
			line += "  (" + strings.Join(marks, ", ") + ")"
		}
		asks = append(asks, line)
	}
	lacking := mcpRequired(entry.GetMissing())
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, entry.GetName(), entry.GetDescription()),
		kit.Facts(facts),
		kit.Part(th, w.T("Values it asks for"), kit.Items(th, core.ToneInfo, asks...)),
		kit.Part(th, w.T("Values not set yet"), kit.Items(th, core.ToneWarn, lacking...)),
		kit.Part(th, w.T("Once it is installed"), kit.Prose(entry.GetPostInstall())),
	)
}

// mcpRequired returns the names of the values among specs that an entry cannot run without.
func mcpRequired(specs []*mcpv1.EnvSpec) []string {
	var names []string
	for _, spec := range specs {
		if spec.GetRequired() {
			names = append(names, spec.GetName())
		}
	}
	return names
}

// mcpEntryRank orders catalog entries: entries that can be installed, then installed entries, then entries that cannot be installed.
func mcpEntryRank(entry *mcpv1.Entry) int {
	switch {
	case entry.GetProblem() != "":
		return 2
	case entry.GetInstalled():
		return 1
	}
	return 0
}

// mcpEntryGroup heads the catalog entries that belong together, in the order of mcpEntryRank.
func mcpEntryGroup(w *lang.Language, entry *mcpv1.Entry) string {
	switch mcpEntryRank(entry) {
	case 2:
		return w.T("Not installable now")
	case 1:
		return w.T("Installed")
	}
	return w.T("Available")
}

// mcpCloneWords says why a source install failed, by its class, with the server's own words.
func mcpCloneWords(w *lang.Language, class, failure string) string {
	switch class {
	case "git_missing":
		return w.T("git is not installed on the server host, so the source cannot be cloned. %s", failure)
	case "clone_failed":
		return w.T("The source could not be cloned. %s", failure)
	case "bootstrap_failed":
		return w.T("The source was cloned, but its setup steps failed. %s", failure)
	}
	return failure
}
