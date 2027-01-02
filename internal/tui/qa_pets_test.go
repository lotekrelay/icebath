package tui_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// drawFox paints a simple fox centered in cell.
func drawFox(img draw.Image, cell image.Rectangle, body color.Color) {
	cx, cy := (cell.Min.X+cell.Max.X)/2, (cell.Min.Y+cell.Max.Y)/2
	unit := float64(min(cell.Dx(), cell.Dy())) / 100
	ellipse := func(dx, dy, rx, ry float64, c color.Color) {
		for y := int((dy - ry) * unit); y <= int((dy+ry)*unit); y++ {
			for x := int((dx - rx) * unit); x <= int((dx+rx)*unit); x++ {
				ex, ey := (float64(x)/unit-dx)/rx, (float64(y)/unit-dy)/ry
				if ex*ex+ey*ey <= 1 {
					img.Set(cx+x, cy+y, c)
				}
			}
		}
	}
	dark := color.NRGBA{R: 0x33, G: 0x22, B: 0x22, A: 0xff}
	cream := color.NRGBA{R: 0xff, G: 0xf0, B: 0xdc, A: 0xff}
	ellipse(-18, -30, 8, 14, body)
	ellipse(18, -30, 8, 14, body)
	ellipse(0, -10, 30, 24, body)
	ellipse(0, 20, 22, 22, body)
	ellipse(0, 24, 12, 14, cream)
	ellipse(0, 0, 14, 9, cream)
	ellipse(-11, -14, 4, 5, dark)
	ellipse(11, -14, 4, 5, dark)
	ellipse(0, -3, 4, 3, dark)
}

func pngBytes(img image.Image) []byte {
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return out.Bytes()
}

func foxSheet() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 8*192, 9*208))
	for row := range 9 {
		for col := range 6 {
			at := image.Rect(col*192, row*208, (col+1)*192, (row+1)*208)
			drawFox(img, at, color.NRGBA{R: 0xe8, G: 0x7a, B: 0x2c, A: 0xff})
		}
	}
	return pngBytes(img)
}

var stripFrames = regexp.MustCompile(`strip of (\d+) animation frames`)

