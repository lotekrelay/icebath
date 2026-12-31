package connection_test

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1/installv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1/remotev1connect"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1/shellpathv1connect"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/connection"
)

// reaching are the variables that could lead a server past the scratch homes to the person's shell files, service manager and other agents.
// Each is unset or names a place in the scratch homes before a control that changes the computer is pressed.
var reaching = []string{"ZDOTDIR", "DBUS_SESSION_BUS_ADDRESS", "SVDIR", "CLAUDE_CONFIG_DIR", "CLAUDE_SECURESTORAGE_CONFIG_DIR", "CODEX_HOME", "OPENCLAW_STATE_DIR"}

func TestMain(m *testing.M) { harness.Main(m) }

// manager is a stand-in for the service manager: the only programs on PATH beside one that does nothing, which note what they were asked and keep one unit's state.
type manager struct{ dir string }

// stand puts the stand-ins on PATH and nothing else that acts, so no server under test can run the real systemctl or loginctl.
func stand(t *testing.T) manager {
	t.Helper()
	m := manager{t.TempDir()}
	bin := filepath.Join(m.dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	m.is(t, "inactive")
	m.write(t, "unit", "")
	m.write(t, "asked", "")
	systemctl := `#!/bin/sh
echo "systemctl $*" >> '` + m.dir + `/asked'
read -r unit < '` + m.dir + `/unit'
read -r state < '` + m.dir + `/state'
for word in "$@"; do
	case "$word" in
	show) printf 'LoadState=loaded\nFragmentPath=%s\nDropInPaths=\nActiveState=%s\nUnitFileState=enabled\nNeedDaemonReload=no\n' "$unit" "$state" ;;
	start|restart) echo active > '` + m.dir + `/state' ;;
	stop) echo inactive > '` + m.dir + `/state' ;;
	esac
done
`
	loginctl := "#!/bin/sh\necho \"loginctl $*\" >> '" + m.dir + "/asked'\nexit 1\n"
	for name, script := range map[string]string{"systemctl": systemctl, "loginctl": loginctl} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The harness has a link opened by a program that does nothing, which it looks for on PATH.
	idle, err := exec.LookPath("true")
	if err == nil {
		err = os.Symlink(idle, filepath.Join(bin, "true"))
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return m
}

func (m manager) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(m.dir, name), []byte(text+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (m manager) is(t *testing.T, state string) { m.write(t, "state", state) }

// asked reports whether the stand-in was asked for something with every one of words.
func (m manager) asked(t *testing.T, words ...string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(m.dir, "asked"))
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(strings.Split(string(data), "\n"), func(line string) bool {
		return !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(strings.Fields(line), w) })
	})
}

// install plants a unit icebath wrote for the settings folder dir in the scratch home, and has the manager know it.
func (m manager) install(t *testing.T, dir string) string {
	t.Helper()
	file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "systemd", "user", "icebath-test.service")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	text := "# Written by icebath for a test.\n[Service]\nExecStart=\"" + filepath.Join(m.dir, "icebath") + "\"\nEnvironment=\"ICEBATH_HOME=" + dir + "\"\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	m.write(t, "unit", file)
	return file
}

