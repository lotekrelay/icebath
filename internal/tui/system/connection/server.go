package connection

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	machinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1/machinev1connect"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readEvery is how often the page reads again what no stream sends.
const readEvery = 5 * time.Second

// serverPart says where the window works, on which computer, what runs there, and which server the profile saved.
var serverPart = component.View(func(c *state.Ctx) element.Node {
	l := state.Use(c, link.Current)
	here := state.Use(c, l.Server())
	machine := link.Load(c, func(ctx context.Context, conn link.Conn) (*machinev1.FactsResponse, error) {
		return machinev1connect.NewMachineServiceClient(conn).Facts(ctx, &machinev1.FactsRequest{})
	})
	busy := link.Load(c, func(ctx context.Context, conn link.Conn) (*serverv1.BusyResponse, error) {
		return serverv1connect.NewServerServiceClient(conn).Busy(ctx, &serverv1.BusyRequest{})
	})
	state.UseInterval(c, readEvery, busy.Reload)
	kept := useSaved(c)
	again := useReturn(c, l)
	check := useCheck(c)
	clear := useClear(c)
	open, setOpen := state.UseState(c, false)
	// What a check or a move said belongs to the server the window was on.
	state.UseEffect(c, func() state.Cleanup {
		check.Clear()
		again.Clear()
		return nil
	}, state.On(here.Join))

	saved, _ := kept.Value()
	var bar []ui.Command
	if here.Reach.Fell != "" {
		back := ui.Do("Go back to it", "b", again, struct{}{})
		back.Disabled = back.Disabled || !here.Reach.Answers
		bar = append(bar, back)
	}
	if saved.shown != "" {
		bar = append(bar, ui.Do("Check it", "c", check, saved.profile))
	}
	bar = append(bar, ui.Can("Use another server", "u", func() { setOpen(true) }))
	if saved.shown != "" || saved.problem != "" {
		bar = append(bar, ui.Do("Stop using it", "d", clear, saved.profile))
	}

	var fell element.Node
	if here.Reach.Fell != "" {
		word := "It does not answer yet. The window asks it again by itself."
		if here.Reach.Answers {
			word = "It answers now, and the window can go back once nothing here holds it."
		}
		fell = component.Col(component.Props{}, ui.Status(ui.Attention, "This window should use "+here.Reach.Fell+" and does not."), ui.Quiet(sentences(here.Reach.Why, word), ui.Prose))
	}
	return element.Fragment(
		sheet("Server", bar, fell, ui.Outcome(again), ui.Outcome(check), ui.Outcome(clear),
			group("Where this window works", ui.Sheet(whereFacts(here, machine, busy)...)),
			group("The saved server", ui.Show(kept, func(s saving) element.Node { return savedSheet(s, here) }))),
		useServer(useServerProps{open, setOpen}))
})

// whereFacts puts the server, its computer and what it runs into lines. While the server does not answer, only what the window knows by
// itself shows.
func whereFacts(here link.Server, machine link.Data[*machinev1.FactsResponse], busy link.Data[*serverv1.BusyResponse]) []ui.Fact {
	server := ui.Fact{Label: "Server", Value: place(here), State: ui.Good, Notes: []string{"Connected."}}
	if !here.Connected {
		server.State, server.Notes = ui.Failed, []string{cmp.Or(here.Trouble, "It does not answer."), "The window connects again by itself."}
	}
	facts := []ui.Fact{server, {Label: "Profile", Value: here.Profile}, {Label: "Version", Value: cmp.Or(here.Version, "Development build")}}
	if !here.Connected {
		return facts
	}
	return append(facts, read("Computer", machine, func(m *machinev1.FactsResponse) ui.Fact { return computer(m) }),
		read("Running there", busy, func(b *serverv1.BusyResponse) ui.Fact {
			return ui.Fact{Value: cmp.Or(b.GetSummary(), "Nothing right now")}
		}))
}

// read returns the line for something read from the server, in whatever phase it is.
func read[T any](label string, d link.Data[T], view func(T) ui.Fact) ui.Fact {
	f := ui.Fact{Value: "Asking the server", State: ui.Working}
	if value, has := d.Value(); has {
		f = view(value)
	}
	if d.Err() != nil {
		f.State, f.Notes = ui.Failed, append(f.Notes, link.Sentence(d.Err()))
		if _, has := d.Value(); !has {
			f.Value = "Could not be read"
		}
	}
	f.Label = label
	return f
}

// place says in words which server the window uses.
func place(here link.Server) string {
	switch {
	case here.Remote():
		return here.Reach.Server
	case here.Reach.Server != "":
		return "The icebath server of this computer, at " + here.Reach.Server
	}
	return "An icebath server inside this program"
}

// computer describes the machine the server runs on, leaving out what was not measured.
func computer(m *machinev1.FactsResponse) ui.Fact {
	of := m.GetMachine()
	system := strings.TrimSpace(map[string]string{"linux": "Linux", "darwin": "macOS", "windows": "Windows"}[of.GetOsFamily()] + " " + of.GetOsRelease())
	var parts []string
	for _, part := range []string{of.GetNativeArch(), of.GetCpuModel()} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if of.RamGb != nil {
		parts = append(parts, strconv.FormatInt(of.GetRamGb(), 10)+" GB of memory")
	}
	if of.GetContainer() {
		parts = append(parts, "in a container")
	}
	if of.GetWsl() {
		parts = append(parts, "in WSL")
	}
	f := ui.Fact{Value: cmp.Or(system, "The server does not say")}
	if len(parts) > 0 {
		f.Notes = []string{strings.Join(parts, ", ")}
	}
	return f
}
