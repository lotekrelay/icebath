package updates

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	uninstallv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1/uninstallv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// removal is what an uninstall removes, and the word that confirms it. Profiles stand in it one per line, so two of them compare.
type removal struct {
	mode, profiles string
	every          bool
	word           string
	id             string
}

func (r removal) scope() *uninstallv1.Scope {
	s := &uninstallv1.Scope{Mode: r.mode, EveryProfile: r.every && r.mode != "program"}
	if !s.EveryProfile && r.mode != "program" {
		s.Profiles = strings.Fields(r.profiles)
	}
	return s
}

// caller names this process to a server that a password connection on the same computer reaches, which leaves it running. The server
// ignores a process that did not start at that time, as behind a tunnel to another computer.
func caller(at icebath.Reach) (pid, start int64) {
	address, err := url.Parse(at.Server)
	if err != nil || at.Local {
		return 0, 0
	}
	if host := address.Hostname(); host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return 0, 0
	}
	began, ok := proc.StartTime(os.Getpid())
	if !ok {
		return 0, 0
	}
	return int64(os.Getpid()), began
}

// removed is what an uninstall did so far.
type removed struct {
	step    string
	done    []*uninstallv1.Done
	account *uninstallv1.Account
}

// tally adds an event of an uninstall. Its account ends it.
func tally(_ removal, now removed, event *uninstallv1.Event) (removed, *link.Outcome) {
	switch kind := event.GetKind().(type) {
	case *uninstallv1.Event_Step:
		now.step = safetext.CleanText(kind.Step)
	case *uninstallv1.Event_Done:
		now.done = append(slices.Clip(now.done), kind.Done)
	case *uninstallv1.Event_Account:
		now.step, now.account, now.done = "", kind.Account, kind.Account.GetDone()
		out := closing(kind.Account)
		return now, &out
	}
	return now, nil
}

// closing says how an uninstall ended and what happens next. An item that stayed although it was to go makes it a partial one.
func closing(a *uninstallv1.Account) link.Outcome {
	count := map[string]int{}
	for _, d := range a.GetDone() {
		count[d.GetOutcome()]++
	}
	out := link.Outcome{Said: fmt.Sprintf("The uninstall ended: %d stopped, %d removed, %d kept.", count["stopped"], count["removed"], count["kept"])}
	if count["failed"] > 0 {
		out.Tone, out.Said = link.Warned, fmt.Sprintf("The uninstall ended, and %d of its items could not be removed: %d stopped, %d removed, %d kept.", count["failed"], count["stopped"], count["removed"], count["kept"])
	}
	next := slices.Clone(a.GetNotes())
	if a.GetLater() != "" {
		next = append(next, "What is locked goes once icebath has stopped. The log of that is "+a.GetLater()+".")
	}
	switch {
	case a.GetEnds():
		next = append(next, "The server stops now.")
	case a.GetHere() && a.GetScope().GetMode() != "data":
		next = append(next, "This window still runs icebath. Close it to finish.")
	}
	out.Next = safetext.CleanText(strings.Join(next, "\n"))
	return out
}

// modes are what an uninstall can remove.
var modes = []component.Choice[string]{
	{Item: component.Item{Label: "The program, not the data"}, Value: "program"},
	{Item: component.Item{Label: "The program and the data"}, Value: "everything"},
	{Item: component.Item{Label: "The data, not the program"}, Value: "data"},
}

