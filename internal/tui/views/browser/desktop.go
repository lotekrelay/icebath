package browser

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// screen is the desktop state that the server sends.
type screen = botdesktopv1.Screen

// can reports whether the server currently offers an action for the desktop to this window.
func can(s *screen, verb string) bool {
	return slices.Contains(s.GetActions(), verb)
}

// others reports whether a viewer other than this window has control.
func others(s *screen) bool {
	return s.GetLease().GetHolder() == "human" && !can(s, "release")
}

// desktopView shows the agent's desktop: its status, a live picture, and every available action. Its argument is a /desktop verb.
var desktopView = component.New(func(c *state.Ctx, to aim) element.Node {
	env := kit.Use(c)
	d := desk{env: env, profile: to.profile}
	client := botdesktopv1connect.NewDesktopServiceClient(env.Conn())
	followed := kit.UseFollow(c, func(ctx context.Context, each func(*screen)) *icebath.Follower {
		return env.Client.FollowBotDesktop(ctx, &botdesktopv1.WatchRequest{Profile: d.profile}, each, icebath.FollowOptions{}).Follower
	}, d.profile)
	// The server sends an update when the desktop changes, but not when only the free memory changes. An answer requested since the last
	// update is shown instead of that update.
	asked, ask := state.UseState(c, (*screen)(nil))
	state.UseEffect(c, func() state.Cleanup {
		ask(nil)
		return nil
	}, state.On(followed.Value))
	now := followed
	if asked != nil {
		now.Value = asked
	}
	s := now.Value
	start := "state"
	if slices.Contains([]string{"start", "take", "live", "view", "watch"}, to.verb()) {
		start = "live"
	}
	tab, show := state.UseState(c, start)
	shot, setShot := state.UseState(c, (*botdesktopv1.ThumbnailReply)(nil))

	capture := func(ctx context.Context) error {
		answer, err := client.Thumbnail(ctx, &botdesktopv1.ThumbnailRequest{Profile: d.profile, RequestId: uuid.NewString()})
		switch {
		case err != nil:
			return err
		case answer.GetSuppressed() != "":
			return errors.New(kit.T("Someone has control of the desktop. Screenshots are off until they give it back."))
		case len(answer.GetData()) == 0:
			return errors.New(kit.T("The desktop is not running, so there is nothing to capture."))
		}
		setShot(answer)
		show("state")
		return nil
	}
	state.UseEffect(c, func() state.Cleanup {
		if to.verb() == "shot" {
			env.Go(kit.T("Take a screenshot"), capture)
		}
		return nil
	}, state.OnMount)

	take := kit.Action{Label: kit.T("Take control"), Key: "t", Hidden: !can(s, "take"), Do: func() {
		hint := kit.T("The agent waits until you give control back. It can see your reason.")
		if others(s) {
			hint = kit.T("Another viewer has control and will lose it. The agent waits until you give control back. It can see your reason.")
		}
		env.Prompt(kit.Prompt{Title: kit.T("Take control"), Label: kit.T("Reason"), Hint: hint, Optional: true, Yes: kit.T("Take control"),
			Submit: func(ctx context.Context, reason string) error {
				if _, err := client.Take(ctx, &botdesktopv1.TakeRequest{Profile: d.profile, Reason: strings.TrimSpace(reason)}); err != nil {
					return err
				}
				show("live")
				return nil
			}})
	}}
	release := func(force bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			_, err := client.Release(ctx, &botdesktopv1.ReleaseRequest{Profile: d.profile, Force: force})
			if err == nil {
				env.Done(kit.T("The agent has control again"))
			}
			return err
		}
	}
	give := kit.Action{Label: kit.T("Give control back"), Key: "g", Primary: true, Tone: style.Success, Hidden: !can(s, "release"),
		Run: release(false)}
	begin := kit.Action{Label: kit.T("Start the desktop"), Key: "s", Primary: true, Hidden: !can(s, "start"), Run: func(ctx context.Context) error {
		answer, err := client.Start(ctx, &botdesktopv1.StartRequest{Profile: d.profile})
		if err != nil {
			return err
		}
		ask(answer)
		env.Done(kit.T("The desktop is running"))
		return nil
	}}
	halting := kit.T("Stop the desktop? Its open programs close, and unsaved work is lost.")
	if s.GetLease().GetHolder() == "human" {
		halting = kit.T("Someone has control of the desktop. Stop it anyway? Their work on it ends, its open programs close, " +
			"and unsaved work is lost.")
	}
	actions := []kit.Action{
		begin, take, give,
		{Label: kit.T("Take a screenshot"), Key: "p", Hidden: !can(s, "shot"), Run: capture},
		{Label: kit.T("Install missing packages"), Key: "i", Primary: true, Hidden: !can(s, "install"),
			Confirm: kit.T("Install the desktop packages on the server's computer with \"%s\"?", s.GetInstallCommand()),
			Do:      func() { d.install(client) }},
		{Label: kit.T("Move to an image with a desktop"), Key: "m", Primary: true, Hidden: !can(s, "switch"),
			Confirm: kit.T("Move the sandbox from %s to %s? It is recreated at its next start, and anything that exists only in the old sandbox is lost.",
				s.GetImageSwitch().GetCurrentImage(), s.GetImageSwitch().GetTargetImage()),
			Run: d.moves(client, true)},
		{Label: kit.T("Keep the image without a desktop"), Key: "k", Hidden: !can(s, "keep"), Run: d.moves(client, false)},
		{Label: kit.T("Give control back to the agent"), Key: "f", Tone: style.Warning, Hidden: !others(s),
			Confirm: kit.T("Another viewer has control. Take it from them and give it back to the agent?"), Run: release(true)},
		{Label: kit.T("Open another viewer"), Key: "o", Hidden: !s.GetRunning(),
			Run: func(ctx context.Context) error { return d.observe(ctx, client) }},
		{Label: kit.T("Stop the desktop"), Key: "x", Tone: style.Danger, Hidden: !can(s, "stop"), Confirm: halting,
			Run: func(ctx context.Context) error {
				answer, err := client.Stop(ctx, &botdesktopv1.StopRequest{
					Profile: d.profile, Force: s.GetLease().GetHolder() == "human", RequestId: uuid.NewString(),
				})
				if err != nil {
					return err
				}
				if answer.GetStopped() {
					env.Done(kit.T("The desktop stopped"))
				} else {
					env.Notify(style.Neutral, kit.T("The desktop was not running"), "")
				}
				return nil
			}},
		{Label: kit.T("Settings"), Key: "e", Do: func() { d.settings("bot_desktop") }},
		{Label: kit.T("Reload"), Key: "r", Run: func(ctx context.Context) error {
			answer, err := client.Status(ctx, &botdesktopv1.StatusRequest{Profile: d.profile})
			if err == nil {
				ask(answer)
			}
			return err
		}},
	}
	var live element.Node
	if s.GetRunning() {
		live = liveScreen(screenProps{desk: d, client: client, control: can(s, "release"), actions: []kit.Action{take, give}})
	} else {
		live = kit.Empty(kit.T("The desktop is not running, so there is nothing to watch."), begin)
	}
	if tab == "live" {
		// The live view needs the space, and shows its own actions.
		actions = nil
	}
	return kit.Body(kit.BodyProps{Actions: actions},
		about(d.profile),
		kit.Load(now, func(s *screen) element.Node {
			return component.Tabs(component.TabsProps{
				Props: component.Props{Style: kit.Fill}, Selected: state.Bind(tab, show),
				Panels: []component.Panel{
					{Item: component.Item{ID: "state", Label: kit.T("State")}, Content: stateTab(stateProps{desk: d, screen: s, shot: shot})},
					{Item: component.Item{ID: "live", Label: kit.T("Live view")}, Content: live},
				},
			})
		}),
	)
})

