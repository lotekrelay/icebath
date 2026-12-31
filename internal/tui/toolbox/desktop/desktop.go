// Package desktop is the Desktop page of the Toolbox: the hidden desktop the agent works on, and how it uses the apps of the server's
// computer.
package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"image"
	_ "image/jpeg" // The format of DesktopService.Thumbnail.
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "desktop", Title: "Desktop", Aliases: []string{"computer use", "screen", "virtual desktop", "apps"},
		Targets: []string{"computer"},
		Areas:   []string{"bot_desktop", "tools.computer_use"},
		View:    func(v shell.Visit) element.Node { return view(v) }}
}

const (
	main     = "main"
	computer = "computer"
)

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	return ui.Parts("Desktop", kit.UseTabs(c, v, main, func(v shell.Visit) string {
		if v.Target == computer || strings.HasPrefix(v.Argument, computer) {
			return computer
		}
		return main
	}),
		ui.Part{ID: main, Label: "Agent's desktop", Content: screen()},
		ui.Part{ID: computer, Label: "This computer's apps", Content: kit.Tab(computer, apps())},
		settingsform.Part("desktop", v))
})

// picture is a screenshot of the desktop.
type picture struct {
	image image.Image
	at    time.Time
	path  string
}

// install is what the install of the desktop's packages said so far.
type install struct {
	command string
	lines   []string
	ask     string // The ID of the password sudo waits for.
	over    bool   // The server said how it ended.
}

// answer is a password for an install, which an empty one cancels.
type answer struct {
	id   string
	word *kit.Secret
}