// uninstall shows what an uninstall would stop, remove and keep, and runs it once the person typed the word the plan names.
var uninstall = component.View(func(c *state.Ctx) element.Node {
	reach := state.Use(c, state.Use(c, link.Current).Server()).Reach
	chosen := state.UseBinding(c, state.Default(removal{mode: "program", every: true}))
	confirming, confirm := state.UseState(c, false)
	now := chosen.Get()
	first := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return first.Current })
	plan := link.Load(c, func(ctx context.Context, conn link.Conn) (*uninstallv1.PlanResponse, error) {
		pid, start := caller(reach)
		return uninstallv1connect.NewUninstallServiceClient(conn).Plan(ctx, &uninstallv1.PlanRequest{Scope: now.scope(), Pid: pid, Start: start})
	}, now, reach)
	run := link.Task(c, link.Job[removal, removed]{Name: "Uninstall", Inline: true, Run: link.Drain(
		func(ctx context.Context, conn link.Conn, r removal) (icebath.Stream[uninstallv1.Event], error) {
			pid, start := caller(reach)
			return uninstallv1connect.NewUninstallServiceClient(conn).Run(ctx, &uninstallv1.RunRequest{Scope: r.scope(), Confirm: r.word, Pid: pid, Start: start, RequestId: r.id})
		}, tally)})

	got, has := plan.Value()
	// The names of the profiles stay while another plan loads.
	names := state.UseRef(c, []string{})
	if has {
		names.Current = got.GetProfiles()
	}
	open := ui.Can("Uninstall", "", func() { confirm(true) })
	open.Label += "..."
	open.Disabled = !has || plan.Err() != nil || run.Pending() || !slices.ContainsFunc(got.GetItems(), (*uninstallv1.Item).GetGoes)

	var profiles element.Node
	if now.mode != "program" && len(names.Current) > 1 {
		boxes := []element.Node{component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: "Every profile"}, Value: chosen.Field(func(r *removal) *bool { return &r.every })}})}
		if !now.every {
			for _, name := range names.Current {
				picked := strings.Fields(now.profiles)
				boxes = append(boxes, component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Key: name, Label: name}, Value: state.Bind(slices.Contains(picked, name), func(on bool) {
					chosen.Update(func(r removal) removal {
						all := slices.DeleteFunc(strings.Fields(r.profiles), func(n string) bool { return n == name })
						if on {
							all = append(all, name)
						}
						slices.Sort(all)
						r.profiles = strings.Join(all, "\n")
						return r
					})
				})}}))
			}
		}
		profiles = component.Row(component.Props{ColumnGap: 2, FlexShrink: style.Off, FlexWrap: style.On}, boxes...)
	}
	var body, dialog element.Node
	switch {
	case run.Pending():
		body = element.Fragment(ui.Status(ui.Working, run.State().step), outcomes(run.State().done))
	case run.State().account != nil:
		body = outcomes(run.State().done)
	default:
		body = ui.Show(plan, planned)
	}
	if confirming && has {
		dialog = confirmation(confirmationProps{plan: got, close: func() { confirm(false) }, run: func(word string) {
			confirm(false)
			now.word, now.id = word, rand.Text()
			run.Run(now)
		}})
	}
	return ui.Page([]element.Node{ui.Quiet("Remove"), element.FragmentWithRef(first, ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: modes},
		Field: component.Field[string]{Props: component.Props{Width: 36, Disabled: run.Pending()}, Value: chosen.Field(func(r *removal) *string { return &r.mode })}})), ui.Button(open, false)},
		profiles, ui.Outcome(run), component.ScrollView(component.ScrollViewProps{Label: "What the uninstall does", Style: ui.Fill}, component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, body)), dialog)
})

