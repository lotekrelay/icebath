package web

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	linesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1/linesv1connect"
	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// TestChatComposeReferences completes a reference with what the server finds in the folder of the conversation.
func TestChatComposeReferences(t *testing.T) {
	folder := scratch(t)
	for _, name := range []string{"leeks.md", "lettuce.md"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("Water them."), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var session string
	r := composeTalk(t, newModel(t), options{Prepare: func(r *rig) {
		session = ask(r, r.sessions().Create, &sessionsv1.CreateRequest{Directory: folder, Title: "The garden"}).GetSession().GetId()
	}})
	r.Visit("chat/" + session)
	r.Until("the conversation", `location.pathname.endsWith(`+quoted(session)+`) && document.activeElement === `+message)
	kinds := ask(r, referencesv1connect.NewReferencesServiceClient(r.Conn).Complete, &referencesv1.CompleteRequest{SessionId: session, Word: "@"}).GetOffers()
	r.Reach("@ Reference")
	r.Press("Enter")
	r.Until("the kinds of reference the server has", composeOffers+`.length === `+fmt.Sprint(len(kinds))+` && document.activeElement === `+message)
	r.Shot("references")
	r.Type("file:l")
	r.Until("the files of the folder", composeOffers+`.length === 2 && `+composeOffers+`.every(o => /leeks|lettuce/.test(o.innerText))`)
	r.Shot("files-offered")
	r.Press("ArrowDown", "Enter")
	r.Until("one of them in the text, and nothing sent", `/^@file:l\w+\.md $/.test(`+message+`.value)`)
	r.Type("please")
	r.Press("Enter")
	r.Eventually("the message with the reference", func() bool {
		said := r.composeSaid(session)
		return len(said) == 1 && strings.HasPrefix(said[0].GetText(), "@file:l") && strings.HasSuffix(said[0].GetText(), "please")
	})
}

// TestChatComposeNoModel writes while no model is connected. The field says so in the server's words, and what was typed stays.
func TestChatComposeNoModel(t *testing.T) {
	r := talk(t, nil, options{})
	r.Allow("400", "412")
	words := ask(r, r.agent().Chat, &agentv1.ChatRequest{}).GetUnready()
	r.Type("Please answer")
	r.Until("the server's words", `document.querySelector('.composer .why')?.innerText.includes(`+quoted(words)+`)`)
	r.composeEnter("connects a model")
	r.Shot("no-model")
	r.Press("Enter")
	r.See("Choose a model first")
	r.Reach("Cancel")
	r.Press("Enter")
	r.composeHolds("Please answer")
	r.Until("why it came back", `document.querySelector('.composer .why[role=alert]')?.innerText.length > 10`)
	r.Shot("came-back")
	r.Reach("Connect a model")
	r.Press("Enter")
	r.See("Choose a model first")
	r.Reach("Cancel")
	r.Press("Enter")
	r.Go("http://" + r.Address + "/webapp/chat")
	r.composeHolds("Please answer")
	r.Until("the reason after loading again", `document.querySelector('.composer .why[role=alert]')`)
	r.Until("the focus in the field", `document.activeElement === `+message)
	r.Clear()
	r.Until("no reason over an empty field", `!document.querySelector('.composer .why[role=alert]')`)
}

// TestChatComposeDrafts keeps a draft for each conversation, through loading the page again and into the session a new one gets.
func TestChatComposeDrafts(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	gate := make(chan struct{})
	m.On("The first", say{Text: "Yes.", Until: gate})
	r.Type("The first")
	r.Press("Enter")
	r.Type("written meanwhile")
	session := r.Session()
	r.composeHolds("written meanwhile")
	close(gate)
	r.Idle(session)
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+message)
	r.composeHolds("")
	r.Type("another draft")
	r.Visit("chat/" + session)
	r.composeHolds("written meanwhile")
	r.Go("http://" + r.Address + "/webapp/chat")
	r.composeHolds("another draft")
	r.Visit("chat/" + session)
	r.composeHolds("written meanwhile")
}

