package extensions_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"

	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1/petv1connect"

	"github.com/lotekrelay/icebath-server/v2/pkg/extensionsdk"
	"github.com/lotekrelay/icebath-server/v2/pkg/pet"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/extensions"
)

// probing is the argument that makes this test binary the extension under test. The second one is the folder the test controls it by.
const probing = "widget-probe"

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == probing {
		extensionsdk.Register(func(host extensionsdk.Host) error { return probe(host, os.Args[2]) })
		extensionsdk.Main()
		return
	}
	harness.Main(m)
}

type probed struct {
	Argument string
	Keys     []string
	Beats    int
}

// probe registers a widget that takes every key, one beside a session that ticks and draws a picture, and one that takes some keys.
func probe(host extensionsdk.Host, control string) error {
	if _, err := os.Stat(filepath.Join(control, "refuse")); err == nil {
		return errors.New("the probe refuses to load")
	}
	open := func(_ context.Context, argument string) (probed, bool, error) {
		return probed{Argument: argument}, argument != "bad", nil
	}
	line := func(role extensionsdk.Role, format string, args ...any) extensionsdk.Line {
		return extensionsdk.Line{{Text: fmt.Sprintf(format, args...), Role: role}}
	}
	input := func(_ context.Context, s probed, k extensionsdk.Key) (probed, bool, error) {
		name := k.Name
		for prefix, on := range map[string]bool{"ctrl+": k.Ctrl, "alt+": k.Alt} {
			if on {
				name = prefix + name
			}
		}
		if k.Paste {
			name = "paste:" + k.Text
		}
		s.Keys = append(s.Keys, name)
		return s, k.Name != "q", nil
	}
	if _, err := host.Register(extensionsdk.Widget[probed]{ID: "probe", Help: "Shows the keys it got", Usage: "[word]", Mode: extensionsdk.ModeModal, Refresh: 200 * time.Millisecond, Open: open, Input: input,
		Render: func(_ context.Context, f extensionsdk.WidgetFrame[probed]) ([]extensionsdk.Line, error) {
			if _, err := os.Stat(filepath.Join(control, "fail")); err == nil {
				return nil, errors.New("The probe lost its source.")
			}
			lines := []extensionsdk.Line{line(extensionsdk.RolePrimary, "opened with %q", f.State.Argument), line(extensionsdk.RoleMuted, "room %dx%d", f.Cols, f.Rows), line(extensionsdk.RoleOK, "keys: %s", strings.Join(f.State.Keys, " "))}
			for i := range 60 {
				lines = append(lines, line(extensionsdk.RoleText, "row %d", i+1))
			}
			return lines, nil
		}}); err != nil {
		return err
	}
	if _, err := host.Register(extensionsdk.Widget[probed]{ID: "beat", Help: "Beats and draws", Usage: "[word]", Refresh: 200 * time.Millisecond, Open: open,
		Tick: func(_ context.Context, s probed) (probed, error) { s.Beats++; return s, nil },
		Render: func(_ context.Context, f extensionsdk.WidgetFrame[probed]) ([]extensionsdk.Line, error) {
			drawn := image.NewNRGBA(image.Rect(0, 0, 160, 80))
			for x := range 160 {
				for y := range 80 {
					drawn.Set(x, y, color.NRGBA{R: uint8(x), G: 160, B: uint8(2 * y), A: 255})
				}
			}
			var data bytes.Buffer
			if err := png.Encode(&data, drawn); err != nil {
				return nil, err
			}
			return []extensionsdk.Line{extensionsdk.PictureLine(data.Bytes()), line(extensionsdk.RoleText, "beat %d for %q", f.State.Beats, f.State.Argument)}, nil
		}}); err != nil {
		return err
	}
	if _, err := host.Register(extensionsdk.IdleTask{Name: "tidy", About: "Tidies what the probe keeps.", Every: 24 * time.Hour,
		Run: func(context.Context, extensionsdk.IdleRun) (string, error) { return "Tidied.", nil }}); err != nil {
		return err
	}
	_, err := host.Register(extensionsdk.Widget[probed]{ID: "aside", Help: "Takes the keys that are left", Open: open, Input: input,
		Render: func(_ context.Context, f extensionsdk.WidgetFrame[probed]) ([]extensionsdk.Line, error) {
			return []extensionsdk.Line{line(extensionsdk.RoleText, "aside got: %s", strings.Join(f.State.Keys, " "))}, nil
		}})
	return err
}

