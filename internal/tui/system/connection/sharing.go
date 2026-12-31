package connection

import (
	"cmp"
	"context"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// noClipboard is what a copy says when the terminal keeps its clipboard from programs.
const noClipboard = "The terminal does not let programs use the clipboard."

// chat is a session the server runs, with the windows that show it.
type chat struct {
	session *agentv1.LiveSession
	viewers []*serverv1.Viewer
}

// sharingPart holds the link another computer connects with, and says which windows show each chat.
var sharingPart = component.View(func(c *state.Ctx) element.Node {
	l, nav, program, words := state.Use(c, link.Current), state.Use(c, shell.Current), state.Use(c, app.Current), link.Words(c)
	here := state.Use(c, l.Server())
	live := state.Use(c, l.Ongoing())
	revealed, reveal := state.UseState(c, 0) // The join whose link shows whole. Another server's link starts hidden.
	shared := link.Load(c, func(ctx context.Context, conn link.Conn) (*serverv1.LinkResponse, error) {
		return serverv1connect.NewServerServiceClient(conn).Link(ctx, &serverv1.LinkRequest{})
	})
	// The link is built from these settings, which any client can change.
	changes := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(int), opts icebath.FollowOptions) error {
		n := 0
		return w.FollowSettings(ctx, "", addresses, func([]icebath.Change) {
			n++
			emit(n)
		}, opts)
	})
	seen, _ := changes.Value()
	state.UseEffect(c, func() state.Cleanup {
		if seen > 0 {
			shared.Reload()
		}
		return nil
	}, state.On(seen))
	ids := make([]string, len(live))
	for i, s := range live {
		ids[i] = s.GetProfile() + "/" + s.GetSessionId()
	}
	shown := strings.Join(ids, " ")
	// The windows of each chat are read by its ID. Its title comes from the followed list, which tells when it changes.
	chats := link.Load(c, func(ctx context.Context, conn link.Conn) (map[string][]*serverv1.Viewer, error) {
		all := map[string][]*serverv1.Viewer{}
		for _, id := range strings.Fields(shown) {
			profile, session, _ := strings.Cut(id, "/")
			seen, err := serverv1connect.NewServerServiceClient(conn).Viewers(ctx, &serverv1.ViewersRequest{Profile: profile, SessionId: session})
			if err != nil {
				return nil, err
			}
			all[id] = seen.GetViewers()
		}
		return all, nil
	}, shown)
	state.UseInterval(c, readEvery, chats.Reload)
	copied := link.Do(c, link.Act[struct{}]{Name: "Copy the link", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		got, err := serverv1connect.NewServerServiceClient(conn).Link(ctx, &serverv1.LinkRequest{})
		switch {
		case err != nil:
			return link.Outcome{}, err
		case got.GetUrl() == "":
			return link.Judge(false, got.GetProblem(), ""), nil
		case program.Clipboard().Write(got.GetUrl()) != nil:
			return link.Outcome{Tone: link.Warned, Said: noClipboard, Next: "Show the link and copy it by hand."}, nil
		}
		return link.Did("The link is on the clipboard, with the server password in it."), nil
	}})

	if shared.Phase() == link.Loading {
		return component.Spinner(component.SpinnerProps{Label: "Loading"})
	}
	whole := revealed == here.Join && revealed > 0
	got, _ := shared.Value()
	var bar []ui.Command
	if got.GetUrl() != "" {
		look := ui.Can("Show the link", "v", func() { reveal(here.Join) })
		if whole {
			look = ui.Can("Hide the link", "v", func() { reveal(0) })
		}
		bar = append(bar, ui.Do("Copy the link", "y", copied, struct{}{}), look)
	}
	address := deciding(got)
	if _, ok := nav.Registry().Area(address); ok {
		bar = append(bar, ui.Can("Change the address", "a", func() { nav.Setting(address) }))
	}
	bar = append(bar, ui.Can("Read it again", "r", func() { shared.Reload(); chats.Reload() }))
	return sheet("Sharing", bar, ui.Outcome(copied),
		group("The link for another computer", ui.Show(shared, func(s *serverv1.LinkResponse) element.Node { return linkSheet(s, whole) })),
		broken(changes), group("Who shows a chat now", ui.Show(chats, func(viewers map[string][]*serverv1.Viewer) element.Node {
			all := make([]chat, len(live))
			for i, s := range live {
				all[i] = chat{s, viewers[ids[i]]}
			}
			return chatSheet(words, all)
		})))
})

