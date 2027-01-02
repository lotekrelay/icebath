package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	connect "connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	icebath "github.com/lotekrelay/icebath-server/v2"
	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1/installv1connect"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1/shellpathv1connect"
	uninstallv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1/uninstallv1connect"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// fakeHost stands in for the services that change this computer, so the test never touches the real service, shells, or program.
type fakeHost struct {
	installv1connect.UnimplementedDaemonServiceHandler
	mu       sync.Mutex
	calls    []string
	unit     *installv1.Unit
	web      *webappv1.GetResponse
	changed  chan struct{}
	repaired bool
}

type fakeShellPath struct {
	shellpathv1connect.UnimplementedShellPathServiceHandler
	h *fakeHost
}
type fakeWebapp struct {
	webappv1connect.UnimplementedWebappServiceHandler
	h *fakeHost
}
type fakeUninstall struct {
	uninstallv1connect.UnimplementedUninstallServiceHandler
	h *fakeHost
}
type fakeServer struct {
	serverv1connect.UnimplementedServerServiceHandler
}

func (h *fakeHost) called(name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, name)
}

func (h *fakeHost) has(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.calls {
		if c == name {
			return true
		}
	}
	return false
}

func (h *fakeHost) Report(context.Context, *installv1.ReportRequest) (*installv1.ReportResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return &installv1.ReportResponse{Available: true, Backend: "systemd", Here: true, Serving: true, Working: "1 session is working.", Unit: h.unit,
		Notes:   []string{"The service stops when you sign out. Turn on lingering to keep it running."},
		Runtime: &installv1.Runtime{State: "ready", Pid: 4242, Version: "v2.0.1", Address: "http://127.0.0.1:7433", Supervisor: "systemd", Profiles: []string{"default"}, Since: timestamppb.New(time.Now().Add(-3 * time.Hour))}}, nil
}

func (h *fakeHost) change(name, state string) *installv1.Outcome {
	h.called(name)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unit = nil
	if state != "" {
		h.unit = &installv1.Unit{Kind: "systemd", Name: "icebath.service", Scope: "user", State: state, Enabled: true, Owned: true,
			File: "/home/u/.config/systemd/user/icebath.service", Program: "/usr/bin/icebath", Said: "the systemd user unit icebath.service"}
	}
	return &installv1.Outcome{Unit: h.unit, Lines: []string{"Fake " + name + " finished."}}
}

func (h *fakeHost) Install(_ context.Context, r *installv1.InstallRequest) (*installv1.InstallResponse, error) {
	if !r.GetBoot() || !r.GetStart() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "Install lost the chosen options.")
	}
	return &installv1.InstallResponse{Outcome: h.change("install", "running")}, nil
}
func (h *fakeHost) Remove(context.Context, *installv1.RemoveRequest) (*installv1.RemoveResponse, error) {
	return &installv1.RemoveResponse{Outcome: h.change("remove", "")}, nil
}
func (h *fakeHost) Start(context.Context, *installv1.StartRequest) (*installv1.StartResponse, error) {
	return &installv1.StartResponse{Outcome: h.change("start", "running")}, nil
}
func (h *fakeHost) Stop(_ context.Context, r *installv1.StopRequest) (*installv1.StopResponse, error) {
	if !r.GetInterrupt() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "A session is working.")
	}
	return &installv1.StopResponse{Outcome: h.change("stop", "stopped")}, nil
}
func (h *fakeHost) Restart(context.Context, *installv1.RestartRequest) (*installv1.RestartResponse, error) {
	return &installv1.RestartResponse{Outcome: h.change("restart", "running")}, nil
}

