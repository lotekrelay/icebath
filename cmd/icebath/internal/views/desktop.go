package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	botdesktopv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/pictures"
)

// desktopSection is the settings section of the agent desktop.
const desktopSection = "bot_desktop"

// The verbs DesktopService lists in Screen.actions for what applies to the desktop now.
const (
	desktopStart   = "start"
	desktopStop    = "stop"
	desktopTake    = "take"
	desktopRelease = "release"
	desktopShot    = "shot"
	desktopInstall = "install"
	desktopSwitch  = "switch"
	desktopKeep    = "keep"
)

// desktopHuman is the Lease.holder of a desktop a human controls.
const desktopHuman = "human"

// desktopSplit parts a view argument into the profile a leading "@profile" gives, empty without one, and the words after it.
func desktopSplit(argument string) (profile, rest string) {
	argument = strings.TrimSpace(argument)
	if !strings.HasPrefix(argument, "@") {
		return "", argument
	}
	profile, rest, _ = strings.Cut(argument[1:], " ")
	return strings.TrimSpace(profile), strings.TrimSpace(rest)
}

// desktopView shows the agent desktop live, who controls it, and what it needs to run.
func desktopView() View {
	return View{
		Target: "desktop", Title: "Agent desktop", About: "The hidden desktop the agent opens programs on, and who controls it",
		Group: GroupWorkspace, Words: "bot desktop vnc rfb xvnc take control screenshot sandbox image",
		Render: func(open Open) m.Node { return desktopPage(open) },
	}
}

// desktopHeld is the desktop's state the view keeps, and why it stopped coming.
type desktopHeld struct {
	// screen is the last state the server sent, nil before the first one came
	screen *botdesktopv1.Screen
	// problem says why the server stopped sending it, empty while it sends
	problem string
}

// desktopShotProps are what the screenshot dialog shows.
type desktopShotProps struct {
	// path is where the screenshot is kept on the host
	path string
	// picture is the screenshot
	picture *m.Framebuffer
	// close closes the dialog
	close func()
}

// desktopShotDialog shows a screenshot the server saved, and the path the server saved it to.
var desktopShotDialog = m.Component(func(c *m.Ctx, p desktopShotProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Screenshot"), Width: kit.DialogWidth(win.W, 110), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "desktop-shot-copy", Label: w.T("Copy path"), Variant: m.ButtonFlat, Compact: true,
				Disabled: p.path == "", OnClick: func() {
					clip.Copy(p.path)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Agent desktop"), Text: w.T("Copied to clipboard."), Key: "desktop-copy"})
				}}),
			m.Button(m.ButtonProps{ID: "desktop-shot-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true,
				OnClick: p.close}),
		),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		m.ImageView(m.ImageViewProps{Framebuffer: p.picture, Fit: m.FitContain, Style: m.NewStyle().WPct(100).H(max(6, win.H-16))}),
		kit.Facts([]kit.Fact{{Name: w.T("Saved to"), Value: p.path, Code: true}}),
	))
})

