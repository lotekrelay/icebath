package compose_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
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

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// services answers for GitHub and Linear on loopback. The server looks links up at fixed addresses through the proxy and with the
// certificates its environment names, so the stand-in is a proxy that leads every address to answer, with a certificate for both names.
func services(t *testing.T, answer http.HandlerFunc) (proxy string) {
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
	t.Setenv("SSL_CERT_FILE", file(t, "ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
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

const pull = `{"title":"Water the leeks twice a day","state":"open","draft":false,"merged":false,"head":{"ref":"more-water"},
"base":{"ref":"main","repo":{"full_name":"garden/beds","private":true}},"user":{"login":"robin"},"body":"The leeks dry out in July.","html_url":"https://github.com/garden/beds/pull/12",
"additions":14,"deletions":3,"changed_files":2,"updated_at":"2026-12-01T10:00:00Z","labels":[{"name":"summer","color":"ffcc00"}]}`

const issue = `{"data":{"organization":{"urlKey":"garden"},"issue":{"identifier":"BED-7","title":"Slugs in the lettuce","description":"They come at night.",
"url":"https://linear.app/garden/issue/BED-7","priority":2,"priorityLabel":"High","updatedAt":"2026-12-01T10:00:00Z","state":{"name":"In Progress","type":"started"},
"creator":{"name":"Kim"},"assignee":{"name":"Robin"},"team":{"key":"BED","name":"Beds"},"project":{"name":"Summer"},"labels":{"nodes":[{"name":"pests","color":"#00aa00"}]}}}}`

// TestLinkPreview types links to a pull request, an issue and an item that is not there, and attaches one.
func TestLinkPreview(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		var pulls, issues atomic.Int32
		proxy := services(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Host == "api.github.com" && r.URL.Path == "/repos/garden/beds/pulls/12":
				pulls.Add(1)
				fmt.Fprint(w, pull)
			case r.Host == "api.linear.app":
				issues.Add(1)
				fmt.Fprint(w, issue)
			default:
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			}
		})
		t.Setenv("GH_TOKEN", "stand-in")
		t.Setenv("LINEAR_API_KEY", "stand-in")
		o.Prepare = func(string, link.Conn) {
			for _, name := range []string{"HTTPS_PROXY", "https_proxy"} {
				t.Setenv(name, proxy)
			}
		}
		r := start(t, o)
		r.Type("look at https://github.com/garden/beds/pull/12")
		r.See("Water the leeks twice a day")
		if o.Size != harness.Small { // A low window shows the first line alone.
			r.See("by robin, more-water into main, +14 -3 in 2 files, private") // From PullRequest. The card alone says it otherwise.
			r.See("The leeks dry out in July.")
		}
		r.Shot("preview-pull" + look)
		r.TabTo("button", "Attach it")
		r.Keys("enter")
		r.Until("the reference in place of the link", func() bool {
			return r.draft().Text == "look at @pr:garden/beds#12" && r.Focus() == "textbox Message"
		})
		r.Gone("Water the leeks twice a day")
		r.Keys("ctrl+u")

		r.Type("https://linear.app/garden/issue/BED-7")
		r.See("Slugs in the lettuce")
		if o.Size != harness.Small {
			r.See("High, team Beds, project Summer, assigned to Robin, pests") // From Issue.
		}
		r.Shot("preview-issue" + look)
		r.Keys("ctrl+u")

		r.Type("https://github.com/garden/beds/pull/99")
		r.See("No preview of the link. The pull request does")
		r.Shot("preview-missing" + look)
		r.Keys("ctrl+u")
		r.Type("https://example.com/") // A link that no service previews says nothing.
		r.Advance(time.Second)
		if r.Shows("preview") {
			t.Fatal(r.Text())
		}
		if pulls.Load() != 1 || issues.Load() != 1 {
			t.Fatalf("The services were asked %d and %d times for one card each.", pulls.Load(), issues.Load())
		}
	})
}