func (f fakeShellPath) Report(context.Context, *shellpathv1.ReportRequest) (*shellpathv1.ReportResponse, error) {
	f.h.mu.Lock()
	defer f.h.mu.Unlock()
	item := &shellpathv1.Item{Group: "Shells", Title: "zsh", Key: "shell:zsh", Value: "~/.zshrc", State: "warn", Repairs: true, Files: []string{"/home/u/.zshrc"},
		Detail: "New zsh shells do not find icebath.", Fix: "Add ~/.local/bin to PATH."}
	if f.h.repaired {
		item = &shellpathv1.Item{Group: "Shells", Title: "zsh", Key: "shell:zsh", Value: "~/.zshrc", State: "good", Detail: "New zsh shells find icebath."}
	}
	return &shellpathv1.ReportResponse{Here: true, Items: []*shellpathv1.Item{
		{Group: "icebath", Title: "On PATH", Key: "found", Value: "/usr/bin/icebath", State: "good", Detail: "Shells find this program."}, item}}, nil
}
func (f fakeShellPath) SetUp(_ context.Context, r *shellpathv1.SetUpRequest) (*shellpathv1.SetUpResponse, error) {
	f.h.called("setup:" + strings.Join(r.GetFiles(), ","))
	f.h.mu.Lock()
	f.h.repaired = true
	f.h.mu.Unlock()
	return &shellpathv1.SetUpResponse{Lines: []*shellpathv1.Line{{Text: "Added ~/.local/bin to /home/u/.zshrc.", State: "good"}}}, nil
}

func (h *fakeHost) webNow() *webappv1.GetResponse {
	h.mu.Lock()
	defer h.mu.Unlock()
	return proto.CloneOf(h.web)
}
func (h *fakeHost) setWeb(fn func(*webappv1.GetResponse)) {
	h.mu.Lock()
	fn(h.web)
	h.mu.Unlock()
	h.changed <- struct{}{}
}
func (f fakeWebapp) Get(context.Context, *webappv1.GetRequest) (*webappv1.GetResponse, error) {
	f.h.called("web-get")
	return f.h.webNow(), nil
}
func (f fakeWebapp) Watch(ctx context.Context, _ *webappv1.GetRequest, out webappv1connect.WebappServiceWatchServerStream) error {
	for {
		if err := out.Send(f.h.webNow()); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-f.h.changed:
		}
	}
}
func (f fakeWebapp) Turn(_ context.Context, r *webappv1.TurnRequest) (*webappv1.TurnResponse, error) {
	f.h.setWeb(func(w *webappv1.GetResponse) {
		w.State = webappv1.State_STATE_OFF
		if r.GetOn() {
			w.State = webappv1.State_STATE_ON
			w.Browsers = fakeBrowsers()
		} else {
			w.Browsers = nil
		}
	})
	return &webappv1.TurnResponse{Note: "Fake web client changed.", Webapp: f.h.webNow()}, nil
}
func (f fakeWebapp) Launch(context.Context, *webappv1.LaunchRequest) (*webappv1.LaunchResponse, error) {
	f.h.called("launch")
	return &webappv1.LaunchResponse{Url: "http://127.0.0.1:7433/webapp/launch#ticket=FAKE", Expires: timestamppb.New(time.Now().Add(5 * time.Minute)), State: webappv1.State_STATE_ON}, nil
}
func (f fakeWebapp) SignOut(_ context.Context, r *webappv1.SignOutRequest) (*webappv1.SignOutResponse, error) {
	n := 0
	f.h.setWeb(func(w *webappv1.GetResponse) {
		var kept []*webappv1.Browser
		for _, b := range w.Browsers {
			if r.GetAll() || b.GetId() == r.GetId() {
				n++
			} else {
				kept = append(kept, b)
			}
		}
		w.Browsers = kept
	})
	return &webappv1.SignOutResponse{SignedOut: int32(n)}, nil
}

func fakeBrowsers() []*webappv1.Browser {
	now := time.Now()
	return []*webappv1.Browser{
		{Id: "b1", SignIn: webappv1.SignIn_SIGN_IN_LINK, Profile: "default", EveryProfile: true, From: "127.0.0.1", Connected: true,
			UserAgent: "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0", SignedIn: timestamppb.New(now.Add(-2 * time.Hour)),
			LastActive: timestamppb.New(now.Add(-time.Minute)), Expires: timestamppb.New(now.Add(100 * time.Hour)),
			Note: "Signed in with a link.", SignOutNote: "Unsent text can be lost."},
		{Id: "b2", SignIn: webappv1.SignIn_SIGN_IN_PASSWORD, Profile: "default", EveryProfile: true, From: "192.168.1.40",
			UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) Version/19.0 Safari/604.1", SignedIn: timestamppb.New(now.Add(-30 * time.Hour)),
			LastActive: timestamppb.New(now.Add(-5 * time.Hour)), Expires: timestamppb.New(now.Add(60 * time.Hour)),
			Note: "Signed in with the password.", SignOutNote: "Unsent text can be lost."},
	}
}

