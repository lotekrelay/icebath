package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// catalogProps are the props of catalogTab.
type catalogProps struct {
	desk desk
}

// useCatalog returns the catalog, which also shows the entries that the profile has installed.
func useCatalog(c *state.Ctx, d desk) kit.Query[*mcpv1.CatalogResponse] {
	return asked(c, kit.UseQuery(c, func(ctx context.Context) (*mcpv1.CatalogResponse, error) {
		return d.api().Catalog(ctx, &mcpv1.CatalogRequest{Profile: d.profile})
	}, d.profile), "")
}

// catalogTab lists the servers that icebath knows how to set up.
var catalogTab = component.New(func(c *state.Ctx, props catalogProps) element.Node {
	d := props.desk
	return kit.Load(useCatalog(c, d), func(r *mcpv1.CatalogResponse) element.Node {
		return kit.Table(kit.TableProps[*mcpv1.Entry]{
			Label: kit.T("Catalog"), Items: r.GetEntries(), Key: (*mcpv1.Entry).GetName, Filter: true,
			Empty: kit.T("The catalog is empty."),
			Columns: []kit.Column[*mcpv1.Entry]{
				{Title: kit.T("Entry"), Width: style.Fr(2), Text: (*mcpv1.Entry).GetName},
				{Title: kit.T("State"), Width: 14, Text: func(e *mcpv1.Entry) string { return entryState(e) }, Tone: entryTone},
				{Title: kit.T("Sign-in"), Width: 9, Text: authWords},
				{Title: kit.T("Description"), Width: style.Fr(6), Text: (*mcpv1.Entry).GetDescription, Quiet: true},
			},
			OnOpen: func(e *mcpv1.Entry) {
				d.env.Push(e.GetName(), entryPage(entryProps{desk: d, name: e.GetName()}))
			},
			Actions: func(e *mcpv1.Entry) []kit.Action { return d.entryActions(e, false) },
		})
	})
})

// entryState describes an entry's state in the profile.
func entryState(e *mcpv1.Entry) string {
	switch {
	case e.GetFuture():
		return kit.T("Needs an update")
	case e.GetProblem() != "":
		return kit.T("Unusable")
	case e.GetInstalled() && e.GetEnabled():
		return kit.T("Installed")
	case e.GetInstalled():
		return kit.T("Turned off")
	case len(e.GetMissing()) > 0:
		return kit.T("Needs values")
	}
	return ""
}

// entryTone returns the tone for an entry's state.
func entryTone(e *mcpv1.Entry) style.Tone {
	switch {
	case e.GetProblem() != "":
		return style.Danger
	case e.GetInstalled() && e.GetEnabled():
		return style.Success
	}
	return style.Neutral
}

// authWords describes how an entry's server signs in.
func authWords(e *mcpv1.Entry) string {
	switch e.GetAuth() {
	case "api_key":
		return kit.T("Key")
	case "oauth":
		return "OAuth"
	case "none", "":
		return kit.T("None")
	}
	return e.GetAuth()
}

// entryActions returns the actions for an entry. The entry's page shows all of them.
func (d desk) entryActions(e *mcpv1.Entry, all bool) []kit.Action {
	install := kit.Action{Label: kit.T("Install"), Key: "i", Primary: true, Disabled: e.GetProblem() != "",
		Do: func() { d.install(e, &mcpv1.AddRequest{}) }}
	if e.GetInstalled() {
		install = kit.Action{Label: kit.T("Install again"), Key: "i", Disabled: e.GetProblem() != "",
			Confirm: kit.T("Install %s again? Your changes to its settings are replaced.", e.GetName()),
			Do:      func() { d.install(e, &mcpv1.AddRequest{Replace: true}) }}
	}
	return []kit.Action{
		install,
		{Label: kit.T("Install with options"), Key: "w", Hidden: !all, Disabled: e.GetProblem() != "", Do: func() { d.installWith(e) }},
		{Label: kit.T("Set up by hand"), Key: "h", Disabled: e.GetProblem() != "", Do: func() { d.byHand(e) }},
		{Label: kit.T("Open the server"), Key: "v", Hidden: !e.GetInstalled(), Do: func() {
			d.env.Push(e.GetName(), serverPage(serverPageProps{desk: d, name: e.GetName()}))
		}},
		{Label: kit.T("Read the documentation"), Key: "l", Hidden: !strings.HasPrefix(e.GetSource(), "http"),
			Do: func() { d.env.OpenLink(e.GetSource()) }},
	}
}