// session gives the scratch runtime folder the mark of a running service manager, so the server offers an install.
func session(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "bus"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// inside fails the test when a path does not lie in the scratch homes of this test.
func inside(t *testing.T, r *harness.Rig, paths ...string) {
	t.Helper()
	root := filepath.Dir(r.Dir)
	if !strings.HasPrefix(root, filepath.Clean(os.Getenv("TMPDIR"))+"/") {
		t.Fatalf("The test's homes in %s are not in the scratch folder.", root)
	}
	for _, path := range paths {
		if !strings.HasPrefix(filepath.Clean(path), root+"/") {
			t.Fatalf("The server would change %s, which is not in the test's homes in %s.", path, root)
		}
	}
}

// contained proves, before a control of the service is pressed, that the server can reach no service manager but the stand-in and names
// no file outside the scratch homes.
func (m manager) contained(t *testing.T, r *harness.Rig) *installv1.ReportResponse {
	t.Helper()
	for _, name := range reaching {
		if value := os.Getenv(name); value != "" {
			inside(t, r, strings.TrimPrefix(value, "unix:path="))
		}
	}
	for _, name := range []string{"systemctl", "loginctl"} {
		if at, err := exec.LookPath(name); err != nil || filepath.Dir(at) != filepath.Join(m.dir, "bin") {
			t.Fatalf("%s is %s and not the stand-in: %v", name, at, err)
		}
	}
	for _, name := range []string{"sv", "s6-svc", "journalctl", "icebath"} {
		if at, err := exec.LookPath(name); err == nil {
			t.Fatalf("%s is on PATH at %s.", name, at)
		}
	}
	report, err := installv1connect.NewDaemonServiceClient(r.Conn).Report(background(t), &installv1.ReportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	inside(t, r, os.Getenv("HOME"), os.Getenv("XDG_CONFIG_HOME"), os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("XDG_CACHE_HOME"))
	if file := report.GetUnit().GetFile(); file != "" {
		inside(t, r, file)
	}
	return report
}

func start(t *testing.T, o harness.Options) (*harness.Rig, manager) {
	t.Helper()
	m := stand(t)
	return open(t, o), m
}

func open(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{place()}
	return harness.Start(t, o)
}

func place() shell.Place {
	return shell.Place{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{{ID: "connection", Title: "Connection",
		Targets: []string{"server", "service", "path", "webapp"}, Areas: []string{"server", "webapp"}, View: connection.View, Count: connection.Count}}}
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func saved(t *testing.T, r *harness.Rig) string {
	t.Helper()
	address, err := icebath.Saved(r.Dir, "default")
	if err != nil {
		t.Fatal(err)
	}
	return address
}

// parts takes the password out of the address of another server.
func parts(t *testing.T, address string) (plain, password string) {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	password, _ = u.User.Password()
	return icebath.Redacted(address), password
}

// usable waits until a button can be pressed, which an action that is still ending holds off for a moment.
func usable(r *harness.Rig, label string) {
	r.T.Helper()
	r.Until("the button "+label+" to be usable", func() bool {
		return slices.ContainsFunc(r.Find(utility.Query{Role: "button"}), func(h *element.Host) bool { return h.Label() == label && h.State()&(style.Disabled|style.Busy) == 0 })
	})
}

// long waits for what takes the server up to its 30 seconds.
func long(r *harness.Rig, text string) {
	r.T.Helper()
	for end := time.Now().Add(50 * time.Second); time.Now().Before(end) && !r.Shows(text); time.Sleep(20 * time.Millisecond) {
		r.Advance(20 * time.Millisecond)
	}
	r.See(text)
}

func TestTheWindowMovesToAnotherServerAndBack(t *testing.T) {
	for name, size := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			size.Joins = true
			r, _ := start(t, size)
			r.See("An icebath server inside this program")
			r.See("Nothing right now")
			if at := r.Focus(); at != "button Use another server" {
				t.Fatalf("The first control should have the focus, not %s.", at)
			}
			r.Shot("server-" + name)
			plain, password := parts(t, harness.Other(t))
			r.Keys("u")
			r.See("Address or connection link")
			r.Type(plain)
			r.Keys("tab")
			r.Type("wrong")
			r.TabTo("button", "Check it first")
			r.Keys("enter")
			r.See("rejected the password")
			r.Shot("use-rejected-" + name)
			r.TabTo("textbox", "Password")
			r.Keys("end", "backspace", "backspace", "backspace", "backspace", "backspace")
			r.Type(password)
			if r.Shows(password) {
				t.Fatal("The password shows while it is typed.")
			}
			r.Keys("enter")
			r.See("Use the server at " + plain + "?")
			r.See("its credentials")
			r.See("stops when the window leaves it")
			r.Shot("use-question-" + name)
			r.Keys("n")
			r.Gone("its credentials")
			if saved(t, r) != "" {
				t.Fatal("It was saved although the person said no.")
			}
			r.See("Address or connection link")
			usable(r, "Use this server")
			r.TabTo("button", "Use this server")
			r.Keys("enter")
			r.See("its credentials")
			r.Keys("y")
			r.Until("the window to work there", func() bool { return r.Link.Here().Remote() && r.Link.Here().Connected })
			if got := saved(t, r); !strings.Contains(got, password) || icebath.Redacted(got) != plain {
				t.Fatal("The server was not saved with its password.")
			}
			r.See("This window works there.")
			if r.Shows(password) {
				t.Fatalf("The page shows the password:\n%s", r.Text())
			}
			r.Shot("remote-" + name)
			r.Keys("c")
			r.See("answers and accepts the password")
			r.Keys("d")
			r.See("Stop using the saved server?")
			r.See("the server this window leaves")
			r.Shot("clear-question-" + name)
			r.Keys("y")
			r.Until("the window to come back", func() bool { return !r.Link.Here().Remote() && r.Link.Here().Connected })
			if saved(t, r) != "" {
				t.Fatal("The saved server is still there.")
			}
			r.See("An icebath server inside this program")
		})
	}
}

