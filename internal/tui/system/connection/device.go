package connection

import (
	"context"
	"slices"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// mode is a way to offer this computer to an agent on a remote server.
type mode struct {
	id, name, short string
	lets            string // What the agent may do.
}

var modes = []mode{
	{icebath.DeviceOff, "Off", "no access", "The agent on the other server cannot run anything on this computer. That server learns only that access is off, and nothing about this computer. Turning it off stops every command it still runs here."},
	{icebath.DeviceAsk, "Ask", "asks first", "The agent can ask to run commands, change files and use the apps on this computer. Nothing happens until you allow it. You see the whole command first and allow it once, allow it for the session, or deny it."},
	{icebath.DeviceAlways, "Always", "never asks", "The agent runs commands, changes files and uses the apps on this computer without asking you. It can do what your account can do. Use it only with a server you trust as much as yourself."},
}

// devicePart says what an agent on a remote server may do on this computer, and changes it. The choice stays on this computer, so no
// server can set or widen it.
var devicePart = component.View(func(c *state.Ctx) element.Node {
	l := state.Use(c, link.Current)
	here := state.Use(c, l.Server())
	now := link.Load(c, func(context.Context, link.Conn) (string, error) { return l.Client().DeviceMode(), nil })
	state.UseInterval(c, readEvery, now.Reload)
	set := link.Do(c, link.Act[string]{Name: "Change this computer's access", Inline: true, Done: func(string, link.Outcome) { now.Reload() },
		Ask: func(id string) *link.Question {
			if id != icebath.DeviceAlways {
				return nil
			}
			return &link.Question{Title: "Let the agent act here without asking?", Yes: "Always allow", Danger: true,
				Text: modes[slices.IndexFunc(modes, func(m mode) bool { return m.id == id })].lets}
		},
		Call: func(_ context.Context, _ link.Conn, id string) (link.Outcome, error) {
			return link.Outcome{}, l.Client().SetDeviceMode(id)
		}})
	return ui.Show(now, func(current string) element.Node {
		return ui.Page([]element.Node{offered(here, current)}, ui.Outcome(set), ui.Browse(ui.Browser[mode]{
			Label: "Access", Items: modes, Key: func(m mode) string { return m.id },
			Row: func(m mode) ui.Row {
				if m.id != current {
					return ui.Row{Name: m.name, Status: m.short}
				}
				at := map[string]ui.State{icebath.DeviceOff: ui.Off, icebath.DeviceAsk: ui.Good, icebath.DeviceAlways: ui.Attention}[m.id]
				return ui.Row{State: at, Name: m.name, Status: m.short + ", in use"}
			},
			Detail: func(m mode) element.Node { return component.Text(m.lets, ui.Prose) },
			Commands: func(m mode) []ui.Command {
				use := ui.Do("Use it", "e", set, m.id)
				use.Disabled = use.Disabled || m.id == current
				return []ui.Command{use}
			}}))
	})
})

// offered says whether the choice has an effect on the server the window uses now.
func offered(here link.Server, current string) element.Node {
	switch {
	case !here.Remote():
		return ui.Quiet("This window works on this computer's own server, where the agent runs already. The choice counts once the window works on another server.", ui.Prose)
	case !slices.Contains(here.Features, icebath.DeviceBridge):
		return ui.Status(ui.Off, "The server at "+here.Name()+" does not use other computers, so its agent cannot act on this one.")
	case current == icebath.DeviceOff:
		return ui.Status(ui.Off, "The agent on "+here.Name()+" cannot act on this computer.")
	case current == icebath.DeviceAlways:
		return ui.Status(ui.Attention, "The agent on "+here.Name()+" acts on this computer without asking.")
	}
	return ui.Status(ui.Good, "The agent on "+here.Name()+" asks before it acts on this computer.")
}
