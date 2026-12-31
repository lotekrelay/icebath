package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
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
	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1/generatev1connect"
	googlemeetv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1/googlemeetv1connect"
	teamspipelinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1/teamspipelinev1connect"
	webv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1/webv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// outsideKeep writes a file a feature of the server keeps in the profile's folder, as an earlier run would have left it.
func outsideKeep(r *rig, path string, value any) {
	r.t.Helper()
	data, ok := value.(string)
	if !ok {
		text, err := json.Marshal(value)
		if err != nil {
			r.t.Fatal(err)
		}
		data = string(text)
	}
	path = filepath.Join(r.Dir, "profiles", "default", path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func outsideSet(r *rig, pairs ...string) {
	r.t.Helper()
	var values []*configv1.KeyValue
	for i := 0; i < len(pairs); i += 2 {
		values = append(values, &configv1.KeyValue{Key: pairs[i], Value: pairs[i+1]})
	}
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).SetAll, &configv1.SetAllRequest{Values: values, Consented: true})
}

// TestToolboxWebSearch has one service search and another one read pages, and gives the choice back to icebath.
func TestToolboxWebSearch(t *testing.T) {
	r := open(t, options{Path: "web"})
	r.Press("Escape")
	client := webv1connect.NewWebServiceClient(r.Conn)
	list := func() *webv1.ListResponse { return ask(r, client.List, &webv1.ListRequest{}) }
	r.Until("the services", `shownAll('.srv').length === `+outsideCount(len(list().GetBackends()))+` && `+outsideReady)
	r.See(list().GetServing())
	r.Shot("web-services")
	var searches, reads, keyed *webv1.Backend
	for _, b := range list().GetBackends() {
		if b.GetSearch() && b.GetUsable() && searches == nil && !b.GetSearching() {
			searches = b
		}
		if b.GetExtract() && reads == nil && !b.GetReading() && (searches == nil || searches.GetName() != b.GetName()) {
			reads = b
		}
		if keyed == nil && !b.GetReady() {
			for _, p := range b.GetPlans() {
				if p.GetNeeds() == webv1.Needs_NEEDS_API_KEY && !b.GetFree() {
					keyed = b
				}
			}
		}
	}
	if searches == nil || reads == nil || keyed == nil {
		t.Fatalf("The server lists no fitting services: %v, %v, %v", searches, reads, keyed)
	}
	open := func(b *webv1.Backend) {
		t.Helper()
		r.Visit("web/" + b.GetName())
		r.Until("the service", `shown('.dh h2')?.innerText === `+quoted(b.GetTitle()))
	}
	open(searches)
	r.Press("u")
	r.Eventually("the search", func() bool {
		return list().GetSearchBackend() == searches.GetName() && list().GetExtractBackend() != searches.GetName()
	})
	open(reads)
	r.Press("r")
	r.Eventually("the reading", func() bool {
		return list().GetExtractBackend() == reads.GetName() && list().GetSearchBackend() == searches.GetName()
	})
	r.See(list().GetServing())
	r.Shot("web-apart")
	open(keyed)
	r.Until("what is missing", `shown('.o-plan .note')?.innerText.includes('Needs an API key') && shown('.d .fields .set')`)
	r.Shot("web-needs-key")
	r.Reach("Let icebath choose")
	r.Press("Enter")
	r.Eventually("no choice", func() bool {
		return list().GetBackend() == "auto" && list().GetSearchBackend() == "" && list().GetExtractBackend() == ""
	})
	outsidePassword(t, r, "web").See(list().GetServing())
}

// outsidePictures is a stand-in for an image service on loopback, which speaks the OpenAI images API. What it draws has as many figures side by
// side as the prompt asks for, on one flat color, and a prompt with the word forbidden is refused.
type outsidePictures struct {
	URL    string
	mu     sync.Mutex
	asked  []string
	broken bool
}

func newOutsidePictures(t *testing.T) *outsidePictures {
	s := &outsidePictures{}
	server := httptest.NewServer(http.HandlerFunc(s.answer))
	t.Cleanup(server.Close)
	s.URL = server.URL + "/v1"
	return s
}

