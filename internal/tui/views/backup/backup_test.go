package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the open pages the same way the program does: only the last page is visible.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, all...)
})

// window is a client with a view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

// start returns a client for a new server with an empty home folder, so that the server does not find data from other apps.
func start(t *testing.T) (env *kit.Env, home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"OPENCLAW_STATE_DIR", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(name, "")
	}
	env = kittest.Start(t, Views()...)
	// The server creates its databases during startup or on first use. A backup made before that can contain damaged files, so wait until
	// a backup is sound.
	if _, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).List(t.Context(), &sessionsv1.ListRequest{}); err != nil {
		t.Fatal(err)
	}
	for {
		a := archive(t, env)
		stream, err := service(env).Verify(t.Context(), &backupv1.VerifyRequest{Path: a.GetPath()})
		if err != nil {
			t.Fatal(err)
		}
		done, err := follow(stream, kit.NewLog())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service(env).Remove(t.Context(), &backupv1.RemoveRequest{Path: a.GetPath()}); err != nil {
			t.Fatal(err)
		}
		if len(a.GetFailed())+len(done.GetProblems()) == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return env, home
}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Open(view, arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// show replaces the current view with another view.
func (w window) show(view, arg string) {
	w.t.Helper()
	w.Act(func() { w.env.Open(view, arg) })
}

// see waits until a text is on the screen. It advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 800 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label. If a dialog is open, that is the dialog's button. It first waits for the toasts to
// disappear, because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens the tab with a label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types text into the field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Act(func() { found[len(found)-1].ScrollIntoView(style.AlignAuto) })
	w.Click(found[len(found)-1])
	w.Type(text)
}

// finish waits until a task is done and closes its log.
func (w window) finish() {
	w.t.Helper()
	w.see("Done in")
	w.print()
	w.press("Close")
	w.gone("Done in")
}

