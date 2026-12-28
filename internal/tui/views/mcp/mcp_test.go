package mcp

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                           {Tab: tabServers},
		"@work":                      {Profile: "work", Tab: tabServers},
		"@work show notes":           {Profile: "work", Server: "notes", Tab: tabOverview},
		"tools notes on search":      {Server: "notes", Tab: tabTools},
		"test notes":                 {Server: "notes", Tab: tabTools},
		"add":                        {Tab: tabServers, Add: true},
		"add notes npx -y notes":     {Tab: tabServers, Row: "notes"},
		"install":                    {Tab: tabCatalog},
		"install notes KEY=value":    {Tab: tabServers, Row: "notes"},
		"catalog":                    {Tab: tabCatalog},
		"value GITHUB_TOKEN --clear": {Tab: tabValues, Row: "GITHUB_TOKEN"},
		"serve on":                   {Tab: tabServing},
		"notes":                      {Server: "notes", Tab: tabOverview},
	} {
		if got := parse(arg); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
}

// server returns the profile's server with the given name, or nil.
func server(t *testing.T, env *kit.Env, name string) *mcpv1.Server {
	t.Helper()
	listed, err := (desk{env: env}).api().List(context.Background(), &mcpv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return serverOf(listed, name)
}

// TestServer adds a server that requires a token, uses it, and removes it.
func TestServer(t *testing.T) {
	site := serve(t, "right-token", false)
	env := kittest.Start(t, Views()...)
	w := open(t, env, "mcp", "", wide)
	w.see("There are no MCP servers")
	w.print("No servers")

	w.Press("a")
	w.see("Connection type")
	w.print("The form for a command")
	w.Press("ctrl+s")
	w.see("Give the server a name.")
	w.write("Name", "notes")
	choose(w, "Connection type", "An address")
	w.see("https://example.com/mcp")
	w.write("Address", site.URL+"/mcp")
	w.print("The form for an address")
	w.Press("ctrl+s")
	w.see("API key or token")
	w.print("The address asks for a token")
	w.write("API key or token", "right-token")
	w.press("Use the token")
	w.see("Added notes")
	w.see("Done in")
	w.print("Added")
	w.close()
	w.see("Reached at")
	w.print("One server")
	if s := server(t, env, "notes"); s == nil || !s.GetEnabled() || strings.Contains(s.GetSettings(), "right-token") {
		t.Fatalf("the server is saved as %v", s)
	}

	// Its page.
	w.row("notes")
	w.see("Overview")
	w.see("Every tool")
	w.print("The server's page")
	w.Press("t")
	w.see("Finds notes by their words")
	w.see("Done in")
	w.print("A test")
	w.close()
	w.press("Test with values")
	w.see("Time limit in seconds")
	w.print("A test with values")
	w.press("Test")
	w.see("Done in")
	w.close()

	// Its tools.
	w.tab("Tools")
	w.see("Deletes a note")
	w.print("Its tools")
	w.Press("o")
	w.see("1 of 2 tools are on")
	w.see("The agent may use: Only erase")
	w.print("One tool is off")
	w.press("Edit the filter")
	w.see("Remove the filter")
	w.print("The filter")
	w.press("Cancel")
	w.press("Turn all off")
	w.press("Yes")
	w.see("The agent may use: No tools")
	w.press("Turn all on")
	w.see("The agent may use: Every tool")

	// Its settings.
	w.tab("Settings")
	w.see("Authorization")
	w.print("Its settings")
	w.press("Edit the settings")
	w.see("No problems found")
	w.print("The editor")
	w.press("Test")
	w.see("Done in")
	w.close()
	w.press("Cancel")

	// Save another key, change the connection, and turn the server off and on.
	w.see("Secrets are masked")
	w.tab("Overview")
	w.press("Save a key")
	w.write("API key or token", "right-token")
	w.press("Save")
	w.see("The key is saved")
	w.press("Change the connection")
	w.see("Settings that only apply")
	w.print("Another connection")
	w.press("Save")
	w.see("The connection is changed")
	w.press("Turn off")
	w.see("notes is turned off")
	w.press("Turn on")
	w.see("notes is turned on")
	w.press("Remove with its folder")
	w.see("Remove notes and its install folder")
	w.press("No")
	w.press("Remove")
	w.see("Its settings, its sign-in")
	w.press("Yes")
	w.gone("Overview")
	w.see("There are no MCP servers")
	if server(t, env, "notes") != nil {
		t.Fatal("the server is still there")
	}
}

// choose opens a list and picks an option.
func choose(w window, label, option string) {
	w.t.Helper()
	w.Click(w.Get(queryOf("combobox", label)))
	w.see(option)
	w.Click(w.Get(queryOf("option", option)))
}

// TestUnreachable saves an unreachable server, which is turned off, and reconnects.
func TestUnreachable(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "mcp", "add", wide)
	w.see("Connection type")
	w.write("Name", "broken")
	w.write("Command", filepath.Join(t.TempDir(), "missing"))
	w.Press("ctrl+s")
	w.see("Save it turned off")
	w.print("The command does not start")
	w.press("Save it turned off")
	w.see("Saved broken, turned off")
	w.close()
	w.see("Off")
	w.Press("r")
	w.see("Reconnect, and do not ask again")
	w.print("The question before a reconnect")
	w.press("Reconnect, and do not ask again")
	w.see("Done in")
	w.print("Reconnected")
	w.close()
}