// TestRefusedChanges drives every change to the queue, an attachment and a shell line in a conversation another window holds. Each one is
// refused, and each refusal is said.
func TestRefusedChanges(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		id := ""
		r := start(t, o)
		gate := make(chan struct{})
		defer close(gate)
		r.model.On("theirs", harness.Say{Text: "Done.", Until: gate})
		send := func(text string) {
			done, err := r.agent().Send(ctx(t), &agentv1.SendRequest{SessionId: id, Text: text, Surface: icebath.KindTUI})
			if err != nil {
				t.Fatal(err)
			}
			id = done.GetSessionId()
		}
		send("theirs")
		r.Until("their reply", func() bool { return r.asked("theirs") })
		send("their first")
		send("their second")
		r.Act(func() { r.chat.Open("", id) })
		r.Until("their queue", func() bool { return len(r.texts()) == 2 && r.chat.Busy() })
		r.Keys("alt+q")
		r.Until("the panel", func() bool { return strings.HasSuffix(r.Focus(), "Waiting messages") })
		before := r.texts()
		for _, key := range []string{"x", "]", "s", "shift+x"} {
			r.Keys(key)
			if key == "shift+x" {
				r.See("will not be sent")
				r.Keys("y")
			}
			r.See("This session is open in another window.")
			r.Shot("queue-refused" + look)
			r.Keys("alt+q") // The panel opens without what it said before.
			r.Until("the field", func() bool { return r.Focus() == "textbox Message" })
			r.Keys("alt+q")
			r.Until("the panel", func() bool { return strings.HasSuffix(r.Focus(), "Waiting messages") })
			r.Gone("This session is open in another window.")
		}
		if !slices.Equal(r.texts(), before) {
			t.Fatalf("The queue of the other window changed to %q.", r.texts())
		}
		r.Keys("esc")
		r.Until("the field", func() bool { return r.Focus() == "textbox Message" })
		r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
		r.Until("the refused image", func() bool { return r.Shows("✕") })
		r.Shot("attach-refused" + look)
		r.Keys("esc")
		r.Gone("This session is open in another window.")

		if _, err := r.agent().Attach(ctx(t), &agentv1.AttachRequest{SessionId: id, Data: picture(), Name: "theirs.png"}); err != nil {
			t.Fatal(err)
		}
		r.See("theirs.png")
		r.Keys("backspace")
		r.See("This session is open in another window.")
		r.Shot("detach-refused" + look)
		if len(r.staged()) != 1 {
			t.Fatal("The attachment of the other window went.")
		}
		r.Keys("esc")
		r.Gone("This session is open in another window.")

		// Their message steers the reply they stop, so everything of theirs is held.
		if _, err := r.agent().SetBusy(ctx(t), &agentv1.SetBusyRequest{SessionId: id, Mode: "steer"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.agent().Send(ctx(t), &agentv1.SendRequest{SessionId: id, Text: "their third", Surface: icebath.KindTUI, KeepStaged: true}); err != nil {
			t.Fatal(err)
		}
		r.Until("it to steer", func() bool { return len(r.texts()) == 3 })
		if _, err := r.agent().Stop(ctx(t), &agentv1.StopRequest{SessionId: id}); err != nil {
			t.Fatal(err)
		}
		r.Until("their queue to be held", func() bool { return r.queue().GetHeld() != "" })
		r.Keys("alt+q")
		r.See("Send the held now")
		r.Until("the panel", func() bool { return strings.HasSuffix(r.Focus(), "Waiting messages") })
		r.Keys("r")
		r.See("This session is open in another window.")
		if r.queue().GetHeld() == "" {
			t.Fatal("The queue of the other window was released.")
		}
		r.Keys("esc")
		r.Until("the field", func() bool { return r.Focus() == "textbox Message" })
		r.Type("!echo le''eks")
		r.Keys("enter")
		r.Until("how the line went", func() bool {
			return strings.Contains(strings.Join(strings.Fields(r.Text()), " "), "Clone it to change it here.")
		})
		r.Shot("line-refused" + look)
	})
}

// TestEditor writes the message in the editor $EDITOR names, and says when that fails.
func TestEditor(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "sh "+file(t, "editor.sh", []byte("printf ' and more' >> \"$1\"\n")))
	r := start(t, harness.Options{})
	r.Type("one")
	r.Keys("ctrl+j")
	r.Type("two")
	r.holds("one\ntwo")
	r.Keys("ctrl+g")
	r.holds("one\ntwo and more")
	t.Setenv("EDITOR", "false")
	r.Keys("ctrl+g")
	r.See("The editor did not open")
	r.holds("one\ntwo and more")
}

