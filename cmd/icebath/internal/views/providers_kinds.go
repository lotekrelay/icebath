package views

import (
	"cmp"
	"context"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// providersKinds lists the kinds of provider the profile can add, grouped the way the server offers them, and adds the kind the user
// picks. It first asks for an address and a name when the kind runs on the user's own server, and then connects an account the way the
// user chooses.
var providersKinds = m.Component(func(c *m.Ctx, s providersShared) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	specs := s.specs.Value.GetSpecs()

	add := func(spec *providerv1.Spec) {
		label := kit.OneLine(cmp.Or(spec.GetDisplayName(), spec.GetName()))
		done := func(name string) {
			s.reload()
			s.show(providersTabList, providersProviderKey(name))
		}
		target := providersTarget{profile: s.profile, kind: spec.GetName(), label: label, keyEnv: spec.GetKeyEnv(), signup: spec.GetSignupUrl(),
			done: done}
		if !spec.GetOwn() && !spec.GetNeedsAddress() {
			if spec.GetSkipsCredentials() {
				run.Do(w.T("Providers"), func(context.Context, core.Conn) error { return providersAdd(app, target) })
				return
			}
			providersConnect(nav, target)
			return
		}
		// The user's own server is added first, under the title the user gives it, and then an account is connected to it.
		hint := w.T("The address its kind starts with")
		if spec.GetNeedsAddress() {
			hint = w.T("Your server's address, such as http://127.0.0.1:8080/v1")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Add %s", label), About: spec.GetDescription(), Action: w.T("Add"), Close: close,
				Fields: []kit.Field{
					{Key: "address", Label: w.T("Address"), Hint: hint, Needed: spec.GetNeedsAddress(),
						Help: w.T("When a provider has this address already, adding it again shows that provider.")},
					{Key: "title", Label: w.T("Name"), Hint: label, Help: w.T("The provider's name. Leave it blank to use its kind's name.")},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					answer, err := providersCall(app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.AddResponse, error) {
						return service.Add(ctx, &providerv1.AddRequest{Profile: s.profile, Spec: spec.GetName(),
							BaseUrl: strings.TrimSpace(values["address"]), Title: strings.TrimSpace(values["title"]), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					added := answer.GetProvider()
					done(added.GetName())
					if !spec.GetSkipsCredentials() && !added.GetReady() {
						providersConnect(nav, providersTarget{profile: s.profile, provider: added.GetName(), kind: added.GetSpec(),
							label: providersLabel(added), keyEnv: added.GetKeyEnv(), signup: added.GetSignupUrl(), done: func(string) { s.reload() }})
					}
					return nil
				},
			})
		})
	}

	page := s.page
	page.Busy = run.Busy || (s.specs.Loading && s.specs.Ready)
	page.Note = strings.TrimSpace(page.Note + "  " + w.N(len(specs), "%d kind", "%d kinds", len(specs)))
	page.Actions = []kit.Action{
		{Key: "R", Title: w.T("refresh"), Quiet: true, Run: s.specs.Reload},
	}
	return kit.Browse(kit.BrowseProps[*providerv1.Spec]{
		Page: page, ID: "kinds", Items: specs, Choose: s.choice.add,
		Chosen: func(spec *providerv1.Spec) { s.chosen(providersTabAdd, spec.GetName()) },
		Empty: kit.EmptyProps{Loading: !s.specs.Ready && s.specs.Problem == "", Problem: s.specs.Problem, Title: w.T("No kinds of provider"),
			About: w.T("The server has no kind of provider this profile can add. Extensions add more kinds.")},
		Row: func(spec *providerv1.Spec) kit.Row {
			row := kit.Row{Key: spec.GetName(), Title: kit.OneLine(cmp.Or(spec.GetDisplayName(), spec.GetName())),
				Note: kit.OneLine(spec.GetDescription()), Group: spec.GetGroupTitle(), Plain: true, Dim: !spec.GetUsable(),
				Find: strings.Join(append([]string{spec.GetName()}, spec.GetAliases()...), " ")}
			switch {
			case len(spec.GetProviders()) > 0:
				row.Badge = w.T("added")
			case spec.GetDetectedOrigin() != providerv1.Origin_ORIGIN_UNSPECIFIED:
				row.Plain, row.Tone, row.Badge = false, core.ToneGood, w.T("found")
			}
			return row
		},
		Detail: func(spec *providerv1.Spec) m.Node { return providersKindDetail(th, w, spec) },
		Actions: func(spec *providerv1.Spec) []kit.Action {
			acts := []kit.Action{{Key: "enter", Title: w.T("add"), Main: true, Run: func() { add(spec) },
				Off: off(!spec.GetUsable(), w.T("icebath cannot send requests to this kind of provider."))}}
			if signup := spec.GetSignupUrl(); signup != "" {
				acts = append(acts, kit.Action{Key: "o", Title: w.T("get a key"), Run: func() { nav.Link(signup) }})
			}
			acts = append(acts, kit.Action{Key: "c", Title: w.T("copy kind"), Quiet: true, Run: func() { providersCopied(app, clip, w, spec.GetName(), spec.GetName()) }})
			return acts
		},
	})
})

// providersKindDetail draws what a kind of provider is, how such a provider connects, and what the server found for it.
func providersKindDetail(th m.Theme, w *lang.Language, spec *providerv1.Spec) m.Node {
	var connects []string
	if spec.GetSignsIn() {
		connects = append(connects, w.T("a sign-in"))
	}
	if spec.GetKeyed() {
		connects = append(connects, w.T("an API key"))
	}
	connected := ""
	switch {
	case spec.GetSkipsCredentials():
		connected = w.T("Nothing to connect")
	case len(connects) > 0:
		connected = w.Capital(w.Either(connects...))
	}
	runs, serves, needs, usable := "", "", "", ""
	if spec.GetLocal() {
		runs = w.T("Your own hardware")
	}
	if spec.GetAggregator() {
		serves = w.T("Models from many vendors")
	}
	if spec.GetNeedsAddress() {
		needs = w.T("Your server's address")
	}
	if !spec.GetUsable() {
		usable = w.T("icebath cannot send requests to this kind of provider.")
	}
	return providersColumn(
		kit.Heading(th, kit.OneLine(cmp.Or(spec.GetDisplayName(), spec.GetName())), spec.GetDescription()),
		kit.Facts([]kit.Fact{
			{Name: w.T("Cannot be used"), Value: usable, Tone: core.ToneError},
			{Name: w.T("Kind"), Value: spec.GetName(), Code: true},
			{Name: w.T("Connects with"), Value: connected},
			{Name: w.T("Needs"), Value: needs},
			{Name: w.T("Found"), Value: providersOrigin(w, spec.GetDetectedOrigin(), spec.GetDetectedSource()), Tone: core.ToneGood},
			{Name: w.T("Added as"), Value: strings.Join(spec.GetProviders(), ", "), Code: true},
			{Name: w.T("Request format"), Value: spec.GetApiMode()},
			{Name: w.T("Runs on"), Value: runs},
			{Name: w.T("Serves"), Value: serves},
			{Name: w.T("Key variables"), Value: strings.Join(spec.GetKeyEnv(), ", "), Code: true},
			{Name: w.T("Get a key at"), Value: spec.GetSignupUrl(), Code: true},
			{Name: w.T("Also known as"), Value: strings.Join(spec.GetAliases(), ", ")},
		}),
	)
}
