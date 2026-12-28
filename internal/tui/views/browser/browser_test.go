package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	designv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/design/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/design/v1/designv1connect"
	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1/generatev1connect"
	webv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1/webv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the page on top, the same way the program does.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No page is open.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client with a view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var wide, small = style.Size{W: 100, H: 30}, style.Size{W: 80, H: 24}

// open mounts a view with an argument.
func open(t *testing.T, env *kit.Env, id, arg string) window {
	t.Helper()
	if !env.Open(id, arg) {
		t.Fatalf("there is no view %s", id)
	}
	return window{Harness: kittest.Mount(t, env, pages(), wide), t: t, env: env}
}

// see waits until a text is on the screen.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	w.wait(fmt.Sprintf("%q to show: %v", want, shown), func() bool { return kittest.Shows(w.Harness, want) == shown })
}

// wait waits until ok returns true, and advances the view's clock in the meantime.
func (w window) wait(what string, ok func() bool) {
	w.t.Helper()
	for range 2000 {
		if ok() {
			return
		}
		w.Advance(20 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %s\n%s", what, w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label, which is the dialog's button if a dialog is open. It first waits until the toasts are gone,
// because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// value returns a setting as JSON.
func (w window) value(key string) string {
	w.t.Helper()
	value, _, err := w.env.Client.Value(context.Background(), key, "")
	if err != nil {
		w.t.Fatal(err)
	}
	return value
}

func TestAimed(t *testing.T) {
	a := aimed("@work  Health one two")
	if a.profile != "work" || a.verb() != "health" || a.word(1) != "one" || a.word(5) != "" || a.rest(1) != "one two" {
		t.Fatalf("got %+v", a)
	}
	if a := aimed(""); a.profile != "" || a.verb() != "" || a.rest(1) != "" {
		t.Fatalf("got %+v", a)
	}
}

func TestBrowser(t *testing.T) {
	// This server answers like a browser with an open debugging port.
	chrome := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"Browser":"Test/1.0","webSocketDebuggerUrl":"ws://%s/devtools/browser/test"}`, r.Host)
	}))
	defer chrome.Close()
	env := kittest.Start(t, Views()...)
	w := open(t, env, "browser", "")
	w.see("not using your browser")
	w.see("On this computer")
	w.print()

	w.Press("c")
	w.see("The debugging address")
	w.Type(chrome.URL)
	w.press("Connect")
	w.see("Connected to your browser")
	w.print()
	w.press("Close")
	w.see("The agent browses in your browser at")
	w.Press("x")
	w.see("Detach the agent")
	w.Press("y")
	w.see("not using your browser")

	// Switch to the automatic choice.
	w.Advance(20 * time.Second)
	w.Press("a")
	w.wait("the automatic place", func() bool { return w.value(placeSetting) == `"auto"` })
	w.Resize(small)
	w.print()
}

func TestCamofox(t *testing.T) {
	camofox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer camofox.Close()
	env := kittest.Start(t, Views()...)
	w := open(t, env, "browser", "camofox")
	w.see("Pages open in Camofox")
	w.print()
	w.Press("m")
	w.see("Camofox server address")
	for range len("http://localhost:9377") {
		w.Press("backspace")
	}
	w.Type(camofox.URL)
	w.press("OK")
	w.wait("the address", func() bool { return w.value(camofoxAddress) == `"`+camofox.URL+`"` })
	w.gone("icebath does not start Camofox")
	w.see(strings.TrimPrefix(camofox.URL, "http://"))
	w.see("Address ")
	w.print()
}

func TestInstalled(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "browser", "close-profile")
	w.see("with an empty profile")
	w.see("Profiles in")
	// The installed browsers depend on the computer, so the path is typed.
	program := filepath.Join(t.TempDir(), "browser")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.Press("n")
	w.see("Program path")
	w.wait("the field", func() bool { return len(w.Find(utility.Query{Role: "textbox", State: style.Focused})) > 0 })
	w.Type(program)
	w.press("OK")
	w.wait("the program", func() bool { return w.value(programSetting) == `"`+program+`"` })
	w.gone("Program path")
	w.see("Use its own Chromium")
	w.Press("b")
	w.wait("the program to be cleared", func() bool { return w.value(programSetting) != `"`+program+`"` })
	// The program asks first, and answering no keeps this computer's browsers open.
	w.Press("q")
	w.see("Close your default browser")
	w.Press("n")
	w.gone("Close your default browser")
}

func TestWeb(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "web", "")
	w.see("Tavily")
	w.print()
	client := webv1connect.NewWebServiceClient(env.Conn())
	listed, err := client.List(context.Background(), &webv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var keyed *webv1.Backend
	for _, b := range listed.GetBackends() {
		for _, p := range b.GetPlans() {
			if p.GetNeeds() == webv1.Needs_NEEDS_API_KEY && b.GetSearch() && b.GetExtract() {
				keyed = b
			}
		}
	}
	if keyed == nil {
		t.Fatal("no service needs a key")
	}
	w.Act(func() { env.Open("web", keyed.GetName()) })
	w.see(keyed.GetTitle())
	w.wait("its actions", func() bool { return len(w.Find(utility.Query{Role: "button", Label: "Use for both"})) > 0 })
	w.Press("k")
	w.see("You can get it at")
	w.wait("the field", func() bool { return len(w.Find(utility.Query{Role: "textbox", State: style.Focused})) > 0 })
	w.Type("a-key-for-the-test")
	w.press("OK")
	w.gone("You can get it at")
	w.Press("s")
	w.wait("the choice", func() bool {
		now, err := client.List(context.Background(), &webv1.ListRequest{})
		return err == nil && now.GetSearchBackend() == keyed.GetName()
	})
	w.see("In use")
	w.print()
	w.Press("a")
	w.wait("the automatic choice", func() bool {
		now, err := client.List(context.Background(), &webv1.ListRequest{})
		return err == nil && now.GetSearchBackend() != keyed.GetName()
	})
	w.Resize(small)
	w.print()
}

func TestComputer(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "computer", "")
	w.see("Works on this system")
	w.print()
	w.tab("Health checks")
	w.see("Run the checks again")
	w.wait("the report", func() bool {
		return !kittest.Shows(w.Harness, "Loading") && !kittest.Shows(w.Harness, "The checks are running")
	})
	w.print()
	w.Press("c")
	w.see("Checks to skip")
	w.press("Run")
	w.gone("Checks to skip")
	w.tab("Permissions")
	w.see("Request missing permissions")
	w.gone("Loading")
	w.print()
	w.tab("All drivers")
	w.see("Can run")
	w.see("Built in")
	w.print()
}

func TestComputerHealthArgument(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "computer", "health one two")
	w.see("Only these checks: one, two.")
	w.wait("the report", func() bool { return !kittest.Shows(w.Harness, "Loading") })
	w.Press("a")
	w.gone("Only these checks")
}

// picture returns a PNG with the given size.
func picture(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: uint8(x), B: uint8(y), A: 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// painter gives the server of env an image service that answers every request with an image.
func painter(t *testing.T, env *kit.Env) {
	t.Helper()
	made := base64.StdEncoding.EncodeToString(picture(t, 64, 64))
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/models/list"):
			fmt.Fprint(w, `[{"model_name":"test/painter","type":"text-to-image"},{"model_name":"test/sketcher","type":"text-to-image"}]`)
		case strings.HasSuffix(r.URL.Path, "/images/generations"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"b64_json": made}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(service.Close)
	ctx := context.Background()
	providers := providerv1connect.NewProviderServiceClient(env.Conn())
	added, err := providers.Add(ctx, &providerv1.AddRequest{Spec: "deepinfra", BaseUrl: service.URL + "/v1/openai"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := providers.Connect(ctx, &providerv1.ConnectRequest{
		Provider: added.GetProvider().GetName(), Fields: map[string]string{"api_key": "test"},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestImages(t *testing.T) {
	env := kittest.Start(t, Views()...)
	painter(t, env)
	client := generatev1connect.NewGenerateServiceClient(env.Conn())
	w := open(t, env, "images", "deepinfra")
	w.see("Services")
	w.see("DeepInfra")
	w.wait("its actions", func() bool { return len(w.Find(utility.Query{Role: "button", Label: "Show models"})) > 0 })
	w.print()
	w.Press("u")
	w.wait("the service", func() bool {
		now, err := client.List(context.Background(), &generatev1.ListRequest{Kind: generatev1.Kind_KIND_IMAGE})
		return err == nil && now.GetChosen() == "deepinfra"
	})
	w.see("DeepInfra makes the images.")

	w.Press("m")
	w.see("test/sketcher")
	w.see("Models for DeepInfra")
	w.print()
	w.Press("down")
	w.Press("u")
	w.wait("the model", func() bool { return strings.Contains(w.value("image_gen.deepinfra.model"), "test/") })
	w.see("In use")

	w.tab("Make an image")
	w.see("Image description")
	w.wait("the field", func() bool { return len(w.Find(utility.Query{Role: "textbox", State: style.Focused})) > 0 })
	w.Type("A red square")
	w.press("Make the image")
	w.see("Made by")
	w.print()
	w.press("Save a copy")
	w.see("File on this computer")
	w.press("Save")
	w.wait("the copy", func() bool {
		files, _ := filepath.Glob(filepath.Join(env.Folder, "image.*"))
		return len(files) == 1
	})
	w.gone("File on this computer")
	w.Resize(small)
	w.print()
	w.press("Show larger")
	w.gone("Image description")
	w.print()
}

func TestPreview(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "images", "preview")
	w.see("The chat has no session yet")
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "red.png"), picture(t, 320, 200), 0o600); err != nil {
		t.Fatal(err)
	}
	made, err := sessionsv1connect.NewSessionServiceClient(env.Conn()).Create(context.Background(), &sessionsv1.CreateRequest{Directory: folder})
	if err != nil {
		t.Fatal(err)
	}
	w.Act(func() { env.SetSession(kit.Session{ID: made.GetSession().GetId(), Folder: folder}) })
	w.see("Choose an image to preview.")
	w.Press("c")
	w.see("Largest width")
	w.wait("the field", func() bool { return len(w.Find(utility.Query{Role: "textbox"})) > 0 })
	w.Click(w.Find(utility.Query{Role: "textbox"})[0])
	w.Type("red.png")
	w.press("Show")
	w.see("320 x 200 pixels")
	w.print()
}

func TestVideos(t *testing.T) {
	env := kittest.Start(t, Views()...)
	client := generatev1connect.NewGenerateServiceClient(env.Conn())
	on := func() bool {
		now, err := client.List(context.Background(), &generatev1.ListRequest{Kind: generatev1.Kind_KIND_VIDEO})
		return err == nil && now.GetOn()
	}
	w := open(t, env, "videos", "")
	w.see("Turn video generation on")
	w.print()
	w.Press("v")
	w.wait("videos to be on", on)
	w.see("Turn video generation off")
	w.Press("v")
	w.wait("videos to be off", func() bool { return !on() })

	w.Act(func() { env.Open("videos", "no such service") })
	w.see("Services that match")
	w.see("No services match.")
	w.press("Show all")
	w.gone("No services match.")
}

func TestDesign(t *testing.T) {
	env := kittest.Start(t, Views()...)
	client := designv1connect.NewDesignServiceClient(env.Conn())
	on := func(name string) bool {
		now, err := client.Status(context.Background(), &designv1.StatusRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range now.GetPacks() {
			if p.GetName() == name {
				return p.GetOn()
			}
		}
		t.Fatalf("there is no pack %s", name)
		return false
	}
	w := open(t, env, "design", "hallmark")
	w.see("Turn it off")
	w.print()
	w.Press("t")
	w.wait("the pack to be off", func() bool { return !on("hallmark") })
	w.see("Turn it on")
	w.Press("t")
	w.see("Turn it off")
	w.wait("the pack to be on", func() bool { return on("hallmark") })

	w.tab("Engine")
	w.see("Version the skill needs")
	w.print()
	w.tab("Checks")
	w.see("Check results")
	folder := t.TempDir()
	w.Press("a")
	w.see("Project folder")
	w.Type(folder)
	w.press("Add")
	w.gone("Project folder")
	w.see(filepath.Base(filepath.Dir(folder)))
	w.print()
	w.Press("d")
	w.see("Stop linting the project")
	w.Press("y")
	w.see("No projects are listed.")
}

func TestInstallLog(t *testing.T) {
	log := kit.NewLog()
	for _, e := range []*botdesktopv1.InstallEvent{
		{Kind: &botdesktopv1.InstallEvent_Command{Command: "sudo pacman -S tigervnc"}},
		{Kind: &botdesktopv1.InstallEvent_Password{Password: "ask"}},
		{Kind: &botdesktopv1.InstallEvent_Line{Line: "installing tigervnc"}},
		{Kind: &botdesktopv1.InstallEvent_Done{Done: &botdesktopv1.InstallDone{Code: 1, Reason: "The package is gone.", Log: "/logs/install.log"}}},
	} {
		installing(log, e)
	}
	h := utility.Render(t, kit.LogView(kit.LogProps{Log: log}), &utility.Options{Terminal: utility.NewTerminal(small)})
	for _, want := range []string{"$ sudo pacman -S tigervnc", "needs the sudo password", "installing tigervnc", "/logs/install.log"} {
		h.ExpectText(want)
	}
	if err := installedOr(&botdesktopv1.InstallDone{Code: 1, Reason: "The package is gone."}); err == nil || err.Error() != "The package is gone." {
		t.Fatalf("got %v", err)
	}
	if err := installedOr(&botdesktopv1.InstallDone{}); err != nil {
		t.Fatal(err)
	}
	if installedOr(nil) == nil {
		t.Fatal("an install without an outcome succeeded")
	}
}

func TestSocketAddress(t *testing.T) {
	ticket := &botdesktopv1.ObserveReply{Ticket: "abc", Path: "/v1/desktop/view"}
	for server, want := range map[string]string{
		"":                     "",
		"unix:/tmp/socket":     "",
		"http://10.0.0.2:8700": "ws://10.0.0.2:8700/v1/desktop/view?ticket=abc",
		"https://ice.example/": "wss://ice.example/v1/desktop/view?ticket=abc",
		"127.0.0.1:8700":       "ws://127.0.0.1:8700/v1/desktop/view?ticket=abc",
	} {
		if got := socketAddress(server, ticket); got != want {
			t.Errorf("%s: got %s, want %s", server, got, want)
		}
	}
}