// TestNextWindow opens another window with the file the first one kept, which has the drafts and the history.
func TestNextWindow(t *testing.T) {
	var kept []byte
	t.Run("first", func(t *testing.T) {
		r := start(t, harness.Options{})
		r.say("water the leeks")
		r.Act(func() { r.chat.Open("", "") })
		r.Until("a new conversation", func() bool { return r.chat.ID == "" })
		r.Type("half a thought")
		from, err := link.File()
		if err != nil {
			t.Fatal(err)
		}
		r.Until("the draft to be kept", func() bool {
			kept, _ = os.ReadFile(from)
			return strings.Contains(string(kept), "half a thought") && strings.Contains(string(kept), "water the leeks")
		})
	})
	t.Run("next", func(t *testing.T) {
		r := start(t, harness.Options{Prepare: func(string, link.Conn) {
			to, err := link.File()
			if err == nil {
				err = os.MkdirAll(filepath.Dir(to), 0o700)
			}
			if err == nil {
				err = os.WriteFile(to, kept, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}})
		r.holds("half a thought")
		r.Keys("ctrl+u", "ctrl+up")
		r.holds("water the leeks")
	})
}

// TestServerElsewhere works with a server that cannot read the files of this computer: they go as bytes. Then the server goes away, and
// the completion says so.
func TestServerElsewhere(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		o.Joins = true
		r := start(t, o)
		address, end := harness.Ending(t)
		r.moves(address)
		r.model.Connect(t, r.Conn)
		r.skips()
		if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(ctx(t), &configv1.SetRequest{Key: "agent.image_input_mode", Value: "native"}); err != nil {
			t.Fatal(err)
		}
		shot, notes := file(t, "shot.png", picture()), file(t, "notes.txt", []byte("Buy leeks."))
		r.Paste(shot + " " + notes)
		r.Until("both to be staged", func() bool { return len(r.staged()) == 2 && r.draft().Text == "" })
		for _, s := range r.staged() {
			if strings.HasPrefix(s.GetPath(), filepath.Dir(shot)) || strings.HasPrefix(s.GetPath(), filepath.Dir(notes)) {
				t.Fatalf("The server reads %s from this computer.", s.GetPath())
			}
		}
		// A file this computer cannot read is refused with its reason.
		locked := file(t, "locked.png", picture())
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		r.Paste(locked)
		r.See("was not attached")
		r.Keys("ctrl+u")
		r.Type("read both")
		r.Keys("enter")
		r.Until("both at the model", func() bool { return r.asked("Buy leeks") && r.asked("image_url") })
		r.idle()

		end()
		r.Type("/sta")
		r.See("No completion.")
		r.Shot("no-completion" + look)
	})
}

