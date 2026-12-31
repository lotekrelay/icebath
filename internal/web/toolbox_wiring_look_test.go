package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
)

// wiringLooked are the pages TestToolboxWiringLook goes over, with what shows once each is ready.
var wiringLooked = []struct{ name, path, ready string }{
	{"mcp", "mcp/issues", `document.querySelectorAll('.page:not([hidden]) .grid tbody tr[data-row]').length === 5`},
	{"mcp-connection", "mcp/issues?part=connection", `document.querySelector('.page:not([hidden]) input[type=url]')`},
	{"mcp-configuration", "mcp/issues?part=configuration", `document.querySelector('.page:not([hidden]) textarea')`},
	{"mcp-needs-value", "mcp/tracker", `document.querySelector('.page:not([hidden]) .ask input')`},
	{"mcp-values", "mcp?tab=values", `document.querySelector('.page:not([hidden]) .grid tbody tr[data-row]')`},
	{"mcp-serve", "mcp?tab=serve", `document.querySelector('.page:not([hidden]) .grid tbody tr[data-row]')`},
	{"mcp-events", "mcp?tab=events", `document.querySelector('.page:not([hidden]) .tabbody .empty')`},
	{"mcp-connections", "mcp?tab=connections", `document.querySelector('.page:not([hidden]) .tabbody .empty')`},
	{"mcp-settings", "mcp?tab=settings", `document.querySelector('.page:not([hidden]) .set')`},
	{"tools", "tools", `document.querySelector('.page:not([hidden]) .grid tbody tr[data-row]')`},
	{"tools-sets", "tools?tab=sets", `document.querySelector('.page:not([hidden]) .dh h2')`},
	{"tools-places", "tools?tab=places", `document.querySelector('.page:not([hidden]) .grid tbody tr[data-row]')`},
	{"tools-search", "tools?tab=search", `document.querySelector('.page:not([hidden]) textarea')`},
	{"memory", "memory/memory?tab=notes", `document.querySelector('.page:not([hidden]) .grid tbody tr[data-row]')`},
	{"memory-pending", "memory?tab=pending", `document.querySelector('.page:not([hidden]) .tabbody .empty')`},
	{"memory-journey", "memory?tab=journey", `document.querySelector('.page:not([hidden]) svg.chart')`},
	{"memory-services", "memory?tab=services", `document.querySelector('.page:not([hidden]) .tabbody .srv, .page:not([hidden]) .tabbody .empty')`},
	{"hooks", "hooks?tab=hooks", `document.querySelector('.page:not([hidden]) .dh h2.command')`},
	{"hooks-folders", "hooks?tab=folders", `document.querySelector('.page:not([hidden]) .dh h2')`},
	{"hooks-webhooks", "hooks?tab=webhooks", `document.querySelector('.page:not([hidden]) .tabbody .empty')`},
	{"hooks-nemorelay", "hooks?tab=nemorelay", `document.querySelector('.page:not([hidden]) textarea')`},
	{"lsp", "lsp", `document.querySelector('.page:not([hidden]) .dh h2')`},
	{"lsp-folders", "lsp?tab=folders", `document.querySelector('.page:not([hidden]) .tabbody .facts')`},
}

