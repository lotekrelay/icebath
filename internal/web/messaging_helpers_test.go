package web

import (
	"bufio"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
)

// msgNetwork is an IRC server on loopback, the stand-in for a chat app: it takes one agent, keeps what the agent says, and lets a test write to it
// as other people.
type msgNetwork struct {
	Host string
	Port string

	mu     sync.Mutex
	refuse string // Why it takes nobody, such as a wrong password. Empty takes everybody.
	agent  net.Conn
	nick   string
	said   []string
	sent   int // How many messages people wrote. Each has the ID "m" and its number.
}

func msgIRC(t *testing.T) *msgNetwork {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	n := &msgNetwork{}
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

func (n *msgNetwork) serve(conn net.Conn) {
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
			refuse := n.refuse
			if refuse == "" {
				n.agent, n.nick = conn, nick
			}
			n.mu.Unlock()
			if refuse != "" {
				fmt.Fprintf(conn, ":irc.test 464 %s :%s\r\n", nick, refuse)
				return
			}
			fmt.Fprintf(conn, ":irc.test 001 %s :Welcome\r\n", nick)
		case "PING":
			fmt.Fprintf(conn, ":irc.test PONG irc.test %s\r\n", rest)
		case "PRIVMSG", "TAGMSG":
			n.mu.Lock()
			n.said = append(n.said, rest)
			n.mu.Unlock()
		default:
			// A line with message tags in front, such as a reaction.
			if strings.HasPrefix(command, "@") {
				n.mu.Lock()
				n.said = append(n.said, lines.Text())
				n.mu.Unlock()
			}
		}
	}
}

// Refuse has the network take nobody and say why. Empty lets everybody in again.
func (n *msgNetwork) Refuse(why string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.refuse = why
}

// Write sends the agent a direct message from somebody.
func (n *msgNetwork) Write(from, text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.agent != nil {
		n.sent++
		fmt.Fprintf(n.agent, "@msgid=m%d :%s!%s@host.test PRIVMSG %s :%s\r\n", n.sent, from, from, n.nick, text)
	}
}

// Said returns what the agent said, oldest first, each as "<to> :<text>".
func (n *msgNetwork) Said() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.said...)
}

// msgSet writes settings of the server from the terminal.
func msgSet(r *rig, values ...string) {
	r.t.Helper()
	request := &configv1.SetAllRequest{Consented: true}
	for i := 0; i < len(values); i += 2 {
		request.Values = append(request.Values, &configv1.KeyValue{Key: values[i], Value: values[i+1]})
	}
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).SetAll, request)
}

// connectIRC sets the stand-in up from the terminal, for the tests that begin with a connected app.
func (n *msgNetwork) connect(r *rig) {
	r.t.Helper()
	msgSet(r, "gateway.irc.server", n.Host, "gateway.irc.port", n.Port, "gateway.irc.use_tls", "false", "gateway.irc.nickname", "icebot", "gateway.irc.enabled", "true")
}

// msgProfiles makes more profiles, each a place for another agent. A connection with the password may, which the terminal's may not.
func msgProfiles(r *rig, names ...string) {
	r.t.Helper()
	owner, err := icebath.Remote(r.t.Context(), "http://icebath:"+url.QueryEscape(password(r))+"@"+r.Address, icebath.ClientOptions{Label: icebath.Label{Name: "test-owner", Kind: icebath.KindCLI}})
	if err != nil {
		r.t.Fatal(err)
	}
	defer owner.Close()
	for _, name := range names {
		ask(r, profilev1connect.NewProfileServiceClient(owner.Conn()).Create, &profilev1.CreateRequest{Name: name, Clone: true})
	}
}

// msgSecond starts another icebath beside the one of the window, in a folder of its own.
func (r *rig) msgSecond(t *testing.T) *rig {
	t.Helper()
	other := &rig{tab: &tab{t: t}, Dir: filepath.Join(filepath.Dir(r.Dir), "second")}
	other.start(t, "127.0.0.1:0")
	t.Cleanup(other.stop)
	other.attach(t, terminal)
	return other
}

// msgPairUp has one icebath reach another under a name, from the terminal.
func msgPairUp(r, other *rig, name string) {
	r.t.Helper()
	key := ask(other, mcpv1connect.NewMcpServiceClient(other.Conn).Endpoint, &mcpv1.EndpointRequest{}).GetKey()
	ask(r, peersv1connect.NewPeersServiceClient(r.Conn).Save, &peersv1.SaveRequest{Peer: &peersv1.Peer{Name: name, Url: "http://" + other.Address}, Key: key})
}

// msgArrivedAt waits for the page to be ready and closes what the arrival says, so the keys go to the page. Without one Escape would go back.
func (r *rig) msgArrivedAt(what, condition string) {
	r.t.Helper()
	r.Until(what, condition)
	if r.Has(".arrive .hand") {
		r.Press("Escape")
		r.Until("the arrival to go", `!document.querySelector('.arrive .hand')`)
	}
}
