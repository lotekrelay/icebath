package tui_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	googlemeetv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1/googlemeetv1connect"
	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// qaPicture draws a simple landscape so cell images are recognizable in captures.
func qaPicture(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{uint8(30 + 90*y/h), uint8(90 + 110*y/h), uint8(170 + 60*y/h), 255}
			if y > h*2/3 {
				c = color.RGBA{24, uint8(70 + 40*x/w), 60, 255}
			}
			if dx, dy := x-w*3/4, y-h/3; dx*dx+dy*dy < h*h/64 {
				c = color.RGBA{250, 220, 120, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

// qaImageAPI serves the OpenAI-compatible model list and image endpoint.
func qaImageAPI(t *testing.T) *httptest.Server {
	var buf bytes.Buffer
	if err := png.Encode(&buf, qaPicture(640, 640)); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /models", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{
			map[string]any{"id": "studio-image", "object": "model", "output_modalities": []string{"image"}},
			map[string]any{"id": "studio-image-mini", "object": "model", "output_modalities": []string{"image"}},
			map[string]any{"id": "studio-chat", "object": "model", "output_modalities": []string{"text"}},
		}})
	})
	mux.HandleFunc("POST /images/generations", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(600 * time.Millisecond)
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"b64_json": base64.StdEncoding.EncodeToString(buf.Bytes())}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// qaPeer serves the run endpoints of a remote icebath. A run whose prompt contains "wait" stays running until stopped.
func qaPeer(t *testing.T) *httptest.Server {
	var mu sync.Mutex
	runs := map[string]map[string]any{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/capabilities", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"version": "v2.0", "profile": "default"})
	})
	mux.HandleFunc("POST /v1/runs", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Input string }
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		defer mu.Unlock()
		id := "run_" + string(rune('a'+len(runs)))
		run := map[string]any{"run_id": id, "session_id": "sess-remote", "status": "completed", "output": "All 214 tests passed.\nNo flaky tests found."}
		if strings.Contains(body.Input, "wait") {
			run["status"], run["output"] = "running", ""
		}
		runs[id] = run
		json.NewEncoder(w).Encode(map[string]any{"run_id": id, "status": "running"})
	})
	mux.HandleFunc("GET /v1/runs/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		json.NewEncoder(w).Encode(runs[r.PathValue("id")])
	})
	mux.HandleFunc("POST /v1/runs/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		runs[r.PathValue("id")]["status"] = "cancelled"
		json.NewEncoder(w).Encode(runs[r.PathValue("id")])
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// qaDesktop stands in for DesktopService: the real one starts an X server and runs sudo on this computer.
type qaDesktop struct {
	botdesktopv1connect.UnimplementedDesktopServiceHandler
	mu       sync.Mutex
	verbs    []string
	shot     []byte
	password chan string
}

func (d *qaDesktop) screen() *botdesktopv1.Screen {
	d.mu.Lock()
	defer d.mu.Unlock()
	running := len(d.verbs) > 1
	return &botdesktopv1.Screen{Supported: true, Installed: running, Running: running, Actions: d.verbs, State: "Running. The agent is in control.", Geometry: "1280x800"}
}

func (d *qaDesktop) Status(context.Context, *botdesktopv1.StatusRequest) (*botdesktopv1.Screen, error) {
	time.Sleep(1500 * time.Millisecond) // land after the first event of the real follower
	return d.screen(), nil
}

func (d *qaDesktop) Thumbnail(context.Context, *botdesktopv1.ThumbnailRequest) (*botdesktopv1.ThumbnailReply, error) {
	return &botdesktopv1.ThumbnailReply{Path: "/srv/icebath/cache/images/img_a1b2c3.jpg", Data: d.shot}, nil
}

func (d *qaDesktop) Password(_ context.Context, r *botdesktopv1.PasswordRequest) (*botdesktopv1.PasswordReply, error) {
	d.password <- r.GetId() + ":" + r.GetPassword()
	return &botdesktopv1.PasswordReply{}, nil
}

func (d *qaDesktop) Install(_ context.Context, _ *botdesktopv1.InstallRequest, out botdesktopv1connect.DesktopServiceInstallServerStream) error {
	out.Send(&botdesktopv1.InstallEvent{Kind: &botdesktopv1.InstallEvent_Command{Command: "sudo pacman -S --needed tigervnc xfce4"}})
	out.Send(&botdesktopv1.InstallEvent{Kind: &botdesktopv1.InstallEvent_Password{Password: "ask-1"}})
	d.password <- <-d.password
	out.Send(&botdesktopv1.InstallEvent{Kind: &botdesktopv1.InstallEvent_Line{Line: "(3/9) installing tigervnc"}})
	time.Sleep(700 * time.Millisecond)
	return out.Send(&botdesktopv1.InstallEvent{Kind: &botdesktopv1.InstallEvent_Done{Done: &botdesktopv1.InstallDone{}}})
}

// qaMeet reports a live speak-mode call: joining a real one needs a Google Meet URL and a browser.
type qaMeet struct {
	googlemeetv1connect.MeetServiceClient
	mu   sync.Mutex
	said []string
	live bool
}

func (m *qaMeet) Status(ctx context.Context, r *googlemeetv1.NodeRequest) (*googlemeetv1.StatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.live {
		return m.MeetServiceClient.Status(ctx, r)
	}
	return &googlemeetv1.StatusResponse{Said: "In the call and transcribing.", Standing: &googlemeetv1.Standing{Identity: "guest"},
		Call: &googlemeetv1.Call{Id: qaCall, Mode: "speak", State: "in_call"}}, nil
}

func (m *qaMeet) Say(_ context.Context, r *googlemeetv1.SayRequest) (*googlemeetv1.SaidResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.said = append(m.said, r.GetText())
	return &googlemeetv1.SaidResponse{Said: "Queued to speak."}, nil
}

const qaCall = "abc-defg-hij-20261230T101500"

// seedMeetCall writes a finished call and its transcript where the server keeps them.
func seedMeetCall(t *testing.T, profile string) {
	dir := filepath.Join(profile, "meet", "calls", qaCall)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 30, 10, 15, 0, 0, time.UTC)
	status, _ := json.Marshal(map[string]any{"id": qaCall, "url": "https://meet.google.com/abc-defg-hij", "mode": "transcribe", "asked": at,
		"joined": at, "ended": at.Add(time.Hour), "state": "left", "reason": "meeting_ended", "lines": 3})
	transcript := "[10:15:04] Ana: Morning, shall we start with the release?\n[10:15:11] Ben: Yes, the build is green.\n[10:15:20] Ana: Then we ship on Friday.\n"
	if err := os.WriteFile(filepath.Join(dir, "status.json"), status, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "transcript.txt"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
}

// seedImageSession imports a session whose image_generate call saved a real file in the profile's media folder.
func seedImageSession(t *testing.T, ctx context.Context, svcs *rt.Services, profile string) {
	file := filepath.Join(profile, "cache", "images", "openai_lighthouse.png")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, qaPicture(960, 640)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	result, _ := json.Marshal(map[string]any{"success": true, "image": file, "file": file, "prompt": "A lighthouse at dusk", "provider": "openai", "model": "studio-image"})
	now := timestamppb.Now()
	_, err := svcs.Sessions.Import(ctx, &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{
		Session: &sessionsv1.Session{Title: "Poster drafts", Directory: profile, Created: now, Updated: now},
		Messages: []*sessionsv1.Message{
			{Role: sessionsv1.Role_ROLE_USER, Text: "Draw a lighthouse", Time: now},
			{Role: sessionsv1.Role_ROLE_ASSISTANT, Time: now, ToolCalls: []*sessionsv1.ToolCall{{Id: "call-1", Name: "image_generate", Arguments: `{"prompt":"A lighthouse at dusk"}`}}},
			{Role: sessionsv1.Role_ROLE_TOOL, Text: string(result), ToolCallId: "call-1", ToolName: "image_generate", Time: now},
		},
	}}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
}

func TestQAIntegrations(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	// A private home keeps this computer's own browser profiles out of the test.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	images := qaImageAPI(t)
	peer := qaPeer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()
	if _, err := svcs.Providers.Connect(ctx, &providerv1.ConnectRequest{Spec: "openai", BaseUrl: images.URL, Fields: map[string]string{"api_key": "sk-qa"}}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	profile := filepath.Join(dir, "profiles", "default")
	seedMeetCall(t, profile)
	seedImageSession(t, ctx, svcs, profile)

	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, qaPicture(960, 600), nil); err != nil {
		t.Fatal(err)
	}
	desktop := &qaDesktop{verbs: []string{"install"}, shot: jpg.Bytes(), password: make(chan string, 1)}
	fake := connect.NewServer()
	botdesktopv1connect.RegisterDesktopServiceHandler(fake, desktop)
	svcs.Desktop = botdesktopv1connect.NewDesktopServiceClient(connect.NewClient(connectinprocess.New(fake)))
	meet := &qaMeet{MeetServiceClient: svcs.Meet}
	svcs.Meet = meet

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

	has := func(q utility.Query) bool { return len(h.Find(q)) > 0 }
	wait := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				savePNG(t, h, qaDir, "int_failure.png")
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(20 * time.Millisecond)
			h.Advance(20 * time.Millisecond)
		}
		h.Advance(80 * time.Millisecond)
	}
	waitID := func(id string) { t.Helper(); wait("#"+id, func() bool { return has(utility.Query{ID: id}) }) }
	waitGone := func(id string) { t.Helper(); wait("no #"+id, func() bool { return !has(utility.Query{ID: id}) }) }
	waitText := func(s string) { t.Helper(); wait(s, func() bool { return has(utility.Query{Text: s}) }) }
	shot := func(name string) { t.Helper(); savePNG(t, h, qaDir, name) }
	compact := func(name string) {
		t.Helper()
		h.Resize(style.Size{W: 80, H: 24})
		h.Advance(100 * time.Millisecond)
		shot(name)
		h.Resize(style.Size{W: 144, H: 44})
		h.Advance(100 * time.Millisecond)
	}
	press := func(id string) {
		t.Helper()
		waitID(id)
		h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
		h.Advance(500 * time.Millisecond)
		clickID(t, h, id)
	}
	quiet := func() { h.Advance(6 * time.Second) } // let toasts expire

	press("hdr-search")
	h.Type("Browser")
	h.Press("enter")

	// Browser: installed browsers. The confirm is only cancelled, since Close ends real processes.
	waitText("Installed browsers")
	shot("int_browser.png")
	h.Get(utility.Query{Text: "Installed browsers"}).ScrollIntoView(style.AlignAuto)
	h.Advance(60 * time.Millisecond)
	for _, key := range []string{"chrome", "chromium", "brave", "edge"} {
		if has(utility.Query{ID: "br-close-" + key}) {
			h.Get(utility.Query{ID: "br-close-" + key}).ScrollIntoView(style.AlignAuto)
			h.Advance(60 * time.Millisecond)
			shot("int_browser_installed.png")
			press("br-close-" + key)
			waitID("br-close-confirm")
			shot("int_browser_close.png")
			press("br-close-confirm-cancel")
			waitGone("br-close-confirm")
			break
		}
	}
	compact("int_browser_80x24.png")

	// Computer use: Settings -> Extensions / Desktop.
	press("set-leaf-extensions.desktop")
	waitText("Drivers")
	press("cu-perms")
	waitText("System permissions")
	shot("int_computer.png")
	compact("int_computer_80x24.png")

	// Virtual desktop: Activity -> Desktop canvas (via Palette "vnc").
	press("hdr-search")
	h.Type("vnc")
	h.Press("enter")
	waitID("desk-install")
	press("desk-install")
	waitID("desk-install-confirm")
	press("desk-install-confirm-confirm")
	waitID("desk-pass-input")
	press("desk-pass-input")
	h.Type("hunter2")
	h.Advance(60 * time.Millisecond)
	shot("int_desktop_password.png")
	compact("int_desktop_password_80x24.png")
	press("desk-pass-submit")
	waitText("(3/9) installing tigervnc")
	shot("int_desktop_install.png")
	if got := <-desktop.password; got != "ask-1:hunter2" {
		t.Fatalf("Password got %q", got)
	}
	waitGone("desk-pass-modal")
	waitText("Installed virtual desktop packages")
	desktop.mu.Lock()
	desktop.verbs = []string{"stop", "shot"}
	desktop.mu.Unlock()
	quiet()
	press("hdr-brand")
	press("hdr-search")
	h.Type("vnc")
	h.Press("enter")
	waitID("desk-shot")
	press("desk-shot")
	waitText("img_a1b2c3")
	shot("int_desktop_shot.png")
	compact("int_desktop_shot_80x24.png")
	press("desk-shot-done")
	waitGone("desk-shot-modal")

	// Media: lives in Settings -> Integrations -> Media (Images | Videos | Playback).
	press("hdr-search")
	h.Type("Media")
	h.Press("enter")
	waitText("Recent images")
	waitID("gen-img-open")
	shot("int_media.png")
	compact("int_media_80x24.png")
	press("gen-models-1-openai")
	waitID("gen-model-use-studio-image-mini")
	shot("int_media_models.png")
	press("gen-model-use-studio-image-mini")
	waitText("In use: studio-image-mini")
	quiet()
	shot("int_media_models_set.png")
	compact("int_media_models_80x24.png")
	press("gen-model-default")
	waitGone("gen-model-default")
	press("gen-model-done")
	waitGone("gen-models-modal")
	quiet()
	press("gen-img-open")
	waitID("gen-img-model")
	press("gen-img-prompt")
	h.Type("A sunrise over a green field")
	h.Advance(60 * time.Millisecond)
	shot("int_media_generate.png")
	compact("int_media_generate_80x24.png")
	press("gen-img-submit")
	waitText("Generating image...")
	shot("int_media_generating.png")
	waitID("gen-img-new")
	quiet()
	shot("int_media_generated.png")
	compact("int_media_generated_80x24.png")
	press("gen-img-done")
	waitGone("gen-img-modal")
	h.Get(utility.Query{ID: "gen-recent-0"}).ScrollIntoView(style.AlignAuto)
	h.Advance(60 * time.Millisecond)
	shot("int_media_recent.png")
	press("gen-recent-0")
	waitText("960×640")
	shot("int_media_preview.png")
	press("gen-preview-done")

	// Relay: lives in Models -> API relay (client edit, key renewal, model IDs, and NeMo plugins).
	press("hdr-search")
	h.Type("API relay")
	h.Press("enter")
	waitID("relay-add-client")
	if _, err := svcs.Relay.AddClient(ctx, &relayv1.AddClientRequest{Name: "zed", Limit: 10}); err != nil {
		t.Fatalf("AddClient: %v", err)
	}
	waitID("relay-edit-zed")
	shot("int_relay.png")
	compact("int_relay_80x24.png")
	press("relay-edit-zed")
	waitID("relay-edit-limit")
	press("relay-edit-selected")
	waitID("relay-edit-prov-openai")
	press("relay-edit-submit")
	waitText("Select at least one provider.")
	press("relay-edit-prov-openai")
	press("relay-edit-limit")
	h.Press("end")
	h.Type("5")
	h.Advance(60 * time.Millisecond)
	shot("int_relay_edit.png")
	compact("int_relay_edit_80x24.png")
	press("relay-edit-submit")
	waitText("105 rpm limit")
	waitText("Providers: openai")
	quiet()
	shot("int_relay_edited.png")
	press("relay-renew-zed")
	waitID("relay-renew-confirm")
	shot("int_relay_renew.png")
	press("relay-renew-confirm-confirm")
	waitID("relay-key-done")
	press("relay-key-done")
	press("relay-models")
	waitText("openai/studio-chat")
	shot("int_relay_models.png")
	press("relay-models-done")
	press("nemo-plugins")
	waitID("nemo-plugins-editor")
	press("nemo-plugins-editor")
	h.Type("version = 1")
	press("nemo-plugins-check")
	wait("validation", func() bool { return !has(utility.Query{Text: "Validating..."}) })
	shot("int_nemo_plugins.png")
	compact("int_nemo_plugins_80x24.png")
	press("nemo-plugins-save")
	wait("save", func() bool { return !has(utility.Query{Text: "Saving..."}) })
	press("nemo-plugins-close")
	waitGone("nemo-plugins-modal")

	// Peers: lives in Connect -> Peer machines (run, watch, refresh, stop, continue, and remove).
	press("hdr-search")
	h.Type("Peer machines")
	h.Press("enter")
	press("peers-add-open")
	waitID("peer-add-name")
	press("peer-add-name")
	h.Type("build-box")
	press("peer-add-url")
	h.Type(peer.URL)
	press("peer-add-key")
	h.Type("qa-key")
	press("peer-add-submit")
	waitID("peer-run-build-box")
	quiet()
	run := func(prompt string) {
		t.Helper()
		press("peer-run-build-box")
		waitID("peer-run-prompt")
		press("peer-run-prompt")
		h.Type(prompt)
		h.Advance(60 * time.Millisecond)
	}
	run("Run the test suite and report flaky tests")
	shot("int_peers_run.png")
	compact("int_peers_run_80x24.png")
	press("peer-run-submit")
	waitID("peer-run-view-run_a")
	waitText("completed")
	run("Profile the build and wait for approval")
	press("peer-run-submit")
	waitID("peer-run-view-run_b")
	quiet()
	shot("int_peers.png")
	compact("int_peers_80x24.png")
	press("peer-run-view-run_b")
	waitID("peer-run-refresh")
	press("peer-run-refresh")
	waitText("Run status: running")
	press("peer-run-stop")
	waitText("canceled")
	waitID("peer-run-continue")
	press("peer-run-done")
	waitGone("peer-run-detail")
	quiet()
	press("peer-run-view-run_a")
	waitText("No flaky tests found.")
	shot("int_peers_detail.png")
	compact("int_peers_detail_80x24.png")
	press("peer-run-continue")
	waitText("Continue session sess-remote")
	press("peer-run-cancel")
	press("peer-run-view-run_a")
	waitID("peer-run-forget")
	press("peer-run-forget")
	waitID("peer-forget-confirm")
	shot("int_peers_forget.png")
	press("peer-forget-confirm-confirm")
	waitGone("peer-run-view-run_a")
	quiet()

	// Meet: lives on Conversations -> Meetings live canvas.
	press("hdr-search")
	h.Type("Meetings")
	h.Press("enter")
	waitID("meet-transcript-" + qaCall)
	shot("int_meet.png")
	press("meet-transcript-" + qaCall)
	waitText("Then we ship on Friday.")
	shot("int_meet_transcript.png")
	compact("int_meet_transcript_80x24.png")
	press("meet-tr-done")
	meet.mu.Lock()
	meet.live = true
	meet.mu.Unlock()
	press("meet-refresh")
	waitID("meet-say-text")
	press("meet-say-text")
	h.Type("Friday works for me")
	h.Advance(60 * time.Millisecond)
	shot("int_meet_say.png")
	compact("int_meet_say_80x24.png")
	press("meet-say")
	waitText("Queued to speak.")
	meet.mu.Lock()
	defer meet.mu.Unlock()
	if len(meet.said) != 1 || meet.said[0] != "Friday works for me" {
		t.Fatalf("Say got %q", meet.said)
	}
}