// archive makes an archive without using the view.
func archive(t *testing.T, env *kit.Env) *backupv1.Archive {
	t.Helper()
	stream, err := service(env).Create(context.Background(), &backupv1.CreateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	done, err := follow(stream, kit.NewLog())
	if err != nil {
		t.Fatal(err)
	}
	return done.GetArchive()
}

var wide, narrow = style.Size{W: 110, H: 34}, style.Size{W: 80, H: 24}

func TestArchives(t *testing.T) {
	env, _ := start(t)
	w := open(t, env, "backup", "", wide)
	w.see("There are no archives")
	w.print()

	// The preview shows the contents before the backup is made.
	w.Press("a")
	w.see("before compression")
	w.print()
	w.Press("ctrl+s")
	w.see("The backup is ready")
	w.finish()

	// The setup dialog shows the signing key, and the archive can be verified and restored.
	w.tab("Archives")
	w.see("This server")
	w.print()
	w.Press("i")
	w.see("Signing key")
	w.print()
	w.Press("esc")
	w.gone("Signing key")
	w.Press("v")
	w.see("Every file is intact")
	w.finish()
	w.press("Restore")
	w.see("Into the profile")
	w.print()
	w.press("Cancel")
	w.gone("Into the profile")

	// The download saves a copy on this computer.
	to := filepath.Join(t.TempDir(), "copy.zip")
	w.press("Download")
	w.see("File or folder on this computer")
	w.write("File or folder on this computer", to)
	w.print()
	w.press("Download")
	w.see("SHA-256")
	w.finish()
	if _, err := os.Stat(to); err != nil {
		t.Fatal(err)
	}

	// The archive is not old enough for the cleanup, so remove it by hand.
	w.Press("p")
	w.see("How many to keep")
	w.press("Remove them")
	w.see("There was nothing to remove")
	w.press("Remove")
	w.see("Remove the archive")
	w.Press("y")
	w.see("There are no archives")
}

func TestArchiveArgument(t *testing.T) {
	env, _ := start(t)
	a := archive(t, env)
	w := open(t, env, "backup", "verify 1", narrow)
	w.see("Every file is intact")
	w.print()
	// The terminal is too short to show the log's buttons.
	w.Press("esc")
	w.gone("Every file is intact")
	w.see("Path on the server")
	w.print()
	w.Press("b")
	w.see("Created")
	w.print()

	w.show("backup", "contents --bare")
	w.see("before compression")
	w.print()
	w.show("backup", a.GetName())
	w.see("Path on the server")
	w.show("backup", "nothing.zip")
	w.see("There is no archive \"nothing.zip\"")

	w.show("backup", "check")
	w.see("have not been checked")
	w.Press("k")
	w.see("Every database is sound")
	w.Press("esc")
	w.see("All databases passed the check")
	w.print()
	w.Press("m")
	w.see("Repair every damaged database")
	w.Press("y")
	w.see("Every database is sound")
	w.Press("esc")
}

// TestUploadFromElsewhere restores an archive from another server. The server asks for confirmation before it writes anything.
func TestUploadFromElsewhere(t *testing.T) {
	away := filepath.Join(t.TempDir(), "elsewhere.zip")
	// A process can only run one server at a time. The other server stops when its subtest ends.
	t.Run("elsewhere", func(t *testing.T) {
		other, _ := start(t)
		_, _, err := other.Client.SaveBackup(context.Background(), archive(t, other).GetPath(), icebath.SaveOptions{Path: away})
		if err != nil {
			t.Fatal(err)
		}
	})
	env, _ := start(t)
	if err := os.Rename(away, filepath.Join(env.Folder, "elsewhere.zip")); err != nil {
		t.Fatal(err)
	}

	w := open(t, env, "backup", "uploads", wide)
	w.see("There are no uploaded archives")
	w.Press("a")
	w.see("elsewhere.zip")
	// The first row is the parent folder.
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.print()
	w.press("Choose")
	w.see("The server has the archive")
	w.finish()
	w.see("Unknown key")
	w.print()

	w.press("Verify")
	w.see("Every file is intact")
	w.finish()

	// Answer no first. The server keeps the upload.
	w.press("Restore")
	w.see("I trust this backup")
	w.print()
	w.press("Restore")
	w.see("Trust this backup?")
	w.print()
	w.Press("n")
	w.see("Failed after")
	w.see("Nothing was restored")
	w.press("Close")
	w.gone("Failed after")
	w.press("Restore")
	w.see("I trust this backup")
	w.press("Restore")
	w.see("Trust this backup?")
	w.Press("y")
	w.see("Restored ")
	w.finish()
	w.see("There are no uploaded archives")
	w.show("snapshot", "")
	w.see("Before a restore")
	w.print()
}

func TestSnapshots(t *testing.T) {
	env, _ := start(t)
	w := open(t, env, "snapshot", "", wide)
	w.see("There are no snapshots")
	for _, label := range []string{"before the cleanup", "after the cleanup"} {
		w.Press("a")
		w.see("A short description")
		w.write("Label", label)
		w.press("Take snapshot")
		w.see(label)
		w.gone("A short description")
	}
	w.see("before the cleanup")
	w.print()
	w.Press("v")
	w.see("Every file is intact")
	w.finish()
	w.press("Restore")
	w.see("What to restore")
	w.print()
	w.press("Restore")
	w.see("Restored ")
	w.finish()
	w.see("Before a restore")

	w.Press("p")
	w.see("How many to keep")
	w.write("How many to keep", "1")
	w.press("Remove them")
	w.see("Removed 2 snapshots")
	w.gone("How many to keep")
	w.print()

	w.show("snapshot", "restore 1 --common")
	w.see("● Only the shared state")
	w.Press("esc")
	w.gone("What to restore")
	w.show("snapshot", "1")
	w.see("Shared state")
	w.print()
	w.Press("d")
	w.see("Remove the snapshot")
	w.Press("y")
	w.see("There are no snapshots")
}

// claw writes another agent app's data into a home folder.
func claw(t *testing.T, home string) string {
	t.Helper()
	folder := filepath.Join(home, ".openclaw")
	for name, text := range map[string]string{
		"openclaw.json":       `{"agents": {"defaults": {"model": "anthropic/claude-opus-5-6"}}}`,
		"workspace/SOUL.md":   "You are calm and brief.\n",
		"workspace/MEMORY.md": "# Memory\n\n- The boat is called Aurora.\n",
		"workspace/USER.md":   "# User\n\n- Likes short answers.\n",
	} {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

func TestImport(t *testing.T) {
	env, home := start(t)
	folder := claw(t, home)
	w := open(t, env, "migrate", "", wide)
	w.see("OpenClaw")
	w.print()

	// The plan can leave out an item or a part and include it again.
	w.Press("p")
	w.see("items to import")
	w.print()
	w.Press("t")
	w.see("is left out")
	w.print()
	w.Press("t")
	w.see("will be imported")
	w.Press("enter")
	w.see("Key in the plan")
	w.print()
	w.Press("esc")
	w.gone("Key in the plan")
	w.tab("Parts")
	w.see("Description")
	w.Press("t")
	w.see("is left out of the import")
	w.print()
	w.Press("t")
	w.see("is part of the import")
	w.tab("Options")
	w.see("Import keys and passwords")
	w.print()
	w.tab("Notes")
	w.see("PM2")
	w.tab("Items")

	w.Press("i")
	w.see("into the profile default?")
	w.Press("y")
	w.finish()
	w.see("3 already here")
	w.print()

	// The import record can be compared with the app, and the changes can be imported.
	w.show("migrate", "imports")
	w.see("OpenClaw")
	if err := os.WriteFile(filepath.Join(folder, "workspace", "USER.md"), []byte("# User\n\n- Likes long answers.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Press("l")
	w.gone("Comparing")
	w.until(" - ", false)
	w.print()
	w.Press("g")
	w.finish()
	w.Press("enter")
	w.see("Snapshot before import")
	w.print()
	w.Press("u")
	w.see("Undo the import from OpenClaw")
	w.Press("y")
	w.finish()
	w.see("Undone")

	w.show("migrate", "")
	w.see("Read another folder")
	w.Press("c")
	w.see("Rename the OpenClaw folder?")
	w.print()
	w.Press("y")
	w.see("Folder renamed")
	w.tab("Renamed folders")
	w.see("pre-migration")
	w.print()
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatalf("the folder is still there: %v", err)
	}
}

// TestConflict settles a conflict with the profile, then imports into a new profile instead.
func TestConflict(t *testing.T) {
	env, home := start(t)
	claw(t, home)
	listed, err := service(env).Archives(context.Background(), &backupv1.ArchivesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	persona := filepath.Join(filepath.Dir(listed.GetFolder()), "profiles", "default", "SOUL.md")
	if err := os.WriteFile(persona, []byte("You are loud.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "migrate", "plan openclaw --without model-config", narrow)
	w.see("1 conflict")
	w.see("Conflict, yours kept")
	w.print()
	for range 4 {
		if kittest.Shows(w.Harness, "Settle the conflict") {
			break
		}
		w.Press("down")
	}
	w.Press("c")
	w.see("Keep yours")
	w.print()
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("settling its conflict by")
	w.see("3 items to import")
	w.print()

	w.tab("Options")
	w.write("Into the profile", "second")
	w.Press("ctrl+s")
	w.see("The profile second does not exist")
	w.print()
	w.Press("m")
	w.see("into second")
	w.tab("Items")
	w.print()
	w.Press("i")
	w.see("into the profile second?")
	w.Press("y")
	w.finish()
	if text, err := os.ReadFile(persona); err != nil || string(text) != "You are loud.\n" {
		t.Fatalf("the other profile's persona is %q, %v", text, err)
	}
}

func TestPastedExport(t *testing.T) {
	env, _ := start(t)
	w := open(t, env, "migrate", "prompt grok-bot", narrow)
	w.see("machine-readable")
	w.print()
	w.Press("v")
	w.see("The app's whole reply")
	w.write("Export", `{"format": "grok-bot-export", "version": 1, "bots": [{"name": "Ada", "instructions": "Watch the harbor.", "memories": ["The boat is called Aurora."]}]}`)
	w.press("Plan the import")
	w.see("a pasted export into")
	w.see("Ada")
	w.print()
}

func TestArguments(t *testing.T) {
	plan := parseMigrate("plan openclaw --keys --rename --place '/a b/c' --with one --without=two --take skill/x --settle setting/y=replace").plan
	if plan.GetSource() != "openclaw" || plan.GetPlace() != "/a b/c" || !plan.GetKeys() || plan.GetSettle() != settleRename ||
		strings.Join(plan.GetWith(), " ") != "one" || strings.Join(plan.GetWithout(), " ") != "two" ||
		!plan.GetChoices()["skill/x"].GetTake() || plan.GetChoices()["setting/y"].GetSettle() != settleReplace {
		t.Errorf("the plan is %v", plan)
	}
	if text := parseMigrate(`paste grok-bot --run {"a": "b  c"}`).plan.GetText(); text != `{"a": "b  c"}` {
		t.Errorf("the pasted text is %q", text)
	}
	made := parseBackup("contents --profile one --profile two --bare")
	if made.tab != tabNew || strings.Join(made.make.names(), " ") != "one two" || !made.make.bare || made.make.alone {
		t.Errorf("the backup is %+v", made)
	}
	if restored := parseBackup("restore my.zip --trust --as two"); restored.ref != "my.zip" || restored.verb != "restore" ||
		!restored.back.trust || restored.back.as != "two" {
		t.Errorf("the archive is %+v", restored)
	}
}