// desktopPage draws a profile's agent desktop: live while it runs, beside its details, including who controls it, and what keeps it
// from running while it does not. It starts and stops it, takes control and gives it back, saves screenshots, installs its packages
// and moves its sandbox to an image with a desktop. An "@profile" first in the argument shows that profile's desktop.
var desktopPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	handle := m.UseApp(c)
	win := m.UseWindowSize(c)
	profile, _ := desktopSplit(open.Argument)
	held, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(desktopHeld)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		follower := client.FollowBotDesktop(ctx, &botdesktopv1.WatchRequest{Profile: profile}, func(screen *botdesktopv1.Screen) {
			each(desktopHeld{screen: screen})
		}, icebath.FollowOptions{})
		go func() {
			<-follower.Done()
			if err := follower.Err(); err != nil && ctx.Err() == nil {
				each(desktopHeld{screen: follower.Last(), problem: app.Say(err)})
			}
		}()
		return follower.Stop
	}, profile)

	screen := held.screen
	can := func(verb string) bool { return slices.Contains(screen.GetActions(), verb) }
	lease := screen.GetLease()
	human := lease.GetHolder() == desktopHuman
	mine := human && can(desktopRelease)
	local := link.Reach.Server == "" || link.Reach.Local
	client := func(conn core.Conn) botdesktopv1connect.DesktopServiceClient {
		return botdesktopv1connect.NewDesktopServiceClient(conn)
	}

	start := func() {
		run.Do(w.T("Agent desktop"), func(ctx context.Context, conn core.Conn) error {
			_, err := client(conn).Start(ctx, &botdesktopv1.StartRequest{Profile: profile})
			return err
		})
	}
	stop := func() {
		about := w.T("Every program open on the desktop closes, and the agent starts it again when a tool needs it.")
		if human {
			about = w.T("A human has control of the desktop. Stopping it ends their work, gives control back to the agent and closes " +
				"every program open on it.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop the agent desktop?"), Danger: true, Action: w.T("Stop it"), About: about,
				Close: close,
				Run: func(ctx context.Context) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*botdesktopv1.StopReply, error) {
						return client(conn).Stop(ctx, &botdesktopv1.StopRequest{Profile: profile, Force: human, RequestId: uuid.NewString()})
					})
					return err
				}})
		})
	}
	take := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Take control of the desktop"), Action: w.T("Take control"), Close: close,
				Hint: w.T("What you are about to do"),
				About: w.T("The agent pauses its desktop actions until you give control back, and reads your reason. Leaving this view " +
					"gives control back too."),
				Submit: func(ctx context.Context, reason string) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*botdesktopv1.Lease, error) {
						return client(conn).Take(ctx, &botdesktopv1.TakeRequest{Profile: profile, Reason: strings.TrimSpace(reason)})
					})
					return err
				}})
		})
	}
	release := func() {
		run.Do(w.T("Agent desktop"), func(ctx context.Context, conn core.Conn) error {
			_, err := client(conn).Release(ctx, &botdesktopv1.ReleaseRequest{Profile: profile})
			return err
		})
	}
	reclaim := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Give control back to the agent?"), Danger: true, Action: w.T("Give it back"),
				Close: close, Detail: lease.GetReason(),
				About: w.T("Another viewer has control of the desktop. Their keys stop reaching it, and the agent goes back to work."),
				Run: func(ctx context.Context) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*botdesktopv1.Lease, error) {
						return client(conn).Release(ctx, &botdesktopv1.ReleaseRequest{Profile: profile, Force: true})
					})
					return err
				}})
		})
	}
	shot := func() {
		run.Do(w.T("Agent desktop"), func(ctx context.Context, conn core.Conn) error {
			reply, err := client(conn).Thumbnail(ctx, &botdesktopv1.ThumbnailRequest{Profile: profile, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			switch {
			case reply.GetSuppressed() != "":
				return lang.Errorf("A human has control of the desktop, so screenshots wait until control returns.")
			case len(reply.GetData()) == 0:
				return lang.Errorf("The desktop is not running, so there is nothing to capture.")
			}
			decoded, err := pictures.Decode(reply.GetData(), 0, 0)
			if err != nil {
				return err
			}
			picture := m.FramebufferFromImage(decoded)
			path := reply.GetPath()
			nav.Ask(func(close func()) m.Node {
				return desktopShotDialog(desktopShotProps{path: path, picture: picture, close: close})
			})
			return nil
		})
	}
	// packages installs the desktop packages, shows what the install prints, and asks for the sudo password when sudo wants it.
	packages := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: w.T("Install the desktop packages"), Close: close,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					stream, err := client(conn).Install(ctx, &botdesktopv1.InstallRequest{Profile: profile, RequestId: uuid.NewString()})
					if err != nil {
						return "", err
					}
					defer stream.Close()
					for {
						event, err := stream.Receive()
						if errors.Is(err, io.EOF) {
							return "", lang.Errorf("The install ended before it said how it went.")
						}
						if err != nil {
							return "", err
						}
						switch kind := event.GetKind().(type) {
						case *botdesktopv1.InstallEvent_Command:
							tell(w.T("Running %s", kind.Command))
						case *botdesktopv1.InstallEvent_Line:
							tell(kind.Line)
						case *botdesktopv1.InstallEvent_Password:
							desktopSudo(app, nav, w, kind.Password)
						case *botdesktopv1.InstallEvent_Done:
							done := kind.Done
							if done.GetCode() == 0 {
								return w.T("The desktop packages are installed. Start the desktop to use it."), nil
							}
							why := cmp.Or(done.GetReason(), w.T("The install failed with exit code %d.", done.GetCode()))
							if log := done.GetLog(); log != "" {
								why += " " + w.T("The whole output is in %s.", kit.Tilde(log))
							}
							return "", errors.New(why)
						}
					}
				}})
		})
	}
	// install says what the install runs, since it changes the host as root, and runs it once the user agrees.
	install := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Install the desktop packages?"), Detail: screen.GetInstallCommand(), Action: w.T("Install"),
				About: w.T("icebath runs the package manager as root on the host, and asks for your sudo password if needed."),
				Close: close,
				Run: func(context.Context) error {
					packages()
					return nil
				}})
		})
	}
	move := func() {
		image := screen.GetImageSwitch()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Move the sandbox to an image with a desktop?"), Action: w.T("Switch"), Close: close,
				Detail: w.As("change", "%s to %s", image.GetCurrentImage(), image.GetTargetImage()),
				About: w.T("The sandbox runs the new image from its next start, so the agent can open its desktop there. %s.",
					w.N(image.GetContainers(), "%d sandbox still runs the old image", "%d sandboxes still run the old image", image.GetContainers())),
				Run: func(ctx context.Context) error {
					moved, err := core.Call(app, func(_ context.Context, conn core.Conn) (*botdesktopv1.SwitchReply, error) {
						return client(conn).Switch(ctx, &botdesktopv1.SwitchRequest{Profile: profile, Approve: true, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Agent desktop"), Key: "desktop",
						Text: w.T("The sandbox moves to %s at its next start.", moved.GetImage())})
					return nil
				}})
		})
	}
	keep := func() {
		run.Do(w.T("Agent desktop"), func(ctx context.Context, conn core.Conn) error {
			kept, err := client(conn).Switch(ctx, &botdesktopv1.SwitchRequest{Profile: profile, Approve: false, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Agent desktop"), Key: "desktop",
				Text: w.T("The sandbox stays on %s, which has no desktop.", kept.GetImage())})
			return nil
		})
	}

	var acts []kit.Action
	switch {
	case can(desktopStart):
		acts = append(acts, kit.Action{Key: "space", Title: w.T("start"), Main: true, Run: start})
	case can(desktopStop):
		acts = append(acts, kit.Action{Key: "space", Title: w.T("stop"), Danger: true, Run: stop})
	}
	switch {
	case mine:
		acts = append(acts,
			kit.Action{Key: "enter", Title: w.T("use the desktop"), Main: true, Run: func() { handle.SetFocus(desktopScreenID) },
				Off: off(!screen.GetRunning(), w.T("The desktop is not running."))},
			kit.Action{Key: "x", Title: w.T("give back"), Run: release},
			kit.Action{Key: desktopLeave, Title: w.T("leave the desktop"), Quiet: true, Run: handle.Blur},
		)
	case can(desktopTake):
		acts = append(acts, kit.Action{Key: "enter", Title: w.T("take control"), Main: true, Run: take})
	}
	if human && !mine {
		acts = append(acts, kit.Action{Key: "x", Title: w.T("return to the agent"), Danger: true, Run: reclaim})
	}
	if can(desktopShot) {
		acts = append(acts, kit.Action{Key: "p", Title: w.T("screenshot"), Run: shot})
	}
	if can(desktopInstall) {
		acts = append(acts, kit.Action{Key: "i", Title: w.T("install"), Main: true, Run: install,
			Off: off(!local, w.T("Only an icebath client on the host can install desktop packages there."))})
	}
	if can(desktopSwitch) {
		acts = append(acts, kit.Action{Key: "enter", Title: w.T("switch image"), Main: true, Run: move})
	}
	if can(desktopKeep) {
		acts = append(acts, kit.Action{Key: "m", Title: w.T("keep the image"), Run: keep})
	}
	acts = append(acts, kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(desktopSection) }})

	note := ""
	switch {
	case screen == nil:
	case mine:
		note = w.T("you have control")
	case screen.GetRunning() && human:
		note = w.T("a human has control")
	case screen.GetRunning():
		note = w.T("the agent is in control")
	case screen.GetPid() != 0:
		note = w.T("starting")
	default:
		note = w.T("stopped")
	}
	if profile != "" {
		note = strings.TrimSpace(w.T("profile %s", profile) + "  " + note)
	}
	page := kit.PageProps{Title: w.T("Agent desktop"), Note: note, Close: open.Close, Busy: run.Busy, Actions: acts}
	switch {
	case screen == nil && held.problem != "":
		return kit.Page(page, kit.Empty(kit.EmptyProps{Problem: held.problem}))
	case screen == nil:
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
	}

	control, controlTone := w.T("The agent"), core.ToneGood
	switch {
	case mine:
		control, controlTone = w.T("You"), core.ToneWarn
	case human:
		control, controlTone = w.T("Another viewer"), core.ToneWarn
	}
	since := ""
	if human && lease.GetSince() > 0 {
		since = kit.Since(w, time.Unix(int64(lease.GetSince()), 0))
	}
	memory := ""
	if free := screen.GetMemoryAvailableMb(); free >= 0 {
		memory = w.T("%s free", w.Size(float64(free)*1024*1024))
		if limit := screen.GetMemoryLimitMb(); limit > 0 {
			memory = w.T("%s free of %s", w.Size(float64(free)*1024*1024), w.Size(float64(limit)*1024*1024))
		}
	}
	process := ""
	if pid := screen.GetPid(); pid != 0 {
		process = strconv.Itoa(int(pid))
	}
	blocked := ""
	if !screen.GetRunning() {
		blocked = screen.GetBlocker()
	}
	// The heading says where the desktop runs, so the facts start with the sandbox and who controls it.
	facts := []kit.Fact{
		{Name: w.T("Sandbox"), Value: screen.GetSandbox()},
		{Name: w.T("Control"), Value: control, Tone: controlTone},
		{Name: w.T("Why"), Value: lease.GetReason()},
		{Name: w.T("Since"), Value: since},
		{Name: w.T("Display"), Value: screen.GetDisplay(), Code: true},
		{Name: w.T("Size"), Value: screen.GetGeometry()},
		{Name: w.T("Browser"), Value: kit.Tilde(screen.GetBrowser()), Code: true},
		{Name: w.As("computer", "Memory"), Value: memory},
		{Name: w.T("Process"), Value: process},
		{Name: w.T("Socket"), Value: kit.Tilde(screen.GetSocket()), Code: true},
		{Name: w.T("Missing"), Value: w.List(screen.GetMissing()...), Tone: core.ToneWarn},
		{Name: w.T("Blocked by"), Value: blocked, Tone: core.ToneError},
		{Name: w.T("Live updates"), Value: held.problem, Tone: core.ToneError},
	}
	// The desktop's sheet and the sandbox image's share one name column, so their values start in one place.
	var imageFacts []kit.Fact
	if image := screen.GetImageSwitch(); image != nil {
		imageFacts = []kit.Fact{
			{Name: w.T("Now"), Value: image.GetCurrentImage(), Code: true},
			{Name: w.T("With a desktop"), Value: image.GetTargetImage(), Code: true},
			{Name: w.T("Sandboxes on it"), Value: strconv.Itoa(int(image.GetContainers()))},
		}
	}
	wide := kit.FactsWidth(facts, imageFacts)
	var installing, switching m.Node
	if command := screen.GetInstallCommand(); command != "" {
		installing = kit.Part(th, w.As("noun", "Install"),
			kit.Block(th, command),
			kit.Quiet(th, w.T("icebath runs this on the host with sudo and prompts for your password.")),
		)
	}
	if imageFacts != nil {
		switching = kit.Part(th, w.T("Sandbox image"), kit.FactsWide(imageFacts, wide))
	}
	side := []m.Node{
		kit.Heading(th, cmp.Or(screen.GetRuns(), w.T("Agent desktop")), screen.GetState()),
		kit.FactsWide(facts, wide),
		installing,
		switching,
		kit.Buttons("desktop-act", acts...),
	}
	if !screen.GetRunning() {
		return kit.Page(page, kit.Scroll("desktop", side...))
	}
	picture := desktopLive(desktopLiveProps{profile: profile, running: true, mine: mine})
	if win.W >= 110 {
		return kit.Page(page, m.Row(m.Props{Style: kit.Fill().GapAll(2)},
			m.Box(m.Props{Style: m.NewStyle().HPct(100).Flex(1).MinW(0)}, picture),
			m.Box(m.Props{Style: m.NewStyle().HPct(100).W(46).Fixed()}, kit.Scroll("desktop", side...)),
		))
	}
	return kit.Page(page, m.Col(m.Props{Style: kit.Fill().GapAll(1)},
		m.Box(m.Props{Style: m.NewStyle().WPct(100).HPct(60).MinH(8)}, picture),
		m.Box(m.Props{Style: m.NewStyle().WPct(100).Flex(1).MinH(0)}, kit.Scroll("desktop", side...)),
	))
})

// desktopSudo asks the user for the sudo password a running install waits for, and answers ask with it. Closing the prompt without a
// password cancels the install.
func desktopSudo(app *core.App, nav kit.Nav, w *lang.Language, ask string) {
	answered := new(atomic.Bool)
	answer := func(ctx context.Context, password string) error {
		_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*botdesktopv1.PasswordReply, error) {
			return botdesktopv1connect.NewDesktopServiceClient(conn).Password(ctx, &botdesktopv1.PasswordRequest{Id: ask, Password: password,
				RequestId: uuid.NewString()})
		})
		return err
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Password for sudo"), Secret: true, Action: w.T("Install"),
			About: w.T("The install runs the package manager as root on the host. icebath uses the password once and does " +
				"not keep it. Cancel stops the install."),
			Close: func() {
				if answered.CompareAndSwap(false, true) {
					go func() { _ = answer(app.Context(), "") }()
				}
				close()
			},
			Submit: func(ctx context.Context, password string) error {
				if password == "" {
					return lang.Errorf("Type the password, or cancel to stop the install.")
				}
				if err := answer(ctx, password); err != nil {
					return err
				}
				answered.Store(true)
				return nil
			}})
	})
}
