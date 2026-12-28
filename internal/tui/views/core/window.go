package core

import (
	"context"
	"sort"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// window shows the settings that belong to this program and not to a server: the server it uses, how its new sessions start,
// whether agents on other servers may use this computer, its language, and the shell variables for reaching the same server.
var window = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	profile := kit.UseProfile(c)
	session := kit.UseSession(c)
	yolo := kit.UseYolo(c)
	// The client's own state, such as its server, is read each time the view draws.
	_, again := state.UseReducer(c, func(n, by int) int { return n + by }, 0)
	redraw := func() { again(1) }
	reach := env.Client.Reach()
	mode := env.Client.DeviceMode()
	learns := kit.UseQuery(c, func(ctx context.Context) (*icebath.Environment, error) {
		return env.Client.Environment(ctx, "")
	})
	shell := env.Client.ShellEnv("")

	where := kit.T("Inside this program")
	if reach.Server != "" {
		where = reach.Server
	}
	here := kit.T("No, on another computer")
	if reach.Server == "" || reach.Local || icebath.SameComputer(reach.Server) {
		here = kit.T("Yes")
	}
	facts := []kit.Fact{
		{Label: kit.T("Profile"), Value: kit.Or(profile, reach.Profile, "default")},
		{Label: kit.T("Server"), Value: where},
		{Label: kit.T("On this computer"), Value: here},
		{Label: kit.T("Folder"), Value: env.Folder},
	}
	if reach.Fell != "" {
		back := kit.T("It does not answer yet.")
		if reach.Answers {
			back = kit.T("It answers again.")
		}
		facts = append(facts, kit.Fact{
			Label: kit.T("Saved server"), Value: reach.Fell + ". " + kit.Or(reach.Why, "") + " " + back, Tone: style.Warning,
		})
	}
	if session.ID != "" {
		facts = append(facts, kit.Fact{Label: kit.T("Session"), Value: kit.Or(session.Title, session.ID)})
	}

	approvals := kit.T("New sessions ask before the agent does something that needs approval, following the profile's settings.")
	if yolo {
		approvals = kit.T("New sessions start with approvals off: the agent runs every command and makes every edit without asking.")
	}
	var told []kit.Fact
	if e := learns.Value; e != nil {
		names := make([]string, 0, len(e.Env))
		for name := range e.Env {
			names = append(names, name)
		}
		sort.Strings(names)
		kept := kit.Or(strings.Join(names, ", "), kit.T("None"))
		if e.Over {
			kept = kit.T("None, because there were more than a session accepts.")
		}
		told = []kit.Fact{
			{Label: kit.T("Computer name"), Value: e.Host},
			{Label: kit.T("Counts as the server's computer"), Value: yes(e.Local)},
			{Label: kit.T("Started by icebath"), Value: yes(e.Launched)},
			{Label: kit.T("Kept variables"), Value: kept},
		}
	}

	return kit.Body(kit.BodyProps{
		About:  kit.T("Settings that belong to this window and this computer, not to a server."),
		Scroll: true,
		Actions: []kit.Action{
			{Label: kit.T("Move back to the saved server"), Key: "m", Primary: true, Hidden: !reach.Answers, Run: func(ctx context.Context) error {
				var open []icebath.Open
				if session.ID != "" {
					open = append(open, icebath.Open{ID: session.ID, Profile: session.Profile})
				}
				err := env.Client.Move(ctx, open)
				redraw()
				return err
			}},
			{Label: kit.T("Approvals for new sessions"), Key: "a", Do: func() {
				if yolo {
					env.SetYolo(false)
					env.Done(kit.T("New sessions ask again"))
					return
				}
				env.Confirm(kit.Confirmation{
					Title: kit.T("Start new sessions with approvals off?"), Tone: style.Danger, Yes: kit.T("Turn approvals off"),
					Body: kit.T("In new sessions from this window, the agent runs every command and changes every file without asking you. The open session and other windows' sessions keep their current mode."),
					Run: func(context.Context) error {
						env.SetYolo(true)
						return nil
					},
				})
			}},
			{Label: kit.T("Offer this computer to other servers"), Key: "d", Do: func() { offer(env, mode, redraw) }},
			{Label: kit.T("Language"), Key: "l", Do: func() { env.Open("language", "") }},
			{Label: kit.T("Copy the shell variables"), Key: "y", Disabled: len(shell) == 0, Do: func() { env.Copy(strings.Join(shell, "\n")) }},
			{Label: kit.T("Status report"), Key: "s", Do: func() { env.Open("system", "") }},
			{Label: kit.T("Reload"), Key: "r", Do: func() {
				learns.Reload()
				redraw()
			}},
		},
	},
		kit.Section(kit.T("Connection"), kit.Facts(facts...)),
		kit.Section(kit.T("New sessions"), component.Text(approvals, tone(c, yolo))),
		kit.Section(kit.T("Access for agents on other servers"),
			kit.Facts(kit.Fact{Label: kit.T("Offered"), Value: offered(mode), Tone: offerTone(mode)}),
			kit.Quiet(kit.T("When this window uses a server on another computer, agents on that server can run commands and use apps on this computer if you allow it. Only you can change this setting, never a server. Requests from agents appear above the message field.")),
		),
		kit.Section(kit.T("Language"), kit.Facts(
			kit.Fact{Label: kit.T("Current language"), Value: kit.Or(kit.Language().ID(), "en")},
			kit.Fact{Label: kit.T("Chosen by"), Value: kit.Or(map[bool]string{
				true: kit.T("You, for this window"), false: kit.T("The profile and this computer"),
			}[env.OwnLanguage() != ""])},
		)),
		kit.Section(kit.T("Shared with new sessions"), kit.Load(learns, func(*icebath.Environment) element.Node {
			return kit.Facts(told...)
		})),
		kit.Section(kit.T("Shell variables for the same server"),
			component.Text(kit.Or(strings.Join(shell, "\n"), kit.T("This window does not use a settings folder on this computer, so there are no variables to set."))),
		),
	)
})

