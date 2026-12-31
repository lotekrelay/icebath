package connection

import (
	"cmp"
	"strings"
	"time"

	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// everyone stands for every signed-in browser.
const everyone = ""

// visitor is a row of the tab: a browser that is signed in, or the web client itself when browser is nil.
type visitor struct{ browser *webappv1.Browser }

func (v visitor) key() string {
	if v.browser == nil {
		return "web client"
	}
	return v.browser.GetId()
}

// webPart shows whether browsers can use icebath, where they open it, and who is signed in. The web client is the first row of the list, so
// what there is to say about it has the pane to itself in a small window too.
var webPart = component.View(func(c *state.Ctx) element.Node {
	words, web := link.Words(c), link.Webapp(c)
	turn, out := link.Do(c, link.WebappTurn()), link.Do(c, link.WebappSignOut())
	open := ui.UseInBrowser(c, "Open it", "b", "connection", "webapp")
	return ui.Show(web, func(w *webappv1.GetResponse) element.Node {
		if !w.GetAvailable() {
			return ui.Empty("No web client", cmp.Or(w.GetProblem(), "This server has no web client."), ui.Can("Look again", "l", web.Reload))
		}
		page := []ui.Command{ui.Do("Turn off", "t", turn, false)}
		switch w.GetState() {
		case webappv1.State_STATE_OFF:
			page = []ui.Command{ui.Do("Turn on", "t", turn, true)}
		case webappv1.State_STATE_SESSION:
			page = append(page, ui.Do("Keep it on", "s", turn, true))
		}
		page = append(page, open)
		items := []visitor{{}}
		for _, b := range w.GetBrowsers() {
			items = append(items, visitor{b})
		}
		if len(items) > 1 {
			page = append(page, ui.Do("Sign all out", "shift+o", out, everyone))
		}
		return ui.Page([]element.Node{ui.Buttons(false, page...)}, ui.Browse(ui.Browser[visitor]{
			Label: "Browsers", Items: items, Key: visitor.key, Page: page,
			Group: func(v visitor) string {
				if v.browser == nil {
					return "On the server"
				}
				return "Signed in"
			},
			Row: func(v visitor) ui.Row {
				if v.browser == nil {
					return webRow(words, w)
				}
				return browserRow(words, w.GetBrowsers(), v.browser)
			},
			Detail: func(v visitor) element.Node {
				if v.browser == nil {
					return webDetail(words, w)
				}
				return browserDetail(words, v.browser)
			},
			Commands: func(v visitor) []ui.Command {
				if v.browser == nil {
					return nil
				}
				return []ui.Command{ui.Do("Sign out", "o", out, v.browser.GetId())}
			}}))
	})
})

// webRow says on one line whether the web client is on and how many browsers use it.
func webRow(words *lang.Language, w *webappv1.GetResponse) ui.Row {
	r := ui.Row{State: ui.Off, Name: "Web client", About: "No browser", Status: "off"}
	if n := len(w.GetBrowsers()); n > 0 {
		r.About = words.Capital(words.N(n, "one browser", "%d browsers", n))
	}
	switch w.GetState() {
	case webappv1.State_STATE_SESSION:
		r.State, r.Status = ui.Good, "on for this session"
	case webappv1.State_STATE_ON:
		r.State, r.Status = ui.Good, "on"
	}
	if w.GetProblem() != "" {
		r.State = ui.Attention
	}
	return r
}

func browserRow(words *lang.Language, all []*webappv1.Browser, b *webappv1.Browser) ui.Row {
	r := ui.Row{State: ui.Off, Name: link.BrowserName(b.GetUserAgent()), About: apart(all, b), Status: "active " + words.Ago(time.Since(b.GetLastActive().AsTime()))}
	if b.GetConnected() {
		r.State, r.Status = ui.Good, "open now"
	}
	return r
}

// apart returns what tells a browser from the others in the list. A name that stands alone needs nothing but how the browser signed in.
// Browsers of one name differ in their User-Agent, shown from the word where it differs, or else in their ID.
func apart(all []*webappv1.Browser, b *webappv1.Browser) string {
	name, own := link.BrowserName(b.GetUserAgent()), visible(b.GetUserAgent())
	shared, alike, same := len(own), 0, false
	for _, other := range all {
		if other.GetId() == b.GetId() || link.BrowserName(other.GetUserAgent()) != name {
			continue
		}
		alike++
		theirs, n := visible(other.GetUserAgent()), 0
		for n < len(own) && n < len(theirs) && own[n] == theirs[n] {
			n++
		}
		shared, same = min(shared, n), same || theirs == own
	}
	switch {
	case same:
		return "ID " + b.GetId()
	case alike > 0:
		if at := strings.LastIndexByte(own[:shared], ' '); at > 0 {
			return "..." + own[at:]
		}
		return cmp.Or(own, "gave no name")
	case link.BrowserName("") == name:
		return cmp.Or(own, "gave no name")
	}
	return map[webappv1.SignIn]string{webappv1.SignIn_SIGN_IN_LINK: "with a link", webappv1.SignIn_SIGN_IN_PASSWORD: "with the password"}[b.GetSignIn()]
}

// webDetail says how long the web client stays on, and where a browser opens it or why it cannot.
func webDetail(words *lang.Language, w *webappv1.GetResponse) element.Node {
	said := "No browser can sign in. Opening it from the server's computer turns it on for that session."
	switch w.GetState() {
	case webappv1.State_STATE_SESSION:
		said = "It serves browsers on the server's computer alone. It turns off once the clients that opened it are gone and no browser was active for " +
			words.Span(time.Duration(w.GetIdleSeconds())*time.Second) + "."
	case webappv1.State_STATE_ON:
		said = "It stays on until it is turned off."
	}
	parts := []element.Node{component.Text(said, ui.Prose)}
	if w.GetProblem() != "" {
		parts = append([]element.Node{ui.Status(ui.Attention, w.GetProblem())}, parts...)
	}
	if w.GetAddress() != "" {
		parts = append(parts, group("On the server's computer", component.Text(w.GetAddress())))
	}
	var remote element.Node
	if w.GetRemoteAddress() != "" {
		remote = component.Text(w.GetRemoteAddress())
	}
	var why element.Node
	if w.GetRemoteProblem() != "" {
		why = component.Text("No browser there can sign in. "+w.GetRemoteProblem(), ui.Prose)
	}
	if remote != nil || why != nil {
		parts = append(parts, group("On another computer", remote, why))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

// signedIn says how a browser signed in and what that lets it do, as the server describes the two ways.
func signedIn(by webappv1.SignIn) (with, standing string) {
	switch by {
	case webappv1.SignIn_SIGN_IN_LINK:
		return "Signed in with a link, on the server's computer", "It has the standing of the client that asked for the link."
	case webappv1.SignIn_SIGN_IN_PASSWORD:
		return "Signed in with the server password", "It has the standing of any connection with that password, and never counts as being on the server's computer."
	}
	return "The server does not say how it signed in", ""
}

func browserDetail(words *lang.Language, b *webappv1.Browser) element.Node {
	reach := "Every profile"
	if !b.GetEveryProfile() {
		reach = b.GetProfile() + " alone"
	}
	with, standing := signedIn(b.GetSignIn())
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, group(with, component.Text(standing, ui.Prose)),
		ui.Quiet("It calls itself "+cmp.Or(visible(b.GetUserAgent()), "nothing")+".", ui.Prose),
		ui.Sheet(ui.Fact{Label: "Signed in", Value: words.Ago(time.Since(b.GetSignedIn().AsTime()))}, ui.Fact{Label: "From", Value: b.GetFrom()},
			ui.Fact{Label: "For profile", Value: b.GetProfile()}, ui.Fact{Label: "Reaches", Value: reach},
			ui.Fact{Label: "Last active", Value: words.Ago(time.Since(b.GetLastActive().AsTime()))},
			ui.Fact{Label: "Signed out by", Value: words.Date(b.GetExpires().AsTime().Local())}, ui.Fact{Label: "ID", Value: b.GetId()}),
		ui.Quiet("It is signed out earlier after 7 days without a request.", ui.Prose))
}
