package web

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1/migratev1connect"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1/updatev1connect"
)

const goplsPath = "golang.org/x/tools/gopls"

// goModules is a Go module proxy on loopback with a small program in place of gopls, which the server builds with this computer's own Go. It is
// the one program that installs from start to end without the network.
func goModules(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(r.URL.Path, "/"+goplsPath+"/@")
	if !ok {
		http.NotFound(w, r)
		return
	}
	info := func(version string) { fmt.Fprintf(w, `{"Version":%q,"Time":"2026-01-02T03:04:05Z"}`, version) }
	if rest == "latest" {
		info("v0.25.0")
		return
	}
	file := strings.TrimPrefix(rest, "v/")
	if file == "list" {
		_, _ = io.WriteString(w, "v0.24.0\nv0.25.0\n")
		return
	}
	version := strings.TrimSuffix(file, filepath.Ext(file))
	if version != "v0.24.0" && version != "v0.25.0" {
		http.NotFound(w, r)
		return
	}
	mod := "module " + goplsPath + "\n\ngo 1.21\n"
	switch filepath.Ext(file) {
	case ".info":
		info(version)
	case ".mod":
		_, _ = io.WriteString(w, mod)
	case ".zip":
		var data bytes.Buffer
		z := zip.NewWriter(&data)
		for name, text := range map[string]string{"go.mod": mod, "main.go": "package main\n\nfunc main() { println(\"gopls " + version + "\") }\n"} {
			f, _ := z.Create(goplsPath + "@" + version + "/" + name)
			_, _ = io.WriteString(f, text)
		}
		_ = z.Close()
		_, _ = w.Write(data.Bytes())
	default:
		http.NotFound(w, r)
	}
}

func programOf(r *rig, name string) *packagesv1.Program {
	r.t.Helper()
	all := ask(r, packagesv1connect.NewPackageServiceClient(r.Conn).List, &packagesv1.ListRequest{}).GetPrograms()
	i := slices.IndexFunc(all, func(p *packagesv1.Program) bool { return p.GetName() == name })
	if i < 0 {
		r.t.Fatalf("The server lists no %s.", name)
	}
	return all[i]
}

// TestSystemPrograms installs, verifies and removes a program through a module proxy on loopback, and reads each effect back.
func TestSystemPrograms(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(goModules))
	t.Cleanup(web.Close)
	r := system(t, options{Prepare: func(r *rig) {
		// The server started before this, so it starts again with the proxy. The module cache is the test's own.
		for name, value := range map[string]string{"GOPROXY": web.URL, "GOMODCACHE": filepath.Join(filepath.Dir(r.Dir), "mod"), "GOFLAGS": "-modcacherw", "GOSUMDB": "off", "GONOSUMDB": "*", "GOTOOLCHAIN": "local"} {
			t.Setenv(name, value)
		}
		r.Restart()
	}}, "programs")
	r.row("gopls")
	r.depict("programs")
	if v := programOf(r, "gopls").GetVersion(); v != "" {
		t.Fatalf("gopls %s is installed already.", v)
	}
	over := func(what string) {
		t.Helper()
		r.Within(3*time.Minute, what, onSystem(`document.querySelector('.sys-band .outcome')`))
	}
	r.Press("v")
	r.See("Pin gopls")
	r.Type("0.24.0")
	r.Press("Tab", "Enter")
	r.asked("Pin gopls to 0.24.0?")
	r.agree()
	over("the end of the pin")
	if p := programOf(r, "gopls").GetPinned(); !strings.Contains(p, "0.24.0") {
		t.Fatalf("The version in force is %q.", p)
	}
	r.row("gopls")
	r.Press("i")
	r.Eventually("the start of the installation", func() bool { return r.Has(".sys-band .st.run") || programOf(r, "gopls").GetVersion() != "" })
	over("the end of the installation")
	if v := programOf(r, "gopls").GetVersion(); !strings.Contains(v, "0.24.0") {
		t.Fatalf("The installed version is %q.", v)
	}
	r.depict("program-installed")
	r.Visit("programs?tab=verify")
	r.See("Is everything as it was installed")
	r.Press("y")
	r.Within(time.Minute, "the verdict", `[...`+onSystem(`document.querySelectorAll('.grid tr')`)+`].some(x => x.innerText.includes('gopls') && x.innerText.includes('as it was installed'))`)
	r.depict("programs-verified")
	r.Visit("programs")
	r.row("gopls")
	r.Press("Delete")
	r.asked("gopls?")
	r.depict("program-remove")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if programOf(r, "gopls").GetVersion() == "" {
		t.Fatal("A stray Enter removed the program.")
	}
	r.Press("Delete")
	r.asked("gopls?")
	r.agree()
	r.Eventually("the program gone", func() bool { return programOf(r, "gopls").GetVersion() == "" })
	r.Visit("programs?tab=history")
	r.Until("the runs", onSystem(`document.querySelectorAll('.srv').length > 2`))
	r.depict("programs-history")
}

