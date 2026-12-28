package providers

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	proxyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1/proxyv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// proxySection is the settings section for the sign-in proxy.
const proxySection = "signin_proxy"

// proxy is the sign-in proxy view. It shows the proxy's status, its connection details, and the sign-ins it can use.
var proxy = component.New(func(c *state.Ctx, props rootProps) element.Node {
	d := useDesk(c, props.profile)
	reveal, setReveal := state.UseState(c, false)
	status := read(c, d, func(ctx context.Context) (*proxyv1.StatusResponse, error) {
		return proxyv1connect.NewSignInProxyServiceClient(d.env.Conn()).Status(ctx, &proxyv1.StatusRequest{Profile: d.profile, Reveal: reveal})
	}, reveal)
	r := status.Value
	key := kit.Action{Label: kit.T("Show the access key"), Key: "v", Hidden: !r.GetKeyed() && !reveal, Do: func() { setReveal(true) }}
	if reveal {
		key.Label, key.Do = kit.T("Hide the access key"), func() { setReveal(false) }
	}
	return kit.Body(kit.BodyProps{
		About: d.about(kit.T("The sign-in proxy gives other programs an address where they can send requests with your provider sign-in.")),
		Actions: []kit.Action{
			{Label: kit.T("Turn on or off"), Key: "s", Primary: !r.GetEnabled(), Do: func() { d.env.Open(kit.SettingsView, d.within(proxySection)) }},
			{Label: kit.T("Copy the address"), Key: "y", Hidden: r.GetBaseUrl() == "", Do: func() { d.env.Copy(r.GetBaseUrl()) }},
			key,
			{Label: kit.T("Copy the access key"), Key: "k", Hidden: r.GetKey() == "", Do: func() { d.env.Copy(r.GetKey()) }},
			{Label: kit.T("Reload"), Key: "r", Do: d.touch},
		},
	}, kit.Load(status, func(r *proxyv1.StatusResponse) element.Node {
		return proxyStatus(proxyProps{desk: d, status: r, revealed: reveal})
	}))
})

type proxyProps struct {
	desk
	status   *proxyv1.StatusResponse
	revealed bool // The user asked to see the access key
}

