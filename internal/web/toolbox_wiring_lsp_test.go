package web

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1/lspv1connect"
)

// wiringLSP is the variable that makes this test binary a language server, which a script on the server's PATH starts it as.
const wiringLSP = "ICEBATH_TEST_LANGUAGE_SERVER"

func init() {
	if log := os.Getenv(wiringLSP); log != "" {
		wiringServeLSP(log)
		os.Exit(0)
	}
}

// wiringServeLSP speaks the language server protocol on the standard input and output: every file it is shown has one problem. It adds a line to log
// each time it starts.
func wiringServeLSP(log string) {
	if f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, "started")
		f.Close()
	}
	in := bufio.NewReader(os.Stdin)
	send := func(message map[string]any) {
		message["jsonrpc"] = "2.0"
		data, _ := json.Marshal(message)
		fmt.Printf("Content-Length: %d\r\n\r\n%s", len(data), data)
	}
	for {
		header, err := textproto.NewReader(in).ReadMIMEHeader()
		if err != nil {
			return
		}
		n, _ := strconv.Atoi(header.Get("Content-Length"))
		body := make([]byte, n)
		if _, err := io.ReadFull(in, body); err != nil {
			return
		}
		var request struct {
			ID     any
			Method string
			Params struct {
				TextDocument struct {
					URI     string
					Version int
				}
			}
		}
		if json.Unmarshal(body, &request) != nil {
			continue
		}
		problems := []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 0}, "end": map[string]int{"line": 0, "character": 1}}, "severity": 1, "message": "The stand-in does not like this line.", "source": "stand-in"}}
		switch request.Method {
		case "initialize":
			send(map[string]any{"id": request.ID, "result": map[string]any{"capabilities": map[string]any{"textDocumentSync": 1}, "serverInfo": map[string]string{"name": "stand-in"}}})
		case "textDocument/didOpen", "textDocument/didChange", "textDocument/didSave":
			send(map[string]any{"method": "textDocument/publishDiagnostics", "params": map[string]any{"uri": request.Params.TextDocument.URI, "version": request.Params.TextDocument.Version, "diagnostics": problems}})
		case "exit":
			return
		default:
			if request.ID != nil {
				send(map[string]any{"id": request.ID, "result": nil})
			}
		}
	}
}

