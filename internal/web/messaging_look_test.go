package web

import (
	"strings"
	"testing"

	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1/botsv1connect"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
)

// TestMessagingLook draws every page of the place with something in it in the dark, in the light and on a phone, and looks for text that is hard to
// read, controls without a name or out of the keyboard's reach, and anything wider than the window. The pictures are for a person to compare.
func TestMessagingLook(t *testing.T) {
	pages := []struct{ name, path, ready string }{
		{"apps", "chat-apps", msgDetail + `?.querySelector('h2')`},
		{"app-setup", "chat-apps/telegram?tab=setup", msgDetail + `?.querySelectorAll('.do li').length > 1 && ` + msgDetail + `.querySelector('.stepped input[type=password]')`},
		{"app-chats", "chat-apps/irc?tab=chats", msgDetail + `?.querySelector('table')`},
		{"app-send", "chat-apps/irc?tab=send", msgDetail + `?.querySelector('textarea')`},
		{"app-settings", "chat-apps/irc?tab=settings", msgDetail + `?.querySelectorAll('.set').length > 10`},
		{"apps-settings", "chat-apps?view=settings", `document.querySelectorAll('.page:not([hidden]) .set').length > 10`},
		{"people", "people", `document.querySelector('.page:not([hidden]) section.ask')`},
		{"people-allowed", "people?tab=allowed", `document.querySelector('.page:not([hidden]) table')`},
		{"people-shared", "people?tab=linked", `document.querySelector('.page:not([hidden]) .tabbody .empty')`},
		{"people-settings", "people?tab=settings", `document.querySelectorAll('.page:not([hidden]) .set').length > 5`},
		{"bots", "bots/reviewer", msgDetail + `?.querySelector('.composer')`},
		{"bots-apps", "bots?view=apps", `document.querySelector('.page:not([hidden]) table[aria-label="Bots in chat apps"] tr[data-row]')`},
		{"peers", "peers/studio", `/answers|does not answer/.test(` + msgDetail + `?.querySelector('.dh .st')?.innerText)`},
		{"peers-work", "peers/studio?tab=work", msgDetail + `?.querySelector('textarea')`},
		{"rooms", "rooms", msgDetail + `?.querySelector('.composer')`},
		{"rooms-members", "rooms?tab=members", msgDetail + `?.querySelector('.line')`},
		{"rooms-purpose", "rooms?tab=purpose", msgDetail + `?.querySelector('textarea')`},
		{"rooms-sharing", "rooms?tab=sharing", msgDetail + `?.querySelector('.line')`},
	}
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			m, n := newModel(t), msgIRC(t)
			m.On("split the gateway", say{Text: "Yes, but keep the retry queue in one place.\n\n- One owner for each connection\n- `Fix` stays where the state is"})
			as.Path = "chat-apps"
			as.Prepare = func(r *rig) {
				m.Connect(t, r.Conn)
				msgProfiles(r, "reviewer", "builder")
				n.connect(r)
				ask(r, botsv1connect.NewBotsServiceClient(r.Conn).Add, &botsv1.AddRequest{Name: "reviewer"})
				client := roomsv1connect.NewRoomsServiceClient(r.Conn)
				made := ask(r, client.Create, &roomsv1.CreateRequest{Name: "Architecture review", Members: []*roomsv1.Member{{Profile: "default"}, {Profile: "reviewer"}, {Profile: "builder"}}})
				ask(r, client.Send, &roomsv1.SendRequest{Room: made.GetRoom().GetId(), Text: "Should we split the gateway?"})
			}
			r := open(t, as.options)
			r.Allow("503")
			other := r.msgSecond(t)
			msgPairUp(r, other, "studio")
			r.Until("the pages", msgDetail+`?.querySelector('h2')`)
			r.Press("Escape")
			r.Eventually("a connected app", func() bool { return msgApp(r, "irc").GetAccount() != "" || msgApp(r, "irc").GetState() == 4 })
			n.Write("alice", "Hello?")
			r.Eventually("a request", func() bool { return len(msgPeople(r).GetPending()) == 1 })
			for _, page := range pages {
				r.Visit(page.path)
				r.Until(page.name, page.ready+` && !document.querySelector('.page:not([hidden]) .skel')`)
				r.Shot("look-" + as.name + "-" + page.name)
				var wrong, far []string
				r.Eval(faults, &wrong)
				r.Eval(unreached, &far)
				if len(wrong) > 0 {
					t.Errorf("%s:\n  %s", page.name, strings.Join(wrong, "\n  "))
				}
				if len(far) > 0 {
					t.Errorf("%s: the keyboard does not reach\n  %s", page.name, strings.Join(far, "\n  "))
				}
			}
		})
	}
}

// TestMessagingBothBrowsers calls every service of the place from a browser the terminal opened and from one that signed in with the password: the
// server gives both the same, reads and writes alike, so no page here has to send anybody to the terminal.
func TestMessagingBothBrowsers(t *testing.T) {
	r := open(t, options{Path: "peers"})
	r.Allow("")
	r.See("No other icebath yet")
	turnOn(r)
	owner := newTab(t)
	owner.Allow("")
	owner.Size(1440, 900)
	owner.Go("http://" + r.Address + "/webapp/peers")
	owner.Until("the door", `document.activeElement?.id === 'door-password'`)
	owner.Type(password(r))
	owner.Press("Enter")
	owner.See("No other icebath yet")
	// Every unary method with a request that names nothing: it passes the guard and the check of where the caller is, and then ends at the first field that
	// is missing. The ones that would act without a name are given one that does not exist.
	const sweep = `(async () => {
		const { send } = await import('/webapp/js/link/call.js'), out = {}
		const named = { Clear: { platform: 'nothing' }, RequestLink: { platform: 'nothing' } }
		for (const [file, name] of [['setup', 'ChatAppsService'], ['gateway', 'GatewayService'], ['gateway_access', 'AccessService'], ['plugins_messaging', 'MessagingService'], ['plugins_rooms', 'RoomsService'], ['plugins_bots', 'BotsService'], ['plugins_connector', 'ConnectorService'], ['peers', 'PeersService']]) {
			const service = (await import('/webapp/js/gen/' + file + '.js'))[name]
			for (const method of Object.keys(service)) {
				const call = service[method]?.(named[method] ?? {})
				if (call?.method?.shape !== 'unary') continue
				try { await send(call, {}); out[name + '/' + method] = 'ok' } catch (e) { out[name + '/' + method] = e.code }
			}
		}
		return out
	})()`
	sweepOf := func(p *tab) map[string]string {
		t.Helper()
		p.Eval(`void `+sweep+`.then(out => { window.swept = out }, e => { window.swept = { failed: String(e.stack ?? e) } })`, nil)
		p.Within(4*patience, "the sweep", "window.swept")
		var out map[string]string
		p.Eval("window.swept", &out)
		return out
	}
	byLink, byPassword := sweepOf(r.tab), sweepOf(owner)
	if len(byLink) < 60 || len(byLink) != len(byPassword) {
		t.Fatalf("The sweep reached %d methods with a link and %d with the password: %v", len(byLink), len(byPassword), byLink)
	}
	for method, link := range byLink {
		t.Logf("%s\t%s\t%s", method, link, byPassword[method])
		if link != byPassword[method] {
			t.Errorf("%s answers a link browser %q and a password browser %q.", method, link, byPassword[method])
		}
		if link == "permission_denied" {
			t.Errorf("%s is refused to both browsers.", method)
		}
	}
}