func archivesOf(r *rig) []*backupv1.Archive {
	r.t.Helper()
	return ask(r, backupv1connect.NewBackupServiceClient(r.Conn).Archives, &backupv1.ArchivesRequest{}).GetArchives()
}

// settledDatabases waits until the server wrote the tables of its databases, some moments after it starts. A backup before that holds empty files.
func settledDatabases(r *rig) {
	r.t.Helper()
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if info, err := os.Stat(filepath.Join(r.Dir, "bots", "bots.db-wal")); err == nil && info.Size() > 0 {
			return
		}
	}
	r.t.Fatal("The server never wrote its databases.")
}

// giveFile gives a file to the file field that shows, as the browser's own dialog does.
func (r *rig) giveFile(path string) {
	r.t.Helper()
	var node struct{ Result struct{ ObjectID string } }
	r.must(r.b.call(r.session, "Runtime.evaluate", map[string]any{"expression": `[...document.querySelectorAll('input[type=file]')].findLast(e => e.checkVisibility())`}, &node))
	r.must(r.b.call(r.session, "DOM.setFileInputFiles", map[string]any{"files": []string{path}, "objectId": node.Result.ObjectID}, nil))
}

// TestSystemBackup makes a backup, downloads it, and restores it into a fresh server that never saw it.
func TestSystemBackup(t *testing.T) {
	const notes = "The notes of the first server.\n"
	r := system(t, options{Prepare: func(r *rig) {
		storeChats(r)
		settledDatabases(r)
		writeFile(t, filepath.Join(r.Dir, "profiles", "default", "SOUL.md"), notes)
	}}, "backups")
	dir := sysDownloads(r)
	r.See("No backup yet")
	r.Press("n")
	r.See("It would hold")
	r.depict("backup-new")
	r.Reach("Make it")
	r.Press("Enter")
	r.Eventually("an archive", func() bool { return len(archivesOf(r)) == 1 })
	r.Until("the archive in the list", onSystem(`document.querySelector('.srv')`))
	r.depict("backup-made")
	r.onto("made by hand")
	r.Press("y")
	r.See("Every file in it is as it was packed")
	r.Press("d")
	r.See("is saved.")
	file := savedFile(r, dir, ".zip")
	if info, err := os.Stat(file); err != nil || info.Size() != archivesOf(r)[0].GetSize() {
		t.Fatalf("The download is not the archive of %d bytes: %v %v", archivesOf(r)[0].GetSize(), info, err)
	}
	r.depict("backup-downloaded")

	fresh := system(t, options{Prepare: settledDatabases}, "backups")
	if fresh.Dir == r.Dir || len(chatIDs(fresh)) != 0 {
		t.Fatal("The second server is not a fresh one.")
	}
	fresh.See("No backup yet")
	fresh.Press("u")
	fresh.See("Restore an archive of this computer")
	fresh.giveFile(file)
	fresh.Reach("Send it")
	fresh.Press("Enter")
	fresh.See("signed by another icebath")
	fresh.depict("backup-uploaded")
	fresh.Reach("Choose what to restore")
	fresh.Press("Enter")
	fresh.See("First a snapshot of what is replaced is taken")
	fresh.asked("What it replaces")
	fresh.depict("backup-restore")
	fresh.Press("Shift+Tab", "Enter")
	// Another server signed it, and the window that reads this server back has the profile open. Both are asked about, and Enter alone passes neither.
	fresh.asked("Trust this backup?")
	fresh.depict("backup-trust")
	fresh.Press("Shift+Tab", "Enter")
	fresh.asked("Restore while other windows are open?")
	fresh.agree()
	fresh.See("restored.")
	fresh.depict("backup-restored")
	if data, _ := os.ReadFile(filepath.Join(fresh.Dir, "profiles", "default", "SOUL.md")); string(data) != notes {
		t.Fatalf("The notes are %q after the restore.", data)
	}
	fresh.Eventually("the conversations of the first server", func() bool { all := chatIDs(fresh); return all[storedChats[0].id] && all[storedChats[4].id] })
	fresh.See("Put it back")
	fresh.Visit("backups?tab=snapshots")
	fresh.See("before a restore")
	fresh.depict("backup-snapshots")
}

