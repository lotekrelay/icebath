package tui_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// TestQAChatApps drives the Chat apps and Bots sections against an isolated server, with ntfy pointed at a local stand-in.
func TestQAChatApps(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	var up atomic.Bool
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/json") {
			fmt.Fprintln(w, `{"id":"open1","time":1,"event":"open","topic":"qa-topic"}`)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		fmt.Fprintf(w, `{"id":"m%d","time":%d,"event":"message","topic":"qa-topic"}`, time.Now().UnixNano(), time.Now().Unix())
	}))
	defer ntfy.CloseClientConnections()

	// The cached catalog offers an installed extension that is off and one whose repository cannot be reached.
	// Seeding the default address also keeps the server from fetching it.
	const catalogURL = "https://icebath.app/api/extension-catalog.json"
	entry := `{"name":%q,"title":%q,"description":%q,"category":"platform","tier":"verified","repo":"https://127.0.0.1:1/x.git","commit":"0123456789012345678901234567890123456789","needs":["QA_TOKEN"],"docs":"https://example.com/docs"}`
	catalog := fmt.Sprintf(`{"entries":[`+entry+","+entry+`],"removed":[]}`,
		"qa-installed", "QA Installed", "An extension that is already installed. It sends nothing anywhere.",
		"qa-remote", "QA Remote", "Chats from a remote service. Messages pass through its servers.")
	dir := t.TempDir()
	sum := sha256.Sum256([]byte(catalogURL))
	cached := filepath.Join(dir, "profiles", "default", "cache", "extensions", "catalogs", hex.EncodeToString(sum[:8])+".json")
	if err := os.MkdirAll(filepath.Dir(cached), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cached, []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "profiles", "default", "extensions", "qa-installed")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "extension.yaml"), []byte("name: qa-installed\ntitle: QA Installed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	svcs := runtime.Services()
	if _, err := svcs.Config.Put(ctx, &configv1.PutRequest{Key: "gateway.ntfy.server_url", Value: ntfy.URL}); err != nil {
		t.Fatalf("set ntfy server: %v", err)
	}
	made, err := svcs.Sessions.Create(ctx, &sessionsv1.CreateRequest{Title: "deploy notes", Directory: t.TempDir()})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	h := utility.Render(t, tui.Root(runtime), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 44},
			Theme: theme.Dark,
			Capabilities: &app.Capabilities{
				ColorProfile:  app.ProfileTrueColor,
				KittyGraphics: false,
				RoundedCaps:   false,
				MouseSGR:      true,
				UnicodeCore:   true,
			},
		},
	})
	h.Advance(250 * time.Millisecond)

	has := func(id string) bool { return len(h.Find(utility.Query{ID: id})) > 0 }
	hasText := func(s string) bool { return len(h.Find(utility.Query{Text: s})) > 0 }
	waitFor := func(what string, limit time.Duration, cond func() bool) {
		t.Helper()
		h.WaitFor(cond, limit)
		if !cond() {
			savePNG(t, h, qaDir, "chatapps_failure.png")
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	click := func(id string) {
		t.Helper()
		waitFor(id, 5*time.Second, func() bool { return has(id) })
		h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
		h.Advance(40 * time.Millisecond)
		if h.Get(utility.Query{ID: id}).Layout().Visible.Empty() {
			h.Act(func() { h.Get(utility.Query{ID: id}).ScrollIntoView(style.Center) })
		}
		clickID(t, h, id)
	}
	shot := func(name string) {
		t.Helper()
		h.Advance(120 * time.Millisecond)
		savePNG(t, h, qaDir, name)
	}
	open := func(view string) {
		t.Helper()
		click("hdr-search")
		h.Type(view)
		h.Press("enter")
		h.Advance(100 * time.Millisecond)
	}
	setupOf := func(name string) *setupv1.ChatApp {
		resp, err := svcs.ChatApps.List(ctx, &setupv1.ChatAppsRequest{})
		if err != nil {
			t.Fatalf("ChatApps.List: %v", err)
		}
		for _, a := range resp.GetApps() {
			if a.GetName() == name {
				return a
			}
		}
		t.Fatalf("no chat app %s", name)
		return nil
	}

	open("Chat apps")
	waitFor("chat apps", 10*time.Second, func() bool { return has("gw-setup-slack") && has("gw-setup-ntfy") })
	shot("chatapps_01_list_dark.png")

	// Setup material: steps, options and files, commands, required settings.
	click("gw-setup-slack")
	waitFor("slack steps", 10*time.Second, func() bool { return has("gw-setup-tab-files") && has("gw-setup-tab-commands") })
	shot("chatapps_02_setup_steps_dark.png")
	click("gw-setup-tab-options")
	click("gw-setup-opt-name")
	h.Type("-qa")
	click("gw-setup-apply")
	h.Advance(200 * time.Millisecond)
	shot("chatapps_03_setup_options_dark.png")
	click("gw-setup-tab-files")
	waitFor("applied name", 10*time.Second, func() bool { return hasText("icebath-qa") })
	waitFor("slack files", 5*time.Second, func() bool { return has("gw-setup-save-files") })
	click("gw-setup-save-files")
	waitFor("saved file path", 10*time.Second, func() bool { return hasText("Saved to ") })
	shot("chatapps_04_setup_saved_dark.png")
	click("gw-setup-tab-commands")
	shot("chatapps_05_setup_commands_dark.png")
	click("gw-setup-tab-settings")
	shot("chatapps_06_setup_required_dark.png")
	click("gw-setup-close")

	// ntfy: filling in the topic makes it ready, and the server connects it at once.
	click("gw-setup-ntfy")
	waitFor("ntfy topic field", 10*time.Second, func() bool { return has("gw-setup-val-gateway.ntfy.topic") })
	click("gw-setup-val-gateway.ntfy.topic")
	h.Type("qa-topic")
	click("gw-setup-save")
	waitFor("ntfy ready", 10*time.Second, func() bool { return hasText("All required settings are filled in") })
	if got := setupOf("ntfy"); !got.GetReady() {
		t.Fatalf("ntfy is not ready after the save: %s", got.GetMissing())
	}
	shot("chatapps_07_setup_ready_dark.png")
	click("gw-setup-close")

	// The stand-in answers 500, so the connection fails and its retries can be paused.
	waitFor("failed connection", 20*time.Second, func() bool { return has("gw-pause-ntfy") })
	h.Get(utility.Query{ID: "chatapps-refresh"}).ScrollIntoView(style.Center)
	shot("chatapps_08_failed_dark.png")
	click("gw-pause-ntfy")
	waitFor("paused retries", 10*time.Second, func() bool { return has("gw-resume-ntfy") && hasText("retries paused") })
	shot("chatapps_09_paused_dark.png")
	up.Store(true)
	click("gw-resume-ntfy")
	waitFor("connection", 60*time.Second, func() bool { return has("gw-chats-ntfy") })
	h.Advance(6 * time.Second)
	shot("chatapps_10_connected_dark.png")

	waitFor("notices", 10*time.Second, func() bool { return hasText("Needs attention") })
	h.Get(utility.Query{ID: "chatapps-refresh"}).ScrollIntoView(style.Center)
	shot("chatapps_10b_notices_dark.png")

	// Catalog: a refused install says why, and an installed extension is turned on.
	click("gw-install-qa-remote")
	waitFor("install confirm", 3*time.Second, func() bool { return has("gw-install-confirm") })
	shot("chatapps_10c_install_dark.png")
	click("gw-install-confirm-confirm")
	waitFor("refused install", 60*time.Second, func() bool { return hasText("Could not install QA Remote") })
	shot("chatapps_10d_refused_dark.png")
	h.Advance(8 * time.Second)
	click("gw-install-qa-installed")
	click("gw-install-confirm-confirm")
	waitFor("installed app to leave the catalog", 20*time.Second, func() bool { return !has("gw-install-qa-installed") })
	h.Advance(8 * time.Second)

	if _, err := svcs.Config.Put(ctx, &configv1.PutRequest{Key: "gateway.ntfy.home_channel", Value: "qa-topic"}); err != nil {
		t.Fatalf("set home chat: %v", err)
	}
	waitFor("notice to clear", 10*time.Second, func() bool { return !hasText("ntfy has no home chat") })
	h.Advance(200 * time.Millisecond)

	// Chats: mute for an hour from the menu, then unmute.
	click("gw-chats-ntfy")
	waitFor("chat list", 10*time.Second, func() bool { return has("gw-chat-mute-0") })
	shot("chatapps_11_chats_dark.png")
	click("gw-chat-mute-0-more")
	waitFor("mute menu", 3*time.Second, func() bool { return hasText("For 1 hour") })
	h.Press("enter")
	waitFor("muted chat", 10*time.Second, func() bool { return has("gw-chat-unmute-0") && hasText("muted until") })
	shot("chatapps_12_muted_dark.png")
	click("gw-chat-unmute-0")
	waitFor("unmuted chat", 10*time.Second, func() bool { return has("gw-chat-mute-0") })
	click("gw-chats-done")

	// Move a session to the home chat.
	click("gw-chats-ntfy-more")
	waitFor("app menu", 3*time.Second, func() bool { return hasText("Move session here") })
	shot("chatapps_13_menu_dark.png")
	h.Press("enter")
	waitFor("move dialog", 10*time.Second, func() bool { return has("gw-move-submit") && hasText("deploy notes") })
	shot("chatapps_14_move_dark.png")
	click("gw-move-submit")
	waitFor("pending move", 10*time.Second, func() bool { return has("gw-move-cancel") })
	shot("chatapps_15_moving_dark.png")
	click("gw-move-cancel")
	waitFor("canceled move", 10*time.Second, func() bool {
		got, err := svcs.Gateway.HandoffState(ctx, &gatewayv1.HandoffStateRequest{Session: made.GetSession().GetId()})
		return err == nil && got.GetState() == gatewayv1.HandoffStatus_HANDOFF_STATUS_FAILED
	})
	waitFor("move button", 10*time.Second, func() bool { return has("gw-move-submit") })
	shot("chatapps_15b_canceled_dark.png")
	click("gw-move-submit")
	waitFor("move to end", 40*time.Second, func() bool { return hasText("Session moved to") })
	shot("chatapps_16_moved_dark.png")
	click("gw-move-close")

	// Bots.
	open("Bots")
	click("bot-add-open")
	click("bot-add-submit")
	waitFor("bot roster", 10*time.Second, func() bool { return has("bot-open-icebath") })
	shot("bots_01_list_dark.png")
	click("bot-open-icebath")
	waitFor("bot dialog", 10*time.Second, func() bool { return has("bot-dlg-input") })
	shot("bots_02_empty_dark.png")
	click("bot-dlg-input")
	h.Type("Summarize the deploy notes")
	h.Press("enter")
	waitFor("sent message", 15*time.Second, func() bool { return hasText("Summarize the deploy notes") && hasText("→ @icebath") })
	shot("bots_03_sent_dark.png")
	msgs, err := svcs.Bots.Messages(ctx, &botsv1.MessagesRequest{Bot: "icebath"})
	if err != nil || len(msgs.GetMessages()) == 0 {
		t.Fatalf("Messages: %v %v", msgs, err)
	}
	id := msgs.GetMessages()[0].GetId()
	// Without a model the message ends undelivered.
	waitFor("undelivered message", 30*time.Second, func() bool { return has("bot-resend-" + id) })
	click("bot-dlg-failed")
	waitFor("undelivered filter", 10*time.Second, func() bool { return has("bot-resend-" + id) })
	shot("bots_04_undelivered_dark.png")
	clickID(t, h, "bot-view-"+id)
	waitFor("message dialog", 10*time.Second, func() bool { return has("bot-message-dialog") && hasText("Reason") })
	shot("bots_05_message_dark.png")
	click("bot-message-done")
	clickID(t, h, "bot-resend-"+id)
	waitFor("resent message", 15*time.Second, func() bool {
		now, err := svcs.Bots.Messages(ctx, &botsv1.MessagesRequest{Bot: "icebath"})
		return err == nil && len(now.GetMessages()) == 2
	})

	// Older messages load past the newest 20.
	for i := range 20 {
		if _, err := svcs.Bots.Send(ctx, &botsv1.SendRequest{Bot: "icebath", Text: fmt.Sprintf("Check %d", i)}); err != nil {
			t.Fatalf("Send: %v", err)
		}
	}
	click("bot-dlg-all")
	waitFor("newer messages settled", 25*time.Second, func() bool {
		if !hasText("Check 19") || !hasText("Check 0") {
			return false
		}
		now, err := svcs.Bots.Messages(ctx, &botsv1.MessagesRequest{Bot: "icebath", Limit: 20})
		if err != nil || len(now.GetMessages()) < 20 {
			return false
		}
		for _, m := range now.GetMessages() {
			if m.GetEnded() == nil {
				return false
			}
		}
		return !hasText("queued") && !hasText("running") && !hasText("sending")
	})
	h.Advance(6 * time.Second)
	click("bot-dlg-older")
	waitFor("oldest message", 15*time.Second, func() bool { return has("bot-view-" + id) })

	// 80x24 captures.
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(12 * time.Second)
	shot("bots_06_dialog_80x24.png")
	click("bot-dialog-close")
	shot("bots_07_list_80x24.png")
	open("Chat apps")
	waitFor("chat apps", 10*time.Second, func() bool { return has("gw-chats-ntfy") })
	shot("chatapps_17_list_80x24.png")
	click("gw-chats-ntfy")
	waitFor("chat list", 10*time.Second, func() bool { return has("gw-chat-mute-0") })
	shot("chatapps_18_chats_80x24.png")
	click("gw-chats-done")
	h.Resize(style.Size{W: 144, H: 44})

	// Open chat, then start a new session.
	open("Bots")
	waitFor("bots section loaded", 10*time.Second, func() bool {
		return has("bot-open-icebath") && !hasText("Loading chat apps...") && !hasText("Loading bot roster...")
	})
	click("bot-open-icebath")
	waitFor("bot dialog", 10*time.Second, func() bool { return has("bot-dlg-chat") })
	click("bot-dlg-chat")
	waitFor("bot session", 15*time.Second, func() bool { return runtime.ActiveSessionID() != "" })
	waitFor("chat view", 5*time.Second, func() bool { return !has("ws-conn-chatapps") })
	session := runtime.ActiveSessionID()
	shot("bots_08_chat_dark.png")
	h.Advance(6 * time.Second)
	open("Bots")
	waitFor("bots section loaded", 10*time.Second, func() bool {
		return has("bot-open-icebath") && !hasText("Loading chat apps...") && !hasText("Loading bot roster...")
	})
	click("bot-open-icebath")
	waitFor("new session button", 10*time.Second, func() bool { return has("bot-dlg-fresh") })
	click("bot-dlg-fresh")
	waitFor("new session confirm", 3*time.Second, func() bool { return has("bot-fresh-confirm-confirm") })
	shot("bots_09_fresh_dark.png")
	click("bot-fresh-confirm-confirm")
	waitFor("archived session", 10*time.Second, func() bool {
		got, err := svcs.Sessions.Get(ctx, &sessionsv1.GetRequest{Id: session})
		return err == nil && got.GetSession().GetArchived()
	})
	// Let the session follower finish its refresh before the runtime closes.
	time.Sleep(time.Second)
}