// TestSettings adds a server from its settings, with a bearer token that the editor saves.
func TestSettings(t *testing.T) {
	site := serve(t, "right-token", false)
	env := kittest.Start(t, Views()...)
	w := open(t, env, "mcp", "", wide)
	w.see("There are no MCP servers")
	w.Press("n")
	w.see("\"command\": \"\"")
	w.write("Name", "plain")
	w.write("Settings", "")
	for range 60 {
		w.Press("backspace")
	}
	w.Type(`{"url": "` + site.URL + `/mcp"`)
	w.see("Invalid server settings JSON")
	w.print("Settings that are not JSON")
	w.Type("}")
	w.see("No problems found")
	w.Press("ctrl+o")
	w.write("Token", "right-token")
	w.press("Save")
	w.see("Authorization")
	w.see("The token is saved")
	w.print("With a header for the token")
	w.Press("ctrl+t")
	w.see("Tools: 2")
	w.close()
	w.Press("ctrl+s")
	w.see("plain is saved")
	w.see("Reached at")
}

// TestSignIn adds a server that signs in with OAuth, first through the browser and then with the browser's final address.
func TestSignIn(t *testing.T) {
	site := serve(t, "granted", true)
	env := kittest.Start(t, Views()...)
	d := desk{env: env}
	w := open(t, env, "mcp", "", wide)
	w.see("There are no MCP servers")
	added := make(chan string, 1)
	d.add("Add wiki", &mcpv1.AddRequest{Name: "wiki", Url: site.URL + "/mcp", Auth: "oauth"}, func(name string) { added <- name })
	w.see("Open this link to sign in")
	link := opened(t)
	w.see("paste its address here")
	w.print("The sign-in during an add")
	answer, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, answer.Body)
	_ = answer.Body.Close()
	w.see("Added wiki")
	w.gone("Open this link to sign in")
	w.close()
	if name := <-added; name != "wiki" {
		t.Fatalf("added %q", name)
	}
	if s := server(t, env, "wiki"); !s.GetSignedIn() {
		t.Fatalf("the server is not signed in: %v", s)
	}

	// Sign out, then sign in again with a pasted address.
	w.row("wiki")
	w.see("You are signed in")
	w.press("Sign out")
	w.press("Yes")
	w.see("You are not signed in")
	w.print("Signed out")
	d.signInAll([]string{"wiki"}, "")
	w.see("paste its address here")
	stop := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if answer, err = stop.Get(opened(t)); err != nil {
		t.Fatal(err)
	}
	_ = answer.Body.Close()
	w.write("Your answer", answer.Header.Get("Location"))
	w.press("Answer")
	w.see("Signed in to wiki")
	w.close()
	w.see("You are signed in")

	// Closing the sign-in dialog during an add cancels the add.
	d.add("Add other", &mcpv1.AddRequest{Name: "other", Url: site.URL + "/mcp", Auth: "oauth"}, nil)
	w.see("Open this link to sign in")
	_ = opened(t)
	w.press("Cancel")
	w.see("Failed after")
	w.print("A canceled add")
	if server(t, env, "other") != nil {
		t.Fatal("the server was added")
	}
}