// write makes the extension's folder and the folder that controls it.
func write(t *testing.T, version string) (folder, control string) {
	t.Helper()
	folder, control = t.TempDir(), t.TempDir()
	rewrite(t, folder, control, version, "")
	return folder, control
}

func rewrite(t *testing.T, folder, control, version, more string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"extension.yaml": "name: widget-probe\ntitle: Widget probe\nversion: " + version + "\ndescription: Draws widgets for a test.\nruntime: program\nentry: [run.sh]\n" + more,
		"run.sh":         "#!/bin/sh\nexec '" + self + "' " + probing + " '" + control + "'\n"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func start(t *testing.T, o harness.Options) *harness.Rig {
	t.Helper()
	o.Places = []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{extensions.Page()}, Commands: func(_ *state.Ctx, nav shell.Nav) []component.Command {
		var all []component.Command
		for _, key := range slices.Sorted(maps.Keys(lines)) {
			line := lines[key]
			all = append(all, component.Command{Label: "Test key " + key, Keys: []string{key}, Global: true, Run: func() { nav.Say(line) }})
		}
		return all
	}}}
	return harness.Start(t, o)
}

// both takes a picture of what shows in a wide and in a small window.
func both(r *harness.Rig, name string) {
	r.Shot(name + "-wide")
	r.Resize(harness.Small)
	r.Advance(200 * time.Millisecond)
	r.Shot(name + "-small")
	r.Resize(harness.Wide)
	r.Advance(200 * time.Millisecond)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// extension is the extension as the server has it now, nil when it is not installed.
func extension(t *testing.T, conn link.Conn) *extensionsv1.Extension {
	t.Helper()
	all, err := extensionsv1connect.NewExtensionServiceClient(conn).List(background(t), &extensionsv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all.GetExtensions() {
		if e.GetName() == "widget-probe" {
			return e
		}
	}
	return nil
}

// agree reads a review to its end and installs it.
func agree(r *harness.Rig) {
	r.T.Helper()
	r.See("Do not install")
	for range 40 {
		if !r.Shows("Read on") {
			break
		}
		r.Keys("space")
	}
	r.Keys("y")
	r.Advance(100 * time.Millisecond)
	if r.Shows("Install it despite the scan?") {
		r.Keys("y")
	}
}

// install puts the extension in through the page.
func install(r *harness.Rig, folder string) {
	r.T.Helper()
	r.See("Install")
	r.Keys("i")
	r.See("Where it is")
	r.Type(folder)
	r.Keys("enter")
	agree(r)
	r.See("is installed.")
	r.Until("the server to run it", func() bool { return extension(r.T, r.Conn).GetRunning() })
	r.See("Widget probe")
}

// lines are slash commands the tests say with a key, as the conversation says what the person types. The server answers each with the widget the
// window opens.
var lines = map[string]string{"alt+7": "/probe", "alt+8": "/beat", "alt+9": "/aside"}

// command says a slash command.
func command(r *harness.Rig, line string) {
	r.T.Helper()
	for key, said := range lines {
		if said == line {
			r.Keys(key)
			return
		}
	}
	r.T.Fatalf("No key says %s.", line)
}

func TestInstallTurnUpdateAndRemove(t *testing.T) {
	r := start(t, harness.Options{})
	folder, control := write(t, "1.0.0")
	r.See("No extensions")
	r.Keys("i")
	r.See("Where it is")
	r.Type(folder)
	r.Keys("enter")
	r.See("Runs as a native program on this computer with your permissions.")
	if r.Focus() != "group What it may do" {
		t.Errorf("The keyboard is on %s, and Enter would do something.", r.Focus())
	}
	both(r, "extensions-review")
	r.Keys("space")
	r.Advance(200 * time.Millisecond)
	if !r.Shows("Do not install") {
		t.Fatal("Space closed the review.")
	}
	if extension(t, r.Conn) != nil {
		t.Fatal("It is installed before the person agreed.")
	}
	agree(r)
	r.See("is installed.")
	r.Until("the server to run it", func() bool { return extension(t, r.Conn).GetRunning() })
	r.See("Running")
	r.Shot("extensions-main-wide")

	r.Keys("t")
	r.Until("the server to turn it off", func() bool { return !extension(t, r.Conn).GetOn() })
	r.See("widget-probe is off.")
	r.See("Turn on")
	// Turning on an extension that does not load is a failure, although the call works.
	if err := os.WriteFile(filepath.Join(control, "refuse"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.Keys("t")
	r.See("It did not load.")
	r.Until("the page to say why", func() bool { return r.Shows("✕ Failed") && r.Shows("failed to load") })
	if e := extension(t, r.Conn); e.GetStandingLabel() != "Failed" || r.Shows("✓ On") {
		t.Errorf("The server says %s and the page:\n%s", e.GetStandingLabel(), r.Text())
	}
	both(r, "extensions-failed")
	if err := os.Remove(filepath.Join(control, "refuse")); err != nil {
		t.Fatal(err)
	}
	r.Keys("r")
	r.Until("the server to run it again", func() bool { return extension(t, r.Conn).GetRunning() })
	r.See("runs again.")
	r.Keys("v")
	r.See("The files of widget-probe")

	// A version that asks for more says so in its review, and an update of all leaves it for that.
	rewrite(t, folder, control, "1.1.0", "grants:\n  net: [example.com]\n")
	r.Keys("c")
	r.See("Updates are ready for widget-probe.")
	r.See("Review the update")
	r.Keys("a")
	r.See("Update every extension")
	r.See("widget-probe: 1.0.0 to what its folder holds now")
	both(r, "extensions-updates")
	r.Keys("y")
	r.See("they wait for your review.")
	if v := extension(t, r.Conn).GetVersion(); v != "1.0.0" {
		t.Fatalf("The server has version %s, which nobody reviewed.", v)
	}
	r.Keys("u")
	r.See("This version may do more than the one that is installed.")
	r.See("What is new")
	if text := r.Text(); !strings.Contains(text, "! Connects to example.com.") || strings.Index(text, "Connects to example.com.") > strings.Index(text, "Runs as a native program") {
		t.Errorf("What is new is not marked and first:\n%s", text)
	}
	if r.Focus() != "group What it may do" {
		t.Errorf("The keyboard is on %s in the review of an update.", r.Focus())
	}
	both(r, "extensions-widened")
	agree(r)
	r.Until("the server to have the new version", func() bool { return extension(t, r.Conn).GetVersion() == "1.1.0" })
	r.See("is installed.")
	r.See("1.1.0")
	r.Until("the review to be gone", func() bool { return !r.Shows("What it may do") })
	r.Keys("x")
	r.See("Remove Widget probe?")
	r.TabTo("button", "Remove")
	r.Keys("enter")
	r.Until("the server to remove it", func() bool { return extension(t, r.Conn) == nil })
	r.See("No extensions")
}

// TestUpdatesNameTheVersions proves that an update from the catalog names versions, which its plan has only as commits. An install from the
// catalog fetches from the internet, so the extension comes from a folder and its record is written as such an install writes it. The
// catalog is the copy the server keeps, at an address nothing answers.
func TestUpdatesNameTheVersions(t *testing.T) {
	const address = "https://127.0.0.1:1/catalog.json"
	was, is := strings.Repeat("a", 40), strings.Repeat("b", 40)
	r := start(t, harness.Options{Prepare: func(dir string, conn link.Conn) {
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "extensions.catalog_url", Value: address, Consented: true}); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(address))
		kept := filepath.Join(dir, "profiles", "default", "cache", "extensions", "catalogs", hex.EncodeToString(sum[:8])+".json")
		if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(kept, fmt.Appendf(nil, `{"entries":[{"name":"widget-probe","title":"Widget probe","version":"2.3.0","repo":"https://example.com/probe","commit":%q}],"removed":[]}`, is), 0o600); err != nil {
			t.Fatal(err)
		}
	}})
	folder, _ := write(t, "1.0.0")
	install(r, folder)
	changed := false
	if err := filepath.WalkDir(r.Dir, func(path string, _ os.DirEntry, err error) error {
		if err != nil || filepath.Base(path) != ".icebath-install.json" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		record := map[string]any{}
		if err := json.Unmarshal(data, &record); err != nil {
			return err
		}
		record["source"], record["entry"], record["commit"], record["url"] = "catalog", "widget-probe", was, "https://example.com/probe"
		if data, err = json.Marshal(record); err != nil {
			return err
		}
		changed = true
		return os.WriteFile(path, data, 0o600)
	}); err != nil || !changed {
		t.Fatalf("The record of the install was not changed: %v", err)
	}
	r.Keys("a")
	r.See("Update every extension")
	r.See("widget-probe: 1.0.0 to 2.3.0")
	if r.Shows("aaaaaaaa") || r.Shows("bbbbbbbb") {
		t.Errorf("It names commits:\n%s", r.Text())
	}
	both(r, "extensions-updates-catalog")
}

func TestLeavingAReviewDiscardsIt(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	folder, _ := write(t, "1.0.0")
	r.See("No extensions")
	r.Keys("i")
	r.Type(folder)
	r.Keys("enter")
	r.See("Do not install")
	r.Keys("esc")
	r.Gone("Do not install")
	staging := filepath.Join(r.Dir)
	r.Until("the fetched files to go", func() bool {
		found := false
		_ = filepath.WalkDir(staging, func(path string, _ os.DirEntry, _ error) error {
			found = found || strings.Contains(path, "staging") && strings.HasSuffix(path, "run.sh")
			return nil
		})
		return !found
	})
	if extension(t, r.Conn) != nil {
		t.Fatal("It is installed.")
	}
	r.Keys("i")
	r.Type("/no/such/folder")
	r.Keys("enter")
	r.See("Folder not found")
	r.See("Change where it is")
}

func TestReviewIsReadToItsEnd(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	folder, _ := write(t, "1.0.0")
	manifest, err := os.ReadFile(filepath.Join(folder, "extension.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Replace(string(manifest), "Draws widgets for a test.", strings.Repeat("It draws widgets for a test. ", 60)+"And nothing else.", 1)
	if err := os.WriteFile(filepath.Join(folder, "extension.yaml"), []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}
	r.See("No extensions")
	r.Keys("i")
	r.Type(folder)
	r.Keys("enter")
	r.See("Read on")
	r.Shot("extensions-review-long-small")
	if r.Focus() != "group What it may do" {
		t.Errorf("The keyboard is on %s, and Space would press it.", r.Focus())
	}
	above := r.Text()
	r.Keys("space")
	r.Until("the next part of the review", func() bool { return r.Shows("Do not install") && r.Text() != above })
	r.Keys("y")
	r.Advance(300 * time.Millisecond)
	if extension(t, r.Conn) != nil || !r.Shows("Do not install") {
		t.Fatal("It was installed before the end of its review was on screen.")
	}
	agree(r)
	r.Until("the server to have it", func() bool { return extension(t, r.Conn) != nil })
}

func TestModalWidgetGetsEveryKey(t *testing.T) {
	r := start(t, harness.Options{})
	folder, control := write(t, "1.0.0")
	install(r, folder)
	command(r, "/probe")
	r.See(`opened with ""`)
	r.See("It has every key.")
	r.Keys("a", "ctrl+k", "tab", "esc", "2", "alt+t")
	r.See("keys: a ctrl+k tab esc 2 alt+t")
	r.Paste("two words\nand a line")
	r.See("paste:two words and a line")
	r.Shot("widgets-modal-wide")

	// The room it is told is the room it has.
	before := ""
	for line := range strings.Lines(r.Text()) {
		if at := strings.Index(line, "room "); at >= 0 {
			before = strings.Fields(line[at:])[1]
		}
	}
	r.Resize(harness.Small)
	r.Until("another room", func() bool { return r.Shows("room ") && !r.Shows("room "+before) })
	r.Shot("widgets-modal-small")
	r.Resize(harness.Wide)
	r.See("room " + before)

	// A failure shows above the last view, and goes once a call works.
	if err := os.WriteFile(filepath.Join(control, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.See("The probe lost its source.")
	if !r.Shows("keys: a ctrl+k tab esc 2 alt+t") {
		t.Errorf("The last view is gone:\n%s", r.Text())
	}
	both(r, "widgets-failed")
	if err := os.Remove(filepath.Join(control, "fail")); err != nil {
		t.Fatal(err)
	}
	r.Gone("The probe lost its source.")

	// The way out gives the keyboard back, and then the view scrolls and closes like anything else.
	r.Keys("ctrl+]")
	r.Gone("It has every key.")
	// The search that opens over it gets what is typed, and the widget none of it.
	r.Keys("ctrl+k")
	r.Type("/beat")
	r.See("Beats and draws")
	both(r, "widgets-modal-search")
	r.Keys("esc")
	r.Gone("Beats and draws")
	r.See("keys: a ctrl+k tab esc 2 alt+t paste:two words and a line")
	if r.Shows("a line / b") || r.Shows("It has every key.") {
		t.Errorf("The widget took keys of the search:\n%s", r.Text())
	}
	r.Keys("x")
	r.Gone("opened with")
	r.See("Show it")

	// One that closes itself goes back to the list.
	command(r, "/probe")
	r.See(`opened with ""`)
	r.See("It has every key.")
	r.Keys("q")
	r.Gone("opened with")
	r.See("Show it")
}

func TestSearchOpensAWidget(t *testing.T) {
	r := start(t, harness.Options{})
	folder, _ := write(t, "1.0.0")
	install(r, folder)
	r.Keys("ctrl+k")
	r.Type("/probe")
	r.See("Shows the keys it got")
	r.Keys("enter")
	r.See("It has every key.")
	r.See(`opened with ""`)
}

func TestUsageIsAField(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	folder, _ := write(t, "1.0.0")
	install(r, folder)
	r.Keys("2")
	r.See("/beat")
	r.Keys("/")
	r.Type("beat")
	r.Keys("enter", "enter", "o")
	r.See(`for ""`)
	r.Until("it to tick", func() bool { return r.Shows("beat 3") || r.Shows("beat 4") || r.Shows("beat 5") })
	r.Shot("widgets-ambient-small")
	r.Keys("e")
	r.Type("bad")
	r.Keys("enter")
	r.See("Usage: /beat [word]")
	r.Shot("widgets-usage-small")
	r.Keys("end", "ctrl+u")
	r.Type("good")
	r.Keys("enter")
	r.See(`for "good"`)
	r.Keys("esc")
	r.Gone(`for "good"`)
}

func TestAmbientWidgetLeavesTheWindowItsKeys(t *testing.T) {
	r := start(t, harness.Options{})
	folder, _ := write(t, "1.0.0")
	install(r, folder)
	command(r, "/aside")
	r.See("aside got:")
	r.Keys("b", "down")
	r.See("aside got: b down")
	r.Keys("ctrl+k")
	r.See("Pages")
	r.Keys("esc", "esc")
	r.Gone("aside got:")
}

func TestWidgetClosesWithItsExtension(t *testing.T) {
	r := start(t, harness.Options{})
	folder, _ := write(t, "1.0.0")
	install(r, folder)
	if r.Shows("opened with") || r.Shows("beat ") {
		t.Fatal("A widget shows before anybody opened it.")
	}
	command(r, "/probe")
	r.See(`opened with ""`)
	if _, err := extensionsv1connect.NewExtensionServiceClient(r.Conn).Turn(background(t), &extensionsv1.TurnRequest{Name: "widget-probe", On: false}); err != nil {
		t.Fatal(err)
	}
	r.Gone("opened with")
	r.See("The widget closed")
	r.Gone("Shows the keys it got")
}

func TestProjectExtensions(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "extensions.projects", Value: "true", Consented: true}); err != nil {
			t.Fatal(err)
		}
	}})
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(project, ".icebath", "plugins", "widget-probe")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	rewrite(t, folder, t.TempDir(), "1.0.0", "")
	r.See("No extensions")
	r.Keys("3")
	r.See("Look in a folder")
	r.Keys("f")
	r.See("Project folder on the server's computer")
	r.Keys("end", "ctrl+u")
	r.Type(project)
	r.Keys("enter")
	r.See("waiting")
	r.Shot("extensions-projects-wide")
	at := func() string {
		all, err := extensionsv1connect.NewExtensionServiceClient(r.Conn).Projects(background(t), &extensionsv1.ProjectsRequest{Folder: project})
		if err != nil {
			t.Fatal(err)
		}
		if len(all.GetExtensions()) != 1 {
			return "none"
		}
		return all.GetExtensions()[0].GetState()
	}
	r.Keys("enter")
	r.See("Do not allow")
	for range 40 {
		if !r.Shows("Read on") {
			break
		}
		r.Keys("space")
	}
	r.Shot("extensions-project-review-wide")
	r.Keys("y")
	r.Until("the server to allow it", func() bool { return at() == "on" })
	r.See("Forget the decision")
	r.Keys("t")
	r.Until("the server to turn it off", func() bool { return at() == "off" })
	r.See("Turn on")
	r.Keys("x")
	r.Until("the server to forget it", func() bool { return at() == "waiting" })
}