var screen = component.View(func(c *state.Ctx) element.Node {
	l, words, tell := state.Use(c, link.Current), link.Words(c), kit.UseTell(c)
	asking, ask := state.UseState(c, "") // The dialog that is open: "take", "install" or "password".
	shown, show := state.UseState(c, picture{})
	answered, settle := state.UseState(c, "")                                                             // The ask that got its answer.
	viewed := state.UseMemo(c, func() *state.Store[bool] { return state.NewStore(false) }, state.OnMount) // The page is on screen, so it asks for the password itself.
	state.UseLayoutEffect(c, func() state.Cleanup {
		viewed.Set(true)
		return func() { viewed.Set(false) }
	}, state.OnMount)
	begun := state.UseRef(c, "") // The ID of the last install, so one whose stream was lost is followed again and not started twice.
	followed := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*botdesktopv1.Screen), opts icebath.FollowOptions) error {
		return w.FollowBotDesktop(ctx, nil, emit, opts).Wait()
	})
	now, _ := followed.Value()

	start := link.Do(c, link.Act[struct{}]{Name: "Start the desktop", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		defer followed.Reload() // The stream is silent about a start that failed.
		after, err := botdesktopv1connect.NewDesktopServiceClient(conn).Start(ctx, &botdesktopv1.StartRequest{})
		return link.Judge(after.GetRunning(), after.GetState(), after.GetBlocker()), err
	}})
	stop := link.Do(c, link.Act[bool]{Name: "Stop the desktop",
		Ask: func(force bool) *link.Question {
			q := link.Question{Title: "Stop the agent's desktop?", Text: "The programs the agent opened on it close with it.", Yes: "Stop it", Danger: true}
			if force {
				q.Text = "A person has control of it now, and stopping it ends their work. " + q.Text
			}
			return &q
		},
		Done: func(bool, link.Outcome) { show(picture{}) },
		Call: func(ctx context.Context, conn link.Conn, force bool) (link.Outcome, error) {
			done, err := botdesktopv1connect.NewDesktopServiceClient(conn).Stop(ctx, &botdesktopv1.StopRequest{Force: force, RequestId: rand.Text()})
			out := link.Did("The desktop stopped.")
			if !done.GetStopped() {
				out = link.Outcome{Tone: link.Note, Said: "The desktop was not running."}
			}
			return out, err
		}})
	take := link.Do(c, link.Act[string]{Name: "Take over the desktop",
		Done: func(_ string, out link.Outcome) { tell("You have control", out) },
		Call: func(ctx context.Context, conn link.Conn, why string) (link.Outcome, error) {
			lease, err := botdesktopv1connect.NewDesktopServiceClient(conn).Take(ctx, &botdesktopv1.TakeRequest{Reason: strings.TrimSpace(why)})
			return link.Judge(lease.GetHolder() == "human", "The agent pauses its desktop actions until you give control back.", ""), err
		}})
	release := link.Do(c, link.Act[bool]{Name: "Give the desktop back",
		Ask: func(force bool) *link.Question {
			if !force {
				return nil
			}
			return &link.Question{Title: "Give control back to the agent?", Text: "Another person or window has control now, and loses it.", Yes: "Give it back", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, force bool) (link.Outcome, error) {
			lease, err := botdesktopv1connect.NewDesktopServiceClient(conn).Release(ctx, &botdesktopv1.ReleaseRequest{Force: force})
			return link.Judge(lease.GetHolder() == "agent", "The agent has control again.", ""), err
		}})
	shot := link.Do(c, link.Act[struct{}]{Name: "Take a picture", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := botdesktopv1connect.NewDesktopServiceClient(conn).Thumbnail(ctx, &botdesktopv1.ThumbnailRequest{RequestId: rand.Text()})
		switch {
		case err != nil:
			return link.Outcome{}, err
		case done.GetSuppressed() != "":
			return link.Outcome{Tone: link.Warned, Said: "The server takes no picture while a person has control."}, nil
		case len(done.GetData()) == 0:
			return link.Outcome{Tone: link.Warned, Said: "The desktop gave no picture. It may have just stopped."}, nil
		}
		img, _, err := image.Decode(bytes.NewReader(done.GetData()))
		if err != nil {
			return link.Outcome{Tone: link.Broke, Said: "The picture could not be read.", Detail: done.GetPath(), Err: err}, nil
		}
		show(picture{img, time.Now(), done.GetPath()})
		return link.Outcome{}, nil
	}})
	change := link.Do(c, link.Act[bool]{Name: "Choose the sandbox's image",
		Ask: func(approve bool) *link.Question {
			if !approve {
				return nil
			}
			s := now.GetImageSwitch()
			return &link.Question{Title: "Move the sandbox to " + s.GetTargetImage() + "?", Yes: "Move it", Danger: true,
				Text: "It runs " + s.GetCurrentImage() + " now, which has no desktop. " + count(int(s.GetContainers()), "sandbox", "sandboxes") + " on it are made again on the new image."}
		},
		Call: func(ctx context.Context, conn link.Conn, approve bool) (link.Outcome, error) {
			done, err := botdesktopv1connect.NewDesktopServiceClient(conn).Switch(ctx, &botdesktopv1.SwitchRequest{Approve: approve, RequestId: rand.Text()})
			return link.Did("The sandbox uses " + done.GetImage() + " from its next start."), err
		}})
	password := link.Do(c, link.Act[answer]{Name: "Send the sudo password",
		Done: func(a answer, _ link.Outcome) { settle(a.id) },
		Call: func(ctx context.Context, conn link.Conn, a answer) (link.Outcome, error) {
			_, err := botdesktopv1connect.NewDesktopServiceClient(conn).Password(ctx, &botdesktopv1.PasswordRequest{Id: a.id, Password: a.word.Take(), RequestId: rand.Text()})
			return link.Outcome{}, err
		}})
	setup := link.Task(c, link.Job[string, install]{Name: "Install the desktop", Inline: true,
		Done: func(string, link.Outcome) { followed.Reload() }, // The stream tells of the desktop and its lease, not of new packages.
		Run: link.Drain(func(ctx context.Context, conn link.Conn, id string) (icebath.Stream[botdesktopv1.InstallEvent], error) {
			return botdesktopv1connect.NewDesktopServiceClient(conn).Install(ctx, &botdesktopv1.InstallRequest{RequestId: id})
		}, func(_ string, now install, event *botdesktopv1.InstallEvent) (install, *link.Outcome) {
			if event.GetPassword() != "" && !viewed.Get() {
				l.Tell(link.Notice{ID: "desktop-password", Tone: link.Note, Title: "The desktop's install waits", Body: "sudo asks for the password of the server's computer. Enter it on the Desktop page."})
			}
			return installing(now, event)
		})})
	run := setup.State()
	waiting := setup.Pending() && run.ask != "" && run.ask != answered

	commands := map[string]ui.Command{
		"start":   ui.Do("Start", "s", start, struct{}{}),
		"stop":    ui.Do("Stop", "x", stop, now.GetLease().GetHolder() == "human"),
		"take":    ui.Can("Take over", "t", func() { ask("take") }),
		"release": ui.Do("Give it back to the agent", "g", release, false),
		"shot":    ui.Do("Take a picture", "p", shot, struct{}{}),
		"install": installs(setup.Pending(), func() { ask("install") }),
		"switch":  ui.Do("Move to the image with a desktop", "m", change, true),
		"keep":    ui.Do("Keep the image without one", "n", change, false),
	}
	var all []ui.Command
	if waiting {
		all = append(all, ui.Can("Enter the sudo password", "e", func() { ask("password") }), ui.Do("Cancel the install", "c", password, answer{run.ask, cancel}))
	}
	for _, verb := range now.GetActions() {
		if k, ok := commands[verb]; ok {
			all = append(all, k)
		}
	}
	if now.GetLease().GetHolder() == "human" && !slices.Contains(now.GetActions(), "release") {
		all = append(all, ui.Do("Give it back for them", "f", release, true))
	}
	ui.UseCommands(c, all...)

	var form element.Node
	switch {
	case asking == "take":
		form = kit.Ask(kit.AskProps[string]{Title: "Take over the agent's desktop", Yes: "Take over", Shut: func() { ask("") }, Send: take.Submit,
			About: "The agent waits until you give it back. Open the desktop in your browser to see it and work on it.",
			Fields: func(value state.Binding[string]) element.Node {
				return kit.Entry{Label: "Why", Example: "Signing in to the bank", Hint: "The agent reads it. You can leave it empty.", First: true}.In(value)
			}})
	case asking == "install" && now.GetInstallCommand() != "":
		yes := ui.Can("Install", "y", func() {
			if begun.Current == "" || run.over {
				begun.Current = rand.Text()
			}
			ask("")
			setup.Run(begun.Current)
		})
		form = signin.Frame("Install what the desktop needs?", func() { ask("") }, shell.Judge(shell.Judged{About: now.GetInstallCommand(), Grants: map[string]bool{"y": true},
			Body:     []element.Node{component.Text("The server's computer runs this command, which changes its system packages:", ui.Prose), shell.CommandWhole(now.GetInstallCommand())},
			Commands: []ui.Command{yes, ui.Can("Cancel", "n", func() { ask("") })}}))
	case asking == "password" && waiting:
		form = kit.Ask(kit.AskProps[string]{Title: "The sudo password", Yes: "Go on", Forget: true, Shut: func() { ask("") },
			About: "The password of the account on the server's computer. It is used once for this command and not stored:\n" + kit.Plain(run.command),
			Fields: func(value state.Binding[string]) element.Node {
				return kit.Entry{Label: "Password", First: true, Needed: true, Secret: true}.In(value)
			},
			Send: func(ctx context.Context, word string) error {
				return password.Submit(ctx, answer{run.ask, kit.Hide(word)})
			}})
	}

	return element.Fragment(form, ui.Show(followed, func(s *botdesktopv1.Screen) element.Node {
		return arriving(arrivingProps{label: "Agent's desktop", head: ui.Status(standing(s), s.GetState()), commands: all, body: kit.Stack(failed(s, start),
			progress(setup, waiting), pictured(shown, words.Ago(time.Since(shown.at))), facts(s),
			ui.InBrowser("See the desktop and work on it", "w", "desktop", ""))})
	}))
})

