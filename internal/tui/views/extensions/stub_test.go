package extensions

import (
	"bytes"
	"context"
	"encoding/pem"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/extensionsdk"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// asExtension is the environment variable that makes this test program run as the test extension.
const asExtension = "ICEBATH_TEST_EXTENSION"

func TestMain(m *testing.M) {
	if os.Getenv(asExtension) != "" {
		extensionsdk.Register(demo)
		extensionsdk.Main()
	}
	os.Exit(run(m))
}

// run runs the tests with a certificate that the server trusts, for tests that serve pages over HTTPS.
func run(m *testing.M) int {
	folder, err := os.MkdirTemp("", "extensions")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(folder)
	site := httptest.NewTLSServer(http.NotFoundHandler())
	site.Close()
	file := filepath.Join(folder, "cert.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: site.Certificate().Raw}), 0o600); err != nil {
		panic(err)
	}
	_ = os.Setenv("SSL_CERT_FILE", file)
	return m.Run()
}

// counter is the state of the test extension's widget.
type counter struct {
	Count int
	Last  string
}

// demo registers the test extension's features: a widget that accepts keys, an idle task and a tool.
func demo(host extensionsdk.Host) error {
	all := []extensionsdk.Registration{
		extensionsdk.Widget[counter]{
			ID: "counter", Help: "Counts keys", Usage: "[word]", Mode: extensionsdk.ModeModal,
			Open: func(_ context.Context, argument string) (counter, bool, error) {
				return counter{Last: argument}, argument != "wrong", nil
			},
			Input: func(ctx context.Context, s counter, key extensionsdk.Key) (counter, bool, error) {
				if key.Name == "b" {
					if _, err := host.Broadcast(ctx, "counted", map[string]any{"count": s.Count}); err != nil {
						return s, true, err
					}
				}
				name := key.Name
				if key.Ctrl {
					name = "ctrl+" + name
				}
				if key.Paste {
					name = "paste:" + key.Text
				}
				return counter{Count: s.Count + 1, Last: name}, key.Name != "q", nil
			},
			Render: func(_ context.Context, f extensionsdk.WidgetFrame[counter]) ([]extensionsdk.Line, error) {
				return []extensionsdk.Line{
					{{Text: "Count " + kit.Number(f.State.Count), Role: extensionsdk.RolePrimary, Bold: true}},
					{},
					{{Text: "last=" + f.State.Last, Role: extensionsdk.RoleOK}},
				}, nil
			},
		},
		extensionsdk.Widget[counter]{
			ID: "clock", Help: "Ticks on its own", Refresh: 100 * time.Millisecond,
			Tick: func(_ context.Context, s counter) (counter, error) { return counter{Count: s.Count + 1}, nil },
			Open: func(context.Context, string) (counter, bool, error) { return counter{}, true, nil },
			Render: func(_ context.Context, f extensionsdk.WidgetFrame[counter]) ([]extensionsdk.Line, error) {
				img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
				draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{R: 255, A: 255}), image.Point{}, draw.Src)
				var file bytes.Buffer
				if err := png.Encode(&file, img); err != nil {
					return nil, err
				}
				late := "early"
				if f.State.Count >= 3 {
					late = "it has ticked"
				}
				return []extensionsdk.Line{extensionsdk.PictureLine(file.Bytes()), {{Text: late}}}, nil
			},
		},
		extensionsdk.IdleTask{Name: "tidy", About: "Tidies the counters.", Every: 24 * time.Hour,
			Run: func(context.Context, extensionsdk.IdleRun) (string, error) { return "Tidied.", nil }},
		extensionsdk.Tool{Name: "demo_count", Toolset: "demo", Title: "Count things", About: "Counts things.",
			Description: "Counts things.",
			Handler:     func(context.Context, extensionsdk.ToolCall) (string, error) { return "3", nil }},
	}
	for _, r := range all {
		if _, err := host.Register(r); err != nil {
			return err
		}
	}
	return nil
}

// demoManifest is the test extension's manifest.
const demoManifest = `name: demo
title: Demo Counter
version: 1.0.0
description: Counts what you press.
author: Someone
license: MIT
runtime: program
entry: [run.sh]
needs:
  - name: DEMO_API_KEY
    about: The demo service's key.
    url: https://example.org/key
settings:
  - key: speed
    title: Speed
    about: How fast it counts.
    type: number
    default: 3
oauth:
  - id: service
    authorize_url: https://example.org/authorize
    token_url: https://example.org/token
    scopes: [read]
    client_id_env: DEMO_API_KEY
    hosts: [api.example.org]
`

// write creates files in a folder, keyed by their relative path.
func write(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// source returns a folder with the test extension.
func source(t *testing.T) string {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return write(t, filepath.Join(t.TempDir(), "demo"), map[string]string{
		"extension.yaml": demoManifest,
		"run.sh":         "#!/bin/sh\n" + asExtension + "=1 exec '" + program + "'\n",
	})
}

// set saves a setting without using the view.
func set(t *testing.T, env *kit.Env, key, value string) {
	t.Helper()
	_, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(context.Background(),
		&configv1.SetRequest{Key: key, Value: value, Consented: true})
	if err != nil {
		t.Fatal(err)
	}
}

// pages shows the page that was opened last and keeps the pages behind it, like the program.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	var none element.Node
	if len(open) == 0 {
		none = component.Text("No page is open.")
	}
	nodes := make([]element.Node, len(open))
	for i, p := range open {
		nodes[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, none, element.Fragment(nodes...))
})

// window is a client with an open view.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

var (
	wide  = style.Size{W: 110, H: 34}
	small = style.Size{W: 80, H: 24}
)

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Open(view, arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// to opens another view, or the same view with another argument.
func (w window) to(view, arg string) {
	w.t.Helper()
	w.Act(func() { w.env.Open(view, arg) })
}

// back closes the current page.
func (w window) back() {
	w.t.Helper()
	w.Act(func() { w.env.Back() })
}

// see waits until a text is on the screen, and advances the view's clock meanwhile.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is no longer on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 800 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print(what string) {
	w.t.Helper()
	w.t.Log(what + "\n" + w.Screen().String())
}

// press clicks the last button with the given label, which is the dialog's button when a dialog is open. It first waits for the
// toasts to disappear, because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens the tab with the given label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types a text into the field with the given label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}
