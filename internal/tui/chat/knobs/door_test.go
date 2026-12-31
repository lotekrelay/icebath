package knobs_test

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

const busyStore = "The store is busy. Try again in a moment."

// door stands between the window and its server. It refuses, holds or answers the methods a test names and passes on everything else.
type door struct {
	mu      sync.Mutex
	refused map[string]bool
	held    map[string]chan struct{}
	said    map[string]proto.Message
	came    map[string]int // How often each method was asked for, since it was held for one that is.
}

// refuse has the methods fail, and lets every other pass.
func (d *door) refuse(methods ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refused = map[string]bool{}
	for _, m := range methods {
		d.refused[m] = true
	}
}

// hold keeps the answers of a method back until the function it returns is called.
func (d *door) hold(method string) (release func()) {
	gate := make(chan struct{})
	d.mu.Lock()
	defer d.mu.Unlock()
	d.held[method], d.came[method] = gate, 0
	return sync.OnceFunc(func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.held, method)
		close(gate)
	})
}

// waits reports whether a request stands before a held method.
func (d *door) waits(method string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.came[method] > 0
}

// count returns how often a method was asked for.
func (d *door) count(method string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.came[method]
}

// answer has a method answer with what the test says, for what a server on this computer cannot be brought to say.
func (d *door) answer(method string, said proto.Message) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.said[method] = said
}

// meets does what the test asked for with a request, and reports whether it is answered.
func (d *door) meets(w http.ResponseWriter, q *http.Request) bool {
	at := strings.Split(q.URL.Path, ".")
	method := at[len(at)-1]
	d.mu.Lock()
	refused, gate, said := d.refused[method], d.held[method], d.said[method]
	d.came[method]++
	d.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-q.Context().Done():
		}
	}
	switch {
	case refused:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":"resource_exhausted","message":"` + busyStore + `"}`))
	case said != nil:
		kind, body := q.Header.Get("Content-Type"), []byte(nil)
		if strings.HasSuffix(kind, "json") {
			body, _ = protojson.Marshal(said)
		} else {
			body, _ = proto.Marshal(said)
		}
		w.Header().Set("Content-Type", kind)
		_, _ = w.Write(body)
	default:
		return false
	}
	return true
}

// behind opens the window on another server, through a door. first sets the door up before the window comes to it.
func behind(t *testing.T, model *harness.Model, first ...func(*door)) (*harness.Rig, *door) {
	t.Helper()
	server, err := url.Parse(harness.Other(t))
	if err != nil {
		t.Fatal(err)
	}
	var plain, over http.Protocols
	plain.SetHTTP1(true)
	plain.SetUnencryptedHTTP2(true)
	over.SetUnencryptedHTTP2(true)
	d, inner := &door{refused: map[string]bool{}, held: map[string]chan struct{}{}, said: map[string]proto.Message{}, came: map[string]int{}}, server.Host
	pass := &httputil.ReverseProxy{FlushInterval: -1, Transport: &http.Transport{Protocols: &over}, Rewrite: func(p *httputil.ProxyRequest) {
		p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", inner, inner
	}}
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if !d.meets(w, q) {
			pass.ServeHTTP(w, q)
		}
	}))
	front.Config.Protocols = &plain
	front.Start()
	t.Cleanup(front.Close)
	t.Cleanup(front.CloseClientConnections)
	server.Host = strings.TrimPrefix(front.URL, "http://")
	for _, set := range first {
		set(d)
	}
	r := start(t, nil, harness.Options{Joins: true})
	r.Save(server.String())
	r.Until("the other server", func() bool { return r.Link.Here().Remote() && r.Link.Here().Connected })
	model.Connect(t, r.Conn)
	r.See("model-a")
	field(r)
	return r, d
}

