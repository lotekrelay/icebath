package lsp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1/lspv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"

	"github.com/lotekrelay/matrix/component"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/lsp"
)

// The arguments that have this test program be a language server on its input and output, and one that ends at once.
const (
	speaks = "speak-lsp"
	breaks = "break-lsp"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == speaks {
		speak()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == breaks {
		os.Exit(1)
	}
	harness.Main(m)
}

// speak is a language server that finds one problem in every file.
func speak() {
	in := bufio.NewReader(os.Stdin)
	send := func(message map[string]any) {
		message["jsonrpc"] = "2.0"
		body, _ := json.Marshal(message)
		fmt.Printf("Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	for {
		length := 0
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				return
			}
			if line = strings.TrimSpace(line); line == "" {
				break
			}
			if text, ok := strings.CutPrefix(line, "Content-Length: "); ok {
				length, _ = strconv.Atoi(text)
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(in, body); err != nil {
			return
		}
		var call struct {
			ID     any
			Method string
			Params struct {
				TextDocument struct {
					URI     string
					Version int
				}
			}
		}
		_ = json.Unmarshal(body, &call)
		switch call.Method {
		case "initialize":
			send(map[string]any{"id": call.ID, "result": map[string]any{"capabilities": map[string]any{"textDocumentSync": 1}}})
		case "textDocument/didOpen", "textDocument/didChange":
			at := map[string]int{"line": 0, "character": 0}
			send(map[string]any{"method": "textDocument/publishDiagnostics", "params": map[string]any{"uri": call.Params.TextDocument.URI, "version": call.Params.TextDocument.Version,
				"diagnostics": []any{map[string]any{"range": map[string]any{"start": at, "end": at}, "severity": 1, "message": "The stand-in finds this wrong."}}}})
		case "exit":
			return
		case "textDocument/diagnostic": // It sends what it finds by itself, as most language servers do.
			send(map[string]any{"id": call.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
		default:
			if call.ID != nil {
				send(map[string]any{"id": call.ID, "result": nil})
			}
		}
	}
}

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{lsp.Page()}}}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func status(r *harness.Rig) *lspv1.StatusResponse {
	r.T.Helper()
	all, err := lspv1connect.NewLspServiceClient(r.Conn).Status(background(r.T), &lspv1.StatusRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return all
}

func server(r *harness.Rig, id string) *lspv1.Server {
	r.T.Helper()
	for _, s := range status(r).GetServers() {
		if s.GetId() == id {
			return s
		}
	}
	return nil
}

// project makes a folder that Git calls a repository.
func project(t *testing.T) string {
	t.Helper()
	at := filepath.Join(t.TempDir(), "acme")
	for _, folder := range []string{".git/objects", ".git/refs/heads"} {
		if err := os.MkdirAll(filepath.Join(at, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{"HEAD": "ref: refs/heads/main\n", "config": "[core]\n\trepositoryformatversion = 0\n\tbare = false\n"} {
		if err := os.WriteFile(filepath.Join(at, ".git", name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return at
}

// editor has a scripted agent write files.
type editor struct {
	*harness.Model
	n       int
	session string // One session writes them all, since a [harness.Model] keeps what the tools told the longest one.
}

func (e *editor) prepare(t *testing.T) func(string, link.Conn) {
	return func(_ string, conn link.Conn) { e.Connect(t, conn) }
}

// write has the agent write a new file, which the person allows from the keyboard, and waits until it did.
func (e *editor) write(r *harness.Rig, folder string) {
	r.T.Helper()
	e.n++
	path, words := filepath.Join(folder, fmt.Sprintf("file%d.acme", e.n)), fmt.Sprintf("write file number %d", e.n)
	e.On(words, harness.Say{Tool: "write_file", Args: map[string]any{"path": path, "content": "hello\n"}}, harness.Say{Text: "Written."})
	// The window sends it, since only the client that writes in a session answers for it.
	sent, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Send(background(r.T), &agentv1.SendRequest{SessionId: e.session, Text: words})
	if err != nil {
		r.T.Fatal(err)
	}
	e.session = sent.GetSessionId()
	r.Until("the agent to write "+path, func() bool {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		if r.Shows(" waiting") {
			r.Keys("alt+r", "space", "space", "space", "y")
			r.Gone(" waiting") // Another alt+r would only say that nothing waits.
		}
		return false
	})
}

// add adds a language server by keyboard.
func add(r *harness.Rig, name, command string) {
	r.T.Helper()
	r.Keys("a")
	r.See("Add a language server")
	r.Type(name)
	r.TabTo("textbox", "Command")
	r.Type(command)
	r.TabTo("textbox", "Files")
	r.Type(".acme")
}

// press presses a key once, as soon as the command it is for can run, and waits until it did what it is for. A command waits while the one
// before it still runs.
func press(r *harness.Rig, key, what string, done func() bool) {
	r.T.Helper()
	r.Until("the command of the key "+key, func() bool {
		return slices.ContainsFunc(r.Commands(), func(k component.Command) bool { return !k.Disabled && slices.Contains(k.Keys, key) })
	})
	r.Keys(key)
	r.Until(what, done)
}

// TestServerFromAddToRemove adds a language server, trusts the folder it skipped, sees it check an edit of the agent, restarts it, turns it
// off and removes it.
func TestServerFromAddToRemove(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			at, agent := project(t), &editor{Model: harness.NewModel(t)}
			o.Prepare = agent.prepare(t)
			r := start(t, o)
			r.See("gopls")
			r.Shot("lsp-" + name)
			add(r, "Acme Server", strs.Quote(os.Args[0], speaks))
			r.Keys("enter")
			r.See("lowercase letters") // The server refuses the name, and the form keeps the rest.
			r.Shot("lsp-add-refused-" + name)
			r.TabTo("textbox", "Name")
			r.Keys("end", "ctrl+u")
			r.Type("acme-ls")
			r.Keys("enter")
			r.Until("the language server", func() bool { return server(r, "acme-ls").GetState() == "Installed" })
			r.See("acme-ls")

			agent.write(r, at)
			r.Until("the folder to be skipped", func() bool { return slices.Contains(status(r).GetSkipped(), at) })
			r.See("Folder not trusted")
			r.Shot("lsp-skipped-" + name)
			r.See("Trust the skipped folders")
			press(r, "u", "the question", func() bool { return r.Shows("Trust these folders?") })
			r.See("acme")
			r.Shot("lsp-trust-" + name)
			r.Keys("y")
			r.Until("the folder to be trusted", func() bool { return slices.Contains(status(r).GetTrustedWorkspaces(), at) })

			agent.write(r, at)
			r.Until("the server to run", func() bool { return server(r, "acme-ls").GetState() == "Running" })
			r.Until("the page to say so", func() bool { return r.Shows("In use") || r.Shows("It is running.") })
			r.Shot("lsp-running-" + name)
			// The server waits a moment only for what is found, and hands over what comes later with a later edit.
			heard := func() bool {
				return strings.Contains(strings.Join(append(agent.Told(), agent.Asked()...), " "), "The stand-in finds this wrong.")
			}
			for range 6 {
				if !heard() {
					agent.write(r, at)
				}
			}
			r.Until("the agent to hear of the problem", heard)

			r.Keys("r")
			r.See("Stopped 1 language server.")
			r.Until("the server to stop", func() bool { return server(r, "acme-ls").GetState() == "Installed" })
			agent.write(r, at)
			r.Until("the server to run again", func() bool { return server(r, "acme-ls").GetState() == "Running" })

			r.Keys("p")
			r.See("acme-ls runs this program")
			press(r, "o", "the server to be off", func() bool { return server(r, "acme-ls").GetState() == "Off" })
			r.See("Turn on")
			press(r, "d", "the question", func() bool { return r.Shows("Remove acme-ls?") })
			r.Keys("y")
			r.Until("the server to go", func() bool { return server(r, "acme-ls") == nil })
			r.Gone("acme-ls?")
		})
	}
}

// TestServerThatBreaks shows a language server that ends as it starts.
func TestServerThatBreaks(t *testing.T) {
	at, agent := project(t), &editor{Model: harness.NewModel(t)}
	r := start(t, harness.Options{Light: true, Prepare: func(dir string, conn link.Conn) {
		agent.prepare(t)(dir, conn)
		if _, err := lspv1connect.NewLspServiceClient(conn).Add(background(t), &lspv1.AddRequest{Name: "acme-ls", Command: strs.Quote(os.Args[0], breaks), Types: ".acme"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.See("acme-ls")
	agent.write(r, at)
	r.Until("the folder to be skipped", func() bool { return slices.Contains(status(r).GetSkipped(), at) })
	r.Keys("2")
	r.See("Not trusted")
	r.Shot("lsp-folders-light")
	press(r, "u", "the question", func() bool { return r.Shows("Trust these folders?") })
	r.Keys("y")
	r.Until("the folder to be trusted", func() bool { return slices.Contains(status(r).GetTrustedWorkspaces(), at) })
	agent.write(r, at)
	r.Until("the server to fail", func() bool { return server(r, "acme-ls").GetState() == "Failed" })
	r.See("Failed")
	r.Keys("1")
	r.See("Failed in")
	r.See("Restart R")
	r.Shot("lsp-failed-light")
}

// TestInstallThatFails installs a language server without the network, and shows what the server says keeps it from it.
func TestInstallThatFails(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.See("gopls")
	var absent *lspv1.Server
	for _, s := range status(r).GetServers() {
		if s.GetInstallable() && s.GetState() == "Not installed" && strings.HasSuffix(s.GetId(), "-language-server") {
			absent = s
			break
		}
	}
	if absent == nil {
		t.Skip("This computer has every language server that icebath can install.")
	}
	r.Keys("/")
	r.Type(absent.GetId())
	r.Keys("enter")
	r.Keys("i")
	r.Until("the install to end", func() bool { return r.Shows("Close") && r.Shows("✕") })
	r.Shot("lsp-install-failed-small")
	if server(r, absent.GetId()).GetState() != "Not installed" {
		t.Fatal("The server says it is installed after all.")
	}
	r.TabTo("button", "Close")
	r.Keys("enter")
	r.Gone("Close")
}
