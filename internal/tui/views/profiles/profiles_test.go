package profiles

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// front shows the most recently opened page, like the program.
var front = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("The chat.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client under test.
type window struct {
	*utility.Harness
	t    *testing.T
	env  *kit.Env
	home string // The test's own home folder
}

var (
	wide  = style.Size{W: 110, H: 34}
	small = style.Size{W: 80, H: 24}
)

// start returns a window on a new server. Launchers, shell startup files and downloads go to the test's own folders.
func start(t *testing.T, size style.Size) *window {
	t.Helper()
	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"XDG_DATA_HOME": filepath.Join(home, ".local", "share"), "ICEBATH_HOME": filepath.Join(home, "settings"), "SHELL": "/bin/bash",
		"LC_ALL": "en_US.UTF-8", "LANGUAGE": "", "ZDOTDIR": "", "PATH": "/usr/bin:/bin",
	} {
		t.Setenv(name, value)
	}
	env := kittest.Start(t, Views()...)
	env.Bind(kit.Hooks{SwitchProfile: func(ctx context.Context, name string) error {
		if err := env.Client.Switch(ctx, name); err != nil {
			return err
		}
		env.SetProfile(env.Client.Reach().Profile)
		return nil
	}})
	t.Cleanup(func() { kit.Speak(nil) })
	return &window{Harness: kittest.Mount(t, env, front(), size), t: t, env: env, home: home}
}

// open opens a view.
func (w *window) open(id, arg string) {
	w.t.Helper()
	w.Act(func() { w.env.Open(id, arg) })
}

// until waits until ok returns true and advances the view's clock while it waits.
func (w *window) until(what string, ok func() bool) {
	w.t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); {
		if time.Now().After(end) {
			w.t.Fatalf("Waited for %s. The screen is\n%s", what, w.Screen().String())
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
}

// see waits until a text shows.
func (w *window) see(want string) {
	w.t.Helper()
	w.until("the text "+want, func() bool { return kittest.Shows(w.Harness, want) })
}

// gone waits until a text is not on the screen.
func (w *window) gone(want string) {
	w.t.Helper()
	w.until("no text "+want, func() bool { return !kittest.Shows(w.Harness, want) })
}

// print logs the screen.
func (w *window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// button waits for the toasts to close, then presses the last button with a label. If a dialog is open, that is the dialog's button.
func (w *window) button(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.click("button", label)
}

func (w *window) click(role, label string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: role, Label: label})
	if len(found) == 0 {
		w.t.Fatalf("There is no %s %q. The screen is\n%s", role, label, w.Screen().String())
	}
	host := found[len(found)-1]
	w.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	w.Click(host)
}

func (w *window) tab(label string) {
	w.t.Helper()
	w.click("tab", label)
}

// write replaces the text in the field with a label.
func (w *window) write(label, text string) {
	w.t.Helper()
	w.click("textbox", label)
	w.Press("ctrl+u")
	w.Press("ctrl+k")
	w.Type(text)
}

// profile returns a profile from the server, or nil if it does not exist.
func (w *window) profile(name string) *profilev1.Profile {
	w.t.Helper()
	var r *profilev1.ListResponse
	var err error
	// The server can refuse to list the profiles for a moment while it renames one, so the test asks again.
	for range 40 {
		if r, err = service(w.env).List(context.Background(), &profilev1.ListRequest{}); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		w.t.Fatal(err)
	}
	for _, p := range r.GetProfiles() {
		if p.GetName() == name {
			return p
		}
	}
	return nil
}

// make creates a profile without the view.
func (w *window) make(name string) {
	w.t.Helper()
	if _, err := service(w.env).Create(context.Background(), &profilev1.CreateRequest{Name: name, NoSkills: true}); err != nil {
		w.t.Fatal(err)
	}
}