func (f fakeUninstall) Plan(_ context.Context, r *uninstallv1.PlanRequest) (*uninstallv1.PlanResponse, error) {
	return &uninstallv1.PlanResponse{Scope: r.GetScope(), Computer: "testhost", Confirm: "testhost", Local: true, Profiles: []string{"default", "work"}, Items: []*uninstallv1.Item{
		{Title: "Background service", Where: "icebath.service", Runs: true, Goes: true, Program: true},
		{Title: "icebath program", Where: "/usr/bin/icebath", Goes: true, Program: true},
		{Title: "Profile data", Where: "/home/u/.icebath/profiles/default", Profile: "default", Kept: "Profile data is kept in this mode.", Data: true}}}, nil
}
func (f fakeUninstall) Run(_ context.Context, r *uninstallv1.RunRequest, out uninstallv1connect.UninstallServiceRunServerStream) error {
	f.h.called("uninstall:" + r.GetScope().GetMode() + ":" + r.GetConfirm())
	done := []*uninstallv1.Done{{Title: "Background service", Where: "icebath.service", Outcome: "stopped"}, {Title: "icebath program", Where: "/usr/bin/icebath", Outcome: "removed"}}
	if err := out.Send(&uninstallv1.Event{Kind: &uninstallv1.Event_Step{Step: "Removing the program"}}); err != nil {
		return err
	}
	return out.Send(&uninstallv1.Event{Kind: &uninstallv1.Event_Account{Account: &uninstallv1.Account{Scope: r.GetScope(), Done: done, Notes: []string{"Profile data is still on this computer."}}}})
}

func (fakeServer) Busy(context.Context, *serverv1.BusyRequest) (*serverv1.BusyResponse, error) {
	return &serverv1.BusyResponse{WorkingSessions: 1, WaitingSessions: 2, Summary: "1 session is working and 2 sessions wait for you."}, nil
}
func (fakeServer) Viewers(_ context.Context, r *serverv1.ViewersRequest) (*serverv1.ViewersResponse, error) {
	if r.GetSessionId() != "sess-1" {
		return &serverv1.ViewersResponse{}, nil
	}
	return &serverv1.ViewersResponse{Viewers: []*serverv1.Viewer{{Name: "icebath", Kind: "tui", IdleSeconds: proto.Float64(12), Basis: "window"},
		{Name: "icebath", Kind: "webapp", CanAlert: proto.Bool(false)}}}, nil
}

type serverQA struct {
	t       *testing.T
	h       *utility.Harness
	runtime *rt.Runtime
	dir     string
}