// TestEnterBeforeTheRows types words and Enter in one go while what they name is still on its way. Nothing is drawn in between, and what
// the person asked for happens once it is here.
func TestEnterBeforeTheRows(t *testing.T) {
	r, d := behind(t, harness.NewModel(t))
	quick := func(key, words string) {
		t.Helper()
		r.Press(key)
		r.Type(words)
		r.Press("enter")
	}
	dialog := func(title string) func() bool {
		return func() bool {
			return r.Shows("Type to filter") && len(r.Find(utility.Query{Role: "dialog", Label: title})) == 1
		}
	}

	// The commands need a conversation.
	r.Keys("alt+e")
	r.See("Type to filter")
	r.Type("high")
	r.Keys("enter")
	settled(r)
	session(t, r)

	// Everything is here, and nothing was drawn since the menu opened.
	quick("alt+o", "edit")
	r.Until("the control", dialog("Ask before edits"))
	r.Keys("esc")
	settled(r)

	// The commands are on their way.
	release := d.hold("SlashService/List")
	quick("alt+o", "/diff")
	r.Until("the commands to be asked for", func() bool { return d.waits("SlashService/List") })
	r.See("Waits for the rest of the list")
	shot(r, "menu-coming")
	if d.count("AgentService/Command") != 0 {
		t.Fatal("Something ran before the commands were here.")
	}
	release()
	r.Until("the command to run", func() bool { return d.count("AgentService/Command") == 1 && r.Focus() == "textbox Message" })

	// Whatever the person does next takes it back.
	for name, other := range map[string]func(){
		"a letter": func() { r.Type("x"); r.Press("backspace") }, "an arrow": func() { r.Press("down") },
		"a click": func() { r.Click(r.Focused()) }, "Esc": func() { r.Press("esc"); r.Type("/diff") },
	} {
		release = d.hold("SlashService/List")
		quick("alt+o", "/diff")
		r.Until("the commands to be asked for", func() bool { return d.waits("SlashService/List") })
		r.See("Waits for the rest of the list")
		other()
		r.Until("the wait to end with "+name, func() bool { return !r.Shows("Waits for the rest") })
		release()
		r.See("Show git changes") // The list is here with the command.
		r.Advance(time.Second)
		if d.count("AgentService/Command") != 1 {
			t.Fatalf("Enter still counted after %s:\n%s", name, r.Text())
		}
		away(r)
	}

	// Closing the menu does too.
	release = d.hold("SlashService/List")
	quick("alt+o", "/diff")
	r.Until("the commands to be asked for", func() bool { return d.waits("SlashService/List") })
	away(r)
	release()
	r.Advance(time.Second)
	if d.count("AgentService/Command") != 1 {
		t.Fatal("Enter counted after the menu closed.")
	}

	// What changes something waits for a second Enter, with its row on screen.
	release = d.hold("SlashService/List")
	quick("alt+o", "/yolo")
	r.Until("the commands to be asked for", func() bool { return d.waits("SlashService/List") })
	release()
	r.See("Press Enter again for /yolo")
	shot(r, "menu-again")
	r.Advance(time.Second)
	id := session(t, r)
	if skips(t, r, id) {
		t.Fatal("The approvals went off by an Enter for a row the person had not seen.")
	}
	r.Keys("enter")
	r.Gone("Press Enter again")
	field(r)
	r.Until("the approvals to go off", func() bool { return skips(t, r, id) })

	// Commands that cannot be listed end the wait, and the menu says so.
	release = d.hold("SlashService/List")
	d.refuse("SlashService/List")
	quick("alt+o", "/diff")
	r.See("Waits for the rest of the list")
	release()
	r.See("Commands not listed")
	r.See("The store is busy.")
	r.Gone("Waits for the rest")
	shot(r, "menu-failed")
	d.refuse()
	away(r)

	// The models are on their way.
	release = d.hold("ProviderService/Models")
	quick("alt+m", "model-b")
	r.Until("the models to be asked for", func() bool { return d.waits("ProviderService/Models") })
	release()
	settled(r)
	r.See("model-b")
}

