package harness

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"testing/fstest"
)

// webapp is the web client a server in a test brings. It is a page that says so, since the server never looks inside it.
var webapp = fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>icebath</title><p>The web client of a test.</p>\n")}}

// Arrival is what came of a link to the web client that a browser opened.
type Arrival struct {
	Brought url.Values // What the link brings the page beside its ticket, such as "to" and "draft".
	Browser string     // The ID of the browser that signed in, as WebappService.Get lists it. Empty when the server refused.
	Profile string     // The profile it signed in for.
	Refused string     // The code of the refusal, such as "expired_ticket", and "off" while the web client is off, which answers HTTP 404 without a code.
}

// Arrive opens a link to the web client the way a browser on the server's computer does: it keeps what the page reads, and exchanges the
// ticket for a session. A link without a ticket signs nobody in.
func Arrive(t *testing.T, address string) Arrival {
	t.Helper()
	at, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	brought, err := url.ParseQuery(at.EscapedFragment())
	if err != nil {
		t.Fatal(err)
	}
	arrived := Arrival{Brought: brought}
	ticket := brought.Get("ticket")
	if brought.Del("ticket"); ticket == "" {
		return arrived
	}
	enter(t, at, map[string]string{"ticket": ticket}, &arrived)
	return arrived
}

// Enter signs a browser in with the server password, the way a person at another computer does. address is what [Other] returns, with the
// password in it. It is refused unless the web client is on to stay.
func Enter(t *testing.T, address string) Arrival {
	t.Helper()
	at, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := at.User.Password()
	var arrived Arrival
	enter(t, at, map[string]string{"password": password}, &arrived)
	return arrived
}

// enter asks the server at an address for a browser session, as a page of the server does.
func enter(t *testing.T, at *url.URL, with map[string]string, arrived *Arrival) {
	t.Helper()
	origin := at.Scheme + "://" + at.Host
	body, err := json.Marshal(with)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin+"/webapp/session", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Content-Type": "application/json", "Origin": origin, "Sec-Fetch-Site": "same-origin",
		"User-Agent": "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"} {
		request.Header.Set(name, value)
	}
	// A transport of its own follows no proxy, whatever the environment says.
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: patience}
	answer, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	var said struct {
		Browser, Profile string
		Error            struct{ Code string }
	}
	if err := json.NewDecoder(answer.Body).Decode(&said); err != nil {
		if answer.StatusCode != http.StatusNotFound {
			t.Fatal(err)
		}
		said.Error.Code = "off"
	}
	arrived.Browser, arrived.Profile, arrived.Refused = said.Browser, said.Profile, said.Error.Code
}

// Opens waits until n links were opened in all, and returns the newest.
func (r *Rig) Opens(n int) string {
	r.T.Helper()
	r.Until("a link to open", func() bool { return len(Opened(r.T)) >= n })
	return Opened(r.T)[n-1]
}