func TestValuesSignInAndIdleWork(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "PROBE_CLIENT", Value: "'a client'", Consented: true}); err != nil {
			t.Fatal(err)
		}
	}})
	folder, control := write(t, "1.0.0")
	rewrite(t, folder, control, "1.0.0", "needs:\n  - name: PROBE_KEY\n    about: The key of the probe.\noptional:\n  - name: PROBE_CLIENT\ngrants:\n  net: [api.example.com]\n"+
		"oauth:\n  - id: acme\n    authorize_url: https://example.com/authorize\n    token_url: https://example.com/token\n    client_id_env: PROBE_CLIENT\n    scopes: [read]\n    hosts: [api.example.com]\n")
	r.See("No extensions")
	r.Keys("i")
	r.Type(folder)
	r.Keys("enter")
	r.See("PROBE_KEY")
	agree(r)
	r.See("is installed.")
	r.See("Needs values")
	r.See("Not signed in")
	r.Shot("extensions-values-wide")
	r.Keys("e")
	r.See("Values for Widget probe")
	r.Type("quite-secret")
	if r.Shows("quite-secret") {
		t.Error("The value shows while it is typed.")
	}
	r.Keys("enter")
	r.Until("the server to have the value", func() bool { return len(extension(t, r.Conn).GetMissing()) == 0 })
	r.Gone("Needs values")
	r.Keys("s")
	r.See("Sign in for widget-probe")
	r.Keys("esc")

	paused := func() bool {
		all, err := extensionsv1connect.NewExtensionServiceClient(r.Conn).IdleTasks(background(t), &extensionsv1.IdleTasksRequest{})
		if err != nil || len(all.GetTasks()) != 1 {
			t.Fatalf("The server lists %v, %v.", all.GetTasks(), err)
		}
		return all.GetTasks()[0].GetPaused()
	}
	r.Keys("4")
	r.See("Tidies what the probe keeps.")
	r.Shot("extensions-idle-task-wide")
	r.Keys("z")
	r.Until("the server to pause it", paused)
	r.See("Resume")
	r.Keys("z")
	r.Until("the server to let it go on", func() bool { return !paused() })
}