// TestEnterBeforeTheSettings does the same while the settings are on their way, as they are when the window has just come to a server. The
// words fit a command too, which is not what the person means.
func TestEnterBeforeTheSettings(t *testing.T) {
	var release func()
	r, d := behind(t, harness.NewModel(t), func(d *door) { release = d.hold("ConfigService/Get") })
	if !d.waits("ConfigService/Get") {
		t.Fatal("The settings were not asked for.")
	}
	r.Press("alt+o")
	r.Type("edit")
	r.Press("enter")
	r.See("Waits for the rest of the list")
	r.Advance(300 * time.Millisecond)
	if r.Shows("Type to filter") || !r.Shows("Waits for the rest") {
		t.Fatalf("Enter did something before the settings were here:\n%s", r.Text())
	}
	release()
	r.Until("the control", func() bool {
		return r.Shows("Type to filter") && len(r.Find(utility.Query{Role: "dialog", Label: "Ask before edits"})) == 1
	})
}

// TestSettingsThatFail has the settings fail while an Enter waits for them. It is dropped, and the menu says what failed.
func TestSettingsThatFail(t *testing.T) {
	var release func()
	r, d := behind(t, harness.NewModel(t), func(d *door) { release = d.hold("ConfigService/Get") })
	r.Press("alt+o")
	r.Type("edit")
	r.Press("enter")
	r.See("Waits for the rest of the list")
	d.refuse("ConfigService/Get")
	release()
	r.See("Settings not read")
	r.See("The store is busy.")
	r.Advance(time.Second)
	if r.Shows("Type to filter") || r.Shows("Waits for the rest") {
		t.Fatalf("Enter still counts after the failure:\n%s", r.Text())
	}
	shot(r, "menu-settings-failed")
	d.refuse()
	r.Keys("enter") // The row reads them again.
	field(r)
	r.See("Ask before edits: outside writable")
}

// away closes the menu, which Esc empties first when it holds words.
func away(r *harness.Rig) {
	r.T.Helper()
	r.Until("the menu to close", func() bool {
		if r.Focus() != "textbox Message" {
			r.Keys("esc")
		}
		return r.Focus() == "textbox Message"
	})
}

// skips reports whether the session runs risky commands without asking.
func skips(t *testing.T, r *harness.Rig, id string) bool {
	t.Helper()
	got, err := approvalsv1connect.NewApprovalsServiceClient(r.Conn).List(background(t), &approvalsv1.ListRequest{Session: id})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSkipped()
}