// entryProps are the props of entryPage.
type entryProps struct {
	desk desk
	name string
}

// entryPage shows a catalog entry: the program it runs or the address it contacts, the values it needs, and its notes.
var entryPage = component.New(func(c *state.Ctx, props entryProps) element.Node {
	return kit.Load(useCatalog(c, props.desk), func(r *mcpv1.CatalogResponse) element.Node {
		e := entryOf(r, props.name)
		if e == nil {
			return kit.Empty(kit.T("The catalog no longer has this entry."))
		}
		return entryView(entryViewProps{desk: props.desk, entry: e})
	})
})

// entryOf returns the entry with the given name, or nil.
func entryOf(r *mcpv1.CatalogResponse, name string) *mcpv1.Entry {
	for _, e := range r.GetEntries() {
		if e.GetName() == name {
			return e
		}
	}
	return nil
}

// entryViewProps are the props of entryView.
type entryViewProps struct {
	desk  desk
	entry *mcpv1.Entry
}

var entryView = component.New(func(_ *state.Ctx, props entryViewProps) element.Node {
	e := props.entry
	var problem, notes, values element.Node
	if e.GetProblem() != "" {
		problem = kit.Banner(style.Danger, e.GetProblem())
	}
	if e.GetPostInstall() != "" {
		notes = kit.Section(kit.T("Good to know"), component.Markdown(component.MarkdownProps{Content: e.GetPostInstall()}))
	}
	if len(e.GetRequires()) > 0 {
		values = kit.Section(kit.T("Values it needs"), kit.Facts(specFacts(e)...))
	}
	facts := []kit.Fact{
		{Label: kit.T("State"), Value: entryState(e), Tone: entryTone(e)},
		{Label: kit.T("Address"), Value: e.GetUrl()},
	}
	if e.GetCommand() != "" {
		facts = append(facts, kit.Fact{Label: kit.T("Command"), Value: commandLine(e.GetCommand(), e.GetArgs())})
	}
	signs := authWords(e)
	if e.GetProvider() != "" {
		signs = kit.T("%s, through %s", signs, e.GetProvider())
	}
	client := ""
	if e.GetHasOauthClient() {
		client = kit.T("It comes with its own OAuth client.")
	}
	source := ""
	if e.GetFromSource() {
		source = kit.T("It is cloned with git and built on the server's computer.")
	}
	facts = append(facts,
		kit.Fact{Label: kit.T("Sign-in"), Value: signs},
		kit.Fact{Label: kit.T("OAuth client"), Value: client},
		kit.Fact{Label: kit.T("Install"), Value: source},
		kit.Fact{Label: kit.T("Tools it turns on"), Value: strings.Join(e.GetDefaultEnabled(), ", ")},
		kit.Fact{Label: kit.T("Tools it leaves off"), Value: strings.Join(e.GetDefaultExcluded(), ", ")},
		kit.Fact{Label: kit.T("Hosted connector"), Value: e.GetConnectorSlug()},
		kit.Fact{Label: kit.T("Documentation"), Value: e.GetSource()},
		kit.Fact{Label: kit.T("Read from"), Value: e.GetManifest()},
	)
	return kit.Body(kit.BodyProps{About: e.GetDescription(), Actions: props.desk.entryActions(e, true)},
		problem, scroll(kit.Facts(facts...), values, notes))
})

// specFacts lists the values that an entry needs and highlights required values that are not set.
func specFacts(e *mcpv1.Entry) []kit.Fact {
	lacks := map[string]bool{}
	for _, spec := range e.GetMissing() {
		lacks[spec.GetName()] = true
	}
	facts := make([]kit.Fact, len(e.GetRequires()))
	for i, spec := range e.GetRequires() {
		said := kit.Or(spec.GetPrompt(), kit.T("A value"))
		tone := style.Neutral
		switch {
		case spec.GetRequired() && lacks[spec.GetName()]:
			said, tone = kit.T("%s (required)", said), style.Warning
		case !spec.GetRequired():
			said = kit.T("%s (optional)", said)
		}
		facts[i] = kit.Fact{Label: spec.GetName(), Value: said, Tone: tone}
	}
	return facts
}

