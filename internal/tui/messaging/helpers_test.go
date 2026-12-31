package messaging_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/messaging"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{messaging.Place()}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// ask makes a call of the test's own, which has to work.
func ask[Q, A any](t *testing.T, call func(context.Context, *Q) (*A, error), request *Q) *A {
	t.Helper()
	answer, err := call(background(t), request)
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

// sizes run a test in both windows.
func sizes(t *testing.T, run func(t *testing.T, name string, size style.Size)) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) { run(t, name, size) })
	}
}

// can waits until the button with a label takes a press, then presses its key.
func can(r *harness.Rig, label, key string) {
	r.T.Helper()
	r.Until("the button "+label+" to be ready", func() bool {
		return slices.ContainsFunc(r.Find(utility.Query{Role: "button"}), func(b *element.Host) bool {
			// A button that waits for another action is dim and nothing more.
			return b.Label() == label && b.State()&(style.Disabled|style.Busy) == 0 && r.Screen().At(b.Layout().Content.Point).Attrs&style.Dim == 0
		})
	})
	r.Keys(key)
}

// press goes to a button with Tab and presses it.
func press(r *harness.Rig, label string) {
	r.T.Helper()
	r.TabTo("button", label)
	r.Keys("enter")
}

// fill goes to a field with Tab and types into it in place of what it holds.
func fill(r *harness.Rig, label, text string) {
	r.T.Helper()
	r.TabTo("textbox", label)
	r.Keys("end")
	for range 60 {
		r.Press("backspace")
	}
	r.Type(text)
}

func pick(r *harness.Rig, words string) {
	r.T.Helper()
	r.Keys("/")
	r.Type(words)
	r.Keys("enter")
	r.See(words)
}

func set(t *testing.T, conn link.Conn, values ...string) {
	t.Helper()
	request := &configv1.SetAllRequest{Consented: true}
	for i := 0; i < len(values); i += 2 {
		request.Values = append(request.Values, &configv1.KeyValue{Key: values[i], Value: values[i+1]})
	}
	ask(t, configv1connect.NewConfigServiceClient(conn).SetAll, request)
}

func setting(t *testing.T, conn link.Conn, key string) string {
	t.Helper()
	return ask(t, configv1connect.NewConfigServiceClient(conn).Get, &configv1.GetRequest{Key: key}).GetSetting().GetValue()
}

func chatApp(t *testing.T, conn link.Conn, name string) *gatewayv1.App {
	t.Helper()
	for _, app := range ask(t, gatewayv1connect.NewGatewayServiceClient(conn).List, &gatewayv1.ListRequest{}).GetApps() {
		if app.GetName() == name {
			return app
		}
	}
	return nil
}

func profiles(t *testing.T, conn link.Conn, names ...string) {
	t.Helper()
	for _, name := range names {
		ask(t, profilev1connect.NewProfileServiceClient(conn).Create, &profilev1.CreateRequest{Name: name, Clone: true})
	}
}

// hostile is what somebody who means harm may write: a link, HTML, and characters that hide text or turn it around.
const hostile = "See [the notes](https://example.com/notes) <b>bold</b> and pay\u202efdp.exe\u200b now"

// harmless holds what somebody wrote to what the page may do with it.
func harmless(t *testing.T, r *harness.Rig) {
	t.Helper()
	r.See("the notes")
	if text := r.Text(); strings.ContainsAny(text, "\u202e\u200b") || !strings.Contains(text, `\u202E`) && !strings.Contains(text, `\u202e`) {
		t.Errorf("Hidden characters do not show as escapes:\n%s", text)
	}
	if links := harness.Opened(t); len(links) > 0 {
		t.Errorf("A link opened by itself: %v", links)
	}
}

// ircNetwork is an IRC server on loopback, the stand-in for a chat app: it takes one agent, keeps what the agent says, and lets a test write
// to it as other people.
type ircNetwork struct {
	Host, Port string

	mu    sync.Mutex
	agent net.Conn
	nick  string
	said  []string
}