// TestCatalog installs an entry in one step, sets up an entry by hand, and shows the error for a source that cannot be cloned.
func TestCatalog(t *testing.T) {
	site := serve(t, "right-token", false)
	env := kittest.Start(t, Views()...)
	catalog(t, env, map[string]string{"notes": keyed(site.URL + "/mcp"), "built": `manifest_version: 1
name: built
description: Built from its source.
source: https://example.com/built
transport:
  type: stdio
  command: "${INSTALL_DIR}/run.sh"
install:
  type: git
  url: "file://` + filepath.Join(t.TempDir(), "missing") + `"
  ref: main
auth:
  type: none
`})
	w := open(t, env, "mcp", "catalog", wide)
	w.see("Search and keep notes")
	w.print("The catalog")
	w.press("Set up by hand")
	w.see("Failed after")
	w.print("A missing source")
	w.press("Close")
	w.gone("Failed after")

	w.row("Search and keep notes")
	w.see("Good to know")
	w.print("An entry")
	w.press("Set up by hand")
	w.see("Values for notes")
	w.write("MCP_NOTES_API_KEY", "right-token")
	w.press("Continue")
	w.see("No problems found")
	w.see("Authorization")
	w.print("Its settings, to be saved")
	w.press("Cancel")
	w.see("Good to know")
	w.press("Install")
	w.see("Values for notes")
	w.press("Install")
	w.see("MCP_NOTES_API_KEY is required")
	w.print("An entry's values")
	w.write("MCP_NOTES_API_KEY", "right-token")
	w.press("Install")
	w.see("Added notes")
	w.see("Done in")
	w.close()
	w.see("Installed")
	w.press("Install with options")
	w.see("Only these tools")
	w.print("Options")
	w.press("Cancel")

	// The value that the install saved.
	env.Home()
	env.Open("mcp", "value MCP_NOTES_API_KEY")
	w.see("Used by")
	w.see("Saved")
	w.print("The values")
	w.press("Look up a value")
	w.write("Name", "NOBODY_KNOWS")
	w.press("Look up")
	w.see("It is not set")
	w.press("Save a value")
	w.see("Letters, digits and _")
	w.write("Name", "OTHER_KEY")
	w.write("Value", "something")
	w.press("Save")
	w.see("OTHER_KEY is saved")
	w.press("Clear")
	w.see("The value is deleted")
	w.press("Yes")
	w.see("is cleared")
}

// TestServing turns the endpoint on and off.
func TestServing(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "mcp", "serve", wide)
	w.see("Other programs cannot connect")
	w.print("The endpoint")
	w.press("Turn the endpoint on")
	w.gone("Other programs cannot connect")
	w.press("Show the key")
	w.see("Hide the key")
	w.print("Turned on")
	w.press("Turn the endpoint off")
	w.see("Other programs cannot connect")
}

// TestCallTools calls a chat tool and an agent tool.
func TestCallTools(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "mcp", "serve", wide)
	w.see("Other programs cannot connect")
	w.tab("Tools it offers")
	w.see("conversations_list")
	w.print("What icebath offers")
	w.press("Call it by hand")
	w.see("The tool's result appears here")
	w.press("Call")
	w.see("conversations\": []")
	w.print("A chat tool")
	env.Back()
	w.see("conversations_list")
	w.row("skills_list")
	w.see("The tool's working folder")
	w.press("Call")
	w.see("It runs right away")
	w.press("Yes")
	w.see("autonomous-ai-agents")
	w.print("An agent tool")
}