func newServerQA(t *testing.T) *serverQA {
	t.Helper()
	// Launch prints its link instead of starting a browser in a remote shell.
	t.Setenv("SSH_TTY", "/dev/pts/0")
	if !icebath.RemoteShell() {
		t.Fatal("the web client would open a real browser")
	}
	dir := os.Getenv("ICEBATH_QA_DIR")
	if dir == "" {
		dir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	runtime, err := rt.ConnectIsolated(ctx, t.TempDir(), "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	t.Cleanup(runtime.Close)
	h := utility.Render(t, tui.Root(runtime), &utility.Options{Options: app.Options{
		Size: style.Size{W: 144, H: 44}, Theme: theme.Dark,
		Capabilities: &app.Capabilities{ColorProfile: app.ProfileTrueColor, MouseSGR: true, UnicodeCore: true},
	}})
	h.Advance(250 * time.Millisecond)
	return &serverQA{t: t, h: h, runtime: runtime, dir: dir}
}

func (q *serverQA) id(id string) bool     { return len(q.h.Find(utility.Query{ID: id})) > 0 }
func (q *serverQA) text(text string) bool { return len(q.h.Find(utility.Query{Text: text})) > 0 }
func (q *serverQA) wait(what string, cond func() bool) {
	q.t.Helper()
	q.h.WaitFor(cond, 15*time.Second)
	if !cond() {
		savePNG(q.t, q.h, q.dir, "server_fail.png")
		q.t.Fatalf("timed out waiting for %s", what)
	}
	q.h.Advance(80 * time.Millisecond)
}
func (q *serverQA) click(id string) {
	q.t.Helper()
	q.wait(id, func() bool { return q.id(id) })
	el := q.h.Get(utility.Query{ID: id})
	q.h.Act(func() { el.ScrollIntoView(style.Center) })
	q.h.Advance(600 * time.Millisecond)
	clickID(q.t, q.h, id)
}
func (q *serverQA) shot(name string) {
	q.t.Helper()
	q.h.Advance(5 * time.Second) // let toasts expire
	savePNG(q.t, q.h, q.dir, name)
}
func (q *serverQA) open(section, ready string) {
	q.t.Helper()
	q.click("hdr-search")
	q.h.Type(section)
	q.h.Press("enter")
	q.wait(section, func() bool { return q.id(ready) })
}

// TestQAServerLive uses the isolated server: the reports, the saved server, and the setup run.
func TestQAServerLive(t *testing.T) {
	q := newServerQA(t)
	q.open("Server", "server-saved-btn")
	q.wait("live server status", func() bool {
		return q.text("Idle") && q.id("server-addr-input")
	})
	q.shot("server_01_top_dark.png")
	q.h.Resize(style.Size{W: 144, H: 120})
	q.shot("server_02_all_dark.png")

	q.click("server-addr-input")
	q.h.Type("http://127.0.0.1:9")
	q.click("server-pass-input")
	q.h.Type("secret")
	q.click("server-test-btn")
	q.wait("connection test", func() bool { return q.text("cannot reach the server") })
	savePNG(t, q.h, q.dir, "server_07_test_dark.png")
	q.h.Advance(5 * time.Second)

	q.click("server-saved-btn")
	q.wait("saved server dialog", func() bool { return q.id("saved-addr") && q.text("No saved server") })
	q.click("saved-addr")
	q.h.Type("http://127.0.0.1:9")
	q.click("saved-pass")
	q.h.Type("secret")
	q.click("saved-test")
	q.wait("failed check", func() bool { return !q.text("Testing connection...") && q.text("127.0.0.1:9") })
	q.shot("server_05_saved_dark.png")
	q.click("saved-save")
	q.wait("saved address", func() bool { return !q.id("server-saved-dialog") && q.text("http://127.0.0.1:9") })
	q.click("server-saved-btn")
	q.click("saved-remove")
	q.wait("remove confirm", func() bool { return q.id("saved-remove-confirm-confirm") })
	q.shot("server_06_saved_remove_dark.png")
	q.click("saved-remove-confirm-confirm")
	q.wait("no saved server", func() bool { return q.text("No saved server") })
	q.h.Press("esc")

	// Host maintenance lives in System -> Server, Packages (Shell PATH), and Updates (Uninstall).
	q.open("Server", "svc-install")
	q.wait("host maintenance reports", func() bool {
		return q.text("Server process") && !q.text("Loading service status...")
	})

	q.open("Packages", "packages-open-path")
	q.click("packages-open-path")
	q.wait("shell PATH report", func() bool { return q.id("server-path-dialog") && !q.text("Loading shell PATH report...") })
	q.shot("server_03_path_live_dark.png")
	q.h.Press("esc")

	q.open("Updates", "updates-open-uninstall")
	q.click("updates-open-uninstall")
	q.wait("uninstall plan", func() bool { return q.id("server-uninstall-dialog") && !q.text("Loading uninstall plan...") })
	q.click("uninstall-mode-everything")
	q.wait("full uninstall plan", func() bool { return q.id("uninstall-confirm-input") && !q.text("Loading uninstall plan...") })
	q.shot("server_04_uninstall_live_dark.png")
	// The button does nothing until the confirmation text matches.
	q.click("uninstall-run")
	if q.id("uninstall-confirm") {
		t.Fatalf("uninstall asked to confirm without the typed text")
	}
	q.h.Press("esc")
	q.wait("uninstall dialog to close", func() bool { return !q.id("server-uninstall-dialog") })

	q.h.Resize(style.Size{W: 144, H: 44})
	q.open("Setup", "setup-mode-full")
	q.shot("setup_01_dark.png")
	// Verify calm frameless tooltip on header Notifications bell above Skip setup button.
	bell := q.h.Get(utility.Query{ID: "hdr-notifications"}).Layout().Bounds
	q.h.MoveMouse(style.Point{X: bell.X + bell.W/2, Y: bell.Y + bell.H/2})
	q.h.Advance(350 * time.Millisecond)
	q.wait("notifications tooltip", func() bool {
		scr := q.h.Screen().String()
		return strings.Contains(scr, "Notifications") && (strings.Contains(scr, "Alt+N") || strings.Contains(scr, "Alt N"))
	})
	savePNGKeepCursor(t, q.h, q.dir, "setup_01_tooltip_dark.png")
	q.h.MoveMouse(style.Point{X: 2, Y: 2})
	q.h.Advance(50 * time.Millisecond)

	// Verify Command Palette category tabs, scrollbar, and mouse-wheel scrolling.
	q.click("hdr-search")
	q.wait("command palette", func() bool { return q.id("command-palette") && q.id("pal-scope-all") })
	savePNG(t, q.h, q.dir, "palette_01_all_dark.png")
	if q.id("pal-scope-commands") {
		q.click("pal-scope-commands")
		q.h.Advance(60 * time.Millisecond)
		pal := q.h.Get(utility.Query{ID: "command-palette"}).Layout().Bounds
		q.h.Wheel(style.Point{X: pal.X + pal.W/2, Y: pal.Y + pal.H/2}, style.Point{Y: 6})
		q.h.Advance(60 * time.Millisecond)
		savePNG(t, q.h, q.dir, "palette_02_commands_dark.png")
	}
	q.h.Press("esc")
	q.wait("command palette closed", func() bool { return !q.id("command-palette") })

	q.click("setup-mode-full")
	if q.id("setup-preset-confirm-confirm") {
		q.click("setup-preset-confirm-confirm")
	}
	q.wait("full setup run", func() bool { return q.text("In progress") && q.id("setup-reset-more") })
	// Open consolidated Reset menu -> Restart checklist.
	q.click("setup-reset-more")
	q.wait("reset menu", func() bool { return q.id("setup-reset-list-item-again") })
	q.click("setup-reset-list-item-again")
	q.wait("restarted checklist", func() bool { return q.text("Setup checklist restarted") })
	// Open consolidated Reset menu -> Reset profile settings.
	q.click("setup-reset-more")
	q.wait("reset menu 2", func() bool { return q.id("setup-reset-list-item-reset-settings") })
	q.click("setup-reset-list-item-reset-settings")
	q.wait("reset confirm", func() bool { return q.id("setup-reset-confirm-confirm") })
	q.shot("setup_02_reset_dark.png")
	q.click("setup-reset-confirm-confirm")
	q.wait("reset toast", func() bool { return q.text("Profile settings reset to defaults") })
	q.shot("setup_03_done_dark.png")
	// Verify Settings tree filter finds Request timeout in General -> Preferences cleanly.
	q.h.Resize(style.Size{W: 144, H: 44})
	q.open("Preferences", "settings-tree-filter")
	q.click("settings-tree-filter")
	q.h.Type("Request timeout")
	q.h.Advance(300 * time.Millisecond)
	q.wait("request timeout match", func() bool { return q.text("Request timeout") && !q.text("File access for Codex commands") })
	q.shot("settings_connections_dark.png")

	q.h.Resize(style.Size{W: 80, H: 24})
	q.open("Setup", "setup-mode-full")
	q.shot("setup_04_compact_dark.png")
}

// TestQAServerChanges runs every change against fakeHost.
func TestQAServerChanges(t *testing.T) {
	q := newServerQA(t)
	host := &fakeHost{changed: make(chan struct{}, 16), web: &webappv1.GetResponse{State: webappv1.State_STATE_OFF, Available: true,
		Address: "http://127.0.0.1:7433/webapp/", RemoteAddress: "http://192.168.1.20:7433/webapp/", IdleSeconds: 600, SignOutNote: "Unsent text can be lost."}}
	srv := connect.NewServer()
	installv1connect.RegisterDaemonServiceHandler(srv, host)
	shellpathv1connect.RegisterShellPathServiceHandler(srv, fakeShellPath{h: host})
	webappv1connect.RegisterWebappServiceHandler(srv, fakeWebapp{h: host})
	uninstallv1connect.RegisterUninstallServiceHandler(srv, fakeUninstall{h: host})
	serverv1connect.RegisterServerServiceHandler(srv, fakeServer{})
	conn := connect.NewClient(connectinprocess.New(srv))
	svcs := q.runtime.Services()
	svcs.Daemon = installv1connect.NewDaemonServiceClient(conn)
	svcs.ShellPath = shellpathv1connect.NewShellPathServiceClient(conn)
	svcs.Webapp = webappv1connect.NewWebappServiceClient(conn)
	svcs.Uninstall = uninstallv1connect.NewUninstallServiceClient(conn)
	svcs.Server = serverv1connect.NewServerServiceClient(conn)
	// The first session refresh may clear the seeded session, so seed until it stays.
	seeded := func() bool {
		if len(q.runtime.ShellStore.Get().Sessions) == 0 {
			q.runtime.SeedShellFixture(func(s *rt.ShellSnapshot) {
				s.Sessions = []*sessionsv1.Session{{Id: "sess-1", Title: "refactor-device-bridge", Profile: "default"}}
			})
		}
		return true
	}

	q.h.Resize(style.Size{W: 144, H: 120})
	q.open("Server", "web-toggle")
	q.wait("running work", func() bool { return q.text("1 working") })
	q.click("server-clients-btn")
	q.wait("open clients", func() bool { return seeded() && q.text("refactor-device-bridge") && q.text("browser") })
	q.shot("server_10_clients_dark.png")
	q.h.Press("esc")
	q.wait("clients dialog to close", func() bool { return !q.id("server-clients-dialog") })

	// Web interface: first-class Connect -> Browser & sharing page (on, open, sign out one and all, off).
	q.wait("web interface", func() bool { return q.id("web-toggle") })
	q.click("web-toggle")
	q.wait("web confirm", func() bool { return q.id("web-on-confirm-confirm") })
	savePNG(t, q.h, q.dir, "server_14a_web_confirm_dark.png")
	q.click("web-on-confirm-confirm")
	q.wait("signed-in browsers", func() bool { return q.text("Firefox on Linux") && q.text("Safari on iPhone") })
	q.click("web-open")
	q.wait("launch link", func() bool { return host.has("launch") && q.text("ticket=FAKE") })
	q.shot("server_14_web_on_dark.png")
	q.click("web-signout-1")
	q.wait("sign-out confirm", func() bool { return q.id("web-signout-confirm-confirm") })
	q.shot("server_15_signout_dark.png")
	q.click("web-signout-confirm-confirm")
	q.wait("one browser", func() bool { return !q.text("Safari on iPhone") })
	q.h.Advance(31 * time.Second)
	q.wait("activity refresh", func() bool { return host.has("web-get") })
	host.setWeb(func(w *webappv1.GetResponse) { w.Browsers = fakeBrowsers() })
	q.click("web-signout-all")
	q.click("web-signout-all-confirm-confirm")
	q.wait("no browsers", func() bool { return !q.text("Firefox on Linux") })
	q.click("web-toggle")
	q.wait("web client off", func() bool { return host.webNow().GetState() == webappv1.State_STATE_OFF && !q.text("Remote address") })

	// Background service lives inline on System -> Server alongside Web client.
	q.h.Advance(6 * time.Second)
	q.wait("background service", func() bool { return q.id("svc-install") })
	q.click("svc-install")
	q.click("svc-install-mode")
	q.wait("install dialog", func() bool { return q.id("svc-install-dialog") })
	q.h.Click(q.h.Get(utility.Query{Text: "At boot"}))
	q.shot("server_11_install_dark.png")
	q.click("svc-install-confirm")
	q.wait("installed service", func() bool { return host.has("install") && q.id("svc-restart") })
	q.click("svc-restart-more")
	q.wait("service menu", func() bool { return q.id("svc-restart-list") })
	q.shot("server_12_service_menu_dark.png")
	q.h.Click(q.h.Get(utility.Query{Text: "Stop"}))
	q.wait("stop confirm", func() bool { return q.id("svc-stop-confirm-confirm") && q.text("1 session is working.") })
	q.shot("server_13_stop_confirm_dark.png")
	q.click("svc-stop-confirm-confirm")
	q.wait("stopped service", func() bool { return host.has("stop") && q.id("svc-start") })
	q.click("svc-start")
	q.wait("started service", func() bool { return host.has("start") && q.id("svc-restart") })
	q.click("svc-restart")
	q.click("svc-restart-confirm-confirm")
	q.wait("restarted service", func() bool { return host.has("restart") && q.id("svc-restart") })
	q.click("svc-restart-more")
	removes := q.h.Find(utility.Query{Text: "Remove"})
	q.h.Click(removes[len(removes)-1])
	q.click("svc-remove-confirm-confirm")
	q.wait("removed service", func() bool { return host.has("remove") && q.id("svc-install") })

	// Shell PATH repair (lives in System / Packages).
	q.open("Packages", "packages-open-path")
	q.click("packages-open-path")
	q.click("path-repair-shell:zsh")
	q.wait("repair confirm", func() bool { return q.id("path-repair-confirm-confirm") && q.text("/home/u/.zshrc") })
	q.shot("server_16_path_confirm_dark.png")
	q.click("path-repair-confirm-confirm")
	q.wait("repaired PATH", func() bool { return host.has("setup:/home/u/.zshrc") && !q.id("path-repair-all") && q.text("Added") })
	q.shot("server_17_path_done_dark.png")
	q.h.Press("esc")
	q.wait("path dialog to close", func() bool { return !q.id("server-path-dialog") })

	// Uninstall with one profile chosen, then the program only (lives in System / Updates).
	q.open("Updates", "updates-open-uninstall")
	q.click("updates-open-uninstall")
	q.click("uninstall-mode-data")
	q.click("uninstall-every")
	q.click("uninstall-prof-work")
	q.wait("plan", func() bool { return q.id("uninstall-confirm-input") })
	q.shot("server_18_uninstall_dark.png")
	q.click("uninstall-mode-program")
	q.wait("program plan", func() bool { return !q.id("uninstall-every") && q.id("uninstall-confirm-input") })
	q.click("uninstall-confirm-input")
	q.h.Type("testhost")
	q.click("uninstall-run")
	q.wait("uninstall confirm", func() bool { return q.id("uninstall-confirm-confirm") })
	q.shot("server_19_uninstall_confirm_dark.png")
	q.click("uninstall-confirm-confirm")
	q.wait("uninstall result", func() bool { return host.has("uninstall:program:testhost") && q.text("Uninstall finished") })
	q.shot("server_20_uninstall_done_dark.png")
	q.h.Press("esc")

	host.change("install", "running")
	host.setWeb(func(w *webappv1.GetResponse) { w.State, w.Browsers = webappv1.State_STATE_ON, fakeBrowsers() })
	q.open("Server", "svc-restart")
	q.h.Advance(21 * time.Second)
	q.wait("service", func() bool { return q.id("svc-restart") })
	q.h.Resize(style.Size{W: 80, H: 24})
	for i, name := range []string{"server_21_compact_dark.png", "server_22_compact_dark.png", "server_23_compact_dark.png", "server_24_compact_dark.png", "server_25_compact_dark.png", "server_26_compact_dark.png", "server_27_compact_dark.png"} {
		if i > 0 {
			for range 16 {
				q.h.Wheel(style.Point{X: 40, Y: 14}, style.Point{Y: 1})
			}
		}
		q.shot(name)
	}
}