// TestToolboxLanguageServers adds a language server that a program on the server's PATH stands in for, lets an edit of the agent start it, restarts it
// from the page, and shows a browser that signed in with the password why it may not and where it may.
func TestToolboxLanguageServers(t *testing.T) {
	bin := scratch(t)
	log := filepath.Join(bin, "starts")
	if err := os.WriteFile(filepath.Join(bin, "standin-ls"), []byte("#!/bin/sh\n"+wiringLSP+"='"+log+"' exec '"+os.Args[0]+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	starts := func() int {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), "started")
	}
	m := newModel(t)
	r := open(t, options{Path: "lsp", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "tools.edit_approval", Value: "off", Consented: true})
	}})
	client := lspv1connect.NewLspServiceClient(r.Conn)
	status := func() *lspv1.StatusResponse { return ask(r, client.Status, &lspv1.StatusRequest{}) }
	find := func(id string) *lspv1.Server {
		all := status().GetServers()
		if i := slices.IndexFunc(all, func(s *lspv1.Server) bool { return s.GetId() == id }); i >= 0 {
			return all[i]
		}
		return nil
	}
	r.Until("the language servers", wiringPage+`?.querySelectorAll('.srv').length > 3`)
	r.Press("Escape")
	r.Shot("lsp")
	r.Press("n")
	r.Until("the form", inDialog+` && document.activeElement.matches('input')`)
	r.Type("standin")
	r.Reach("Command")
	r.Type("standin-ls --stdio")
	r.Reach("File endings")
	r.Type(".stand")
	r.Shot("lsp-add")
	r.Press("Enter")
	r.Eventually("the server", func() bool { return find("standin") != nil })
	r.Until("it on the page", `!`+inDialog+` && `+wiringPage+`.querySelector('.dh h2')?.innerText === 'standin'`)
	r.Press("f")
	r.Until("where its program is", wiringPage+`.querySelector('.d .outcome.good')?.innerText.includes('standin-ls')`)

	// The agent writes a file it checks, in a folder that is a project.
	work := r.server.Dir
	if err := os.MkdirAll(filepath.Join(work, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Each time another file, since the agent does not write over one it has not read.
	for name, words := range map[string]string{"one": "write the file.", "two": "write the file once more.", "three": "write the file again."} {
		m.On(words, say{Tool: "write_file", Args: map[string]any{"path": filepath.Join(work, name+".stand"), "content": name + "\n"}}, say{Text: "Written."})
	}
	write := func(text string) {
		ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Send, &agentv1.SendRequest{Text: text, Yolo: true})
	}
	write("Please write the file.")
	r.Eventually("the server started or skipped the folder", func() bool { return len(status().GetClients()) > 0 || len(status().GetSkipped()) > 0 })
	if folders := status().GetSkipped(); len(folders) > 0 {
		// Trusting names every folder before the person can say yes.
		r.See("not trusted")
		r.Reach("Look at them and trust")
		r.Press("Enter")
		for _, folder := range folders {
			r.Until("the folder "+folder, inDialog+`?.innerText.includes(`+quoted(folder)+`)`)
		}
		r.Shot("lsp-trust")
		r.ReachBack("Trust them")
		r.Press("Enter")
		r.Eventually("the trust", func() bool { return len(status().GetSkipped()) == 0 })
		write("Please write the file once more.")
	}
	r.Eventually("the running server", func() bool {
		return slices.ContainsFunc(status().GetClients(), func(c *lspv1.Client) bool { return c.GetServer() == "standin" && c.GetRunning() })
	})
	if starts() != 1 {
		t.Errorf("The stand-in started %d times.", starts())
	}
	r.Until("it on the page", wiringPage+`.querySelector('.dh .st.ok')`)
	r.Shot("lsp-running")
	r.Press("r")
	r.Until("how it went", wiringPage+`.querySelector('.w-pagesaid .outcome.good')?.innerText.includes('stopped')`)
	r.Eventually("no server", func() bool { return len(status().GetClients()) == 0 })
	write("Please write the file again.")
	r.Eventually("the server started again", func() bool { return starts() == 2 })

	r.Until("the page again", wiringPage+`.querySelector('.dh h2')?.innerText === 'standin'`)
	r.Reach("standin is on")
	r.Press("Space")
	r.Eventually("it off", func() bool { return slices.Contains(status().GetDisabled(), "standin") })

	// The browser of a person who signed in with the password reads the page and is refused the rest, with the way on.
	turnOn(r)
	owner := newTab(t)
	// The two things this browser is refused.
	owner.Allow("LspService/Stop", "LspService/Add")
	owner.Size(1440, 900)
	owner.Go("http://" + r.Address + "/webapp/lsp/standin")
	owner.Until("the door", `document.activeElement?.id === 'door-password'`)
	owner.Type(password(r))
	owner.Press("Enter")
	owner.Until("the page", wiringPage+`?.querySelector('.dh h2')?.innerText === 'standin'`)
	owner.Press("r")
	owner.Until("the refusal and the way on", wiringPage+`.querySelector('.w-pagesaid .outcome.bad') && `+wiringPage+`.innerText.includes('Open this page from the terminal')`)
	owner.Shot("lsp-password")
	owner.Press("n")
	owner.Until("the form", inDialog+` && document.activeElement.matches('input')`)
	owner.Type("other")
	owner.Reach("Command")
	owner.Type("standin-ls")
	owner.Reach("File endings")
	owner.Type(".other")
	owner.Press("Enter")
	owner.Until("the refusal in the form", inDialog+`?.querySelector('.outcome.bad') && `+inDialog+`.innerText.includes('Open this page from the terminal') && `+inDialog+`.querySelector('input').value === 'other'`)

	// Removing what the person added.
	r.ReachBack("standin")
	r.Press("Delete")
	r.Until("the question", inDialog+`?.innerText.includes('Remove standin?')`)
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no server of the person's", func() bool { return find("standin") == nil })
}

// TestToolboxLanguageServerInstall asks for a server that has to be downloaded. This computer reaches nothing, so it stops at the refusal.
func TestToolboxLanguageServerInstall(t *testing.T) {
	r := open(t, options{Path: "lsp"})
	client := lspv1connect.NewLspServiceClient(r.Conn)
	id := ""
	for _, s := range ask(r, client.Status, &lspv1.StatusRequest{}).GetServers() {
		if s.GetInstallable() {
			id = s.GetId()
			break
		}
	}
	if id == "" {
		t.Skip("Every language server is on the PATH of this computer.")
	}
	r.Visit("lsp/" + id)
	r.Until("the server", wiringPage+`?.querySelector('.dh h2')?.innerText === `+quoted(id))
	r.Press("Escape", "i")
	r.Within(patience*8, "how it went", wiringPage+`.querySelector('.d .outcome')`)
	r.Shot("lsp-install")
	after := ask(r, client.Which, &lspv1.WhichRequest{Server: id}).GetPath() != ""
	if r.Has(".d .outcome.good") != after {
		t.Errorf("The page and the server differ on whether %s is installed (%v).", id, after)
	}
}