// stateProps are the props for stateTab.
type stateProps struct {
	desk
	screen *screen
	shot   *botdesktopv1.ThumbnailReply // Latest screenshot, if any
}

// stateTab shows the desktop's status and its latest screenshot.
var stateTab = component.New(func(c *state.Ctx, props stateProps) element.Node {
	s := props.screen
	tone := style.Neutral
	switch {
	case s.GetLease().GetHolder() == "human":
		tone = style.Warning
	case s.GetRunning():
		tone = style.Success
	case s.GetBlocker() != "" || !s.GetSupported() || !s.GetInstalled():
		tone = style.Warning
	}
	var blocker, note element.Node
	if s.GetBlocker() != "" && !s.GetRunning() && !strings.Contains(s.GetState(), s.GetBlocker()) {
		blocker = kit.Banner(style.Danger, s.GetBlocker())
	}
	if can(s, "install") && props.elsewhere() {
		note = kit.Quiet(kit.T("Only a client on the server's computer can install the packages."))
	}
	memory := ""
	if s.GetMemoryAvailableMb() >= 0 {
		memory = kit.T("%s free", megabytes(s.GetMemoryAvailableMb()))
		if s.GetMemoryLimitMb() > 0 {
			memory = kit.T("%s free of %s", megabytes(s.GetMemoryAvailableMb()), megabytes(s.GetMemoryLimitMb()))
		}
	}
	change := ""
	if i := s.GetImageSwitch(); i != nil {
		change = kit.N(i.GetContainers(), "From %s to %s, for %d sandbox", "From %s to %s, for %d sandboxes", i.GetCurrentImage(), i.GetTargetImage(),
			i.GetContainers())
	}
	pid := ""
	if s.GetPid() != 0 {
		pid = strconv.Itoa(int(s.GetPid()))
	}
	facts := scroll(kit.Facts(
		kit.Fact{Label: kit.T("Where it runs"), Value: s.GetRuns()},
		kit.Fact{Label: kit.T("In control"), Value: holder(s), Hint: s.GetLease().GetViewerHash()},
		kit.Fact{Label: kit.T("Since"), Value: since(s.GetLease())},
		kit.Fact{Label: kit.T("Reason"), Value: s.GetLease().GetReason()},
		kit.Fact{Label: kit.T("Size"), Value: s.GetGeometry()},
		kit.Fact{Label: kit.T("Memory"), Value: memory},
		kit.Fact{Label: kit.T("Browser"), Value: s.GetBrowser()},
		kit.Fact{Label: kit.T("Display"), Value: s.GetDisplay()},
		kit.Fact{Label: kit.T("Socket"), Value: s.GetSocket()},
		kit.Fact{Label: kit.T("Process"), Value: pid},
		kit.Fact{Label: kit.T("Missing programs"), Value: strings.Join(s.GetMissing(), ", ")},
		kit.Fact{Label: kit.T("Install command"), Value: s.GetInstallCommand()},
		kit.Fact{Label: kit.T("Sandbox"), Value: s.GetSandbox()},
		kit.Fact{Label: kit.T("Image change"), Value: change},
		kit.Fact{Label: kit.T("Profile"), Value: s.GetProfile()},
	))
	var picture element.Node
	if props.shot != nil {
		picture = kit.Panel(kit.T("Screenshot"),
			kit.Picture(props.shot.GetData(), kit.T("Desktop screenshot"), kit.Fill),
			kit.Quiet(props.shot.GetPath()),
			kit.Buttons(larger(props.env, kit.T("Screenshot"), props.shot.GetData()),
				kit.Action{Label: kit.T("Save a copy"), Do: func() { saveCopy(props.env, props.shot.GetData()) }}),
		)
	}
	return column(kit.Banner(tone, s.GetState()), blocker, note, kit.Split("desktop-state", 0.45, facts, picture))
})