// tone returns the warning color for a sentence when on is set.
func tone(c *state.Ctx, on bool) style.Style {
	if on {
		return style.Style{Ink: style.Ink{FG: kit.ToneColor(c, style.Danger)}}
	}
	return style.Style{}
}

// offered describes how this computer is offered to servers on other computers.
func offered(mode string) string {
	switch mode {
	case icebath.DeviceAsk:
		return kit.T("Yes, but it asks you before every action")
	case icebath.DeviceAlways:
		return kit.T("Yes, and agents act without asking")
	}
	return kit.T("Not at all")
}

func offerTone(mode string) style.Tone {
	switch mode {
	case icebath.DeviceAsk:
		return style.Primary
	case icebath.DeviceAlways:
		return style.Danger
	}
	return style.Neutral
}

// offer asks how to offer this computer to agents on other servers.
func offer(env *kit.Env, mode string, done func()) {
	set := func(next string) error {
		if err := env.Client.SetDeviceMode(next); err != nil {
			return err
		}
		done()
		env.Done(kit.T("Offered to other servers: %s", offered(next)))
		return nil
	}
	env.Choose(kit.Choosing{
		Title: kit.T("Access for agents on other servers"),
		Options: []kit.Choice{
			{Value: icebath.DeviceOff, Label: kit.T("Not at all"), About: kit.T("A server only learns that this computer is not available."), Badge: current(mode, icebath.DeviceOff)},
			{Value: icebath.DeviceAsk, Label: kit.T("Ask me every time"), About: kit.T("Each action waits for your answer in this window."), Badge: current(mode, icebath.DeviceAsk)},
			{Value: icebath.DeviceAlways, Label: kit.T("Without asking"), About: kit.T("Agents run commands and use apps here without waiting for you."), Badge: current(mode, icebath.DeviceAlways)},
		},
		Pick: func(_ context.Context, next string) error {
			if next != icebath.DeviceAlways {
				return set(next)
			}
			env.Confirm(kit.Confirmation{
				Title: kit.T("Let agents act on this computer without asking?"), Tone: style.Danger, Yes: kit.T("Allow"),
				Body: kit.T("Whenever this window uses a server on another computer, agents on that server can run commands and use apps on this computer without asking you. Changing this setting clears everything you allowed before."),
				Run:  func(context.Context) error { return set(next) },
			})
			return nil
		},
	})
}

// current returns a badge for the current choice.
func current(mode, value string) string {
	if mode == value || mode == "" && value == icebath.DeviceOff {
		return kit.T("current")
	}
	return ""
}

func yes(on bool) string {
	if on {
		return kit.T("Yes")
	}
	return kit.T("No")
}
