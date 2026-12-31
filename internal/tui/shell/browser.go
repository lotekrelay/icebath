package shell

import (
	"cmp"
	"context"
	"maps"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// inBrowser is what opening the web client is called everywhere.
const inBrowser = "Open in browser"

// webappPath is where a server serves its web client.
const webappPath = "/webapp/"

// linkMost is the longest link a program can be started with everywhere, in bytes.
const linkMost = 30000

// linkLife is how long the link of a slash command works, whose answer does not say when it expires.
const linkLife = time.Minute

// Carry is what a page hands to the browser that opens on it. It travels in the part of the link a browser sends to no server.
type Carry struct {
	Argument string            // What to show there, such as an item. Empty takes the item open on the page, or else what the page was opened for.
	Profile  string            // The profile of Session, empty for the window's.
	Session  string            // The conversation the page shows.
	Draft    string            // What the person typed and has not sent.
	More     map[string]string // Other named parts of what the page shows, such as a filter.
}

// shown is what a page said about what it shows.
type shown struct {
	carry func() Carry
	item  string // The item the person chose on it.
}

// UseCarry is a hook for a page that shows more than its item: carry says what the browser gets when the person opens it from the page. It
// is asked at that moment, so a draft costs nothing while it is typed. It holds while the page shows, for one component of the page.
func UseCarry(c *state.Ctx, carry func() Carry) {
	w, page := state.Use(c, Current).w, state.Use(c, onPage)
	state.UseLayoutEffect(c, func() state.Cleanup {
		w.show(page, func(s *shown) { s.carry = carry })
		return func() { w.show(page, func(s *shown) { s.carry = nil }) }
	}, state.OnCommit)
}

func (w *window) show(page string, change func(*shown)) {
	w.shows.Update(func(all map[string]shown) map[string]shown {
		next := maps.Clone(all)
		if next == nil {
			next = map[string]shown{}
		}
		s := next[page]
		change(&s)
		next[page] = s
		return next
	})
}

// arrival is where the browser opens and what it gets.
type arrival struct {
	Carry
	page  string
	link  string    // A link a slash command made already, empty to ask for one.
	asked time.Time // When the person asked for it.
}

// InBrowser opens the browser on a page of the web client, named by its ID, with what to show there. An empty page is what the person looks
// at: the page, the item open on it and what the page says with [UseCarry].
func (n Nav) InBrowser(page, argument string) {
	to := arrival{page: page, Carry: Carry{Argument: argument}}
	if page == "" {
		to = n.w.looksAt()
	}
	n.w.browser(to)
}

// looksAt returns the page on screen with what it shows.
func (w *window) looksAt() arrival {
	h := w.history.Get()
	at := h.at()
	to, visit, page := arrival{page: at.page.ID}, h.visits[at.page.ID], w.shows.Get()[at.page.ID]
	if page.carry != nil {
		to.Carry = page.carry()
	} else {
		to.Profile, to.Session = visit.Profile, visit.Session
	}
	to.Argument = cmp.Or(to.Argument, at.item, page.item, visit.Argument)
	return to
}

// onto adds what the arrival brings to a link. It returns false when the draft made the link too long and stays behind.
func (a arrival) onto(address, profile string) (string, bool) {
	computer, _ := os.Hostname()
	own := map[string]string{"ticket": "", "to": a.page, "arg": a.Argument, "session": a.Session, "profile": cmp.Or(a.Profile, profile),
		"draft": a.Draft, "terminal": computer}
	values := url.Values{}
	for _, all := range []map[string]string{a.More, own} {
		for name, value := range all {
			if values.Del(name); value != "" {
				values.Set(name, value)
			}
		}
	}
	mark := "#"
	if strings.Contains(address, mark) {
		mark = "&"
	}
	whole := address + mark + values.Encode()
	if len(whole) <= linkMost || a.Draft == "" {
		return whole, true
	}
	values.Del("draft")
	return address + mark + values.Encode(), false
}

// launch is a link this window made and the browser that signed in with it.
type launch struct {
	arrival
	id      int
	made    time.Time
	until   time.Time
	opened  bool   // The browser of this computer started with it.
	expired bool   // No browser used it in time.
	browser string // The browser that signed in with it, empty while none did.
}

// door says why the browser did not simply open, and what the person does about it.
type door struct {
	arrival
	state   ui.State
	said    string // Why, in the server's words where it has them.
	detail  string
	forward string // The command that forwards the server's port to the computer with the browser.
	lead    string // What to do with link.
	link    string
	launch  int    // The [launch] of link, 0 for an address that takes the server password.
	also    string // Another way in.
	turn    bool   // Turning the web client on to stay is what helps.
}

const leftBehind = "What you typed is too long for a link, so it stays here."

// openBrowser opens the browser on an arrival, or shows what to do when it cannot.
func (w *window) openBrowser(ctx context.Context, conn link.Conn, to arrival) (link.Outcome, error) {
	began, here, away := to.asked, w.link.At(ctx), icebath.RemoteShell()
	address, until := to.link, began.Add(linkLife)
	if to.link = ""; address == "" {
		made, err := webappv1connect.NewWebappServiceClient(conn).Launch(ctx, &webappv1.LaunchRequest{Profile: to.Profile})
		switch code := connect.CodeOf(err); {
		case err == nil:
			address, until = made.GetUrl(), made.GetExpires().AsTime()
		case code == connect.CodeFailedPrecondition || code == connect.CodePermissionDenied:
			return w.withoutLink(ctx, conn, to, err, began)
		default:
			return link.Outcome{}, err
		}
	}
	d := door{arrival: to, state: ui.Attention, launch: w.launched(to, began, until), lead: "Open this link in a browser on this computer. It signs one browser in, once."}
	if away {
		d.said = "This terminal runs in a remote shell, so your browser is on another computer."
		d.lead = "Open this link in a browser there. It signs one browser in, once."
		if forward, through := tunnel(address); forward != "" {
			d.forward, address = forward, through
			d.lead = "Then open this link in a browser there. It signs one browser in, once."
		}
		if web, err := webappv1connect.NewWebappServiceClient(conn).Get(ctx, &webappv1.GetRequest{}); err == nil && web.GetState() == webappv1.State_STATE_ON &&
			web.GetRemoteAddress() != "" && web.GetRemoteProblem() == "" {
			d.also = "Or open " + web.GetRemoteAddress() + " there and sign in with the server password."
		}
	}
	whole, all := true, ""
	if all, whole = to.onto(address, here.Profile); !whole {
		d.detail = leftBehind
	}
	d.link = all
	if !away {
		err := w.link.Browse(ctx, d.link)
		if err == nil {
			w.launches.Update(func(all []launch) []launch {
				return eachLaunch(all, func(l *launch) { l.opened = l.opened || l.id == d.launch })
			})
			return w.came(whole, ""), nil
		}
		d.fails(err)
	}
	w.knock(d, began)
	return link.Outcome{}, nil
}

// came is the outcome of a browser that started. A door that is open has nothing more to say.
func (w *window) came(whole bool, detail string) link.Outcome {
	w.open.Update(func(o overlays) overlays { o.door = nil; return o })
	out := link.Outcome{Said: "The page opens in your browser.", Detail: detail}
	if !whole {
		out.Tone, out.Detail = link.Warned, strings.TrimSpace(leftBehind+" "+detail)
	}
	return out
}

func (d *door) fails(err error) {
	d.state, d.said = ui.Failed, "The browser of this computer did not start."
	d.detail = strings.TrimSpace(d.detail + "\nWhat went wrong: " + link.Sentence(err))
}

// withoutLink opens the browser on a server that gives this window no link, or says why that does not work. A browser on another computer
// than the server signs in with the server password, once the web client is on to stay.
func (w *window) withoutLink(ctx context.Context, conn link.Conn, to arrival, refused error, began time.Time) (link.Outcome, error) {
	web, err := webappv1connect.NewWebappServiceClient(conn).Get(ctx, &webappv1.GetRequest{})
	if err != nil {
		return link.Outcome{}, refused
	}
	here, away := w.link.At(ctx), icebath.RemoteShell()
	d := door{arrival: to, state: ui.Attention, said: cmp.Or(web.GetProblem(), link.Sentence(refused))}
	address := reached(web, here, away)
	switch {
	case web.GetProblem() != "" || !here.Remote():
	case address == "":
		d.detail = web.GetRemoteProblem()
	case web.GetState() != webappv1.State_STATE_ON:
		d.detail, d.turn = "A browser on another computer can sign in only while the web client is on to stay.", true
	default:
		whole := true
		if d.link, whole = to.onto(address+"launch", here.Profile); !whole {
			d.detail = leftBehind
		}
		d.lead = "Open this address in a browser. It asks for the server password unless you signed in there before."
		if away {
			d.said = "This terminal runs in a remote shell, so your browser is on another computer."
			break
		}
		err := w.link.Browse(ctx, d.link)
		if err == nil {
			return w.came(whole, "It asks for the server password unless you signed in there before."), nil
		}
		d.fails(err)
	}
	w.knock(d, began)
	return link.Outcome{}, nil
}

// reached returns where a browser outside the server's computer opens the web client, empty when none can: the address the server gives, or
// the forwarded port through which this window reaches the server itself.
func reached(web *webappv1.GetResponse, here link.Server, away bool) string {
	if web.GetRemoteAddress() != "" && web.GetRemoteProblem() == "" {
		return web.GetRemoteAddress()
	}
	at, err := url.Parse(here.Reach.Server)
	if err != nil || away || !here.Remote() || at.Hostname() != "localhost" && !net.ParseIP(at.Hostname()).IsLoopback() {
		return ""
	}
	return at.Scheme + "://" + at.Host + webappPath
}

// tunnel returns the command that forwards the port of a link on this computer to the computer the person sits at, and the link as it opens
// there. The words are those of a sign-in from a remote shell.
func tunnel(address string) (command, through string) {
	at, err := url.Parse(address)
	if err != nil || at.Port() == "" {
		return "", ""
	}
	computer, _ := os.Hostname()
	command = "ssh -N -L " + at.Port() + ":" + at.Host + " " + cmp.Or(os.Getenv("USER"), os.Getenv("LOGNAME"), "<user>") + "@" + cmp.Or(computer, "<this-host>")
	at.Host = net.JoinHostPort("127.0.0.1", at.Port())
	return command, at.String()
}

// knock puts a door in front of the person, or in place of the one that is open. One that comes after they went on to something else waits in
// a notice.
func (w *window) knock(d door, began time.Time) {
	show := func() { w.open.Set(overlays{door: &d}) }
	if w.open.Get().door == nil && w.link.Touched(began) {
		w.link.Tell(link.Notice{ID: "browser", Tone: link.Note, Title: inBrowser, Body: d.said, Label: "Show what to do", Run: show})
		return
	}
	show()
}

// launched records a link this window made.
func (w *window) launched(to arrival, made, until time.Time) (id int) {
	w.launches.Update(func(all []launch) []launch {
		id = 1
		for _, l := range all {
			id = max(id, l.id+1)
		}
		all = slices.DeleteFunc(slices.Clone(all), func(l launch) bool { return l.expired })
		return append(all, launch{arrival: to, id: id, made: made, until: until})
	})
	return id
}

func eachLaunch(all []launch, change func(*launch)) []launch {
	all = slices.Clone(all)
	for i := range all {
		change(&all[i])
	}
	return all
}

// opened reports whether a browser signed in with a link of this window.
func (w *window) opened(b *webappv1.Browser) bool {
	return b.GetWindow() != "" && b.GetWindow() == w.link.Client().Window()
}

// signedIn finds the link of each browser this window opened, and drops the links whose browser is gone. The server names the window of a
// browser and not its link, so each link takes the first of them that signed in while it was good. The newest link chooses first, since a
// person who makes another one leaves the one before.
func (w *window) signedIn(browsers []*webappv1.Browser) {
	browsers = slices.DeleteFunc(slices.Clone(browsers), func(b *webappv1.Browser) bool { return !w.opened(b) })
	browsers = slices.SortedFunc(slices.Values(browsers), func(a, b *webappv1.Browser) int {
		return a.GetSignedIn().AsTime().Compare(b.GetSignedIn().AsTime())
	})
	w.launches.Update(func(all []launch) []launch {
		held := map[string]bool{}
		for _, l := range all {
			held[l.browser] = true
		}
		all = slices.Clone(all)
		for i := range slices.Backward(all) {
			l := &all[i]
			for _, b := range browsers {
				at := b.GetSignedIn().AsTime()
				if l.browser == "" && !held[b.GetId()] && !at.Before(l.made) && !at.After(l.until) {
					l.browser, l.expired = b.GetId(), false
					held[l.browser] = true
				}
			}
		}
		return slices.DeleteFunc(all, func(l launch) bool {
			return l.browser != "" && !slices.ContainsFunc(browsers, func(b *webappv1.Browser) bool { return b.GetId() == l.browser })
		})
	})
}

// expire records that no browser used a link in time, and says so when the browser of this computer started with it. The link stays on record
// until the next one, in case the news of its browser is late.
func (w *window) expire(late launch) {
	unused := false
	w.launches.Update(func(all []launch) []launch {
		return eachLaunch(all, func(l *launch) {
			if l.id == late.id && l.browser == "" {
				l.expired, unused = true, true
			}
		})
	})
	if unused && late.opened {
		w.link.Tell(link.Notice{ID: "browser", Tone: link.Warned, Title: "No browser used the link", Body: "It expired before a browser signed in with it.",
			Label: inBrowser, Run: func() { w.browser(late.arrival) }})
	}
}

// arrivals follows the browsers this window opened, for as long as there are any.
var arrivals = component.New(func(c *state.Ctx, w *window) element.Node {
	if len(state.Use(c, w.launches)) == 0 {
		return nil
	}
	return following(w)
})

var following = component.New(func(c *state.Ctx, w *window) element.Node {
	web := link.Webapp(c)
	now, ok := web.Value()
	state.UseEffect(c, func() state.Cleanup {
		if ok && web.Phase() == link.Ready {
			w.signedIn(now.GetBrowsers())
		}
		return nil
	}, state.On(now, web.Phase()))
	var waiting []element.Node
	for _, l := range state.Use(c, w.launches) {
		if l.browser == "" && !l.expired {
			waiting = append(waiting, expiry(expiryProps{w, l}).Key(strconv.Itoa(l.id)))
		}
	}
	return element.Fragment(waiting...)
})

type expiryProps struct {
	w *window
	launch
}

// expiry waits for the end of a link, and a moment longer for the news of a browser that used it at the last second.
var expiry = component.New(func(c *state.Ctx, p expiryProps) element.Node {
	left := state.UseMemo(c, func() time.Duration { return max(time.Until(p.until), 0) + 2*time.Second }, state.On(p.id))
	state.UseTimeout(c, left, func() { p.w.expire(p.launch) })
	return nil
})

// signedInCount is a hook that counts the browsers signed in that this window opened.
func signedInCount(c *state.Ctx, w *window) int {
	n := 0
	for _, l := range state.Use(c, w.launches) {
		if l.browser != "" {
			n++
		}
	}
	return n
}
