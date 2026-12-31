package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
)

// browser is one headless Chromium for the whole test run, driven over its debugging protocol. Each test gets a browser context of its own,
// which shares no cookie, storage or cache with another one.
type browser struct {
	conn *websocket.Conn
	cmd  *exec.Cmd
	dir  string

	mu      sync.Mutex
	last    int
	waiting map[int]chan reply
	hear    map[string]func(method string, params json.RawMessage) // By session.
}

type reply struct {
	Result json.RawMessage
	Error  *struct{ Message string }
}

var chromium = sync.OnceValues(startBrowser)

// launched is the browser of the run once a test asked for one.
var launched *browser

// closeBrowser ends the browser of the run, if there is one.
func closeBrowser() error {
	if launched == nil {
		return nil
	}
	return launched.close()
}

// findBrowser returns the Chromium the tests drive: the one ICEBATH_TEST_CHROMIUM names, or the first one on PATH under a name it goes by.
func findBrowser() (string, error) {
	if path := os.Getenv("ICEBATH_TEST_CHROMIUM"); path != "" {
		return path, nil
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("No Chromium is on PATH. Install one, or name its program in ICEBATH_TEST_CHROMIUM.")
}

// startBrowser starts Chromium with a profile folder that goes with the test run.
func startBrowser() (*browser, error) {
	path, err := findBrowser()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "icebath-chromium-")
	if err != nil {
		return nil, err
	}
	b := &browser{dir: dir, waiting: map[int]chan reply{}, hear: map[string]func(string, json.RawMessage){}}
	b.cmd = exec.Command(path, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+dir, "--no-first-run", "--no-default-browser-check",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-extensions", "--disable-default-apps", "--mute-audio",
		"--disable-breakpad", "--disable-crash-reporter",
		// It reaches this computer and nothing else: other names do not resolve, and other addresses go to a proxy that is not there.
		"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1", "--proxy-server="+closed, "--proxy-bypass-list=127.0.0.1",
		// A fake microphone that beeps, so no test hears the person's own.
		"--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream", "--force-color-profile=srgb", "--hide-scrollbars", "--password-store=basic", "about:blank")
	// It gets what a program needs to start and nothing of the desktop: without a window it needs neither a display nor a bus.
	b.cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "TMPDIR=" + os.Getenv("TMPDIR"), "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_CACHE_HOME=" + dir, "XDG_RUNTIME_DIR=" + dir,
		"DBUS_SESSION_BUS_ADDRESS=" + os.Getenv("DBUS_SESSION_BUS_ADDRESS"), "DBUS_SYSTEM_BUS_ADDRESS=" + os.Getenv("DBUS_SYSTEM_BUS_ADDRESS")}
	if err := b.cmd.Start(); err != nil {
		return nil, fmt.Errorf("Chromium did not start: %w", err)
	}
	keeper.started(b.cmd.Process.Pid)
	launched = b
	var lines []string
	for end := time.Now().Add(30 * time.Second); len(lines) < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			return nil, errors.New("Chromium did not open its debugging port")
		}
		text, _ := os.ReadFile(filepath.Join(dir, "DevToolsActivePort"))
		lines = strings.Split(strings.TrimSpace(string(text)), "\n")
	}
	conn, _, err := websocket.Dial(context.Background(), "ws://127.0.0.1:"+lines[0]+lines[1], nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(256 << 20)
	b.conn = conn
	go b.read()
	return b, nil
}

// close ends the browser with every process it started, and removes its profile.
func (b *browser) close() error {
	if b.conn != nil {
		b.conn.CloseNow()
	}
	all := proc.Descendants(b.cmd.Process.Pid)
	_ = b.cmd.Process.Kill()
	_ = b.cmd.Wait()
	for _, pid := range all {
		if runs(pid) {
			stopTree(pid)
		}
	}
	return remove(b.dir)
}

