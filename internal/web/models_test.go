package web

import (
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
	codexappserverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1/codexappserverv1connect"
	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1/relayv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	proxyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1/proxyv1connect"
)

// aCodexProgram puts a stand-in for the codex program first on PATH, so no test runs the one of the person at this computer.
func aCodexProgram(t *testing.T) {
	t.Helper()
	dir := scratch(t)
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 'codex-cli 0.180.0' && exit 0\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func listed(r *rig) *providerv1.ListResponse {
	r.t.Helper()
	return ask(r, providerv1connect.NewProviderServiceClient(r.Conn).List, &providerv1.ListRequest{})
}

// provider returns the only provider of the server.
func provider(r *rig) *providerv1.Provider {
	r.t.Helper()
	all := listed(r).GetProviders()
	if len(all) != 1 {
		r.t.Fatalf("The server has %d providers, not one.", len(all))
	}
	return all[0]
}

// guarded serves a model that takes one key, which a test may change.
func guarded(t *testing.T, m *model, key string) (address string, takes *atomic.Value) {
	takes = &atomic.Value{}
	takes.Store(key)
	at, err := url.Parse(m.URL)
	if err != nil {
		t.Fatal(err)
	}
	pass := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: at.Scheme, Host: at.Host})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+takes.Load().(string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"That key is not known here.","type":"invalid_request_error","code":"invalid_api_key"}}`))
			return
		}
		pass.ServeHTTP(w, r)
	}))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	return server.URL + "/v1", takes
}

const (
	rightKey = "sk-right-0123456789abcdef"
	wrongKey = "sk-wrong-0123456789abcdef"
)

// focused is a condition on the element with the focus, named e.
func focused(condition string) string {
	return `(() => { const e = document.activeElement; return !!e && (` + condition + `) })()`
}

// pick moves to the row of a list to pick from that starts with a title, and takes it.
func (r *rig) pick(title string) {
	r.t.Helper()
	r.Until("the row "+title, `[...document.querySelectorAll('[role=dialog] .way')].some(e => e.innerText.startsWith(`+quoted(title)+`))`)
	for range 80 {
		if strings.HasPrefix(r.Focused(), title) {
			r.Press("Enter")
			return
		}
		var inList bool
		r.Eval(focused(`e.matches('.way')`), &inList)
		if inList {
			r.Press("ArrowDown")
		} else {
			r.Press("Tab")
		}
	}
	r.t.Fatalf("The keyboard never reached the row %s.", title)
}

// everything returns every text the page and the browser's own storage hold.
const everything = `[document.body.innerText, document.documentElement.outerHTML, ...[...document.querySelectorAll('input,textarea')].filter(e => e.closest('[role=dialog]') === null).map(e => e.value), JSON.stringify({ ...localStorage }), JSON.stringify({ ...sessionStorage })].join('\n')`

// TestAKeyThroughTheSheet connects a provider from nothing: a wrong key first, then the right one.
func TestAKeyThroughTheSheet(t *testing.T) {
	for name, o := range map[string]options{"dark": {}, "light": {Light: true}, "phone": {Phone: true}} {
		t.Run(name, func(t *testing.T) {
			address, _ := guarded(t, newModel(t), rightKey)
			o.Path = "providers"
			r := open(t, o)
			r.Until("the page", `document.querySelector('.hop')`)
			r.Press("Escape", "c")
			r.Until("the search of the sheet", inDialog+` && `+focused(`e.matches('[role=dialog] .search input')`))
			r.take("connect-" + name)
			r.Type("custom")
			r.Press("ArrowDown")
			r.Until("the first hit", focused(`e.matches('.way')`))
			r.Press("Enter")
			r.Until("the address", focused(`e.type === 'url'`))
			r.Type(address)
			r.Press("Enter")
			r.Until("the ways", focused(`e.matches('.way')`))
			r.take("signin-ways-" + name)
			r.pick("API key")
			r.Until("the key field", focused(`e.type === 'password' && e.value === ''`))
			r.Type(wrongKey)
			r.Press("Enter")
			r.Until("the server's reason on the field", inDialog+`.querySelector('.f .e')?.innerText.toLowerCase().includes('key')`)
			r.Until("what was typed, marked", focused(`e.type === 'password' && e.value === `+quoted(wrongKey)+` && e.selectionStart === 0 && e.selectionEnd === e.value.length`))
			r.take("signin-refused-" + name)
			if n := len(listed(r).GetProviders()); n != 0 {
				t.Fatalf("A refused key left %d providers behind.", n)
			}
			r.Type(rightKey)
			r.Until("the reason gone once it is typed over", `!`+inDialog+`.querySelector('.f .e')`)
			r.Press("Enter")
			r.Until("the provider's page", `!`+inDialog+` && location.pathname.startsWith('/webapp/providers/') && document.querySelector('.account-row')`)
			if p := provider(r); !p.GetReady() || len(p.GetAccounts()) != 1 || p.GetAccounts()[0].GetStatus() != "ready" {
				t.Fatalf("The provider is not connected: %v", p)
			}
			r.Until("no notice", `true`)
			r.take("connected-" + name)

			// The key is nowhere on the page or in the browser once it is saved, and the sheet that replaces it starts empty.
			var all string
			r.Eval(everything, &all)
			if strings.Contains(all, rightKey) || strings.Contains(all, wrongKey) {
				t.Error("A key is still on the page or in the browser's storage.")
			}
			r.Reach("Replace the key")
			r.Press("Enter")
			r.Until("the sheet", inDialog)
			r.Until("the ways or the field", inDialog+`.querySelector('.way, input[type=password]')`)
			if r.Has("[role=dialog] .way") {
				r.pick("API key")
			}
			r.Until("an empty field", focused(`e.type === 'password' && e.value === ''`))
			r.Press("Escape")
			r.Until("no sheet", `!`+inDialog)
		})
	}
}

// chain returns the fallbacks the server has.
func chain(r *rig) []string {
	return icebath.ValueList(value(r, "agent.fallback_providers"))
}

// TestTheRoute chooses the model that answers first and changes the order of the others, by keyboard.
func TestTheRoute(t *testing.T) {
	var work, lab string
	r := open(t, options{Path: "providers", Prepare: func(r *rig) {
		work, lab = connected(r, newModel(t).URL, "Work gateway", rightKey), connected(r, newModel(t).URL, "Lab server", rightKey)
	}})
	r.Until("the route", `document.querySelector('.hop')`)
	r.Press("Escape", "r")
	r.Until("the focus on the route", focused(`e.matches('.main-hop')`))
	r.Press("Enter")
	r.Until("the models", focused(`e.matches('[role=dialog] .way')`))
	r.take("route-choose")
	r.pick("model-b")
	r.Eventually("the model that answers first", func() bool { return listed(r).GetPrimaryModel() == "model-b" })
	r.Until("it on the page, with the focus back", `!`+inDialog+` && document.querySelector('.main-hop').innerText.includes('model-b') && `+focused(`e.matches('.main-hop')`))
	for n := 1; n <= 2; n++ {
		r.Press("End")
		r.Until("the last one", focused(`e.matches('.hop.add')`))
		r.Press("Enter")
		r.Until("the models", focused(`e.matches('[role=dialog] .way')`))
		r.Press("Enter")
		r.Eventually("the fallback", func() bool { return len(chain(r)) == n })
		r.Until("it on the page", `!`+inDialog+` && document.querySelectorAll('.hop').length === `+strconv.Itoa(n+2))
	}
	before := chain(r)
	for _, name := range before {
		if by, _, _ := strings.Cut(name, ":"); by != work && by != lab {
			t.Fatalf("The server has the unknown fallback %s.", name)
		}
	}
	r.Press("End", "ArrowLeft", "Shift+ArrowLeft")
	r.Eventually("the other order", func() bool { now := chain(r); return len(now) == 2 && now[0] == before[1] && now[1] == before[0] })
	r.Until("the focus on what moved", focused(`e === document.querySelectorAll('.hop')[1]`))
	r.take("route")
	r.Press("Enter")
	r.Until("the menu", `document.querySelector('[role=menu]')`)
	r.take("route-menu")
	r.Press("Enter")
	r.Eventually("the first order again", func() bool { return slices.Equal(chain(r), before) })
	r.Until("the focus on it", focused(`e === document.querySelectorAll('.hop')[2]`))
	r.Press("Delete")
	r.Eventually("one fallback less", func() bool { return len(chain(r)) == 1 })
}

// TestAccounts goes through what can be done with the accounts of a provider and with the provider itself.
func TestAccounts(t *testing.T) {
	r := open(t, options{Prepare: func(r *rig) {
		connected(r, newModel(t).URL, "Work gateway", "sk-one-0123456789abcdef", "sk-two-0123456789abcdef")
	}})
	name := provider(r).GetName()
	r.Visit("providers/" + name)
	r.Until("the accounts", `document.querySelectorAll('.account-row').length === 2`)
	r.Press("Escape")
	accounts := func() []*providerv1.Account { return provider(r).GetAccounts() }
	second := accounts()[1].GetTitle()
	r.Reach("Try it later")
	r.Press("Enter")
	r.Eventually("the other order", func() bool { return accounts()[0].GetTitle() == second })
	r.ReachBack("Which account is used")
	r.Type("S")
	r.Eventually("the accounts in their order", func() bool { return !provider(r).GetPinned() })
	r.Until("it on the page", focused(`e.selectedOptions[0].innerText === 'Sequential'`))
	r.Press("ArrowDown")
	r.Eventually("the accounts to take turns", func() bool { return strings.Contains(value(r, "providers."+name+".account"), "@r") })
	r.Reach("Rename")
	r.Press("Enter")
	r.Until("the field", inDialog+` && `+focused(`e.value === `+quoted(second)))
	r.Clear()
	r.Type("Night shift")
	r.Press("Enter")
	r.Eventually("the new name", func() bool { return accounts()[0].GetTitle() == "Night shift" })
	r.See("Night shift")
	r.Reach("Take turns")
	was := accounts()[0].GetRotate()
	r.Press("Enter")
	r.Eventually("its turns", func() bool { return accounts()[0].GetRotate() != was })

	// The provider: what it says when it is asked, another name, off and on, and removing it after a question.
	more := func(steps ...string) {
		t.Helper()
		r.Reach("More for this provider")
		r.Press("Enter")
		r.Until("the menu", `document.querySelector('[role=menu]')`)
		r.Press(steps...)
	}
	r.Press("k")
	r.Until("what the check said", `document.querySelector('.prov-head .outcome')`)
	more("Enter")
	r.Until("the field", inDialog+` && `+focused(`e.value === 'Work gateway'`))
	r.Clear()
	r.Type("Office")
	r.Press("Enter")
	r.Eventually("the provider's new name", func() bool { return provider(r).GetDisplayName() == "Office" })
	r.Until("its page under the new name", `document.querySelector('h1').innerText === 'Office'`)
	item := func(title string) {
		t.Helper()
		more()
		for range 10 {
			if strings.HasPrefix(r.Focused(), title) {
				r.Press("Enter")
				return
			}
			r.Press("ArrowDown")
		}
		t.Fatalf("The menu has no %s.", title)
	}
	item("Turn it off")
	r.Eventually("the provider to be off", func() bool { return provider(r).GetDisabled() })
	r.Until("the page to say so", `document.querySelector('.prov-head .st').innerText.toLowerCase().includes('off')`)
	item("Turn it on")
	r.Eventually("the provider to be on", func() bool { return !provider(r).GetDisabled() })
	item("Remove the provider")
	r.Until("the question", inDialog+`?.innerText.includes('Remove Office?') && `+focused(`e.innerText === 'Cancel'`))
	r.take("provider-remove")
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no provider", func() bool { return len(listed(r).GetProviders()) == 0 })
	r.Until("the list of providers", `location.pathname === '/webapp/providers'`)
}

// TestLimitsOfAModel corrects a model. What is no number is refused on its field, and nothing is saved.
func TestLimitsOfAModel(t *testing.T) {
	r := open(t, options{Path: "providers?view=overrides", Prepare: func(r *rig) { connected(r, newModel(t).URL, "Lab server", rightKey) }})
	limits := func() []*providerv1.Limit {
		return ask(r, providerv1connect.NewProviderServiceClient(r.Conn).Limits, &providerv1.LimitsRequest{}).GetLimits()
	}
	r.See("Nothing is corrected")
	r.Until("the button that works", `[...document.querySelectorAll('.btn.go')].some(b => b.innerText.startsWith('Correct a model') && !b.disabled)`)
	r.Press("Escape", "n")
	r.Until("the provider", inDialog+` && `+focused(`e.matches('select')`))
	r.Reach("Model")
	r.Type("model-a")
	r.Press("Enter")
	r.Until("the fields", inDialog+`?.querySelectorAll('.limit-fields .f').length > 5 && `+focused(`e.matches('.limit-fields input, .limit-fields select')`))
	r.Reach("Context")
	r.Type("many")
	r.Reach("Longest whole request")
	r.Type("90")
	r.Press("Enter")
	r.Until("the refusal on the field", `[...document.querySelectorAll('.limit-fields .f')].find(f => f.innerText.startsWith('Context'))?.querySelector('.e')`)
	r.take("limits-refused")
	if len(limits()) != 0 || len(provider(r).GetModelTimeouts()) != 0 {
		t.Fatal("Something was saved although a field was wrong.")
	}
	r.ReachBack("Context")
	r.Clear()
	r.Type("65,536")
	r.Press("Enter")
	r.Eventually("the context window", func() bool {
		all := limits()
		return len(all) == 1 && all[0].GetContextWindow() == 65536 && all[0].GetModel() == "model-a"
	})
	r.Eventually("the time a request may take", func() bool { return provider(r).GetModelTimeouts()["model-a"].GetTimeoutSeconds() == 90 })
	r.Until("it in the list", `!`+inDialog+` && document.querySelector('.grid tbody tr[data-row]')?.innerText.includes('65,536')`)
	r.take("limits")
	r.Reach("model-a")
	r.Press("Delete")
	r.Until("the question", inDialog)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("nothing to be corrected", func() bool { return len(limits()) == 0 && len(provider(r).GetModelTimeouts()) == 0 })
	r.See("Nothing is corrected")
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

// TestTheRelay gives an app a key with a limit, uses it as the app does, and takes it back.
func TestTheRelay(t *testing.T) {
	m := newModel(t)
	at := freePort(t)
	r := open(t, options{Path: "relay", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		setValue(r, "relay.address", strconv.Quote(at))
	}})
	status := func() *relayv1.StatusResponse {
		return ask(r, relayv1connect.NewRelayServiceClient(r.Conn).Status, &relayv1.StatusRequest{})
	}
	asApp := func(key string) int {
		request, err := http.NewRequest(http.MethodGet, status().GetBaseUrl()+"/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+key)
		got, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
		if err != nil {
			t.Fatal(err)
		}
		got.Body.Close()
		return got.StatusCode
	}
	shownKey := func() string {
		t.Helper()
		r.Until("the key", inDialog+`?.querySelector('pre.key')`)
		var key string
		r.Eval(inDialog+`.querySelector('pre.key').innerText`, &key)
		return key
	}
	// The server refuses to turn sharing on until the person agreed to its words.
	r.Allow("400")
	r.See("No app has a key yet")
	r.Press("Escape")

	// Turning it on asks in the server's words, and no leaves it off.
	r.Reach("Relay")
	for !strings.HasPrefix(r.Focused(), "Relay") || !r.Has(".sw:focus") {
		r.Press("Tab")
	}
	r.Press("Space")
	r.Until("the question", inDialog+`?.innerText.length > 60`)
	r.take("relay-consent")
	r.Press("Escape")
	r.Until("no question", `!`+inDialog)
	if status().GetEnabled() {
		t.Fatal("The relay is on although the person said no.")
	}
	r.Press("Space")
	r.Until("the question", inDialog)
	r.ReachBack("Go on")
	r.Press("Enter")
	r.Eventually("the relay to listen", func() bool { return status().GetListening() })

	// A limit that is no number is refused on its field. It is never read as no limit.
	r.Press("n")
	r.Until("the name", inDialog+` && `+focused(`e.placeholder === 'editor'`))
	r.Type("editor")
	r.Reach("Requests a minute")
	for _, wrong := range []string{"6O", "-5", "1.5", "0", "ten"} {
		r.Clear()
		r.Type(wrong)
		r.Press("Enter")
		r.Until("the refusal of "+wrong, inDialog+`?.querySelector('.f .e')?.innerText.includes('whole number')`)
		if len(status().GetClients()) != 0 {
			t.Fatalf("The limit %q made an app with the limit %d.", wrong, status().GetClients()[0].GetLimit())
		}
	}
	r.take("relay-limit-refused")
	r.Clear()
	r.Type("7")
	r.Press("Enter")
	first := shownKey()
	r.Eventually("the app", func() bool {
		all := status().GetClients()
		return len(all) == 1 && all[0].GetName() == "editor" && all[0].GetLimit() == 7
	})
	if got := asApp(first); got != http.StatusOK {
		t.Fatalf("The relay answered the new key with %d.", got)
	}
	r.Reach("I have it")
	r.Press("Enter")
	r.Until("no key on the page", `!`+inDialog+` && !document.documentElement.outerHTML.includes(`+quoted(first)+`)`)

	// Another limit, a new key, and the end.
	r.Reach("editor")
	r.Press("e")
	r.Until("the limit", inDialog+` && `+focused(`e.value === '7'`))
	r.Clear()
	r.Type("12")
	r.Press("Enter")
	r.Eventually("the new limit", func() bool { return status().GetClients()[0].GetLimit() == 12 })
	r.Until("no sheet", `!`+inDialog)
	r.Reach("Give it a new key")
	r.Press("Enter")
	r.Until("the question", inDialog)
	r.ReachBack("Give a new key")
	r.Press("Enter")
	second := shownKey()
	if asApp(first) != http.StatusUnauthorized || asApp(second) != http.StatusOK {
		t.Fatal("The first key should be refused and the second one taken.")
	}
	r.Press("Escape")
	r.Until("no key", `!`+inDialog)
	r.Reach("editor")
	r.Press("Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Remove editor?')`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no app", func() bool { return len(status().GetClients()) == 0 })
	if got := asApp(second); got != http.StatusUnauthorized {
		t.Fatalf("The relay answered a removed app with %d.", got)
	}
}