// TestAServerThatDoesNotAnswer loses the saved server under the window, forgets it, and saves one that is silent.
func TestAServerThatDoesNotAnswer(t *testing.T) {
	r, _ := start(t, harness.Options{Joins: true})
	r.See("An icebath server inside this program")
	address, end := harness.Ending(t)
	plain, _ := parts(t, address)
	r.Move(address)
	r.See("This window works there.")
	end()
	r.Until("the window to know", func() bool { return !r.Link.Here().Connected })
	r.See("The window connects again by itself.")
	r.Shot("lost-wide")
	r.Keys("c")
	r.See("✕ icebath cannot reach the server")
	r.See("it does not answer now")
	usable(r, "Stop using it")
	r.Keys("d")
	r.See("Stop using the saved server?")
	r.See("did not say what it is running")
	r.Keys("y")
	r.See("An icebath server inside this program")

	// A server that does not answer can be saved: the window stays, and says that it should be elsewhere.
	r.Keys("u")
	r.See("Address or connection link")
	r.Type(address)
	r.Keys("enter")
	r.See("The window stays where it is until")
	r.Shot("use-silent")
	r.Keys("y")
	r.See("This window should use " + plain)
	r.See("does not answer yet")
	usable(r, "Stop using it")
	r.Shot("fell-wide")
	r.Keys("d")
	r.See("Stop using the saved server?")
	r.Keys("y")
	r.Until("the saved server to go", func() bool { return saved(t, r) == "" })
	r.Gone("This window should use")
}

// TestAnotherServerFromAnotherServer saves a second server while the window works on a first one, which cannot save it for this computer.
func TestAnotherServerFromAnotherServer(t *testing.T) {
	r, _ := start(t, harness.Options{Joins: true})
	r.See("An icebath server inside this program")
	r.Move(harness.Other(t))
	r.See("This window works there.")
	second := harness.Other(t)
	plain, _ := parts(t, second)
	r.Keys("u")
	r.See("Address or connection link")
	r.Type(second)
	r.Keys("enter")
	r.See("Use the server at " + plain + "?")
	r.See("Nothing is running now on the server this window leaves.")
	r.Keys("y")
	r.Until("the second server", func() bool { return r.Link.Here().Reach.Server == plain && r.Link.Here().Connected })
	got, err := remotev1connect.NewRemoteServiceClient(r.Conn).Get(background(t), &remotev1.GetRequest{})
	if err != nil || got.GetShown() != "" {
		t.Fatalf("The change landed on the other computer: %v, %v", got, err)
	}
}

