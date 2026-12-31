package web

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
)

// wiringCatalog points the server at a catalog of the test's own, with an entry for each manifest.
func wiringCatalog(r *rig, manifests map[string]string) {
	r.t.Helper()
	dir := filepath.Join(filepath.Dir(r.Dir), "catalog")
	for name, text := range manifests {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "manifest.yaml"), []byte(text), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "tools.mcp.catalog_dir", Value: dir, Consented: true})
}

// wiringServer returns the server called name as the server lists it, nil when there is none.
func wiringServer(r *rig, name string) *mcpv1.Server {
	r.t.Helper()
	for _, s := range ask(r, mcpv1connect.NewMcpServiceClient(r.Conn).List, &mcpv1.ListRequest{}).GetServers() {
		if s.GetName() == name {
			return s
		}
	}
	return nil
}

const wiringPage = `document.querySelector('.page:not([hidden])')`

// TestToolboxMcpFromTheCatalog adds a server from the catalog that needs a key, turns one of its tools off, sees that the agent no longer has it,
// changes the key without seeing it, and removes the server.
func TestToolboxMcpFromTheCatalog(t *testing.T) {
	issues := wiringNewMCP(t, &wiringMCP{Key: "key-one"})
	m := newModel(t)
	r := open(t, options{Path: "mcp", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		wiringCatalog(r, map[string]string{
			"issues": "manifest_version: 1\nname: issues\ndescription: Issues, projects and comments\nsource: https://docs.example.test/issues\ntransport:\n  type: http\n  url: " + issues.URL + "\nauth:\n  type: api_key\n  env:\n    - name: MCP_ISSUES_API_KEY\n      prompt: Your API key, made under Settings and API keys\n      required: true\n      secret: true\n",
			"notes":  "manifest_version: 1\nname: notes\ndescription: Pages and databases\nsource: https://docs.example.test/notes\ntransport:\n  type: http\n  url: https://notes.example.test/mcp\nauth:\n  type: oauth\n",
		})
	}})
	client := mcpv1connect.NewMcpServiceClient(r.Conn)
	r.Until("the empty page", wiringPage+`?.innerText.includes('No server yet')`)
	r.Press("Escape")
	r.Shot("mcp-empty")

	r.Press("a")
	r.Until("the catalog", inDialog+`?.querySelectorAll('.pick').length === 2 && document.activeElement.matches('.in.w-big')`)
	r.Shot("mcp-catalog")
	r.Type("iss")
	r.Until("the one that fits", inDialog+`.querySelectorAll('.pick').length === 1`)
	r.Press("ArrowDown")
	r.Until("the focus on it", `document.activeElement.matches('.pick')`)
	r.Press("Enter")
	r.Until("its key field", inDialog+` && document.activeElement.type === 'password'`)
	r.See("Your API key, made under Settings and API keys")
	r.Shot("mcp-entry")
	// The settings it would get name the key and do not hold it.
	r.Type("key-one")
	r.Reach("More")
	r.Press("Enter")
	r.Reach("Show the settings it gets")
	r.Press("Enter")
	r.Until("the settings", inDialog+`.querySelector('pre.code')?.innerText.includes('${MCP_ISSUES_API_KEY}')`)
	r.Reach("Add it")
	r.Press("Enter")
	r.Eventually("the server", func() bool { return wiringServer(r, "issues") != nil })
	r.Until("the server on the page", `!`+inDialog+` && location.pathname === '/webapp/mcp/issues' && document.querySelector('.page:not([hidden]) .dh h2').innerText === 'issues'`)
	r.Eventually("the connection", func() bool { return wiringServer(r, "issues").GetState() == "connected" })
	r.Until("its tools", wiringPage+`.querySelectorAll('.grid tbody tr[data-row]').length === 5`)
	r.Shot("mcp")
	if r.Shows("key-one") {
		t.Error("The page shows the key.")
	}

	// One tool off.
	r.Reach("Filter tools")
	r.Press("ArrowDown")
	r.Until("the first tool", `document.activeElement.matches('tr[data-row]') && document.activeElement.innerText.includes('delete_issue')`)
	r.Press("Space")
	r.Eventually("the tool off", func() bool {
		got := ask(r, client.Probe, &mcpv1.ProbeRequest{Name: "issues", Live: true})
		i := slices.IndexFunc(got.GetTools(), func(tool *mcpv1.ToolSummary) bool { return tool.GetName() == "delete_issue" })
		return i >= 0 && !got.GetTools()[i].GetEnabled()
	})
	r.Until("the switch", `document.activeElement.querySelector('[role=switch]').getAttribute('aria-checked') === 'false'`)
	r.Shot("mcp-tool-off")
	have := wiringOffered(r, "after the switch")
	if !slices.ContainsFunc(have, func(name string) bool { return strings.HasSuffix(name, "list_issues") }) || slices.ContainsFunc(have, func(name string) bool { return strings.HasSuffix(name, "delete_issue") }) {
		t.Errorf("The agent has these tools: %q", have)
	}

	// The key is replaced without being shown.
	issues.Key = "key-two"
	r.Visit("mcp?tab=values")
	r.Until("the value", wiringPage+`.querySelector('.grid tbody tr[data-row]')?.innerText.includes('kept here')`)
	r.Shot("mcp-values")
	r.Reach("MCP_ISSUES_API_KEY")
	r.Press("Enter")
	r.Until("the field", inDialog+` && document.activeElement.type === 'password' && document.activeElement.value === ''`)
	r.Type("key-two")
	r.Press("Enter")
	r.Until("the dialog gone", `!`+inDialog)
	r.Eventually("the new key at work", func() bool { return ask(r, client.Probe, &mcpv1.ProbeRequest{Name: "issues"}).GetOk() })

	// Removing asks, with the harmless button in reach of Enter.
	r.Visit("mcp/issues")
	r.Until("the server", `document.querySelector('.page:not([hidden]) .dh h2')?.innerText === 'issues'`)
	r.ReachBack("issues")
	r.Press("Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Remove issues?') && document.activeElement.innerText === 'Cancel'`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no server", func() bool { return wiringServer(r, "issues") == nil })
	r.Until("the empty page", wiringPage+`?.innerText.includes('No server yet')`)
}