// cancel is the empty password that ends an install.
var cancel = kit.Hide("")

// installs is the command that installs the desktop's packages.
func installs(busy bool, ask func()) ui.Command {
	k := ui.Can("Install what it needs", "i", ask)
	k.Busy = busy
	return k
}

// installing adds an event to the install. The last one says how it went.
func installing(now install, event *botdesktopv1.InstallEvent) (install, *link.Outcome) {
	switch kind := event.GetKind().(type) {
	case *botdesktopv1.InstallEvent_Command:
		now.command = kind.Command
	case *botdesktopv1.InstallEvent_Line:
		now.lines = append(slices.Clip(now.lines), kit.Plain(strings.TrimRight(kind.Line, "\r")))
		now.ask = ""
	case *botdesktopv1.InstallEvent_Password:
		now.ask = kind.Password
	case *botdesktopv1.InstallEvent_Done:
		now.ask, now.over = "", true
		done := kind.Done
		out := link.Did("The desktop's packages are installed.")
		if done.GetCode() != 0 {
			out = link.Judge(false, done.GetReason(), "")
			if done.GetLog() != "" {
				out.Detail = "Its whole output is in " + done.GetLog()
			}
		} else if left := done.GetStatus().GetMissing(); len(left) > 0 {
			out = link.Judge(false, "The package manager ended without an error, but the desktop still lacks "+strings.Join(left, ", ")+".", "")
		}
		return now, &out
	}
	return now, nil
}

