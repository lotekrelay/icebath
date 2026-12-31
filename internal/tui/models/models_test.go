package models_test

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1/relayv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/models"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func start(t *testing.T, o harness.Options) *harness.Rig {
	program(t)
	o.Places = []shell.Place{models.Place()}
	return harness.Start(t, o)
}

// program puts a codex program first on PATH, so no test starts the one of the person at this computer.
func program(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 'codex-cli 0.180.0' && exit 0\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func listed(t *testing.T, conn link.Conn) *providerv1.ListResponse {
	t.Helper()
	all, err := providerv1connect.NewProviderServiceClient(conn).List(background(t), &providerv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func setting(t *testing.T, conn link.Conn, key string) string {
	t.Helper()
	got, err := configv1connect.NewConfigServiceClient(conn).Get(background(t), &configv1.GetRequest{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSetting().GetValue()
}

// masked saves a picture with the words that name this computer's graphics cards painted over, which the harness does not know.
func masked(r *harness.Rig, name string) {
	r.T.Helper()
	r.Shot(name)
	at := filepath.Join(os.Getenv("ICEBATH_SHOTS"), name+".png")
	if os.Getenv("ICEBATH_SHOTS") == "" {
		return
	}
	got, err := llamacppv1connect.NewLocalModelsServiceClient(r.Conn).Overview(background(r.T), &llamacppv1.OverviewRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	var names []string
	for _, g := range got.GetGpus() {
		names = append(names, slices.DeleteFunc(strings.Fields(g.GetName()), func(word string) bool { return len(word) < 2 })...)
	}
	file, err := os.Open(at)
	if err != nil {
		r.T.Fatal(err)
	}
	picture, err := png.Decode(file)
	file.Close()
	if err != nil {
		r.T.Fatal(err)
	}
	to := image.NewRGBA(picture.Bounds())
	draw.Draw(to, to.Bounds(), picture, image.Point{}, draw.Src)
	screen := r.Screen()
	cell := image.Pt(picture.Bounds().Dx()/screen.W, picture.Bounds().Dy()/screen.H)
	for y := range screen.H {
		row := []rune(screen.Row(y))
		for _, word := range names {
			for x := 0; x+len(word) <= len(row); x++ {
				if string(row[x:x+len(word)]) == word {
					draw.Draw(to, image.Rect(x*cell.X, y*cell.Y+3, (x+len(word))*cell.X, (y+1)*cell.Y-3), image.NewUniform(color.Gray{Y: 128}), image.Point{}, draw.Src)
				}
			}
		}
	}
	if file, err = os.Create(at); err == nil {
		err = errors.Join(png.Encode(file, to), file.Close())
	}
	if err != nil {
		r.T.Fatal(err)
	}
}

// can waits until the button with a label takes a press, then presses its key. A command is off while the change before it is under way.
func can(r *harness.Rig, label, key string) {
	r.T.Helper()
	r.Until("the button "+label+" to be ready", func() bool {
		for _, host := range r.Find(utility.Query{Role: "button"}) {
			if host.Label() == label {
				// A button that waits for another action is dim and nothing more.
				dim, at := false, host.Layout().Bounds
				for x := at.X; x < at.X+at.W; x++ {
					if cell := r.Screen().At(style.Point{X: x, Y: at.Y}); strings.TrimSpace(cell.Text) != "" {
						dim = cell.Attrs&style.Dim != 0
						break
					}
				}
				return host.State()&(style.Disabled|style.Busy) == 0 && !dim
			}
		}
		return false
	})
	r.Keys(key)
}

// gate serves a model that takes one key, which a test changes.
type gate struct {
	URL string
	key atomic.Value
}

func guarded(t *testing.T, m *harness.Model, key string) *gate {
	g := &gate{}
	g.key.Store(key)
	at, err := url.Parse(m.URL)
	if err != nil {
		t.Fatal(err)
	}
	pass := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: at.Scheme, Host: at.Host})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+g.key.Load().(string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"That key is not known here.","type":"invalid_request_error","code":"invalid_api_key"}}`))
			return
		}
		pass.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	g.URL = server.URL + "/v1"
	return g
}

const rightKey = "sk-right-0123456789abcdef"

// connected gives the profile a provider at address with an account for each key, and returns its name.
func connected(t *testing.T, conn link.Conn, address, title string, keys ...string) string {
	t.Helper()
	service := providerv1connect.NewProviderServiceClient(conn)
	added, err := service.Add(background(t), &providerv1.AddRequest{Spec: "custom", Title: title, BaseUrl: address})
	if err != nil {
		t.Fatal(err)
	}
	name := added.GetProvider().GetName()
	for i, key := range keys {
		if _, err := service.Connect(background(t), &providerv1.ConnectRequest{Provider: name, Title: []string{"Work", "Home"}[i], Fields: map[string]string{"api_key": key}}); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

func TestProvidersAtEverySize(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			first, second := harness.NewModel(t), harness.NewModel(t)
			o.Prepare = func(_ string, conn link.Conn) {
				work := connected(t, conn, first.URL, "Work gateway", "sk-one-0123456789abcdef", "sk-two-0123456789abcdef")
				connected(t, conn, second.URL, "Lab server", rightKey)
				if _, err := providerv1connect.NewProviderServiceClient(conn).SetPrimary(background(t), &providerv1.SetPrimaryRequest{Provider: work, Model: "model-a"}); err != nil {
					t.Fatal(err)
				}
			}
			r := start(t, o)
			r.See("New chats use model-a through Work gateway")
			if at := r.Focus(); at != "listbox Providers" {
				t.Fatalf("The providers should have the keyboard, not %s.", at)
			}
			r.Shot("providers-" + name)
			if name == "small" {
				r.Keys("enter")
				r.See("Standing")
				r.Shot("providers-detail-small")
				r.Keys("esc")
			}
			r.Keys("2")
			r.See("Models in the order they are tried")
			r.Shot("route-" + name)
			r.Keys("3")
			r.See("Run through Codex")
			r.Shot("codex-" + name)
			r.Go("Usage and cost")
			r.See("No chat used a model")
			r.Shot("usage-empty-" + name)
			r.Go("Share with other apps")
			r.See("Sign-in proxy")
			r.See("No program has a key")
			r.Shot("sharing-" + name)
			r.Keys("2")
			r.See("Address for the programs")
			r.Shot("sharing-proxy-" + name)
			r.Go("On this computer")
			r.See("No models here")
			r.Shot("local-empty-" + name)
			r.Keys("3")
			r.See("Engines, the best first")
			masked(r, "engine-"+name)
		})
	}
}

func TestTheDefaultModelAndItsFallbacks(t *testing.T) {
	first, second := harness.NewModel(t), harness.NewModel(t)
	var work, lab string
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		work, lab = connected(t, conn, first.URL, "Work gateway", rightKey), connected(t, conn, second.URL, "Lab server", rightKey)
	}})
	r.See("No model answers new chats yet")
	r.Keys("2")
	r.See("No model chosen")
	r.Keys("m")
	r.See("Choose the model new chats start on")
	r.Until("the models", func() bool { return r.Focus() == "listbox Models" })
	r.Shot("route-choose-small")
	r.Keys("down", "enter")
	r.Until("the default on the server", func() bool { all := listed(t, r.Conn); return all.GetPrimaryModel() == "model-b" })
	r.Gone("Model for new chats")
	if at := r.Focus(); at != "listbox Models in the order they are tried" {
		t.Fatalf("The page should have the keyboard back, not %s.", at)
	}
	r.See("model-b")
	for _, want := range []int{1, 2} {
		r.Keys("a")
		r.See("Add a fallback")
		r.Until("the models", func() bool { return r.Focus() == "listbox Models" })
		r.Keys("enter")
		r.Until("the fallback on the server", func() bool { return len(icebath.ValueList(setting(t, r.Conn, "agent.fallback_providers"))) == want })
		r.Until("the dialog to close", func() bool { return r.Focus() == "listbox Models in the order they are tried" })
	}
	before := icebath.ValueList(setting(t, r.Conn, "agent.fallback_providers"))
	for _, name := range before {
		if provider, _, _ := strings.Cut(name, ":"); provider != work && provider != lab {
			t.Fatalf("The server has an unknown fallback %s.", name)
		}
	}
	r.See("fallback 2")
	r.Keys("down", "down", "enter")
	r.See("Try it earlier")
	r.Shot("route-fallback-small")
	// The person moves a fallback and removes it at once. Both keys count, although the first change is still being saved.
	r.Press("shift+k")
	r.Advance(time.Millisecond)
	if !r.Shows("fallback 1, saving") {
		t.Fatalf("The move should show at once, as being saved:\n%s", r.Text())
	}
	r.Shot("route-saving-small")
	r.Keys("d")
	r.Until("the other fallback alone on the server", func() bool {
		now := icebath.ValueList(setting(t, r.Conn, "agent.fallback_providers"))
		return len(now) == 1 && now[0] == before[0]
	})
	r.Gone("saving")
	r.See("fallback 1")
	if r.Shows("fallback 2") {
		t.Fatalf("The removed fallback still shows:\n%s", r.Text())
	}
}

func TestAFallbackThatMovesStaysOpen(t *testing.T) {
	first, second := harness.NewModel(t), harness.NewModel(t)
	var names []string
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		names = []string{connected(t, conn, first.URL, "Work gateway", rightKey) + ":model-a", connected(t, conn, second.URL, "Lab server", rightKey) + ":model-a"}
		value, err := icebath.EncodeValue(names)
		if err == nil {
			_, err = configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "agent.fallback_providers", Value: value})
		}
		if err != nil {
			t.Fatal(err)
		}
	}})
	r.See("Lab server")
	r.Keys("2")
	r.See("fallback 2")
	r.Keys("down", "down", "enter")
	r.See("Try it earlier")
	r.Keys("shift+k")
	r.Until("the new order on the server", func() bool {
		now := icebath.ValueList(setting(t, r.Conn, "agent.fallback_providers"))
		return len(now) == 2 && now[0] == names[1] && now[1] == names[0]
	})
	r.Gone("saving")
	r.See("Try it later")
	r.See("fallback 1")
}

func TestAKeyThatStoppedWorkingIsReplaced(t *testing.T) {
	m := harness.NewModel(t)
	g := guarded(t, m, rightKey)
	var name string
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		name = connected(t, conn, g.URL, "Work gateway", rightKey)
		if _, err := providerv1connect.NewProviderServiceClient(conn).SetPrimary(background(t), &providerv1.SetPrimaryRequest{Provider: name, Model: "model-a"}); err != nil {
			t.Fatal(err)
		}
		g.key.Store("sk-newer-0123456789abcdef")
		if _, err := agentv1connect.NewAgentServiceClient(conn).Send(background(t), &agentv1.SendRequest{Text: "Hello"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Until("the account in trouble on the server", func() bool {
		return listed(t, r.Conn).GetProviders()[0].GetAccounts()[0].GetTrouble() != ""
	})
	r.See("Not connected")
	r.Keys("enter")
	r.See("Replace the key")
	r.Shot("providers-trouble-small")
	r.Keys("k")
	r.Until("the way to give a key", func() bool { return r.Focus() == "listbox Ways to sign in" })
	r.Keys("enter")
	r.Until("the key field", func() bool { return r.Focus() == "textbox API key" })
	r.Type("sk-newer-0123456789abcdef")
	r.Keys("enter")
	r.Until("the account to work again", func() bool {
		p := listed(t, r.Conn).GetProviders()[0]
		return p.GetReady() && len(p.GetAccounts()) == 1 && p.GetAccounts()[0].GetStatus() == "ready"
	})
	r.Gone("Replace the key of")
}

func TestAccountsAndSwitches(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		connected(t, conn, m.URL, "Work gateway", "sk-one-0123456789abcdef", "sk-two-0123456789abcdef")
	}})
	account := func() *providerv1.Provider { return listed(t, r.Conn).GetProviders()[0] }
	r.See("Home")
	r.Keys("down", "down")
	r.See("Use this account")
	r.Shot("providers-account-wide")
	r.Keys("u")
	r.Until("the other account on the server", func() bool { p := account(); return p.GetPinned() && p.GetAccount() == p.GetAccounts()[1].GetName() })
	r.Keys("home")
	r.See("Use every account in order")
	can(r, "At a limit, use another account", "l")
	r.Until("what happens at a limit", func() bool { return account().GetOnExhausted() == "rotate" })
	can(r, "Use every account in order", "u")
	r.Until("every account to count again", func() bool { return !account().GetPinned() })
	can(r, "Turn off", "t")
	r.Until("the provider to be off", func() bool { return account().GetDisabled() })
	can(r, "Turn on", "t")
	r.Until("the provider to be on", func() bool { return !account().GetDisabled() })
	can(r, "Check it now", "c")
	r.See("Check the sign-in")
	can(r, "Sign out", "o")
	r.See("Sign out of Work gateway?")
	r.Keys("y")
	r.Until("the sign-out", func() bool {
		all := listed(t, r.Conn).GetProviders()
		return len(all) == 0 || len(all[0].GetAccounts()) == 0
	})
	if len(listed(t, r.Conn).GetProviders()) > 0 {
		r.Until("the list to follow", func() bool { return !r.Shows("Home") })
		can(r, "Remove", "shift+d")
		r.See("Remove Work gateway?")
		r.Keys("y")
		r.Until("the removal", func() bool { return len(listed(t, r.Conn).GetProviders()) == 0 })
	}
	r.See("No providers")
	r.Shot("providers-empty-wide")
}

func TestAProviderIsConnectedFromThePage(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{Size: harness.Small})
	r.See("No providers")
	r.Keys("a")
	r.See("Local model")
	r.Until("the choice", func() bool { return r.Focus() == "listbox What to connect" })
	r.Shot("providers-connect-small")
	r.Keys("/")
	r.Type("custom")
	r.Keys("enter", "enter")
	r.See("Server address")
	r.Type(m.URL)
	r.Keys("enter")
	r.See("Connect without a key")
	r.Keys("enter")
	r.See("model-b")
	r.Keys("enter")
	r.See("New chats use model-a")
	if all := listed(t, r.Conn); all.GetPrimaryModel() != "model-a" || len(all.GetProviders()) != 1 {
		t.Fatalf("The provider is not connected: %v", all)
	}
}

// freePort returns a loopback address nothing listens at.
func freePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func TestAProgramGetsAKeyForTheRelay(t *testing.T) {
	m := harness.NewModel(t)
	at := freePort(t)
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		m.Connect(t, conn)
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "relay.address", Value: strconv.Quote(at)}); err != nil {
			t.Fatal(err)
		}
	}})
	status := func() *relayv1.StatusResponse {
		got, err := relayv1connect.NewRelayServiceClient(r.Conn).Status(background(t), &relayv1.StatusRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// ask lists the models of the relay as a program with the key does.
	ask := func(key string) int {
		request, err := http.NewRequestWithContext(background(t), http.MethodGet, status().GetBaseUrl()+"/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+key)
		got, err := http.DefaultTransport.RoundTrip(request)
		if err != nil {
			t.Fatal(err)
		}
		got.Body.Close()
		return got.StatusCode
	}
	copied := func() string {
		text := ""
		r.Until("the copy button", func() bool { return r.Focus() == "button Copy the key" })
		r.Keys("enter")
		r.Until("the key on the clipboard", func() bool { text, _ = r.Terminal().ReadClipboard(); return text != "" })
		return text
	}
	r.Go("Share with other apps")
	r.See("No program has a key")
	can(r, "Turn on", "t")
	r.See("Your providers' terms govern")
	r.Keys("y")
	r.Until("the relay to listen", func() bool { return status().GetListening() })
	r.See("Relay: on")
	r.Keys("a")
	r.Until("the name field", func() bool { return r.Focus() == "textbox Name of the program" })
	r.Type("not a name")
	r.Keys("enter")
	r.See("Invalid client name")
	if !r.Shows("not a name") {
		t.Fatalf("The form lost what was typed:\n%s", r.Text())
	}
	r.Shot("sharing-add-refused-small")
	for range len("not a name") {
		r.Keys("backspace")
	}
	r.Type("editor")
	r.Keys("enter")
	r.See("The key of editor")
	r.Shot("sharing-key-small")
	first := copied()
	r.Keys("esc")
	r.Gone("The key of editor")
	if got := ask(first); got != http.StatusOK {
		t.Fatalf("The relay answered the new key with %d.", got)
	}
	r.See("editor")
	r.TabTo("listbox", "Programs")
	r.Shot("sharing-programs-small")
	r.Keys("enter")
	r.See("Every one the relay offers")
	r.Shot("sharing-program-small")
	r.Keys("e")
	r.Until("the limit field", func() bool { return r.Focus() == "textbox Requests a minute" })
	r.Shot("sharing-limits-small")
	r.Keys("end", "backspace")
	r.Type("7")
	r.Keys("enter")
	r.Until("the limit on the server", func() bool { return status().GetClients()[0].GetLimit() == 7 })
	r.Gone("Limits of editor")
	r.Keys("v")
	r.See("Enter copies the name")
	r.See("model-a")
	r.Shot("sharing-models-small")
	r.Keys("esc")
	r.Gone("Enter copies the name")
	r.Terminal().WriteClipboard("")
	r.Keys("k")
	r.See("stops working at once")
	r.Keys("y")
	r.See("The key of editor")
	second := copied()
	r.Keys("esc")
	r.Gone("The key of editor")
	if ask(first) != http.StatusUnauthorized || ask(second) != http.StatusOK {
		t.Fatal("The first key should be refused and the second one taken.")
	}
	r.Keys("d")
	r.See("Remove editor?")
	r.Keys("y")
	r.Until("the program to be gone", func() bool { return len(status().GetClients()) == 0 })
	if got := ask(second); got != http.StatusUnauthorized {
		t.Fatalf("The relay answered a removed program with %d.", got)
	}
	r.Keys("t")
	r.Until("the relay to be off", func() bool { return !status().GetEnabled() })
}

func TestSharingAsksInTheServersWords(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	status := func() *relayv1.StatusResponse {
		got, err := relayv1connect.NewRelayServiceClient(r.Conn).Status(background(t), &relayv1.StatusRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	r.Go("Share with other apps")
	r.See("Sign-in proxy")
	can(r, "Turn on", "t")
	r.See("Your providers' terms govern")
	r.Shot("sharing-consent-small")
	r.Keys("n")
	r.Gone("Your providers' terms govern")
	if status().GetEnabled() {
		t.Fatal("The relay is on although the person said no.")
	}
}

func TestUsageAddsUpWhatAChatCost(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) {
		m.Connect(t, conn)
		if _, err := agentv1connect.NewAgentServiceClient(conn).Send(background(t), &agentv1.SendRequest{Text: "Hello"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Go("Usage and cost")
	r.Until("the tokens of the chat", func() bool {
		if !r.Shows("model-a") {
			r.Keys("r")
		}
		return r.Shows("model-a") && r.Shows("Model calls")
	})
	r.Shot("usage-small")
}

func TestAModelIsDownloadedPausedAndDeleted(t *testing.T) {
	h := newHub(t)
	r := start(t, harness.Options{Prepare: func(string, link.Conn) { h.through(t) }})
	overview := func() *llamacppv1.OverviewResponse {
		got, err := llamacppv1connect.NewLocalModelsServiceClient(r.Conn).Overview(background(t), &llamacppv1.OverviewRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	r.Go("On this computer")
	r.See("No models here")
	r.Keys("g")
	r.See("Small Model")
	r.See("will not fit")
	r.Shot("local-catalog-wide")
	r.Keys("d")
	r.Until("the download on the server", func() bool { return len(overview().GetJobs()) == 1 })
	r.Keys("1")
	r.See("Pause")
	r.See("%")
	r.Shot("local-downloading-wide")
	r.Keys("x")
	r.Until("the pause on the server", func() bool { return overview().GetJobs()[0].GetState() == "paused" })
	r.See("Go on")
	h.release()
	r.Keys("g")
	r.Until("the model on the server", func() bool { return len(overview().GetModels()) == 1 })
	r.See("Start and use it")
	r.Shot("local-downloaded-wide")
	r.Keys("c")
	r.See("match their recorded checksums")
	r.Shot("local-checked-wide")
	r.Until("the model to be selected", func() bool {
		if !r.Shows("Check its files") {
			r.Keys("down")
		}
		return r.Shows("Check its files")
	})
	r.Keys("m")
	r.Until("the default on the server", func() bool { return overview().GetPrimary() == overview().GetModels()[0].GetId() })
	r.Keys("d")
	r.See("its files are deleted")
	r.Keys("y")
	r.Until("the model to be gone", func() bool { return len(overview().GetModels()) == 0 })
}

// searches proves that / reaches the search of a list from a button beside it and from nowhere, and that a name typed right after it goes into
// the search and does nothing else. still names what shows only while nothing was chosen.
func searches(r *harness.Rig, list, button, name, still string) {
	r.T.Helper()
	r.Until("the list "+list, func() bool { return r.Focus() == "listbox "+list })
	for _, from := range []string{button, ""} {
		r.TabTo("button", button)
		if from == "" {
			r.Act(func() { r.Focused().Blur() }) // A dialog never leaves the keyboard nowhere: its first control has it then.
		}
		r.Press("/")
		r.Type(name)
		r.Advance(100 * time.Millisecond)
		if at := r.Focused(); at == nil || at.Role() == "button" || at.Role() == "listbox" || !r.Shows(name) || !r.Shows(still) {
			r.T.Fatalf("From %q, / and %q should be in the search of %s. The keyboard is on %s:\n%s", from, name, list, r.Focus(), r.Text())
		}
		for range len(name) {
			r.Keys("backspace")
		}
	}
}

// TestSlashSearchesFromAnywhereInADialog searches in dialogs over a page whose letters are commands.
func TestSlashSearchesFromAnywhereInADialog(t *testing.T) {
	h := newHub(t)
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(string, link.Conn) { h.through(t) }})
	r.See("No providers")
	r.Keys("a")
	r.See("Local model")
	searches(r, "What to connect", "Esc to close", "adm", "Connect a provider")
	if all := listed(t, r.Conn); len(all.GetProviders()) != 0 {
		t.Fatalf("Searching connected a provider: %v", all)
	}
	r.TabTo("listbox", "What to connect")
	r.Keys("home", "enter")
	r.See("Small Model")
	searches(r, "Models for this computer", "Back", "small", "The server installs what runs the model")
	jobs, err := llamacppv1connect.NewLocalModelsServiceClient(r.Conn).Overview(background(t), &llamacppv1.OverviewRequest{})
	if err != nil || len(jobs.GetJobs()) != 0 {
		t.Fatalf("Searching started work: %v %v", jobs, err)
	}
}