func (s *outsidePictures) answer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		fmt.Fprint(w, `{"object":"list","data":[{"id":"gpt-image-1","object":"model","owned_by":"test"}]}`)
		return
	}
	prompt := ""
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(64 << 20); err == nil {
			prompt = r.FormValue("prompt")
		}
	} else {
		var body struct{ Prompt string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt = body.Prompt
	}
	s.mu.Lock()
	s.asked = append(s.asked, prompt)
	broken := s.broken
	s.mu.Unlock()
	if broken || strings.Contains(prompt, "forbidden") {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"message":"The stand-in refuses to draw this.","type":"invalid_request_error","code":"refused"}}`)
		return
	}
	figures := 1
	_, _ = fmt.Sscanf(outsideAfter(prompt, "horizontal strip of "), "%d", &figures)
	fmt.Fprintf(w, `{"created":1,"data":[{"b64_json":%q}]}`, base64.StdEncoding.EncodeToString(outsideFigures(figures)))
}

func outsideAfter(text, mark string) string { _, rest, _ := strings.Cut(text, mark); return rest }

// outsideFigures draws figures on the flat color a hatch cuts away.
func outsideFigures(n int) []byte {
	w, h := 1024, 1024
	if n > 1 {
		w = 1536
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{255, 0, 255, 255}), image.Point{}, draw.Src)
	each := w / n
	for i := range n {
		cx, cy, rx, ry := i*each+each/2, h/2, each*30/100, h*28/100
		if n > 1 {
			ry = min(ry, rx*3/2)
		}
		for y := cy - ry; y <= cy+ry; y++ {
			for x := cx - rx; x <= cx+rx; x++ {
				dx, dy := float64(x-cx)/float64(rx), float64(y-cy)/float64(ry)
				if dx*dx+dy*dy > 1 {
					continue
				}
				c := color.NRGBA{70, 140, 200, 255}
				if dy < -0.2 && dy > -0.5 && (dx > 0.2 && dx < 0.45 || dx < -0.2 && dx > -0.45) {
					c = color.NRGBA{20, 24, 30, 255}
				}
				img.SetNRGBA(x, y, c)
			}
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return out.Bytes()
}

// connect makes the stand-in the image service of the server.
func (s *outsidePictures) connect(r *rig) {
	r.t.Helper()
	providers := providerv1connect.NewProviderServiceClient(r.Conn)
	ask(r, providers.Connect, &providerv1.ConnectRequest{Spec: "openai", BaseUrl: s.URL, Fields: map[string]string{"api_key": "sk-test-0123456789abcdefghijklmnop"}})
	ask(r, generatev1connect.NewGenerateServiceClient(r.Conn).Choose, &generatev1.ChooseRequest{Kind: generatev1.Kind_KIND_IMAGE, Service: "openai"})
}

// TestToolboxImages chooses a service and a model, draws a picture with a stand-in on loopback, shows a refusal as one, and shows what the agent
// drew in a conversation.
func TestToolboxImages(t *testing.T) {
	pictures, m := newOutsidePictures(t), newModel(t)
	m.On("draw me", say{Tool: "image_generate", Args: map[string]any{"prompt": "a lighthouse in the ice"}}, say{Text: "Here it is."})
	r := open(t, options{Path: "images", Prepare: func(r *rig) { m.Connect(t, r.Conn); pictures.connect(r) }})
	r.Press("Escape")
	client := generatev1connect.NewGenerateServiceClient(r.Conn)
	list := func(kind generatev1.Kind) *generatev1.ListResponse {
		return ask(r, client.List, &generatev1.ListRequest{Kind: kind})
	}
	r.Until("the services", `shownAll('.srv').length === `+outsideCount(len(list(generatev1.Kind_KIND_IMAGE).GetServices()))+` && `+outsideReady)
	r.Visit("images/openai")
	r.Until("the models", `shown('.d .grid tbody tr[data-row]') && `+outsideReady)
	r.Reach("Use it")
	r.Press("Enter")
	r.Eventually("the model", func() bool { return value(r, "image_gen.openai.model") == "gpt-image-1" })
	r.Until("the model in use", `shownAll('.d .grid tbody .st').some(s => s.innerText === 'in use')`)
	r.Shot("images-services")
	r.Visit("images?tab=draw")
	r.Until("the form", `shown('.form textarea') && `+outsideReady)
	r.Reach("What to draw")
	r.Type("a small boat")
	r.Reach("Square")
	r.Press("ArrowRight", "Enter")
	r.Until("the wide shape", `shownAll('.seg [aria-checked=true]').some(b => b.innerText === 'Wide')`)
	r.Reach("Draw it")
	r.Press("Enter")
	r.Within(time.Minute, "the picture", `shown('.o-drawn img')?.naturalWidth > 100 && shown('.o-drawn img').src.startsWith('blob:')`)
	r.Shot("images-drawn")
	r.Reach("What to draw")
	r.Clear()
	r.Type("something forbidden")
	r.Reach("Draw it")
	r.Press("Enter")
	r.Within(time.Minute, "the refusal", `shown('.outcome.bad')?.innerText.includes('refuses to draw this') && shownAll('.o-drawn img').length === 1`)
	r.Shot("images-refused")

	r.Visit("images?tab=made")
	r.See("The agent has made nothing yet")
	r.Shot("images-gallery-empty")
	session := begin(r, "Please draw me something.")
	defer watch(r, session)()
	for end := time.Now().Add(time.Minute); len(m.Told()) == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("The agent drew nothing. It was asked %q.", m.Asked())
		}
	}
	made := ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Page, &sessionsv1.PageRequest{Id: session})
	for _, message := range made.GetMessages() {
		if message.GetToolName() != "" {
			t.Logf("The conversation has the result %d of %s with the files %v", message.GetId(), message.GetToolName(), message.GetResult().GetSaved())
		}
	}
	t.Logf("The search finds %v", ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Search, &sessionsv1.SearchRequest{Query: "image_generate OR video_generate", Roles: []string{"tool"}, Sort: "newest", Limit: 24}))
	t.Logf("The search with the name of the role finds %v", ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Search, &sessionsv1.SearchRequest{Query: "image_generate", Sort: "newest", Limit: 24}))
	// It shows by itself once the conversation is done.
	r.Within(time.Minute, "the picture of the agent", `shown('.o-made .o-frame img')?.naturalWidth > 100`)
	r.See("a lighthouse in the ice")
	r.Shot("images-gallery")
	r.Reach("Generate image")
	r.Press("Enter")
	r.Within(30*time.Second, "the whole picture", `document.querySelector('[role=dialog] .o-whole img')?.naturalWidth > 1000`)
	r.Shot("images-whole")
	r.Press("Escape")

	r.Visit("images?tab=videos")
	r.Until("the video services", `shown('.sw') && `+outsideReady)
	on := list(generatev1.Kind_KIND_VIDEO).GetOn()
	r.Reach("The agent may make videos")
	r.Press("Space")
	r.Eventually("the switch", func() bool { return list(generatev1.Kind_KIND_VIDEO).GetOn() != on })
	r.Shot("images-videos")
	outsidePassword(t, r, "images?tab=draw").See("What to draw")
}

// TestToolboxMeetings shows a kept call with its transcript and its summary, joins one up to where the isolated computer stops, and shows the
// Teams pipeline with a meeting, never as well while something is missing.
func TestToolboxMeetings(t *testing.T) {
	began := time.Date(2026, 3, 4, 15, 0, 0, 0, time.UTC)
	hostile := `<img src=x onerror="document.title='owned'">`
	id := "abc-defg-hij-20260304T150000"
	r := open(t, options{Path: "meetings", Prepare: func(r *rig) {
		outsideKeep(r, "meet/calls/"+id+"/status.json", map[string]any{"id": id, "url": "https://meet.google.com/abc-defg-hij", "mode": "transcribe", "name": "icebath", "summary": true, "asked": began, "state": "left",
			"joined": began.Add(time.Minute), "ended": began.Add(31 * time.Minute), "lines": 3, "reason": "ended", "summary_said": "Delivered to notice."})
		outsideKeep(r, "meet/calls/"+id+"/transcript.txt", "Ana: Shall we ship on Friday?\nBen: Yes, after the review.\nAna: "+hostile+"\n")
		outsideKeep(r, "teams_pipeline/state.json", map[string]any{"jobs": map[string]any{
			"job-1": map[string]any{"id": "job-1", "event": "e1", "status": "completed", "tries": 1, "created": began, "updated": began.Add(time.Hour), "strategy": "transcript_first", "delivered": map[string]string{"teams:general": "Posted."},
				"meeting": map[string]any{"id": "m-1", "subject": "Weekly plan", "start": began, "end": began.Add(time.Hour)}, "summary": map[string]any{"title": "Weekly plan", "start": began, "end": began.Add(time.Hour), "participants": []string{"Ana", "Ben"}, "summary": "The release goes out on Friday. " + hostile, "action_items": []string{"Ben writes the notes"}}},
			"job-2": map[string]any{"id": "job-2", "event": "e2", "status": "failed", "tries": 3, "created": began, "updated": began.Add(2 * time.Hour), "error": "The transcript was not there after three tries.", "meeting": map[string]any{"id": "m-2", "subject": "Design review"}},
		}, "sinks": map[string]any{}})
	}})
	r.Press("Escape")
	r.Allow("MeetService/Join")
	meet := googlemeetv1connect.NewMeetServiceClient(r.Conn)
	r.Until("the bot", `shown('.dh h2')?.innerText === 'The bot' && `+outsideReady)
	r.Shot("meetings-bot")
	r.Reach("The bot")
	r.Press("ArrowDown")
	r.Until("the transcript", `shown('.o-transcript')?.innerText.includes('Yes, after the review.')`)
	if lines := ask(r, meet.Transcript, &googlemeetv1.TranscriptRequest{Id: id}).GetLines(); len(lines) != 3 {
		t.Fatalf("The server has the lines %q.", lines)
	}
	r.See("Delivered to notice.")
	r.See(hostile)
	r.Shot("meetings-call")
	r.Press("j")
	r.Until("the form", `document.activeElement.matches('[role=dialog] input')`)
	r.Type("https://example.com/call")
	r.Press("Enter")
	r.Until("the refusal on the address", `document.querySelector('[role=dialog] .f .e')?.innerText.length > 5`)
	r.Shot("meetings-join-refused")
	r.Clear()
	r.Type("https://meet.google.com/xyz-abcd-efg")
	r.Press("Enter")
	r.Within(time.Minute, "the call", `shownAll('.srv').some(s => s.innerText.includes('xyz-abcd-efg')) || document.querySelector('[role=dialog] .outcome.bad')`)
	// Google Meet is out of reach, so the call that began ends by itself, or is left here.
	r.Eventually("the call at the server", func() bool {
		return strings.Contains(ask(r, meet.Status, &googlemeetv1.NodeRequest{}).GetCall().GetUrl(), "xyz-abcd-efg")
	})
	r.Until("the new call", `shownAll('.srv').find(s => s.innerText.includes('xyz-abcd-efg'))?.click() ?? true`)
	r.Shot("meetings-joining")
	if ask(r, meet.Status, &googlemeetv1.NodeRequest{}).GetCall().GetState() != "left" {
		r.Press("l")
	}
	r.Within(90*time.Second, "the end of the call", `['over', 'failed'].includes(shown('.dh .st')?.innerText)`)
	r.Shot("meetings-left")

	teams := teamspipelinev1connect.NewTeamsPipelineServiceClient(r.Conn)
	r.Visit("meetings?tab=teams")
	r.Until("the pipeline", `shown('.dh h2')?.innerText === 'The pipeline' && shownAll('.srv').length === 3`)
	standing := ask(r, teams.Status, &teamspipelinev1.ProfileRequest{}).GetStanding()
	r.See(standing.GetMissing())
	if r.Has(".page:not([hidden]) .dh .st.ok") || r.Has(".page:not([hidden]) .set-h .st.ok") {
		t.Error("The pipeline looks well while something is missing.")
	}
	r.Shot("meetings-teams")
	r.Visit("meetings/job-1?tab=teams")
	r.Until("the summary", `shown('.written')?.innerText.includes('The release goes out on Friday.')`)
	r.See("Ana, Ben")
	r.See("teams:general: Posted.")
	r.Shot("meetings-teams-summary")
	// The run is refused, and the switch asks first by refusing the first save.
	r.Allow("TeamsPipelineService/Run", "ConfigService/SetAll")
	r.Press("r")
	r.Within(time.Minute, "the refusal", `shown('.d .outcome.bad')`)
	r.Shot("meetings-teams-refused")
	r.Visit("meetings/pipeline?tab=teams")
	r.Reach("Summarize Teams meetings")
	r.Press("Space")
	// The server says what it means, and nothing changes after a no.
	asks := `document.querySelector('[role=dialog]')?.innerText.includes('Transcripts of your Teams meetings are then sent to a model.')`
	r.Until("the question of the server", asks)
	r.Shot("meetings-teams-question")
	r.Reach("Cancel")
	r.Press("Enter")
	r.Until("the question to go", `!document.querySelector('[role=dialog]')`)
	r.Until("the switch as it was", `shown('.dh .sw').getAttribute('aria-checked') === 'false' && !shown('.d .outcome')`)
	if ask(r, teams.Status, &teamspipelinev1.ProfileRequest{}).GetStanding().GetEnabled() {
		t.Error("A no turned the summaries on.")
	}
	r.Reach("Summarize Teams meetings")
	r.Press("Space")
	r.Until("the question again", asks)
	r.Reach("Go on")
	r.Press("Enter")
	r.Eventually("the switch", func() bool {
		return ask(r, teams.Status, &teamspipelinev1.ProfileRequest{}).GetStanding().GetEnabled() != standing.GetEnabled()
	})
	r.Until("what it means", `shown('.d .outcome')?.innerText.includes('Teams meetings are summarized from here on.')`)
	if r.Has(".page:not([hidden]) .dh .st.ok") {
		t.Error("The pipeline looks well while something is missing.")
	}
	var title string
	r.Eval(`document.title`, &title)
	if title == "owned" || r.Has(".page:not([hidden]) .o-transcript img, .page:not([hidden]) .written img[src=x]") {
		t.Error("A text from outside ran in the page.")
	}
	outsidePassword(t, r, "meetings").See("The bot")
}

// TestToolboxSpotify shows the way to sign in, and then a player on a stand-in for Spotify, controlled from here.
func TestToolboxSpotify(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	playing := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodGet {
			asked = append(asked, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
			playing = playing != strings.HasSuffix(r.URL.Path, "pause")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		phone := map[string]any{"id": "d1", "name": "Kitchen", "type": "Speaker", "is_active": true, "volume_percent": 40}
		if strings.HasSuffix(r.URL.Path, "/devices") {
			_ = json.NewEncoder(w).Encode(map[string]any{"devices": []any{phone, map[string]any{"id": "d2", "name": "Desk", "type": "Computer", "volume_percent": 80}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"is_playing": playing, "progress_ms": 61000, "repeat_state": "off", "shuffle_state": false, "device": phone,
			"item": map[string]any{"type": "track", "name": "Cold Water", "uri": "spotify:track:1", "duration_ms": 200000, "artists": []any{map[string]any{"name": "The Stand-ins"}}, "album": map[string]any{"name": "Ice"}}})
	}))
	t.Cleanup(server.Close)
	r := open(t, options{Path: "spotify"})
	r.Press("Escape")
	r.See("Sign in to see what plays")
	r.Until("the account", outsideReady)
	r.Shot("spotify-signed-out")
	outsideSet(r, "tools.spotify.api_base_url", quoted(server.URL))
	outsideKeep(r, "spotify/auth.json", map[string]any{"client_id": "client-a", "accounts_base_url": server.URL, "access_token": "access-a", "refresh_token": "refresh-a", "token_type": "Bearer", "scope": "user-read-playback-state user-modify-playback-state",
		"granted_scope": "user-read-playback-state user-modify-playback-state", "obtained_at": time.Now(), "expires_at": time.Now().Add(time.Hour), "user_id": "sam", "display_name": "Sam"})
	r.Visit("web")
	r.Eval(`location.reload()`, nil)
	r.Until("the window", `document.querySelector('.app .page:not([hidden])')`)
	r.Visit("spotify")
	r.Within(30*time.Second, "the player", `shown('.o-song h2')?.innerText === 'Cold Water' && shownAll('.grid tbody tr[data-row]').length === 2`)
	r.Shot("spotify-player")
	did := func(what string) {
		t.Helper()
		r.Eventually(what, func() bool { mu.Lock(); defer mu.Unlock(); return strings.Contains(strings.Join(asked, "\n"), what) })
	}
	r.Press("]")
	did("POST /me/player/next")
	r.Reach("Volume in percent")
	r.Type("55")
	r.Press("Enter")
	did("volume_percent=55")
	r.Reach("Play here")
	r.Press("Enter")
	did("PUT /me/player?")
	time.Sleep(6 * time.Second) // The player and the devices are read again meanwhile.
	if now := r.Focused(); now != "Play here" {
		t.Errorf("The focus went from the button to %q while the list was read again.", now)
	}
	r.Reach("Pause")
	r.Press("Enter")
	did("PUT /me/player/pause")
	r.Until("the pause", `shown('.o-song .st').innerText === 'paused'`)
	outsidePassword(t, r, "spotify").See("Cold Water")
}