func TestAFormKeepsWhatTheServerRefuses(t *testing.T) {
	r, _ := start(t, harness.Options{})
	r.Keys("u")
	r.See("Address or connection link")
	r.Type("ftp://box")
	r.Keys("enter")
	r.See("ftp://box")
	r.Until("why it is refused", func() bool { return r.Shows("http") && r.Focus() != "nothing" && !r.Shows("Use the server at") })
	r.Shot("use-invalid")
	if saved(t, r) != "" {
		t.Fatal("An address no client can use was saved.")
	}
}

func TestSharingMasksTheLink(t *testing.T) {
	r, _ := start(t, harness.Options{Joins: true})
	r.See("An icebath server inside this program")
	r.Keys("2")
	r.See("There is none")
	r.See("listens on no network address")
	r.Shot("sharing-none")
	r.Move(harness.Other(t))
	r.Until("the move", func() bool { return r.Link.Here().Remote() })
	if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(background(t), &configv1.SetRequest{Key: "server.public_url", Value: "http://icebath.example.com", Consented: true}); err != nil {
		t.Fatal(err)
	}
	given, err := serverv1connect.NewServerServiceClient(r.Conn).Link(background(t), &serverv1.LinkRequest{})
	if err != nil || given.GetUrl() == "" {
		t.Fatalf("The other server gives no link: %v, %v", given, err)
	}
	r.TabTo("button", "Read it again")
	r.Keys("enter")
	r.See("icebath:••••••••@icebath.example.com")
	if r.Shows(given.GetPassword()) {
		t.Fatal("The password shows before the person asked for it.")
	}
	r.See("The address is plain HTTP")
	r.Shot("sharing-wide")
	r.Keys("y")
	r.See("The link is on the clipboard")
	if text, err := r.Terminal().ReadClipboard(); err != nil || text != given.GetUrl() {
		t.Fatalf("The clipboard does not hold the link: %v", err)
	}
	r.Keys("v")
	r.See(given.GetUrl())
	r.Shot("sharing-shown")
	r.Keys("v")
	r.Gone(given.GetPassword())
}

// TestTheAddressOfTheLinkIsChangedInTheSettings goes from Sharing to the setting that decides where other computers reach the server.
func TestTheAddressOfTheLinkIsChangedInTheSettings(t *testing.T) {
	holds := func(r *harness.Rig, key, want string) {
		t.Helper()
		r.Until(key+" to be "+want, func() bool {
			got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: key})
			return err == nil && icebath.ValueText(got.GetSetting().GetValue()) == want
		})
	}
	edit := func(r *harness.Rig, title, text string) {
		t.Helper()
		usable(r, "Change the address")
		r.TabTo("button", "Change the address")
		r.Keys("enter")
		r.See(title)
		r.Until("the field to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
		r.Keys("end", "ctrl+u")
		r.Type(text)
		r.Keys("enter")
	}
	// sharing leaves the field and goes back to the Sharing tab.
	sharing := func(r *harness.Rig) {
		t.Helper()
		for strings.HasPrefix(r.Focus(), "textbox") {
			r.Keys("esc")
		}
		r.Keys("2")
		r.See("The link for another computer")
	}
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}, "light": {Light: true}} {
		t.Run(name, func(t *testing.T) {
			o.Joins = true
			r, _ := start(t, o)
			r.See("An icebath server inside this program")
			// A server that listens nowhere needs an address to listen on, which a standalone server takes as it starts.
			r.Keys("2")
			r.See("listens on no network address")
			edit(r, "Address and port to listen on.", "0.0.0.0:7433")
			holds(r, "server.address", "0.0.0.0:7433")
			r.Shot("settings-address-" + name)
			r.Move(harness.Other(t))
			r.Until("the move", func() bool { return r.Link.Here().Remote() && r.Link.Here().Connected })
			// The other server says to set its public address, and has a link once it is set.
			sharing(r)
			r.See("There is none")
			edit(r, "Public URL for connections", "https://icebath.example.com")
			holds(r, "server.public_url", "https://icebath.example.com")
			r.Shot("settings-public-" + name)
			sharing(r)
			r.See("@icebath.example.com")
			// Another client changes it while the page shows.
			if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(background(t), &configv1.SetRequest{Key: "server.public_url", Value: "https://other.example.com", Consented: true}); err != nil {
				t.Fatal(err)
			}
			r.See("@other.example.com")
		})
	}
}