// asking returns the values that an entry needs. A value that is already set is not required again.
func asking(e *mcpv1.Entry) []*mcpv1.EnvSpec {
	lacks := map[string]bool{}
	for _, spec := range e.GetMissing() {
		lacks[spec.GetName()] = true
	}
	specs := make([]*mcpv1.EnvSpec, len(e.GetRequires()))
	for i, spec := range e.GetRequires() {
		specs[i] = proto.CloneOf(spec)
		specs[i].Required = spec.GetRequired() && lacks[spec.GetName()]
	}
	return specs
}

// withValues asks for an entry's values, if it has any, and passes them to then.
func (d desk) withValues(ctx context.Context, e *mcpv1.Entry, yes string, then func(values map[string]string) error) error {
	specs := asking(e)
	if len(specs) == 0 {
		return then(nil)
	}
	about := kit.T("%s needs these values. You can leave a value empty if it is already set.", e.GetName())
	values, ok := waitValues(ctx, d.env, kit.T("Values for %s", e.GetName()), about, yes, specs)
	if !ok {
		return nil
	}
	return then(values)
}

// install adds an entry's server in one step.
func (d desk) install(e *mcpv1.Entry, options *mcpv1.AddRequest) {
	title := kit.T("Install %s", e.GetName())
	d.env.Go(title, func(ctx context.Context) error {
		return d.withValues(ctx, e, kit.T("Install"), func(values map[string]string) error {
			request := proto.CloneOf(options)
			request.Entry, request.Values = e.GetName(), values
			d.add(title, request, nil)
			return nil
		})
	})
}

// installWith asks for the name, the tools and the sign-in method before it installs an entry.
func (d desk) installWith(e *mcpv1.Entry) {
	d.env.Ask(kit.T("Install %s", e.GetName()), kit.FormProps{
		Message: &mcpv1.AddRequest{Name: e.GetName(), Replace: e.GetInstalled()}, Only: []string{"name", "include", "flow", "replace"},
		Yes: kit.T("Continue"), Tone: style.Primary,
		Labels: map[string]string{
			"name": kit.T("Name"), "include": kit.T("Only these tools"), "flow": kit.T("Sign-in method"), "replace": kit.T("Replace a server with this name"),
		},
		Hints: map[string]string{
			"name": kit.T("Use another name to have the server twice in the profile."), "include": kit.T("One per line. If you leave it empty, the entry decides."),
			"flow": kit.T("Only for a server that signs in with OAuth. If you leave it empty, the server's default method is used."), "replace": "",
		},
		Choices: map[string][]kit.Choice{"flow": flows()[1:]},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			d.install(e, m.(*mcpv1.AddRequest))
			return nil
		},
	})
}

// byHand builds an entry's settings and opens them for editing before the server is saved. An entry that is built from source is cloned
// first.
func (d desk) byHand(e *mcpv1.Entry) {
	name := e.GetName()
	compose := func(ctx context.Context, values map[string]string, folder string) error {
		answer, err := d.api().InstallConfig(ctx, &mcpv1.InstallConfigRequest{
			Profile: d.profile, Entry: name, InstallDir: folder, Values: values,
		})
		if err != nil {
			return err
		}
		// The settings refer to a secret value by its name, so the value is saved separately.
		for _, spec := range e.GetRequires() {
			if value := values[spec.GetName()]; spec.GetSecret() && value != "" {
				if _, err := d.api().SetValue(ctx, &mcpv1.SetValueRequest{Profile: d.profile, Name: spec.GetName(), Value: value}); err != nil {
					return err
				}
			}
		}
		d.env.Push(kit.T("Set up %s", name), editor(editorProps{desk: d, name: name, settings: answer.GetSettings(), folder: folder}))
		return nil
	}
	d.env.Go(kit.T("Set up %s", name), func(ctx context.Context) error {
		return d.withValues(ctx, e, kit.T("Continue"), func(values map[string]string) error {
			if !e.GetFromSource() {
				return compose(ctx, values, "")
			}
			d.env.Task(kit.Task{Title: kit.T("Clone %s", name), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Cloning and building"), 0, 0)
				answer, err := d.api().GitInstall(ctx, &mcpv1.GitInstallRequest{Profile: d.profile, Entry: name, RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				log.Raw(answer.GetOutput())
				if answer.GetError() != "" {
					return errors.New(answer.GetError())
				}
				log.Say(style.Success, kit.T("The files are in %s.", answer.GetDir()))
				log.Line(kit.T("The settings are open behind this dialog. Save them to add the server."))
				return compose(ctx, values, answer.GetDir())
			}})
			return nil
		})
	})
}
