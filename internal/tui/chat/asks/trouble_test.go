package asks_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// The keys of the two accounts at the test's provider.
const (
	firstKey  = "sk-test-0123456789abcdefghijklmnop" // The one harness.Model connects.
	secondKey = "sk-test-second-9876543210zyxwvutsrq"
)

// gate stands in front of a model. It refuses the accounts that are at their limit, and those whose key it does not take.
type gate struct {
	limited, refused atomic.Value // The key it says no to, empty for none.
	asked            atomic.Int64 // How often the limited account was asked.
	second           atomic.Int64 // The replies the second account got.
}

func gated(t *testing.T, model *harness.Model) *gate {
	g := &gate{}
	g.limited.Store("")
	g.refused.Store("")
	behind, err := url.Parse(strings.TrimSuffix(model.URL, "/v1"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(behind)
	proxy.FlushInterval = -1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		no := func(status int, kind, words string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"message":%q,"type":%q,"code":%q}}`, words, kind, kind)
		}
		switch {
		case r.Method == http.MethodPost && key == g.limited.Load():
			// The server tries a limit once more when it lifts soon, and only then counts the account out.
			w.Header().Set("Retry-After", "1")
			if g.asked.Add(1) > 1 {
				w.Header().Set("Retry-After", "3600")
			}
			no(http.StatusTooManyRequests, "rate_limit_exceeded", "You reached the limit of this account.")
		case r.Method == http.MethodPost && key == g.refused.Load():
			no(http.StatusUnauthorized, "invalid_api_key", "The key is not valid.")
		default:
			if r.Method == http.MethodPost && key == secondKey {
				g.second.Add(1)
			}
			proxy.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	model.URL = server.URL + "/v1"
	return g
}

// twoAccounts gives the provider of the model a second account that is ready, has the profile stay on the first, and returns the provider.
func twoAccounts(t *testing.T, conn link.Conn) string {
	t.Helper()
	providers := providerv1connect.NewProviderServiceClient(conn)
	listed, err := providers.List(background(t), &providerv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	name := listed.GetPrimaryProvider()
	if _, err := providers.Connect(background(t), &providerv1.ConnectRequest{Provider: name, Title: "Work", Fields: map[string]string{"api_key": secondKey}}); err != nil {
		t.Fatal(err)
	}
	for _, p := range listed.GetProviders() {
		if p.GetName() == name {
			if _, err := providers.UseAccount(background(t), &providerv1.UseAccountRequest{Provider: name, Account: p.GetAccounts()[0].GetName()}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return name
}

// spend has the first account reach its limit in a reply.
func (g *gate) spend(r *harness.Rig, words string) {
	r.T.Helper()
	renew(r)
	g.asked.Store(0)
	g.limited.Store(firstKey)
	send(r, words)
	// What an earlier failure said can still show until the server has the message.
	r.See("ROLE_USER: " + words)
	r.Until("the account to run out", func() bool {
		return r.Shows("reached its limit. You") && !r.Shows("A reply runs") && !r.Shows("ON ITS WAY")
	})
	ready(r)
	focused(r)
}

// rotate puts both accounts of a provider in rotation, and stays on the first.
func rotate(t *testing.T, conn link.Conn, provider string) {
	t.Helper()
	for _, account := range []string{"api-key", "work"} {
		if _, err := providerv1connect.NewProviderServiceClient(conn).SetTurns(background(t), &providerv1.SetTurnsRequest{Provider: provider, Account: account, On: true}); err != nil {
			t.Fatal(err)
		}
	}
}

// providersPage is a stand-in for the page of providers, which belongs to another place. It writes down what it was opened for.
func providersPage(led *string) []shell.Place {
	return []shell.Place{{ID: "models", Title: "Models", Letter: "m", Pages: []shell.Page{{ID: "providers", Title: "Providers",
		View: func(v shell.Visit) element.Node { *led = v.Argument; return component.Text("The page of providers") }}}}}
}

// renew has the server forget the limits it saw, since it sends nothing to an account that is at its limit.
func renew(r *harness.Rig) {
	r.T.Helper()
	providers := providerv1connect.NewProviderServiceClient(r.Conn)
	listed, err := providers.List(background(r.T), &providerv1.ListRequest{})
	if err == nil {
		_, err = providers.Reset(background(r.T), &providerv1.ResetRequest{Provider: listed.GetPrimaryProvider()})
	}
	if err != nil {
		r.T.Fatal(err)
	}
}

// choose presses the key of a remedy, which stands in front of it in a list and behind it in a row of buttons.
func choose(r *harness.Rig, label string) {
	r.T.Helper()
	for _, form := range []string{`(?m)^\W*Alt (\d)\s+` + label, label + `[^\n]*? Alt (\d)`} {
		if key := regexp.MustCompile(form).FindStringSubmatch(r.Text()); key != nil {
			r.Keys("alt+" + key[1])
			return
		}
	}
	r.T.Fatalf("Nothing offers %q.\n%s", label, r.Text())
}

// TestAccountRanOut tries everything the server offers for an account that reached its limit, here and in another conversation. The
// profile is as it comes, without a time zone of its own.
func TestAccountRanOut(t *testing.T) {
	model := harness.NewModel(t)
	g := gated(t, model)
	provider := ""
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		provider = twoAccounts(t, conn)
	}})
	policy := func() string {
		listed, err := providerv1connect.NewProviderServiceClient(r.Conn).List(background(t), &providerv1.ListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range listed.GetProviders() {
			if p.GetName() == provider {
				return p.GetOnExhausted()
			}
		}
		return ""
	}
	// waits reads the file in which the server keeps the messages that go out again by themselves.
	waits := func() bool {
		text, _ := os.ReadFile(filepath.Join(r.Dir, "profiles", "default", "account-waits.json"))
		return strings.Contains(string(text), provider)
	}

	g.spend(r, "first")
	look(r, "exhausted")
	choose(r, "Wait until")
	r.See("goes out again at")
	ready(r)
	look(r, "exhausted-waits")
	if !waits() {
		t.Fatal("The server waits for nothing.")
	}
	id := shown.ID
	afresh(r)
	r.Act(func() { shown.Open("", id) })
	r.See("goes out again at") // It still does when the person comes back.
	ready(r)
	choose(r, "Do not wait")
	r.Gone("goes out again at")
	r.Until("the server to stop waiting", func() bool { return !waits() })
	focused(r)

	g.spend(r, "once more")
	choose(r, "Retry now")       // Too early.
	r.See("Send it again Alt 2") // The server fails the reply at once, and offers what fits that.
	r.Gone("A reply runs")
	ready(r)
	look(r, "exhausted-early")
	g.limited.Store("")
	renew(r)
	r.Keys("alt+2")
	r.See("Understood.")
	r.Gone("reached its limit. You")
	if g.second.Load() != 0 {
		t.Fatal("The other account answered.")
	}
	focused(r)

	g.spend(r, "second")
	r.Keys("alt+0")
	r.Gone("reached its limit. You") // Dismissed. The next failure shows again.

	// A conversation with a message in its queue waits for the person. What helps can be done from another one.
	afresh(r)
	renew(r)
	g.asked.Store(0)
	g.limited.Store(firstKey)
	send(r, "third")
	r.See("A reply runs")
	send(r, "/queue later")
	r.See("reached its limit. You")
	r.Gone("A reply runs")
	afresh(r)
	r.See("1 waiting for you")
	look(r, "exhausted-elsewhere")
	ready(r)
	r.Keys("alt+1")
	if g.second.Load() != 0 {
		t.Fatal("A number answered for another conversation.")
	}
	r.Keys("alt+g")
	r.See("Open the conversation")
	ready(r)
	choose(r, "Wait until")
	r.See("goes out again at")
	r.Until("the server to wait", waits)
	ready(r)
	look(r, "exhausted-other")
	choose(r, "Switch to Work")
	r.Until("the other account to answer both", func() bool { return g.second.Load() >= 2 })
	r.Gone("1 waiting for you")
	focused(r)
	if got := policy(); got != "fail" {
		t.Fatal("The provider does ", got)
	}

	// Accounts in rotation offer to move on by themselves, for one conversation and for the profile.
	rotate(t, r.Conn, provider)
	before := g.second.Load()
	g.spend(r, "fourth")
	look(r, "exhausted-rotation")
	choose(r, "Rotate for this session")
	r.Until("the other account to answer", func() bool { return g.second.Load() > before })
	r.Gone("reached its limit. You")
	if got := policy(); got != "fail" {
		t.Fatal("The provider does ", got)
	}
	afresh(r)
	g.spend(r, "fifth")
	choose(r, "Always rotate accounts")
	r.Until("the provider to rotate", func() bool { return policy() == "rotate" })
}

// TestAccountAdded adds an account in place while the one in use is at its limit. The server then holds setup for due and goes on doing so
// once the limit is over, while the conversation says that a model is ready. A message that setup kept goes out then, once, and so does the
// first message of the next conversation.
func TestAccountAdded(t *testing.T) {
	model := harness.NewModel(t)
	g := gated(t, model)
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { twoAccounts(t, conn) }})
	accounts := func() int {
		listed, err := providerv1connect.NewProviderServiceClient(r.Conn).List(background(t), &providerv1.ListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return len(listed.GetProviders()[0].GetAccounts())
	}
	g.spend(r, "one")
	choose(r, "Add an account") // It signs in to the provider in place.
	r.See("Paste a key from")
	look(r, "add-account")
	r.Keys("enter")
	r.See("Name for the new account")
	r.Type("Third")
	r.Keys("enter")
	r.Gone("Name for the new account")
	r.Until("the question for the key", func() bool { return strings.HasPrefix(r.Focus(), "textbox") && r.Focus() != "textbox Message" })
	r.Type("sk-test-third-5555555555555555555555")
	if r.Shows("sk-test-third") {
		t.Fatal("The key shows.\n", r.Text())
	}
	look(r, "add-account-key")
	r.Keys("enter")
	r.See("Send it again")
	focused(r)
	if n := accounts(); n != 3 {
		t.Fatalf("The provider has %d accounts.", n)
	}
	ready := func() bool { knobs, _ := shown.Knobs.Value(); return knobs.GetReady() }
	times := func(words string) (n int) {
		for _, asked := range model.Asked() {
			if strings.Contains(asked, words) {
				n++
			}
		}
		return n
	}

	// While nothing can answer, setup keeps the first message of a new conversation.
	afresh(r)
	r.Until("setup and the conversation to have no model", func() bool { return shown.First.Due && !shown.First.Ready && !ready() })
	send(r, "kept for later")
	r.Until("setup to keep the message", func() bool { return shown.First.Held == "kept for later" })
	r.Advance(time.Second)
	if times("kept for later") != 0 || shown.ID != "" {
		t.Fatal("A message went out while nothing could answer it.")
	}
	g.limited.Store("")
	renew(r)
	for end := time.Now().Add(15 * time.Second); shown.First.Held != "" && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		r.Advance(50 * time.Millisecond)
	}
	if shown.First.Held != "" {
		chat, _ := agentv1connect.NewAgentServiceClient(r.Conn).Chat(background(t), &agentv1.ChatRequest{})
		state, _ := setupv1connect.NewSetupServiceClient(r.Conn).State(background(t), &setupv1.StateRequest{})
		t.Fatalf("The message is still kept. The window has ready %v, the conversation says %v and setup says %v.", ready(), chat.GetReady(), state)
	}
	r.See("ROLE_USER: kept for later")
	over(r, "Understood.")
	r.Advance(2 * time.Second)
	if n := times("kept for later"); n != 1 || shown.First.Held != "" {
		t.Fatalf("The message went out %d times, and setup keeps %q.", n, shown.First.Held)
	}

	// A new message goes out at once.
	afresh(r)
	r.Until("the conversation to have a model", ready)
	send(r, "the first message")
	r.See("ROLE_USER: the first message")
	over(r, "Understood.")
	if n := times("the first message"); n != 1 {
		t.Fatalf("The message went out %d times.", n)
	}
}

// TestFailures has replies fail in other ways, and follows the remedies that are commands or lead to a page.
func TestFailures(t *testing.T) {
	model := harness.NewModel(t)
	g := gated(t, model)
	model.On("BREAK", harness.Say{Fail: 400})
	led := ""
	r := start(t, model, harness.Options{Size: harness.Small, Places: providersPage(&led)})
	send(r, "BREAK it")
	r.See("✕")
	r.Gone("A reply runs")
	ready(r)
	focused(r)
	look(r, "failure")
	model.On("BREAK", harness.Say{Text: "It works again."})
	r.Type("my draft")
	r.Keys("enter") // Enter sends the draft and picks no remedy.
	r.See("ROLE_USER: my draft")
	over(r, "Understood.")
	r.Gone("Dismiss")
	if r.Shows("It works again.") {
		t.Fatal("Enter tried the failed message again.")
	}

	g.refused.Store(firstKey)
	send(r, "hello again")
	r.See("Dismiss")
	r.Gone("A reply runs")
	ready(r)
	look(r, "refused")
	choose(r, "Change the key") // The command it stands for opens the page of the provider.
	r.See("The page of providers")
	if !strings.HasPrefix(led, "local") {
		t.Fatalf("The page was opened for %q.", led)
	}
}