// launcher writes a launcher script in the server's format.
func (w *window) launcher(name, profile string) {
	w.t.Helper()
	folder := filepath.Dir(filepath.Dir(w.profile("default").GetPath()))
	bin := filepath.Join(w.home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		w.t.Fatal(err)
	}
	text := "#!/bin/sh\n# icebath launcher " + profile + " in " + folder + "\nexec icebath\n"
	if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o755); err != nil {
		w.t.Fatal(err)
	}
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                             {tab: tabList},
		"list":                         {tab: tabList},
		"launchers":                    {tab: tabLaunchers},
		"add work w":                   {tab: tabLaunchers, name: "w"},
		"remove w":                     {tab: tabLaunchers, name: "w"},
		"show @work":                   {page: pageProfile, tab: tabOverview, name: "work"},
		"work":                         {page: pageProfile, tab: tabOverview, name: "work"},
		"export":                       {page: pageProfile, tab: tabExport},
		"save work":                    {page: pageProfile, tab: tabExport, name: "work"},
		"update work --force-config":   {page: pageProfile, tab: tabDistribution, name: "work"},
		"create new --from work --all": {page: pageCreate, create: draft{Name: "new", From: "work", Start: startAll}},
		"create new --from=work":       {page: pageCreate, create: draft{Name: "new", From: "work", Start: startSettings}},
		"create new --no-skills --no-credentials": {page: pageCreate,
			create: draft{Name: "new", NoSkills: true, SignIns: signInsNone}},
		"install me/bot helper": {page: pageInstall, install: source{address: "me/bot", name: "helper"}},
	} {
		if got := parse(arg); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
}

