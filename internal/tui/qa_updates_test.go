package tui_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1/updatev1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

type updatesQA struct {
	t   *testing.T
	h   *utility.Harness
	dir string
}

func startUpdatesQA(t *testing.T, seed func(home string)) (*updatesQA, *rt.Runtime) {
	t.Helper()
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	home := t.TempDir()
	if seed != nil {
		seed(home)
	}
	runtime, err := rt.ConnectIsolated(ctx, home, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	t.Cleanup(func() { runtime.Close() })
	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile: app.ProfileTrueColor,
				MouseSGR:     true,
				UnicodeCore:  true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)
	return &updatesQA{t: t, h: h, dir: qaDir}, runtime
}

func (q *updatesQA) hasID(id string) bool    { return len(q.h.Find(utility.Query{ID: id})) > 0 }
func (q *updatesQA) hasText(txt string) bool { return len(q.h.Find(utility.Query{Text: txt})) > 0 }

func (q *updatesQA) wait(what string, cond func() bool) {
	q.t.Helper()
	// Without a network the server retries its release host before it answers, which can take over a minute.
	for deadline := time.Now().Add(100 * time.Second); !cond() && time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		q.h.Advance(50 * time.Millisecond)
	}
	if !cond() {
		savePNG(q.t, q.h, q.dir, "updates_failed.png")
		q.t.Fatalf("timed out waiting for %s", what)
	}
	q.h.Advance(80 * time.Millisecond)
}

