package updates_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	uninstallv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1/uninstallv1connect"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1/updatev1connect"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/system/updates"
)

func TestMain(m *testing.M) { harness.Main(m) }

func place() shell.Place {
	return shell.Place{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{{ID: "updates", Title: "Updates", Targets: []string{"update", "uninstall"}, Areas: []string{"updates", "uninstall"}, View: updates.View, Count: updates.Count}}}
}

func start(t *testing.T, o harness.Options) *harness.Rig {
	t.Helper()
	o.Places = []shell.Place{place()}
	r := harness.Start(t, o)
	r.See("This installation")
	return r
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func standing(t *testing.T, conn link.Conn) *updatev1.StatusResponse {
	t.Helper()
	s, err := updatev1connect.NewUpdateServiceClient(conn).Status(background(t), &updatev1.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestFailedCheckIsNotUpToDate has the real server look for an update without a network.
func TestFailedCheckIsNotUpToDate(t *testing.T) {
	r := start(t, harness.Options{})
	r.See("icebath cannot update itself here")
	r.Until("the next step to have the keyboard", func() bool { return r.Focus() == "button Look for a newer version" })
	r.Shot("update-embedded")
	r.Keys("enter")
	r.See("Last update check failed: Cannot reach GitHub")
	if standing(t, r.Conn).GetOffer().GetFailure() == "" {
		t.Fatal("The server recorded no failed check.")
	}
	for _, wrong := range []string{"up to date", "Already on the latest", "Nothing newer"} {
		if r.Shows(wrong) {
			t.Fatalf("A failed check reads as %q:\n%s", wrong, r.Text())
		}
	}
	r.Shot("update-check-failed")
}

func TestLookingByItself(t *testing.T) {
	r := start(t, harness.Options{})
	r.Until("the page to take keys", func() bool { return r.Focus() != "nothing" })
	r.Keys("a")
	r.Until("the setting", func() bool {
		got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: "updates.check"})
		return err == nil && got.GetSetting().GetValue() == "true" && standing(t, r.Conn).GetLooking()
	})
	r.See("Stop looking by itself")
}

// TestChannelIsRefusedHere follows the choice of a channel to the server's answer. A server inside another program has no channel to
// choose, and says so.
func TestChannelIsRefusedHere(t *testing.T) {
	r := start(t, harness.Options{})
	r.Until("the page to take keys", func() bool { return r.Focus() != "nothing" })
	r.Keys("h")
	r.See("The other channels could not be listed.")
	r.See("The latest stable release")
	r.Shot("channel")
	r.Until("the channels to have the keyboard", func() bool { return r.Focus() == "listbox Channels" })
	r.Keys("home", "enter")
	r.See("Cannot configure channels for this installation.")
	r.Shot("channel-refused")
	if got := standing(t, r.Conn).GetChannel(); got != "main" {
		t.Fatalf("The channel is %s.", got)
	}
}

// receipts are updates as a server records them, one of each outcome.
func receipts(install string) []map[string]any {
	began := time.Now().Add(-72 * time.Hour).UTC()
	from, to := map[string]any{"Version": "v1.4.2", "Commit": "0123456789abcdef0123456789abcdef01234567", "OS": "linux", "Arch": "amd64"}, map[string]any{"Version": "v1.5.0", "OS": "linux", "Arch": "amd64"}
	one := func(n int, id, outcome, reason string, more map[string]any) map[string]any {
		at := began.Add(time.Duration(n) * time.Hour)
		r := map[string]any{"id": id, "install": install, "program": "/opt/icebath/icebath", "by": "client", "profile": "default", "started": at, "finished": at.Add(42 * time.Second),
			"outcome": outcome, "reason": reason, "route": "release", "channel": "stable", "from": from, "target": "v1.5.0",
			"steps": []map[string]any{{"name": "plan", "ok": true, "detail": "Updating 1.4.2 to 1.5.0 on stable.", "at": at}}}
		for k, v := range more {
			r[k] = v
		}
		return r
	}
	step := func(name string, ok bool, detail string) map[string]any {
		return map[string]any{"name": name, "ok": ok, "detail": detail, "at": began}
	}
	return []map[string]any{
		one(0, "aaaa00000001", "current", "Already on the latest build of stable: 1.4.2.", nil),
		one(1, "bbbb00000002", "held", "1.5.0 supports data format 1, but this build uses format 2. Staying on 1.4.2 until a newer stable build supports it.", nil),
		one(2, "cccc00000003", "refused", "Updates of this copy belong to Homebrew. Run brew upgrade icebath.", map[string]any{"steps": []map[string]any{step("admission", false, "Updates of this copy belong to Homebrew. Run brew upgrade icebath.")}}),
		one(3, "dddd00000004", "interrupted", "The update process exited unexpectedly after plan.", nil),
		one(4, "eeee00000005", "success", "", map[string]any{"to": to}),
		one(5, "ffff00000006", "failed", "The checksum of icebath_linux_amd64.tar.gz does not match.", map[string]any{"backup": map[string]any{"snapshot": "20261227-101112", "problems": []string{"The vault was locked, so it is not in the snapshot."}}}),
		one(6, "abcd00000007", "partial", "", map[string]any{"to": to, "steps": []map[string]any{step("plan", true, "Updating 1.4.2 to 1.5.0 on stable."), step("backup", true, "Created pre-update snapshot: 20261227-111213."), step("swap", true, "Installed 1.5.0 in place of 1.4.2 at /opt/icebath/icebath.")},
			"followups": []map[string]any{{"step": "launch_files", "reason": "The service definition could not be rewritten.", "retry": "The next update or /update restart rewrites it.", "at": began}},
			"actions":   []map[string]any{{"step": "restart", "reason": "This icebath server was started by hand. Start it again to run 1.5.0.", "at": began}},
			"processes": []map[string]any{{"pid": 4242, "purpose": "server", "profile": "work", "supervisor": "systemd user unit icebath.service", "want": "end", "answer": "ready", "outcome": "restarted"}}}),
	}
}

// recorded writes receipts where the server keeps them.
func recorded(t *testing.T) func(string, link.Conn) {
	return func(dir string, conn link.Conn) {
		for _, r := range receipts(standing(t, conn).GetInstall().GetId()) {
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(dir, "updates", "receipts")
			if err := os.MkdirAll(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(folder, "update-"+r["started"].(time.Time).Format("20060102-150405")+"-"+r["id"].(string)+".json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestEveryOutcomeIsShownAsWhatItIs reads receipts back through the real server.
func TestEveryOutcomeIsShownAsWhatItIs(t *testing.T) {
	r := start(t, harness.Options{Prepare: recorded(t)})
	r.See("The last update")
	r.See("updated, steps left")
	r.Shot("update-last-partial")
	r.Keys("r")
	r.See("Left to do")
	r.See("it again to run 1.5.0.")
	for _, want := range []string{"updated, steps left", "✕ Update to v1.5.0", "failed", "refused", "interrupted", "held back", "nothing newer"} {
		if !r.Shows(want) {
			t.Errorf("The history does not show %q:\n%s", want, r.Text())
		}
	}
	r.Shot("history-partial")
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Updates" })
	r.Keys("down")
	r.See("icebath_linux_amd64.tar.gz does not")
	r.See("The vault was locked")
	r.Shot("history-failed")
	r.Keys("up")
	r.Keys("f")
	r.See("No interrupted updates found.")
	r.See("No pending post-update tasks remain.")
	r.Shot("history-settled")
}

// TestOneReceiptByItsID opens an update by the start of its ID, as /update show names it, and says so when there is none.
func TestOneReceiptByItsID(t *testing.T) {
	var nav shell.Nav
	aside := component.View(func(c *state.Ctx) element.Node {
		nav = state.Use(c, shell.Current)
		return component.Text("Something else")
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Prepare: recorded(t), Places: []shell.Place{
		{ID: "aside", Title: "Aside", Letter: "a", Pages: []shell.Page{{ID: "aside", Title: "Aside", View: func(shell.Visit) element.Node { return aside() }}}}, place()}})
	r.See("Something else")
	r.Act(func() { nav.Open("update", "show ffff") })
	r.See("icebath_linux_amd64.tar.gz does not")
	r.Shot("history-small-detail")
	r.Act(func() { nav.Open("update", "show 9999") })
	r.See("Update 9999 not found.")
	r.Act(func() { nav.Open("uninstall", "") })
	r.See("icebath program")
	r.Act(func() { nav.Open("update", "fleet") })
	r.See("This server")
	r.Act(func() { nav.Setting("updates.check") })
	r.See("Check for updates")
}

func TestServers(t *testing.T) {
	r := start(t, harness.Options{})
	r.Keys("3")
	r.See("This server")
	r.See("The installed program cannot be read") // A test binary is no icebath program.
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Processes" })
	r.Shot("servers")
	r.Keys("x")
	r.See("so there is nothing to cancel.")
	r.Keys("shift+t")
	r.See("Restart this server now?")
	r.See("The work in progress stops")
	r.Shot("servers-question")
	r.Keys("enter") // It starts on Cancel.
	r.Gone("Restart this server now?")
	if r.Shows("Reconnecting") {
		t.Fatal("A stray Enter restarted the server.")
	}
	// The server cannot tell which build a test binary is, so it restarts nothing and says why.
	r.Keys("o")
	r.See("Restart the servers that run an older build?")
	r.Keys("y")
	r.See("The installed binary at")
	r.Shot("servers-restarted")
}

// TestUninstallStopsAtItsWord drives the plan, its choices and the confirmation. It never types the right word: the run would remove the
// program the server belongs to.
func TestUninstallStopsAtItsWord(t *testing.T) {
	r := start(t, harness.Options{})
	plan, err := uninstallv1connect.NewUninstallServiceClient(r.Conn).Plan(background(t), &uninstallv1.PlanRequest{Scope: &uninstallv1.Scope{Mode: "program"}})
	if err != nil {
		t.Fatal(err)
	}
	r.Keys("4")
	r.See("icebath program")
	r.See("Belongs to profile data, which is kept.")
	r.Shot("uninstall-program")
	r.TabTo("combobox", "")
	r.Keys("enter")
	r.See("The data, not the program")
	r.Keys("down", "enter")
	r.Gone("Belongs to profile data, which is kept.")
	r.Until("the plan of everything", func() bool { return r.Shows("Settings folder") && !r.Shows("Keeps") })
	r.Shot("uninstall-everything")
	r.TabTo("button", "Uninstall...")
	r.Keys("enter")
	r.See("Type " + plan.GetConfirm() + " to go on")
	r.See("This cannot be undone.")
	r.Until("the field to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
	r.Shot("uninstall-confirm")
	r.Keys("enter", "enter")
	r.Type("yes")
	r.Keys("enter")
	r.Advance(500 * time.Millisecond)
	if !r.Shows("Type " + plan.GetConfirm() + " to go on") {
		t.Fatalf("Enter passed the confirmation:\n%s", r.Text())
	}
	r.Keys("esc")
	r.Gone("This cannot be undone.")
	if _, err := os.Stat(r.Dir); err != nil {
		t.Fatal("The settings folder is gone: ", err)
	}
	standing(t, r.Conn)
}

// TestUninstallOfOneProfile chooses one profile of two and reads the server's plan for it. Nothing runs.
func TestUninstallOfOneProfile(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		if _, err := profilev1connect.NewProfileServiceClient(conn).Create(background(t), &profilev1.CreateRequest{Name: "work"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Keys("4")
	r.See("icebath program")
	r.TabTo("combobox", "")
	r.Keys("enter")
	r.See("The data, not the program")
	r.Keys("down", "down", "enter")
	r.TabTo("checkbox", "Every profile")
	r.Keys("space")
	r.See("Select one or more profiles to remove.")
	r.TabTo("checkbox", "work")
	r.Keys("space")
	r.See("Belongs to profile default, which is kept.")
	r.See("Belongs to icebath, which remains installed.")
	r.Shot("uninstall-one-profile")
	r.TabTo("button", "Uninstall...")
	r.Keys("enter")
	r.See("deleted: work. This cannot be undone.")
	r.Keys("enter")
	r.See("to go on")
	r.Keys("esc")
	r.Gone("to go on")
}

// script answers UpdateService in place of a server that can update itself, which no server in a test may. Everything else goes to a real
// server, except the run of an uninstall, which goes nowhere.
type script struct {
	updatev1connect.UnimplementedUpdateServiceHandler
	mu       sync.Mutex
	status   *updatev1.StatusResponse
	asked    []*updatev1.ApplyRequest
	channel  string
	restarts []updatev1.ServerRestart
	settled  int
	cut      bool // Ends the stream of an update before its receipt, once.
	falls    bool // The server goes away with that stream, until up is called.
	down     bool
	leave    func() // Breaks every open connection.
}

func (s *script) lock() func() { s.mu.Lock(); return s.mu.Unlock }

func (s *script) Status(context.Context, *updatev1.StatusRequest) (*updatev1.StatusResponse, error) {
	defer s.lock()()
	return s.status, nil
}

func (s *script) Check(context.Context, *updatev1.CheckRequest) (*updatev1.CheckResponse, error) {
	defer s.lock()()
	return &updatev1.CheckResponse{Offer: s.status.GetOffer()}, nil
}

func (s *script) Plan(_ context.Context, r *updatev1.PlanRequest) (*updatev1.PlanResponse, error) {
	defer s.lock()()
	said := []string{"Current build: icebath 1.4.2 · linux/amd64.", "Channel: stable.", "Update available: stable 1.5.0 (31 commits ahead)."}
	if branch := r.GetOptions().GetBranch(); branch != "" {
		said[2] = "Update available: main " + branch + "."
	}
	return &updatev1.PlanResponse{Said: said, Moves: true, Version: "1.5.0", Channel: "stable", Page: "https://example.invalid/releases/v1.5.0"}, nil
}

func (s *script) Channels(context.Context, *updatev1.ChannelsRequest) (*updatev1.ChannelsResponse, error) {
	defer s.lock()()
	return &updatev1.ChannelsResponse{Channels: []*updatev1.Channel{{Name: "stable", Title: "Stable", About: "The latest stable release", Current: true}, {Name: "main", Title: "Main", About: "Latest build from the main branch"},
		{Name: "canary", Title: "Canary", Into: "main"}}}, nil
}

func (s *script) Channel(_ context.Context, r *updatev1.ChannelRequest) (*updatev1.ChannelResponse, error) {
	defer s.lock()()
	s.channel = r.GetName()
	return &updatev1.ChannelResponse{Said: "Now following the " + r.GetName() + " channel."}, nil
}

func (s *script) History(context.Context, *updatev1.HistoryRequest) (*updatev1.HistoryResponse, error) {
	defer s.lock()()
	if last := s.status.GetLast(); last != nil {
		return &updatev1.HistoryResponse{Receipts: []*updatev1.Receipt{last}}, nil
	}
	return &updatev1.HistoryResponse{}, nil
}

func (s *script) Fleet(context.Context, *updatev1.FleetRequest) (*updatev1.FleetResponse, error) {
	now := &updatev1.Build{Shown: "1.5.0", Line: "icebath 1.5.0 · linux/amd64"}
	old := &updatev1.Build{Shown: "1.4.2", Line: "icebath 1.4.2 · linux/amd64"}
	return &updatev1.FleetResponse{Installed: now, Members: []*updatev1.Member{
		{Pid: 100, Purpose: "server", Profile: "default", Supervisor: "the systemd user unit icebath.service", Build: old, State: "stale", Self: true, Program: "/opt/icebath/icebath"},
		{Pid: 200, Purpose: "server", Profile: "work", Build: now, State: "current", Program: "/opt/icebath/icebath"},
		{Pid: 300, Purpose: "embedded", Profile: "default", Build: old, State: "external", Program: "/opt/other/tool"}}}, nil
}

func (s *script) Settle(context.Context, *updatev1.SettleRequest) (*updatev1.SettleResponse, error) {
	defer s.lock()()
	s.settled++
	s.status.Owed, s.status.Failures = nil, nil
	return &updatev1.SettleResponse{Said: []string{"No pending post-update tasks remain."}}, nil
}

func (s *script) RestartServer(_ context.Context, r *updatev1.RestartServerRequest) (*updatev1.RestartServerResponse, error) {
	defer s.lock()()
	s.restarts = append(s.restarts, r.GetHow())
	if r.GetHow() == updatev1.ServerRestart_SERVER_RESTART_CANCEL {
		return &updatev1.RestartServerResponse{Said: "The waiting restart is cancelled. icebath keeps running."}, nil
	}
	return &updatev1.RestartServerResponse{Said: "icebath restarts once the work in progress finishes.", Waiting: true, WaitsFor: "a reply in the chat Plans"}, nil
}

func (s *script) Watch(ctx context.Context, _ *updatev1.WatchRequest, out updatev1connect.UpdateServiceWatchServerStream) error {
	event := &updatev1.WatchResponse{Kind: "offered", Text: "icebath 1.5.0 is available. Run /update to install.", Version: "1.5.0"}
	if err := out.Send(event); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (s *script) Apply(_ context.Context, r *updatev1.ApplyRequest, out updatev1connect.UpdateServiceApplyServerStream) error {
	s.mu.Lock()
	s.asked = append(s.asked, r)
	cut := s.cut && r.GetOptions().GetYes()
	if cut {
		s.cut = false
	}
	s.mu.Unlock()
	_ = out.Send(&updatev1.ApplyResponse{Event: &updatev1.ApplyResponse_Line{Line: "Checking the channel for the latest build..."}})
	_ = out.Send(&updatev1.ApplyResponse{Event: &updatev1.ApplyResponse_Status{Status: "Downloading icebath 1.5.0: 42%"}})
	if !r.GetOptions().GetYes() {
		return out.Send(&updatev1.ApplyResponse{Event: &updatev1.ApplyResponse_Question{Question: "Updating to 1.5.0 stops 2 icebath processes."}})
	}
	if cut && s.falls {
		defer s.lock()()
		s.down = true
	}
	if cut {
		return connect.NewError(connect.CodeUnavailable, "The server is restarting.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	last := &updatev1.Receipt{Id: "0a1b2c3d4e5f", Outcome: "partial", By: "client", Started: timestamppb.Now(), Finished: timestamppb.Now(), Channel: "stable", Target: "v1.5.0",
		From: s.status.GetBuild(), To: &updatev1.Build{Shown: "1.5.0", Line: "icebath 1.5.0 · linux/amd64"},
		Steps:   []*updatev1.Step{{Name: "swap", Ok: true, Detail: "Installed 1.5.0 in place of 1.4.2."}},
		Actions: []*updatev1.Followup{{Step: "restart", Reason: "Restart this server to run 1.5.0."}}}
	s.status.Last, s.status.Offer = last, &updatev1.Offer{Checked: timestamppb.Now(), Channel: "stable", Version: "1.5.0", Said: "Already on the latest version of stable."}
	s.status.Stale = []string{"This server runs 1.4.2 instead of 1.5.0."}
	return out.Send(&updatev1.ApplyResponse{Event: &updatev1.ApplyResponse_Receipt{Receipt: last}})
}

// scripted opens a window that works on a server whose UpdateService the script answers for.
func scripted(t *testing.T, s *script, o harness.Options) *harness.Rig {
	t.Helper()
	s.status = &updatev1.StatusResponse{Build: &updatev1.Build{Shown: "1.4.2", Version: "v1.4.2", Line: "icebath 1.4.2 · linux/amd64"}, Install: &updatev1.Install{Program: "/opt/icebath/icebath", Method: "script", Id: "a1"},
		Channel: "stable", From: "default", Route: "release", Keyed: true, Checked: "Releases are verified using trusted signatures.",
		Offer: &updatev1.Offer{Checked: timestamppb.New(time.Now().Add(-time.Hour)), Channel: "stable", Version: "1.5.0", Moves: true, Newer: true, Ahead: 31, Said: "icebath 1.5.0 is available. Run /update to install.",
			Published: timestamppb.New(time.Now().Add(-48 * time.Hour)), Page: "https://example.invalid/releases/v1.5.0"}}
	address, err := url.Parse(harness.Other(t))
	if err != nil {
		t.Fatal(err)
	}
	back := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: address.Host})
	back.FlushInterval = -1
	both := new(http.Protocols)
	both.SetHTTP1(true)
	both.SetUnencryptedHTTP2(true)
	straight := new(http.Protocols)
	straight.SetUnencryptedHTTP2(true)
	back.Transport = &http.Transport{Protocols: straight}
	services, mux := connect.NewServer(), http.NewServeMux()
	updatev1connect.RegisterUpdateServiceHandler(services, s)
	connecthttp.Mount(mux, services)
	mux.HandleFunc("/icebath.uninstall.v1.UninstallService/Run", func(w http.ResponseWriter, _ *http.Request) {
		t.Error("The page ran an uninstall.")
		http.Error(w, "Not in a test.", http.StatusForbidden)
	})
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unlock := s.lock(); s.down {
			unlock()
			http.Error(w, "The server restarts.", http.StatusServiceUnavailable)
			return
		} else {
			unlock()
		}
		if strings.HasPrefix(r.URL.Path, "/icebath.update.v1.UpdateService/") || strings.HasPrefix(r.URL.Path, "/icebath.uninstall.v1.UninstallService/Run") {
			mux.ServeHTTP(w, r)
			return
		}
		back.ServeHTTP(w, r)
	}))
	front.Config.Protocols = both
	front.Start()
	s.leave = front.CloseClientConnections
	t.Cleanup(front.CloseClientConnections)
	t.Cleanup(front.Close)
	address.Host = strings.TrimPrefix(front.URL, "http://")
	o.Joins = true
	r := start(t, o)
	r.Move(address.String())
	r.Until("the scripted server", func() bool {
		at := r.Link.Here().Reach
		if at.Fell != "" {
			t.Fatalf("The window does not use the scripted server: %s", at.Why)
		}
		return r.Shows("icebath 1.5.0 is available")
	})
	return r
}

// TestUpdateAsksGoesOnAndTellsWhatIsLeft drives an update through its options, the server's question, a stream the restart cut, and the
// receipt.
func TestUpdateAsksGoesOnAndTellsWhatIsLeft(t *testing.T) {
	s := &script{cut: true}
	r := scripted(t, s, harness.Options{})
	r.See("What the update changes")
	r.See("31 commits ahead")
	r.See("Update 1.5.0")
	r.Until("the next step to have the keyboard", func() bool { return r.Focus() == "button Update" })
	r.Shot("update-offered")
	r.Keys("n")
	r.Until("the release notes", func() bool { return slices.Contains(harness.Opened(t), "https://example.invalid/releases/v1.5.0") })
	r.Keys("u")
	r.See("Backup first")
	r.Shot("update-dialog")
	r.TabTo("checkbox", "Stop work in progress at once")
	r.Keys("space")
	r.Until("the plan in the dialog", func() bool { return r.Shows("Leave other servers") && r.Shows("Release notes") })
	r.TabTo("button", "Update")
	r.Keys("enter")
	r.See("Updating to 1.5.0 stops 2 icebath processes.")
	r.Shot("update-question")
	r.Keys("enter") // It starts on Cancel.
	r.Gone("stops 2 icebath processes.")
	count := func() int { defer s.lock()(); return len(s.asked) }
	if count() != 1 {
		t.Fatalf("A stray Enter went on: %d requests.", count())
	}
	r.Keys("u")
	r.See("Backup first")
	r.TabTo("button", "Update")
	r.Keys("enter")
	r.See("stops 2 icebath processes.")
	r.Keys("y")
	r.See("The server went away during the update")
	r.See("How the update ended is not known yet")
	r.Shot("update-cut")
	r.Keys("w")
	r.See("icebath 1.5.0 is installed.")
	r.See("Restart this server to run 1.5.0.")
	r.See("A restart finishes the update")
	r.Shot("update-partial")
	unlock := s.lock()
	last := s.asked[len(s.asked)-1]
	if !s.asked[0].GetOptions().GetForce() || s.asked[0].GetOptions().GetYes() || !last.GetOptions().GetYes() || last.GetRequestId() != s.asked[len(s.asked)-2].GetRequestId() {
		t.Errorf("The requests are not what the person chose, or the cut one was not asked about again: %v", s.asked)
	}
	unlock()
	r.Keys("3")
	r.See("older build")
	r.Keys("t")
	r.See("Restart this server when it is idle?")
	r.Keys("y")
	r.See("The restart waits for a reply in the chat Plans.")
	r.Shot("servers-waiting")
	r.Keys("x")
	r.Gone("The restart waits for")
	unlock = s.lock()
	if !slices.Equal(s.restarts, []updatev1.ServerRestart{updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE, updatev1.ServerRestart_SERVER_RESTART_CANCEL}) {
		t.Errorf("The server was asked for %v.", s.restarts)
	}
	unlock()
}

// TestEachStandingHasItsNextStep gives the page every state an installation can be in and reads its headline, its words and its first
// button. A check that failed never reads as up to date.
func TestEachStandingHasItsNextStep(t *testing.T) {
	s := &script{}
	r := scripted(t, s, harness.Options{})
	offer := func(change func(*updatev1.Offer)) *updatev1.Offer {
		o := &updatev1.Offer{Checked: timestamppb.Now(), Channel: "stable", Version: "1.4.2"}
		change(o)
		return o
	}
	for _, at := range []struct {
		name, title, words, first string
		change                    func(*updatev1.StatusResponse)
	}{
		{"never", "Nobody looked for a newer version yet", "asks the channel stable and installs nothing", "Look for a newer version", func(st *updatev1.StatusResponse) { st.Offer = nil }},
		{"failed", "The last check failed", "Whether there is a newer version is not known.", "Look for a newer version", func(st *updatev1.StatusResponse) {
			st.Offer = offer(func(o *updatev1.Offer) {
				o.Failure, o.Said = "stable has not published a release yet.", "Last update check failed."
			})
		}},
		{"latest", "icebath is up to date", "Already on the latest version of stable.", "Look for a newer version", func(st *updatev1.StatusResponse) {
			st.Offer = offer(func(o *updatev1.Offer) { o.Said = "Already on the latest version of stable." })
		}},
		{"waits", "Nothing newer", "newer than stable 1.4.1", "Look for a newer version", func(st *updatev1.StatusResponse) {
			st.Offer = offer(func(o *updatev1.Offer) {
				o.Waits, o.Said = "x", "Running build is newer than stable 1.4.1, so updates wait for the next release."
			})
		}},
		{"older", "The channel offers an older version", "which is older than the running build", "Update", func(st *updatev1.StatusResponse) {
			st.Offer = offer(func(o *updatev1.Offer) {
				o.Moves, o.Back, o.Said = true, true, "The stable channel offers 1.3.0, which is older than the running build."
			})
		}},
		{"interrupted", "An update stopped halfway", "An update binary swap did not complete.", "Finish the update", func(st *updatev1.StatusResponse) {
			st.Interrupted = "An update binary swap did not complete."
		}},
		{"steward", "icebath 1.5.0 is available", "Run brew upgrade icebath.", "Look for a newer version", func(st *updatev1.StatusResponse) {
			st.Refusal = "Homebrew updates this copy."
			st.Offer = offer(func(o *updatev1.Offer) {
				o.Version, o.Moves, o.Newer, o.Said = "1.5.0", true, true, "icebath 1.5.0 is available. Run brew upgrade icebath."
			})
		}},
		{"elsewhere", "An update runs", "Process 77 is updating to 1.5.0.", "", func(st *updatev1.StatusResponse) { st.Going = "Process 77 is updating to 1.5.0." }},
	} {
		unlock := s.lock()
		next := &updatev1.StatusResponse{Build: s.status.GetBuild(), Install: s.status.GetInstall(), Channel: "stable", From: "record", Route: "checkout", Offer: s.status.GetOffer(), Checked: s.status.GetChecked()}
		at.change(next)
		s.status = next
		unlock()
		r.Until("the page to look again", func() bool {
			if !r.Shows(at.title) {
				r.Keys("c")
			}
			return r.Shows(at.title) && !r.Shows("Looking for a newer version")
		})
		r.See(at.words)
		if at.first != "" {
			r.Until("the button "+at.first+" to have the keyboard", func() bool { return r.Focus() == "button "+at.first })
		}
		if at.name != "latest" && r.Shows("up to date") {
			t.Errorf("%s reads as up to date:\n%s", at.name, r.Text())
		}
		r.Shot("standing-" + at.name)
		if at.name == "older" {
			// A source checkout has two choices of its own.
			r.Keys("u")
			r.See("Switch the checkout to the branch of the channel")
			r.See("Leave stashed changes in the stash")
			r.Shot("update-dialog-checkout")
			r.Keys("esc")
			r.Gone("Backup first")
		}
	}
	if r.Shows("Run /update to install") {
		t.Errorf("The offer reads as a step of the update that runs:\n%s", r.Text())
	}
	r.See("This build has none, so it cannot check signatures")
}

// TestCutUpdateIsAskedAboutOnce takes the server away in the middle of an update and brings it back. The page asks how the update ended by
// itself, with the request ID of the update, once.
func TestCutUpdateIsAskedAboutOnce(t *testing.T) {
	s := &script{cut: true, falls: true}
	r := scripted(t, s, harness.Options{})
	r.Keys("u")
	r.See("Backup first")
	r.Until("the plan in the dialog", func() bool { return r.Shows("Leave other servers") && r.Shows("Release notes") })
	r.TabTo("button", "Update")
	r.Keys("enter")
	r.See("stops 2 icebath processes.")
	r.Keys("y")
	r.Until("the server to go", func() bool { defer s.lock()(); return s.down })
	s.leave()
	r.Until("the window to lose the server", func() bool { return !r.Link.Here().Connected })
	r.See("How the update ended is not known yet")
	r.Shot("update-server-gone")
	asked := func() []*updatev1.ApplyRequest { defer s.lock()(); return slices.Clone(s.asked) }
	if n := len(asked()); n != 2 {
		t.Fatalf("The update was asked for %d times while the server was away.", n)
	}
	unlock := s.lock()
	s.down = false
	unlock()
	r.See("icebath 1.5.0 is installed.")
	r.See("A restart finishes the update")
	r.Shot("update-server-back")
	r.Advance(time.Second)
	all := asked()
	if len(all) != 3 || all[2].GetRequestId() != all[1].GetRequestId() || !all[2].GetOptions().GetYes() {
		t.Fatalf("The cut update was not asked about once with its own ID: %v", all)
	}
	if r.Shows("Ask how it ended") {
		t.Fatal("The page still offers to ask.")
	}
}

func TestFollowAnotherChannelAndFinish(t *testing.T) {
	s := &script{}
	r := scripted(t, s, harness.Options{Size: harness.Small})
	r.Shot("update-small")
	r.Keys("h")
	r.See("It leads to main.")
	r.Until("the channels to have the keyboard", func() bool { return r.Focus() == "listbox Channels" })
	r.Shot("channel-small")
	r.Keys("down", "enter")
	r.Until("the channel", func() bool { defer s.lock()(); return s.channel == "main" })
	r.Gone("Channel to follow")
	r.Keys("u")
	r.See("Backup first")
	r.Shot("update-dialog-small")
	r.Keys("esc")
	r.Gone("Backup first")
	unlock := s.lock()
	s.status.Owed, s.status.Failures = []string{"programs"}, map[string]string{"programs": "The computer runs on battery."}
	unlock()
	r.Keys("c")
	r.See("The last update is not finished")
	r.See("The computer runs on battery.")
	r.Until("the next step to have the keyboard", func() bool { return r.Focus() == "button Finish the update" })
	r.Shot("update-owed-small")
	r.Keys("f")
	r.Until("the settling", func() bool { defer s.lock()(); return s.settled == 1 })
	r.Gone("The last update is not finished")
}

func TestSmallAndLight(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small, Prepare: recorded(t)})
	stops := r.Reach()
	for _, want := range []string{"button Look for a newer version", "button Channel", "button Look by itself", "button Last update"} {
		if !slices.Contains(stops, want) {
			t.Errorf("Tab never reaches the %s. It stops at: %s", want, strings.Join(stops, " > "))
		}
	}
	r.Shot("update-embedded-small")
	r.Keys("2")
	r.See("Filter Updates")
	r.Shot("history-small")
	r.Keys("3")
	r.See("This server")
	r.Shot("servers-small")
	r.Keys("4")
	r.See("icebath program")
	r.Shot("uninstall-small")
	r.TabTo("button", "Uninstall...")
	r.Keys("enter")
	r.See("to go on")
	r.Shot("uninstall-confirm-small")
}

func TestLight(t *testing.T) {
	r := start(t, harness.Options{Light: true, Prepare: recorded(t)})
	r.See("The last update")
	r.Shot("update-light")
	r.Keys("2")
	r.See("Left to do")
	r.Shot("history-light")
	r.Keys("4")
	r.See("icebath program")
	r.Shot("uninstall-light")
}

// TestSettings changes a switch in the page's last tab, which an action for the setting opens.
func TestSettings(t *testing.T) {
	for size, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(size, func(t *testing.T) {
			r := start(t, o)
			r.Until("the page to take keys", func() bool { return r.Focus() != "nothing" })
			value := func() string {
				got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: "updates.check"})
				if err != nil {
					t.Fatal(err)
				}
				return got.GetSetting().GetValue()
			}
			before := value()
			r.Keys("5")
			r.See("Check for updates")
			r.Shot("settings-" + size)
			r.Until("the settings to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
			r.Keys("/")
			r.Until("the filter to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "searchbox") })
			r.Type("updates.check")
			r.Until("the setting", func() bool {
				hosts := r.Find(utility.Query{Role: "option"})
				return len(hosts) > 0 && strings.HasPrefix(hosts[0].Label(), "Check for updates")
			})
			r.Keys("enter") // It opens the first match in its editor.
			r.Until("the switch to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "switch") })
			r.Keys("space")
			r.Until("the server to hold the change", func() bool { return value() != before && value() != "" })
		})
	}
}
