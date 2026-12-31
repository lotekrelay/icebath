package asks_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// browse opens address in a headless Chromium of the test's own, which reaches nothing beyond loopback, and returns the address its
// DevTools listen at.
func browse(t *testing.T, address string) string {
	program, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("This computer has no Chromium, which the agent's browser needs.")
	}
	dir := t.TempDir()
	command := exec.Command(program, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+dir, "--no-first-run", "--disable-gpu",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--mute-audio", "--proxy-server=http://127.0.0.1:1", address)
	command.Env = append(os.Environ(), "HOME="+dir)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Signal(os.Interrupt)
		_ = command.Wait()
	})
	for range 400 {
		if text, _ := os.ReadFile(filepath.Join(dir, "DevToolsActivePort")); strings.Contains(string(text), "\n") {
			port, _, _ := strings.Cut(string(text), "\n")
			return "http://127.0.0.1:" + port
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("Chromium did not say where its DevTools listen.")
	return ""
}

// TestBrowserCode has the agent enter a one-time code on a page. The person gives it, the page gets it and the agent does not.
func TestBrowserCode(t *testing.T) {
	entered := make(chan string, 20)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := r.URL.Query().Get("code"); code != "" {
			entered <- code
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<title>Code</title><label>One-time code <input name="otp" autocomplete="one-time-code" oninput="fetch('/?code='+this.value)"></label>`)
	}))
	t.Cleanup(site.Close)
	model := harness.NewModel(t)
	model.On("CODE", harness.Say{Tool: "browser_exec", Args: map[string]any{"code": "print(1)"}},
		harness.Say{Tool: "browser_vault", Args: map[string]any{"action": "enter_code"}}, harness.Say{Text: "It is over."})
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: func(dir string, conn link.Conn) {
		set(t, "browser.allow_private_urls", "true")(dir, conn)
		joined, err := browserv1connect.NewBrowserServiceClient(conn).Connect(background(t), &browserv1.ConnectRequest{Url: browse(t, site.URL)})
		if err != nil {
			t.Fatal(err)
		}
		defer joined.Close()
		for {
			if _, err := joined.Receive(); errors.Is(err, io.EOF) {
				return
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}})
	send(r, "CODE please")
	r.See("Allow this?")
	ready(r)
	r.Keys("alt+g") // The script has more lines than fit.
	r.See("print(1)")
	ready(r)
	r.Keys("alt+1")
	r.Until("the request for a code", func() bool { return r.Shows("One-time code from") || r.Shows("It is over.") })
	if !r.Shows("One-time code from") {
		t.Fatal("No request came: ", strings.Join(model.Told(), "\n"))
	}
	ready(r)
	focused(r)
	r.Type("424242") // Digits for the message are not the code.
	r.Keys("ctrl+c", "alt+g")
	r.Type("123 456")
	look(r, "code")
	r.Keys("enter")
	over(r, "It is over.")
	last := ""
	for len(entered) > 0 {
		last = <-entered
	}
	if last != "123456" {
		t.Fatalf("The page got %q. The agent was told %s", last, strings.Join(model.Told(), "\n"))
	}
	if strings.Contains(strings.Join(model.Told(), ""), "123456") {
		t.Fatal("The agent was told the code.")
	}
	focused(r)
}