// TestLooks walks through the states of the field and its panels in the three windows of the pictures.
func TestLooks(t *testing.T) {
	for name, o := range map[string]harness.Options{"dark": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			shot := func(state string) { r.Shot(state + "-" + name) }
			r.Type("/sta")
			r.See("Tab takes it")
			shot("slash")
			r.Keys("ctrl+u")
			r.Type("/btw ")
			r.See("<question>")
			shot("slash-argument")
			r.Keys("ctrl+u")
			r.Type("cook @")
			r.See("@file:")
			shot("references")
			r.Keys("ctrl+u")
			r.Paste(file(t, "my shot.png", picture()))
			r.Until("the image", func() bool { return len(r.staged()) == 1 })
			r.Paste(file(t, "a rather long name for the notes of the garden.txt", []byte("Buy leeks.")))
			r.Until("the file", func() bool { return len(r.staged()) == 2 && r.draft().Text == "" })
			r.Paste(strings.Repeat("a line of a long paste\n", 30))
			r.See("Tab unfolds the paste")
			shot("chips")
			r.Keys("enter")
			r.Until("the message to go", func() bool { return len(r.staged()) == 0 && r.asked("a line of a long paste") })
			r.idle()

			r.Type("!echo leeks; exit 3")
			r.Keys("enter")
			r.See("exit code 3")
			shot("line-failed")
			r.Keys("esc")
			r.Gone("exit code 3")
			r.Type("!for i in 1 2 3 4 5 6; do echo leek number $i; done; sleep 60")
			r.Keys("enter")
			r.See("leek number 6")
			shot("line-running")
			r.Keys("esc")
			r.See("stopped")
			shot("line-stopped")
			r.Keys("esc", "ctrl+k")
			r.Type("Shell lines")
			r.See("Shell lines")
			r.Keys("enter")
			r.Until("the panel", func() bool { return strings.HasSuffix(r.Focus(), "Shell lines") })
			shot("lines")
			r.Keys("esc")
			r.Until("the field", func() bool { return r.Focus() == "textbox Message" })

			defer r.busy()()
			for _, text := range []string{"first one with rather more words than fit on a line of eighty columns, so it is cut", "second one", "third one", "fourth one"} {
				r.Type(text)
				r.Keys("enter")
				r.Until(text+" to wait", func() bool { return slices.Contains(r.texts(), text) })
			}
			r.See("Alt+Q opens the queue")
			shot("strip")
			r.Keys("alt+q")
			r.Until("the panel", func() bool { return strings.HasSuffix(r.Focus(), "Waiting messages") })
			shot("queue")
			r.Keys("shift+x")
			r.See("will not be sent")
			shot("queue-clear")
			r.Keys("n")
			r.Gone("will not be sent")
			r.Keys("e")
			r.See("A waiting message.")
			shot("queue-edit")
			r.Keys("esc", "esc")
			r.Act(func() {
				r.chat.Write(thread.Draft{Text: "a message that came back", Why: "The provider is not connected. Sign in to it again."})
			})
			r.See("Sign in to it again.")
			shot("came-back")
			r.Act(func() { r.chat.Write(thread.Draft{}) })

			// What a message can be made of.
			locked := file(t, "locked.png", picture())
			if err := os.Chmod(locked, 0); err != nil {
				t.Fatal(err)
			}
			r.Paste(locked)
			r.See("Permission denied.")
			shot("refused")
			r.Keys("ctrl+u", "esc")
			r.Gone("Permission denied.")
			r.Paste(file(t, "paper.pdf", pdf(4)))
			r.Until("the PDF", func() bool { return len(r.staged()) > 0 && r.draft().Text == "" })
			shot("pdf")
			r.Keys("backspace") // The pages of a PDF are one attachment.
			r.Until("nothing staged", func() bool { return len(r.staged()) == 0 })
			r.Type("see: ")
			r.Paste(strings.Repeat("log line\n", 20) + "the end")
			r.See("Keep it in a file")
			shot("keep")
			r.Keys("ctrl+s")
			r.Until("the file in the draft", func() bool { return strings.HasPrefix(r.draft().Text, "see: [Pasted text #") })
			shot("kept")
			r.Act(func() { r.chat.Write(thread.Draft{}) })
			r.Paste(strings.Repeat("a line of a very long log\n", 50_000))
			r.See("much for the agent")
			shot("large-paste")
			r.Act(func() { r.chat.Write(thread.Draft{Text: "a line of a long paste", Edits: r.said()[0].GetId()}) })
			r.See("Sent again, it takes back")
			shot("edit")
			r.Keys("esc")
			r.Until("the paste that was there before", func() bool { return r.draft().Edits == 0 && len(r.draft().Folds) == 1 })
			r.Act(func() { r.chat.Write(thread.Draft{}) })
			r.holds("")
			before := strings.Count(r.Text(), "work for long")
			r.Type("work for lo")
			r.Until("the rest of the line", func() bool { return strings.Count(r.Text(), "work for long") > before })
			shot("ghost")
			r.Keys("ctrl+u")
			r.Keys("alt+i")
			r.See("No desktop session is available")
			shot("clipboard")
		})
	}
}

// TestStartThatFails attaches an image in a conversation that cannot start. The message stays as it was written, and goes once it can.
func TestStartThatFails(t *testing.T) {
	r := start(t, harness.Options{})
	good := r.chat.Start.Get()
	r.Act(func() { r.chat.Start.Set(thread.Start{Directory: "not/absolute"}) })
	r.Type("what is this")
	r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
	r.Keys("enter")
	r.See("Start the conversation failed")
	r.Gone("It goes out once the attachment is there.")
	r.Gone("Attaching")
	if r.draft().Text != "what is this" || r.chat.ID != "" || len(r.model.Asked()) != 0 {
		t.Fatalf("The draft is %q in session %q, and the model was asked %q.", r.draft().Text, r.chat.ID, r.model.Asked())
	}
	r.Act(func() { r.chat.Start.Set(good) })
	r.Paste("data:image/png;base64," + base64.StdEncoding.EncodeToString(picture()))
	r.Keys("enter")
	r.Until("both at the model", func() bool { return r.asked("what is this") && r.asked("image_url") })
}