// TestChatComposeComposition types with an input method. Enter that ends the composition sends nothing.
func TestChatComposeComposition(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	r.must(r.b.call(r.session, "Input.imeSetComposition", map[string]any{"text": "かんじ", "selectionStart": 3, "selectionEnd": 3}, nil))
	r.composeHolds("かんじ")
	r.must(r.b.call(r.session, "Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "key": "Process", "code": "Enter", "windowsVirtualKeyCode": 229}, nil))
	r.composeHolds("かんじ")
	r.must(r.b.call(r.session, "Input.insertText", map[string]any{"text": "漢字"}, nil))
	r.composeHolds("漢字")
	if len(m.Asked()) > 0 {
		t.Fatalf("The composition sent %q.", m.Asked())
	}
	r.Press("Enter")
	r.Eventually("the message", func() bool { return composeAsked(m, "漢字") })
}

// TestChatComposeHistory walks back through what was sent, finds one, and clears them.
func TestChatComposeHistory(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Say("water the leeks")
	session := r.Session()
	r.Idle(session)
	r.Say("water the")
	r.Idle(session)
	r.Type("count the beds")
	r.Press("Shift+Enter")
	r.Type("and the paths")
	r.Press("Enter")
	r.composeHolds("")
	r.Idle(session)
	r.Press("ArrowUp")
	r.composeHolds("count the beds\nand the paths")
	r.See("Message 1 of 3 you sent")
	r.Press("ArrowUp") // Into its first line.
	r.composeHolds("count the beds\nand the paths")
	r.Press("ArrowUp")
	r.composeHolds("water the")
	r.Press("ArrowUp", "ArrowUp")
	r.composeHolds("water the leeks")
	r.Shot("recalled")
	r.Press("ArrowDown", "ArrowDown")
	r.composeHolds("count the beds\nand the paths")
	r.Press("ArrowDown")
	r.composeHolds("")

	// A draft waits aside while an older message is looked at.
	r.Type("my own words")
	r.Press("ArrowUp")
	r.composeHolds("my own words")
	r.Press("Ctrl+K")
	r.Type("messages you sent")
	r.Until("the command", `document.querySelector('.pal')?.innerText.includes('Messages you sent')`)
	r.Press("Enter")
	r.Until("the search", `document.activeElement.getAttribute('aria-label') === 'Find a message you sent'`)
	r.Type("LEEKS")
	r.Until("the one that fits", `document.querySelectorAll('.sentlist .o').length === 1`)
	r.Shot("sent")
	r.Press("ArrowDown", "Enter")
	r.composeHolds("water the leeks")
	r.Press("ArrowDown", "ArrowDown", "ArrowDown", "ArrowDown")
	r.composeHolds("my own words")
	r.Clear()

	// It outlasts the page, and goes when the person clears it.
	r.Go("http://" + r.Address + "/webapp/chat")
	r.Until("the focus in the field", `document.activeElement === `+message)
	r.See("model-a") // The window knows its profile once the server answered.
	r.Press("ArrowUp")
	r.composeHolds("count the beds\nand the paths")
	r.Reach("Find one")
	r.Press("Enter")
	r.Reach("Clear them")
	r.Press("Enter")
	r.See("Clear the messages you sent?")
	r.Reach("Clear them")
	r.Press("Enter")
	r.Until("nothing kept", `!localStorage.getItem('icebath.chat sent')`)
}

// TestChatComposeQueue changes the queue from its panel by keyboard and by dragging.
func TestChatComposeQueue(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	session, end := r.composeBusy(m, "work for long")
	is := func(want ...string) {
		t.Helper()
		r.Eventually(fmt.Sprintf("the queue %q", want), func() bool { return slices.Equal(r.composeQueued(session), want) })
	}
	for _, text := range []string{"first one", "second one", "third one"} {
		r.Say(text)
	}
	is("first one", "second one", "third one")
	r.See("3 queued")
	r.Shot("queue-block")
	r.Type("something of mine")
	r.Press("Alt+Q")
	r.Until("the focus on the first", `document.activeElement.closest('.qrow')?.innerText.includes('first one')`)
	r.Shot("queue")
	r.Press("]")
	is("second one", "first one", "third one")
	r.Until("the focus still on it", `document.activeElement.closest('.qrow')?.innerText.includes('first one')`)
	r.Press("[")
	is("first one", "second one", "third one")
	r.Eval(`(() => { const rows = [...document.querySelectorAll('.qrow')], d = new DataTransfer(), at = rows[2].getBoundingClientRect();
  const fire = (e, type, y) => e.dispatchEvent(new DragEvent(type, { dataTransfer: d, bubbles: true, cancelable: true, clientY: y }));
  fire(rows[0], 'dragstart', 0); fire(rows[2], 'dragover', at.bottom - 2); fire(rows[2], 'drop', at.bottom - 2) })()`, nil)
	is("second one", "third one", "first one")
	r.Until("the dragged one chosen", `document.querySelector('.qrow[aria-selected=true]')?.innerText.includes('first one')`)
	r.Until("the page to follow", `document.querySelector('.qrow').innerText.includes('second one')`)

	// A queued message is changed in the field. The draft that was there comes back.
	r.Eval(`document.querySelector('.qrow').focus()`, nil)
	r.Press("e")
	r.composeHolds("second one")
	r.See("This changes a queued message.")
	r.composeEnter("saves the change")
	r.Type(" changed")
	r.Shot("queue-edit")
	r.Press("Enter")
	is("second one changed", "third one", "first one")
	r.composeHolds("something of mine")
	r.Eval(`document.querySelector('.qrow').focus()`, nil)
	r.Press("e")
	r.composeHolds("second one changed")
	r.Press("Escape")
	r.composeHolds("something of mine")

	r.Eval(`document.querySelectorAll('.qrow')[1].focus()`, nil)
	r.Press("x")
	is("second one changed", "first one")
	r.Until("the focus on its neighbor", `document.activeElement.closest('.qrow')`)
	r.Eval(`document.querySelectorAll('.qrow')[1].focus()`, nil)
	r.Press("s")
	r.Eventually("one to steer", func() bool {
		return slices.ContainsFunc(r.composeQueue(session), func(p *agentv1.Pending) bool {
			return p.GetText() == "first one" && p.GetState() == agentv1.PendingState_PENDING_STATE_STEERING
		})
	})
	r.See("steers the reply")
	r.Shot("queue-steering")
	r.Until("a list with the focus", `document.activeElement.closest('.queue')`)
	r.Press("X")
	r.See("will not be sent")
	r.Reach("Clear it")
	r.Press("Enter")
	is()
	r.See("Nothing waits")
	end()
	r.Idle(session)
}

// TestChatComposeHeldQueue stops the reply before the agent read a message that steers it, which holds the message, and releases it.
func TestChatComposeHeldQueue(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	session, end := r.composeBusy(m, "work for long")
	defer end()
	r.composeHandle(session, "steer")
	r.Type("go on with this")
	r.composeEnter("steers the reply")
	r.Press("Enter")
	r.Eventually("a message that waits", func() bool { return len(r.composeQueue(session)) == 1 })
	r.Press("Ctrl+.")
	r.Eventually("a held queue", func() bool {
		return ask(r, r.agent().ListQueue, &agentv1.ListQueueRequest{SessionId: session}).GetHeld() != ""
	})
	r.See("Held because")
	r.Shot("queue-held-block")
	r.Press("Alt+Q")
	r.Until("why it is held", `document.querySelector('.queue .note')?.innerText.startsWith('Held because')`)
	r.Shot("queue-held")
	r.Press("r")
	r.Eventually("the message at the model", func() bool { return composeAsked(m, "go on with this") })
}

// TestChatComposeShellLines shows the lines the terminal ran, and sends a text that begins with ! only as a message.
func TestChatComposeShellLines(t *testing.T) {
	m := newModel(t)
	var session string
	r := composeTalk(t, m, options{Prepare: func(r *rig) { session = begin(r, "Say hello.") }})
	watch(r, session)
	r.Visit("chat/" + session)
	r.Until("the field", `location.pathname.endsWith(`+quoted(session)+`) && document.activeElement === `+message)
	r.Idle(session)
	for _, line := range []string{"printf 'three \\033[31mred\\033[0m leeks\\n'", "echo no such bed; exit 3"} {
		stream, err := linesv1connect.NewLineServiceClient(r.Conn).Run(t.Context(), &linesv1.RunRequest{SessionId: session, Line: line})
		if err != nil {
			t.Fatal(err)
		}
		var ran bool
		for event := new(linesv1.RunEvent); err == nil; event, err = stream.Receive() {
			ran = ran || event.GetDone() != nil
		}
		if !ran {
			t.Fatal(err)
		}
		_ = stream.Close()
	}
	r.Type("!ls")
	r.See("only the terminal runs those")
	r.Press("Enter")
	r.composeHolds("!ls")
	r.Shot("shell-line")
	r.ReachBack("Lines that ran")
	r.Press("Enter")
	r.See("no such bed")
	r.See("exit code 3")
	r.Until("the focus in the list", `document.activeElement.closest('.lrow')`)
	r.Shot("lines")
	r.Press("ArrowDown")
	r.See("three red leeks")
	r.Press("Escape")
	r.Until("the focus in the field", `document.activeElement === `+message)
	if composeAsked(m, "!ls") {
		t.Error("Enter sent the line.")
	}
	r.ReachBack("Send it as a message")
	r.Press("Enter")
	r.Eventually("the message", func() bool { return composeAsked(m, "!ls") })
}

// TestChatComposeHeld shows a conversation another window holds. It takes no message, and the commands that only read run in it.
func TestChatComposeHeld(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	stop := watch(r, session)
	r.Until("the password field with the focus", `document.activeElement.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the focus in the message field", `document.activeElement === `+message)
	r.Visit("chat/" + session)
	r.See("holds this conversation")
	r.See("Understood.")
	r.Until("no message field", "!"+message)
	const command = `document.querySelector('.composer textarea[aria-label="Command that only reads"]')`
	r.Eval(command+`.focus()`, nil)
	r.Type("/")
	r.Until("the commands that only read", composeOffers+`.length > 3`)
	r.Shot("held")
	if r.Shows("/undo") {
		t.Error("A command that changes the conversation is offered.")
	}
	r.Type("status")
	r.Press("Enter")
	r.Until("what the command said", `document.querySelector('.said1')?.innerText.length > 20`)
	r.Shot("held-status")
	r.Type("/undo")
	r.Press("Enter")
	r.See("only the window that holds it can run it")
	r.Clear()
	r.ReachBack("Clone it and go on here")
	r.Press("Enter")
	r.Until("the clone", `location.pathname !== '/webapp/chat/`+session+`' && document.activeElement === `+message)
	r.Type("Mine now")
	r.Press("Enter")
	r.composeHolds("")
	r.Eventually("the message in the clone", func() bool { return composeAsked(m, "Mine now") })

	// Once the terminal is gone for good the first conversation is free.
	r.Visit("chat/" + session)
	r.See("holds this conversation")
	stop()
	r.detach()
	r.See("The window that held this conversation lost its connection.")
	r.Until("a countdown", `/for (\d+m )?\d+s more/.test(document.querySelector('.held').innerText)`)
	r.Shot("held-claimed")
	r.Within(100*time.Second, "the message field", message)
}

// TestChatComposeScroll scrolls the transcript from the field, unless the text itself has to scroll.
func TestChatComposeScroll(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Say("Say hello.")
	r.Session()
	r.Eval(`(async () => { const { panels } = await import('/webapp/js/chat/panels.js'); return !!panels })()`, nil)
	r.Press("PageUp", "PageDown", "Ctrl+Home", "Ctrl+End")
	r.Until("the focus still in the field", `document.activeElement === `+message)
	for range 30 {
		r.Press("Shift+Enter")
	}
	r.Until("a field that stops growing and scrolls", message+`.scrollHeight > `+message+`.clientHeight && `+message+`.clientHeight <= 222`)
	r.Until("the last line in sight", message+`.scrollTop + `+message+`.clientHeight >= `+message+`.scrollHeight - 2`)
	r.Press("Ctrl+Home")
	r.Until("the caret at the start of the text", message+`.selectionStart === 0`)
}

// TestChatComposeTaken offers what an undo took back, and leaves the draft alone.
func TestChatComposeTaken(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Say("water the leeks")
	session := r.Session()
	r.Idle(session)
	r.Type("/undo")
	r.Press("Enter")
	r.Until("the request, open for an answer", `(() => { const b = document.querySelector('.pane.active .ask .btn.go'); return b && !b.disabled && b.getAttribute('aria-disabled') !== 'true' })()`)
	r.Press("Ctrl+Alt+1")
	r.See("This went back with what you undid")
	r.composeHolds("")
	r.Type("my own words")
	r.composeHolds("my own words")
	r.Shot("taken")
	r.ReachBack("Put it in the field")
	r.Press("Enter")
	r.composeHolds("water the leeks\n\nmy own words")
	r.Gone("This went back with what you undid")
}

// composeServices answers for GitHub and Linear on loopback. The server looks links up at fixed addresses through the proxy and with the
// certificates its environment names, so the stand-in is a proxy that leads every address to answer, with a certificate for both names.
func composeServices(t *testing.T, answer http.HandlerFunc) (proxy string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	about := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Stand-in"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"api.github.com", "api.linear.app"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, about, about, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(scratch(t), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", ca)
	site := httptest.NewUnstartedServer(answer)
	site.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	site.StartTLS()
	t.Cleanup(site.Close)
	way := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "Only tunnels.", http.StatusBadRequest)
			return
		}
		there, err := net.Dial("tcp", site.Listener.Addr().String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer there.Close()
		here, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer here.Close()
		_, _ = io.WriteString(here, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(there, here); _ = there.Close() }()
		_, _ = io.Copy(here, there)
	}))
	t.Cleanup(way.Close)
	return way.URL
}

const composePull = `{"title":"Water the leeks twice a day","state":"open","draft":false,"merged":false,"head":{"ref":"more-water"},
"base":{"ref":"main","repo":{"full_name":"garden/beds","private":true}},"user":{"login":"robin"},"body":"The leeks dry out in July.","html_url":"https://github.com/garden/beds/pull/12",
"additions":14,"deletions":3,"changed_files":2,"updated_at":"2026-12-01T10:00:00Z","labels":[{"name":"summer","color":"ffcc00"}]}`

const composeIssue = `{"data":{"organization":{"urlKey":"garden"},"issue":{"identifier":"BED-7","title":"Slugs in the lettuce","description":"They come at night.",
"url":"https://linear.app/garden/issue/BED-7","priority":2,"priorityLabel":"High","updatedAt":"2026-12-01T10:00:00Z","state":{"name":"In Progress","type":"started"},
"creator":{"name":"Kim"},"assignee":{"name":"Robin"},"team":{"key":"BED","name":"Beds"},"project":{"name":"Summer"},"labels":{"nodes":[{"name":"pests","color":"#00aa00"}]}}}}`

// TestChatComposeLinks shows the card of a pull request and of an issue, and attaches one in place of its link.
func TestChatComposeLinks(t *testing.T) {
	var asked atomic.Int32
	proxy := composeServices(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		asked.Add(1)
		switch {
		case r.Host == "api.github.com" && r.URL.Path == "/repos/garden/beds/pulls/12":
			fmt.Fprint(w, composePull)
		case r.Host == "api.linear.app":
			fmt.Fprint(w, composeIssue)
		default:
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		}
	})
	r := composeTalk(t, newModel(t), options{Prepare: func(r *rig) {
		for name, value := range map[string]string{"GH_TOKEN": "stand-in", "LINEAR_API_KEY": "stand-in", "HTTPS_PROXY": proxy, "https_proxy": proxy} {
			t.Setenv(name, value)
		}
		r.Restart()
	}})
	r.Allow("400", "404", "412", "503", "500")
	r.Type("look at https://github.com/garden/beds/pull/12")
	r.See("Water the leeks twice a day")
	r.See("by robin, more-water into main, +14 −3 in 2 files") // From PullRequest. The card alone says it otherwise.
	r.See("The leeks dry out in July.")
	r.Shot("link-pull")
	r.ReachBack("Attach it")
	r.Press("Enter")
	r.composeHolds("look at @pr:garden/beds#12")
	r.Gone("Water the leeks twice a day")
	r.Clear()
	r.Type("https://linear.app/garden/issue/BED-7")
	r.See("Slugs in the lettuce")
	r.See("High, team Beds, project Summer, assigned to Robin") // From Issue.
	r.Shot("link-issue")
	r.Clear()
	r.Type("https://github.com/garden/beds/pull/99")
	r.See("No preview of the link.")
	r.Clear()
	before := asked.Load()
	r.Type("https://example.com/garden is a link nobody previews")
	r.Until("no card", `!document.querySelector('.linkcard')`)
	if asked.Load() != before {
		t.Error("A link that has no preview was looked up.")
	}
}

// TestChatComposeLooks takes the pictures of the field in the light and on a phone.
func TestChatComposeLooks(t *testing.T) {
	for name, o := range map[string]options{"light": {Light: true}, "phone": {Phone: true}} {
		t.Run(name, func(t *testing.T) {
			m := newModel(t)
			r := composeTalk(t, m, o)
			r.Shot(name + "-new")
			session, end := r.composeBusy(m, "work for long")
			for _, text := range []string{"Open a pull request with the numbers before and after.", "Then tell me which of the other two needs the same."} {
				r.Say(text)
			}
			r.Eventually("two that wait", func() bool { return len(r.composeQueue(session)) == 2 })
			r.Type("/co")
			r.Until("the commands", composeOffers+`.length > 1`)
			r.Shot(name + "-commands")
			r.Clear()
			r.composeGive("drop", ".pane.active .talk", "", composeFile{"leek.png", "image/png", composePicture(320, 200)}, composeFile{"plan.md", "text/markdown", []byte("# Plan")}, composeFile{"empty.txt", "text/plain", nil})
			r.Eventually("two attachments", func() bool { return len(r.composeStaged(session)) == 2 })
			r.See("This file is empty")
			r.composePaste(strings.Repeat("a line of the paste\n", 30))
			r.Type(" is what it wrote")
			r.Shot(name + "-full")
			var wide bool
			r.Eval(`document.documentElement.scrollWidth > innerWidth || document.querySelector('.composer').scrollWidth > document.querySelector('.composer').clientWidth + 1`, &wide)
			if wide {
				t.Error("The field is wider than the window.")
			}
			r.Clear()
			r.Press("Alt+Q")
			r.Until("the queue", `document.querySelectorAll('.qrow').length === 2`)
			r.Shot(name + "-queue")
			end()
		})
	}
}
