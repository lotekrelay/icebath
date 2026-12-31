package web

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	machinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1/machinev1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1/diskcleanupv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
)

// stored is a conversation the server has before a test of the System place opens its window.
type stored struct {
	id, title, source string
	days              int // Since it was last used.
	messages          int
	pinned            bool
}

var storedChats = []stored{
	{id: "20250101_090000_aaaaaa", title: "Rename the build targets", source: "tui", days: 200, messages: 6},
	{id: "20250102_090000_bbbbbb", title: "Why the nightly export stalls", source: "telegram", days: 150, messages: 14},
	{id: "20250103_090000_cccccc", title: "Draft the release notes", source: "tui", days: 120, messages: 4},
	{id: "20250104_090000_dddddd", title: "Keep this one", source: "tui", days: 300, messages: 2, pinned: true},
	{id: "20251201_090000_eeeeee", title: "Plan the week", source: "desktop", days: 1, messages: 8},
}

func sessionsOf(r *rig) sessionsv1connect.SessionServiceClient {
	return sessionsv1connect.NewSessionServiceClient(r.Conn)
}

// storeChats puts conversations of the past into the store.
func storeChats(r *rig) {
	r.t.Helper()
	var all []*sessionsv1.Transcript
	for _, c := range storedChats {
		at := time.Now().Add(-time.Duration(c.days) * 24 * time.Hour)
		s := &sessionsv1.Session{Id: c.id, Title: c.title, Source: c.source, Created: timestamppb.New(at.Add(-time.Hour)), Updated: timestamppb.New(at), Ended: timestamppb.New(at), EndReason: "new_session", Model: "model-a"}
		var messages []*sessionsv1.Message
		for i := range c.messages {
			messages = append(messages, &sessionsv1.Message{Role: []sessionsv1.Role{sessionsv1.Role_ROLE_USER, sessionsv1.Role_ROLE_ASSISTANT}[i%2],
				Text: fmt.Sprintf("Message %d of %s. ", i+1, c.title) + strings.Repeat("words ", 60), Time: timestamppb.New(at.Add(time.Duration(i-60) * time.Minute))})
		}
		all = append(all, &sessionsv1.Transcript{Session: s, Messages: messages})
	}
	if got := ask(r, sessionsOf(r).Import, &sessionsv1.ImportRequest{Transcripts: all}); len(got.GetIds()) != len(storedChats) {
		r.t.Fatalf("The server took %d of %d conversations.", len(got.GetIds()), len(storedChats))
	}
	for _, c := range storedChats {
		if c.pinned {
			ask(r, sessionsOf(r).Mark, &sessionsv1.MarkRequest{Id: c.id, Pinned: new(true)})
		}
	}
}

// chatIDs returns the conversations the server has.
func chatIDs(r *rig) map[string]bool {
	r.t.Helper()
	all := map[string]bool{}
	for _, s := range ask(r, sessionsOf(r).List, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeArchived: true, IncludeHidden: true, IncludeEmpty: true}}).GetSessions() {
		all[s.GetId()] = true
	}
	return all
}

// depict takes a picture in which the account the tests run under and the make of this computer have other names. Health and Connection show both.
func (r *rig) depict(name string) {
	r.t.Helper()
	words := map[string]string{}
	if me, err := user.Current(); err == nil {
		words[me.Username], words[me.Name] = "person", "Person"
	}
	facts := ask(r, machinev1connect.NewMachineServiceClient(r.Conn).Facts, &machinev1.FactsRequest{}).GetMachine()
	words[facts.GetCpuModel()], words[facts.GetOsRelease()] = "A processor", "6.1"
	delete(words, "")
	data, err := json.Marshal(words)
	if err != nil {
		r.t.Fatal(err)
	}
	r.Eval(`(words => { for (const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); w.nextNode();) for (const [from, to] of Object.entries(words)) { const text = w.currentNode.data.replace(new RegExp('(?<![A-Za-z0-9])' + RegExp.escape(from) + '(?![A-Za-z0-9])', 'g'), to); if (text !== w.currentNode.data) w.currentNode.data = text } })(`+string(data)+`)`, nil)
	r.Shot(name)
}

func setSystem(r *rig, key, value string) {
	r.t.Helper()
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: key, Value: value, Consented: true})
}

func cleanupOf(r *rig) *diskcleanupv1.StatusResponse {
	r.t.Helper()
	return ask(r, diskcleanupv1connect.NewDiskCleanupServiceClient(r.Conn).Status, &diskcleanupv1.StatusRequest{})
}

// noteFiles makes files in the scratch folder of the test and has the server note each under a kind: a test file is due at once, a table is
// asked about, and research stays.
func noteFiles(r *rig, kinds map[string]string) map[string]string {
	r.t.Helper()
	paths := map[string]string{}
	folder := filepath.Join(filepath.Dir(r.Dir), "scratch")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		r.t.Fatal(err)
	}
	setSystem(r, "disk_cleanup.folders", "["+folder+"]")
	for name, kind := range kinds {
		path := filepath.Join(folder, name)
		writeFile(r.t, path, strings.Repeat("temporary ", 4000))
		if got := ask(r, diskcleanupv1connect.NewDiskCleanupServiceClient(r.Conn).Track, &diskcleanupv1.TrackRequest{Path: path, Category: kind}); !got.GetTracked() {
			r.t.Fatalf("%s is not noted: %s", path, got.GetSaid())
		}
		paths[name] = path
	}
	return paths
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// agentRuns is a command the agent runs in the background.
type agentRuns struct {
	text string
	pty  bool
}

func processesOf(r *rig, session string) []*terminalv1.Process {
	r.t.Helper()
	return ask(r, terminalv1connect.NewProcessServiceClient(r.Conn).List, &terminalv1.ListRequest{SessionId: session}).GetProcesses()
}

// runInBackground has the agent start commands in a conversation of their own, and returns it once the server lists them.
func runInBackground(r *rig, m *model, title string, commands ...agentRuns) string {
	r.t.Helper()
	// A zsh without a start-up file asks its first questions before it runs anything.
	writeFile(r.t, filepath.Join(os.Getenv("HOME"), ".zshrc"), "")
	var turns []say
	for _, c := range commands {
		turns = append(turns, say{Tool: "terminal", Args: map[string]any{"command": c.text, "background": true, "pty": c.pty}})
	}
	m.On("RUN "+title, append(turns, say{Text: "They run."})...)
	id := ask(r, sessionsOf(r).Create, &sessionsv1.CreateRequest{Title: title, Directory: r.server.Dir}).GetSession().GetId()
	ask(r, agentv1connect.NewAgentServiceClient(r.Conn).Send, &agentv1.SendRequest{SessionId: id, Text: "RUN " + title, RequestId: title})
	for end := time.Now().Add(2 * time.Minute); len(processesOf(r, id)) < len(commands); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("The agent started %d of %d commands. The model was asked %q and told %q.", len(processesOf(r, id)), len(commands), m.Asked(), m.Told())
		}
	}
	return id
}