// TestSetupLeadsToAModel takes the step of first-run setup that needs a model, from its page to a model the server has.
func TestSetupLeadsToAModel(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "setup"})
	r.See("The agent cannot reply yet")
	r.Press("Escape")
	r.Until("the step", `[...document.querySelectorAll('.steprow')].some(e => e.innerText.startsWith('Model'))`)
	r.Eval(`[...document.querySelectorAll('.steprow')].find(e => e.innerText.startsWith('Model')).focus()`, nil)
	var isOpen bool
	if r.Eval(focused(`e.getAttribute('aria-expanded') === 'true'`), &isOpen); !isOpen {
		r.Press("Enter")
	}
	// The step uses the editor this place brought: it opens the sheet right there.
	r.Within(4*patience, "the editor in the step", `[...document.querySelectorAll('.setupstep.open .stepbody button')].some(b => b.innerText === 'Choose the model')`)
	r.Reach("Choose the model")
	r.Press("Enter")
	r.Until("the sheet over setup", focused(`e.matches('[role=dialog] .search input')`)+` && location.pathname === '/webapp/setup'`)
	r.take("setup-sheet")
	r.Press("Escape")
	r.Until("setup again", `!`+inDialog)
	// The step reads the settings first. Its link leads to the page that has the model, whatever else stands beside it.
	var link string
	r.Within(4*patience, "the way to the page of the step", `document.querySelector('.setupstep.open .stepbody a.btn')`)
	r.Eval(`document.querySelector('.setupstep.open .stepbody a.btn').innerText`, &link)
	r.Reach(link)
	r.Press("Enter")
	r.Until("the route, with the focus on the model that is missing", focused(`e.matches('.main-hop')`))
	r.Press("Enter")
	r.Until("what can be connected", focused(`e.matches('[role=dialog] .search input')`))
	r.Type("custom")
	r.Until("the hits", inDialog+`.querySelectorAll('.way').length < 4`)
	r.Press("Enter")
	r.Until("the address", focused(`e.type === 'url'`))
	r.Type(m.URL)
	r.Press("Enter")
	r.pick("Connect without a key")
	r.Until("the models", focused(`e.matches('.way')`)+` && `+inDialog+`.innerText.includes('model-b')`)
	r.Press("Enter")
	r.Eventually("the model", func() bool { return listed(r).GetPrimaryModel() != "" })
	r.Until("no sheet", `!`+inDialog)
	r.Press("Escape")
	r.Until("setup again, which can reply now", `location.pathname === '/webapp/setup' && document.body.innerText.includes('The agent can reply.')`)
}