func (b *browser) read() {
	for {
		_, data, err := b.conn.Read(context.Background())
		if err != nil {
			b.mu.Lock()
			for id, c := range b.waiting {
				delete(b.waiting, id)
				close(c)
			}
			b.mu.Unlock()
			return
		}
		var m struct {
			ID        int
			Method    string
			SessionID string `json:"sessionId"`
			Params    json.RawMessage
			reply
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		b.mu.Lock()
		c, hear := b.waiting[m.ID], b.hear[m.SessionID]
		delete(b.waiting, m.ID)
		b.mu.Unlock()
		if m.ID != 0 && c != nil {
			c <- m.reply
		} else if m.Method != "" && hear != nil {
			hear(m.Method, m.Params)
		}
	}
}

// call sends one command and reads its answer into out, which may be nil.
func (b *browser) call(session, method string, params, out any) error {
	c := make(chan reply, 1)
	b.mu.Lock()
	b.last++
	id := b.last
	b.waiting[id] = c
	b.mu.Unlock()
	message := map[string]any{"id": id, "method": method}
	if params != nil {
		message["params"] = params
	}
	if session != "" {
		message["sessionId"] = session
	}
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if err := b.conn.Write(context.Background(), websocket.MessageText, data); err != nil {
		return err
	}
	select {
	case r, ok := <-c:
		switch {
		case !ok:
			return errors.New("the browser went away")
		case r.Error != nil:
			return fmt.Errorf("%s: %s", method, r.Error.Message)
		case out != nil:
			return json.Unmarshal(r.Result, out)
		}
		return nil
	case <-time.After(30 * time.Second):
		return fmt.Errorf("%s: no answer from the browser", method)
	}
}

// tab is one page in a browser context of its own.
type tab struct {
	t       *testing.T
	b       *browser
	session string
	fresh   bool // It went to an address and has had no key since.

	mu     sync.Mutex
	errors []string // What the page complained about.
	allow  []string // Parts of complaints a test expects.
}

// shown gives tests shown(selector) and shownAll(selector), which look in the page that shows. The pages a person was on before stay in the document
// with everything in them, so a selector on the whole document may find one of those.
const shown = `
globalThis.shown = (selector) => document.querySelector('.page:not([hidden])')?.querySelector(selector) ?? null
globalThis.shownAll = (selector) => [...(document.querySelector('.page:not([hidden])')?.querySelectorAll(selector) ?? [])]
`

// newTab opens an empty page that ends with the test. A script error in it fails the test.
func newTab(t *testing.T) *tab {
	t.Helper()
	b, err := chromium()
	if err != nil {
		t.Fatal(err)
	}
	var context struct{ BrowserContextID string }
	var target struct{ TargetID string }
	var attached struct{ SessionID string }
	p := &tab{t: t, b: b}
	p.must(b.call("", "Target.createBrowserContext", nil, &context))
	p.must(b.call("", "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": context.BrowserContextID}, &target))
	p.must(b.call("", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached))
	p.session = attached.SessionID
	b.mu.Lock()
	b.hear[p.session] = p.hear
	b.mu.Unlock()
	for _, domain := range []string{"Page", "Runtime", "Log", "Network"} {
		p.must(b.call(p.session, domain+".enable", nil, nil))
	}
	p.must(b.call(p.session, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": shown}, nil))
	t.Cleanup(func() {
		_ = b.call("", "Target.disposeBrowserContext", map[string]any{"browserContextId": context.BrowserContextID}, nil)
		b.mu.Lock()
		delete(b.hear, p.session)
		b.mu.Unlock()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, text := range p.errors {
			if !p.expected(text) {
				t.Errorf("The page reported: %s", text)
			}
		}
	})
	return p
}

func (p *tab) expected(text string) bool {
	for _, part := range p.allow {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

// Allow lets the page report something with these words without failing the test, such as a request a test makes fail.
func (p *tab) Allow(parts ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.allow = append(p.allow, parts...)
}

func (p *tab) hear(method string, params json.RawMessage) {
	var text string
	switch method {
	case "Runtime.exceptionThrown":
		var e struct {
			ExceptionDetails struct {
				Text      string
				Exception struct{ Description string }
			}
		}
		_ = json.Unmarshal(params, &e)
		text = e.ExceptionDetails.Text + " " + e.ExceptionDetails.Exception.Description
	case "Runtime.consoleAPICalled":
		var e struct {
			Type string
			Args []struct {
				Value       any
				Description string
			}
		}
		_ = json.Unmarshal(params, &e)
		if e.Type != "error" && e.Type != "assert" {
			return
		}
		for _, arg := range e.Args {
			if arg.Description != "" {
				text += arg.Description + " "
			} else {
				text += fmt.Sprint(arg.Value) + " "
			}
		}
	case "Log.entryAdded":
		var e struct {
			Entry struct{ Level, Text, URL string }
		}
		_ = json.Unmarshal(params, &e)
		if e.Entry.Level != "error" {
			return
		}
		text = e.Entry.Text + " " + e.Entry.URL
	default:
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.errors = append(p.errors, text)
}

func (p *tab) must(err error) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
}

// Go loads an address.
func (p *tab) Go(url string) {
	p.t.Helper()
	var loaded struct{ ErrorText string }
	p.must(p.b.call(p.session, "Page.navigate", map[string]any{"url": url}, &loaded))
	if loaded.ErrorText != "" {
		p.t.Fatalf("%s did not load: %s", url, loaded.ErrorText)
	}
	p.fresh = true
}

// awake waits until a page that was just opened hears the keyboard. The browser drops keys for a moment after it went to an address, and a test
// is quicker than a person. Shift alone does nothing in the client, so it is pressed until the page heard it.
func (p *tab) awake() {
	p.t.Helper()
	if !p.fresh {
		return
	}
	p.fresh = false
	p.Eval(`addEventListener('keydown', () => { window.heardKey = true }, { capture: true, once: true })`, nil)
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		for _, kind := range []string{"rawKeyDown", "keyUp"} {
			p.must(p.b.call(p.session, "Input.dispatchKeyEvent", map[string]any{"type": kind, "key": "Shift", "code": "ShiftLeft", "windowsVirtualKeyCode": 16}, nil))
		}
		var heard bool
		if p.Eval("!!window.heardKey", &heard); heard {
			return
		}
	}
	p.t.Fatal("The page heard no key.")
}

// Eval runs an expression in the page and reads its value into out, which may be nil. A promise is waited for.
func (p *tab) Eval(expression string, out any) {
	p.t.Helper()
	p.must(p.eval(expression, out))
}

func (p *tab) eval(expression string, out any) error {
	var got struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	err := p.b.call(p.session, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true, "awaitPromise": true, "userGesture": true}, &got)
	if err != nil {
		return err
	}
	if got.ExceptionDetails != nil {
		return fmt.Errorf("%s: %s %s", expression, got.ExceptionDetails.Text, got.ExceptionDetails.Exception.Description)
	}
	if out == nil || len(got.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(got.Result.Value, out)
}

// patience is how long a test waits for the page or the server.
const patience = 15 * time.Second

// Until waits for a condition in the page, a JavaScript expression, and fails with what the page shows when it never holds.
func (p *tab) Until(what, condition string) {
	p.t.Helper()
	p.Within(patience, what, condition)
}

// Within is Until for something that takes longer.
func (p *tab) Within(most time.Duration, what, condition string) {
	p.t.Helper()
	var err error
	for end := time.Now().Add(most); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
		var ok bool
		// A page that is being loaded has no answer yet.
		if err = p.eval("(async () => !!("+condition+"))()", &ok); err == nil && ok {
			return
		}
	}
	p.Shot("failed-" + strings.ReplaceAll(p.t.Name(), "/", "-"))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.t.Fatalf("Waited for %s (%v). The page reported %q and shows:\n%s", what, err, p.errors, p.text())
}

func (p *tab) text() string {
	var text string
	_ = p.eval("document.body.innerText", &text)
	text = discreet(text)
	if len(text) > 4000 {
		text = text[:4000]
	}
	return text
}

func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}

// See waits until the page shows a text.
func (p *tab) See(text string) {
	p.t.Helper()
	p.Until("the text "+text, "document.body.innerText.includes("+quoted(text)+")")
}

// Gone waits until the page no longer shows a text.
func (p *tab) Gone(text string) {
	p.t.Helper()
	p.Until("the text to go: "+text, "!document.body.innerText.includes("+quoted(text)+")")
}

// Shows reports whether the page shows a text now.
func (p *tab) Shows(text string) bool {
	var ok bool
	p.Eval("document.body.innerText.includes("+quoted(text)+")", &ok)
	return ok
}

// Has reports whether an element is on the page now.
func (p *tab) Has(selector string) bool {
	var ok bool
	p.Eval("[...document.querySelectorAll("+quoted(selector)+")].some(e => e.checkVisibility())", &ok)
	return ok
}

// focusName is the accessible name of the element with the focus, near enough: its label, else its text.
const focusName = `(() => { const e = document.activeElement; if (!e || e === document.body) return ''; const l = e.getAttribute('aria-label') || (e.labels && e.labels[0] ? e.labels[0].innerText : '') || e.innerText || e.value || ''; return l.replace(/\s+/g, ' ').trim() })()`

// Focused returns the name of what has the focus.
func (p *tab) Focused() string {
	var text string
	p.Eval(focusName, &text)
	return text
}

// Reach presses Tab until the focus is on the control whose name begins with text, which proves the keyboard gets there.
func (p *tab) Reach(text string) {
	p.t.Helper()
	p.reach(text, "Tab")
}

// ReachBack is Reach with Shift+Tab.
func (p *tab) ReachBack(text string) {
	p.t.Helper()
	p.reach(text, "Shift+Tab")
}

func (p *tab) reach(text, key string) {
	p.t.Helper()
	var seen []string
	for range 200 {
		now := p.Focused()
		if strings.HasPrefix(now, text) {
			return
		}
		seen = append(seen, now)
		p.Press(key)
	}
	p.Shot("failed-" + strings.ReplaceAll(p.t.Name(), "/", "-"))
	p.t.Fatalf("%s never reached %q. It went over %q", key, text, seen[:min(len(seen), 60)])
}

type key struct {
	key, code, text string
	number          int
}

var namedKeys = map[string]key{
	"Enter": {"Enter", "Enter", "\r", 13}, "Escape": {"Escape", "Escape", "", 27}, "Tab": {"Tab", "Tab", "", 9}, "Space": {" ", "Space", " ", 32}, "Backspace": {"Backspace", "Backspace", "", 8},
	"Delete": {"Delete", "Delete", "", 46}, "ArrowUp": {"ArrowUp", "ArrowUp", "", 38}, "ArrowDown": {"ArrowDown", "ArrowDown", "", 40}, "ArrowLeft": {"ArrowLeft", "ArrowLeft", "", 37}, "ArrowRight": {"ArrowRight", "ArrowRight", "", 39},
	"Home": {"Home", "Home", "", 36}, "End": {"End", "End", "", 35}, "PageDown": {"PageDown", "PageDown", "", 34}, "PageUp": {"PageUp", "PageUp", "", 33},
}

// Press presses keys one after the other, each written as "Ctrl+K", "Alt+R", "ArrowDown", "a" or "?".
func (p *tab) Press(keys ...string) {
	p.t.Helper()
	p.awake()
	for _, combo := range keys {
		parts := strings.Split(combo, "+")
		modifiers := 0
		for _, part := range parts[:len(parts)-1] {
			modifiers |= map[string]int{"Alt": 1, "Ctrl": 2, "Meta": 4, "Shift": 8}[part]
		}
		last := parts[len(parts)-1]
		k, ok := namedKeys[last]
		if !ok {
			upper := strings.ToUpper(last)
			k = key{key: last, text: last, number: int(upper[0])}
			switch c := upper[0]; {
			case c >= 'A' && c <= 'Z':
				k.code = "Key" + upper
				if modifiers != 0 {
					k.key = strings.ToLower(last)
				}
			case c >= '0' && c <= '9':
				k.code = "Digit" + upper
			case last == "/":
				k.code, k.number = "Slash", 191
			case last == "?":
				k.code, k.number, modifiers = "Slash", 191, modifiers|8
			case last == ",":
				k.code, k.number = "Comma", 188
			case last == "]":
				k.code, k.number = "BracketRight", 221
			}
		}
		down := map[string]any{"type": "keyDown", "key": k.key, "code": k.code, "modifiers": modifiers, "windowsVirtualKeyCode": k.number, "nativeVirtualKeyCode": k.number}
		if k.text != "" && modifiers&^8 == 0 {
			down["text"] = k.text
		}
		p.must(p.b.call(p.session, "Input.dispatchKeyEvent", down, nil))
		p.must(p.b.call(p.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": k.key, "code": k.code, "modifiers": modifiers, "windowsVirtualKeyCode": k.number}, nil))
	}
}

// Type types a text key by key into whatever has the focus.
func (p *tab) Type(text string) {
	p.t.Helper()
	p.awake()
	for _, r := range text {
		switch r {
		case '\n':
			p.Press("Enter")
		case ' ':
			p.Press("Space")
		default:
			s := string(r)
			p.must(p.b.call(p.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": s, "text": s, "unmodifiedText": s}, nil))
			p.must(p.b.call(p.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": s}, nil))
		}
	}
}

// Clear empties the field with the focus the way a person does.
func (p *tab) Clear() {
	p.t.Helper()
	p.must(p.b.call(p.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "a", "code": "KeyA", "modifiers": 2, "windowsVirtualKeyCode": 65, "commands": []string{"selectAll"}}, nil))
	p.Press("Backspace")
}

// Click presses the pointer on the middle of an element. Only a test about the pointer uses it: everything else is driven by the keyboard.
func (p *tab) Click(selector string) {
	p.t.Helper()
	p.Until("the element "+selector, "document.querySelector("+quoted(selector)+")?.checkVisibility()")
	var at struct{ X, Y float64 }
	p.Eval("(() => { const e = document.querySelector("+quoted(selector)+"); e.scrollIntoView({ block: 'nearest' }); const r = e.getBoundingClientRect(); return { X: r.x + r.width / 2, Y: r.y + r.height / 2 } })()", &at)
	for _, kind := range []string{"mousePressed", "mouseReleased"} {
		p.must(p.b.call(p.session, "Input.dispatchMouseEvent", map[string]any{"type": kind, "x": at.X, "y": at.Y, "button": "left", "clickCount": 1}, nil))
	}
}

// Size sets the size of the window. A phone also gets a touch screen.
func (p *tab) Size(width, height int) {
	p.t.Helper()
	p.must(p.b.call(p.session, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": width < 700}, nil))
}

// Light has the system ask for a light window, or for a dark one.
func (p *tab) Light(on bool) {
	p.t.Helper()
	scheme := "dark"
	if on {
		scheme = "light"
	}
	p.must(p.b.call(p.session, "Emulation.setEmulatedMedia", map[string]any{"features": []any{map[string]string{"name": "prefers-color-scheme", "value": scheme}, map[string]string{"name": "prefers-reduced-motion", "value": "reduce"}}}, nil))
}

// Shot saves what the page shows as <name>.png in the folder ICEBATH_TEST_SHOTS names. Without one it does nothing.
func (p *tab) Shot(name string) {
	p.t.Helper()
	dir := os.Getenv("ICEBATH_TEST_SHOTS")
	if dir == "" {
		return
	}
	switch err := p.picture(dir, name); {
	case err == nil:
	case errors.Is(err, errGivesAway) && renamed:
		p.t.Errorf("No picture of %s: %v", name, err)
	default:
		p.t.Logf("No picture of %s: %v", name, err)
	}
}

var errGivesAway = errors.New("the page shows a real name of this computer or its account")

// picture writes what the page shows into a folder, unless that would show the real name of this computer.
func (p *tab) picture(dir, name string) error {
	var ready bool
	_ = p.eval("document.fonts.ready.then(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => r(true)))))", &ready)
	var text string
	if err := p.eval(drawn, &text); err != nil {
		return err
	}
	if givesAway(text) {
		return errGivesAway
	}
	defer p.cover()()
	var shot struct{ Data string }
	if err := p.b.call(p.session, "Page.captureScreenshot", map[string]any{"format": "png"}, &shot); err != nil {
		return err
	}
	data, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name+".png"), data, 0o644)
}