func newIRC(t *testing.T) *ircNetwork {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	n := &ircNetwork{}
	n.Host, n.Port, _ = net.SplitHostPort(listener.Addr().String())
	t.Cleanup(func() {
		listener.Close()
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.agent != nil {
			n.agent.Close()
		}
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go n.serve(conn)
		}
	}()
	return n
}

func (n *ircNetwork) serve(conn net.Conn) {
	defer conn.Close()
	nick := ""
	for lines := bufio.NewScanner(conn); lines.Scan(); {
		command, rest, _ := strings.Cut(lines.Text(), " ")
		switch strings.ToUpper(command) {
		case "CAP":
			if strings.HasPrefix(rest, "REQ") {
				fmt.Fprint(conn, ":irc.test CAP * ACK :message-tags\r\n")
			}
		case "NICK":
			nick = rest
		case "USER":
			n.mu.Lock()
			n.agent, n.nick = conn, nick
			n.mu.Unlock()
			fmt.Fprintf(conn, ":irc.test 001 %s :Welcome\r\n", nick)
		case "PING":
			fmt.Fprintf(conn, ":irc.test PONG irc.test %s\r\n", rest)
		case "PRIVMSG", "TAGMSG":
			n.keep(rest)
		default:
			if strings.HasPrefix(command, "@") { // A line with message tags in front, such as a reaction.
				n.keep(lines.Text())
			}
		}
	}
}

func (n *ircNetwork) keep(line string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.said = append(n.said, line)
}

// Write sends the agent a direct message from somebody.
func (n *ircNetwork) Write(from, text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.agent != nil {
		fmt.Fprintf(n.agent, ":%s!%s@host.test PRIVMSG %s :%s\r\n", from, from, n.nick, text)
	}
}

// Said returns what the agent said, oldest first, each as "<to> :<text>".
func (n *ircNetwork) Said() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.said)
}

// connect sets the stand-in up, for the tests that begin with a connected app.
func (n *ircNetwork) connect(t *testing.T, conn link.Conn) {
	t.Helper()
	set(t, conn, "gateway.irc.server", n.Host, "gateway.irc.port", n.Port, "gateway.irc.use_tls", "false", "gateway.irc.nickname", "icebot", "gateway.irc.enabled", "true")
}

// relay is the part of a relay connector on loopback that keeps linked accounts: it mints link codes, says how each stands and links the
// account that uses one. It takes no relay connection, so the server's own link to it stays down.
type relay struct {
	URL string

	mu             sync.Mutex
	used, accounts []string
}

func newRelay(t *testing.T) *relay {
	c := &relay{}
	server := httptest.NewServer(http.HandlerFunc(c.answer))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	c.URL = server.URL
	return c
}

// Use links an account the way the shared bot does when somebody sends it the code.
func (c *relay) Use(code, account string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.used, c.accounts = append(c.used, code), append(c.accounts, account)
}

const linkedCode = "LINK-4821"

func (c *relay) answer(w http.ResponseWriter, r *http.Request) {
	var body struct{ Platform, Code, PlatformUserID string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	c.mu.Lock()
	defer c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch r.URL.Path {
	case "/manage/access/list":
		reply(map[string]any{"managedBy": "connector"})
	case "/manage/link":
		reply(map[string]any{"code": linkedCode, "expiresAt": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339)})
	case "/manage/link/state":
		state := "pending"
		if slices.Contains(c.used, body.Code) {
			state = "inactive"
		}
		reply(map[string]any{"state": state})
	case "/manage/link-status":
		accounts := []any{}
		for _, id := range c.accounts {
			accounts = append(accounts, map[string]any{"platformUserId": id, "displayName": "Robin", "linkedAt": time.Now().UTC().Format(time.RFC3339)})
		}
		reply(map[string]any{"statuses": []any{map[string]any{"platform": "telegram", "accounts": accounts}}})
	case "/manage/unlink":
		c.accounts = slices.DeleteFunc(c.accounts, func(id string) bool { return id == body.PlatformUserID })
		reply(map[string]any{"ok": true})
	default:
		http.NotFound(w, r)
	}
}