// TestModelsOfAProvider switches a model off, uses what is known about another one, and changes what a setting of the provider holds.
func TestModelsOfAProvider(t *testing.T) {
	r := open(t, options{Prepare: func(r *rig) {
		registry(r)
		priced(r, connected(r, newModel(t).URL, "Lab server", rightKey))
	}})
	name := provider(r).GetName()
	r.Visit("providers/" + name + "?tab=models")
	r.Until("the models", `document.querySelectorAll('.grid .sw').length === 2`)
	r.Until("the focus on the part that shows", focused(`e.getAttribute('role') === 'tab' && e.innerText.startsWith('Models')`))
	r.Visit("providers/" + name + "?tab=accounts")
	r.Until("the focus on the other part", focused(`e.getAttribute('role') === 'tab' && e.innerText.startsWith('Accounts')`))
	r.Visit("providers/" + name + "?tab=models")
	r.Until("the focus on the models again", focused(`e.getAttribute('role') === 'tab' && e.innerText.startsWith('Models')`))
	r.Press("Escape")
	r.Reach("Offer model-b")
	r.Press("Space")
	r.Eventually("model-a alone", func() bool { return slices.Equal(provider(r).GetModels(), []string{"model-a"}) })
	r.Until("the switch off, with the focus on it", focused(`e.getAttribute('aria-checked') === 'false' && !e.hasAttribute('aria-disabled')`))
	r.Press("Space")
	r.Eventually("both of them", func() bool { return len(provider(r).GetModels()) != 1 })
	r.Visit("providers?view=catalog")
	r.Until("the search", focused(`e.matches('.page:not([hidden]) .search input')`))
	r.Type("model-b")
	r.Until("one hit", `document.querySelectorAll('.page:not([hidden]) .grid tr[data-row]').length === 1`)
	r.Press("ArrowDown", "Enter")
	r.Until("what is known about it", inDialog+`?.innerText.includes('$0.50 in and $1.50 out')`)
	r.take("model-sheet")
	r.Reach("Default of its provider")
	r.Press("Enter")
	r.Eventually("the default of the provider", func() bool { return provider(r).GetDefaultModel() == "model-b" })
	r.ReachBack("Let it answer first")
	r.Press("Enter")
	r.Eventually("it to answer first", func() bool { return listed(r).GetPrimaryModel() == "model-b" })
	r.Until("the sheet to say so", inDialog+`.innerText.includes('It answers first')`)
	r.Press("Escape")
	r.Until("no sheet", `!`+inDialog)

	// A setting the provider's service keeps is changed in its row like any other, through the method the server names for it.
	r.Visit("providers/" + name + "?tab=settings&setting=providers." + name + ".title")
	r.Until("the open row", `document.querySelector('.set.open')`)
	r.Until("the focus on it", focused(`e.closest('.set.open')`))
	for !r.Has(".set.open input:focus") {
		r.Press("Tab")
	}
	r.Clear()
	r.Type("Bench")
	r.Press("Enter")
	r.Eventually("the new name", func() bool { return provider(r).GetDisplayName() == "Bench" })
}