// TestReadsThatFail has each reading of the package fail. What shows says why, the keyboard has somewhere to go, and trying again works.
func TestReadsThatFail(t *testing.T) {
	r, d := behind(t, harness.NewModel(t))
	for _, c := range []struct {
		method, tab, says string
		never             string
	}{
		{"AgentService/Aliases", "2", "Personalities of icebath", "New shortcut"},
		{"AgentService/QuickCommands", "2", "Personalities of icebath", "New shortcut"},
		{"AgentService/Personalities", "2", "Personalities of icebath", "New shortcut"},
		{"AgentService/Battery", "3", "Keys in the .env file", ""},
	} {
		_, name, _ := strings.Cut(c.method, "/")
		t.Run(name, func(t *testing.T) {
			r.T = t
			d.refuse(c.method)
			panel(r, c.tab)
			r.See("The store is busy.")
			r.Until("the end of the loading", func() bool { return !r.Shows("Loading") })
			if c.never != "" && r.Shows(c.never) {
				t.Errorf("A read that failed looks empty:\n%s", r.Text())
			}
			r.Until("the keyboard in the panel", func() bool { return strings.HasPrefix(r.Focus(), "button") })
			r.TabTo("button", "Try again")
			shot(r, "failed-"+strings.ToLower(name))
			r.Keys("enter")
			r.See("The store is busy.")
			d.refuse()
			r.TabTo("button", "Try again")
			r.Keys("enter")
			r.Gone("The store is busy.")
			r.See(c.says)
			r.Until("the keyboard in the panel again", func() bool { return r.Focus() != "nothing" && r.Focus() != "textbox Message" })
			r.Keys("esc")
			field(r)
		})
		d.refuse()
	}
	r.T = t

	// The .env file cannot be read again. The button keeps the keyboard and works once the server does.
	panel(r, "3")
	r.Until("the button to have the focus", func() bool { return r.Focus() == "button Read it again" })
	d.refuse("AgentService/ReloadEnv", "AgentService/CheckFallbacks")
	r.Keys("enter")
	r.See("The store is busy.")
	r.Until("the button to have the focus", func() bool { return r.Focus() == "button Read it again" })
	r.Keys("c")
	r.Until("both failures", func() bool { return strings.Count(r.Text(), "The store is busy.") == 2 })
	shot(r, "failed-checks")
	d.refuse()
	r.Keys("enter")
	r.See("Sets")
	r.Keys("c")
	r.See("names no fallback model")
	r.Gone("The store is busy.")
	r.Keys("esc")
	field(r)

	// The lists of the picker. The filter keeps the keyboard, and Tab goes to the button.
	for method, button := range map[string]string{"ProviderService/List": "Try again", "ProviderService/Models": "Read the lists again"} {
		d.refuse(method)
		r.Keys("alt+m")
		r.See("The store is busy.")
		r.Until("the keyboard in the filter", func() bool { return strings.HasPrefix(r.Focus(), "textbox") && r.Focus() != "textbox Message" })
		_, name, _ := strings.Cut(method, "/")
		shot(r, "failed-models-"+strings.ToLower(name))
		d.refuse()
		r.TabTo("button", button)
		r.Keys("enter")
		r.Gone("The store is busy.")
		r.See("model-b")
		r.Keys("esc")
		settled(r)
	}

	// The approval mode cannot be read. The row says so in place of an old answer, and pressing it reads again.
	d.refuse("ApprovalsService/List")
	choose(r, "speed", "ultra")
	settled(r)
	r.See("Approvals unknown")
	shot(r, "failed-approvals")
	d.refuse()
	r.Until("the mode in reach of Tab", func() bool { r.Keys("tab"); return strings.HasPrefix(r.Focus(), "button Approvals.") })
	r.Keys("enter")
	r.See("Ask before commands: always")
}

// TestBattery has the server answer with the battery of another computer. It reads its own from /sys/class/power_supply, which a test
// cannot replace.
func TestBattery(t *testing.T) {
	r, d := behind(t, harness.NewModel(t))
	for _, c := range []struct {
		name string
		said *agentv1.BatteryResponse
		want string
	}{
		{"charging", &agentv1.BatteryResponse{Available: true, Percent: 64, Plugged: true, Charging: true, Category: "good"}, "✓ 64%, charging"},
		{"plugged", &agentv1.BatteryResponse{Available: true, Percent: 100, Plugged: true, Category: "good"}, "✓ 100%, on external power"},
		{"low", &agentv1.BatteryResponse{Available: true, Percent: 18, SecondsLeft: 2700, Saver: true, Category: "warn"}, "! 18%, about 45"},
		{"critical", &agentv1.BatteryResponse{Available: true, Percent: 4, Category: "critical"}, "✕ 4%, on battery"},
	} {
		d.answer("AgentService/Battery", c.said)
		panel(r, "3")
		r.See(c.want)
		if c.said.GetSaver() {
			r.See("saving power")
		}
		shot(r, "battery-"+c.name)
		r.Keys("esc")
		field(r)
	}
	d.answer("AgentService/Battery", &agentv1.BatteryResponse{Category: "unknown"})
	panel(r, "3")
	r.See("Fallback models")
	r.Gone("Battery of the server's computer")
}

// TestPersonalityTakesItsTime holds the server's answer to a choice. The picker says that it works, and closes once the choice holds.
func TestPersonalityTakesItsTime(t *testing.T) {
	r, d := behind(t, harness.NewModel(t))
	release := d.hold("AgentService/Command")
	choose(r, "personality", "pirate")
	r.See("The server is making the change")
	if !r.Shows("Tech-savvy pirate") || !r.Shows("Ask before commands: always") {
		t.Fatalf("What shows went away as the conversation started:\n%s", r.Text())
	}
	shot(r, "choice-pending")
	release()
	settled(r)
	r.See("Personality is now Pirate")
}