// TestSystemDeletesConversations deletes what the list shows and nothing else.
func TestSystemDeletesConversations(t *testing.T) {
	r := system(t, options{Prepare: storeChats}, "storage?tab=prune")
	listed := func(n int) string {
		return onSystem(`document.querySelectorAll('.grid tbody tr[data-row]').length`) + " === " + itoa(n)
	}
	r.Within(2*patience, "what fits", listed(3))
	r.depict("prune")
	r.Reach("Rename the build targets")
	r.Press("Delete")
	r.asked("Delete 3 conversations?")
	r.Until("which ones", `[...document.querySelectorAll('[role=dialog]')].at(-1).innerText.includes('Why the nightly export stalls')`)
	r.depict("prune-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if len(chatIDs(r)) != len(storedChats) {
		t.Fatal("A stray Enter deleted conversations.")
	}
	r.Press("Delete")
	r.asked("Delete 3 conversations?")
	r.agree()
	r.See("Deleted 3 conversations")
	if left := chatIDs(r); len(left) != 2 || !left[storedChats[3].id] || !left[storedChats[4].id] {
		t.Fatalf("The server has %v left.", left)
	}
}

// TestSystemExportsAndRestores saves conversations as files of this computer, and brings an export back into a fresh server.
func TestSystemExportsAndRestores(t *testing.T) {
	r := system(t, options{Prepare: storeChats}, "storage?tab=exports")
	dir := sysDownloads(r)
	r.See("To bring back later")
	r.Press("l")
	r.Until("what it would hold", onSystem(`document.querySelectorAll('.grid tbody tr[data-row]').length === 5`))
	r.depict("exports")
	r.Press("s")
	export := savedFile(r, dir, ".jsonl")
	if data, err := os.ReadFile(export); err != nil || !strings.Contains(string(data), storedChats[1].id) {
		t.Fatalf("The export lacks a conversation: %v", err)
	}
	r.Reach("To bring back later")
	r.Press("ArrowDown", "Space")
	r.Until("Markdown", `document.activeElement.getAttribute('aria-checked') === 'true' && document.activeElement.innerText.includes('Markdown')`)
	r.Press("s")
	z, err := zip.OpenReader(savedFile(r, dir, ".zip"))
	if err != nil {
		t.Fatal("The archive of the files cannot be read: ", err)
	}
	defer z.Close()
	if len(z.File) != 5 {
		t.Fatalf("The archive has %d files.", len(z.File))
	}
	for _, f := range z.File {
		in, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if data, err := io.ReadAll(in); err != nil || len(data) == 0 {
			t.Fatalf("%s in the archive: %d bytes, %v", f.Name, len(data), err)
		}
	}
	fresh := system(t, options{}, "storage?tab=exports")
	fresh.See("Bring an export back")
	fresh.giveFile(export)
	fresh.Reach("Bring them back")
	fresh.Press("Enter")
	fresh.Eventually("the conversations", func() bool { return len(chatIDs(fresh)) == 5 })
	fresh.depict("exports-restored")
}