// megabytes returns a number of megabytes as a readable size.
func megabytes(n int32) string {
	return kit.Size(float64(n) * (1 << 20))
}

// holder returns who has control of the desktop.
func holder(s *screen) string {
	switch {
	case can(s, "release"):
		return kit.T("You")
	case s.GetLease().GetHolder() == "human":
		return kit.T("Another viewer")
	}
	return kit.T("The agent")
}

// since returns when control of the desktop last changed.
func since(l *botdesktopv1.Lease) string {
	if l.GetSince() <= 0 {
		return ""
	}
	return kit.When(time.UnixMilli(int64(l.GetSince() * 1000)))
}

// moves approves or declines the sandbox's move to an image with a desktop.
func (d desk) moves(client botdesktopv1connect.DesktopServiceClient, approve bool) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		answer, err := client.Switch(ctx, &botdesktopv1.SwitchRequest{Profile: d.profile, Approve: approve, RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		if approve {
			d.env.Notify(style.Success, kit.T("The sandbox will move"), kit.T("It switches to the image %s at its next start.", answer.GetImage()))
		} else {
			d.env.Notify(style.Success, kit.T("The sandbox keeps its image"), kit.T("It still uses the image %s, which has no desktop.", answer.GetImage()))
		}
		return nil
	}
}