// TestCodexAndTheProxy switches a provider to the Codex program and back, and turns the sign-in proxy on only after the person agreed.
func TestCodexAndTheProxy(t *testing.T) {
	aCodexProgram(t)
	at := freePort(t)
	r := open(t, options{Path: "providers?view=codex", Prepare: func(r *rig) {
		connected(r, newModel(t).URL, "Lab server", rightKey)
		setValue(r, "signin_proxy.address", strconv.Quote(at))
	}})
	r.Allow("400")
	through := func() bool {
		return ask(r, codexappserverv1connect.NewCodexAppServiceClient(r.Conn).Status, &codexappserverv1.StatusRequest{}).GetProviders()[0].GetOn()
	}
	r.See("Codex 0.180.0")
	r.Press("Escape")
	for _, on := range []bool{true, false} {
		r.Reach("Run Lab server through Codex")
		r.Press("Space")
		r.Eventually("the other way", func() bool { return through() == on })
		r.Until("the switch", `document.querySelector('.codex .sw').getAttribute('aria-checked') === '`+strconv.FormatBool(on)+`' && !document.querySelector('.codex .sw').hasAttribute('aria-disabled')`)
	}
	proxy := func() *proxyv1.StatusResponse {
		return ask(r, proxyv1connect.NewSignInProxyServiceClient(r.Conn).Status, &proxyv1.StatusRequest{})
	}
	r.Visit("relay?tab=proxy")
	r.Until("the proxy", `document.querySelector('.page:not([hidden]) .sw')`)
	for !r.Has(".sw[aria-label='Sign-in proxy']:focus") {
		r.Press("Tab")
	}
	r.Press("Space")
	r.Until("the server's own question", inDialog+`?.innerText.includes('terms')`)
	r.take("proxy-consent")
	r.Press("Escape")
	r.Until("no question", `!`+inDialog)
	if proxy().GetEnabled() {
		t.Fatal("The proxy is on although the person said no.")
	}
	r.Press("Space")
	r.Until("the question", inDialog)
	r.ReachBack("Go on")
	r.Press("Enter")
	r.Eventually("the proxy to be on", func() bool { return proxy().GetEnabled() })
}

