package pets

import (
	"bytes"
	"context"
	"encoding/json"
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

	icebath "github.com/lotekrelay/icebath-server/v2"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pet"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the most recently opened page, like the program does.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("No page is open.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client with an open view.
type window struct {
	*utility.Harness
	t *testing.T
}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Open(view, arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t}
}

// see waits until a text is on the screen, and advances the view's clock while it waits.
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
	for range 400 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("timed out waiting for %q, want shown = %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label. If a dialog is open, that is the dialog's button. It first waits for the toasts to
// disappear, because they could cover the button.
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

// clear deletes length characters from the focused field.
func (w window) clear(length int) {
	for range length {
		w.Press("backspace")
	}
}

var (
	wide  = style.Size{W: 100, H: 30}
	small = style.Size{W: 80, H: 24}
)

// encoded returns a picture as a PNG file.
func encoded(t *testing.T, img image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// sheet returns a sprite sheet with nine rows and two frames in each row.
func sheet(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8*pet.FrameW, 9*pet.FrameH))
	for row := range 9 {
		for col := range 2 {
			for y := 40; y < 180; y++ {
				for x := 30 + 10*col; x < 150; x++ {
					img.Set(col*pet.FrameW+x, row*pet.FrameH+y, color.NRGBA{R: uint8(80 + 15*row), G: uint8(y), B: 40, A: 255})
				}
			}
		}
	}
	return encoded(t, img)
}

// installed installs a pet from a file without the view.
func installed(t *testing.T, env *kit.Env, file string) *petv1.Pet {
	t.Helper()
	answer, err := service(env).Install(context.Background(), &petv1.InstallRequest{Data: sheet(t), File: file})
	if err != nil {
		t.Fatal(err)
	}
	return answer.GetPet()
}

// saveSettings saves settings in the profile.
func saveSettings(t *testing.T, env *kit.Env, values ...icebath.SettingValue) {
	t.Helper()
	if _, err := env.Client.SaveSettings(context.Background(), icebath.SettingsSave{Values: values, Consented: true}); err != nil {
		t.Fatal(err)
	}
}

// catalogued points the server at a catalog that runs inside the test, and returns the catalog's address.
func catalogued(t *testing.T, env *kit.Env) string {
	t.Helper()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(name, "")
	}
	const index = `{"pets": [
		{"slug": "fox", "displayName": "Red Fox", "kind": "animal", "submittedBy": "ann", "spritesheetUrl": "HOST/curated/fox/sheet.png"},
		{"slug": "owl", "displayName": "Night Owl", "kind": "bird", "spritesheetUrl": "HOST/pets/owl/sheet.png"}
	]}`
	picture := sheet(t)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/index.json":
			_, _ = io.WriteString(w, strings.ReplaceAll(index, "HOST", "http://"+r.Host))
		case strings.HasSuffix(r.URL.Path, "/sheet.png"):
			_, _ = w.Write(picture)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(host.Close)
	saveSettings(t, env, icebath.SettingValue{Key: "web.allow_private_urls", Value: true},
		icebath.SettingValue{Key: "widgets.pet.index", Value: host.URL + "/index.json"})
	return host.URL
}

