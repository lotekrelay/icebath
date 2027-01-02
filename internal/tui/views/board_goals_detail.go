package views

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type goalDetail struct {
	Rev     uint64
	Loaded  bool
	Busy    bool
	Err     string
	Control *agentv1.SessionControl
}

type goalConfirm struct {
	Title   string
	Message string
	Detail  string
	Label   string
	Run     func()
}

// goalDialogProps configures the goal detail dialog.
type goalDialogProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	Goal       *agentv1.Goal
	ListRev    uint64
	OnChange   func()
	OnReplace  func(*agentv1.Goal)
	OnNavigate func(nav.Route)
	OnClose    func()
	OnNotice   func(string)
}

// goalDialog shows one session's goal with its contract, subgoals, gates, wait barrier, and automations.
var goalDialog = component.New(func(c *state.Ctx, p goalDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(goalDetail{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	opCancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)

	cancelOp := func() {
		if opCancelRef.Current != nil {
			opCancelRef.Current()
			opCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelOp() }
	}, state.OnMount)
	closeDialog := func() {
		cancelOp()
		p.OnClose()
	}

	subgoalVal, setSubgoalVal := state.UseState(c, "")
	gateVal, setGateVal := state.UseState(c, "")
	freezeVal, setFreezeVal := state.UseState(c, "")
	confirm, setConfirm := state.UseState[*goalConfirm](c, nil)

	sid := p.Goal.GetSessionId()
	svcs := p.Runtime.Services()

	update := func(fn func(*goalDetail)) {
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
		if svcs == nil || svcs.Agent == nil {
			update(func(d *goalDetail) { d.Loaded = true })
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Agent.Controls(bg, &agentv1.ControlsRequest{SessionId: sid})
			if bg.Err() == context.Canceled {
				return
			}
			update(func(d *goalDetail) {
				d.Loaded = true
				d.Err = ""
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Control = resp.GetControl()
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, sid, p.ListRev))

	// run applies one change and reloads the list, which reloads this dialog. A non-empty string is shown as a notice.
	run := func(call func(context.Context) (string, error), done func()) {
		if svcs == nil || svcs.Agent == nil || snap.Busy {
			return
		}
		update(func(d *goalDetail) { d.Busy = true })
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		opCancelRef.Current = cancel
		go func() {
			defer cancel()
			said, err := call(bg)
			if bg.Err() == context.Canceled {
				return
			}
			update(func(d *goalDetail) { d.Busy = false })
			if err != nil {
				notice(rt.DescribeError(err).Message)
			} else {
				notice(said)
				if done != nil {
					done()
				}
			}
			p.OnChange()
		}()
	}

	goal := p.Goal
	if g := snap.Control.GetGoal(); g != nil {
		goal = g
	}
	held := goalHeld(p.Goal) && goalHeld(goal)
	canClear := held || goal.GetStatus() == "done"

	// Items are removed by position, so check that the position still holds the same item.
	checkItem := func(ctx context.Context, i int, want string, items func(*agentv1.Goal) []string) error {
		resp, err := svcs.Agent.Controls(ctx, &agentv1.ControlsRequest{SessionId: sid})
		if err != nil {
			return err
		}
		if now := items(resp.GetControl().GetGoal()); i >= len(now) || now[i] != want {
			return errors.New("The goal changed. Check the list and try again.")
		}
		return nil
	}

	field := func(id, placeholder, val string, set func(string), submit func()) element.Node {
		return component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: id, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, Disabled: snap.Busy},
					Value: state.Bind(val, set),
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { submit() },
			},
		})
	}

	var body []element.Node
	section := func(title, sub string, clearBtn element.Node, rows []element.Node) {
		if len(rows) == 0 {
			return
		}
		var acts []element.Node
		if clearBtn != nil {
			acts = append(acts, clearBtn)
		}
		body = append(body, kit.Hairline(t, 1), kit.SectionHead(t, title, sub, acts...),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))
	}
	body = append(body, component.Text(goal.GetText(), style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord}))
	status := []element.Node{kit.StatusRow(goalDot(t, goal), t.FGSecondary, goalMeta(goal))}
	line := func(s string) {
		status = append(status, component.Text(s, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
	}
	if w := goal.GetWaiting(); w != "" {
		line("Waiting on " + strings.TrimPrefix(w, ", "))
	}
	if wb := snap.Control.GetWait(); wb != nil {
		var wbParts []string
		switch wb.GetType() {
		case "until":
			if wb.GetUntil() != nil {
				wbParts = append(wbParts, "until "+boardFormatTimestamp(wb.GetUntil()))
			}
		case "process":
			if wb.GetTarget() != "" {
				wbParts = append(wbParts, "process "+wb.GetTarget())
			}
		default:
			if wb.GetType() != "" {
				wbParts = append(wbParts, wb.GetType())
			}
		}
		if wb.GetReason() != "" {
			wbParts = append(wbParts, wb.GetReason())
		}
		if len(wbParts) > 0 {
			line("Wait condition: " + strings.Join(wbParts, " · "))
		}
	}
	if r := goal.GetPausedReason(); r != "" {
		line("Paused: " + r)
	}
	if r := strings.TrimSpace(goal.GetLastReason()); r != "" {
		if v := goal.GetLastVerdict(); v != "" {
			r = v + " · " + r
		}
		line("Last check: " + r)
	}
	var timeParts []string
	if ts := boardFormatTimestamp(goal.GetCreated()); ts != "" {
		timeParts = append(timeParts, "Created "+ts)
	}
	if ts := boardFormatTimestamp(goal.GetUpdated()); ts != "" {
		timeParts = append(timeParts, "Updated "+ts)
	}
	if len(timeParts) > 0 {
		line(strings.Join(timeParts, " · "))
	}
	body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, status...))

	var terms []element.Node
	for _, term := range goal.GetContract() {
		terms = append(terms, kit.ListRow(t, term.GetTitle(), "", term.GetText()))
	}
	section("Acceptance criteria", "", nil, terms)

	// Subgoals
	var subgoalItems []element.Node
	for i, s := range goal.GetSubgoals() {
		text := s
		var right []element.Node
		if held {
			right = append(right, kit.SecondaryBtn(fmt.Sprintf("goal-subgoal-rm-%d", i), "Remove", style.Danger, func() {
				setConfirm(&goalConfirm{Title: "Remove this subgoal?", Message: text, Label: "Remove", Run: func() {
					run(func(ctx context.Context) (string, error) {
						if err := checkItem(ctx, i, text, (*agentv1.Goal).GetSubgoals); err != nil {
							return "", err
						}
						_, err := svcs.Agent.RemoveSubgoal(ctx, &agentv1.RemoveSubgoalRequest{SessionId: sid, Index: int32(i + 1), RequestId: rand.Text()})
						return "", err
					}, nil)
				}})
			}))
		}
		subgoalItems = append(subgoalItems, kit.ListRow(t, text, "", "", right...))
	}
	subgoalRows := boardSeparateWithHairlines(t, 1, subgoalItems)
	if held {
		add := func() {
			txt := strings.TrimSpace(subgoalVal)
			if txt == "" {
				return
			}
			run(func(ctx context.Context) (string, error) {
				_, err := svcs.Agent.AddSubgoal(ctx, &agentv1.AddSubgoalRequest{SessionId: sid, Text: txt, RequestId: rand.Text()})
				return "", err
			}, func() { setSubgoalVal("") })
		}
		if len(subgoalRows) > 0 {
			subgoalRows = append(subgoalRows, kit.Hairline(t, 1))
		}
		subgoalRows = append(subgoalRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				boardAutoTextArea("goal-subgoal-input", subgoalVal, setSubgoalVal, "New subgoal...", 1, 4, false, snap.Busy, true, true, add),
			),
			kit.SecondaryBtn("goal-subgoal-add", "Add", style.Primary, add),
		))
	}
	var clearSubgoals element.Node
	if n := len(goal.GetSubgoals()); held && n > 1 {
		clearSubgoals = kit.SecondaryBtn("goal-subgoals-clear", "Clear all", style.Danger, func() {
			setConfirm(&goalConfirm{Title: "Clear all subgoals?", Message: fmt.Sprintf("This removes %s from the goal.", countOf(n, "subgoal")), Label: "Clear all", Run: func() {
				run(func(ctx context.Context) (string, error) {
					_, err := svcs.Agent.ClearSubgoals(ctx, &agentv1.ClearSubgoalsRequest{SessionId: sid})
					return "", err
				}, nil)
			}})
		})
	}
	section("Subgoals", "", clearSubgoals, subgoalRows)

	// Gates
	gateCommands := func(g *agentv1.Goal) []string {
		var out []string
		for _, gate := range g.GetGates() {
			out = append(out, gate.GetCommand())
		}
		return out
	}
	var gateItems []element.Node
	for i, g := range goal.GetGates() {
		gate := g
		dot, meta := t.FGDisabled, "not run"
		if gate.ExitCode != nil {
			if gate.GetExitCode() == 0 {
				dot, meta = t.Success, "passing"
			} else {
				dot, meta = t.Danger, fmt.Sprintf("exit %d · attempt %d of %d", gate.GetExitCode(), gate.GetAttempts(), gate.GetMaxRetries())
			}
		}
		desc := ""
		if len(gate.GetFrozen()) > 0 {
			desc = "Protected (read-only): " + strings.Join(gate.GetFrozen(), ", ")
		}
		var right []element.Node
		if held {
			right = append(right, kit.SecondaryBtn(fmt.Sprintf("goal-gate-rm-%d", i), "Remove", style.Danger, func() {
				setConfirm(&goalConfirm{Title: "Remove this gate?", Message: gate.GetCommand(), Label: "Remove", Run: func() {
					run(func(ctx context.Context) (string, error) {
						if err := checkItem(ctx, i, gate.GetCommand(), gateCommands); err != nil {
							return "", err
						}
						_, err := svcs.Agent.RemoveGate(ctx, &agentv1.RemoveGateRequest{SessionId: sid, Index: int32(i + 1), RequestId: rand.Text()})
						return "", err
					}, nil)
				}})
			}))
		}
		gateItems = append(gateItems, kit.DotListRow(t, dot, gate.GetCommand(), meta, desc, right...))
	}
	gateRows := boardSeparateWithHairlines(t, 1, gateItems)
	if held {
		add := func() {
			cmd := strings.TrimSpace(gateVal)
			if cmd == "" {
				return
			}
			var freeze []string
			for _, f := range strings.Split(freezeVal, ",") {
				if f = strings.TrimSpace(f); f != "" {
					freeze = append(freeze, f)
				}
			}
			run(func(ctx context.Context) (string, error) {
				_, err := svcs.Agent.AddGate(ctx, &agentv1.AddGateRequest{SessionId: sid, Command: cmd, Freeze: freeze, RequestId: rand.Text()})
				return "", err
			}, func() {
				setGateVal("")
				setFreezeVal("")
			})
		}
		if len(gateRows) > 0 {
			gateRows = append(gateRows, kit.Hairline(t, 1))
		}
		gateRows = append(gateRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			field("goal-gate-input", "New command...", gateVal, setGateVal, add),
			field("goal-gate-freeze", "Frozen files: a.go, b.go", freezeVal, setFreezeVal, add),
			kit.SecondaryBtn("goal-gate-add", "Add", style.Primary, add),
		))
	}
	var clearGates element.Node
	if n := len(goal.GetGates()); held && n > 1 {
		clearGates = kit.SecondaryBtn("goal-gates-clear", "Clear all", style.Danger, func() {
			setConfirm(&goalConfirm{Title: "Clear all gates?", Message: fmt.Sprintf("This removes %s from the goal.", countOf(n, "gate")), Label: "Clear all", Run: func() {
				run(func(ctx context.Context) (string, error) {
					_, err := svcs.Agent.ClearGates(ctx, &agentv1.ClearGatesRequest{SessionId: sid})
					return "", err
				}, nil)
			}})
		})
	}
	section("Gates", "Commands that must pass", clearGates, gateRows)

	// Loops and heartbeats of the session, changed through Control with the actions the server allows.
	var autoItems []element.Node
	for _, a := range snap.Control.GetAutomations() {
		auto := a
		dot := t.FGDisabled
		switch auto.GetStatus() {
		case "active":
			dot = t.Primary
		case "paused":
			dot = t.Warning
		}
		var descParts []string
		reason := strings.TrimSuffix(strings.TrimSpace(auto.GetReason()), ".")
		statusVal := strings.TrimSpace(auto.GetStatus())
		reasonCoversStatus := reason != "" && statusVal != "" && strings.HasPrefix(strings.ToLower(reason), strings.ToLower(statusVal))
		if auto.GetRunning() {
			descParts = append(descParts, "running")
		} else if reasonCoversStatus {
			descParts = append(descParts, reason)
		} else if statusVal != "" {
			descParts = append(descParts, statusVal)
		}
		if auto.GetCadence() != "" {
			descParts = append(descParts, auto.GetCadence())
		}
		if auto.GetTimes() > 0 {
			descParts = append(descParts, fmt.Sprintf("%d of %d runs", auto.GetRuns(), auto.GetTimes()))
		} else if auto.GetRuns() > 0 {
			descParts = append(descParts, kit.Plural(int(auto.GetRuns()), "run", "runs"))
		}
		if auto.GetNext() != nil {
			descParts = append(descParts, "next "+taskClock(auto.GetNext()))
		}
		if auto.GetUntil() != "" {
			descParts = append(descParts, "until "+auto.GetUntil())
		}
		if reason != "" && !reasonCoversStatus {
			descParts = append(descParts, reason)
		} else if reason == "" && auto.GetDeferredByGoal() {
			descParts = append(descParts, "paused while goal is active")
		}
		var right []element.Node
		for _, verb := range auto.GetActions() {
			if verb == "" {
				continue
			}
			lbl := strings.ToUpper(verb[:1]) + verb[1:]
			apply := func() {
				run(func(ctx context.Context) (string, error) {
					resp, err := svcs.Agent.Control(ctx, &agentv1.ControlRequest{
						SessionId:        sid,
						Action:           auto.GetKind() + "." + verb,
						ExpectedRevision: snap.Control.GetRevision(),
						RequestId:        rand.Text(),
					})
					if err == nil {
						update(func(d *goalDetail) { d.Control = resp.GetControl() })
					}
					return firstPart(resp.GetSaid()), err
				}, nil)
			}
			tone, click := style.ToneAuto, apply
			if verb == "remove" {
				tone = style.Danger
				click = func() {
					setConfirm(&goalConfirm{Title: "Remove this " + auto.GetKind() + "?", Message: "This deletes it from the session.", Detail: auto.GetPrompt(), Label: "Remove", Run: apply})
				}
			}
			right = append(right, kit.SecondaryBtn("goal-auto-"+auto.GetKind()+"-"+verb, lbl, tone, click))
		}
		autoItems = append(autoItems, kit.DotListRow(t, dot, shortLine(auto.GetPrompt(), 80), auto.GetKind(), strings.Join(descParts, " · "), right...))
	}
	section("Automations", "", nil, boardSeparateWithHairlines(t, 1, autoItems))

	if !snap.Loaded {
		body = append(body, kit.LoadingRow(t, "Loading goal..."))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	var footerLeft element.Node
	if p.OnNavigate != nil && sid != "" {
		footerLeft = kit.SecondaryBtn("goal-dialog-chat", "Open chat", style.ToneAuto, func() {
			p.OnClose()
			boardOpenChat(p.Runtime, p.OnNavigate, sid)
		})
	}

	actions := []element.Node{kit.SecondaryBtn("goal-dialog-done", "Close", style.ToneAuto, closeDialog)}
	if canClear {
		actions = append(actions, kit.SecondaryBtn("goal-clear", "Clear goal", style.Danger, func() {
			setConfirm(&goalConfirm{Title: "Clear this goal?", Message: "The agent stops working toward it, and its subgoals and gates no longer apply.", Label: "Clear goal", Run: func() {
				run(func(ctx context.Context) (string, error) {
					resp, err := svcs.Agent.ClearGoal(ctx, &agentv1.ClearGoalRequest{SessionId: sid})
					return firstPart(resp.GetSaid()), err
				}, p.OnClose)
			}})
		}))
	}
	if held {
		actions = append(actions, kit.SecondaryBtn("goal-replace", "Replace", style.ToneAuto, func() { p.OnReplace(goal) }))
		if goal.GetWaiting() != "" {
			actions = append(actions, kit.SecondaryBtn("goal-wake", "Wake", style.Primary, func() {
				run(func(ctx context.Context) (string, error) {
					resp, err := svcs.Agent.UnwaitGoal(ctx, &agentv1.UnwaitGoalRequest{SessionId: sid, RequestId: rand.Text()})
					return lastPart(resp.GetSaid()), err
				}, nil)
			}))
		}
		if goal.GetStatus() == "paused" {
			actions = append(actions, kit.PrimaryBtn("goal-resume", "Resume", style.Primary, func() {
				run(func(ctx context.Context) (string, error) {
					resp, err := svcs.Agent.ResumeGoal(ctx, &agentv1.ResumeGoalRequest{SessionId: sid, RequestId: rand.Text()})
					// Text after the goal says why the agent could not start; fall back to first paragraph if formatted differently.
					_, why, found := strings.Cut(resp.GetSaid(), goal.GetText())
					if !found || strings.TrimSpace(why) == "" {
						why = firstPart(resp.GetSaid())
					}
					return strings.TrimSpace(why), err
				}, nil)
			}))
		} else {
			actions = append(actions, kit.SecondaryBtn("goal-pause", "Pause", style.Warning, func() {
				run(func(ctx context.Context) (string, error) {
					_, err := svcs.Agent.PauseGoal(ctx, &agentv1.PauseGoalRequest{SessionId: sid})
					return "", err
				}, nil)
			}))
		}
	} else {
		actions = append(actions, kit.SecondaryBtn("goal-replace", "Restart goal", style.Primary, func() { p.OnReplace(p.Goal) }))
	}

	title := goal.GetSessionTitle()
	if title == "" {
		title = sid
	}
	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "goal-dialog",
		Title:      "Goal",
		Subtitle:   title,
		MaxWidth:   84,
		Height:     boardCompactHeight(p.Viewport, 36),
		OnClose:    closeDialog,
		FooterLeft: footerLeft,
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))}
	if confirm != nil {
		cf := confirm
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "goal-confirm",
			Title:        cf.Title,
			Message:      cf.Message,
			Detail:       cf.Detail,
			ConfirmLabel: cf.Label,
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(nil) },
			OnConfirm: func() {
				setConfirm(nil)
				cf.Run()
			},
		}))
	}
	return element.Fragment(nodes...)
})
