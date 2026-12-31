package web

import (
	"strings"
	"testing"

	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1/vaultv1connect"
)

// outsideLooked are the pages TestToolboxOutsideLook goes over, with what shows once each is ready.
var outsideLooked = []struct{ name, path, ready string }{
	{"browser", "browser", `shownAll('.srv').length > 2`},
	{"browser-own", "browser?tab=own", `shownAll('.o-parts .label').length > 1`},
	{"browser-autofill", "browser?tab=autofill", `shownAll('.d .grid tbody tr[data-row]').length > 3`},
	{"browser-settings", "browser?tab=settings", `shownAll('.set').length > 5`},
	{"desktop", "desktop", `shown('.o-desk .facts')`},
	{"desktop-computer", "desktop?tab=computer", `shownAll('.o-parts .label').length > 2`},
	{"web", "web", `shown('.o-plan, .d .fields')`},
	{"images", "images", `shown('.d .dh')`},
	{"images-draw", "images?tab=draw", `shown('.form')`},
	{"meetings", "meetings", `shown('.d .facts')`},
	{"meetings-teams", "meetings?tab=teams", `shown('.d .kv')`},
	{"spotify", "spotify", `shownAll('.o-parts .label').length > 1`},
	{"pets", "extensions?tab=pets", `shown('.o-petsbox .empty')`},
}

// TestToolboxOutsideLook draws every page in the dark, in the light and on a phone, and looks for what is wrong with each.
func TestToolboxOutsideLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			as.Path = "browser"
			as.Prepare = func(r *rig) {
				vault := vaultv1connect.NewVaultServiceClient(r.Conn)
				ask(r, vault.Add, &vaultv1.AddRequest{Kind: "login", Label: "Work account", Origin: "https://git.example.com", Values: map[string]string{"identifier_type": "email", "identifier": "sam@example.com", "password": "never-shown-1"}})
				ask(r, vault.Add, &vaultv1.AddRequest{Kind: "address", Label: "Home", Origin: "https://shop.example.com", Values: map[string]string{"address_line1": "1 Main St", "city": "Springfield", "postal_code": "12345", "country": "US"}})
			}
			r := open(t, as.options)
			r.Press("Escape")
			for _, page := range outsideLooked {
				r.Visit(page.path)
				r.Until(page.name, page.ready+` && `+outsideReady)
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

// TestToolboxOutsideSettings holds the Settings tab of each page to the sections the page claims. It fails until the shared form leaves out what
// another page claims.
func TestToolboxOutsideSettings(t *testing.T) {
	r := open(t, options{Path: "browser"})
	r.Press("Escape")
	for page, prefixes := range map[string][]string{
		"browser": {"browser.", "vault.", "auxiliary.camofox_vision."}, "desktop": {"bot_desktop.", "tools.computer_use."}, "web": {"web.", "tools.web.", "tools.x_search."}, "images": {"image_gen.", "video_gen."},
		"meetings": {"meet.", "teams_pipeline.", "msgraph.", "auxiliary.meeting_summary.", "auxiliary.teams_meeting_summary."}, "spotify": {"tools.spotify."},
	} {
		r.Visit(page + "?tab=settings")
		r.Until(page, `location.pathname === '/webapp/`+page+`' && shown('.setform .set') && `+outsideReady)
		var keys []string
		r.Eval(`shownAll('.setform .set').map(s => s.dataset.key)`, &keys)
		for _, key := range keys {
			ours := false
			for _, prefix := range prefixes {
				ours = ours || strings.HasPrefix(key, prefix)
			}
			if !ours {
				t.Errorf("%s shows %s, which it does not claim.", page, key)
			}
		}
	}
}