// hatched writes a hatch's record and pictures to the server's hatching folder, as if an image service had drawn them.
func hatched(t *testing.T, env *kit.Env, id, title, state string, picked int, age time.Duration) {
	t.Helper()
	listed, err := service(env).List(context.Background(), &petv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(listed.GetFolder(), "hatching", id)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	record := map[string]any{
		"id": id, "profile": env.Profile(), "title": title, "concept": "A sleepy fox in a scarf", "style": "plush", "state": state,
		"looks": 2, "drawn": []int{0, 1}, "picked": picked, "service": "Painter", "model": "brush-1", "images": 2, "total": 9,
		"created": time.Now().Add(-age), "updated": time.Now(),
	}
	if state == "failed" {
		record["error"] = "The image service is out of paint."
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	look := image.NewNRGBA(image.Rect(0, 0, 60, 60))
	for y := 10; y < 50; y++ {
		for x := 20; x < 40; x++ {
			look.Set(x, y, color.NRGBA{R: 200, G: uint8(4 * y), A: 255})
		}
	}
	for name, content := range map[string][]byte{
		"look-0.png": encoded(t, look), "look-1.png": encoded(t, look), "sheet.webp": sheet(t), "hatch.json": data,
	} {
		if err := os.WriteFile(filepath.Join(folder, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInstalled(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "pets", "", wide)
	w.see("No pet is installed yet")
	w.print()

	// A path that does not exist shows an error. A file on this computer installs a pet.
	file := filepath.Join(env.Folder, "scarf.png")
	if err := os.WriteFile(file, sheet(t), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Press("a")
	w.see("Address, file or name")
	w.Type("./nowhere.png")
	w.Press("enter")
	w.see("No file was found")
	w.print()
	w.clear(len("./nowhere.png"))
	w.Type("scarf.png")
	w.Press("enter")
	w.gone("Address, file or name")
	w.see("From a file")
	w.gone("Loading the picture")
	w.print()

	// The pet can be renamed and saved as a zip. Saving never replaces an existing file.
	w.Press("e")
	w.see("renamed to match")
	w.clear(len("Scarf"))
	w.Type("Woolly")
	w.press("Rename")
	w.gone("renamed to match")
	w.gone("Scarf")
	w.Press("x")
	w.see("File on this computer")
	w.press("Save")
	w.gone("File on this computer")
	saved := filepath.Join(env.Folder, "woolly.zip")
	if data, err := os.ReadFile(saved); err != nil || !pet.Zipped(data) {
		t.Errorf("the export at %s is not a zip: %v", saved, err)
	}
	w.Press("x")
	w.see("File on this computer")
	w.press("Save")
	w.see("A file already exists")
	w.press("Cancel")

	// The pet's page plays its moves.
	w.Press("m")
	w.see("Reviewing")
	w.print()
	w.tab("Sprite sheet")
	w.print()
	w.tab("Details")
	w.see("8 by 9 cells")
	w.print()
	w.Press("e")
	w.see("renamed to match")
	w.Type(" Two")
	w.press("Rename")
	w.see("woolly-two")

	// Removing the pet also closes its page.
	w.Press("d")
	w.see("This deletes its folder")
	w.Press("y")
	w.see("No pet is installed yet")

	// Nothing is missing.
	w.Press("f")
	w.see("No pet is missing.")
	w.print()
}

func TestNamed(t *testing.T) {
	env := kittest.Start(t, Views()...)
	installed(t, env, "scarf.png")
	for arg, want := range map[string]string{
		"info": "Reviewing", "info scarf": "Reviewing", "rename SCARF My new title": "Reviewing", "ghost": "No pet with the name",
	} {
		w := open(t, env, "pets", arg, small)
		w.see(want)
		w.Press("b")
		w.see("Installed")
		w.see("From a file")
		w.Unmount()
	}
	// A folder without a pet is listed below the pets, along with its problem.
	listed, err := service(env).List(context.Background(), &petv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(listed.GetFolder(), "mine", "hollow"), 0o700); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "pets", "", small)
	w.see("From a file")
	w.see("hollow")
	w.gone("Loading the picture")
	w.print()
}

func TestCatalog(t *testing.T) {
	env := kittest.Start(t, Views()...)
	host := catalogued(t, env)
	w := open(t, env, "pets", "index", wide)
	w.see("Night Owl")
	w.see("2 pets from")
	w.print()

	// A search finds a pet in the catalog, and the result can be installed.
	w.Click(w.Get(utility.Query{Role: "textbox", Label: "Search the catalog"}))
	w.Type("owl")
	w.gone("Red Fox")
	w.see("1 pet from")
	w.press("Install")
	w.see("Install again")
	w.gone("Loading the picture")
	w.print()
	w.press("Install again")
	w.see("This replaces the installed")
	w.Press("y")
	w.gone("This replaces the installed")
	w.press("Refresh the catalog")
	w.see("1 pet from")
	w.tab("Installed")
	w.see("Downloaded")
	w.print()
	w.Unmount()

	// The dialog shows the picture at an address and installs the pet from there.
	w = open(t, env, "pets", "install "+host+"/pets/fox/sheet.png", wide)
	w.see("Address, file or name")
	w.press("Show the picture")
	w.gone("Loading the picture")
	w.gone("There is no picture to show")
	w.print()
	w.press("Install")
	w.gone("Address, file or name")
	if listed, err := service(env).List(context.Background(), &petv1.ListRequest{}); err != nil || len(listed.GetPets()) != 2 {
		t.Errorf("List = %v, %v, want both pets", listed, err)
	}

	// A pet with missing files is downloaded again.
	listed, err := service(env).List(context.Background(), &petv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(listed.GetFolder(), "downloaded", "owl")); err != nil {
		t.Fatal(err)
	}
	w.Press("f")
	w.see("Fetched owl.")
	w.print()
}

// unpainted returns an Env for a server without a key for its hatching image service. The server refuses to draw right away and does
// not contact any service on the internet.
func unpainted(t *testing.T) *kit.Env {
	t.Helper()
	t.Setenv("KREA_API_KEY", "")
	env := kittest.Start(t, Views()...)
	saveSettings(t, env, icebath.SettingValue{Key: settingService, Value: "krea"})
	return env
}

func TestStart(t *testing.T) {
	env := unpainted(t)
	w := open(t, env, "hatch", "", wide)
	w.see("No pet is being hatched")
	w.print()
	w.Press("q")
	w.see("Pictures to draw")
	w.see("is not set up yet")
	w.print()
	w.Press("esc")
	w.gone("Pictures to draw")

	// There is no image service, so the server refuses the hatch.
	w.Press("n")
	w.see("First looks")
	w.Type("A sleepy fox")
	w.Press("ctrl+s")
	w.gone("Starting the hatch")
	w.see("is not set up yet")
	w.print()
}

func TestDescribed(t *testing.T) {
	env := unpainted(t)
	for _, size := range []style.Size{wide, small} {
		w := open(t, env, "hatch", "a sleepy fox", size)
		w.see("a sleepy fox")
		w.see("First looks")
		w.print()
		w.Press("ctrl+s")
		w.see("is not set up yet")
		w.print()
		w.press("Cancel")
		w.see("No pet is being hatched")
		w.Unmount()
	}
}

func TestPicking(t *testing.T) {
	env := unpainted(t)
	hatched(t, env, "0123456789abcdef", "Fox", "picking", -1, time.Minute)
	for _, size := range []style.Size{wide, small} {
		w := open(t, env, "hatch", "", size)
		w.see("Pick a look")
		w.see("Look 2")
		w.gone("Loading the picture")
		w.print()
		w.Unmount()
	}
	w := open(t, env, "hatch", "pick 2", wide)
	w.see("Plush toy")
	w.press("Look closer")
	w.see("20 by 40 pixels")
	w.Press("c")
	w.see("the pet fills 20 by 40 at 20, 10")
	w.print()
	env.Back()
	w.see("Look 1")

	// Without an image service, the pick fails and the hatch shows the reason. The user can then resume it.
	w.Press("2")
	w.see("Hatch look 2?")
	w.Press("y")
	w.see("Failed")
	w.see("Resume")
	w.print()
	w.Press("i")
	w.see("Summary")
	w.Press("esc")
	w.gone("Summary")
	w.Press("r")
	w.see("Failed")
	w.see("Resume")
	w.Press("d")
	w.see("This deletes its pictures")
	w.Press("y")
	w.see("Discarded")
	w.print()
}

func TestAnother(t *testing.T) {
	env := unpainted(t)
	hatched(t, env, "0123456789abcdef", "Fox", "picking", -1, time.Minute)
	w := open(t, env, "hatch", "another", wide)
	w.see("Pick a look")
	w.Press("a")
	w.see("Failed")
	w.see("is not set up yet")
}

func TestKeep(t *testing.T) {
	env := unpainted(t)
	hatched(t, env, "0123456789abcdef", "Fox", "ready", 0, time.Minute)
	hatched(t, env, "fedcba9876543210", "Badger", "failed", 0, time.Hour)
	w := open(t, env, "hatch", "keep", wide)
	w.see("Badger")
	w.see("Reviewing")
	w.print()
	w.Press("o")
	w.gone("Badger")
	w.see("Reviewing")
	w.Press("k")
	w.see("If you leave it empty")
	w.Type("y")
	w.press("Keep")
	w.see("No pet is being hatched")
	w.Press("o")
	w.see("Kept")
	w.see("under the name foxy")
	w.print()
	w.Press("m")
	w.see("Reviewing")
	w.see("Hatched")
}

func TestStopped(t *testing.T) {
	env := unpainted(t)
	// A hatch that is recorded as drawing but is not running shows as stopped.
	hatched(t, env, "0123456789abcdef", "Fox", "drawing", -1, time.Minute)
	w := open(t, env, "hatch", "resume", small)
	w.see("It stopped when icebath closed")
	w.gone("Loading the picture")
	w.print()
	w.Press("r")
	w.see("is not set up yet")
	w.see("Failed")
	w.Press("d")
	w.see("Discard Fox?")
	w.Press("y")
	w.see("Its pictures are deleted")
}
