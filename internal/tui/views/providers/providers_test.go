package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the most recently opened page, like the program does. The other pages stay mounted behind it and keep their state.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	shown := make([]element.Node, len(open))
	for i, p := range open {
		shown[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, shown...)
})

// window is a client with an open view.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var wide = style.Size{W: 110, H: 34}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	if !env.Open(view, arg) {
		t.Fatalf("there is no view %q", view)
	}
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until the screen shows want. The test clock advances while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until the screen does not show want.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 400 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen after the toasts have disappeared.
func (w window) print() {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label. If a dialog is open, that is the dialog's button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// pick clicks the last occurrence of text on the screen, such as a dialog's option.
func (w window) pick(text string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	screen := w.Screen()
	for y := screen.H - 1; y >= 0; y-- {
		row := screen.Row(y)
		if at := strings.Index(row, text); at >= 0 {
			w.ClickAt(style.Point{X: utf8.RuneCountInString(row[:at]), Y: y})
			return
		}
	}
	w.t.Fatalf("there is no %q\n%s", text, screen.String())
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write replaces the text in the field with the given label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Press("end")
	w.Press("ctrl+u")
	w.Type(text)
}

// vendor is a model server for a test's providers. It has the usual model server API and an API that loads models.
type vendor struct {
	*httptest.Server
	mu     sync.Mutex
	models []map[string]any
	loaded map[string]bool
	keys   []string // Accepted keys. An empty list accepts every request.
}

func newVendor(t *testing.T) *vendor {
	t.Helper()
	v := &vendor{loaded: map[string]bool{}, models: []map[string]any{
		{"id": "model-a", "object": "model", "context_length": 32000, "pricing": map[string]any{"prompt": "0.000001", "completion": "0.000002"}},
		{"id": "model-b", "object": "model", "context_length": 64000, "pricing": map[string]any{"prompt": "0.00009", "completion": "0.00018"}},
		{"id": "model-c", "object": "model"},
	}}
	v.Server = httptest.NewServer(http.HandlerFunc(v.serve))
	t.Cleanup(v.Close)
	return v
}

func (v *vendor) serve(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	defer v.mu.Unlock()
	answer := func(value any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}
	if len(v.keys) > 0 {
		key, taken := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), false
		for _, k := range v.keys {
			taken = taken || k == key
		}
		if !taken {
			w.WriteHeader(http.StatusUnauthorized)
			answer(map[string]any{"error": map[string]any{"message": "The key is wrong."}})
			return
		}
	}
	var body map[string]any
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &body)
	switch r.URL.Path {
	case "/v1/models":
		answer(map[string]any{"object": "list", "data": v.models})
	case "/loader/api/v1/models":
		var all []any
		for _, m := range v.models {
			id := m["id"].(string)
			instances := []any{}
			if v.loaded[id] {
				instances = append(instances, map[string]any{"id": id, "config": map[string]any{"context_length": 4096}})
			}
			all = append(all, map[string]any{"type": "llm", "key": id, "display_name": id, "max_context_length": 8192, "loaded_instances": instances})
		}
		answer(map[string]any{"models": all})
	case "/loader/api/v1/models/load":
		v.loaded[body["model"].(string)] = true
		answer(map[string]any{"instance_id": body["model"], "status": "loaded", "load_config": map[string]any{"context_length": 4096}})
	case "/loader/api/v1/models/unload":
		delete(v.loaded, body["instance_id"].(string))
		answer(map[string]any{"instance_id": body["instance_id"]})
	default:
		http.NotFound(w, r)
	}
}

// has reports whether a model is loaded.
func (v *vendor) has(model string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.loaded[model]
}

func api(env *kit.Env) providerv1connect.ProviderServiceClient {
	return providerv1connect.NewProviderServiceClient(env.Conn())
}