// planned lists what an uninstall stops, removes and keeps.
func planned(p *uninstallv1.PlanResponse) element.Node {
	var stops, goes, stays []ui.Fact
	for _, i := range p.GetItems() {
		f := ui.Fact{Label: i.GetTitle(), Value: safetext.CleanText(i.GetWhere())}
		if i.GetProfile() != "" && i.GetWhere() != i.GetProfile() {
			f.Notes = []string{"Profile " + i.GetProfile()}
		}
		switch {
		case !i.GetGoes():
			f.Notes = noted(i.GetKept())
			stays = append(stays, f)
		case i.GetRuns():
			stops = append(stops, f)
		default:
			goes = append(goes, f)
		}
	}
	var parts []element.Node
	if !p.GetLocal() {
		parts = append(parts, ui.Status(ui.Attention, "This removes icebath from "+where(p)+", not from the computer you sit at."))
	}
	for _, group := range []struct {
		title string
		facts []ui.Fact
	}{{"Stops", stops}, {"Removes", goes}, {"Keeps", stays}} {
		if len(group.facts) > 0 {
			parts = append(parts, component.Col(component.Props{Key: group.title}, ui.Heading(group.title), ui.Sheet(group.facts...)))
		}
	}
	if len(stops)+len(goes) == 0 {
		parts = append(parts, ui.Quiet("There is nothing to remove."))
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

func where(p *uninstallv1.PlanResponse) string {
	if p.GetComputer() == "" {
		return "the server's computer"
	}
	return p.GetComputer()
}

// outcomes lists what an uninstall did, what failed first.
func outcomes(all []*uninstallv1.Done) element.Node {
	marks := map[string]ui.State{"stopped": ui.Good, "removed": ui.Good, "later": ui.Attention, "kept": ui.Off, "failed": ui.Failed}
	facts := make([]ui.Fact, len(all))
	for i, d := range all {
		facts[i] = ui.Fact{Label: d.GetTitle(), Value: strings.TrimSpace(named(d.GetOutcome()) + " " + safetext.CleanText(d.GetWhere())), State: marks[d.GetOutcome()], Notes: noted(d.GetWhy())}
	}
	slices.SortStableFunc(facts, func(a, b ui.Fact) int {
		return map[bool]int{true: 0, false: 1}[a.State == ui.Failed] - map[bool]int{true: 0, false: 1}[b.State == ui.Failed]
	})
	return ui.Sheet(facts...)
}

type confirmationProps struct {
	plan  *uninstallv1.PlanResponse
	run   func(word string)
	close func()
}

// confirmation takes the word the plan names. Enter does nothing until the word is right, and nothing reaches the server before.
var confirmation = component.New(func(c *state.Ctx, p confirmationProps) element.Node {
	typed, set := state.UseState(c, "")
	right := strings.EqualFold(strings.TrimSpace(typed), p.plan.GetConfirm()) && p.plan.GetConfirm() != ""
	start := func() {
		if right {
			p.run(strings.TrimSpace(typed))
		}
	}
	title := "Uninstall icebath from " + where(p.plan) + "?"
	if p.plan.GetScope().GetMode() == "data" {
		title = "Delete icebath's data on " + where(p.plan) + "?"
	}
	var stops, goes, stays int
	for _, i := range p.plan.GetItems() {
		switch {
		case !i.GetGoes():
			stays++
		case i.GetRuns():
			stops++
		default:
			goes++
		}
	}
	text := []string{fmt.Sprintf("Of the things in the plan it stops %d, removes %d and keeps %d.", stops, goes, stays)}
	switch scope := p.plan.GetScope(); {
	case scope.GetMode() == "program":
		text = append(text, "The data of every profile stays, for an icebath installed later.")
	case scope.GetEveryProfile():
		text = append(text, "The chats, memories, settings and sign-ins of every profile are deleted. This cannot be undone.")
	default:
		text = append(text, "The chats, memories, settings and sign-ins of these profiles are deleted: "+strings.Join(scope.GetProfiles(), ", ")+". This cannot be undone.")
	}
	if !p.plan.GetLocal() {
		text = append(text, "This happens on "+where(p.plan)+", not on the computer you sit at.")
	}
	return ui.Dialog(component.DialogProps{Title: title, Width: style.Clamp(40, style.Full-6, 76), Open: state.Bind(true, func(bool) { p.close() })},
		component.Col(component.Props{Gap: 1}, component.Text(strings.Join(text, "\n"), ui.Prose),
			component.Input(component.InputProps{Label: "Type " + p.plan.GetConfirm() + " to go on", AutoFocus: true, Value: state.Bind(typed, set), OnSubmit: func(string) { start() }}),
			component.Row(component.Props{Gap: 1}, ui.Button(ui.Can("Cancel", "", p.close), false),
				component.Button(component.ButtonProps{Label: "Uninstall", Disabled: !right, Material: style.Solid, Tone: style.Danger, OnClick: func(*event.MouseEvent) { start() }}))))
})