// TestAValueThatAsks proves that a value which takes a protection away is saved only after the server's question. The page gives values that
// are not set and takes none away, so the one here opens something by being given.
func TestAValueThatAsks(t *testing.T) {
	r := start(t, harness.Options{})
	folder, control := write(t, "1.0.0")
	rewrite(t, folder, control, "1.0.0", "needs:\n  - name: GATEWAY_ALLOW_ALL_USERS\n    about: Who may write.\n")
	install(r, folder)
	r.See("Needs values")
	missing := func() bool { return len(extension(t, r.Conn).GetMissing()) == 1 }
	r.Keys("e")
	r.See("Values for Widget probe")
	r.Type("true")
	r.Keys("enter")
	r.See("Anyone who finds the bot can then give the agent orders.")
	both(r, "extensions-value-asks")
	r.Keys("n")
	r.Gone("Anyone who finds the bot can then give the agent orders.")
	r.See("Values for Widget probe")
	if !missing() {
		t.Fatal("The value was saved although the person said no.")
	}
	r.TabTo("button", "Save")
	r.Keys("enter")
	r.See("Anyone who finds the bot can then give the agent orders.")
	r.Keys("y")
	r.Until("the server to have the value", func() bool { return !missing() })
	r.Gone("Values for Widget probe")
	r.Gone("Needs values")
}

