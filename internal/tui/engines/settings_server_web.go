package engines

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type webClientSnapshot struct {
	Rev     uint64
	Loaded  bool
	Status  *webappv1.GetResponse
	Busy    bool
	Err     string
	Link    string
	Expires time.Time
}

// WebClientPanelProps configures the web client card.
type WebClientPanelProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// WebClientPanel follows WebappService.Watch and turns the web client on or off, opens it, and signs browsers out.
var WebClientPanel = component.New(func(c *state.Ctx, p WebClientPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(webClientSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	confirming, setConfirming := state.UseState(c, "")
	signingOut, setSigningOut := state.UseState[*webappv1.Browser](c, nil)

	update := func(fn func(*webClientSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Webapp == nil {
			update(func(s *webClientSnapshot) { s.Loaded = true; s.Status = nil; s.Err = "" })
			return nil
		}
		f := icebath.Follow(p.Runtime.Ctx(), icebath.Course[webappv1.GetRequest, webappv1.GetResponse]{
			Open:    icebath.Opens[webappv1.GetRequest, webappv1.GetResponse](svcs.Webapp.Watch),
			Request: func(icebath.Opening) *webappv1.GetRequest { return &webappv1.GetRequest{} },
			Take: func(resp *webappv1.GetResponse) bool {
				update(func(s *webClientSnapshot) { s.Loaded = true; s.Status, s.Err = resp, "" })
				return true
			},
		}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
			if ev.Kind == icebath.FollowEnded && ev.Err != nil && p.Runtime.Ctx().Err() == nil {
				update(func(s *webClientSnapshot) { s.Loaded = true; s.Err = rt.DescribeError(ev.Err).Message })
			}
		}})
		return func() { f.Stop() }
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress))

	// Watch does not report browser activity, so refresh it while browsers are signed in.
	refreshEvery := time.Duration(0)
	if len(snap.Status.GetBrowsers()) > 0 {
		refreshEvery = 30 * time.Second
	}
	state.UseInterval(c, refreshEvery, func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Webapp == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			if resp, err := svcs.Webapp.Get(bg, &webappv1.GetRequest{}); err == nil {
				update(func(s *webClientSnapshot) { s.Status = resp })
			}
		}()
	})

	call := func(fn func(context.Context, *rt.Services) error) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Webapp == nil {
			return
		}
		claimed := false
		update(func(s *webClientSnapshot) {
			if !s.Busy {
				claimed = true
				s.Busy = true
			}
		})
		if !claimed {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			err := fn(bg, svcs)
			update(func(s *webClientSnapshot) { s.Busy = false })
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
		}()
	}

	here := shell.Local || shell.ServerAddress == ""
	turn := func(on bool) {
		call(func(bg context.Context, svcs *rt.Services) error {
			resp, err := svcs.Webapp.Turn(bg, &webappv1.TurnRequest{On: on})
			if err != nil {
				return err
			}
			update(func(s *webClientSnapshot) {
				s.Link = ""
				if resp.GetWebapp() != nil {
					s.Status = resp.GetWebapp()
				}
			})
			if on {
				w := resp.GetWebapp()
				addr := w.GetAddress()
				if !here && w.GetRemoteAddress() != "" {
					addr = w.GetRemoteAddress()
				}
				if addr != "" {
					notice("Icebath Web Interface enabled at " + addr)
				} else {
					notice("Icebath Web Interface enabled")
				}
			} else {
				notice("Icebath Web Interface turned off")
			}
			return nil
		})
	}

	signOut := func(id string) {
		call(func(bg context.Context, svcs *rt.Services) error {
			resp, err := svcs.Webapp.SignOut(bg, &webappv1.SignOutRequest{Id: id, All: id == ""})
			if err != nil {
				return err
			}
			notice("Signed out " + kit.Plural(int(resp.GetSignedOut()), "browser", "browsers"))
			return nil
		})
	}

	web := snap.Status
	open := func() {
		if !here {
			if curApp != nil && curApp.Open(web.GetRemoteAddress()) == nil {
				notice("Opened Icebath Web Interface in browser")
			} else {
				update(func(s *webClientSnapshot) { s.Link, s.Expires = web.GetRemoteAddress(), time.Time{} })
			}
			return
		}
		call(func(bg context.Context, svcs *rt.Services) error {
			resp, err := svcs.Webapp.Launch(bg, &webappv1.LaunchRequest{})
			if err != nil {
				return err
			}
			if !icebath.RemoteShell() && curApp != nil && curApp.Open(resp.GetUrl()) == nil {
				notice("Opened Icebath Web Interface in browser")
				return nil
			}
			update(func(s *webClientSnapshot) { s.Link, s.Expires = resp.GetUrl(), resp.GetExpires().AsTime() })
			return nil
		})
	}

	if web == nil {
		if snap.Err != "" {
			return kit.GroupCard(t, "Icebath Web Interface", "", nil, kit.StatusRow(t.Danger, t.Danger, snap.Err))
		}
		if snap.Loaded {
			return kit.GroupCard(t, "Icebath Web Interface", "", nil, kit.StatusRow(t.FGDisabled, t.FGSecondary, "Server not connected — start or connect to a server to manage browser access."))
		}
		return kit.GroupCard(t, "Icebath Web Interface", "", nil, kit.LoadingRow(t, "Loading web interface..."))
	}

	on := web.GetState() == webappv1.State_STATE_ON
	forSession := web.GetState() == webappv1.State_STATE_SESSION
	browsers := web.GetBrowsers()

	dot, meta, desc := t.FGDisabled, "", "Use icebath from a browser."
	if on {
		dot = t.Success
	} else if forSession {
		dot, meta = t.Success, "On for this session"
		if dur := kit.FormatDurationShort(time.Duration(web.GetIdleSeconds()) * time.Second); web.GetIdleSeconds() > 0 && dur != "" {
			desc = "Turns off after " + dur + " without activity."
		} else {
			desc = "Turns off automatically when idle."
		}
	}
	if web.GetProblem() != "" {
		dot, desc = t.Warning, web.GetProblem()
	}
	usable := web.GetProblem() == ""
	canOpenLocal := usable && here
	canOpenRemote := usable && !here && on && web.GetRemoteAddress() != "" && web.GetRemoteProblem() == ""
	showAddressRow := (on || forSession) && ((here && web.GetAddress() != "") || (!here && web.GetRemoteAddress() != ""))

	var acts []element.Node
	if !showAddressRow && (canOpenLocal || canOpenRemote) {
		acts = append(acts, kit.SecondaryBtn("web-open", "Open", style.Primary, open))
	}
	if forSession {
		acts = append(acts, kit.SecondaryBtn("web-keep-on", "Keep on", style.ToneAuto, func() { setConfirming("keep-on") }))
	}
	acts = append(acts, component.Switch(component.ToggleProps{
		Field: component.Field[bool]{
			Props: component.Props{ID: "web-toggle", Disabled: snap.Busy || !usable && !on && !forSession},
			Value: state.Bind(on || forSession, func(next bool) {
				switch {
				case next:
					setConfirming("on")
				case len(browsers) > 0:
					setConfirming("off")
				default:
					turn(false)
				}
			}),
		},
	}))
	rows := []element.Node{kit.DotListRow(t, dot, "Browser access", meta, desc, acts...)}

	if snap.Link != "" {
		label := "Open this link in a browser on the server host: "
		if !here {
			label = "Open this address in a browser: "
		} else if left := kit.FormatDurationShort(time.Until(snap.Expires)); left != "" {
			label = "Open this link in a browser on the server host within " + left + ": "
		}
		rows = append(rows, kit.TintPanel(t, style.Primary, 2, 1,
			component.Text(label+snap.Link, style.Style{FG: t.Primary, TextWrap: style.WrapWord}),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				kit.SecondaryBtn("web-link-copy", "Copy", style.Primary, func() {
					if curApp != nil && curApp.Clipboard().Write(snap.Link) == nil {
						notice("Copied link to clipboard")
					} else {
						notice("Clipboard unavailable")
					}
				}),
				kit.SecondaryBtn("web-link-dismiss", "Dismiss", style.ToneAuto, func() {
					update(func(s *webClientSnapshot) { s.Link = "" })
				}),
			),
		))
	}
	if on || forSession {
		if web.GetAddress() != "" {
			var localActs []element.Node
			if canOpenLocal {
				localActs = append(localActs, kit.SecondaryBtn("web-open", "Open", style.Primary, open))
			}
			rows = append(rows, kit.ListRow(t, "Local address", web.GetAddress(), "", localActs...))
		}
		if web.GetRemoteAddress() != "" {
			var remoteActs []element.Node
			if canOpenRemote {
				remoteActs = append(remoteActs, kit.SecondaryBtn("web-open", "Open", style.Primary, open))
			}
			rows = append(rows, kit.ListRow(t, "Public address", web.GetRemoteAddress(), "", remoteActs...))
		}
	}

	for i, br := range browsers {
		b := br
		bDot := t.FGDisabled
		if b.GetConnected() {
			bDot = t.Success
		}
		scope := b.GetProfile()
		if b.GetEveryProfile() {
			scope = "all profiles"
		}
		how := "signed in with a link"
		if b.GetSignIn() == webappv1.SignIn_SIGN_IN_PASSWORD {
			how = "signed in with password"
		}
		metaParts := slices.DeleteFunc([]string{b.GetFrom(), scope}, func(s string) bool { return s == "" })
		if b.GetWindow() != "" {
			metaParts = append(metaParts, "opened here")
		}
		bMeta := strings.Join(metaParts, " · ")
		bDesc := how
		if ts := b.GetSignedIn(); ts != nil {
			if ago := kit.FormatDurationShort(time.Since(ts.AsTime())); ago != "" {
				bDesc += " " + ago + " ago"
			}
		}
		if ts := b.GetLastActive(); ts != nil {
			if ago := kit.FormatDurationShort(time.Since(ts.AsTime())); ago != "" {
				bDesc += " · active " + ago + " ago"
			}
		}
		if ts := b.GetExpires(); ts != nil {
			if left := kit.FormatDurationShort(time.Until(ts.AsTime())); left != "" {
				bDesc += " · expires in " + left
			}
		}
		rows = append(rows, kit.DotListRow(t, bDot, browserName(b.GetUserAgent()), bMeta, strings.ToUpper(bDesc[:1])+bDesc[1:],
			kit.SecondaryBtn(fmt.Sprintf("web-signout-%d", i), "Sign out", style.Danger, func() { setSigningOut(b) }),
		))
	}

	var head element.Node
	if len(browsers) > 1 {
		head = kit.SecondaryBtn("web-signout-all", "Sign out all", style.Danger, func() { setConfirming("signout") })
	}
	nodes := []element.Node{kit.GroupCard(t, "Icebath Web Interface", "", head, rows...)}

	switch confirming {
	case "on", "keep-on":
		title, btnLabel := "Turn on Icebath Web Interface?", "Turn on"
		if confirming == "keep-on" {
			title, btnLabel = "Keep Icebath Web Interface on?", "Keep on"
		}
		publicReachable := web.GetRemoteAddress() != "" && web.GetRemoteProblem() == ""
		msg := "Serve the web interface on " + cmp.Or(web.GetAddress(), "this computer") + "."
		detail := "Accessible from browsers on this computer."
		tone := style.Primary
		if publicReachable {
			msg = "Serve the web interface at " + web.GetRemoteAddress() + "."
			detail = "Browsers that reach this address sign in with the server password."
			tone = style.Warning
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "web-on-confirm",
			Title:        title,
			Message:      msg,
			Detail:       detail,
			ConfirmLabel: btnLabel,
			ConfirmTone:  tone,
			OnCancel:     func() { setConfirming("") },
			OnConfirm:    func() { setConfirming(""); turn(true) },
		}))
	case "off":
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "web-off-confirm",
			Title:        "Turn off Icebath Web Interface?",
			Message:      fmt.Sprintf("This signs out all %s.", kit.Plural(len(browsers), "browser", "browsers")),
			Detail:       web.GetSignOutNote(),
			ConfirmLabel: "Turn off",
			OnCancel:     func() { setConfirming("") },
			OnConfirm:    func() { setConfirming(""); turn(false) },
		}))
	case "signout":
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "web-signout-all-confirm",
			Title:        "Sign out all browsers?",
			Message:      fmt.Sprintf("This signs out all %s.", kit.Plural(len(browsers), "browser", "browsers")),
			Detail:       web.GetSignOutNote(),
			ConfirmLabel: "Sign out all",
			OnCancel:     func() { setConfirming("") },
			OnConfirm:    func() { setConfirming(""); signOut("") },
		}))
	}
	if signingOut != nil {
		b := signingOut
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "web-signout-confirm",
			Title:        "Sign out " + browserName(b.GetUserAgent()) + "?",
			Message:      cmp.Or(b.GetSignOutNote(), "Sign out this browser session?"),
			Detail:       b.GetNote(),
			ConfirmLabel: "Sign out",
			OnCancel:     func() { setSigningOut(nil) },
			OnConfirm:    func() { setSigningOut(nil); signOut(b.GetId()) },
		}))
	}
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, nodes...)
})

// browserName shortens a User-Agent header to a name such as "Firefox on Linux".
func browserName(agent string) string {
	name, system := "Browser", ""
	// Edge and Opera also name Chrome, and Chrome also names Safari, so order matters.
	for _, b := range [][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(agent, b[0]) {
			name = b[1]
			break
		}
	}
	for _, s := range [][2]string{{"Android", "Android"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Windows", "Windows"}, {"Mac OS X", "macOS"}, {"Linux", "Linux"}} {
		if strings.Contains(agent, s[0]) {
			system = " on " + s[1]
			break
		}
	}
	return name + system
}