func progress(setup link.Doing[string, install], waiting bool) element.Node {
	run := setup.State()
	if _, over := setup.Outcome(); !setup.Pending() && !over || run.command == "" {
		return nil
	}
	var at element.Node
	switch {
	case waiting:
		at = ui.Status(ui.Attention, "sudo waits for the password of the server's computer.")
	case setup.Pending():
		at = ui.Status(ui.Working, "Installing. It goes on when you leave this page.")
	default:
		at = ui.Outcome(setup)
	}
	var output element.Node
	if len(run.lines) > 0 {
		output = component.Stream(component.StreamProps{Props: component.Props{Label: "Output of the install", Height: style.Cells(min(len(run.lines), 10)), FlexShrink: style.Off}, Content: run.lines})
	}
	return kit.Section("Install", at, ui.Quiet("$ "+kit.Plain(run.command), ui.Prose), output)
}

func pictured(p picture, ago string) element.Node {
	if p.image == nil {
		return nil
	}
	size, rows := p.image.Bounds().Size(), 14
	return kit.Section("Picture, "+ago, component.Image(component.ImageProps{Source: p.image, Fit: graphics.FitContain,
		Props: component.Props{Label: "The agent's desktop", Height: style.Cells(rows), Width: style.Cells(max(2*rows*size.X/max(size.Y, 1), 1)), MaxWidth: style.Full}}))
}

// failed says why the last start did not work, until the desktop runs.
func failed(s *botdesktopv1.Screen, start link.Doing[struct{}, struct{}]) element.Node {
	if out, over := start.Outcome(); !over || out.OK() || s.GetRunning() {
		return nil
	}
	return ui.Outcome(start)
}

func standing(s *botdesktopv1.Screen) ui.State {
	switch {
	case s.GetRunning() && s.GetLease().GetHolder() == "human":
		return ui.Attention
	case s.GetRunning():
		return ui.Good
	case s.GetPid() != 0:
		return ui.Working
	case s.GetImageSwitch() != nil:
		return ui.Attention
	case s.GetBlocker() != "":
		return ui.Failed
	}
	return ui.Off
}

func facts(s *botdesktopv1.Screen) element.Node {
	var all []ui.Fact
	add := func(label, value string, at ui.State, notes ...string) {
		if value != "" {
			all = append(all, ui.Fact{Label: label, Value: kit.Plain(value), State: at, Notes: notes})
		}
	}
	add("What keeps it from starting", s.GetBlocker(), ui.Failed)
	if !s.GetRunning() { // The state names what is missing.
		add("Installed with", s.GetInstallCommand(), ui.Plain)
	}
	add("Runs", s.GetRuns(), ui.Plain)
	if w := s.GetImageSwitch(); w != nil {
		add("Sandbox image", w.GetCurrentImage(), ui.Plain, "It can move to "+w.GetTargetImage()+", which has a desktop.")
	}
	if s.GetRunning() {
		who := map[string]string{"agent": "The agent", "human": "A person"}[s.GetLease().GetHolder()]
		var why []string
		if s.GetLease().GetReason() != "" {
			why = []string{kit.Plain(s.GetLease().GetReason())}
		}
		add("In control", who, ui.Plain, why...)
		add("Display", s.GetDisplay(), ui.Plain)
	}
	add("Size", s.GetGeometry(), ui.Plain)
	add("Its browser", s.GetBrowser(), ui.Plain)
	if s.GetMemoryAvailableMb() >= 0 {
		value := strconv.Itoa(int(s.GetMemoryAvailableMb())) + " MB"
		if s.GetMemoryLimitMb() >= 0 {
			value += " of " + strconv.Itoa(int(s.GetMemoryLimitMb())) + " MB"
		}
		add("Free memory", value, ui.Plain)
	}
	return ui.Sheet(all...)
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

type arrivingProps struct {
	label    string
	head     element.Node // What stays in view.
	commands []ui.Command
	body     element.Node
}

// arriving is a page whose main thing is its buttons, which take the keyboard as the person comes, over what scrolls.
var arriving = component.New(func(c *state.Ctx, p arrivingProps) element.Node {
	first := state.UseRef(c, element.FragmentHandle{})
	whole := state.UseRef[*element.Host](c, nil)
	ui.UseArrival(c, func() ui.Target { return buttons{whole.Current, first.Current} })
	return component.Col(ui.Filling(component.Props{Ref: whole, Gap: 1}), p.head, element.FragmentWithRef(first, ui.Buttons(false, p.commands...),
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Label: p.label, Style: ui.Fill}}, p.body)))
})

// buttons is a target that puts the focus on the first thing in a part of the page.
type buttons struct {
	*element.Host
	first element.FragmentHandle
}

func (b buttons) Focus() { b.first.Focus() }