// wiringOffered returns the names of the tools a new session on the server's computer is offered.
func wiringOffered(r *rig, when string) []string {
	r.t.Helper()
	place := "local"
	got := ask(r, toolsv1connect.NewToolServiceClient(r.Conn).List, &toolsv1.ListRequest{Place: &place})
	if len(got.GetOffered()) == 0 {
		r.t.Fatalf("No tool is offered %s. The places are %v.", when, got.GetPlaces())
	}
	return got.GetOffered()
}

// TestToolboxMcpByHand adds servers a person writes themselves: one that does not start, one at an address that wants a key, and one from a pasted
// configuration that lacks a value. Everything typed stays when the server says no.
func TestToolboxMcpByHand(t *testing.T) {
	r := open(t, options{Path: "mcp"})
	// The settings that are no JSON are refused.
	r.Allow("McpService/Check")
	keyed := wiringNewMCP(t, &wiringMCP{Key: "key-one"})
	plain := wiringNewMCP(t, &wiringMCP{})
	client := mcpv1connect.NewMcpServiceClient(r.Conn)
	r.Until("the empty page", wiringPage+`?.innerText.includes('No server yet')`)
	r.Press("Escape", "a")
	r.Until("the field", inDialog+` && document.activeElement.matches('.in.w-big')`)
	r.Type("no-such-program-here --serve 'two words'")
	r.Until("the command taken apart", inDialog+`.querySelector('.kv')?.innerText.includes('two words') && `+inDialog+`.innerText.includes('A command.')`)
	r.Shot("mcp-add")
	r.Press("Tab")
	r.Until("a name", `document.activeElement.value === 'no-such-program-here' || document.activeElement.value === 'two-words'`)
	r.Clear()
	r.Type("broken")
	r.Press("Enter")
	r.Until("the failure", inDialog+`?.querySelector('.outcome.bad')?.innerText.includes('broken')`)
	r.Until("what was typed", inDialog+`.querySelector('.in.w-big').value.startsWith('no-such-program-here') && document.activeElement.value === 'broken'`)
	r.Shot("mcp-add-failed")
	if wiringServer(r, "broken") != nil {
		t.Error("A server that did not start was saved.")
	}
	r.Reach("Save it turned off")
	r.Press("Enter")
	r.Eventually("the server, turned off", func() bool { s := wiringServer(r, "broken"); return s != nil && !s.GetEnabled() })
	r.Until("it on the page", `!`+inDialog+` && document.querySelector('.page:not([hidden]) .dh h2')?.innerText === 'broken'`)

	// A test of it says what went wrong and what to do.
	r.Press("t")
	r.Until("the failed test", wiringPage+`.querySelector('.d .outcome.bad')`)
	r.Shot("mcp-failed")

	// The address wants to know who asks, and the field for the key comes.
	r.Press("a")
	r.Until("the field", inDialog+` && document.activeElement.matches('.in.w-big')`)
	r.Type(keyed.URL)
	r.Until("an address", inDialog+`.innerText.includes('An address.')`)
	r.Press("Tab")
	r.Clear()
	r.Type("keyed")
	r.Press("Enter")
	r.Until("the field for the key", inDialog+`?.querySelector('input[type=password]') && `+inDialog+`.querySelector('.outcome.bad')`)
	r.Reach("Key or token")
	r.Type("key-one")
	r.Press("Enter")
	r.Eventually("the keyed server at work", func() bool { s := wiringServer(r, "keyed"); return s.GetEnabled() && s.GetState() == "connected" })
	r.Until("it on the page", `!`+inDialog+` && document.querySelector('.page:not([hidden]) .dh h2')?.innerText === 'keyed'`)
	if r.Shows("key-one") {
		t.Error("The page shows the key.")
	}
	if r.Has(".d .outcome.bad") {
		t.Error("The failure of the server before stands on this one.")
	}

	// A pasted configuration. Its settings name a value nobody gave yet, so the page asks for it.
	r.Press("a")
	r.Until("the field", inDialog+` && document.activeElement.matches('.in.w-big')`)
	r.Type(`{"mcpServers":{"pasted":{"url":"` + keyed.URL + `","headers":{"Authorization":"Bearer ${PASTED_KEY}"}},"open":{"url":"` + plain.URL + `"}}}`)
	r.Until("both servers", inDialog+`.querySelectorAll('.kv dt').length === 2`)
	r.Shot("mcp-pasted")
	r.Reach("Save")
	r.Press("Enter")
	r.Eventually("both servers", func() bool { return wiringServer(r, "pasted") != nil && wiringServer(r, "open") != nil })
	r.Until("what it lacks", `document.querySelector('.page:not([hidden]) .dh h2')?.innerText === 'pasted' && `+wiringPage+`.querySelector('.ask')?.innerText.includes('PASTED_KEY')`)
	r.Shot("mcp-needs-value")
	r.Reach("PASTED_KEY")
	r.Type("key-one")
	r.Press("Enter")
	r.Eventually("the value at work", func() bool { return wiringServer(r, "pasted").GetState() == "connected" })
	r.Until("nothing asked any more", `!`+wiringPage+`.querySelector('.ask')`)
	if got := ask(r, client.HasValue, &mcpv1.HasValueRequest{Name: "PASTED_KEY"}); !got.GetSet() {
		t.Error("The server does not have the value.")
	}

	// Its settings by hand: what the server refuses stays, with the reason.
	r.Reach("Tools")
	r.Press("ArrowRight", "ArrowRight", "Space")
	r.Reach("Settings, as JSON")
	r.Clear()
	r.Type(`{"url": 5`)
	r.Reach("Check them")
	r.Press("Enter")
	r.Until("the refusal", wiringPage+`.querySelector('.tabbody .outcome.bad, .tabbody .e')?.innerText.length > 5`)
	r.Shot("mcp-configuration")

	// Another way to reach it.
	r.Visit("mcp/open?part=connection")
	r.Until("how it is reached", wiringPage+`.querySelector('.dh h2')?.innerText === 'open' && `+wiringPage+`.querySelector('input[type=url]')`)
	r.Shot("mcp-connection")
	r.Reach("Address")
	r.Clear()
	r.Type(plain.URL + "?v=2")
	r.Press("Enter")
	r.Eventually("the new address", func() bool { return strings.HasSuffix(wiringServer(r, "open").GetUrl(), "?v=2") })

	// All tools but a pattern.
	r.Visit("mcp/open?part=tools")
	r.Until("its tools", wiringPage+`.querySelectorAll('.grid tbody tr[data-row]').length === 5`)
	r.Reach("By pattern")
	r.Press("Enter")
	r.Reach("Tool names, one per line")
	r.Type("*_issue")
	r.Reach("Save the patterns")
	r.Press("Enter")
	r.Eventually("the filter", func() bool { return slices.Equal(wiringServer(r, "open").GetInclude(), []string{"*_issue"}) })

	// Reconnecting asks, in the words of the server.
	r.ReachBack("Reconnect")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('prompt cache')`)
	r.ReachBack("Reconnect")
	r.Press("Enter")
	r.Until("how it went", wiringPage+`.querySelector('.w-pagesaid')?.innerText.includes('connected')`)
	r.Visit("mcp?tab=serve")
	r.Until("where other programs reach it", wiringPage+`.querySelector('.tabbody .facts') && `+wiringPage+`.querySelector('.grid tbody tr[data-row]')`)
	r.Shot("mcp-serve")
	r.Visit("mcp?tab=events")
	r.See("The agent follows no events")
	r.Visit("mcp?tab=connections")
	r.See("Nothing asks to be connected")
}

// TestToolboxMcpSignIn adds a server that wants a sign-in. The sheet opens in the dialog, and the server is there once the person agreed.
func TestToolboxMcpSignIn(t *testing.T) {
	agree := make(chan struct{})
	vendor := wiringNewMCP(t, &wiringMCP{Key: "token-a", OAuth: true, Agree: agree})
	r := open(t, options{Path: "mcp", Prepare: func(r *rig) {
		wiringCatalog(r, map[string]string{"desk": "manifest_version: 1\nname: desk\ndescription: Tickets and answers\nsource: https://docs.example.test/desk\ntransport:\n  type: http\n  url: " + vendor.URL + "\nauth:\n  type: oauth\n"})
	}})
	r.Until("the empty page", wiringPage+`?.innerText.includes('No server yet')`)
	r.Press("Escape", "a")
	r.Until("the catalog", inDialog+`?.querySelectorAll('.pick').length === 1`)
	r.Type("desk")
	r.Press("Enter")
	r.Until("the entry", inDialog+`?.querySelector('.w-entry-name')?.innerText === 'desk'`)
	r.Reach("Sign in and add it")
	r.Press("Enter")
	r.Until("the sign-in", inDialog+`?.querySelector('.signin a[href], .signin button') && `+inDialog+`.innerText.includes('127.0.0.1')`)
	r.Shot("mcp-sign-in")
	if wiringServer(r, "desk") != nil {
		t.Error("The server was saved before the sign-in.")
	}
	close(agree)
	if vendor.Asked() == 0 {
		// The page of the vendor opens in a tab of its own where the browser lets it. Without one the person follows the link.
		var link string
		r.Eval(inDialog+`.querySelector('.signin a[href^=http]')?.href ?? ''`, &link)
		answer, err := http.Get(link)
		if err != nil {
			t.Fatal(err)
		}
		answer.Body.Close()
	}
	r.Eventually("the server", func() bool { return wiringServer(r, "desk").GetSignedIn() })
	// The person comes back from the tab of the vendor.
	r.must(r.b.call(r.session, "Page.bringToFront", map[string]any{}, nil))
	r.Until("it on the page", `!`+inDialog+` && document.querySelector('.page:not([hidden]) .dh h2')?.innerText === 'desk'`)
	r.Eventually("the connection", func() bool { return wiringServer(r, "desk").GetState() == "connected" })

	// Signing out takes the sign-in away, and the page asks for it again.
	r.Visit("mcp/desk?part=connection")
	r.Reach("Sign out")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Sign out')`)
	r.ReachBack("Sign out")
	r.Press("Enter")
	r.Eventually("no sign-in", func() bool { return !wiringServer(r, "desk").GetSignedIn() })
	r.Until("the page asks", wiringPage+`.querySelector('.ask')?.innerText.includes('sign in')`)
	r.Shot("mcp-wants-sign-in")
}