func TestSharingSaysWhoShowsAChat(t *testing.T) {
	r, _ := start(t, harness.Options{})
	r.Keys("2")
	r.See("No chat is open on this server.")
	w := r.Link.Client()
	made, err := sessionsv1connect.NewSessionServiceClient(w.Conn()).Create(background(t), &sessionsv1.CreateRequest{Title: "Plan the garden", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(background(t))
	w.FollowSession(ctx, made.GetSession().GetId(), icebath.SessionOptions{})
	r.See("Plan the garden")
	r.See("One window")
	r.See("icebath (terminal)")
	second, err := agentv1connect.NewAgentServiceClient(r.Conn).Watch(ctx, &agentv1.WatchRequest{SessionId: made.GetSession().GetId()})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := second.Receive(); err != nil {
		t.Fatal(err)
	}
	r.See("2 windows")
	r.See("test-reader")
	r.Shot("sharing-viewers")
	// A new title shows here without anything else changing about the chat.
	if _, err := sessionsv1connect.NewSessionServiceClient(w.Conn()).Rename(background(t), &sessionsv1.RenameRequest{Id: made.GetSession().GetId(), Title: "Plan the orchard"}); err != nil {
		t.Fatal(err)
	}
	r.See("Plan the orchard")
	r.Gone("Plan the garden")
	leave()
	r.Until("the window to be gone", func() bool { return !r.Shows("icebath (terminal)") })
}

func TestAgentAccessAsksBeforeItStopsAsking(t *testing.T) {
	r, _ := start(t, harness.Options{Joins: true})
	r.See("An icebath server inside this program")
	r.Keys("4")
	r.See("where the agent runs already")
	r.See("no access, in use")
	r.Shot("device-local")
	r.Move(harness.Other(t))
	r.Until("the move", func() bool { return r.Link.Here().Remote() })
	r.See("cannot act on this computer")
	mode := r.Link.Client().DeviceMode
	r.Until("the list to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
	r.Keys("down")
	r.See("Nothing happens until you allow it.")
	r.Keys("enter")
	r.Until("the ask mode", func() bool { return mode() == icebath.DeviceAsk })
	r.See("asks before it acts on this computer")
	r.Keys("down", "enter")
	r.See("Let the agent act here without asking?")
	r.Shot("device-question")
	r.Keys("n")
	r.Gone("Let the agent act here")
	if mode() != icebath.DeviceAsk {
		t.Fatal("It stopped asking although the person said no.")
	}
	usable(r, "Use it")
	r.Keys("enter")
	r.See("Let the agent act here without asking?")
	r.Keys("y")
	r.Until("the always mode", func() bool { return mode() == icebath.DeviceAlways })
	r.See("without asking.")
	r.Shot("device-always")
	r.Keys("up", "up", "enter")
	r.Until("the off mode", func() bool { return mode() == icebath.DeviceOff })
}

// TestARefusedInstallKeepsTheForm drives an install to its refusal: the server finds no icebath program a service could start. An install
// that writes a unit cannot be driven here, since the server also refuses a settings folder that lies in a temporary folder.
func TestARefusedInstallKeepsTheForm(t *testing.T) {
	r, m := start(t, harness.Options{Prepare: func(string, link.Conn) { session(t) }})
	r.Keys("5")
	r.See("Not installed")
	r.Shot("service-none")
	if report := m.contained(t, r); report.GetBackend() != "systemd" || !report.GetHere() {
		t.Skipf("This computer has no systemd, so the server offers no install: %v", report)
	}
	r.Keys("i")
	r.See("When it runs")
	r.Shot("service-install")
	r.TabTo("button", "Install")
	r.Keys("enter")
	r.See("No service was written.")
	r.See("When it runs")
	r.Shot("service-refused")
	if m.asked(t, "loginctl") || m.asked(t, "enable") {
		t.Fatal("An install that was refused changed the service manager.")
	}
	if units, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "systemd", "user", "*")); len(units) > 0 {
		t.Fatal("An install that was refused wrote ", units)
	}
}

func TestTheServiceIsChangedThroughItsManager(t *testing.T) {
	file := ""
	m := stand(t)
	r := open(t, harness.Options{Prepare: func(dir string, _ link.Conn) { session(t); file = m.install(t, dir) }})
	r.Keys("5")
	r.See("Stopped")
	r.See("icebath-test.service")
	if report := m.contained(t, r); report.GetUnit().GetFile() != file || !report.GetUnit().GetOwned() {
		t.Fatalf("The server found another service than the planted one: %v", report.GetUnit())
	}
	r.Shot("service-stopped")
	r.Keys("s")
	r.See("The service manager is working.")
	r.Until("the start", func() bool { return m.asked(t, "--user", "start", "icebath-test.service") })
	long(r, "did not run the icebath server within 30 seconds")
	usable(r, "Stop it")
	r.Shot("service-started")

	r.Keys("x")
	r.See("Stop the background service?")
	r.Shot("service-stop-question")
	r.Keys("n")
	r.Gone("Stop the background service?")
	if m.asked(t, "stop") {
		t.Fatal("It was stopped although the person said no.")
	}
	m.contained(t, r)
	usable(r, "Restart it")
	r.Keys("r")
	r.See("Restart the background service?")
	r.Keys("y")
	r.Until("the restart", func() bool { return m.asked(t, "--user", "restart", "icebath-test.service") })
	long(r, "within 30 seconds")
	usable(r, "Stop it")
	r.Keys("x")
	r.See("Stop the background service?")
	r.Keys("y")
	r.Until("the stop", func() bool { return m.asked(t, "--user", "stop", "icebath-test.service") })
	usable(r, "Remove it")
	m.contained(t, r)
	r.Keys("d")
	r.See("Remove the background service?")
	r.Keys("y")
	r.See("The background service is removed.")
	r.See("Not installed")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("The definition is still there: ", err)
	}
	if !m.asked(t, "--user", "disable", "icebath-test.service") {
		t.Fatal("The service was not turned off.")
	}
}