// addresses are the settings that say where another computer reaches the server: where it listens, and the address that leads there.
var addresses = []string{"server.address", "server.public_url"}

// deciding returns the setting to change for another address: the one the server names first in what it says about a missing link, and
// the public address of a server that has a link.
func deciding(s *serverv1.LinkResponse) string {
	if s.GetUrl() != "" {
		return addresses[1]
	}
	listen, public := strings.Index(s.GetProblem(), addresses[0]), strings.Index(s.GetProblem(), addresses[1])
	if public >= 0 && (listen < 0 || public < listen) {
		return addresses[1]
	}
	return addresses[0]
}

// linkSheet describes the link. It carries the server password, so it is masked until the person asks for it.
func linkSheet(s *serverv1.LinkResponse, whole bool) element.Node {
	has := ui.Fact{Label: "Password", Value: "None", State: ui.Attention}
	if s.GetHasPassword() {
		has = ui.Fact{Label: "Password", Value: "Set"}
	}
	if s.GetUrl() == "" {
		if s.GetAddress() == "" && !s.GetHasPassword() {
			has.State = ui.Off // Nothing listens, so nothing is unprotected.
		}
		return ui.Sheet(ui.Fact{Label: "Link", Value: "There is none", State: ui.Off, Notes: []string{s.GetProblem()}},
			ui.Fact{Label: "Address", Value: cmp.Or(s.GetAddress(), "None that another computer reaches")}, has)
	}
	url := s.GetUrl()
	if !whole {
		url = masked(url)
	}
	facts := []ui.Fact{{Label: "Address", Value: s.GetAddress(), State: ui.Good}, has,
		{Label: "Link", Value: url, Notes: []string{"Whoever has it reaches every profile of this server. Paste it into Use another server on the other computer."}}}
	if cleartext(s.GetAddress()) || strings.HasPrefix(s.GetAddress(), "http://") {
		facts = append(facts, ui.Fact{Label: "Encryption", Value: "None", State: ui.Attention, Notes: []string{"The address is plain HTTP, so the password and everything sent can be read on the network in between."}})
	}
	return ui.Sheet(facts...)
}

// masked hides the password of a link.
func masked(url string) string {
	at := strings.LastIndexByte(url, '@')
	scheme := strings.Index(url, "://")
	if at < 0 || scheme < 0 {
		return url
	}
	user, _, _ := strings.Cut(url[scheme+3:at], ":")
	return url[:scheme+3] + user + ":••••••••" + url[at:]
}

// chatSheet lists the chats the server runs, each with the windows that show it.
func chatSheet(words *lang.Language, all []chat) element.Node {
	if len(all) == 0 {
		return ui.Quiet("No chat is open on this server. A chat shows here with the windows that have it open while it runs.", ui.Prose)
	}
	facts := make([]ui.Fact, len(all))
	for i, c := range all {
		facts[i] = ui.Fact{Label: visible(cmp.Or(c.session.GetTitle(), c.session.GetSessionId())), Value: "No window shows it", State: ui.Off}
		if len(c.viewers) > 0 {
			facts[i].Value, facts[i].State = words.Capital(words.N(len(c.viewers), "one window", "%d windows", len(c.viewers))), ui.Good
		}
		for _, v := range c.viewers {
			facts[i].Notes = append(facts[i].Notes, viewer(words, v))
		}
	}
	return ui.Sheet(facts...)
}

// viewer describes a window: what it is, when the person used it last, and whether it can get their attention.
func viewer(words *lang.Language, v *serverv1.Viewer) string {
	kind := map[string]string{"tui": "terminal", "webapp": "browser", "desktop": "desktop app", "mobile": "phone", "cli": "command line"}[v.GetKind()]
	name := cmp.Or(visible(v.GetName()), "A window that gave no name")
	if kind = cmp.Or(kind, visible(v.GetKind())); kind != "" {
		name += " (" + kind + ")"
	}
	parts := []string{name, "not used for this chat yet"}
	if v.IdleSeconds != nil {
		parts[1] = "used " + words.Ago(time.Duration(v.GetIdleSeconds()*float64(time.Second)))
	}
	if v.CanAlert != nil && !v.GetCanAlert() {
		parts = append(parts, "cannot alert you")
	}
	return strings.Join(parts, ", ")
}
