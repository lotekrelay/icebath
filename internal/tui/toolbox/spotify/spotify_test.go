package spotify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

// player is a stand-in for the Web API of Spotify that keeps what it was told.
type api struct {
	sync.Mutex
	playing, shuffle, premium bool
	volume, progress          int
	repeat, device            string
	track                     int
}

func (a *api) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	a.Lock()
	defer a.Unlock()
	w.Header().Set("Content-Type", "application/json")
	send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	one := func(id, name, kind string) map[string]any {
		return map[string]any{"id": id, "name": name, "type": kind, "is_active": a.device == id, "is_restricted": false, "is_private_session": false, "volume_percent": a.volume}
	}
	both := map[string]any{"desk": one("desk", "Desk", "Computer"), "phone": one("phone", "Phone", "Smartphone")}
	query := q.URL.Query()
	if q.Method != http.MethodGet && !a.premium {
		w.WriteHeader(http.StatusForbidden)
		send(map[string]any{"error": map[string]any{"status": 403, "message": "Player command failed: Premium required", "reason": "PREMIUM_REQUIRED"}})
		return
	}
	switch q.Method + " " + q.URL.Path {
	case "GET /me/player":
		send(map[string]any{"is_playing": a.playing, "shuffle_state": a.shuffle, "repeat_state": a.repeat, "progress_ms": a.progress, "device": both[a.device],
			"context": map[string]any{"uri": "spotify:album:1", "type": "album"}, "currently_playing_type": "track",
			"item": map[string]any{"id": "t", "type": "track", "uri": "spotify:track:t", "name": fmt.Sprintf("Track %d", a.track), "duration_ms": 200000,
				"artists": []any{map[string]any{"name": "The Players"}}, "album": map[string]any{"name": "First"}}})
		return
	case "GET /me/player/devices":
		send(map[string]any{"devices": []any{both["desk"], both["phone"]}})
		return
	case "GET /tracks/x":
		send(map[string]any{"id": "x", "type": "track", "uri": "spotify:track:x", "name": "Clair de Lune", "artists": []any{}, "album": map[string]any{"id": "a", "name": "Suite", "uri": "spotify:album:a"}})
		return
	case "GET /search":
		send(map[string]any{"tracks": map[string]any{"items": []any{map[string]any{"id": "x", "type": "track", "uri": "spotify:track:x", "name": query.Get("q"), "artists": []any{}}}}})
		return
	case "PUT /me/player/play":
		a.playing = true
	case "PUT /me/player/pause":
		a.playing = false
	case "POST /me/player/next":
		a.track++
	case "POST /me/player/previous":
		a.track--
	case "PUT /me/player/volume":
		fmt.Sscan(query.Get("volume_percent"), &a.volume)
	case "PUT /me/player/seek":
		fmt.Sscan(query.Get("position_ms"), &a.progress)
	case "PUT /me/player/shuffle":
		a.shuffle = query.Get("state") == "true"
	case "PUT /me/player/repeat":
		a.repeat = query.Get("state")
	case "PUT /me/player":
		var to struct {
			IDs []string `json:"device_ids"`
		}
		if json.NewDecoder(q.Body).Decode(&to) == nil && len(to.IDs) > 0 {
			a.device = to.IDs[0]
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		send(map[string]any{"error": map[string]any{"status": 404, "message": "No such thing: " + q.URL.Path}})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) is(ok func(*api) bool) func() bool {
	return func() bool { a.Lock(); defer a.Unlock(); return ok(a) }
}

// start opens the page with the stand-in as Spotify, signed in when signed is set.
func start(t *testing.T, size style.Size, light, signed bool, a *api) *harness.Rig {
	t.Helper()
	there := httptest.NewServer(a)
	t.Cleanup(there.Close)
	return harness.Start(t, harness.Options{Places: []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{Page()}}}, Size: size, Light: light,
		Prepare: func(_ string, conn link.Conn) {
			settings := configv1connect.NewConfigServiceClient(conn)
			all, err := settings.List(context.Background(), &configv1.ListRequest{Bare: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range all.GetSettings() {
				if title := s.GetTitle(); s.GetSection() == "tools.spotify" && (title == "Web API address" || title == "Accounts address") {
					if _, err := settings.Set(context.Background(), &configv1.SetRequest{Key: s.GetKey(), Value: "'" + there.URL + "'", Consented: true}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if !signed {
				return
			}
			files, err := settings.Files(context.Background(), &configv1.FilesRequest{})
			if err != nil {
				t.Fatal(err)
			}
			scopes := "user-modify-playback-state user-read-playback-state user-read-currently-playing user-read-recently-played playlist-read-private playlist-read-collaborative playlist-modify-public playlist-modify-private user-library-read user-library-modify"
			data, _ := json.Marshal(map[string]any{"client_id": "c", "redirect_uri": "http://127.0.0.1:43827/spotify/callback", "accounts_base_url": there.URL, "scope": scopes, "granted_scope": scopes,
				"token_type": "Bearer", "access_token": "token", "refresh_token": "again", "obtained_at": time.Now(), "expires_at": time.Now().Add(time.Hour), "user_id": "ada", "display_name": "Ada"})
			at := filepath.Join(filepath.Dir(files.GetEnv()), "spotify", "auth.json")
			if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(at, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}})
}

// Without an account the page offers one sign-in and nothing else, and says what it needs first.
func TestSignIn(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			r := start(t, size, name == "wide", false, &api{})
			r.See("No Spotify account")
			if n := strings.Count(r.Text(), "Sign in"); n > 2 { // The button and the label of the fact.
				t.Fatalf("The page offers %d sign-ins.\n%s", n, r.Text())
			}
			r.Until("the button to have the keyboard", func() bool { return r.Focus() == "button Set the Client ID" })
			r.Shot("spotify-signed-out-" + name)
			r.Keys("i")
			r.See("Sign in to Spotify")
			r.See("Client ID in")
			r.Shot("spotify-signin-" + name)
			r.Keys("esc", "y")
			r.See("SPOTIFY_CLIENT_ID")
			r.Shot("spotify-client-" + name)
		})
	}
}

// Every control reaches the account, and what plays shows what the account says afterwards.
func TestPlay(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			a := &api{premium: true, playing: true, volume: 40, repeat: "off", device: "desk", progress: 30000, track: 1}
			r := start(t, size, false, true, a)
			r.See("Signed in as Ada")
			r.See("Track 1")
			r.See("The Players · First")
			if strings.Contains(r.Text(), "Sign in ") {
				t.Fatal("A sign-in is offered to someone who is signed in.")
			}
			r.Shot("spotify-playing-" + name)
			for _, step := range []struct {
				keys []string
				typed,
				see string
				ok func(*api) bool
			}{
				{[]string{"p"}, "", "Paused.", func(a *api) bool { return !a.playing }},
				{[]string{"p"}, "", "Playing. Now", func(a *api) bool { return a.playing }},
				{[]string{"n"}, "", "Skipped ahead. Now: Track 2", func(a *api) bool { return a.track == 2 }},
				{[]string{"b"}, "", "Went back. Now: Track 1", func(a *api) bool { return a.track == 1 }},
				{[]string{"+"}, "", "Volume is 50%", func(a *api) bool { return a.volume == 50 }},
				{[]string{"-"}, "", "Volume is 40%", func(a *api) bool { return a.volume == 40 }},
				{[]string{"v"}, "25", "Volume is 25%", func(a *api) bool { return a.volume == 25 }},
				{[]string{"]"}, "", "Sought to 0:45", func(a *api) bool { return a.progress == 45000 }},
				{[]string{"["}, "", "Sought to 0:30", func(a *api) bool { return a.progress == 30000 }},
				{[]string{"g"}, "2:00", "Sought to 2:00", func(a *api) bool { return a.progress == 120000 }},
				{[]string{"s"}, "", "Shuffle is on.", func(a *api) bool { return a.shuffle }},
				{[]string{"r"}, "", "Repeating the album", func(a *api) bool { return a.repeat == "context" }},
				{[]string{"r"}, "", "Repeating the track.", func(a *api) bool { return a.repeat == "track" }},
				{[]string{"o"}, "Clair de Lune", "Clair de Lune", func(a *api) bool { return a.playing }},
			} {
				r.Keys(step.keys...)
				if step.typed != "" {
					r.Until("the form to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
					r.Type(step.typed)
					r.Keys("enter")
				}
				r.Until("the account to do "+step.keys[0], a.is(step.ok))
				r.See(step.see)
				r.Until("the page to take the next key", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
			}
			r.Keys("/")
			r.Type("Phone")
			r.Keys("enter")
			r.Until("the devices to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
			if size == harness.Small {
				r.Keys("enter")
			}
			r.Keys("h")
			r.Until("the phone to play", a.is(func(a *api) bool { return a.device == "phone" }))
			r.Shot("spotify-phone-" + name)
			r.Keys("shift+o")
			r.See("Sign out of Spotify?")
			r.Keys("left", "enter")
			r.See("No Spotify account")
		})
	}
}

// What Spotify refuses shows as a failure in the server's words.
func TestRefused(t *testing.T) {
	a := &api{playing: true, volume: 40, repeat: "off", device: "desk", track: 1}
	r := start(t, harness.Small, true, true, a)
	r.See("Track 1")
	r.Keys("p")
	r.See("Premium")
	if !a.is(func(a *api) bool { return a.playing })() {
		t.Fatal("It paused.")
	}
	r.Shot("spotify-refused-small-light")
}