func TestAFailedServiceSaysWhy(t *testing.T) {
	m := stand(t)
	m.is(t, "failed")
	r := open(t, harness.Options{Size: harness.Small, Prepare: func(dir string, _ link.Conn) { session(t); m.install(t, dir) }})
	r.Keys("5")
	r.See("Failed")
	if at := r.Focus(); at != "button Start it" {
		t.Errorf("The first control should have the focus, not %s.", at)
	}
	r.Shot("service-small")
}

const stale = "# added by icebath\n" + `case ":$PATH:" in *":$HOME/gone:"*) ;; *) export PATH="$HOME/gone:$PATH" ;; esac` + "\n"

func TestPathRepairWritesOnlyWhatItNames(t *testing.T) {
	for name, size := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			rc := ""
			size.Prepare = func(string, link.Conn) {
				rc = filepath.Join(os.Getenv("HOME"), ".bashrc")
				if err := os.WriteFile(rc, []byte("alias ll='ls -l'\n\n"+stale), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r, m := start(t, size)
			r.Keys("6")
			r.See("Stale PATH entry")
			r.Shot("path-" + name)
			m.contained(t, r)
			report, err := shellpathv1connect.NewShellPathServiceClient(r.Conn).Report(background(t), &shellpathv1.ReportRequest{})
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range report.GetItems() {
				inside(t, r, item.GetFiles()...)
			}
			if at := r.Focus(); at != "listbox Checks" {
				t.Fatalf("The checks should have the focus, not %s.", at)
			}
			r.Keys("/")
			r.Type("Stale")
			r.See("1 match")
			r.Keys("enter")
			r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Checks" })
			if name == "small" {
				r.Keys("enter")
			}
			r.See("A repair writes")
			r.Shot("path-detail-" + name)
			r.Keys("p")
			r.See("The server writes only these files")
			r.Shot("path-question-" + name)
			r.Keys("n")
			r.Gone("The server writes only these files")
			if data, _ := os.ReadFile(rc); !strings.Contains(string(data), "gone") {
				t.Fatal("It was repaired although the person said no.")
			}
			usable(r, "Repair")
			r.Keys("p")
			r.See("The server writes only these files")
			r.Keys("y")
			r.See("Removed the missing folder")
			if data, err := os.ReadFile(rc); err != nil || strings.Contains(string(data), "gone") || !strings.Contains(string(data), "alias ll") {
				t.Fatalf("The file holds %q: %v", data, err)
			}
			r.Gone("Stale PATH entry")
			if name == "small" {
				r.See("No matches") // What was open is gone, so the page is back at its list, which the filter still narrows.
			}
			r.Shot("path-repaired-" + name)
		})
	}
}

