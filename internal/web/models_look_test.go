package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1/relayv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// connected gives the profile a provider at address with an account for each key, and returns its name.
func connected(r *rig, address, title string, keys ...string) string {
	r.t.Helper()
	service := providerv1connect.NewProviderServiceClient(r.Conn)
	name := ask(r, service.Add, &providerv1.AddRequest{Spec: "custom", Title: title, BaseUrl: address}).GetProvider().GetName()
	for i, key := range keys {
		ask(r, service.Connect, &providerv1.ConnectRequest{Provider: name, Title: []string{"Work", "Home"}[i], Fields: map[string]string{"api_key": key}})
	}
	return name
}

// setValue saves a setting, written in YAML.
func setValue(r *rig, key, value string) {
	r.t.Helper()
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: key, Value: value, Consented: true})
}

// prepared waits for the server before there is a window, where Eventually has nothing to take a picture of.
func (r *rig) prepared(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(2 * patience); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	r.t.Fatalf("The server never had %s.", what)
}

// registry has the server read what models cost and can do from a stand-in for the registry of models. It goes before the first provider, whose list of
// models asks the registry.
func registry(r *rig) {
	r.t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"openai":{"id":"openai","name":"Registry","models":{
			"model-a":{"id":"model-a","name":"Model A","tool_call":true,"reasoning":true,"attachment":true,"modalities":{"input":["text","image"],"output":["text"]},"limit":{"context":200000,"output":64000},"cost":{"input":3,"output":15,"cache_read":0.3}},
			"model-b":{"id":"model-b","name":"Model B","tool_call":true,"modalities":{"input":["text"],"output":["text"]},"limit":{"context":128000,"output":16000},"cost":{"input":0.5,"output":1.5}}}}}`))
	}))
	r.t.Cleanup(server.Close)
	setValue(r, "models.dev_url", server.URL)
}

// priced takes what the models of a provider cost from the registry, and waits until the server knows it.
func priced(r *rig, provider string) {
	r.t.Helper()
	service := providerv1connect.NewProviderServiceClient(r.Conn)
	setValue(r, "providers."+provider+".catalog_provider", "openai")
	ask(r, service.Models, &providerv1.ModelsRequest{Provider: provider, Refresh: true})
	r.prepared("the prices", func() bool {
		all := ask(r, service.Models, &providerv1.ModelsRequest{Provider: provider}).GetDetails()
		return len(all) > 0 && all[0].GetInputPrice() != ""
	})
}

// stocked fills a server with what the pages of the Models place show: two providers, a route, a conversation, an override and an app.
func stocked(t *testing.T, r *rig) (first, second string) {
	service := providerv1connect.NewProviderServiceClient(r.Conn)
	registry(r)
	first = connected(r, newModel(t).URL, "Work gateway", "sk-one-0123456789abcdef", "sk-two-0123456789abcdef")
	second = connected(r, newModel(t).URL, "Lab server", "sk-lab-0123456789abcdef")
	ask(r, service.SetPrimary, &providerv1.SetPrimaryRequest{Provider: first, Model: "model-a"})
	setValue(r, "agent.fallback_providers", "["+second+":model-b, "+first+":model-b]")
	ask(r, service.SetLimit, &providerv1.SetLimitRequest{Limit: &providerv1.Limit{Provider: second, Model: "model-a", ContextWindow: 65536}})
	ask(r, relayv1connect.NewRelayServiceClient(r.Conn).AddClient, &relayv1.AddClientRequest{Name: "editor", Limit: 60})
	priced(r, first)
	for range 3 {
		begin(r, "Say hello.")
	}
	r.prepared("what the conversations used", func() bool { return insights(r).GetCalls() >= 3 })
	return first, second
}

// anonymous takes the person's name in a command and the names of the graphics cards out of what the page shows, for a picture. The harness gives the
// computer another name itself.
func (r *rig) anonymous() {
	r.t.Helper()
	names := map[string]string{}
	if user := os.Getenv("USER"); user != "" {
		names[user+"@"] = "me@"
	}
	for _, gpu := range ask(r, llamacppv1connect.NewLocalModelsServiceClient(r.Conn).Overview, &llamacppv1.OverviewRequest{}).GetGpus() {
		names[gpu.GetName()] = "Graphics card"
	}
	for from, to := range names {
		r.Eval(`(() => { for (const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); w.nextNode();) if (w.currentNode.data.includes(`+quoted(from)+`)) w.currentNode.data = w.currentNode.data.replaceAll(`+quoted(from)+`, `+quoted(to)+`) })()`, nil)
	}
}

func insights(r *rig) *sessionsv1.InsightsResponse {
	r.t.Helper()
	return ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Insights, &sessionsv1.InsightsRequest{Days: 30})
}

// TestUsageAddsUp reads what the conversations cost from the page and compares it with the server.
func TestUsageAddsUp(t *testing.T) {
	r := open(t, options{Path: "usage", Prepare: func(r *rig) { stocked(t, r) }})
	if insights(r).GetCost() <= 0 {
		t.Fatalf("The server has no price for the calls: %v", insights(r))
	}
	r.Press("Escape")
	r.Until("the cost", `document.querySelector('.stat .big')?.innerText === `+quoted(fmt.Sprintf("$%.3f", insights(r).GetCost())))
	r.Until("the calls", `[...document.querySelectorAll('.stat .big')][3].innerText === `+quoted(fmt.Sprint(insights(r).GetCalls())))
	r.Until("the days", `document.querySelectorAll('.usage-charts .chart').length >= 2`)
	r.Reach("As a table")
	r.Press("Enter")
	r.Until("the same as a table", `document.querySelector('.charttable tbody tr:last-child td:last-child').innerText !== '$0.00'`)
	r.take("usage-table")
	r.ReachBack("30 days")
	r.Press("ArrowLeft", "Space")
	r.Until("a week", `document.querySelectorAll('.charttable tbody tr').length === 7 || document.querySelectorAll('.usage-charts .chart')[0]?.querySelectorAll('g.d').length === 7`)
}

// take takes a picture without those names. A page of a sign-in that opened in a tab of its own stands before the window, and the
// browser draws only the tab in front.
func (r *rig) take(name string) {
	r.t.Helper()
	r.must(r.b.call(r.session, "Page.bringToFront", nil, nil))
	r.anonymous()
	r.Shot(name)
}

// modelPages are the pages of the Models place and the parts of them, with what shows once each is ready.
var modelPages = []struct{ name, path, ready string }{
	{"providers", "providers", `document.querySelectorAll('.hop').length > 3 && document.querySelectorAll('.grid tbody tr[data-row]').length > 10`},
	{"catalog", "providers?view=catalog", `document.querySelectorAll('.grid tbody tr[data-row]').length > 3`},
	{"overrides", "providers?view=overrides", `document.querySelector('.grid tbody tr[data-row]')`},
	{"codex", "providers?view=codex", `document.querySelector('.codex .account .acts')`},
	{"settings", "providers?view=settings", `document.querySelectorAll('.set').length > 5`},
	{"provider", "providers/work-gateway", `document.querySelectorAll('.account-row').length > 1`},
	{"provider-models", "providers/work-gateway?tab=models", `document.querySelector('.grid .sw')`},
	{"provider-settings", "providers/work-gateway?tab=settings", `document.querySelector('.set')`},
	{"local", "local-models", `document.querySelector('.serverbar')`},
	{"local-engine", "local-models?tab=engine", `document.querySelector('.rung')`},
	{"usage", "usage", `document.querySelector('.usage-top .big')`},
	{"usage-when", "usage?tab=when", `document.querySelectorAll('.usage-tabs .chart').length > 1`},
	{"relay", "relay", `document.querySelector('.srv')`},
	{"proxy", "relay?tab=proxy", `document.querySelector('.rung')`},
}

// TestModelsLook draws every page of the Models place in the dark, in the light and on a phone, and looks for what is wrong with each.
func TestModelsLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			aCodexProgram(t)
			as.Path = "providers"
			as.Prepare = func(r *rig) { stocked(t, r) }
			r := open(t, as.options)
			r.Until("the providers", `document.querySelector('.hop')`)
			r.Press("Escape")
			for _, page := range modelPages {
				r.Visit(page.path)
				r.Until(page.name, page.ready+` && !document.querySelector('.page:not([hidden]) .skel')`)
				r.take("look-" + as.name + "-" + page.name)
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
