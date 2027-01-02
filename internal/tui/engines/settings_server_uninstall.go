package engines

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	uninstallv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/proc"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type uninstallSnapshot struct {
	Rev     uint64
	Plan    *uninstallv1.PlanResponse
	Err     string
	Running bool
	Step    string
	Done    []*uninstallv1.Done
	Account *uninstallv1.Account
}

// UninstallDialogProps configures the uninstall dialog.
type UninstallDialogProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// UninstallDialog shows UninstallService.Plan for the chosen scope and runs it after a typed confirmation.
var UninstallDialog = component.New(func(c *state.Ctx, p UninstallDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(uninstallSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	profRef := state.UseRef(c, []string(nil))
	snap := state.Use(c, storeRef.Current)
	mode, setMode := state.UseState(c, "program")
	everyProfile, setEveryProfile := state.UseState(c, true)
	picked, setPicked := state.UseState[[]string](c, nil)
	typed, setTyped := state.UseState(c, "")
	confirming, setConfirming := state.UseState(c, false)

	update := func(fn func(*uninstallSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	scope := func() *uninstallv1.Scope {
		s := &uninstallv1.Scope{Mode: mode}
		if mode != "program" {
			s.EveryProfile = everyProfile
			if !everyProfile {
				s.Profiles = picked
			}
		}
		return s
	}
	// A password connection on the server's computer names this process so the uninstall leaves it running.
	caller := func() (int64, int64) {
		if shell.Local || shell.ServerAddress == "" || !icebath.SameComputer(shell.ServerAddress) {
			return 0, 0
		}
		start, ok := proc.StartTime(os.Getpid())
		if !ok {
			return 0, 0
		}
		return int64(os.Getpid()), start
	}

	noProfile := mode != "program" && !everyProfile && len(picked) == 0
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		setTyped("")
		if svcs == nil || svcs.Uninstall == nil || noProfile {
			return nil
		}
		pid, start := caller()
		req := &uninstallv1.PlanRequest{Scope: scope(), Pid: pid, Start: start}
		update(func(s *uninstallSnapshot) { s.Plan, s.Err = nil, "" })
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Uninstall.Plan(bg, req)
			if errors.Is(bg.Err(), context.Canceled) {
				return
			}
			update(func(s *uninstallSnapshot) {
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Plan = resp
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, mode, everyProfile, strings.Join(picked, "\n")))

	// Keep the profile names on screen while another plan loads.
	plan := snap.Plan
	if names := plan.GetProfiles(); len(names) > 0 {
		profRef.Current = names
	}
	run := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Uninstall == nil || plan == nil {
			return
		}
		claimed := false
		update(func(s *uninstallSnapshot) {
			if !s.Running {
				claimed = true
				s.Running, s.Err, s.Step, s.Done = true, "", "Starting uninstall...", nil
			}
		})
		if !claimed {
			return
		}
		pid, start := caller()
		req := &uninstallv1.RunRequest{Scope: scope(), Confirm: strings.TrimSpace(typed), Pid: pid, Start: start, RequestId: rand.Text()}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Minute)
			defer cancel()
			fail := func(err error) {
				update(func(s *uninstallSnapshot) { s.Running, s.Err = false, rt.DescribeError(err).Message })
			}
			stream, err := svcs.Uninstall.Run(bg, req)
			if err != nil {
				fail(err)
				return
			}
			defer stream.Close()
			for {
				ev, err := stream.Receive()
				if errors.Is(err, io.EOF) {
					update(func(s *uninstallSnapshot) { s.Running = false })
					return
				}
				if err != nil {
					if storeRef.Current.Get().Account == nil {
						fail(err)
					}
					return
				}
				update(func(s *uninstallSnapshot) {
					switch {
					case ev.GetAccount() != nil:
						s.Account, s.Done, s.Running = ev.GetAccount(), ev.GetAccount().GetDone(), false
					case ev.GetDone() != nil:
						s.Done = append(slices.Clone(s.Done), ev.GetDone())
					case ev.GetStep() != "":
						s.Step = ev.GetStep()
					}
				})
			}
		}()
	}

	var body []element.Node
	if snap.Err != "" {
		body = append(body, kit.StatusRow(t.Danger, t.Danger, snap.Err))
	}
	started := snap.Running || snap.Account != nil || len(snap.Done) > 0
	goes := 0
	if started {
		if snap.Running {
			body = append(body, kit.LoadingRow(t, snap.Step))
		}
		if a := snap.Account; a != nil {
			failed := 0
			for _, d := range a.GetDone() {
				if d.GetOutcome() == "failed" {
					failed++
				}
			}
			if failed > 0 {
				body = append(body, kit.StatusRow(t.Danger, t.Danger, fmt.Sprintf("Uninstall finished with %d failed", failed)))
			} else {
				body = append(body, kit.StatusRow(t.Success, t.FG, "Uninstall finished"))
			}
			for _, n := range a.GetNotes() {
				body = append(body, kit.StatusRow(t.Primary, t.FG, n))
			}
			if a.GetLater() != "" {
				body = append(body, kit.StatusRow(t.Warning, t.FG, "Locked files are removed after icebath exits. Log: "+a.GetLater()))
			}
			if a.GetEnds() {
				body = append(body, kit.StatusRow(t.Warning, t.FG, "The server is shutting down."))
			}
			if a.GetHere() {
				body = append(body, kit.StatusRow(t.Warning, t.FG, "This client will exit when the server stops."))
			}
		}
		var lines []element.Node
		for _, d := range snap.Done {
			dot := t.Success
			switch d.GetOutcome() {
			case "failed":
				dot = t.Danger
			case "later":
				dot = t.Warning
			case "kept":
				dot = t.FGDisabled
			}
			desc := d.GetWhere()
			if d.GetWhy() != "" {
				if desc != "" {
					desc += "\n" + d.GetWhy()
				} else {
					desc = d.GetWhy()
				}
			}
			lines = append(lines, kit.DotListRow(t, dot, d.GetTitle(), d.GetOutcome(), desc))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, lines...))
	} else {
		if mode != "program" && len(profRef.Current) > 1 {
			boxes := []element.Node{component.Checkbox(component.ToggleProps{Field: component.Field[bool]{
				Props: component.Props{ID: "uninstall-every", Label: "All profiles"},
				Value: state.Bind(everyProfile, setEveryProfile),
			}})}
			if !everyProfile {
				for _, prof := range profRef.Current {
					name := prof
					boxes = append(boxes, component.Checkbox(component.ToggleProps{Field: component.Field[bool]{
						Props: component.Props{ID: "uninstall-prof-" + name, Label: name},
						Value: state.Bind(slices.Contains(picked, name), func(on bool) {
							next := slices.DeleteFunc(slices.Clone(picked), func(n string) bool { return n == name })
							if on {
								next = append(next, name)
							}
							slices.Sort(next)
							setPicked(next)
						}),
					}}))
				}
			}
			body = append(body, component.Row(component.Props{Width: style.Full, Gap: 2, FlexWrap: style.On, FlexShrink: style.Off}, boxes...))
		}

		switch {
		case noProfile:
			body = append(body, component.Text("Choose at least one profile.", style.Style{FG: t.FGSecondary}))
		case plan == nil && snap.Err == "":
			body = append(body, kit.LoadingRow(t, "Loading uninstall plan..."))
		case plan != nil:
			if !plan.GetLocal() {
				body = append(body, kit.StatusRow(t.Warning, t.Warning, "This uninstalls icebath from "+plan.GetConfirm()+", not from this computer."))
			}
			groupCount := 0
			group := func(title string, dot style.Color, match func(*uninstallv1.Item) bool) {
				rows := []element.Node{component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold})}
				for _, it := range plan.GetItems() {
					if !match(it) {
						continue
					}
					desc := it.GetWhere()
					if it.GetKept() != "" {
						desc += "\n" + it.GetKept()
					}
					rows = append(rows, kit.DotListRow(t, dot, it.GetTitle(), it.GetProfile(), strings.TrimSpace(desc)))
				}
				if len(rows) > 1 {
					if groupCount > 0 {
						body = append(body, kit.Hairline(t, 1))
					}
					groupCount++
					body = append(body, component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, rows...))
				}
			}
			for _, it := range plan.GetItems() {
				if it.GetGoes() {
					goes++
				}
			}
			group("Will stop", t.Warning, func(it *uninstallv1.Item) bool { return it.GetGoes() && it.GetRuns() })
			group("Will remove", t.Danger, func(it *uninstallv1.Item) bool { return it.GetGoes() && !it.GetRuns() })
			group("Will keep", t.FGDisabled, func(it *uninstallv1.Item) bool { return !it.GetGoes() })
			if goes == 0 {
				body = append(body, component.Text("Nothing to remove.", style.Style{FG: t.FGSecondary}))
			}
		}
	}

	matches := plan.GetConfirm() != "" && strings.EqualFold(strings.TrimSpace(typed), plan.GetConfirm())
	ask := func() {
		if matches && goes > 0 && !snap.Running {
			setConfirming(true)
		}
	}
	var subHeader element.Node
	if !started {
		subHeader = kit.SegmentedBar("uninstall-mode", []kit.SegmentOption{
			{ID: "uninstall-mode-program", Label: "Program", Value: "program"},
			{ID: "uninstall-mode-data", Label: "Data", Value: "data"},
			{ID: "uninstall-mode-everything", Label: "Program and data", Value: "everything"},
		}, mode, setMode)
	}
	props := kit.ModalDialogProps{
		ID:        "server-uninstall-dialog",
		Title:     "Uninstall icebath",
		Subtitle:  plan.GetComputer(),
		SubHeader: subHeader,
		MaxWidth:  84,
		OnClose: func() {
			if !snap.Running {
				p.OnClose()
			}
		},
	}
	if !started && goes > 0 {
		body = append(body,
			kit.Hairline(t, 1),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Confirmation", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "uninstall-confirm-input", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
							Value: state.Bind(typed, setTyped),
						},
						Placeholder: "Type " + plan.GetConfirm() + " to confirm",
						OnSubmit:    func(string) { ask() },
					},
				}),
			),
		)
		var btn element.Node
		if matches {
			btn = kit.PrimaryBtn("uninstall-run", "Uninstall", style.Danger, ask)
		} else {
			btn = kit.MarkTall(component.Button(component.ButtonProps{
				Props: component.Props{
					ID:         "uninstall-run",
					Label:      "Uninstall",
					Material:   style.Tint,
					Disabled:   true,
					FlexShrink: style.Off,
				},
			}))
		}
		props.Actions = []element.Node{
			kit.SecondaryBtn("uninstall-close", "Cancel", style.ToneAuto, p.OnClose),
			btn,
		}
	} else if !snap.Running {
		props.Actions = []element.Node{kit.SecondaryBtn("uninstall-close", "Close", style.ToneAuto, p.OnClose)}
	}
	nodes := []element.Node{kit.ModalDialog(t, props, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))}
	if confirming {
		msg := "This permanently removes the icebath program from " + plan.GetConfirm() + "."
		switch mode {
		case "data":
			msg = "This permanently deletes profile data on " + plan.GetConfirm() + "."
		case "everything":
			msg = "This permanently removes the icebath program and profile data from " + plan.GetConfirm() + "."
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "uninstall-confirm",
			Title:        "Uninstall icebath?",
			Message:      msg,
			Detail:       fmt.Sprintf("%s will be stopped or removed.", kit.Plural(goes, "item", "items")),
			ConfirmLabel: "Uninstall",
			OnCancel:     func() { setConfirming(false) },
			OnConfirm: func() {
				setConfirming(false)
				run()
			},
		}))
	}
	return component.Col(component.Props{}, nodes...)
})
