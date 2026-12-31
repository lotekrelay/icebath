package connection_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1/installv1connect"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1/remotev1connect"
	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1/shellpathv1connect"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// far is an address for documentation, which no computer has. The harness sends what leaves this computer to a proxy that is not there.
const far = "http://192.0.2.10:7433"

func TestAnUnencryptedServerIsSaidToBe(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) { unencrypted(t, name, o) })
	}
}

func unencrypted(t *testing.T, name string, o harness.Options) {
	r, _ := start(t, o)
	r.Keys("u")
	r.See("Address or connection link")
	r.Type(far)
	r.Keys("tab")
	r.Type("some-password")
	r.Keys("enter")
	r.See("Use the server at " + far + "?")
	r.See("The connection to it is not encrypted")
	r.See("The window stays where it is until")
	r.Shot("use-unencrypted-" + name)
	r.Keys("y")
	r.Gone("Address or connection link")
	r.See("Encryption")
	r.See("The connection to it is not encrypted")
	got, err := remotev1connect.NewRemoteServiceClient(r.Conn).Get(background(t), &remotev1.GetRequest{})
	if err != nil || got.GetShown() != far || !got.GetCleartext() {
		t.Fatalf("The server holds %v: %v", got, err)
	}
	r.Shot("saved-unencrypted-" + name)
	checked, err := remotev1connect.NewRemoteServiceClient(r.Conn).Check(background(t), &remotev1.CheckRequest{})
	if err != nil || checked.GetAnswers() || checked.GetProblem() == "" {
		t.Fatalf("The check of an address nobody has says %v: %v", checked, err)
	}
	usable(r, "Check it")
	r.Keys("c")
	said, _, _ := strings.Cut(checked.GetProblem(), ". ")
	r.See("✕ " + said)
	r.Shot("saved-unencrypted-checked-" + name)
	usable(r, "Stop using it")
	r.Keys("d")
	r.See("Stop using the saved server?")
	r.Keys("y")
	// The question covers the page of a small window, so the text alone does not tell that the answer went through.
	r.Until("the saved server to go", func() bool { return saved(t, r) == "" })
	r.Gone("The connection to it is not encrypted")
}

// buttons returns the labels of the buttons on screen.
func buttons(r *harness.Rig) []string {
	var all []string
	for _, h := range r.Find(utility.Query{Role: "button"}) {
		all = append(all, (*element.Host)(h).Label())
	}
	return all
}

// TestTheServiceAndShellsOfAnotherComputer looks at both tabs through a server the window reaches with a password, as from another
// computer. The server refuses every change of its service from there, so the page offers none.
func TestTheServiceAndShellsOfAnotherComputer(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Joins = true
			r, m := start(t, o)
			r.See("An icebath server inside this program")
			r.Move(harness.Other(t))
			r.See("This window works there.")
			at := r.Link.Here().Name()
			r.Keys("5")
			r.See("This is the service of the computer that runs the server at")
			r.See(at + ". Only")
			if all := buttons(r); slices.ContainsFunc(all, func(b string) bool {
				return strings.HasPrefix(b, "Install") || slices.Contains([]string{"Start it", "Stop it", "Restart it", "Remove it"}, b)
			}) {
				t.Fatalf("The page offers a change the server refuses: %v", all)
			}
			r.Shot("away-service-" + name)
			_, err := installv1connect.NewDaemonServiceClient(r.Conn).Start(background(t), &installv1.StartRequest{})
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatal("The server no longer refuses a change from another computer, so the page should offer it: ", err)
			}
			if m.asked(t, "start") {
				t.Fatal("The refused start reached the service manager.")
			}
			r.Keys("6")
			r.See("These are the shells of the computer that runs the server at")
			r.See(at + ".")
			r.See("Filter Checks")
			r.Shot("away-path-" + name)
		})
	}
}

// TestRepairEverything removes what icebath left in two start-up files of the scratch home and leaves the person's own lines.
func TestRepairEverything(t *testing.T) {
	const own = "alias ll='ls -l'\n"
	var files []string
	r, m := start(t, harness.Options{Prepare: func(string, link.Conn) {
		for _, name := range []string{".bashrc", ".zshrc"} {
			file := filepath.Join(os.Getenv("HOME"), name)
			if err := os.WriteFile(file, []byte(own+"\n"+stale), 0o600); err != nil {
				t.Fatal(err)
			}
			files = append(files, file)
		}
	}})
	r.Keys("6")
	r.See("Repair everything")
	m.contained(t, r)
	report := func() (repairs []string) {
		got, err := shellpathv1connect.NewShellPathServiceClient(r.Conn).Report(background(t), &shellpathv1.ReportRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range got.GetItems() {
			if item.GetRepairs() {
				repairs = append(repairs, item.GetFiles()...)
			}
		}
		return repairs
	}
	named := report()
	inside(t, r, named...)
	if slices.Sort(named); !slices.Equal(named, files) {
		t.Fatalf("The server would write %v, and the test planted %v.", named, files)
	}
	held := func(want string) {
		t.Helper()
		for _, file := range files {
			if data, err := os.ReadFile(file); err != nil || string(data) != want {
				t.Fatalf("%s holds %q: %v", file, data, err)
			}
		}
	}
	r.Keys("shift+r")
	r.See("The server writes only these files")
	r.See("home/.bashrc")
	r.See("home/.zshrc")
	r.Shot("path-everything-question")
	r.Keys("n")
	r.Gone("The server writes only these files")
	held(own + "\n" + stale)
	usable(r, "Repair everything")
	r.Keys("shift+r")
	r.See("The server writes only these files")
	r.Keys("y")
	r.See("Removed the missing folder")
	r.Gone("Repair everything")
	held(own)
	if left := report(); len(left) > 0 {
		t.Fatal("The server still wants to write ", left)
	}
	r.Shot("path-everything")
}

// TestLight saves the pictures of the tabs in a terminal with a light background.
func TestLight(t *testing.T) {
	m := stand(t)
	r := open(t, harness.Options{Light: true, Prepare: func(dir string, _ link.Conn) {
		session(t)
		m.install(t, dir)
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".bashrc"), []byte(stale), 0o600); err != nil {
			t.Fatal(err)
		}
	}})
	for key, shows := range map[string]string{"2": "There is none", "3": "No web client", "4": "no access, in use", "5": "icebath-test.service", "6": "Stale PATH entry"} {
		r.Keys(key)
		r.See(shows)
		r.Shot("light-" + key)
	}
}