// install installs the desktop packages on the server's computer as a task, and asks for the sudo password when the package manager needs
// it.
func (d desk) install(client botdesktopv1connect.DesktopServiceClient) {
	d.env.Task(kit.Task{Title: kit.T("Install the agent desktop"), Run: func(ctx context.Context, log *kit.Log) error {
		stream, err := client.Install(ctx, &botdesktopv1.InstallRequest{Profile: d.profile, RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		var end *botdesktopv1.InstallDone
		waiting := "" // The unanswered password question's ID, if any
		err = kit.Each(stream, func(e *botdesktopv1.InstallEvent) {
			if e.GetPassword() == "" {
				waiting = ""
			} else {
				waiting = e.GetPassword()
				d.password(client, waiting)
			}
			installing(log, e)
			if e.GetDone() != nil {
				end = e.GetDone()
			}
		})
		if ctx.Err() != nil && waiting != "" {
			// The install would keep waiting for a password that nobody will enter.
			_, _ = client.Password(d.env.Life(), &botdesktopv1.PasswordRequest{Id: waiting, RequestId: uuid.NewString()})
		}
		if err != nil {
			return err
		}
		return installedOr(end)
	}})
}

// installing writes an install event to log.
func installing(log *kit.Log, e *botdesktopv1.InstallEvent) {
	switch {
	case e.GetCommand() != "":
		log.Say(style.Primary, "$ "+e.GetCommand())
		log.Progress(kit.T("Installing. This continues even if you stop watching."), 0, 0)
	case e.GetPassword() != "":
		log.Say(style.Warning, kit.T("The install needs the sudo password for the server's computer."))
	case e.GetDone() != nil:
		if e.GetDone().GetCode() == 0 {
			log.Say(style.Success, kit.T("Everything that the desktop needs is installed. You can start it."))
		}
		if e.GetDone().GetLog() != "" {
			log.Quiet(kit.T("The full output is in %s on the server's computer.", e.GetDone().GetLog()))
		}
	default:
		log.Raw(e.GetLine())
	}
}

// installedOr returns an error that explains why an install failed, or nil if it succeeded.
func installedOr(end *botdesktopv1.InstallDone) error {
	switch {
	case end == nil:
		return errors.New(kit.T("The connection to the install was lost before it finished. Check the desktop's state for the result."))
	case end.GetCode() == 0:
		return nil
	case end.GetReason() != "":
		return errors.New(end.GetReason())
	}
	return errors.New(kit.T("The install failed with exit code %d.", end.GetCode()))
}

// password asks for the sudo password for a waiting install. An empty password cancels the install.
func (d desk) password(client botdesktopv1connect.DesktopServiceClient, id string) {
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Install the agent desktop"), Label: kit.T("Sudo password for the server's computer"), Secret: true, Optional: true,
		Hint: kit.T("It is used once and never saved. Leave it empty to cancel the install."), Yes: kit.T("Continue"),
		Submit: func(ctx context.Context, password string) error {
			_, err := client.Password(ctx, &botdesktopv1.PasswordRequest{Id: id, Password: password, RequestId: uuid.NewString()})
			return err
		},
	})
}

