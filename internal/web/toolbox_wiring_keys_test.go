package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
)

// TestToolboxMcpKeys gives a server its key in both ways the page has: as its key, and as a token in a header of its settings.
func TestToolboxMcpKeys(t *testing.T) {
	keyed := wiringNewMCP(t, &wiringMCP{Key: "key-one"})
	r := open(t, options{Path: "mcp/one?part=connection", Prepare: func(r *rig) {
		client := mcpv1connect.NewMcpServiceClient(r.Conn)
		for _, name := range []string{"one", "two"} {
			ask(r, client.Save, &mcpv1.SaveRequest{Name: name, Settings: `{"url":"` + keyed.URL + `"}`})
		}
	}})
	answers := func(name string) bool {
		return ask(r, mcpv1connect.NewMcpServiceClient(r.Conn).Probe, &mcpv1.ProbeRequest{Name: name}).GetOk()
	}
	r.Until("the server", wiringPage+`?.querySelector('.dh h2')?.innerText === 'one' && `+wiringPage+`.querySelector('input[type=password]')`)
	r.Press("Escape")
	if answers("one") {
		t.Fatal("The server answers without a key.")
	}
	r.Reach("API key or token")
	r.Type("key-one")
	r.Press("Enter")
	r.Eventually("the key at work", func() bool { return answers("one") })
	r.Until("the field empty", wiringPage+`.querySelector('.tabbody input[type=password]').value === ''`)

	r.Visit("mcp/two?part=configuration")
	r.Until("the settings", wiringPage+`.querySelector('.dh h2')?.innerText === 'two' && `+wiringPage+`.querySelector('textarea')`)
	r.Reach("Send a token in a header")
	r.Press("Enter")
	r.Reach("Token")
	r.Type("key-one")
	r.Press("Enter")
	r.Until("the header with the name of the token", wiringPage+`.querySelector('textarea').value.includes('Bearer ${')`)
	r.Shot("mcp-token")
	r.ReachBack("Save")
	r.Press("Enter")
	r.Eventually("the token at work", func() bool { return answers("two") })
	if r.Shows("key-one") {
		t.Error("The page shows the key.")
	}
}

// TestToolboxMcpFromSource adds an entry of the catalog that is downloaded with git and set up first, and removes it with its folder.
func TestToolboxMcpFromSource(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("This computer has no git.")
	}
	repo := filepath.Join(scratch(t), "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "server.sh"), []byte("#!/bin/sh\ncat >/dev/null\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := open(t, options{Path: "mcp", Prepare: func(r *rig) {
		for _, args := range [][]string{{"init", "-q", "-b", "v1"}, {"add", "."}, {"-c", "user.name=test", "-c", "user.email=test@example.test", "commit", "-q", "-m", "First"}} {
			if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		wiringCatalog(r, map[string]string{"built": "manifest_version: 1\nname: built\ndescription: Built from its source\nsource: https://docs.example.test/built\ntransport:\n  type: stdio\n  command: ${INSTALL_DIR}/server.sh\ninstall:\n  type: git\n  url: " + repo + "\n  ref: v1\n  bootstrap:\n    - echo everything is set up\nauth:\n  type: none\n"})
	}})
	r.Until("the empty page", wiringPage+`?.innerText.includes('No server yet')`)
	r.Press("Escape", "a")
	r.Until("the catalog", inDialog+`?.querySelectorAll('.pick').length === 1`)
	r.Type("built")
	r.Press("Enter")
	r.Until("the entry", inDialog+`?.querySelector('.w-entry-name')?.innerText === 'built'`)
	r.Reach("Download it first")
	r.Press("Enter")
	r.Until("what it printed", inDialog+`.innerText.includes('everything is set up') && `+inDialog+`.querySelector('.outcome.good')`)
	r.Shot("mcp-from-source")
	r.Reach("Add it")
	r.Press("Enter")
	r.Eventually("the server", func() bool { return wiringServer(r, "built") != nil })
	r.Until("it on the page", `!`+inDialog+` && document.querySelector('.page:not([hidden]) .dh h2')?.innerText === 'built'`)
	command := wiringServer(r, "built").GetCommand()
	folder := filepath.Join(r.Dir, "profiles", "default", "mcp-installs", "built")
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("The folder of %s: %v", command, err)
	}
	r.Reach("Remove")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Remove built?')`)
	r.ReachBack("Also delete the folder")
	r.Press("Space")
	r.ReachBack("Remove")
	r.Press("Enter")
	r.Eventually("no server", func() bool { return wiringServer(r, "built") == nil })
	// The folder goes after the server, before the call answers.
	r.Eventually("no folder", func() bool { _, err := os.Stat(folder); return os.IsNotExist(err) })
}

// TestToolboxWiringMemoryOverTime corrects a note on the page of what the agent learned and forgets another, and asks for a memory service that needs a key.
func TestToolboxWiringMemoryOverTime(t *testing.T) {
	r := open(t, options{Path: "memory?tab=journey", Prepare: func(r *rig) {
		client := memoryv1connect.NewMemoryServiceClient(r.Conn)
		for _, text := range []string{"The tests run with make check.", "The door sticks."} {
			ask(r, client.Add, &memoryv1.AddRequest{Target: "memory", Text: text})
		}
	}})
	client := memoryv1connect.NewMemoryServiceClient(r.Conn)
	r.Until("the notes", wiringPage+`?.querySelectorAll('.srv').length === 2`)
	r.Press("Escape")
	r.Reach("Find what it learned")
	r.Type("door")
	r.Until("the one", wiringPage+`.querySelectorAll('.srv').length === 1 && `+wiringPage+`.querySelector('.d .written')?.innerText.includes('The door sticks.')`)
	r.Reach("Correct")
	r.Press("Enter")
	r.Reach("Its text")
	r.Clear()
	r.Type("The door is mended.")
	r.Reach("Save it")
	r.Press("Enter")
	r.Eventually("the corrected note", func() bool {
		return strings.Contains(strings.Join(wiringNotes(r, "memory"), "\n"), "The door is mended.")
	})
	r.Until("it on the page", wiringPage+`.querySelector('.d .written')?.innerText.includes('mended')`)
	r.Reach("Forget")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('The door is mended.')`)
	r.ReachBack("Forget it")
	r.Press("Enter")
	r.Eventually("one note", func() bool { return len(wiringNotes(r, "memory")) == 1 })

	r.Visit("memory?tab=services")
	r.Until("a service", wiringPage+`.querySelector('.tabbody .dh h2') && `+wiringPage+`.querySelector('.tabbody .form')`)
	r.Reach("Use this service")
	r.Press("Enter")
	r.Within(patience*4, "how it went", wiringPage+`.querySelector('.tabbody .form .outcome')`)
	r.Shot("memory-service-needs")
	state := ask(r, client.State, &memoryv1.StateRequest{})
	if r.Has(".tabbody .form .outcome.good") || (state.GetService() == "") != r.Has(".tabbody .form .outcome.bad") {
		t.Errorf("The page and the server differ: the server uses %q.", state.GetService())
	}
	if state.GetService() != "" {
		r.Reach("Stop using it")
		r.Press("Enter")
		r.Until("the question", inDialog)
		r.ReachBack("Stop using it")
		r.Press("Enter")
		r.Eventually("the notes alone", func() bool { return ask(r, client.State, &memoryv1.StateRequest{}).GetService() == "" })
	}
}