// click scrolls id into view first, for controls below the fold.
func (q *updatesQA) click(id string) {
	q.t.Helper()
	q.wait(id, func() bool { return q.hasID(id) })
	q.h.Act(func() { q.h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
	q.h.Advance(60 * time.Millisecond)
	clickID(q.t, q.h, id)
}

func (q *updatesQA) open(page string) {
	q.t.Helper()
	clickID(q.t, q.h, "hdr-search")
	q.h.Type(page)
	q.h.Press("enter")
	q.h.Advance(150 * time.Millisecond)
}

// compact captures the page at 80x24 with id scrolled into view.
func (q *updatesQA) compact(name, id string) {
	q.t.Helper()
	q.h.Resize(style.Size{W: 80, H: 24})
	q.wait(id+" at 80x24", func() bool { return q.hasID(id) })
	q.h.Act(func() { q.h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
	q.h.Advance(100 * time.Millisecond)
	savePNG(q.t, q.h, q.dir, name)
	q.h.Resize(style.Size{W: 144, H: 44})
	q.wait(id+" at 144x44", func() bool { return q.hasID(id) })
}

// seedReceipt writes an update receipt for the installation of this test binary.
func seedReceipt(t *testing.T, home, name, body string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(filepath.Dir(exe)))
	dir := filepath.Join(home, "updates", "receipts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body = fmt.Sprintf(body, hex.EncodeToString(sum[:])[:12])
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestQAUpdates(t *testing.T) {
	var home string
	q, _ := startUpdatesQA(t, func(dir string) {
		home = dir
		seedReceipt(t, home, "update-20261201-100000-aa11.json", `{"id":"aa11","install":%q,"by":"client","started":"2026-12-01T10:00:00Z",
			"finished":"2026-12-01T10:01:12Z","outcome":"success","reason":"Updated to v2.1.0.","channel":"stable","target":"v2.1.0",
			"from":{"version":"v2.0.0"},"to":{"version":"v2.1.0"},"steps":[{"name":"download","ok":true,"detail":"48 MB","at":"2026-12-01T10:00:30Z"},
			{"name":"swap","ok":true,"at":"2026-12-01T10:01:00Z"}],"actions":[{"step":"restart","reason":"Restart the server started by hand."}]}`)
	})
	// An update that stopped halfway. It is written after the start, because a starting server settles such receipts itself.
	seedReceipt(t, home, "update-20261202-100000-bb22.json", `{"id":"bb22","install":%q,"by":"client","started":"2026-12-02T10:00:00Z",
		"outcome":"running","channel":"stable","target":"v2.2.0","from":{"version":"v2.1.0"},"steps":[{"name":"download","ok":true}]}`)
	q.open("Updates")
	q.wait("status, servers and history", func() bool {
		return q.hasID("upd-plan") && q.hasID("upd-channel") && q.hasID("upd-restart") && q.hasID("upd-receipt-aa11") && q.hasID("upd-settle")
	})
	savePNG(t, q.h, q.dir, "updates_01_page_dark.png")
	q.compact("updates_02_page_80x24.png", "upd-channel")

	q.click("upd-check")
	checked := func() bool {
		return q.hasText("Update check failed") || q.hasText("up to date") || q.hasText("Update available")
	}
	q.wait("check result", checked)

	// Plan and Channel answer only when the server reaches its release host.
	if os.Getenv("ICEBATH_QA_NETWORK") != "" {
		// Preview shows the plan, or why this build cannot update itself.
		q.click("upd-plan")
		q.wait("plan dialog", func() bool { return q.hasID("upd-plan-dialog") })
		savePNG(t, q.h, q.dir, "updates_03_plan_dark.png")
		q.click("upd-plan-cancel")

		// Changing the channel gets the server's answer.
		q.click("upd-channel")
		q.h.Press("down")
		q.h.Press("enter")
		q.wait("channel answer", func() bool {
			return q.hasText("Cannot configure channels")
		})
		savePNG(t, q.h, q.dir, "updates_04_channel_dark.png")
	}

	q.click("upd-receipt-aa11")
	q.wait("receipt dialog", func() bool { return q.hasID("upd-receipt-dialog") && q.hasText("48 MB") })
	savePNG(t, q.h, q.dir, "updates_05_receipt_dark.png")
	q.click("upd-receipt-done")

	// Finishing marks the unfinished update as interrupted.
	q.click("upd-settle")
	q.wait("settle confirm", func() bool { return q.hasID("upd-settle-confirm") })
	savePNG(t, q.h, q.dir, "updates_06_settle_dark.png")
	q.click("upd-settle-confirm-confirm")
	q.wait("settled update", func() bool { return !q.hasID("upd-settle") && q.hasText("Marked 1 unfinished update as interrupted.") })
	savePNG(t, q.h, q.dir, "updates_07_settled_dark.png")

	// The restart asks first. It is not confirmed here because it would stop the test server.
	q.click("upd-restart")
	q.wait("restart confirm", func() bool { return q.hasID("upd-restart-confirm") })
	savePNG(t, q.h, q.dir, "updates_08_restart_dark.png")
	q.click("upd-restart-confirm-cancel")

	// "Cancel restart" is hidden when no restart is pending.
	q.click("upd-restart-more")
	q.wait("restart menu", func() bool { return q.hasText("Restart now") })
	if q.hasText("Cancel restart") {
		t.Fatal("Cancel restart should not appear when no restart is pending")
	}
	q.h.Press("esc")
}

// offeringUpdates answers as a server with an update would, and passes reads on to the real server.
type offeringUpdates struct {
	updatev1connect.UnimplementedUpdateServiceHandler
	real    updatev1connect.UpdateServiceClient
	applied chan *updatev1.ApplyRequest
	how     chan updatev1.ServerRestart
}

func (o *offeringUpdates) Fleet(ctx context.Context, req *updatev1.FleetRequest) (*updatev1.FleetResponse, error) {
	return o.real.Fleet(ctx, req)
}

func (o *offeringUpdates) History(ctx context.Context, req *updatev1.HistoryRequest) (*updatev1.HistoryResponse, error) {
	return o.real.History(ctx, req)
}

func (o *offeringUpdates) Channels(ctx context.Context, req *updatev1.ChannelsRequest) (*updatev1.ChannelsResponse, error) {
	return o.real.Channels(ctx, req)
}

func (o *offeringUpdates) Check(context.Context, *updatev1.CheckRequest) (*updatev1.CheckResponse, error) {
	return &updatev1.CheckResponse{Offer: o.offer()}, nil
}

func (o *offeringUpdates) offer() *updatev1.Offer {
	return &updatev1.Offer{Version: "v2.3.0", Tag: "v2.3.0", Moves: true, Newer: true, Said: "icebath v2.3.0 is available."}
}

func (o *offeringUpdates) Status(ctx context.Context, req *updatev1.StatusRequest) (*updatev1.StatusResponse, error) {
	st, err := o.real.Status(ctx, req)
	if err == nil {
		st.Refusal = ""
		st.Offer = o.offer()
		st.Stale = []string{"server 4242 of profile work runs v2.2.0 instead of v2.3.0."}
	}
	return st, err
}

func (o *offeringUpdates) Plan(context.Context, *updatev1.PlanRequest) (*updatev1.PlanResponse, error) {
	return &updatev1.PlanResponse{Said: []string{"Current build: v2.2.0.", "Channel: stable.", "Update available: stable v2.3.0."}, Moves: true, Version: "v2.3.0"}, nil
}

func (o *offeringUpdates) Apply(_ context.Context, req *updatev1.ApplyRequest, stream updatev1connect.UpdateServiceApplyServerStream) error {
	o.applied <- req
	if !req.GetOptions().GetYes() {
		return stream.Send(&updatev1.ApplyResponse{Event: &updatev1.ApplyResponse_Question{Question: "2 sessions are active. Stop them?"}})
	}
	if err := stream.Send(&updatev1.ApplyResponse{Event: &updatev1.ApplyResponse_Line{Line: "Downloaded v2.3.0."}}); err != nil {
		return err
	}
	return stream.Send(&updatev1.ApplyResponse{Event: &updatev1.ApplyResponse_Receipt{Receipt: &updatev1.Receipt{Id: "cc33", Outcome: "success", Reason: "Updated to v2.3.0."}}})
}

func (o *offeringUpdates) Restart(context.Context, *updatev1.RestartRequest) (*updatev1.RestartResponse, error) {
	return &updatev1.RestartResponse{Said: []string{"Restarted server 4242.", "Server 4243 was started by hand."}}, nil
}

func (o *offeringUpdates) RestartServer(_ context.Context, req *updatev1.RestartServerRequest) (*updatev1.RestartServerResponse, error) {
	o.how <- req.GetHow()
	waiting := req.GetHow() == updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE
	resp := &updatev1.RestartServerResponse{Said: "Restart answered.", Waiting: waiting}
	if waiting {
		resp.WaitsFor = "1 reply"
	}
	return resp, nil
}

// TestQAUpdatesInstall drives install and restart against a stand-in UpdateService, because the real calls replace the binary and stop the server.
func TestQAUpdatesInstall(t *testing.T) {
	q, runtime := startUpdatesQA(t, nil)
	fake := &offeringUpdates{real: runtime.Services().Update, applied: make(chan *updatev1.ApplyRequest, 4), how: make(chan updatev1.ServerRestart, 4)}
	server := connect.NewServer()
	updatev1connect.RegisterUpdateServiceHandler(server, fake)
	runtime.Services().Update = updatev1connect.NewUpdateServiceClient(connect.NewClient(connectinprocess.New(server)))
	q.open("Updates")
	q.wait("offer", func() bool { return q.hasID("upd-apply") && q.hasID("upd-restart-stale") })
	savePNG(t, q.h, q.dir, "updates_10_offer_dark.png")

	// Install goes straight to the confirm dialog with the server's plan.
	q.click("upd-apply")
	q.wait("apply confirm", func() bool { return q.hasID("upd-apply-confirm") && q.hasText("Update available: stable v2.3.0.") })
	savePNG(t, q.h, q.dir, "updates_11_confirm_dark.png")
	q.click("upd-apply-confirm-cancel")
	if len(fake.applied) != 0 {
		t.Fatal("cancel installed the update")
	}

	// Preview offers the options, which reach the request.
	q.click("upd-plan")
	q.wait("plan options", func() bool { return q.hasID("upd-plan-install") })
	q.click("upd-backup-full")
	q.click("upd-plan-restart")
	savePNG(t, q.h, q.dir, "updates_12_options_dark.png")
	q.click("upd-plan-install")
	q.wait("apply confirm", func() bool { return q.hasID("upd-apply-confirm") })
	q.click("upd-apply-confirm-confirm")
	q.wait("question", func() bool { return q.hasID("upd-question") })
	if opts := (<-fake.applied).GetOptions(); opts.GetBackup() != "full" || !opts.GetNoRestart() || opts.GetForce() || opts.GetYes() {
		t.Fatalf("wrong options: %v", opts)
	}
	savePNG(t, q.h, q.dir, "updates_13_question_dark.png")
	q.click("upd-question-confirm")
	q.wait("receipt", func() bool { return q.hasID("upd-receipt-dialog") && q.hasText("Updated to v2.3.0.") })
	if opts := (<-fake.applied).GetOptions(); !opts.GetYes() || opts.GetBackup() != "full" {
		t.Fatalf("wrong options after the question: %v", opts)
	}
	q.click("upd-receipt-done")

	q.click("upd-restart-stale")
	q.wait("stale confirm", func() bool { return q.hasID("upd-stale-confirm") })
	q.click("upd-stale-confirm-confirm")
	q.wait("restart lines", func() bool { return q.hasText("Server 4243 was started by hand.") })

	q.click("upd-restart")
	q.wait("restart confirm", func() bool { return q.hasID("upd-restart-confirm") })
	q.click("upd-restart-confirm-confirm")
	q.wait("pending restart", func() bool { return q.hasID("upd-restart-cancel") })
	if how := <-fake.how; how != updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE {
		t.Fatalf("restart sent %v", how)
	}
	savePNG(t, q.h, q.dir, "updates_14_waiting_dark.png")
	q.h.Press("alt+t")
	q.h.Advance(80 * time.Millisecond)
	savePNG(t, q.h, q.dir, "updates_15_waiting_light.png")
	q.click("upd-restart-cancel")
	q.wait("cancelled restart", func() bool { return !q.hasID("upd-restart-cancel") })
	if how := <-fake.how; how != updatev1.ServerRestart_SERVER_RESTART_CANCEL {
		t.Fatalf("cancel sent %v", how)
	}
}

// seedFailedRun adds a failed run with a log beside the runs the server recorded.
func seedFailedRun(t *testing.T, home string) {
	t.Helper()
	profile := filepath.Join(home, "profiles", "default")
	runs, log := filepath.Join(profile, "programs", "runs"), filepath.Join(profile, "logs", "programs", "npm.log")
	if err := os.MkdirAll(filepath.Dir(log), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte("npm install\nnpm ERR! network timeout\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(time.Second)
	body := fmt.Sprintf(`{"schema":2,"kind":"install","started":%q,"finished":%q,"ok":false,"names":["npm"],"warnings":[],
		"steps":[{"name":"npm","ok":false,"detail":"npm install failed","log":%q,"at":%q}]}`,
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), log, now.Format(time.RFC3339Nano))
	name := fmt.Sprintf("run-%s-install-1-qa.json", now.Format("20060102T150405.000000Z"))
	if err := os.WriteFile(filepath.Join(runs, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestQAUpdatesPrograms(t *testing.T) {
	if os.Getenv("ICEBATH_QA_NETWORK") == "" {
		t.Skip("set ICEBATH_QA_NETWORK=1: this test downloads a program from GitHub")
	}
	var home string
	q, _ := startUpdatesQA(t, func(dir string) { home = dir })
	q.open("Programs")
	q.wait("program list", func() bool { return q.hasID("prog-check-all") && q.hasID("prog-manage-just") })
	savePNG(t, q.h, q.dir, "programs_01_list_dark.png")
	q.compact("programs_02_list_80x24.png", "prog-inst-just")

	// Install a small program into the isolated store, then use every action on it.
	q.click("prog-inst-just")
	q.wait("install to start", func() bool { return q.hasID("prog-stop") || !q.hasID("prog-inst-just") })
	savePNG(t, q.h, q.dir, "programs_03_installing_dark.png")
	q.wait("install", func() bool {
		return q.hasText("Installed just") && !q.hasID("prog-inst-just") && q.hasID("prog-manage-just")
	})
	savePNG(t, q.h, q.dir, "programs_04_installed_dark.png")

	q.click("prog-manage-just")
	q.wait("manage dialog", func() bool { return q.hasID("prog-manage-dialog") && q.hasID("prog-act-pin") })
	savePNG(t, q.h, q.dir, "programs_06_manage_dark.png")
	q.click("prog-act-env")
	q.wait("environment", func() bool { return q.hasID("prog-text-dialog") })
	savePNG(t, q.h, q.dir, "programs_07_env_dark.png")
	q.click("prog-text-done")

	q.click("prog-manage-just")
	q.click("prog-act-check")
	q.wait("check", func() bool { return q.hasText("works.") })

	// A version that does not exist fails with the server's reason.
	q.click("prog-manage-just")
	q.click("prog-pin-version")
	q.h.Type("0.0.1")
	q.click("prog-act-pin")
	q.wait("pin confirm or failure", func() bool { return q.hasID("prog-confirm-confirm") || q.hasID("prog-result-dismiss") })
	if q.hasID("prog-confirm-confirm") {
		q.click("prog-confirm-confirm")
	}
	q.wait("failed pin", func() bool { return q.hasID("prog-result-dismiss") })
	q.h.Act(func() { q.h.Get(utility.Query{ID: "prog-result-dismiss"}).ScrollIntoView(style.Center) })
	q.h.Advance(60 * time.Millisecond)
	savePNG(t, q.h, q.dir, "programs_08_pin_dark.png")
	q.click("prog-result-dismiss")

	q.click("prog-tab-verify")
	q.wait("verify", func() bool { return q.hasID("prog-verify") && q.hasText("uv cache") })
	savePNG(t, q.h, q.dir, "programs_09_verify_dark.png")

	q.click("prog-tab-updates")
	q.wait("updates", func() bool { return q.hasID("prog-updates-check") })
	savePNG(t, q.h, q.dir, "programs_10_updates_dark.png")

	q.h.Advance(10 * time.Second) // let the notices expire, they cover the row buttons
	q.click("prog-tab-programs")
	q.click("prog-manage-just")
	q.click("prog-act-remove")
	q.wait("remove confirm", func() bool { return q.hasID("prog-confirm") })
	savePNG(t, q.h, q.dir, "programs_12_remove_dark.png")
	q.click("prog-confirm-confirm")
	q.wait("remove", func() bool { return q.hasID("prog-inst-just") })

	q.click("prog-check-all-more")
	q.wait("menu", func() bool { return q.hasText("Clean up") })
	q.h.Click(q.h.Find(utility.Query{Text: "Clean up"})[0])
	q.wait("clean confirm", func() bool { return q.hasID("prog-confirm") })
	q.click("prog-confirm-confirm")
	q.wait("clean", func() bool { return q.hasText("Deleted 0 unused downloads") && !q.hasID("prog-stop") })
	seedFailedRun(t, home)

	q.click("prog-tab-history")
	q.wait("history", func() bool {
		return q.hasText("npm install failed") && q.hasText("Install just") && q.hasText("Remove just")
	})
	savePNG(t, q.h, q.dir, "programs_13_history_dark.png")
	q.click("prog-run-0")
	q.wait("run dialog", func() bool { return q.hasID("prog-run-dialog") && q.hasID("prog-log-0") })
	savePNG(t, q.h, q.dir, "programs_14_run_dark.png")
	q.click("prog-log-0")
	q.wait("log", func() bool { return q.hasText("npm ERR! network timeout") })
	savePNG(t, q.h, q.dir, "programs_15_log_dark.png")
}

func TestQAUpdatesDoctor(t *testing.T) {
	q, _ := startUpdatesQA(t, nil)
	q.open("Diagnostics")
	q.wait("doctor page", func() bool { return q.hasID("doctor-checks") || q.hasText("Loading server hardware...") })
	if !q.hasText("Loading server hardware...") && !q.hasID("doctor-checks") {
		t.Skip("DoctorPanel is not mounted in renderDoctorSection")
	}
	q.wait("server hardware", func() bool { return q.hasID("doctor-checks") })
	if !q.hasID("doctor-facts") || !q.hasText("Memory") {
		t.Fatal("server hardware is missing")
	}
	savePNG(t, q.h, q.dir, "doctor_01_page_dark.png")
	q.compact("doctor_02_page_80x24.png", "doctor-facts")
	q.click("doctor-checks")
	q.wait("checks dialog", func() bool { return q.hasID("doctor-checks-dialog") })
	savePNG(t, q.h, q.dir, "doctor_03_checks_dark.png")
	q.h.Type("provider")
	q.h.Advance(200 * time.Millisecond)
	savePNG(t, q.h, q.dir, "doctor_04_filter_dark.png")
}