// TestEvents shows a profile's subscriptions, pauses and removes a subscription, and revokes an approval.
func TestEvents(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "mcp-events", "", wide)
	w.see("There are no subscriptions")
	w.print("No events")
	held := `{"subscriptions": {
  "mcp-a": {"route": "mcp-a", "server": "notes", "event": "note.created", "arguments": {"folder": "work"}, "instructions": "Say what is **new**.",
    "deliver": "local", "created_at": "2026-12-01T10:00:00Z", "granted_at": "2026-12-01T10:00:00Z", "deliveries": 3, "last_delivery": "2026-12-02T10:00:00Z"},
  "mcp-b": {"route": "mcp-b", "server": "notes", "event": "note.deleted", "arguments": {}, "deliver": "local", "created_at": "2026-12-01T10:00:00Z",
    "problem": "The server did not answer.", "tries": 2, "retry_at": "2030-01-01T10:00:00Z"}},
 "grants": [{"server": "notes", "event": "note.created", "deliver": "local", "approved_at": "2026-12-01T10:00:00Z"},
  {"server": "wiki", "event": "page.changed", "deliver": "local", "approved_at": "2026-12-01T10:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(profileFolder(t, env), "mcp_event_subscriptions.json"), []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	w.see("note.created")
	w.print("Two events")
	w.row("note.created")
	w.see("Instructions for the agent")
	w.print("One event")
	w.Press("p")
	w.see("By you")
	w.press("Resume")
	w.gone("By you")
	w.press("Remove")
	w.see("no longer starts any work")
	w.press("Yes")
	w.gone("Instructions for the agent")
	w.see("note.deleted")
	w.gone("note.created")

	// An entry's number selects it. Unused approvals come after the subscriptions.
	env.Home()
	env.Open("mcp-events", "forget 3")
	w.see("page.changed")
	w.print("The approvals")
	w.press("Forget the approval")
	w.see("Forget the approval for page.changed on wiki")
	w.press("Yes")
	w.gone("page.changed")
}

// asks starts a session in which the agent asks for connections with the given arguments, and shows it in the chat.
func asks(t *testing.T, env *kit.Env, arguments string) string {
	t.Helper()
	kittest.Model(t, env, func(a kittest.Asked) kittest.Reply {
		if role, _ := a.Last(); role == "tool" {
			return kittest.Reply{Text: "All done."}
		}
		return kittest.Reply{Tool: "manage_connections", Args: arguments}
	})
	ctx := context.Background()
	made, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(ctx, &sessionsv1.CreateRequest{Directory: env.Folder})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetSession().GetId()
	env.SetSession(kit.Session{ID: id, Title: "Session A"})
	return id
}

// say sends a message to a session.
func say(t *testing.T, env *kit.Env, session string) {
	t.Helper()
	if _, err := agentv1connect.NewAgentServiceClient(env.Conn()).Send(context.Background(), &agentv1.SendRequest{SessionId: session, Text: "Connect them."}); err != nil {
		t.Fatal(err)
	}
}

// TestConnections answers a prompt from the agent. One of its rows needs a value and fails at first.
func TestConnections(t *testing.T) {
	site := serve(t, "right-token", false)
	env := kittest.Start(t, Views()...)
	catalog(t, env, map[string]string{"notes": keyed(site.URL + "/mcp"),
		"spare": strings.NewReplacer("name: notes", "name: spare", "MCP_NOTES_API_KEY", "MCP_SPARE_API_KEY").Replace(keyed(site.URL + "/mcp"))})
	w := open(t, env, "connections", "", wide)
	w.see("The chat has no session yet")
	w.see("Nothing is waiting for you")
	w.print("Nothing is waiting")
	session := asks(t, env, `{"action": "install", "connectors": ["notes", "spare"]}`)
	w.see("in this chat")
	say(t, env, session)
	w.see("Install notes, spare")
	w.see("MCP_NOTES_API_KEY")
	w.print("The agent asks")
	w.press("Check again")

	// A wrong key fails, and the right one connects.
	w.press("Approve")
	w.see("Values for notes")
	w.write("MCP_NOTES_API_KEY", "wrong-token")
	w.press("Approve")
	w.see("Failed")
	w.print("The key is wrong")
	w.press("Try again")
	w.see("Failed")
	w.press("Try other values")
	w.see("Values for notes")
	w.write("MCP_NOTES_API_KEY", "right-token")
	w.press("Approve")
	w.see("Connected")
	w.print("One is connected")

	// Skipping the other row ends the prompt.
	w.row("spare")
	w.press("Skip with a reason")
	w.write("Reason", "Later")
	w.press("Skip")
	w.see("Every row is done")
	w.tab("Ended")
	w.see("See how it ended")
	w.press("See how it ended")
	w.see("How it ended")
	w.print("How it ended")
}

// TestConnectionSignIn finishes a row's sign-in with a pasted address.
func TestConnectionSignIn(t *testing.T) {
	site := serve(t, "granted", true)
	env := kittest.Start(t, Views()...)
	if _, err := (desk{env: env}).api().Save(context.Background(), &mcpv1.SaveRequest{
		Name: "wiki", Settings: `{"url": "` + site.URL + `/mcp", "auth": "oauth"}`,
	}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "connections", "", wide)
	w.see("Nothing is waiting for you")
	session := asks(t, env, `{"action": "authorize", "connectors": ["wiki"]}`)
	w.see("in this chat")
	say(t, env, session)
	w.see("Waiting for sign-in")
	w.print("A row with a link")

	// Ending the sign-in fails the row, and trying again creates a new link.
	w.press("End the sign-in")
	w.press("Yes")
	w.see("Failed")
	w.press("Try again")
	w.see("Waiting for sign-in")
	w.press("Open the link")
	stop := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	answer, err := stop.Get(opened(t))
	if err != nil {
		t.Fatal(err)
	}
	_ = answer.Body.Close()
	w.press("Paste the address")
	w.write("Address", answer.Header.Get("Location"))
	w.press("Send")
	w.see("Every row is done")
}

// TestOffer writes an answer to a prompt that offers servers.
func TestOffer(t *testing.T) {
	site := serve(t, "right-token", false)
	env := kittest.Start(t, Views()...)
	catalog(t, env, map[string]string{"notes": keyed(site.URL + "/mcp")})
	w := open(t, env, "connections", "", style.Size{W: 80, H: 24})
	w.see("Nothing is waiting for you")
	session := asks(t, env, `{"action": "display", "connectors": ["notes"]}`)
	w.see("in this chat")
	say(t, env, session)
	w.see("The agent offers to connect servers")
	w.see("Search and keep notes")
	w.print("An offer")
	w.press("Answer in words")
	w.write("Your answer", "None of them.")
	w.press("Send")
	w.see("You let the agent continue")
}

// TestSmall shows the servers in a small terminal.
func TestSmall(t *testing.T) {
	site := serve(t, "", false)
	env := kittest.Start(t, Views()...)
	d := desk{env: env}
	if _, err := d.api().Save(context.Background(), &mcpv1.SaveRequest{Name: "open-notes", Settings: `{"url": "` + site.URL + `/mcp"}`}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "mcp", "", style.Size{W: 80, H: 24})
	w.see("open-notes")
	w.print("The servers")
	env.Open("mcp", "tools open-notes")
	w.see("Deletes a note")
	w.print("One server's tools")
	env.Open("mcp", "show open-notes")
	w.see("Tools for the agent")
	w.print("One server's page")
	env.Open("mcp", "serve")
	w.see("Key variable")
	w.print("The endpoint")
}

// TestOtherProfile works with the servers in a profile other than the window's profile.
func TestOtherProfile(t *testing.T) {
	site := serve(t, "", false)
	env := kittest.Start(t, Views()...)
	ctx := context.Background()
	if _, err := profilev1connect.NewProfileServiceClient(env.Conn()).Create(ctx, &profilev1.CreateRequest{Name: "work"}); err != nil {
		t.Fatal(err)
	}
	if _, err := (desk{env: env}).api().Save(ctx, &mcpv1.SaveRequest{Name: "notes", Settings: `{"url": "` + site.URL + `/mcp"}`}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "mcp", "@work", wide)
	w.see("These are the servers in the profile work")
	w.see("There are no MCP servers")
	w.press("Copy from this window's profile")
	w.see("Copy a server to work")
	w.print("The servers to copy")
	w.Press("enter")
	w.see("notes is turned on")
	w.see("Reached at")
	w.press("Remove")
	w.press("Yes")
	w.see("There are no MCP servers")
	if server(t, env, "notes") == nil {
		t.Fatal("the server was removed from the window's profile")
	}

	// Settings saved under an existing name replace the old settings only after a confirmation.
	env.Open("mcp", "")
	w.gone("These are the servers in the profile work")
	w.press("Add from settings")
	w.write("Name", "notes")
	w.see("No problems found")
	w.Press("ctrl+s")
	w.see("A server called notes already exists")
	w.press("No")
}
