package web

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1/generatev1connect"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1/petv1connect"
)

// outsideSheet draws a sprite sheet of nine rows with four frames each.
func outsideSheet(c color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 8*192, 9*208))
	for row := range 9 {
		for col := range 4 {
			for y := 60 - col*6; y < 180-col*6; y++ {
				for x := 50; x < 142; x++ {
					img.SetNRGBA(col*192+x, row*208+y, c)
				}
			}
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return out.Bytes()
}

// outsideIndex is a catalog of pets on loopback.
func outsideIndex(t *testing.T) string {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	var pets []map[string]string
	for name, c := range map[string]color.NRGBA{"fox": {220, 120, 50, 255}, "seal": {120, 160, 190, 255}} {
		sheet := outsideSheet(c)
		mux.HandleFunc("/pets/"+name+".png", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(sheet)
		})
		pets = append(pets, map[string]string{"slug": name, "displayName": strings.ToUpper(name[:1]) + name[1:], "kind": "animal", "submittedBy": "tester", "spritesheetUrl": server.URL + "/pets/" + name + ".png"})
	}
	mux.HandleFunc("/manifest", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"pets": pets})
	})
	return server.URL + "/manifest"
}

// TestToolboxPets installs a pet from a catalog on loopback, shows it, renames and removes it, and hatches one with a stand-in for the image
// service, from the looks to pick from to the pet that is kept.
func TestToolboxPets(t *testing.T) {
	pictures := newOutsidePictures(t)
	index := outsideIndex(t)
	r := open(t, options{Path: "extensions?tab=pets", Prepare: func(r *rig) {
		pictures.connect(r)
		ask(r, generatev1connect.NewGenerateServiceClient(r.Conn).Model, &generatev1.ModelRequest{Kind: generatev1.Kind_KIND_IMAGE, Service: "openai", Model: "gpt-image-1"})
		outsideSet(r, "web.allow_private_urls", "true", "widgets.pet.index", quoted(index), "widgets.pet.hatch.looks", "2", "widgets.pet.hatch.looking", "false")
	}})
	r.Press("Escape")
	client := petv1connect.NewPetServiceClient(r.Conn)
	pets := func() []*petv1.Pet { return ask(r, client.List, &petv1.ListRequest{}).GetPets() }
	r.See("No pet lives here yet")
	r.Shot("pets-empty")
	r.Press("c")
	r.Within(30*time.Second, "the catalog", `shownAll('.pets li').length === 2 && document.body.innerText.includes('Install Seal')`)
	r.Shot("pets-catalog")
	r.Reach("Install Fox")
	r.Press("Enter")
	r.Eventually("the pet", func() bool { return len(pets()) == 1 && pets()[0].GetName() == "fox" })
	r.Until("the pet as it lives", `shown('.dh h2')?.innerText === 'Fox' && shown('canvas.o-sprite')?.dataset.drawn === '0' && (() => { const c = shown('canvas.o-sprite'); return [...c.getContext('2d').getImageData(0, 0, c.width, c.height).data].some(v => v > 0) })()`)
	r.Shot("pets-one")
	r.Reach("idle")
	r.Press("ArrowRight", "Enter")
	r.Until("another move", `shown('canvas.o-sprite').dataset.drawn !== '0'`)
	r.Press("c")
	r.Within(30*time.Second, "the picture of the installed pet in the catalog", `shown('.pets li .o-frame img')?.naturalWidth > 0`)
	r.Shot("pets-catalog-installed")
	r.Reach("Back to your pets")
	r.Press("Enter")
	r.Until("the pet", `shown('.dh h2')?.innerText === 'Fox'`)
	r.Press("e")
	r.Until("the name", `document.activeElement.matches('[role=dialog] input')`)
	r.Clear()
	r.Type("Rusty")
	r.Press("Enter")
	r.Eventually("the new name", func() bool { return len(pets()) == 1 && pets()[0].GetTitle() == "Rusty" })
	r.Until("the pet under its new name", `!document.querySelector('[role=dialog]') && shown('.dh h2')?.innerText === 'Rusty' && shown('canvas.o-sprite')?.dataset.drawn`)

	r.Press("h")
	r.Until("what it costs", `document.querySelector('[role=dialog] .help')?.innerText.includes('draws it')`)
	r.Reach("What it is")
	r.Type("a round blue creature")
	r.Shot("pets-hatch")
	r.Reach("Hatch it")
	r.Press("Enter")
	r.Within(time.Minute, "the looks", `shownAll('.o-looks figure img').length === 2 && shown('.dh .st').innerText === 'pick a look'`)
	r.Shot("pets-looks")
	r.Reach("Pick look 2")
	r.Press("Enter")
	hatch := func() *petv1.Hatching {
		return ask(r, client.Hatches, &petv1.HatchesRequest{}).GetHatches()[0]
	}
	r.Eventually("the look at the server", func() bool { return hatch().GetPicked() == 1 })
	r.Within(3*time.Minute, "the whole pet", `shown('.dh .st')?.innerText === 'ready to keep' && shown('.question .o-look img')?.naturalWidth > 500`)
	r.Shot("pets-ready")
	r.Reach("Its name")
	r.Type("Blob")
	r.Press("Enter")
	r.Eventually("the hatched pet", func() bool { return len(pets()) == 2 && hatch().GetState() == "kept" })
	r.Until("the focus on the hatched pet", `document.activeElement.matches('.srv[aria-selected=true]') && document.activeElement.innerText.startsWith('Blob')`)
	r.Until("the hatched pet", `shown('.dh h2')?.innerText === 'Blob' && shown('.dh .tag')?.innerText === 'hatched here'`)
	r.Until("the hatched pet as it lives", `(() => { const c = shown('canvas.o-sprite'); return c?.dataset.drawn && [...c.getContext('2d').getImageData(0, 0, c.width, c.height).data].some(v => v > 0) })()`)
	r.Shot("pets-hatched")

	for _, pet := range pets() {
		r.Visit("extensions?tab=pets&pet=" + pet.GetName())
		r.Until("the pet", `shown('.dh h2')?.innerText === `+quoted(pet.GetTitle()))
		r.Reach("Remove")
		r.Press("Enter")
		r.Until("the question", `document.querySelector('[role=dialog]')`)
		r.Reach("Remove")
		r.Press("Enter")
		r.Until("the question to go", `!document.querySelector('[role=dialog]')`)
	}
	r.Eventually("no pet", func() bool { return len(pets()) == 0 })

	// A picture service that refuses fails the hatch, and the page says so and offers to go on.
	pictures.mu.Lock()
	pictures.broken = true
	pictures.mu.Unlock()
	r.Press("h")
	r.Until("the form", `document.querySelector('[role=dialog] .help')?.innerText.includes('draws it')`)
	r.Reach("What it is")
	r.Type("another one")
	r.Reach("Hatch it")
	r.Press("Enter")
	r.Within(time.Minute, "the failure", `shown('.dh .st')?.innerText === 'failed' && shown('.note.need')`)
	r.Shot("pets-failed")
	outsidePassword(t, r, "extensions?tab=pets").See("Hatching")
}

