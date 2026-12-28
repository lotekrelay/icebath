package localmodels

import (
	"context"
	"time"

	codexv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

func (d codexDesk) signIns() signinv1connect.SignInServiceClient {
	return signinv1connect.NewSignInServiceClient(d.env.Conn())
}

// codexAccount shows Codex's own account and its limits, with actions to sign in and out.
var codexAccount = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	d := codexDesk{env}
	status := kit.UseQuery(c, func(ctx context.Context) (*codexv1.StatusResponse, error) {
		return d.client().Status(ctx, &codexv1.StatusRequest{Account: true})
	})
	account := status.Value.GetAccount()
	signed := account.GetSigned() && account.GetKind() != ""
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Sign in"), Key: "s", Primary: status.Loaded && !signed, Run: d.signIn},
		{Label: kit.T("Sign out"), Key: "x", Tone: style.Danger, Hidden: !signed,
			Confirm: kit.T("Sign Codex out of %s? Sessions that use this account stop working until you sign Codex in again.", account.GetSaid()),
			Run: func(ctx context.Context) error {
				answer, err := d.signIns().SignOut(ctx, &signinv1.SignOutRequest{
					Subject: &signinv1.Subject{Kind: signInSubject.Kind, Name: signInSubject.Name}, RequestId: requestID(),
				})
				if err == nil {
					env.Notify(good, kit.T("Codex"), answer.GetSaid())
					status.Reload()
				}
				return err
			}},
		{Label: kit.T("Choose the account"), Key: "g", Do: func() { env.Open(kit.SettingsView, codexSignInKey) }},
		{Label: kit.T("Reload"), Key: "r", Do: status.Reload},
	}}, askingCodex(status, func(r *codexv1.StatusResponse) element.Node {
		var unused, problem element.Node
		if r.GetSignIn() != codexOwn {
			unused = kit.Banner(style.Neutral, kit.T("Codex uses the provider's account, which icebath manages. "+
				"To use its own account instead, change the account in the settings."))
		}
		if r.GetAccountProblem() != "" {
			problem = kit.Banner(style.Danger, r.GetAccountProblem())
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, unused, problem, accountDetail(r.GetAccount()))
	}))
})

// askingCodex renders Codex's answer, or a loading line until it arrives. Asking starts the program, which takes a few seconds.
func askingCodex[R any](q kit.Query[R], render func(R) element.Node) element.Node {
	if !q.Loaded && q.Err == nil {
		return component.Col(component.Props{Style: kit.Fill}, kit.Loading(kit.T("Asking Codex, which takes a few seconds")))
	}
	return kit.Load(q, render)
}

// accountDetail shows an account and how much of each limit is used. It returns nil when a is nil.
func accountDetail(a *codexv1.Account) element.Node {
	if a == nil {
		return nil
	}
	standing := kit.Fact{Label: kit.T("Signed in"), Value: kit.T("No"), Tone: style.Warning}
	switch {
	case a.GetSigned() && a.GetKind() == "":
		standing.Value, standing.Tone = kit.T("Codex does not need a separate sign-in."), style.Success
	case a.GetSigned():
		standing.Value, standing.Tone = kit.Or(a.GetSaid(), kit.T("Yes")), style.Success
	}
	rows := []element.Node{kit.Facts(standing,
		kit.Fact{Label: kit.T("Email"), Value: a.GetEmail()}, kit.Fact{Label: kit.T("Plan"), Value: a.GetPlan()})}
	for _, l := range a.GetLimits() {
		label := kit.T("Limit")
		if l.GetMinutes() > 0 {
			label = kit.T("Limit for %s", kit.Span(time.Duration(l.GetMinutes())*time.Minute))
		}
		resets := ""
		if l.GetResets() != nil {
			resets = kit.T("It resets at %s.", kit.When(l.GetResets().AsTime().Local()))
		}
		rows = append(rows, component.Col(component.Props{FlexShrink: style.Off},
			component.Text(kit.T("%s: %d%% used", label, l.GetUsed())),
			component.Progress(component.ProgressProps{Value: float64(l.GetUsed()), Max: 100}),
			kit.Quiet(resets)))
	}
	return scroll(rows...)
}

