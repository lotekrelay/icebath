package views

import (
	"cmp"
	"context"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	proxyv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/proxy/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/proxy/v1/proxyv1connect"
)

// providersProxySection is the settings section of the sign-in proxy.
const providersProxySection = "signin_proxy"

// providersAutomatic is the upstream that forwards with the first provider sign-in that is ready.
const providersAutomatic = "auto"

// providersProxy shows the profile's sign-in proxy, which forwards the requests other apps send to a local address with one of the
// profile's provider sign-ins, and turns it on or off and chooses the sign-in it uses.
var providersProxy = m.Component(func(c *m.Ctx, s providersShared) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	// Refresh proxy status when provider readiness changes or providers are reloaded.
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*proxyv1.StatusResponse, error) {
		return proxyv1connect.NewSignInProxyServiceClient(conn).Status(ctx, &proxyv1.StatusRequest{Profile: s.profile})
	}, []string{"readiness"}, s.profile)
	lastRev := m.UseRef(c, s.rev)
	m.UseEffect(c, func() m.Cleanup {
		if lastRev.Current != s.rev {
			lastRev.Current = s.rev
			status.Reload()
		}
		return nil
	}, s.rev)
	held := status.Value
	chosen := held.GetUpstream().GetName()

	change := func(fn func(ctx context.Context, service proxyv1connect.SignInProxyServiceClient) (*proxyv1.ChangeResponse, error)) {
		run.Do(w.T("Sign-in proxy"), func(ctx context.Context, conn core.Conn) error {
			answer, err := fn(ctx, proxyv1connect.NewSignInProxyServiceClient(conn))
			if err == nil {
				providersTell(app, answer.GetLines()...)
			}
			return err
		}, status.Reload)
	}
	start := func(upstream string, title string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{
				Title: w.T("Turn the sign-in proxy on?"), Detail: title, Action: w.T("Turn on"), Close: close,
				About: cmp.Or(held.GetNotice(), w.T("Apps that reach the proxy use your provider sign-in.")),
				Run: func(context.Context) error {
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*proxyv1.ChangeResponse, error) {
						return proxyv1connect.NewSignInProxyServiceClient(conn).Start(ctx, &proxyv1.StartRequest{Profile: s.profile, Upstream: upstream,
							Consented: true})
					})
					if err == nil {
						providersTell(app, answer.GetLines()...)
						status.Reload()
					}
					return err
				},
			})
		})
	}
	choose := func(upstream string) {
		change(func(ctx context.Context, service proxyv1connect.SignInProxyServiceClient) (*proxyv1.ChangeResponse, error) {
			return service.Choose(ctx, &proxyv1.ChooseRequest{Profile: s.profile, Upstream: upstream})
		})
	}
	copyKey := func() {
		run.Do(w.T("Sign-in proxy"), func(ctx context.Context, conn core.Conn) error {
			answer, err := proxyv1connect.NewSignInProxyServiceClient(conn).Status(ctx, &proxyv1.StatusRequest{Profile: s.profile, Reveal: true})
			if err == nil {
				providersCopied(app, clip, w, w.T("access key"), answer.GetKey())
			}
			return err
		})
	}

	note := w.T("Proxy off")
	switch {
	case held.GetEnabled() && held.GetListening():
		note = w.T("Proxy on at %s", held.GetBaseUrl())
	case held.GetEnabled():
		note = w.T("Proxy on, not listening yet")
	}
	lines := held.GetLines()
	if !status.Ready {
		note = ""
	}
	toggle := kit.Action{Key: "space", Title: w.T("turn on"), Run: func() { start("", "") }}
	if held.GetEnabled() {
		toggle = kit.Action{Key: "space", Title: w.T("turn off"), Run: func() {
			change(func(ctx context.Context, service proxyv1connect.SignInProxyServiceClient) (*proxyv1.ChangeResponse, error) {
				return service.Stop(ctx, &proxyv1.StopRequest{Profile: s.profile})
			})
		}}
	}
	toggle.Off = off(!status.Ready, w.T("The sign-in proxy is still being read."))
	page := s.page
	page.Busy = run.Busy || (status.Loading && status.Ready)
	page.Note = strings.TrimSpace(page.Note + "  " + note)
	page.Actions = []kit.Action{
		toggle,
		{Title: w.T("choose automatically"), Run: func() { choose(providersAutomatic) },
			Off: off(!status.Ready || len(held.GetOffers()) == 0, w.T("No provider sign-in can be forwarded yet."))},
		{Key: "c", Title: w.T("copy address"), Run: func() { providersCopied(app, clip, w, w.T("proxy address"), held.GetBaseUrl()) },
			Off: off(held.GetBaseUrl() == "", w.T("The sign-in proxy has no address yet."))},
		{Key: "K", Title: w.T("copy access key"), Quiet: true, Run: copyKey,
			Off: off(!held.GetKeyed(), w.T("The sign-in proxy listens only on this host, so it does not require an access key."))},
		{Key: "R", Title: w.T("refresh"), Quiet: true, Run: status.Reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(providersProxySection) }},
	}
	// proxyFacts are the facts about the proxy itself, which every sign-in's detail shows under its own.
	proxyFacts := func() []kit.Fact {
		listens := ""
		if held.GetListening() {
			listens = held.GetAddress()
			if !held.GetHere() {
				listens = w.T("%s, held by another icebath process", listens)
			}
		}
		reach := w.T("Apps on any host that can reach it, with the access key")
		if held.GetLocal() {
			reach = w.T("Only apps on this host")
		}
		key := ""
		if held.GetKeyed() {
			key = held.GetKeyVariable()
		}
		return []kit.Fact{
			{Name: w.T("Problem"), Value: held.GetProblem(), Tone: core.ToneError},
			{Name: w.T("Address for apps"), Value: held.GetBaseUrl(), Code: true},
			{Name: w.T("Listens at"), Value: listens, Code: true},
			{Name: w.T("Reached by"), Value: reach},
			{Name: w.T("Access key"), Value: key, Code: true},
			{Name: w.T("Forwards with"), Value: kit.OneLine(held.GetUpstream().GetTitle())},
		}
	}
	return kit.Browse(kit.BrowseProps[*proxyv1.Offer]{
		Page: page, ID: "proxy", Items: held.GetOffers(), Choose: cmp.Or(s.choice.proxy, chosen),
		Chosen: func(offer *proxyv1.Offer) { s.chosen(providersTabProxy, offer.GetUpstream().GetName()) },
		Empty: kit.EmptyProps{Loading: !status.Ready && status.Problem == "", Problem: status.Problem, Title: w.T("Nothing to forward yet"),
			About: cmp.Or(strings.Join(lines, " "),
				w.T("The sign-in proxy lets other apps on this host use one of this profile's provider sign-ins. Sign in to a supported provider first."))},
		Row: func(offer *proxyv1.Offer) kit.Row {
			upstream := offer.GetUpstream()
			row := kit.Row{Key: upstream.GetName(), Title: kit.OneLine(cmp.Or(upstream.GetTitle(), upstream.GetName())), Tone: core.ToneGood,
				Note: kit.OneLine(offer.GetLabel()), Find: upstream.GetName() + " " + upstream.GetProvider()}
			if !offer.GetReady() {
				row.Tone, row.Note = core.ToneWarn, kit.OneLine(cmp.Or(offer.GetRemedy(), offer.GetLabel()))
			}
			switch {
			case upstream.GetName() == chosen && held.GetEnabled():
				row.Badge = w.T("in use")
			case upstream.GetName() == chosen:
				row.Badge = w.T("chosen")
			}
			return row
		},
		Detail: func(offer *proxyv1.Offer) m.Node {
			upstream := offer.GetUpstream()
			// A sign-in that is not ready shows its remedy once instead of the button that would use it.
			signIn, tone := w.T("Ready"), core.ToneGood
			if !offer.GetReady() {
				signIn, tone = w.T("Not ready"), core.ToneWarn
			}
			facts := []kit.Fact{
				{Name: w.T("Sign-in"), Value: signIn, Tone: tone},
				{Name: w.T("Provider"), Value: offer.GetLabel()},
				{Name: w.T("Token runs out"), Value: providersAt(w, providersTime(offer.GetExpires()))},
				{Name: w.T("Forwards"), Value: strings.Join(upstream.GetPaths(), ", "), Code: true},
				{Name: w.T("Name"), Value: upstream.GetName(), Code: true},
			}
			proxy := proxyFacts()
			width := kit.FactsWidth(facts, proxy)
			return providersColumn(
				kit.Heading(th, kit.OneLine(cmp.Or(upstream.GetTitle(), upstream.GetName())), upstream.GetAbout()),
				kit.FactsWide(facts, width),
				kit.Part(th, w.T("Sign-in proxy"), kit.Items(th, core.ToneInfo, lines...), kit.FactsWide(proxy, width)),
			)
		},
		Actions: func(offer *proxyv1.Offer) []kit.Action {
			name := offer.GetUpstream().GetName()
			title := kit.OneLine(cmp.Or(offer.GetUpstream().GetTitle(), name))
			// A sign-in that is not ready cannot forward anything, so it says what it lacks.
			unready := off(!offer.GetReady(), kit.OneLine(cmp.Or(offer.GetRemedy(), w.T("It is not signed in."))))
			if !held.GetEnabled() {
				return []kit.Action{{Key: "enter", Title: w.T("turn on with this"), Main: true, Off: unready, Run: func() { start(name, title) }}}
			}
			return []kit.Action{{Key: "enter", Title: w.T("forward with this"), Main: true, Run: func() { choose(name) },
				Off: cmp.Or(unready, off(name == chosen, w.T("The proxy forwards with this sign-in already.")))}}
		},
	})
})