// TestSystemImportsAnotherAgent plans what would come from another agent, imports it, and takes it back.
func TestSystemImportsAnotherAgent(t *testing.T) {
	migrate := func(r *rig) migratev1connect.MigrateServiceClient {
		return migratev1connect.NewMigrateServiceClient(r.Conn)
	}
	r := system(t, options{Prepare: func(r *rig) {
		home := os.Getenv("HOME")
		writeFile(t, filepath.Join(home, ".claude", "CLAUDE.md"), "Always answer in short sentences.\n")
		writeFile(t, filepath.Join(home, ".claude", "commands", "tidy.md"), "Tidy the folder and say what changed.\n")
		writeFile(t, filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"allow":["Bash(ls:*)"]}}`)
		for _, s := range ask(r, migrate(r).Sources, &migratev1.SourcesRequest{}).GetSources() {
			for _, p := range s.GetPlaces() {
				if !strings.HasPrefix(p.GetPath(), filepath.Dir(home)) {
					t.Fatalf("The server would import from %s, which is outside the test's folder.", p.GetPath())
				}
			}
		}
	}}, "backups?tab=import")
	imports := func() []*migratev1.Standing {
		return ask(r, migrate(r).Imports, &migratev1.ImportsRequest{}).GetImports()
	}
	r.onto("can be imported")
	r.depict("import")
	r.Press("i")
	r.See("items come")
	r.depict("import-plan")
	if len(imports()) != 0 {
		t.Fatal("Planning imported something.")
	}
	r.Press("I")
	r.asked("Import ")
	r.depict("import-question")
	r.agree()
	r.Eventually("the import", func() bool {
		all := imports()
		return len(all) == 1 && all[0].GetLast().GetState() == "done" && all[0].GetLast().GetLanded() > 0
	})
	r.depict("imported")
	r.Reach("The other agents")
	r.Press("Enter")
	r.onto("imported")
	r.Press("ArrowDown")
	r.See("Take it back")
	r.Press("z")
	r.asked("Take back what came from")
	r.agree()
	r.Eventually("the import taken back", func() bool { all := imports(); return len(all) == 1 && all[0].GetLast().GetState() == "undone" })
}

// TestSystemUpdatesAndRemoval shows a failed look as failed, and stops an uninstall at its last question.
func TestSystemUpdatesAndRemoval(t *testing.T) {
	r := system(t, options{}, "updates")
	r.Until("the state", onSystem(`document.querySelector('.kv')`))
	r.Press("c")
	r.Within(time.Minute, "how the look went", onSystem(`document.querySelector('.outcome.bad')`))
	r.depict("updates-failed")
	if ask(r, updatev1connect.NewUpdateServiceClient(r.Conn).Status, &updatev1.StatusRequest{}).GetOffer().GetFailure() == "" {
		t.Fatal("The server says the look did not fail.")
	}
	if r.Shows("up to date") {
		t.Fatal("A look that failed is shown as good news.")
	}
	r.Visit("updates?remove=plan")
	r.Until("the plan", onSystem(`document.querySelector('.sys-remove .grid tbody tr[data-row]')`))
	r.onto("to go on")
	var word string
	r.Eval(`document.activeElement.labels[0].innerText.split(' ')[1]`, &word)
	r.Type(word + "x")
	r.Until("a button that stays off", `[...`+onSystem(`document.querySelectorAll('.sys-remove .btn')`)+`].find(b => b.innerText.includes('Remove icebath')).disabled`)
	r.Clear()
	r.Type(word)
	r.Press("Enter")
	if r.Has(".scrim") {
		t.Fatal("Enter in the field went past the button.")
	}
	r.depict("uninstall")
	r.Reach("Remove icebath")
	r.Press("Enter")
	r.asked("Remove icebath from")
	r.depict("uninstall-question")
	r.Press("Enter")
	r.Until("the question to close", `!document.querySelector('.scrim')`)
	if _, err := os.Stat(filepath.Join(r.Dir, "profiles", "default")); err != nil {
		t.Fatal("Something was removed: ", err)
	}
}

// sysCalls makes calls over a window's own link and returns "ok" or the code of the refusal for each.
const sysCalls = `(async (wanted) => {
  const { send } = await import('/webapp/js/link/call.js')
  const out = {}
  for (const [module, service, method, request] of wanted) {
    const gen = await import('/webapp/js/gen/' + module + '.js')
    try { await send(gen[service][method](request), { wait: 20000 }); out[method] = 'ok' } catch (e) { out[method] = e.code }
  }
  return out
})`

// TestSystemStandings calls what only a client on the server's computer may, from a browser of the terminal and from one with the password, and
// looks at what the second one is shown on every page.
func TestSystemStandings(t *testing.T) {
	r := system(t, options{}, "health")
	other := byPassword(r, "health")
	r.Allow("")
	other.Allow("")
	from := func(p *tab, list string) map[string]string {
		t.Helper()
		p.Eval(`void `+sysCalls+`(`+list+`).then(out => { window.told = out }, e => { window.told = { failed: String(e) } })`, nil)
		p.Within(time.Minute, "the answers", "window.told")
		var out map[string]string
		p.Eval("(() => { const t = window.told; delete window.told; return t })()", &out)
		return out
	}
	// Each is harmless where it is allowed: a dump goes into the test's folder, and nothing is owed, waiting or imported.
	const local = `[['diagnostics', 'DiagnosticsService', 'Dumps', {}], ['diagnostics', 'DiagnosticsService', 'HeapDump', {}], ['diagnostics', 'DiagnosticsService', 'CpuProfile', { duration: 100 }], ['migrate', 'MigrateService', 'Imports', { look: true }]]`
	for method, code := range from(r.tab, local) {
		if code == "permission_denied" {
			t.Errorf("%s refuses a browser of the terminal.", method)
		}
	}
	// The changes to the background service are called where they are refused alone.
	const service = `[['install', 'DaemonService', 'Start', {}], ['install', 'DaemonService', 'Stop', {}], ['install', 'DaemonService', 'Restart', {}], ['install', 'DaemonService', 'Remove', {}], ['install', 'DaemonService', 'Install', { manual: true }]]`
	for _, list := range []string{local, service} {
		for method, code := range from(other, list) {
			if code != "permission_denied" {
				t.Errorf("%s answers a browser with the password %s.", method, code)
			}
		}
	}
	goTo := func(path string) {
		other.Eval("import('/webapp/js/core/router.js').then(m => { m.go('/webapp/"+path+"') })", nil)
	}
	shown := func(path string, words ...string) {
		t.Helper()
		goTo(path)
		for _, w := range words {
			other.Until(path+" with "+w, onSystem(`document.querySelector('.sys')`)+`?.innerText.includes(`+quoted(w)+`)`)
		}
	}
	const way = "Open this page from the terminal"
	shown("health?tab=process", "can only be made from a client on the computer that runs icebath", way, "Memory of the computer")
	other.Shot("password-process")
	shown("storage", "Memory dumps:", "Conversations")
	other.Shot("password-storage")
	shown("connection?tab=service", "only a client there changes it")
	other.Shot("password-service")
	goTo("connection?tab=web")
	other.Until("the browsers", onSystem(`document.querySelectorAll('.grid tbody tr[data-row]').length === 2`))
	other.Press("n")
	shown("connection?tab=web", way)
	other.Shot("password-invite")
	for _, view := range systemViews {
		goTo(view.path)
		other.Until("something on "+view.name, onSystem(`document.querySelector('.sys')`)+`?.innerText.trim().length > 40`)
	}
}