// TestKeepPasteInAFile keeps a folded paste on the server, so the model gets the name of the file and not the text.
func TestKeepPasteInAFile(t *testing.T) {
	r := start(t, harness.Options{})
	var lines []string
	for i := range 30 {
		lines = append(lines, fmt.Sprintf("log line %d", i))
	}
	log := strings.Join(lines, "\n")
	r.Type("see: ")
	r.Paste(log)
	r.See("Keep it in a file")
	r.See("The agent then reads the file, not the text.")
	r.Shot("keep")
	r.Keys("ctrl+s")
	r.Until("the file in the draft", func() bool {
		return strings.HasPrefix(r.draft().Text, "see: [Pasted text #") && strings.HasSuffix(r.draft().Text, "]")
	})
	r.Gone("Keep it in a file")
	r.Shot("kept")
	placeholder := strings.TrimPrefix(r.draft().Text, "see: ")
	_, path, _ := strings.Cut(strings.TrimSuffix(placeholder, "]"), "→ ")
	if saved, err := os.ReadFile(path); err != nil || string(saved) != log {
		t.Fatalf("The file %s holds %q: %v", path, saved, err)
	}
	r.Type(" thanks")
	r.Keys("enter")
	r.Until("the message at the model", func() bool { return r.asked("thanks") })
	if !r.asked(placeholder) || r.asked("log line 7") {
		t.Fatalf("The model was asked %q.", r.model.Asked())
	}
	r.idle()

	// The button does the same, and Enter pressed meanwhile waits for the file.
	r.Paste(log)
	r.See("Keep it in a file")
	r.Press("ctrl+s")
	r.Press("enter")
	r.Until("the second message at the model", func() bool { return len(r.said()) == 2 })
	if r.asked("log line 7") {
		t.Fatal("The message went without waiting for the file.")
	}
	r.idle()
	r.Paste(log)
	r.See("Keep it in a file")
	r.Keys("shift+tab")
	if r.Focus() != "button Keep it in a file" {
		t.Fatalf("Shift+Tab went to %s.", r.Focus())
	}
	r.Keys("enter")
	r.Until("the file in the draft", func() bool {
		return strings.HasPrefix(r.draft().Text, "[Pasted text #") && r.Focus() == "textbox Message"
	})
}

// TestPasteThatCannotBeKept has a pastes folder the server cannot make. The draft stays, and still goes whole.
func TestPasteThatCannotBeKept(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		r := start(t, o)
		if err := os.WriteFile(filepath.Join(r.Dir, "profiles", "default", "pastes"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		r.Paste(strings.Repeat("log line\n", 20) + "the end")
		r.See("Keep it in a file")
		before := r.draft()
		r.Keys("ctrl+s")
		r.See("Could not create the pastes folder")
		r.Shot("keep-refused" + look)
		if now := r.draft(); now.Text != before.Text || !slices.Equal(now.Folds, before.Folds) || len(r.model.Asked()) != 0 {
			t.Fatalf("The draft became %q with %d pastes.", now.Text, len(now.Folds))
		}
		r.Keys("esc")
		r.Gone("Could not create the pastes folder")
		r.Keys("enter")
		r.Until("the whole paste at the model", func() bool { return r.asked(`log line\nlog line\nthe end`) })
	})
}

// TestLargePaste names the way out for a paste that takes much of the context, wherever the caret is, and moves nothing by itself.
func TestLargePaste(t *testing.T) {
	r := start(t, harness.Options{})
	r.Paste(strings.Repeat("a line of a very long log\n", 6000))
	r.See("much for the agent. Ctrl+S keeps it in a file.")
	r.Type(" and so on")
	r.See("much for the agent. Ctrl+S keeps it in a file.")
	r.Shot("large-paste")
	if len(r.draft().Folds) != 1 {
		t.Fatal("The paste moved by itself.")
	}
	r.Keys("ctrl+s")
	r.Until("the file in the draft", func() bool {
		return strings.HasPrefix(r.draft().Text, "[Pasted text #") && strings.HasSuffix(r.draft().Text, "] and so on")
	})
}

// TestUnfoldedPasteIsWhole unfolds a paste that starts and ends like the label that stands for it.
func TestUnfoldedPasteIsWhole(t *testing.T) {
	r := start(t, harness.Options{})
	text := "[[ first\n" + strings.Repeat("more\n", 12) + "last ]]"
	r.Paste(text)
	r.See("Tab unfolds the paste")
	r.Keys("tab")
	r.holds(text)
}