// TestToolboxWiringLook draws every page of this part in the dark, in the light and on a phone, and looks for what is wrong with each.
func TestToolboxWiringLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			issues := wiringNewMCP(t, &wiringMCP{})
			as.Path = "mcp"
			as.Prepare = func(r *rig) {
				servers := mcpv1connect.NewMcpServiceClient(r.Conn)
				ask(r, servers.Save, &mcpv1.SaveRequest{Name: "issues", Settings: `{"url":"` + issues.URL + `","enabled":true}`})
				ask(r, servers.Save, &mcpv1.SaveRequest{Name: "tracker", Settings: `{"url":"` + issues.URL + `","headers":{"Authorization":"Bearer ${TRACKER_API_KEY}"},"enabled":true}`})
				ask(r, servers.Save, &mcpv1.SaveRequest{Name: "resting", Settings: `{"command":"node","args":["server.js"],"enabled":false}`})
				notes := memoryv1connect.NewMemoryServiceClient(r.Conn)
				for _, text := range []string{"The tests run with make check, and the slow ones only with make check-all.", "Deploys go out on Mondays."} {
					ask(r, notes.Add, &memoryv1.AddRequest{Target: "memory", Text: text})
				}
				hooks := hooksv1connect.NewHooksServiceClient(r.Conn)
				ask(r, hooks.Add, &hooksv1.AddRequest{Event: "pre_tool_call", Command: "/bin/true", Matcher: "terminal", Allow: true})
				ask(r, hooks.Add, &hooksv1.AddRequest{Event: "post_tool_call", Command: "/usr/bin/env a-long-command-name --with several --words"})
				dir := filepath.Join(ask(r, hooks.List, &hooksv1.ListRequest{}).GetRoots()[0], "greeter")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "HOOK.yaml"), []byte("name: Greeter\ndescription: Says hello\nevents: [post_tool_call]\ncommand: /bin/true\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := open(t, as.options)
			r.Until("the page", wiringPage+`?.querySelector('.srv')`)
			r.Press("Escape")
			for _, page := range wiringLooked {
				r.Visit(page.path)
				r.Until(page.name, page.ready+` && !document.querySelector('.page:not([hidden]) .skel')`)
				if as.name == "dark" {
					r.Shot("look-" + page.name)
				} else {
					r.Shot(page.name + "-" + as.name)
				}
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
			if as.Phone {
				// What the head has no room for is in one menu, with the same words.
				for page, title := range map[string]string{"mcp": "Reconnect", "hooks?tab=hooks": "Test an event", "lsp?tab=servers": "Install every one"} {
					r.Visit(page)
					id, _, _ := strings.Cut(page, "?")
					r.Until(page, `location.pathname.startsWith('/webapp/`+id+`') && `+wiringPage+`.querySelector('.w-more')?.checkVisibility()`)
					r.ReachBack("More for this page")
					r.Press("Enter")
					r.Until("the menu", `document.activeElement.matches('.mi') && document.activeElement.innerText === `+quoted(title))
					r.Press("Escape")
				}
			}
		})
	}
}

// TestToolboxWiringByPassword opens every page of this part in a browser that signed in with the password: each shows what it has.
func TestToolboxWiringByPassword(t *testing.T) {
	r := open(t, options{Door: true, Path: "mcp"})
	r.Until("the door", `document.activeElement?.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	for _, page := range []string{"mcp", "tools", "memory", "hooks", "hooks?tab=nemorelay", "lsp"} {
		r.Visit(page)
		id, _, _ := strings.Cut(page, "?")
		r.Until(page, `location.pathname === '/webapp/`+id+`' && `+wiringPage+`?.querySelector('.tabbody')?.innerText.length > 20 && !`+wiringPage+`.querySelector('.skel')`)
		if r.Has(".page:not([hidden]) .empty.broken") {
			t.Errorf("%s is broken for a browser with the password: %s", page, r.text())
		}
	}
}

// TestToolboxWiringOpens goes where the server's open-view actions lead, with the words after each command.
func TestToolboxWiringOpens(t *testing.T) {
	r := open(t, options{Path: "tools"})
	for _, to := range []struct{ target, argument, want string }{
		{"mcp", "", "/webapp/mcp"}, {"mcp", "show issues", "/webapp/mcp/issues"}, {"mcp", "@default connect issues", "/webapp/mcp/issues?part=connection"}, {"mcp", "values", "/webapp/mcp?tab=values"},
		{"mcp", "serve", "/webapp/mcp?tab=serve"}, {"mcp-events", "", "/webapp/mcp?tab=events"}, {"connections", "", "/webapp/mcp?tab=connections"}, {"memory", "pending", "/webapp/memory?tab=pending"},
		{"journey", "notes", "/webapp/memory?tab=journey&kind=memory"}, {"hooks", "folder greeter", "/webapp/hooks?tab=folders&folder=greeter"}, {"nemorelay", "status", "/webapp/hooks?tab=nemorelay"},
		{"lsp", "gopls", "/webapp/lsp/gopls"}, {"lsp", "trust", "/webapp/lsp?tab=folders"}, {"tools", "", "/webapp/tools"},
	} {
		r.Until("a page for "+to.target, `(await import('/webapp/js/shell/nav.js')).openTarget(`+quoted(to.target)+`, `+quoted(to.argument)+`)`)
		r.Until(to.target+" "+to.argument, `location.pathname + location.search === `+quoted(to.want)+` && document.querySelector('.page:not([hidden]) .tabbody')`)
	}
}