// petHost serves a pet index with its sprite sheets, and an OpenAI-style image API.
func petHost(t *testing.T) *httptest.Server {
	sheet := foxSheet()
	reply := func(w http.ResponseWriter, img image.Image) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"b64_json": base64.StdEncoding.EncodeToString(pngBytes(img))}}})
	}
	flat := func(w, h int) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(img, img.Rect, image.NewUniform(color.NRGBA{R: 0xff, B: 0xff, A: 0xff}), image.Point{}, draw.Src)
		return img
	}
	colors := []color.NRGBA{{R: 0xe8, G: 0x7a, B: 0x2c, A: 0xff}, {R: 0x4a, G: 0x8c, B: 0xc8, A: 0xff}, {R: 0x5c, G: 0xb0, B: 0x60, A: 0xff}}
	drawn := make(chan int, 1)
	drawn <- 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := "http://" + r.Host
		switch {
		case r.URL.Path == "/index.json":
			fmt.Fprintf(w, `{"pets": [
				{"slug": "red-fox", "displayName": "Red Fox", "kind": "animal", "submittedBy": "ann", "spritesheetUrl": "%[1]s/curated/red-fox/sheet.png"},
				{"slug": "night-owl", "displayName": "Night Owl", "kind": "animal", "submittedBy": "sam", "spritesheetUrl": "%[1]s/pets/night-owl/sheet.png"},
				{"slug": "moon-cat", "displayName": "Moon Cat", "kind": "fantasy", "spritesheetUrl": "%[1]s/pets/moon-cat/sheet.png"}]}`, host)
		case strings.HasSuffix(r.URL.Path, "/sheet.png"):
			_, _ = w.Write(sheet)
		case r.URL.Path == "/v1/images/generations":
			n := <-drawn
			drawn <- n + 1
			img := flat(1024, 1024)
			drawFox(img, img.Rect.Inset(80), colors[n%len(colors)])
			reply(w, img)
		case r.URL.Path == "/v1/images/edits":
			time.Sleep(400 * time.Millisecond)
			raw, _ := io.ReadAll(r.Body)
			frames := 6
			if m := stripFrames.FindSubmatch(raw); m != nil {
				frames, _ = strconv.Atoi(string(m[1]))
			}
			img := flat(1536, 1024)
			step := 1536 / frames
			for i := range frames {
				mid := i*step + step/2
				drawFox(img, image.Rect(mid-80, 432, mid+80, 592), colors[0])
			}
			reply(w, img)
		case r.URL.Path == "/v1/models":
			fmt.Fprint(w, `{"data": [{"id": "gpt-image-1", "object": "model"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestQAPets installs, renames, exports, redownloads, and removes pets, then hatches one against a local image API.
func TestQAPets(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	host := petHost(t)
	dir := t.TempDir()
	profile := filepath.Join(dir, "profiles", "default")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := strings.ReplaceAll(`web:
  allow_private_urls: true
widgets:
  pet:
    index: HOST/index.json
providers:
  openai:
    type: openai
    base_url: HOST/v1
    accounts:
      main:
        api_key: local-test
image_gen:
  provider: openai
  openai:
    provider: openai
    model: gpt-image-1
`, "HOST", host.URL)
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	runtime, err := rt.ConnectIsolated(ctx, dir, "v2.0")
	if err != nil {
		t.Fatalf("ConnectIsolated: %v", err)
	}
	defer runtime.Close()
	pets := runtime.Services().Pet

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
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		ok := false
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
			if ok = cond(); ok {
				break
			}
			time.Sleep(30 * time.Millisecond)
			h.Advance(30 * time.Millisecond)
		}
		if !ok {
			savePNG(t, h, qaDir, "pets_fail.png")
			t.Fatalf("timed out waiting for %s", what)
		}
		h.Advance(100 * time.Millisecond)
	}
	shot := func(name string) {
		t.Helper()
		h.Advance(5 * time.Second) // let toasts expire
		savePNG(t, h, qaDir, name)
	}
	fill := func(id, text string) {
		t.Helper()
		clickID(t, h, id)
		h.Press("ctrl+e")
		h.Press("ctrl+u")
		h.Type(text)
		h.Advance(300 * time.Millisecond)
	}

	clickID(t, h, "hdr-search")
	h.Type("Extensions")
	h.Press("enter")
	waitFor("pets button", func() bool { return has("pets-manage") })
	shot("pets_01_extensions_empty.png")
	clickID(t, h, "pets-manage")
	waitFor("empty pets dialog", func() bool { return hasText("No pets installed") && has("pets-source") })
	shot("pets_02_empty.png")

	// Index: search, install.
	clickID(t, h, "pets-tab-index")
	waitFor("index entries", func() bool { return has("pets-get-red-fox") && has("pets-get-moon-cat") })
	shot("pets_03_index.png")
	fill("pets-index-search", "owl")
	waitFor("filtered index", func() bool { return has("pets-get-night-owl") && !has("pets-get-red-fox") })
	clickID(t, h, "pets-get-night-owl")
	waitFor("installed owl", func() bool { return hasText("Reinstall") })
	fill("pets-index-search", "")
	waitFor("full index", func() bool { return has("pets-get-red-fox") })
	clickID(t, h, "pets-index-refresh")

	// A sprite sheet from this computer.
	sheetPath := filepath.Join(t.TempDir(), "desk-fox.png")
	if err := os.WriteFile(sheetPath, foxSheet(), 0o600); err != nil {
		t.Fatal(err)
	}
	clickID(t, h, "pets-tab-installed")
	fill("pets-source", "/no/such/pet.zip")
	clickID(t, h, "pets-source-add")
	waitFor("missing file error", func() bool { return hasText("No file was found at") })
	fill("pets-source", sheetPath)
	clickID(t, h, "pets-source-add")
	waitFor("local pet", func() bool { return has("pet-open-desk-fox") && has("pet-open-night-owl") })
	shot("pets_04_installed.png")

	// Details with the picture, rename, export.
	clickID(t, h, "pet-open-desk-fox")
	waitFor("pet picture", func() bool { return has("pet-rename") && !hasText("Loading image...") && !hasText("No image") })
	shot("pets_05_detail.png")
	clickID(t, h, "pet-rename")
	fill("pet-title", "Desk Buddy")
	shot("pets_06_rename.png")
	clickID(t, h, "pet-rename-save")
	waitFor("renamed pet", func() bool { return has("pet-open-desk-buddy") && !has("pet-dialog") })

	out := filepath.Join(t.TempDir(), "buddy.zip")
	for range 2 {
		clickID(t, h, "pet-open-desk-buddy")
		waitFor("pet dialog", func() bool { return has("pet-export") && !hasText("Loading image...") })
		clickID(t, h, "pet-export")
		fill("pet-export-path", out)
		clickID(t, h, "pet-export-save")
		waitFor("export", func() bool { return !has("pet-dialog") || hasText("already exists") })
	}
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		t.Fatalf("export wrote no file: %v", err)
	}
	shot("pets_07_export_exists.png")
	clickID(t, h, "pet-export-overwrite")
	clickID(t, h, "pet-export-save")
	waitFor("export with overwrite", func() bool { return !has("pet-dialog") })

	// Redownload a pet whose files are gone.
	if err := os.RemoveAll(filepath.Join(dir, "pets", "downloaded", "night-owl")); err != nil {
		t.Fatal(err)
	}
	waitFor("the deleted pet to leave the list", func() bool { return !has("pet-open-night-owl") })
	clickID(t, h, "pets-refetch")
	waitFor("redownload", func() bool { return hasText("Downloaded night-owl") && has("pet-open-night-owl") })
	shot("pets_08_redownloaded.png")

	// Remove.
	clickID(t, h, "pet-open-desk-buddy")
	waitFor("pet dialog", func() bool { return has("pet-remove") && !hasText("Loading image...") })
	clickID(t, h, "pet-remove")
	waitFor("remove confirm", func() bool { return has("pet-remove-confirm-confirm") })
	shot("pets_09_remove.png")
	clickID(t, h, "pet-remove-confirm-confirm")
	waitFor("removed pet", func() bool { return !has("pet-open-desk-buddy") && !has("pet-dialog") })

	// Hatch: quote, looks, another, pick, progress, keep.
	clickID(t, h, "pets-tab-hatch")
	waitFor("quote", func() bool { return has("hatch-start") })
	fill("hatch-concept", "a sleepy fox in a scarf")
	shot("pets_10_hatch_form.png")
	clickID(t, h, "hatch-start")
	waitFor("first look", func() bool { return has("hatch-pick-0") })
	clickID(t, h, "hatch-another")
	waitFor("second look", func() bool { return has("hatch-pick-0") && has("hatch-pick-1") })
	shot("pets_11_looks.png")
	clickID(t, h, "hatch-pick-1")
	waitFor("progress", func() bool { return hasText("moves.") })
	savePNG(t, h, qaDir, "pets_12_progress.png")
	waitFor("ready", func() bool { return has("hatch-keep") && hasText("jump") })
	shot("pets_13_ready.png")
	fill("hatch-keep-title", "Scarf Fox")
	clickID(t, h, "hatch-keep")
	waitFor("kept", func() bool { return !has("hatch-dialog") && hasText("kept") })
	shot("pets_14_hatches.png")
	list, err := pets.List(ctx, &petv1.ListRequest{})
	if err != nil || len(list.GetPets()) != 2 {
		t.Fatalf("pets after the hatch = %v, %v, want the owl and the hatched pet", list.GetPets(), err)
	}

	// Stop a running hatch.
	fill("hatch-concept", "a tiny dragon")
	clickID(t, h, "hatch-start")
	waitFor("dragon look", func() bool { return has("hatch-pick-0") })
	clickID(t, h, "hatch-pick-0")
	waitFor("dragon progress", func() bool { return hasText("moves.") })
	clickID(t, h, "hatch-discard")
	waitFor("stop confirm", func() bool { return has("hatch-discard-confirm-confirm") })
	shot("pets_15_stop.png")
	clickID(t, h, "hatch-discard-confirm-confirm")
	waitFor("cancelled hatch", func() bool { return !has("hatch-dialog") && hasText("cancelled") })

	// A failed hatch can be resumed.
	host.CloseClientConnections()
	fill("hatch-concept", "a paper crane")
	clickID(t, h, "hatch-start")
	waitFor("crane look", func() bool { return has("hatch-pick-0") })
	hatches, err := pets.Hatches(ctx, &petv1.HatchesRequest{Active: true})
	if err != nil || len(hatches.GetHatches()) != 1 {
		t.Fatalf("active hatches = %v, %v, want one", hatches, err)
	}
	host.Close()
	clickID(t, h, "hatch-pick-0")
	waitFor("failure", func() bool { return has("hatch-resume") })
	shot("pets_16_failed.png")
	clickID(t, h, "hatch-resume")
	waitFor("failure again", func() bool { return has("hatch-resume") && !hasText("Working...") })
	clickID(t, h, "hatch-discard")
	clickID(t, h, "hatch-discard-confirm-confirm")
	waitFor("discarded hatch", func() bool { return !has("hatch-dialog") && hasText("discarded") })

	h.Press("esc")
	waitFor("extensions with pets", func() bool { return !has("pets-dialog") && hasText("Scarf Fox") })
	shot("pets_17_extensions.png")

	// Compact, and light.
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(150 * time.Millisecond)
	shot("pets_18_extensions_80x24.png")
	h.Act(func() { h.Get(utility.Query{ID: "pets-manage"}).ScrollIntoView(style.Center) })
	h.Advance(100 * time.Millisecond)
	clickID(t, h, "pets-manage")
	waitFor("compact dialog", func() bool { return has("pet-open-night-owl") })
	shot("pets_19_installed_80x24.png")
	clickID(t, h, "pet-open-night-owl")
	waitFor("compact picture", func() bool { return has("pet-rename") && !hasText("Loading image...") })
	shot("pets_20_detail_80x24.png")
	h.Press("esc")
	waitFor("compact detail to close", func() bool { return !has("pet-dialog") && has("pets-dialog") })
	clickID(t, h, "pets-tab-hatch")
	waitFor("compact form", func() bool { return has("hatch-concept") })
	shot("pets_21_hatch_80x24.png")
	h.Resize(style.Size{W: 144, H: 44})
	h.Press("alt+t")
	h.Advance(100 * time.Millisecond)
	// Crossing the sidebar breakpoint keeps the open Pets dialog mounted and on its current tab.
	waitFor("pets dialog survives 80->144 resize", func() bool { return has("pets-dialog") && has("hatch-concept") })
	clickID(t, h, "pets-tab-installed")
	waitFor("installed tab", func() bool { return has("pet-open-night-owl") })
	clickID(t, h, "pet-open-night-owl")
	waitFor("light picture", func() bool { return has("pet-rename") && !hasText("Loading image...") })
	shot("pets_22_detail_light.png")
	// Verify resizing back 144->80 also keeps both pets-dialog and pet-dialog mounted.
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(100 * time.Millisecond)
	waitFor("pet detail survives 144->80 resize", func() bool { return has("pets-dialog") && has("pet-dialog") && has("pet-rename") })
}
