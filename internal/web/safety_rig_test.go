package web

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1/securityv1connect"
)

// safetyAreas are the settings sections the place claims.
var safetyAreas = []string{"approvals", "pause", "auxiliary.approval", "terminal", "tools.terminal", "security", "security_guidance", "osv", "proxy", "secrets"}

// safetyGuards is everything the server holds that the Safety place can change, as text: the settings of its areas, the rules and the mode, the stops,
// the stores and what was dismissed. A test compares it before and after keys that must change nothing.
func safetyGuards(r *rig, sessions ...string) string {
	r.t.Helper()
	var out []string
	say := func(name string, m proto.Message) {
		data, err := protojson.Marshal(m)
		if err != nil {
			r.t.Fatal(err)
		}
		// protojson puts spaces in at random, so that nobody depends on them.
		out = append(out, name+" "+strings.Join(strings.Fields(string(data)), ""))
	}
	for _, s := range ask(r, configv1connect.NewConfigServiceClient(r.Conn).List, &configv1.ListRequest{}).GetSettings() {
		for _, area := range safetyAreas {
			if strings.HasPrefix(s.GetKey(), area+".") {
				out = append(out, s.GetKey()+" "+s.GetValue())
				break
			}
		}
	}
	rules := approvalsv1connect.NewApprovalsServiceClient(r.Conn)
	say("rules", ask(r, rules.List, &approvalsv1.ListRequest{}))
	for _, id := range sessions {
		say("session "+id, ask(r, rules.List, &approvalsv1.ListRequest{Session: id}))
	}
	stops := ask(r, pausev1connect.NewPauseServiceClient(r.Conn).Get, &pausev1.GetRequest{})
	for _, s := range stops.GetStops() {
		say("stop", s)
	}
	for _, s := range ask(r, secretsv1connect.NewSecretServiceClient(r.Conn).Sources, &secretsv1.SourcesRequest{}).GetSources() {
		say("store "+s.GetName(), &secretsv1.Source{Enabled: s.GetEnabled(), Bindings: s.GetBindings(), TokenSet: s.GetTokenSet()})
	}
	for _, f := range ask(r, securityv1connect.NewSecurityServiceClient(r.Conn).Report, &securityv1.ReportRequest{}).GetReport().GetFindings() {
		say("finding", &securityv1.Finding{Id: f.GetId(), Dismissed: f.GetDismissed()})
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

// safetyChanged names the lines that differ.
func safetyChanged(before, after string) string {
	had := map[string]bool{}
	for _, line := range strings.Split(before, "\n") {
		had[line] = true
	}
	var out []string
	for _, line := range strings.Split(after, "\n") {
		if !had[line] {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// safetyShows is a condition on the page that shows, with $ for its element.
func safetyShows(condition string) string {
	return `(($) => !!$ && (` + condition + `))(document.querySelector('.page:not([hidden])'))`
}

// safetyAsks waits for the dialog that asks before a change, and checks that the focus is not on what confirms it.
func (r *rig) safetyAsks(title, yes string) {
	r.t.Helper()
	r.Until("the question "+title, `[...document.querySelectorAll('.dialog')].at(-1)?.querySelector('h2')?.innerText.includes(`+quoted(title)+`)`)
	r.Until("the focus in it", `document.activeElement.closest('.dialog')`)
	if now := r.Focused(); yes != "" && strings.HasPrefix(now, yes) {
		r.t.Fatalf("The focus of the question %q is on %q, which confirms it.", title, now)
	}
}

// safetyAnswer goes to a button of the open question and presses it.
func (r *rig) safetyAnswer(yes string) {
	r.t.Helper()
	r.Reach(yes)
	r.Press("Enter")
}

// safetyTab opens a tab of the page that shows, by the keyboard.
func (r *rig) safetyTab(title string) {
	r.t.Helper()
	r.Until("the tabs", safetyShows(`$.querySelector('[role=tab][tabindex="0"]')`))
	r.Eval(`document.querySelector('.page:not([hidden]) [role=tab][tabindex="0"]').focus()`, nil)
	r.Press("Home")
	for range 12 {
		if strings.HasPrefix(r.Focused(), title) {
			r.Press("Enter")
			r.Until("the tab "+title, safetyShows(`$.querySelector('[role=tab][aria-selected=true]')?.innerText.startsWith(`+quoted(title)+`)`))
			return
		}
		r.Press("ArrowRight")
	}
	r.t.Fatalf("There is no tab %q.", title)
}

// safetyPinned gives the servers of the test an administrator's settings.
func safetyPinned(t *testing.T, yaml string) {
	t.Helper()
	dir := filepath.Join(scratch(t), "managed")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ICEBATH_MANAGED_DIR", dir)
}

// safetyStill waits long enough for a change to have reached the server, then checks that none did.
func (r *rig) safetyStill(what, before string, sessions ...string) {
	r.t.Helper()
	time.Sleep(250 * time.Millisecond)
	if after := safetyGuards(r, sessions...); after != before {
		r.Shot("failed-" + strings.ReplaceAll(r.t.Name(), "/", "-"))
		r.t.Fatalf("%s changed something on the server:\n%s", what, safetyChanged(before, after))
	}
}
