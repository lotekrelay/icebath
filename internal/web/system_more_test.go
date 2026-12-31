package web

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	diagnosticsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1/diagnosticsv1connect"
	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1/installv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
)

// TestSystemServerProcess writes a memory dump and records the processor from a browser of the terminal.
func TestSystemServerProcess(t *testing.T) {
	r := system(t, options{}, "health?tab=process")
	dumps := func() int {
		return len(ask(r, diagnosticsv1connect.NewDiagnosticsServiceClient(r.Conn).Dumps, &diagnosticsv1.DumpsRequest{}).GetDumps())
	}
	r.See("No memory dump yet")
	r.Press("m")
	r.Eventually("a dump", func() bool { return dumps() == 1 })
	r.See("Asked for")
	r.Reach("Seconds to record")
	r.Clear()
	r.Type("0")
	r.See("Between 1 and 600 seconds.")
	r.Clear()
	r.Type("1")
	r.Press("Enter")
	r.See("Recorded for")
	r.depict("process-profiled")
}

// TestSystemTelemetry turns an export on after the question, sends a test that cannot arrive, and shows the failure as one.
func TestSystemTelemetry(t *testing.T) {
	// Nothing listens at this address, and only this computer could reach it.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "http://" + free.Addr().String()
	_ = free.Close()
	if _, err := http.Get(address); err == nil {
		t.Fatal("Something answers at ", address)
	}
	r := system(t, options{Prepare: func(r *rig) { setSystem(r, "monitoring.export.endpoint", address) }}, "logs?tab=telemetry")
	r.Allow("400", "412")
	r.onto("Collector export")
	r.Press("t")
	// The question is the server's.
	r.asked("What icebath does is then sent to the collector you set.")
	r.depict("telemetry-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	r.Until("the export to stay off", onSystem(`document.querySelector('.dh .sw')`)+`.getAttribute('aria-checked') === 'false'`)
	r.Press("t")
	r.asked("What icebath does is then sent to the collector you set.")
	r.agree()
	r.Until("the export on", onSystem(`document.querySelector('.dh .sw')`)+`.getAttribute('aria-checked') === 'true'`)
	r.Press("n")
	r.See("The test did not arrive.")
	r.depict("telemetry-test-failed")
}

// TestSystemUpkeep checks and compacts the store, and says what a piece of work would do before it does it.
func TestSystemUpkeep(t *testing.T) {
	r := system(t, options{Prepare: storeChats}, "storage?tab=upkeep")
	r.focused("Check the database")
	r.Press("Enter")
	r.Until("the verdict", onSystem(`document.querySelector('.sys-run .outcome')`))
	r.depict("upkeep-checked")
	r.Press("ArrowDown")
	r.focused("Compact the database")
	r.Press("u")
	r.Until("the store compacted", onSystem(`document.querySelector('.sys-run .outcome.good')`))
	r.Press("ArrowDown", "ArrowDown")
	r.focused("Delete empty conversations")
	r.Press("l")
	r.Until("what it would do", onSystem(`document.querySelector('.sys-run .outcome')`))
	r.depict("upkeep-looked")
	r.Press("End")
	r.focused("Switch the journal mode")
	r.Press("o")
	r.See("SQLite writes changes")
	r.depict("upkeep-options")
	r.Press("Escape")
	if len(chatIDs(r)) != len(storedChats) {
		t.Fatal("Upkeep lost a conversation.")
	}
}

// TestSystemJob starts the local model server, which this computer has no engine for. The job says why where it was started, and stands among the
// jobs.
func TestSystemJob(t *testing.T) {
	r := system(t, options{}, "services")
	r.row("llama.cpp")
	r.Until("its process", onSystem(`document.querySelector('.d .sys-line .btn')`))
	r.Reach("Start")
	r.Press("Enter")
	r.See("No llama.cpp engine is installed.")
	r.depict("job-failed")
	r.Visit("services?tab=jobs")
	r.See("No llama.cpp engine is installed.")
	r.depict("jobs")
	jobs := func() int {
		return len(ask(r, runnerv1connect.NewRunnerServiceClient(r.Conn).Jobs, &runnerv1.JobsRequest{}).GetJobs())
	}
	r.onto("failed")
	r.Press("Delete")
	r.asked("Remove ")
	r.agree()
	r.Eventually("the job gone", func() bool { return jobs() == 0 })
	r.See("No background job")
}

// TestSystemBackgroundService drives the background service through a stand-in for the service manager, which notes what it was asked. No service
// manager of this computer is in reach.
func TestSystemBackgroundService(t *testing.T) {
	dir, file := "", ""
	note := func(name, text string) { writeFile(t, filepath.Join(dir, name), text+"\n") }
	told := func(words string) bool {
		data, _ := os.ReadFile(filepath.Join(dir, "asked"))
		for line := range strings.Lines(string(data)) {
			said := strings.Fields(line)
			if !slices.ContainsFunc(strings.Fields(words), func(w string) bool { return !slices.Contains(said, w) }) {
				return true
			}
		}
		return false
	}
	r := system(t, options{Prepare: func(r *rig) {
		dir = filepath.Join(filepath.Dir(r.Dir), "manager")
		systemctl := `#!/bin/sh
echo "systemctl $*" >> '` + dir + `/asked'
read -r unit < '` + dir + `/unit'
read -r state < '` + dir + `/state'
for word in "$@"; do
	case "$word" in
	show) printf 'LoadState=loaded\nFragmentPath=%s\nDropInPaths=\nActiveState=%s\nUnitFileState=enabled\nNeedDaemonReload=no\n' "$unit" "$state" ;;
	start|restart) echo active > '` + dir + `/state' ;;
	stop) echo inactive > '` + dir + `/state' ;;
	esac
done
`
		for name, script := range map[string]string{"systemctl": systemctl, "loginctl": "#!/bin/sh\nexit 1\n"} {
			writeFile(t, filepath.Join(dir, "bin", name), script)
			if err := os.Chmod(filepath.Join(dir, "bin", name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		file = filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "systemd", "user", "icebath-test.service")
		if !strings.HasPrefix(file, filepath.Dir(r.Dir)+"/") {
			t.Fatalf("The service would be written to %s, outside the test's folder.", file)
		}
		writeFile(t, file, "# Written by icebath for a test.\n[Service]\nExecStart=\""+filepath.Join(dir, "icebath")+"\"\nEnvironment=\"ICEBATH_HOME="+r.Dir+"\"\n")
		note("unit", file)
		note("state", "inactive")
		note("asked", "")
		writeFile(t, filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "bus"), "")
		t.Setenv("PATH", filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		if at, err := exec.LookPath("systemctl"); err != nil || filepath.Dir(at) != filepath.Join(dir, "bin") {
			t.Fatalf("systemctl is %s and not the stand-in: %v", at, err)
		}
		r.Restart()
		if unit := ask(r, installv1connect.NewDaemonServiceClient(r.Conn).Report, &installv1.ReportRequest{}).GetUnit(); unit.GetFile() != file {
			t.Fatalf("The server found another service than the planted one: %v", unit)
		}
	}}, "connection?tab=service")
	r.See("stopped")
	r.depict("service-installed")
	r.Press("s")
	r.Eventually("the start", func() bool { return told("start icebath-test.service") })
	// The server waits up to 30 seconds for a server that the stand-in never starts.
	r.Within(time.Minute, "how it went", onSystem(`document.querySelector('.outcome')`))
	r.depict("service-started")
	r.Press("x")
	r.asked("Stop the background service?")
	r.depict("service-stop-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if told("stop icebath-test.service") {
		t.Fatal("A stray Enter stopped the service.")
	}
	r.Press("x")
	r.asked("Stop the background service?")
	r.agree()
	r.Eventually("the stop", func() bool { return told("stop icebath-test.service") })
	r.Until("a way to remove it", onSystem(`document.querySelector('.sys-block header')`)+`.innerText.includes('Start it') && !`+onSystem(`document.querySelector('[aria-busy=true]')`))
	r.Press("Delete")
	r.asked("Remove the background service?")
	r.agree()
	r.See("Not installed")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("The definition is still there: ", err)
	}
}

// TestSystemTakesAConversationOver reads a conversation of another agent before it is taken over, and finds it among the server's own after.
func TestSystemTakesAConversationOver(t *testing.T) {
	r := system(t, options{Prepare: func(r *rig) {
		home := filepath.Dir(r.Dir)
		for _, i := range ask(r, sessionsOf(r).Importers, &sessionsv1.ImportersRequest{}).GetImporters() {
			if !strings.HasPrefix(i.GetFolder(), home+"/") {
				t.Fatalf("%s is read from %s, outside the test's folder.", i.GetTitle(), i.GetFolder())
			}
			if i.GetTitle() != "Claude Code" {
				continue
			}
			var lines strings.Builder
			for n, text := range []string{"Why does the parser drop the last line?", "It stops at the end of the buffer.\n\n- Read once more\n- Keep the rest"} {
				role := []string{"user", "assistant"}[n]
				line, _ := json.Marshal(map[string]any{"type": role, "sessionId": "parser", "cwd": "/work/parser", "timestamp": time.Now().UTC().Format(time.RFC3339), "message": map[string]any{"role": role, "content": text}})
				lines.Write(append(line, '\n'))
			}
			writeFile(t, filepath.Join(i.GetFolder(), "-work-parser", "parser.jsonl"), lines.String())
		}
	}}, "storage?tab=import")
	r.onto("OpenClaw")
	r.Press("ArrowRight", "Space")
	r.See("Why does the parser drop the last line?")
	r.See("Keep the rest")
	r.depict("import-conversation")
	r.onto("/work/parser")
	r.Press("i")
	r.Eventually("the conversation", func() bool { return len(chatIDs(r)) == 1 })
	r.See("taken over")
}

// TestSystemSnapshots takes a snapshot, names what a clean-up deletes, and deletes one after the question.
func TestSystemSnapshots(t *testing.T) {
	snapshots := func(r *rig) int {
		n := 0
		for _, s := range ask(r, backupv1connect.NewBackupServiceClient(r.Conn).Snapshots, &backupv1.SnapshotsRequest{}).GetSnapshots() {
			if s.GetReason() == "snapshot" {
				n++
			}
		}
		return n
	}
	r := system(t, options{Prepare: settledDatabases}, "backups?tab=snapshots")
	for i, label := range []string{"Before the first change", "Before the second change"} {
		r.Until("no dialog", `!document.querySelector('.scrim')`)
		r.Press("n")
		r.Type(label)
		r.Press("Enter")
		r.Eventually("the snapshot "+label, func() bool { return snapshots(r) == i+1 })
	}
	r.Until("no dialog", `!document.querySelector('.scrim')`)
	r.See("Before the second change")
	r.Press("o")
	r.Clear()
	r.Type("1")
	r.Until("what goes", `document.querySelector('.dialog').innerText.includes('Before the first change') && !document.querySelector('.dialog').innerText.includes('Before the second change')`)
	r.depict("snapshots-old")
	r.Reach("Delete them")
	r.Press("Enter")
	r.Eventually("one snapshot by hand", func() bool { return snapshots(r) == 1 })
}

// TestSystemKeepsTheWebClientOn turns the web client on after the question says who can sign in then.
func TestSystemKeepsTheWebClientOn(t *testing.T) {
	r := system(t, options{}, "connection?tab=web")
	state := func() webappv1.State {
		return ask(r, webappv1connect.NewWebappServiceClient(r.Conn).Get, &webappv1.GetRequest{}).GetState()
	}
	r.See("It is on for this visit.")
	r.Reach("Keep the web client on")
	r.Press("Space")
	r.asked("Keep the web client on?")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if got := state(); got != webappv1.State_STATE_SESSION {
		t.Fatalf("A stray Enter changed the web client: %v", got)
	}
	r.Press("Space")
	r.asked("Keep the web client on?")
	r.agree()
	r.Eventually("the web client on", func() bool { return state() == webappv1.State_STATE_ON })
	r.See("It stays on with the server.")
}