// proxyStatus shows the proxy's status above a table with the sign-ins it can use.
var proxyStatus = component.New(func(c *state.Ctx, props proxyProps) element.Node {
	d, r := props.desk, props.status
	state, tone := kit.T("Off"), style.Neutral
	switch {
	case r.GetProblem() != "" && r.GetEnabled():
		state, tone = kit.T("On, but not working"), style.Danger
	case r.GetListening():
		state, tone = kit.T("On and listening"), style.Success
	case r.GetEnabled():
		state, tone = kit.T("On, but not listening"), style.Warning
	}
	runs := ""
	if r.GetListening() {
		runs = kit.T("Another icebath process")
		if r.GetHere() {
			runs = kit.T("This server")
		}
	}
	reach := kit.T("Other computers too")
	if r.GetLocal() {
		reach = kit.T("Programs on the server's computer")
	}
	secret := ""
	switch {
	case r.GetKey() != "":
		secret = r.GetKey()
	case props.revealed:
		secret = kit.T("Not set. Any key works at this address.")
	case r.GetKeyed():
		secret = kit.T("Required, hidden")
	}
	said := strings.Join(r.GetLines(), " ")
	var notice element.Node
	if !strings.Contains(said, r.GetNotice()) {
		notice = kit.Quiet(r.GetNotice())
	}
	return stack(
		scroll(kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: state, Tone: tone},
			kit.Fact{Label: kit.T("Problem"), Value: r.GetProblem(), Tone: style.Warning},
			kit.Fact{Label: kit.T("Address for programs"), Value: r.GetBaseUrl()},
			kit.Fact{Label: kit.T("Listening address"), Value: r.GetAddress()},
			kit.Fact{Label: kit.T("Running in"), Value: runs},
			kit.Fact{Label: kit.T("Who can reach it"), Value: reach},
			kit.Fact{Label: kit.T("Current sign-in"), Value: r.GetUpstream().GetTitle()},
			kit.Fact{Label: kit.T("Access key"), Value: secret},
			kit.Fact{Label: kit.T("Key variable"), Value: r.GetKeyVariable()},
		), kit.Quiet(said), notice),
		kit.Table(kit.TableProps[*proxyv1.Offer]{
			Label: kit.T("Sign-ins it can use"), Items: r.GetOffers(), Rows: 5, Empty: kit.T("No provider has a sign-in that the proxy can use."),
			Key: func(o *proxyv1.Offer) string { return o.GetUpstream().GetName() },
			Columns: []kit.Column[*proxyv1.Offer]{
				{Title: kit.T("Sign-in"), Width: style.Fr(2), Text: func(o *proxyv1.Offer) string { return o.GetUpstream().GetTitle() }},
				{Title: kit.T("State"), Width: 14, Text: func(o *proxyv1.Offer) string {
					if o.GetReady() {
						return kit.T("Ready")
					}
					return kit.T("Not signed in")
				}, Tone: func(o *proxyv1.Offer) style.Tone {
					if o.GetReady() {
						return style.Success
					}
					return style.Neutral
				}},
				{Title: kit.T("What to do"), Width: style.Fr(4), Quiet: true, Text: func(o *proxyv1.Offer) string {
					return kit.Or(o.GetRemedy(), kit.T("Nothing, it is ready to use."))
				}},
			},
			OnOpen: func(o *proxyv1.Offer) { d.env.Show(o.GetUpstream().GetTitle(), offerDetail(o)) },
			Actions: func(o *proxyv1.Offer) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Sign in"), Key: "i", Hidden: o.GetReady(), Run: func(ctx context.Context) error { return d.connectOffer(ctx, o) }},
					{Label: kit.T("Choose the proxy's sign-in"), Key: "u", Do: func() { d.env.Open(kit.SettingsView, d.within(proxySection+".upstream")) }},
				}
			},
		}),
	)
})

// offerDetail describes a sign-in that the proxy can use.
func offerDetail(o *proxyv1.Offer) element.Node {
	u := o.GetUpstream()
	return component.Col(component.Props{Gap: 1}, component.Text(kit.Or(u.GetAbout(), u.GetTitle())), kit.Facts(
		kit.Fact{Label: kit.T("Provider"), Value: kit.Or(o.GetLabel(), u.GetProvider())},
		kit.Fact{Label: kit.T("Ready"), Value: kit.Or(yes(o.GetReady()), kit.T("No"))},
		kit.Fact{Label: kit.T("What to do"), Value: o.GetRemedy()},
		kit.Fact{Label: kit.T("Expires"), Value: when(o.GetExpires())},
		kit.Fact{Label: kit.T("Accepted paths"), Value: strings.Join(u.GetPaths(), "\n")},
		kit.Fact{Label: kit.T("Name in settings"), Value: u.GetName()},
	))
}

// connectOffer signs in to the provider for a proxy offer. If that kind of provider is not configured yet, the sign-in adds it.
func (d desk) connectOffer(ctx context.Context, o *proxyv1.Offer) error {
	listed, err := d.api().List(ctx, &providerv1.ListRequest{Profile: d.profile})
	if err != nil {
		return err
	}
	for _, p := range listed.GetProviders() {
		if strings.EqualFold(p.GetSpec(), o.GetUpstream().GetProvider()) {
			d.connectProvider(p)
			return nil
		}
	}
	d.connect(connecting{
		title:   kit.Or(o.GetLabel(), o.GetUpstream().GetTitle()),
		subject: icebath.SignInSubject{Kind: icebath.SignInProviderKind, Name: o.GetUpstream().GetProvider()},
	})
	return nil
}
