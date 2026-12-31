package web

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// proxy stands between the browser and the server, the way a company's or a hosting service's does, and breaks what passes through it.
type proxy struct {
	Address string
	fail    atomic.Bool // Every call gets the proxy's own page in place of an answer.
	lose    atomic.Bool // Every call reaches the server, and its answer never comes back.
	mu      sync.Mutex
	held    bool
	open    map[net.Conn]bool
	free    *sync.Cond
}

// heldConn is a connection to the browser that can be held up and cut.
type heldConn struct {
	net.Conn
	p *proxy
}

func (c heldConn) Write(b []byte) (int, error) {
	c.p.mu.Lock()
	for c.p.held && c.p.open[c.Conn] {
		c.p.free.Wait()
	}
	c.p.mu.Unlock()
	return c.Conn.Write(b)
}

type heldListener struct {
	net.Listener
	p *proxy
}

func (l heldListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.p.mu.Lock()
	l.p.open[c] = true
	l.p.mu.Unlock()
	return heldConn{c, l.p}, nil
}

// Hold keeps back everything the server says from now on.
func (p *proxy) Hold() { p.mu.Lock(); p.held = true; p.mu.Unlock() }

// Cut breaks every connection off, and lets new ones through.
func (p *proxy) Cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.open {
		if tcp, ok := c.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0)
		}
		_ = c.Close()
	}
	clear(p.open)
	p.held = false
	p.free.Broadcast()
}

func newProxy(t *testing.T, server string) *proxy {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{Address: l.Addr().String(), open: map[net.Conn]bool{}}
	p.free = sync.NewCond(&p.mu)
	on := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: server})
	on.ModifyResponse = func(answer *http.Response) error {
		if p.lose.Load() && answer.Request.Method == http.MethodPost {
			panic(http.ErrAbortHandler)
		}
		return nil
	}
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.fail.Load() && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("<html><head><title>502 Bad Gateway</title></head><body><h1>502 Bad Gateway</h1>upstream sent RST_STREAM</body></html>"))
			return
		}
		on.ServeHTTP(w, r)
	})}
	go func() { _ = s.Serve(heldListener{l, p}) }()
	t.Cleanup(func() { p.Cut(); _ = s.Close() })
	return p
}

// TestABrokenConnectionSpeaksPlainly breaks calls and a stream on their way, and reads what the person is told.
func TestABrokenConnectionSpeaksPlainly(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "asking"})
	r.Allow("502", "ERR_", "WebSocket", "Failed to load")
	p := newProxy(t, r.Address)
	link := strings.Replace(r.LaunchURL(url.Values{"to": {"asking"}}), r.Address, p.Address, 1)
	r.Go("about:blank")
	r.Go(link)
	r.Until("the page through the proxy", `location.host === '`+p.Address+`' && document.querySelector('.page:not([hidden]) form')`)
	r.Press("Escape")
	tells := func(what, id, words string) {
		r.t.Helper()
		r.Until(what, `document.querySelector('#`+id+` .outcome.bad')?.innerText.includes("`+words+`")`)
		for _, raw := range []string{"<", "502", "RST_STREAM", "stream", "fetch", "EOF", "NetworkError"} {
			var said string
			if r.Eval(`document.querySelector('#`+id+` .outcome.bad').innerText`, &said); strings.Contains(said, raw) {
				t.Errorf("%s: the transport's words are shown: %s", what, said)
			}
		}
	}

	p.fail.Store(true)
	r.Reach("Keep it")
	r.Press("Enter")
	tells("the page of the proxy", "keep", "The server cannot be reached right now.")
	p.fail.Store(false)

	p.lose.Store(true)
	r.Reach("Keep it")
	r.Press("Enter")
	tells("the lost answer to a change", "keep", "It may still have made the change, so check before you try again.")
	p.lose.Store(false)

	// A stream that is cut has failed. It is not over.
	r.Until("the window connected", `(await import('/webapp/js/link/here.js')).here.phase.value === 'on'`)
	p.Hold()
	r.Reach("Make a copy")
	r.Press("Enter")
	r.still()
	p.Cut()
	tells("the cut stream", "copy", "It may have done part of the work.")
	r.Shot("connection-cut")
	r.Until("the window connected again", `(await import('/webapp/js/link/here.js')).here.phase.value === 'on'`)

	// Words of a transport that something on the way passed on as an error of the server.
	var said string
	r.Eval(`import('/webapp/js/link/refusal.js').then(m => m.refusalOf({ code: 'internal', message: 'stream error: stream ID 43; INTERNAL_ERROR; received from peer' }).message)`, &said)
	if said != "The connection to the server broke before this finished. Part of it may be done, so check before you try again." {
		t.Errorf("The words of the transport are shown: %s", said)
	}
}