// observe gets a ticket for another viewer, such as noVNC in a browser, and shows the address for connecting it.
func (d desk) observe(ctx context.Context, client botdesktopv1connect.DesktopServiceClient) error {
	// The viewer gets its own ID, so that it and this window can take turns in control.
	answer, err := client.Observe(ctx, &botdesktopv1.ObserveRequest{
		Profile: d.profile, Viewer: "viewer-" + uuid.NewString(), RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	d.env.Dialog(kit.Dialog{Title: kit.T("Open another viewer"), Width: style.Pct(80), Body: func(shut func()) element.Node {
		return ticketBody(ticketProps{desk: d, client: client, ticket: answer, shut: shut, again: func(ctx context.Context) error {
			return d.observe(ctx, client)
		}})
	}})
	return nil
}

// socketAddress returns the address for opening a ticket in a WebSocket viewer. It returns an empty string if the server does not have an
// address.
func socketAddress(server string, t *botdesktopv1.ObserveReply) string {
	host, secure := strings.CutPrefix(server, "https://")
	scheme := "ws://"
	if secure {
		scheme = "wss://"
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "http://"), "/")
	if host == "" || strings.HasPrefix(host, "unix:") || strings.HasPrefix(host, "/") {
		return ""
	}
	return scheme + host + t.GetPath() + "?ticket=" + t.GetTicket()
}

type ticketProps struct {
	desk
	client botdesktopv1connect.DesktopServiceClient
	ticket *botdesktopv1.ObserveReply
	shut   func()
	again  func(ctx context.Context) error // Gets another ticket and shows it
}

// ticketBody shows the address for another viewer while its ticket is valid, and can give that viewer control.
var ticketBody = component.New(func(c *state.Ctx, props ticketProps) element.Node {
	env, t := props.env, props.ticket
	left := state.UseTimer(c, state.TimerOptions{Running: true, Limit: time.Duration(t.GetExpiresIn()) * time.Second, Every: time.Second})
	address := socketAddress(env.Client.Reach().Server, t)
	where := address
	if where == "" {
		where = t.GetPath() + "?ticket=" + t.GetTicket()
	}
	says := kit.T("A viewer that speaks RFB over a WebSocket, such as noVNC, can open this address once.")
	if address == "" {
		says = kit.T("This server does not listen on a network address. Set an address in the server's settings, and add this path to it.")
	}
	good := kit.Fact{Label: kit.T("Valid for"), Value: kit.Span(left.Remaining.Round(time.Second))}
	if left.Done {
		good.Value, good.Tone = kit.T("Expired, unless a viewer already opened it"), style.Warning
	}
	return component.Col(component.Props{Gap: 1},
		component.Text(says),
		component.Text(where),
		kit.Facts(good, kit.Fact{Label: kit.T("Viewer"), Value: t.GetViewer()}, kit.Fact{Label: kit.T("Desktop"), Value: t.GetStatus().GetState()}),
		kit.Buttons(
			kit.Action{Label: kit.T("Copy the address"), Primary: true, Disabled: left.Done, Do: func() { env.Copy(where) }},
			kit.Action{Label: kit.T("New address"), Hidden: !left.Done, Run: func(ctx context.Context) error {
				props.shut()
				return props.again(ctx)
			}},
			kit.Action{Label: kit.T("Give the viewer control"), Run: func(ctx context.Context) error {
				_, err := props.client.Take(ctx, &botdesktopv1.TakeRequest{
					Profile: props.profile, Viewer: t.GetViewer(), Reason: kit.T("From another viewer"),
				})
				if err == nil {
					env.Done(kit.T("The other viewer has control"))
				}
				return err
			}},
			kit.Action{Label: kit.T("Take control from the viewer"), Run: func(ctx context.Context) error {
				_, err := props.client.Release(ctx, &botdesktopv1.ReleaseRequest{Profile: props.profile, Viewer: t.GetViewer()})
				if err == nil {
					env.Done(kit.T("The agent has control again"))
				}
				return err
			}},
			kit.Action{Label: kit.T("Close"), Do: props.shut},
		),
	)
})