// signIn runs the Codex sign-in. If there are several sign-in methods, it asks the user to choose first.
func (d codexDesk) signIn(ctx context.Context) error {
	listed, err := d.signIns().List(ctx, &signinv1.ListRequest{Subject: &signinv1.Subject{Kind: signInSubject.Kind, Name: signInSubject.Name}})
	if err != nil {
		return err
	}
	begin := func(method string) {
		d.env.SignIn(kit.SignIn{Title: kit.T("Codex"), Subject: signInSubject, Method: method})
	}
	var ways []kit.Choice
	for _, s := range listed.GetSignIns() {
		for _, m := range s.GetMethods() {
			ways = append(ways, kit.Choice{Value: m.GetName(), Label: m.GetTitle(), About: m.GetAbout(), Disabled: m.GetOutside()})
		}
	}
	if len(ways) < 2 {
		begin("")
		return nil
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Sign in to Codex"), Options: ways, Pick: func(_ context.Context, method string) error {
		begin(method)
		return nil
	}})
	return nil
}

// codexExtras lists the plugins and MCP servers that are set up in Codex itself.
var codexExtras = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	d := codexDesk{env}
	extras := kit.UseQuery(c, func(ctx context.Context) (*codexv1.ExtrasResponse, error) {
		return d.client().Extras(ctx, &codexv1.ExtrasRequest{})
	})
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("These plugins and MCP servers are set up in Codex itself, separately from icebath's own tools and MCP servers."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: extras.Reload}},
	}, askingCodex(extras, func(r *codexv1.ExtrasResponse) element.Node {
		var problem element.Node
		if r.GetProblem() != "" {
			problem = kit.Banner(style.Danger, r.GetProblem())
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, problem, scroll(
			kit.Section(kit.T("Plugins"), kit.Table(kit.TableProps[*codexv1.Plugin]{
				Label: kit.T("Plugins"), Items: r.GetPlugins(), Key: pluginKey, Rows: 8, Empty: kit.T("No plugin is installed in Codex."),
				Columns: []kit.Column[*codexv1.Plugin]{
					{Title: kit.T("Plugin"), Width: style.Fr(1), Text: (*codexv1.Plugin).GetName},
					{Title: kit.T("From"), Width: style.Fr(1), Quiet: true, Text: (*codexv1.Plugin).GetMarketplace},
					{Title: kit.T("State"), Width: 18, Text: func(p *codexv1.Plugin) string { return first(pluginState(p)) },
						Tone: func(p *codexv1.Plugin) style.Tone { return second(pluginState(p)) }},
				},
			})),
			kit.Section(kit.T("MCP servers"), kit.Table(kit.TableProps[*codexv1.Server]{
				Label: kit.T("MCP servers"), Items: r.GetServers(), Key: (*codexv1.Server).GetName, Rows: 8,
				Empty: kit.T("No MCP server is set up in Codex."),
				Columns: []kit.Column[*codexv1.Server]{
					{Title: kit.T("Server"), Width: style.Fr(1), Text: (*codexv1.Server).GetName},
					{Title: kit.T("Tools"), Width: 7, Align: style.End, Text: func(s *codexv1.Server) string { return kit.Number(s.GetTools()) }},
					{Title: kit.T("Sign-in"), Width: 16, Text: func(s *codexv1.Server) string { return kit.Humanize(s.GetAuth()) }},
					{Title: kit.T("State"), Width: style.Fr(1), Text: func(s *codexv1.Server) string {
						return kit.Or(s.GetFailure(), kit.Humanize(s.GetState()))
					}, Tone: func(s *codexv1.Server) style.Tone {
						if s.GetFailure() != "" {
							return style.Danger
						}
						return style.Neutral
					}},
				},
			}))))
	}))
})

// pluginKey returns the key that identifies a plugin.
func pluginKey(p *codexv1.Plugin) string {
	return kit.Or(p.GetId(), p.GetName())
}

// pluginState returns a label for whether a Codex plugin works, and its tone.
func pluginState(p *codexv1.Plugin) (string, style.Tone) {
	switch {
	case !p.GetEnabled():
		return kit.T("Off"), style.Neutral
	case !p.GetUsable():
		return kit.Or(availability(p), kit.T("Cannot be used")), style.Warning
	}
	return kit.T("On"), style.Success
}

// availability returns a plugin's availability in Codex as readable text.
func availability(p *codexv1.Plugin) string {
	return kit.Humanize(p.GetAvailability())
}