func TestPetShowsInItsWidget(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		sheet := image.NewNRGBA(image.Rect(0, 0, 8*pet.FrameW, 9*pet.FrameH))
		for y := range 9 * pet.FrameH {
			for x := range 2 * pet.FrameW {
				if in := x % pet.FrameW; in > pet.FrameW/4 && in < 3*pet.FrameW/4 && y%pet.FrameH > pet.FrameH/4 {
					sheet.Set(x, y, color.NRGBA{R: 240, G: 140, B: 40, A: 255})
				}
			}
		}
		var data bytes.Buffer
		if err := png.Encode(&data, sheet); err != nil {
			t.Fatal(err)
		}
		if _, err := petv1connect.NewPetServiceClient(conn).Install(background(t), &petv1.InstallRequest{Data: data.Bytes(), File: "ember.png"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.See("No extensions")
	r.Keys("2")
	r.See("Pets")
	r.Keys("/")
	r.Type("ember")
	r.See("1 match")
	r.Keys("enter")
	r.See("/pet ember")
	both(r, "widgets-pets")
	r.Keys("o")
	r.Until("the pet with what the agent does", func() bool {
		return r.Shows("idle") || r.Shows("Close X") && strings.Contains(strings.ToLower(r.Text()), "ember is")
	})
	both(r, "widgets-pet")
}

func TestLooks(t *testing.T) {
	for _, look := range []struct {
		name string
		o    harness.Options
	}{{"dark", harness.Options{}}, {"light", harness.Options{Light: true}}, {"small", harness.Options{Size: harness.Small}}} {
		t.Run(look.name, func(t *testing.T) {
			r := start(t, look.o)
			folder, _ := write(t, "1.0.0")
			install(r, folder)
			r.Shot("extensions-main-" + look.name)
			r.Keys("2")
			r.See("/weather")
			r.Shot("widgets-list-" + look.name)
			command(r, "/beat")
			r.See(`for ""`)
			r.Shot("widgets-ambient-" + look.name)
			r.Keys("esc", "4")
			r.See("tidy")
			r.Shot("extensions-idle-" + look.name)
		})
	}
}