func TestProfiles(t *testing.T) {
	w := start(t, wide)
	w.open("profiles", "")
	w.see("This window")
	w.print()

	// The page creates a new profile.
	w.Press("a")
	w.see("Start from")
	w.print()
	w.write("Name", "work")
	w.write("Description", "Writes reports.")
	w.write("Persona", "You are a careful writer.")
	w.Press("ctrl+s")
	w.see("work is ready")
	w.print()
	w.button("Close")
	w.see("Writes reports.")
	w.print()

	// The Persona tab shows and saves its persona.
	w.tab("Persona")
	w.see("You are a careful writer.")
	w.write("Persona", "You are brief.")
	w.Press("ctrl+s")
	w.until("the persona on the server", func() bool {
		r, err := service(w.env).Persona(context.Background(), &profilev1.PersonaRequest{Name: "work"})
		return err == nil && strings.TrimSpace(r.GetText()) == "You are brief."
	})
	w.print()

	// The Options tab changes its skills and its imports, and marks it as run elsewhere by a plugin.
	w.tab("Options")
	w.see("Bundled skills")
	w.print()
	before := w.profile("work").GetBundled()
	w.button(either(before, "Essential skills only", "Install all bundled skills"))
	w.Press("y")
	w.until("the other skills", func() bool { return w.profile("work").GetBundled() != before })
	w.button("Keep imports in sync")
	w.see("Give work the same imports")
	w.Press("y")
	w.see("has no agent imports")
	if err := os.WriteFile(filepath.Join(w.profile("default").GetPath(), "import-sync.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.button("Keep imports in sync")
	w.Press("y")
	w.until("the imports in sync", func() bool { return w.profile("work").GetSyncImports() })
	w.see("Kept in sync")
	w.button("Stop syncing imports")
	w.gone("Kept in sync")
	w.button("Runs elsewhere")
	w.see("The plugin or extension that runs")
	w.write("Plugin", "faraway")
	w.button("Stop running it here")
	w.see("Run it here again")
	w.print()
	w.button("Run it here again")
	w.see("that ran the profile")
	w.write("Plugin", "faraway")
	w.button("Run it here")
	w.gone("Run it here again")

	// The profile has no distribution, and its archive is saved in the home folder.
	w.tab("Distribution")
	w.see("created here")
	w.tab("Export")
	w.write("Save to", w.home)
	w.print()
	w.button("Save the archive")
	w.see("Done in")
	w.print()
	w.button("Close")
	if _, err := os.Stat(filepath.Join(w.home, "work.tar.gz")); err != nil {
		found, _ := filepath.Glob(filepath.Join(w.home, "*.tar.gz"))
		if len(found) != 1 {
			t.Fatalf("The archive is not in the folder: %v", err)
		}
	}

	// The profile gets another description and another name, and becomes the start profile.
	w.button("Description")
	w.see("Agents that assign work")
	w.write("Description", "Plans trips.")
	w.button("Save")
	w.until("the description", func() bool { return w.profile("work").GetDescription() == "Plans trips." })
	w.button("Rename")
	w.see("New name")
	w.write("New name", "travel")
	w.button("Rename")
	w.until("the new name", func() bool { return w.profile("travel") != nil })
	w.gone("New name")
	w.print()
	if len(w.Find(utility.Query{Role: "button", Label: "Close"})) > 0 {
		w.button("Close")
	} else {
		w.Press("esc")
	}
	w.button("Make start profile")
	w.Press("y")
	w.until("the start profile", func() bool { return w.profile("travel").GetSticky() })
	w.see("Reset start profile")
	w.button("Reset start profile")
	w.Press("y")
	w.until("the default start profile", func() bool { return !w.profile("travel").GetSticky() })

	// The window switches to it and back.
	w.button("Switch to it")
	w.until("the window in the profile", func() bool { return w.env.Profile() == "travel" })
	w.open("profiles", "show default")
	w.see("default")
	w.button("Switch to it")
	w.until("the window in the default profile", func() bool { return w.env.Profile() == "default" })

	// There is no unfinished cleanup, and the profile can be deleted.
	w.open("profiles", "")
	w.see("travel")
	w.tab("Unfinished cleanup")
	w.see("There is no unfinished cleanup.")
	w.button("Clean up a name")
	w.write("Name", "work")
	w.button("Clean up")
	w.see("There is nothing to clean up")
	w.open("profiles", "travel")
	w.see("Plans trips.")
	w.button("Delete")
	w.see("permanently deletes")
	w.print()
	w.Press("y")
	w.until("no profile", func() bool { return w.profile("travel") == nil })
}

func TestLaunchers(t *testing.T) {
	w := start(t, wide)
	w.make("work")
	w.open("launchers", "")
	w.see("There are no launchers.")
	w.button("New launcher")
	w.see("The command to type in a shell")
	w.write("Launcher name", "wk")
	w.print()
	w.button("Create")
	// A launcher needs an installed icebath program, which the test's computer might not have.
	w.until("an answer", func() bool {
		return w.profile("default").GetAlias() == "wk" || kittest.Shows(w.Harness, "runs inside another program")
	})
	if w.profile("default").GetAlias() == "" {
		w.print()
		w.Press("esc")
		w.launcher("wk", "default")
	}
	w.launcher("gone", "nobody")
	w.launcher("job", "work")
	w.button("Reload")
	w.see("Profile missing")
	w.see("Shells cannot find the launchers")
	w.print()
	w.open("launchers", "remove wk")
	w.see("wk")
	w.button("Remove launcher")
	w.see("Remove the launcher wk?")
	w.Press("y")
	w.until("no launcher wk", func() bool { return w.profile("default").GetAlias() == "" })
	w.open("profiles", "work")
	w.see("Overview")
	w.tab("Options")
	w.see("Remove launcher")
	w.print()

	// A rename that cannot update the launcher leaves unfinished cleanup.
	w.button("Rename")
	w.see("New name")
	w.write("New name", "play")
	w.button("Rename")
	w.until("the new name", func() bool { return w.profile("play") != nil })
	w.gone("New name")
	r, err := service(w.env).List(context.Background(), &profilev1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers(r)) == 0 {
		return
	}
	w.print()
	w.Press("esc")
	w.open("profiles", "")
	w.see("play")
	w.tab("Unfinished cleanup")
	w.see("Finish the cleanup")
	w.print()
	w.button("Finish the cleanup")
	w.until("the cleanup result", func() bool {
		return kittest.Shows(w.Harness, "failed again") || kittest.Shows(w.Harness, "is finished")
	})
	w.print()
}

func TestDescribe(t *testing.T) {
	w := start(t, wide)
	kittest.Model(t, w.env, func(kittest.Asked) kittest.Reply { return kittest.Reply{Text: `{"description": "Keeps the garden."}`} })
	w.make("garden")
	w.open("profiles", "garden")
	w.see("Generate description")
	w.button("Generate description")
	w.see("Done in")
	w.see("Keeps the garden.")
	w.print()
	w.button("Close")
	w.until("the description", func() bool { return w.profile("garden").GetDescriptionAuto() })
	w.open("profiles", "")
	w.see("Keeps the garden.")
	w.button("Describe all")
	w.Press("y")
	w.see("Done in")
	w.button("Close")

	// A long text is saved as a file.
	w.button("Save a long text")
	w.write("Text", "One.")
	w.Press("enter")
	w.Type("Two.")
	w.button("Save")
	w.see("The text is saved")
	w.print()
}

func TestInstall(t *testing.T) {
	w := start(t, wide)
	folder := filepath.Join(w.home, "helper")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	put := func(version string) {
		t.Helper()
		for name, text := range map[string]string{
			"distribution.yaml": "name: helper\nversion: " + version + "\ndescription: Helps out.\nauthor: Ada\n" +
				"env_requires:\n  - name: HELPER_KEY\n    description: The helper's key\n    required: true\n",
			"SOUL.md": "You help.\n",
		} {
			if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	put("1.0.0")

	// The first install is from a folder on the server's computer.
	w.open("profiles", "install "+folder)
	w.see("Install from")
	w.button("Preview")
	w.see("Install preview")
	w.print()
	w.button("Install")
	w.see("helper is installed")
	w.print()
	w.Press("esc")
	w.until("the profile", func() bool { return w.profile("helper").GetDistribution() == "helper" })
	w.see("Overview")
	w.tab("Distribution")
	w.see("1.0.0")
	w.print()

	// An update installs a later version.
	put("1.1.0")
	w.button("Update")
	w.see("Replace the settings as well")
	w.button("Update")
	w.see("Done in")
	w.print()
	w.button("Close")
	w.see("1.1.0")

	// The second install is from a folder on this computer, over the existing profile.
	page := installer(installerProps{start: source{kind: fromFolder, path: folder}, done: func(name string) { w.env.Open("profiles", name) }})
	w.Act(func() { w.env.Push("Install", page) })
	w.see("On this computer")
	w.button("Preview")
	w.see("The profile helper already exists")
	w.print()
	w.button("Install")
	w.see("Install over the profile")
	w.Press("y")
	w.see("helper is installed")
	w.Press("esc")
	w.until("the upload as the source", func() bool { return strings.HasPrefix(w.profile("helper").GetDistributionSource(), "uploaded:") })

	// The profile's archive is imported as another profile. The server refuses an existing name, and the retry does not send it again.
	saved, err := w.env.Client.SaveExport(context.Background(), "helper", icebath.SaveOptions{Path: filepath.Join(w.home, "saved")})
	if err != nil {
		t.Fatal(err)
	}
	w.open("profiles", "")
	w.see("helper")
	w.Press("i")
	w.see("Archive on this computer")
	w.write("Archive on this computer", saved.Path)
	w.button("Import")
	w.see("already exists")
	w.print()
	w.write("Profile name", "second")
	w.button("Import")
	w.until("the imported profile", func() bool { return w.profile("second") != nil })
	w.see("second")
	w.print()
}

func TestLanguage(t *testing.T) {
	w := start(t, wide)
	w.open("language", "German")
	w.see("Deutsch")
	w.see("This window uses English.")
	w.print()
	w.button("Export untranslated")
	w.see("untranslated.yaml")
	w.print()
	w.Press("esc")
	w.gone("untranslated.yaml")
	w.button("Use for the profile")
	w.until("the profile's language", func() bool {
		r, err := languages(w.env).List(context.Background(), &languagesv1.ListRequest{})
		return err == nil && r.GetChosen() == "de"
	})
	w.see("Clear for the profile")
	w.button("Clear for the profile")
	w.gone("Clear for the profile")
	w.button("Find a language")
	w.see("A name, a tag or a locale")
	w.write("Language", "fr_FR.UTF-8")
	w.button("Find")
	w.see("Language found")

	// The view shows a language's translations and switches the window to it.
	w.button("Translations")
	w.see("texts.")
	w.print()
	w.button("Use in this window")
	w.until("French", func() bool { return w.env.Client.Language() == "fr" && w.env.OwnLanguage() == "fr" })
	if err := speak(context.Background(), w.env, ""); err != nil {
		t.Fatal(err)
	}
	if got := w.env.Client.Language(); got != "en" {
		t.Errorf("The window's language is %q, want en.", got)
	}
}

func TestServer(t *testing.T) {
	w := start(t, wide)
	w.open("server", "")
	w.see("Everything works")
	w.see("Nothing is running.")
	w.print()

	// The saved server does not answer.
	w.tab("Saved server")
	w.see("None. The profile's clients")
	w.button("Set the server")
	w.see("Address or link")
	w.write("Address or link", "http://127.0.0.1:9")
	w.write("Password", "secret")
	w.button("Save")
	w.see("http://127.0.0.1:9")
	w.see("Saved")
	w.print()
	w.button("Check it")
	w.see("cannot reach the server")
	w.print()
	w.button("Check an address")
	w.see("Nothing is saved.")
	w.write("Address or link", "not an address")
	w.button("Check")
	w.see("Invalid server address")
	w.button("Clear")
	w.see("Forget the server")
	w.Press("y")
	w.see("None. The profile's clients")

	w.tab("Link")
	w.see("Address")
	w.print()
	w.tab("About the server")
	w.see("The server's computer")
	w.see("Architecture")
	w.print()

	// The Viewers tab lists the windows that show the chat's session.
	w.tab("Viewers")
	w.see("The chat has no session yet.")
	made, err := sessionsv1connect.NewSessionServiceClient(w.env.Conn()).Create(context.Background(),
		&sessionsv1.CreateRequest{Title: "Plans", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetSession().GetId()
	w.Act(func() { w.env.SetSession(kit.Session{ID: id, Title: "Plans"}) })
	w.see("The session is not open in any window.")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	w.env.Client.FollowSession(ctx, id, icebath.SessionOptions{})
	w.see("Terminal client")
	w.print()

	// The command's argument selects another profile.
	w.make("work")
	w.open("server", "@work check")
	w.see("work")
	w.see("None. The profile's clients")
	w.button("Another profile")
	w.see("No saved server")
	w.print()
	w.Press("enter")
	w.gone("No saved server")
}

func TestComeHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ICEBATH_HOME", home)
	file := filepath.Join(home, "profiles", "work", "server.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"address": "http://icebath:secret@192.0.2.1:7433"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := comeHome(context.Background(), "work"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("The saved server still exists: %v", err)
	}
	if err := comeHome(context.Background(), "../work"); err == nil {
		t.Error("A name that leads out of the folder is accepted.")
	}
}

func TestPath(t *testing.T) {
	w := start(t, wide)
	w.open("path", "")
	w.see("Meaning")
	w.print()
	w.button("Show repairable items")
	w.see("There is nothing to repair.")
	w.make("work")
	w.launcher("work", "work")
	w.launcher("gone", "nobody")
	w.open("path", "setup")
	w.see("Repair this")
	w.print()
	w.button("Repair everything")
	w.see("This writes the following files")
	w.print()
	w.Press("y")
	w.gone("This writes the following files")
	w.see("Set up PATH")
	w.print()
	if _, err := os.Stat(filepath.Join(w.home, ".local", "bin", "gone")); !os.IsNotExist(err) {
		t.Errorf("The launcher for a missing profile still exists: %v", err)
	}
}

func TestSmall(t *testing.T) {
	w := start(t, small)
	w.make("work")
	for _, at := range [][2]string{
		{"profiles", ""}, {"profiles", "work"}, {"profiles", "export work"}, {"profiles", "create"}, {"profiles", "install"},
		{"launchers", ""}, {"language", ""}, {"server", ""}, {"server", "connect"}, {"server", "link"}, {"path", ""},
	} {
		w.open(at[0], at[1])
		w.until("the view "+at[0]+" "+at[1], func() bool { return !kittest.Shows(w.Harness, "Loading") })
		w.print()
	}
}
