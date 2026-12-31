package knobs_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"testing"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// priced has the scripted model list its models with prices, one of them on its way out, which the server warns about.
func priced(t *testing.T, model *harness.Model) {
	at, err := url.Parse(strings.TrimSuffix(model.URL, "/v1"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(at)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			proxy.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"object":"list","data":[{"id":"model-a","object":"model","context_length":200000,"pricing":{"prompt":"0.000003","completion":"0.000015"}},
			{"id":"maker/model-old","name":"Old Model","object":"model","status":"deprecated","context_length":1000000,"pricing":{"prompt":"0.00001","completion":"0.00004"}},
			{"id":"maker/model-cheap","name":"Cheap Model","object":"model","context_length":32000,"pricing":{"prompt":"0.0000001","completion":"0.0000002"}}]}`)
	}))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	model.URL = server.URL + "/v1"
}

func TestGuardedModel(t *testing.T) {
	model := harness.NewModel(t)
	priced(t, model)
	r := start(t, model, harness.Options{})
	r.See("model-a")
	r.Keys("alt+m")
	r.See("model-old")
	shot(r, "model-prices")
	r.Type("old model")
	r.Keys("enter")
	r.See("Use it and stop asking")
	shot(r, "model-warning")
	if at := r.Focus(); at != "button Pick another model" {
		t.Fatalf("The safe answer should have the focus, not %s.", at)
	}
	r.Keys("enter")
	r.See("Type to filter")
	if n := len(sessions(t, r)); n != 0 {
		t.Fatalf("Looking at a warning made %d sessions.", n)
	}
	r.Type("old model")
	r.Keys("enter")
	r.See("Use it and stop asking")
	r.TabTo("button", "Use it")
	r.Keys("enter")
	settled(r)
	r.Until("the old model", func() bool { return holds(t, r, session(t, r)).GetModel() == "maker/model-old" })
	r.See("maker/model-old")

	// The server no longer asks about a model the person allowed for good.
	r.Keys("alt+m")
	r.Type("default")
	r.Keys("enter")
	settled(r)
	r.Until("the default", func() bool { return !holds(t, r, session(t, r)).GetOwnModel() })
	r.Keys("alt+m")
	r.Type("old model")
	r.Keys("enter")
	r.See("Use it and stop asking")
	r.TabTo("button", "Use it and stop asking")
	r.Keys("enter")
	settled(r)
	r.Until("the model allowed for good", func() bool { return strings.Contains(setting(t, r, "models.guards.accepted"), "maker/model-old") })

	r.Keys("alt+m", "tab", "right", "shift+tab")
	r.Type("cheap")
	r.Keys("enter")
	settled(r)
	r.Until("a model for one reply", func() bool { return holds(t, r, session(t, r)).GetModelOnce() == "maker/model-cheap" })
	r.See("next reply only")
	shot(r, "line-once")

	r.Keys("alt+m", "tab", "right", "right", "shift+tab")
	r.Type("cheap")
	r.Keys("enter")
	settled(r)
	r.Until("the profile's model", func() bool {
		listed, err := providerv1connect.NewProviderServiceClient(r.Conn).List(background(t), &providerv1.ListRequest{})
		return err == nil && listed.GetPrimaryModel() == "maker/model-cheap"
	})
}

func sessions(t *testing.T, r *harness.Rig) []*sessionsv1.Session {
	t.Helper()
	listed, err := sessionsv1connect.NewSessionServiceClient(r.Conn).List(background(t), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeEmpty: true}})
	if err != nil {
		t.Fatal(err)
	}
	return listed.GetSessions()
}

// secondAccount gives the provider of the model an account called Work beside the first.
func secondAccount(t *testing.T) func(string, link.Conn) {
	return func(_ string, conn link.Conn) {
		providers := providerv1connect.NewProviderServiceClient(conn)
		listed, err := providers.List(background(t), &providerv1.ListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := providers.Connect(background(t), &providerv1.ConnectRequest{Provider: listed.GetPrimaryProvider(), Title: "Work",
			Fields: map[string]string{"api_key": "sk-test-zyxwvutsrqponmlkjihgfedcba"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAccounts(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{Prepare: secondAccount(t)})
	r.See("model-a")
	shot(r, "line-accounts")
	choose(r, "account", "work")
	settled(r)
	id := session(t, r)
	r.Until("the account", func() bool { return holds(t, r, id).GetAccountTitle() == "Work" && holds(t, r, id).GetAccount() != "" })
	r.See("Work")
	r.Keys("alt+o")
	r.Type("account limit")
	r.Keys("enter")
	r.See("Type to filter")
	r.See("Switch")
	shot(r, "account-limit")
	r.Type("switch")
	r.Keys("enter")
	settled(r)
	r.Until("the limit", func() bool { return strings.Contains(policy(t, r, id), `on_exhausted":"rotate"`) })
	choose(r, "account", "rotation")
	settled(r)
	r.Until("the rotation", func() bool { return holds(t, r, id).GetAccount() == "@rotate" })
	choose(r, "account", "default")
	settled(r)
	r.Until("the provider's choice", func() bool { return holds(t, r, id).GetAccount() == "" })
}

// TestFastWindow has automatic speed open its window with a message. The picker says until when it is fast.
func TestFastWindow(t *testing.T) {
	model := harness.NewModel(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	model.On("be quick", harness.Say{Text: "Done.", Until: hold})
	r := start(t, model, harness.Options{})
	r.See("model-a")
	r.Keys("alt+s")
	r.See("Type to filter")
	r.Type("automatic")
	r.Keys("enter")
	settled(r)
	id := session(t, r)
	r.Until("the speed", func() bool { return holds(t, r, id).GetSpeed() == "auto" })
	r.Keys("alt+s")
	r.See("It answers at normal speed outside")
	r.Keys("esc")
	settled(r)
	r.Type("be quick")
	r.Keys("enter")
	r.See("Esc stops the reply")
	r.Until("the window on the server", func() bool { return holds(t, r, id).GetFastUntil() != nil })
	r.Keys("alt+s")
	r.See("It answers fast until")
	shot(r, "speed-window")
}

// TestConnect takes the way to a provider from the picker: the window's sheet while none is ready, and the page of providers after that.
func TestConnect(t *testing.T) {
	connect := func(r *harness.Rig) {
		t.Helper()
		r.Keys("alt+m")
		r.See("Type to filter")
		r.TabTo("button", "Connect a provider")
		r.Keys("enter")
		r.Gone("Type to filter")
	}
	t.Run("none", func(t *testing.T) {
		r := start(t, nil, harness.Options{Size: harness.Small})
		r.See("Pick a model")
		shot(r, "line-unready")
		rows(t, r, "unready", "Pick a model")
		r.Resize(harness.Small)
		r.Keys("alt+m")
		r.See("No connected provider lists a model")
		shot(r, "model-none")
		r.Keys("esc")
		r.Gone("Type to filter")
		connect(r)
		r.Until("the sheet of the window", func() bool { return len(r.Find(utility.Query{Role: "dialog"})) == 1 })
		r.Gone("Loading")
		shot(r, "connect")
		if r.Shows("The page of providers") {
			t.Fatal("The page of providers opened though none is ready.")
		}
	})
	t.Run("one", func(t *testing.T) {
		r := start(t, harness.NewModel(t), harness.Options{})
		r.See("model-a")
		connect(r)
		r.See("The page of providers")
	})
}

// rows looks at the row in every width. It is one row of whole words that starts with first and holds each of wants.
func rows(t *testing.T, r *harness.Rig, state, first string, wants ...string) {
	t.Helper()
	for _, w := range []int{46, 80, 104, 144, 200} {
		r.Resize(style.Size{W: w, H: 24})
		row := ""
		r.Until(fmt.Sprintf("the row of %s at %d columns", state, w), func() bool {
			lines := strings.Split(strings.TrimRight(r.Text(), "\n"), "\n")
			row = strings.TrimSpace(lines[len(lines)-1])
			return strings.HasPrefix(row, first) && !slices.ContainsFunc(wants, func(want string) bool { return !strings.Contains(row, want) })
		})
		if strings.Contains(row, "…") || strings.Contains(row, "...") {
			t.Errorf("At %d columns the row of %s is cut: %s", w, state, row)
		}
		t.Logf("%s %d: %s", state, w, row)
		r.Shot(fmt.Sprintf("row-%s-%d", state, w))
	}
}

// TestLine looks at the row in every width and state, and holds it to one row of whole words.
func TestLine(t *testing.T) {
	model := harness.NewModel(t)
	priced(t, model)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	model.On("wait for me", harness.Say{Text: "Done.", Until: hold})
	r := start(t, model, harness.Options{})
	r.See("Ask before commands")
	rows(t, r, "new", "model-a")
	r.Type("hello")
	r.Keys("enter")
	r.Until("the reply", func() bool { return len(model.Asked()) == 1 })
	r.See("Enter sends")
	r.See("%")
	rows(t, r, "idle", "model-a", "<1%")
	r.Resize(harness.Wide)
	choose(r, "yolo", "never")
	r.See("Let the agent do more")
	r.Keys("y")
	settled(r)
	r.See("Approvals are off")
	rows(t, r, "off", "model-a", "Approvals")
	r.Resize(harness.Wide)
	r.Type("wait for me")
	r.Keys("enter")
	r.See("Esc stops the reply")
	rows(t, r, "busy", "model-a", "Approvals")
	for _, w := range []int{80, 104, 144, 200} {
		r.Resize(style.Size{W: w, H: 24})
		if !r.Shows("Enter stops the reply and sends") || !r.Shows("Esc stops the reply") {
			t.Errorf("At %d columns the row does not say what Enter and Esc do while a reply runs.", w)
		}
	}
}