// TestKeptUntilAModelAnswers writes the first message on a server that has no model yet. The message is kept, comes back to be changed,
// and goes out by itself once a model answers.
func TestKeptUntilAModelAnswers(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := fresh(t, o)
			r.Type("water the leeks")
			r.Keys("enter")
			r.See("Your message is kept")
			r.See("Alt+Q takes it back")
			if r.chat.First.Held != "water the leeks" || r.draft().Text != "" {
				t.Fatalf("%q is kept and %q is in the field.", r.chat.First.Held, r.draft().Text)
			}
			r.Shot("kept-message-" + name)

			// It comes back before what was written since.
			r.Type("and the beans")
			r.Keys("alt+q")
			r.holds("water the leeks\n\nand the beans")
			r.Gone("Alt+Q takes it back")
			if r.chat.First.Held != "" || r.Focus() != "textbox Message" {
				t.Fatalf("%q is still kept, and %s has the keyboard.", r.chat.First.Held, r.Focus())
			}
			r.Act(func() { r.chat.Write(thread.Draft{}) })

			// A paste comes back folded.
			log := strings.Repeat("log line\n", 20) + "the end"
			r.Paste(log)
			r.Keys("enter")
			r.See("Alt+Q takes it back")
			r.Keys("alt+q")
			r.Until("the folded paste", func() bool { return len(r.draft().Folds) == 1 && r.draft().Full() == log })
			r.Keys("enter")
			r.See("Alt+Q takes it back")

			// It goes on waiting once the person skipped setup, which only the line above the field then says.
			skipSetup(t, r.Conn)
			r.See("kept until a model answers")
			r.Gone("Your message is kept")
			r.Shot("kept-after-skip-" + name)
			r.model.Connect(t, r.Conn)
			r.Until("the message at the model", func() bool { return r.asked(`log line\nthe end`) })
			if r.asked("water the leeks") {
				t.Fatal("What was taken back went out.")
			}
		})
	}
}

// TestCloneOfAConversationABrowserHolds writes in a conversation a browser holds, and goes on in a clone with what is typed.
func TestCloneOfAConversationABrowserHolds(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		r := start(t, o)
		if _, err := serverv1connect.NewServerServiceClient(r.Conn).Declare(ctx(t), &serverv1.DeclareRequest{Client: &serverv1.Client{Name: "icebath-web", Kind: icebath.KindWebapp}}); err != nil {
			t.Fatal(err)
		}
		done, err := r.agent().Send(ctx(t), &agentv1.SendRequest{Text: "from the browser", Surface: icebath.KindWebapp})
		if err != nil {
			t.Fatal(err)
		}
		theirs := done.GetSessionId()
		page, err := r.agent().Watch(ctx(t), &agentv1.WatchRequest{SessionId: theirs})
		if err != nil {
			t.Fatal(err)
		}
		defer page.Close()
		go func() {
			for {
				if _, err := page.Receive(); err != nil {
					return
				}
			}
		}()
		r.Until("its reply", func() bool { return r.asked("from the browser") })
		r.Act(func() { r.chat.Open("", theirs) })
		r.See("A browser has this conversation open. Alt+Enter clones it")
		r.idle()

		log := strings.Repeat("log line\n", 20) + "the end"
		r.Type("mine: ")
		r.Paste(log)
		r.Keys("enter") // It is refused, and stays.
		r.Until("the refusal", func() bool { return r.draft().Why != "" && r.draft().Full() == "mine: "+log })
		r.See("Alt+Enter clones it")
		r.Shot("held-by-a-browser" + look)
		r.Keys("alt+enter")
		r.Until("the clone", func() bool { return r.chat.ID != "" && r.chat.ID != theirs && r.chat.Mine() })
		r.Until("what was typed in it", func() bool {
			return r.draft().Full() == "mine: "+log && r.draft().Why == "" && len(r.draft().Folds) == 1
		})
		r.See("from the browser")
		r.Gone("has this conversation open")
		if r.Focus() != "textbox Message" {
			t.Fatalf("%s has the keyboard.", r.Focus())
		}
		r.Shot("clone" + look)
		r.Keys("enter")
		r.Until("it at the model", func() bool { return r.asked("the end") })
		r.idle()
		clone := r.said()
		r.Act(func() { r.chat.Open("", theirs) })
		r.Until("their conversation", func() bool { return r.chat.ID == theirs && len(r.said()) == 1 })
		if len(clone) != 2 || r.draft().Text != "" {
			t.Fatalf("The clone has %d messages, and %q stayed behind.", len(clone), r.draft().Text)
		}
	})
}