// TestAnotherAddressAndAKeyFromACommand moves a provider to another server, which gets no key it was not given for, and adds an account whose key a
// command prints.
func TestAnotherAddressAndAKeyFromACommand(t *testing.T) {
	const otherKey = "sk-other-0123456789abcdef"
	first, _ := guarded(t, newModel(t), rightKey)
	second, _ := guarded(t, newModel(t), otherKey)
	r := open(t, options{Prepare: func(r *rig) { connected(r, first, "Work gateway", rightKey) }})
	r.Visit("providers/" + provider(r).GetName())
	r.Until("the account", `document.querySelector('.account-row')`)
	r.Press("Escape")
	item := func(title string) {
		t.Helper()
		r.Reach("More for this provider")
		r.Press("Enter")
		r.Until("the menu", `document.querySelector('[role=menu]')`)
		for range 10 {
			if strings.HasPrefix(r.Focused(), title) {
				r.Press("Enter")
				return
			}
			r.Press("ArrowDown")
		}
		t.Fatalf("The menu has no %s.", title)
	}
	item("Change the address")
	r.Until("the address", focused(`e.type === 'url' && e.value === `+quoted(first)))
	r.Clear()
	r.Type(second)
	r.Press("Enter")
	r.Until("the question for its key", inDialog+`?.querySelector('input[type=password]')`)
	if got := provider(r).GetBaseUrl(); got != first {
		t.Fatalf("The address is %s before the key for it was given.", got)
	}
	r.take("provider-address")
	r.Reach("Key for the new address")
	r.Type(otherKey)
	r.Press("Enter")
	r.Eventually("the new address", func() bool { return provider(r).GetBaseUrl() == second })
	r.Until("no sheet", `!`+inDialog)
	item("Take the key from a command")
	r.Until("the command", focused(`e.placeholder.startsWith('pass ')`))
	r.Type("echo " + otherKey)
	r.Reach("Name of the account")
	r.Type("From a command")
	r.Press("Enter")
	r.Eventually("the account", func() bool {
		return slices.ContainsFunc(provider(r).GetAccounts(), func(a *providerv1.Account) bool {
			return a.GetTitle() == "From a command" && a.GetKeyCmd() != ""
		})
	})
}