// TestToolboxBrowserCode has the agent's browser ask for a one-time code on a page of loopback, and answers it on the page Browser. The code
// reaches the site's field and stays nowhere here.
func TestToolboxBrowserCode(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>Sign in</title><form><label>One-time code <input name="otp" autocomplete="one-time-code" inputmode="numeric" maxlength="6"></label></form>`))
	}))
	t.Cleanup(site.Close)
	if _, err := chromium(); err != nil {
		t.Fatal(err)
	}
	// The agent gets a browser of its own, so it never sees the page under test.
	was := launched
	agent, err := startBrowser()
	launched = was
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.close() })
	m := newModel(t)
	hold := make(chan struct{})
	m.On("sign me in", say{Until: hold, Tool: "browser_exec", Args: map[string]any{"code": "new_tab(\"" + site.URL + "\")\nwait_for_load()\nprint(page_info())"}}, say{Tool: "browser_vault", Args: map[string]any{"action": "enter_code"}}, say{Text: "Done."})
	r := open(t, options{Path: "browser", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		// The script that opens the site would ask first, and this test is about another request.
		ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).Mode, &approvalsv1.ModeRequest{Mode: "off"})
		outsideSet(r, "browser.allow_private_urls", "true", "web.allow_private_urls", "true")
		stream, err := browserv1connect.NewBrowserServiceClient(r.Conn).Connect(t.Context(), &browserv1.ConnectRequest{Url: outsidePort(agent.dir)})
		if err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := stream.Receive(); err != nil {
				break
			}
		}
	}})
	r.Press("Escape")
	session := begin(r, "Please sign me in.")
	defer watch(r, session)()
	// A window is the prompt of the conversations it shows, which is what the place Chat does with this call.
	r.Eval(`(async () => { const [{ show }, { root }] = await Promise.all([import('/webapp/js/link/link.js'), import('/webapp/js/core/signal.js')]); window.held = root(() => show('', `+quoted(session)+`)) })()`, nil)
	r.Until("the conversation", `window.held.stream.codes.state !== 'idle' && window.held.source.state === 'ready'`)
	time.Sleep(time.Second)
	close(hold)
	for end := time.Now().Add(40 * time.Second); !r.Has(".page:not([hidden]) .o-codes .ask input"); time.Sleep(100 * time.Millisecond) {
		if told := m.Told(); len(told) > 1 || time.Now().After(end) {
			var held string
			r.Eval(`import('/webapp/js/link/sessions.js').then(s => JSON.stringify({ codes: window.held.codes.value.map(c => c.site), stream: window.held.stream.codes.state, waiting: s.ongoing.value.sessions.map(x => [x.sessionId, x.waiting]), followed: s.waitingSessions.value.map(x => x.id) }))`, &held)
			t.Fatalf("Nobody was asked for a code. The tools said %s. The window has %s", told, held)
		}
	}
	r.See("A code for 127.0.0.1")
	r.Shot("browser-code")
	// A card takes no answer in the first half second, so nothing the person was typing answers it.
	time.Sleep(700 * time.Millisecond)
	r.Reach("Code")
	r.Type("493817")
	r.Press("Enter")
	r.Until("the request to go", `!shown('.o-codes .ask')`)
	r.Eventually("the code on the site", func() bool {
		var tabs struct {
			TargetInfos []struct{ TargetID, URL string }
		}
		_ = agent.call("", "Target.getTargets", nil, &tabs)
		for _, tab := range tabs.TargetInfos {
			var attached struct{ SessionID string }
			if !strings.HasPrefix(tab.URL, site.URL) || agent.call("", "Target.attachToTarget", map[string]any{"targetId": tab.TargetID, "flatten": true}, &attached) != nil {
				continue
			}
			var got struct{ Result struct{ Value string } }
			_ = agent.call(attached.SessionID, "Runtime.evaluate", map[string]any{"expression": "document.querySelector('input').value", "returnByValue": true}, &got)
			if got.Result.Value == "493817" {
				return true
			}
		}
		return false
	})
	outsideNowhere(r.tab, "493817")
	if told := strings.Join(m.Told(), "\n"); strings.Contains(told, "493817") {
		t.Errorf("The agent was told the code: %s", told)
	}
}