// TestAServerWithoutAWebClient is as far as the harness goes: its servers bring no web client, so nothing can turn it on or sign in.
func TestAServerWithoutAWebClient(t *testing.T) {
	r, _ := start(t, harness.Options{})
	r.Keys("3")
	r.See("No web client")
	r.See("This server has no web client.")
	if at := r.Focus(); at != "button Look again" {
		t.Errorf("The first control should have the focus, not %s.", at)
	}
	r.Shot("web-none")
	// The question that turns it on takes its words from this setting.
	listed, err := configv1connect.NewConfigServiceClient(r.Conn).List(background(t), &configv1.ListRequest{Bare: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(listed.GetSettings(), func(s *configv1.Setting) bool {
		return s.GetKey() == "webapp.enabled" && s.GetDescription() != "" && s.GetHelp() != ""
	}) {
		t.Fatal("The server no longer describes webapp.enabled.")
	}
}

func TestThePageOpensOnWhatWasAsked(t *testing.T) {
	stand(t)
	var nav shell.Nav
	aside := component.View(func(c *state.Ctx) element.Node {
		nav = state.Use(c, shell.Current)
		return component.Text("Something else")
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{
		{ID: "aside", Title: "Aside", Letter: "a", Pages: []shell.Page{{ID: "aside", Title: "Aside", View: func(shell.Visit) element.Node { return aside() }}}}, place()}})
	r.See("Something else")
	for _, visit := range []struct{ target, argument, shows string }{{"service", "", "Background service"}, {"path", "", "Filter Checks"}, {"webapp", "", "No web client"},
		{"server", "", "Where this window works"}, {"server", "link", "The link for another computer"}} {
		r.Act(func() { nav.Open(visit.target, visit.argument) })
		r.See(visit.shows)
		r.Until("the keyboard on "+visit.target, func() bool { return strings.HasPrefix(r.Focus(), "button") || strings.HasPrefix(r.Focus(), "listbox") })
	}
}

func TestEveryControlByKeyboardAtTheSmallestSize(t *testing.T) {
	r, _ := start(t, harness.Options{Size: harness.Small})
	for i, want := range []string{"button Use another server", "button Read it again", "button Look again", "listbox Access", "button Look again", "listbox Checks", "tab Settings"} {
		r.Keys(string(rune('1' + i)))
		r.Until("tab "+want, func() bool { return r.Focus() != "nothing" })
		for _, label := range []string{"Server", "Sharing", "Web client", "Agent access", "Service", "PATH", "Settings"} {
			if tabs := strings.Split(r.Text(), "\n"); !strings.Contains(tabs[2], label) {
				t.Errorf("The tab %s is cut off: %s", label, tabs[2])
			}
		}
		stops := r.Reach()
		if !slices.Contains(stops, want) {
			t.Errorf("Tab never reaches the %s. It stops at: %s", want, strings.Join(stops, " > "))
		}
		r.Shot("small-" + string(rune('1'+i)))
	}
}