// added adds a provider to the test server without using the view.
func added(t *testing.T, env *kit.Env, request *providerv1.AddRequest) {
	t.Helper()
	if _, err := api(env).Add(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}

// provider returns a provider from the server.
func provider(t *testing.T, env *kit.Env, name string) *providerv1.Provider {
	t.Helper()
	r, err := api(env).List(context.Background(), &providerv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return named(r.GetProviders(), name)
}

// start starts a new server and returns an Env for it. The server is isolated from the test computer: it cannot find programs that are
// signed in, or keys in the environment.
func start(t *testing.T) *kit.Env {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PATH"} {
		t.Setenv(name, home)
	}
	for _, pair := range os.Environ() {
		name, value, _ := strings.Cut(pair, "=")
		if !strings.HasPrefix(name, "TEST_") && (strings.HasSuffix(name, "_KEY") || strings.HasSuffix(name, "_TOKEN")) {
			t.Setenv(name, value) // Restores the variable after the test
			_ = os.Unsetenv(name)
		}
	}
	return kittest.Start(t, Views()...)
}

func TestProvider(t *testing.T) {
	v := newVendor(t)
	env := start(t)
	w := open(t, env, viewProviders, "", wide)
	w.see("There are no providers yet")
	w.print()

	w.tab("Add a provider")
	w.see("Search provider kinds")
	w.print()
	w.Press("tab")
	w.Press("/")
	w.Type("rented")
	w.see("Add Custom endpoint")
	w.print()
	w.press("Show details")
	w.see("Needs an address")
	w.print()
	w.Press("esc")
	w.gone("Needs an address")
	w.press("Add Custom endpoint")
	w.see("Name in settings")
	w.press("Add")
	w.see("Fill in")
	w.write("Address", v.URL+"/v1")
	w.write("Name", "Home server")
	w.print()
	w.press("Add")
	w.see("Where it runs")
	w.see("The provider can send requests")
	w.print()

	w.press("Check now")
	w.see("The provider was checked")
	w.press("Rename")
	w.write("Name", "Study")
	w.press("Rename")
	w.see("study")
	w.gone("Home server")
	w.press("Turn off")
	w.see("Turn on")
	w.press("Turn on")
	w.see("Turn off")
	w.press("Hide in the model picker")
	w.see("the provider is hidden")
	w.press("Show in the model picker")
	w.gone("the provider is hidden")
	w.press("Change the address")
	w.write("Address", v.URL+"/v1/")
	w.print()
	w.press("Save")
	w.gone("The provider's server address")
	for _, tab := range []string{"Accounts", "Models", "Limits", "Timeouts", "Usage"} {
		w.tab(tab)
		w.Advance(time.Second)
		time.Sleep(300 * time.Millisecond)
		w.print()
	}
	w.tab("Overview")
	w.press("Remove")
	w.see("Its accounts and their keys")
	w.Press("y")
	w.see("1 match")
	w.tab("Providers")
	w.see("There are no providers yet")
	if provider(t, env, "study") != nil {
		t.Fatal("the provider is still there")
	}
}

func TestAccounts(t *testing.T) {
	v := newVendor(t)
	v.keys = []string{"key-1", "key-2", "key-3"}
	t.Setenv("TEST_MODEL_KEY", "key-3")
	env := start(t)
	added(t, env, &providerv1.AddRequest{Spec: "custom", Name: "home", Title: "Home", BaseUrl: v.URL + "/v1"})
	w := open(t, env, viewProviders, "connect home", wide)
	w.see("The provider has no account")
	w.print()

	// The server asks for a key during the sign-in.
	w.press("Connect an account")
	w.see("How to connect")
	w.print()
	w.pick("Paste a key")
	w.see("Your answer")
	w.print()
	w.write("Your answer", "key-1")
	w.Press("enter")
	w.see("You are signed in")
	w.press("Close")
	w.see("Connected, in use")
	w.print()

	// The user can enter an account's fields by hand. A rejected key is not saved.
	w.press("Enter the fields by hand")
	w.see("It is checked with the provider")
	w.write("Account name", "Spare")
	w.write("API key", "wrong")
	w.press("Check and save")
	w.gone("Working")
	w.print()
	w.write("API key", "key-2")
	w.press("Check and save")
	w.gone("It is checked with the provider")
	w.see("Spare")
	w.print()

	// An account can read its key from an environment variable on the server.
	w.press("Connect an account")
	w.see("Read the key from")
	w.pick("Read the key from")
	w.see("Your answer")
	w.write("Your answer", "TEST_MODEL_KEY")
	w.Press("enter")
	w.see("You are signed in")
	w.press("Close")
	w.gone("You are signed in")
	borrowed := provider(t, env, "home").GetAccounts()[2]
	if borrowed.GetKeyEnv() != "TEST_MODEL_KEY" {
		t.Fatalf("the third account is %v", borrowed)
	}

	// If the same kind of account already exists, the sign-in asks for a name first.
	w.press("Connect an account")
	w.see("How to connect")
	w.pick("Paste a key")
	w.see("This kind of account already exists")
	w.print()
	w.press("Cancel")
	w.gone("This kind of account already exists")

	w.press("Choose how accounts are used")
	w.see("Among all accounts")
	w.print()
	w.Press("esc")
	w.gone("Among all accounts")
	w.press("Choose how accounts are used")
	w.see("Among all accounts")
	w.pick("Use each account until")
	w.gone("Among all accounts")
	w.see("The accounts are used in order")
	w.press("Use this account")
	w.see("Every request goes through")
	w.press("Choose what happens at the limit")
	w.see("Requests fail until")
	w.pick("Continue with another account")
	w.gone("Requests fail until")
	w.see("Another account takes over")
	w.press("Add to rotation")
	w.see("Take out of rotation")
	w.press("Move down")
	w.see("Move up")
	w.press("Clear all limits")
	w.print()

	// An account's page shows every action that the server offers for the account.
	env.Push("Account", accountPage(accountProps{desk: deskOf(env), provider: "home", account: borrowed.GetName()}))
	w.see("Store the key")
	w.print()
	w.press("Store the key")
	w.see("stops reading the variable")
	w.Press("y")
	w.gone("Store the key")
	w.press("Rename")
	w.write("Name", "Kept")
	w.press("Rename")
	w.see("kept")
	w.press("Edit the fields")
	w.see("Other fields")
	w.write("API key", "key-1")
	w.press("Check and save")
	w.gone("Other fields")
	w.see("7e9d44")
	w.print()
	w.press("Remove")
	w.Press("y")
	w.see("Every request goes through")
	w.gone("Kept")

	w.tab("Overview")
	w.press("Change the address")
	w.write("Address", strings.Replace(v.URL, "127.0.0.1", "localhost", 1)+"/v1")
	w.press("Save")
	w.see("the saved key is removed")
	w.print()
	w.write("API key", "key-1")
	w.press("Save")
	w.gone("the saved key is removed")
	w.see("//localhost")
	w.print()
	w.press("Sign out")
	w.see("external keys are ignored")
	w.print()
	w.press("Sign out")
	w.gone("external keys are ignored")
	w.print()
}

// deskOf returns a desk for a page that a test shows without its view.
func deskOf(env *kit.Env) desk {
	return desk{env: env, changed: state.NewStore(0), page: func(props pageProps) element.Node { return providerPage(props) }}
}

func TestModels(t *testing.T) {
	v := newVendor(t)
	env := start(t)
	added(t, env, &providerv1.AddRequest{Spec: "custom", Name: "home", Title: "Home", BaseUrl: v.URL + "/v1"})
	w := open(t, env, viewProviders, "models home", wide)
	w.see("model-c")
	w.press("Make default")
	w.gone("Make default")
	w.press("Let icebath choose the default")
	w.see("No default model is set")
	w.press("Use for new sessions")
	w.gone("Use for new sessions")
	w.see("new sessions, def")
	w.press("Offer only this model")
	w.see("default, of")
	w.see("Offer all models again")
	w.print()
	w.press("Choose the offered models")
	w.see("Enter one model ID per line")
	w.Press("end")
	w.Press("enter")
	w.Type("model-c")
	w.print()
	w.press("Save")
	w.gone("Enter one model ID per line")
	w.see("Stop offering this model")
	w.press("Offer all models")
	w.gone("Offer all models")
	w.press("Refresh the list")
	w.see("lists 3 models")
	w.write("Search", "model-b")
	w.gone("model-c")

	env.Push("model-b", modelPage(modelProps{desk: deskOf(env), provider: "home", model: &providerv1.Model{Id: "model-b", Context: 64000, Trains: true}}))
	w.see("may train on")
	w.press("Check for warnings")
	w.see("This model has no warnings")
	w.press("Edit timeouts")
	w.write("Longest request", "soon")
	w.press("Save")
	w.see("Enter a number of seconds")
	w.write("Longest request", "90")
	w.press("Save")
	w.see("Request 90 seconds")
	w.press("Edit limits")
	w.see("Context size")
	w.print()
	w.write("Context size", "16,000")
	w.press("Save")
	w.gone("you leave at Automatic")
	w.print()
	env.Back()

	w.tab("Timeouts")
	w.see("model-b")
	w.print()
	w.press("Edit")
	w.write("Longest pause", "30")
	w.press("Save")
	w.see("30 seconds")
	w.press("Remove")
	w.Press("y")
	w.see("No model has its own timeouts")
	w.press("Set timeouts for a model")
	w.see("model-a")
	w.Press("esc")

	w.tab("Limits")
	w.see("16,000")
	w.press("Set for all models")
	w.see("you leave at Automatic")
	w.press("Save")
	w.gone("you leave at Automatic")
	w.print()
	w.press("Remove")
	w.Press("y")
	w.see("No limits are set")
}

func TestGuard(t *testing.T) {
	v := newVendor(t)
	env := start(t)
	// Prices are trusted only if they come from the provider itself. The prices from a custom endpoint are not trusted.
	added(t, env, &providerv1.AddRequest{Spec: "openrouter", Name: "home", Title: "Home", BaseUrl: v.URL + "/v1"})
	if _, err := api(env).Connect(context.Background(), &providerv1.ConnectRequest{
		Provider: "home", Fields: map[string]string{"api_key": "key-1"},
	}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, viewProviders, "models home", wide)
	w.see("model-c")
	w.write("Search", "model-b")
	w.gone("model-c")

	// An expensive model is used only after the user accepts it.
	w.press("Use for new sessions")
	w.see("do not ask again")
	w.print()
	w.press("Pick another model")
	w.see("model-c")
	w.print()
	w.Press("esc")
	w.gone("model-c")
	w.press("Use for new sessions")
	w.see("do not ask again")
	w.press("Use it and do not ask again")
	w.gone("Use for new sessions")
	r, err := api(env).List(context.Background(), &providerv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if r.GetPrimaryModel() != "model-b" {
		t.Fatalf("new sessions start on %q", r.GetPrimaryModel())
	}
}

func TestLoad(t *testing.T) {
	v := newVendor(t)
	env := start(t)
	added(t, env, &providerv1.AddRequest{Spec: "lmstudio", Name: "studio", Title: "Studio", BaseUrl: v.URL + "/loader/v1"})
	w := open(t, env, viewProviders, "load studio", wide)
	w.see("model-c")
	w.press("Load")
	w.see("Done in")
	w.print()
	if !v.has("model-a") {
		t.Fatal("the model is not loaded")
	}
	w.press("Close")
	w.gone("Done in")
	w.press("Unload")
	kittest.Settle(t, w.Harness, func() bool { return !v.has("model-a") })
}

func TestRetired(t *testing.T) {
	v := newVendor(t)
	env := start(t)
	// Models on the user's own hardware come and go, so only an internet provider's models count as retired.
	added(t, env, &providerv1.AddRequest{Spec: "deepinfra", Name: "home", Title: "Home", BaseUrl: v.URL + "/v1"})
	if _, err := api(env).Connect(context.Background(), &providerv1.ConnectRequest{
		Provider: "home", Fields: map[string]string{"api_key": "key-1"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := api(env).SetDefaultModel(context.Background(), &providerv1.SetDefaultModelRequest{Provider: "home", Model: "model-a"}); err != nil {
		t.Fatal(err)
	}
	v.mu.Lock()
	v.models = v.models[1:]
	v.mu.Unlock()
	w := open(t, env, viewProviders, "retired", wide)
	w.see("Gone")
	w.press("Check all providers")
	w.see("Checking all providers")
	w.gone("Checking all providers")
	w.see("Gone")
	w.print()
	w.press("Move to another model")
	w.see("Suggested")
	w.print()
	w.pick("model-c")
	w.see("No setting uses a retired model")
	if got := provider(t, env, "home").GetDefaultModel(); got == "model-a" || got == "" {
		t.Fatalf("the default model is %q", got)
	}
}

// TestOtherProfile shows and changes providers in a profile that is not the window's profile.
func TestOtherProfile(t *testing.T) {
	v := newVendor(t)
	env := start(t)
	if _, err := profilev1connect.NewProfileServiceClient(env.Conn()).Create(context.Background(), &profilev1.CreateRequest{Name: "work"}); err != nil {
		t.Fatal(err)
	}
	if _, err := api(env).Add(context.Background(), &providerv1.AddRequest{Spec: "custom", Name: "office", Title: "Office", BaseUrl: v.URL + "/v1",
		Profile: "work"}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, viewProviders, "@work", wide)
	w.see("You are viewing the profile work")
	w.see("Office")
	w.press("Turn off")
	w.see("Turn on")
	w.print()
	// An account can only be connected in the window's profile, so the view asks to switch profiles.
	w.press("Connect an account")
	w.see("A sign-in is saved in this window's profile")
	w.print()
	w.Press("esc")
	r, err := api(env).List(context.Background(), &providerv1.ListRequest{Profile: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if p := named(r.GetProviders(), "office"); !p.GetDisabled() {
		t.Fatal("the provider is still enabled")
	}
	if provider(t, env, "office") != nil {
		t.Fatal("the provider is in the window's profile")
	}
}

func TestParse(t *testing.T) {
	listed := []*providerv1.Provider{{Name: "home", DisplayName: "Home server"}, {Name: "work", DisplayName: "Work", DefaultModel: "model-a"}}
	for arg, want := range map[string]place{
		"":                      {tab: tabList},
		"home":                  {tab: tabList, provider: "home", part: tabOverview},
		"Home server":           {tab: tabList, provider: "home", part: tabOverview},
		"model-a":               {tab: tabList, words: "model-a"},
		"add custom":            {tab: tabAdd, words: "custom"},
		"connect":               {tab: tabAdd},
		"connect work key":      {tab: tabList, provider: "work", part: tabAccounts},
		"connect custom":        {tab: tabAdd, words: "custom"},
		"timeouts work model-a": {tab: tabList, provider: "work", part: tabTimeouts},
		"limits":                {tab: tabLimits},
		"retired":               {tab: tabRetired},
		"something else":        {tab: tabAdd, words: "something else"},
	} {
		if got := parse(arg, listed); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
	if profile, rest := profileOf("@work limits home"); profile != "work" || rest != "limits home" {
		t.Errorf("profileOf = %q, %q", profile, rest)
	}
}

// TestSmall shows every part in the smallest supported terminal.
func TestSmall(t *testing.T) {
	v := newVendor(t)
	env := start(t)
	added(t, env, &providerv1.AddRequest{Spec: "custom", Name: "home", Title: "Home", BaseUrl: v.URL + "/v1"})
	small := style.Size{W: 80, H: 24}
	w := open(t, env, viewProviders, "", small)
	w.see("Home")
	w.print()
	env.Open(viewProviders, "home")
	w.see("Where it runs")
	w.print()
	w.tab("Models")
	w.see("model-b")
	w.print()
	w.press("Choose the offered models")
	w.see("Enter one model ID")
	w.Press("esc")
	w.tab("Limits")
	w.see("No limits are set")
	w.press("Set for all models")
	w.see("Save")
	w.print()
	env.Open(viewProxy, "")
	w.press("Cancel")
	w.see("What to do")
	w.print()
	env.Open(viewSignIns, "")
	w.see("Google Meet")
	w.print()
}
