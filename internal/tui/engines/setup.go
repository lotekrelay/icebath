package engines

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type setupSnapshot struct {
	Rev      uint64
	Loaded   bool
	Plan     *setupv1.PlanResponse
	Blanks   []*setupv1.Blanked
	ShowPrev bool
	BusyStep string
	Err      string
}

// SetupPanelProps configures the guided first-run setup panel backed by SetupService.
type SetupPanelProps struct {
	Runtime    *rt.Runtime
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// SetupPanel renders SetupService.Plan steps with Mark (Skip/Unskip), Prove, PreviewBlank/ApplyBlank, and Skip controls.
var SetupPanel = component.New(func(c *state.Ctx, p SetupPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(setupSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)

	update := func(fn func(*setupSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Setup == nil {
			update(func(s *setupSnapshot) { s.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			plan, err := svcs.Setup.Plan(bg, &setupv1.PlanRequest{})
			update(func(s *setupSnapshot) {
				s.Loaded = true
				s.BusyStep = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				} else {
					s.Err = ""
					s.Plan = plan
				}
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	svcs := p.Runtime.Services()

	var headerActions []element.Node
	if svcs != nil && svcs.Setup != nil {
		headerActions = append(headerActions,
			kit.SecondaryBtn("setup-blank", "Preview blank", style.ToneAuto, func() {
				update(func(s *setupSnapshot) { s.BusyStep = "blank" })
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Setup.PreviewBlank(bg, &setupv1.PreviewBlankRequest{})
					update(func(s *setupSnapshot) {
						s.BusyStep = ""
						if err != nil {
							s.Err = rt.DescribeError(err).Message
						} else {
							s.Err = ""
							s.Blanks = append([]*setupv1.Blanked(nil), resp.GetBlanks()...)
							s.ShowPrev = true
						}
					})
				}()
			}),
			kit.SecondaryBtn("setup-skip", "Skip setup", style.ToneAuto, func() {
				update(func(s *setupSnapshot) { s.BusyStep = "skip-all" })
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					_, err := svcs.Setup.Skip(bg, &setupv1.SkipRequest{})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Setup skipped")
					}
					reload()
				}()
			}),
		)
	}

	nodes := []element.Node{
		kit.SectionHead(t, "Setup", "Guided first-run configuration", headerActions...),
	}

	if snap.Err != "" {
		nodes = append(nodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if snap.ShowPrev {
		var blankRows []element.Node
		willTurnOff := 0
		for _, b := range snap.Blanks {
			if b == nil {
				continue
			}
			dotCol := t.Warning
			if b.GetAlready() {
				dotCol = t.FGDisabled
			} else {
				willTurnOff++
			}
			title := b.GetTitle()
			if title == "" {
				title = b.GetKey()
			}
			blankRows = append(blankRows, kit.DotListRow(t, dotCol, title, "", b.GetSaid()))
		}
		if len(blankRows) == 0 {
			blankRows = append(blankRows, component.Text("No optional features to turn off.", style.Style{FG: t.FGSecondary}))
		}
		var prevActions []element.Node
		prevActions = append(prevActions, kit.SecondaryBtn("setup-dismiss-blank", "Dismiss", style.ToneAuto, func() {
			update(func(s *setupSnapshot) { s.ShowPrev = false })
		}))
		if willTurnOff > 0 && svcs != nil && svcs.Setup != nil {
			prevActions = append(prevActions, kit.PrimaryBtn("setup-apply-blank", "Apply blank defaults", style.Primary, func() {
				update(func(s *setupSnapshot) { s.BusyStep = "apply-blank" })
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Setup.ApplyBlank(bg, &setupv1.ApplyBlankRequest{})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else {
						update(func(s *setupSnapshot) { s.ShowPrev = false; s.Blanks = nil })
						if p.OnNotice != nil {
							msg := strings.TrimSpace(resp.GetSaid())
							if msg == "" {
								msg = "Applied blank defaults"
							}
							p.OnNotice(msg)
						}
					}
					reload()
				}()
			}))
		}
		sub := fmt.Sprintf("%d features to disable", willTurnOff)
		if willTurnOff == 0 {
			sub = "Already in blank state"
		}
		if card := kit.GroupCard(t, "Blank defaults preview", sub,
			component.Row(component.Props{Gap: 1, AlignItems: style.Center}, prevActions...),
			blankRows...,
		); card != nil {
			nodes = append(nodes, card)
		}
	}

	if snap.Plan == nil || len(snap.Plan.GetSteps()) == 0 {
		if !snap.Loaded {
			nodes = append(nodes, kit.LoadingRow(t, "Loading setup plan..."))
		} else {
			nodes = append(nodes, kit.GroupCard(t, "", "", nil,
				kit.StatusRow(t.Success, t.Success, "Profile setup is ready."),
			))
		}
		return component.Col(component.Props{Width: style.Full, Gap: 1}, nodes...)
	}

	routeForStep := func(step *setupv1.Step) (nav.Route, bool) {
		if key := strings.TrimSpace(step.GetSetting()); key != "" {
			return nav.Route{View: nav.ViewSettings, Section: "config", Target: key}, true
		}
		if area := strings.TrimSpace(step.GetArea()); area != "" {
			r := nav.ResolveOpenView(area, "")
			if r.View == nav.ViewSettings && r.Section == "config" && !strings.EqualFold(area, "settings") {
				return nav.Route{View: nav.ViewSettings, Section: area, Target: area}, true
			}
			return r, true
		}
		if sl := strings.TrimSpace(strings.TrimPrefix(step.GetSlash(), "/")); sl != "" {
			head := strings.Fields(sl)[0]
			return nav.ResolveOpenView(head, ""), true
		}
		return nav.Route{}, false
	}

	var stepRows []element.Node
	for _, st := range snap.Plan.GetSteps() {
		step := st
		if step == nil || step.GetState() == setupv1.StepState_STEP_STATE_HIDDEN {
			continue
		}
		dot := t.FGSecondary
		switch step.GetState() {
		case setupv1.StepState_STEP_STATE_DONE, setupv1.StepState_STEP_STATE_GONE:
			dot = t.Success
		case setupv1.StepState_STEP_STATE_SKIPPED:
			dot = t.FGSecondary
		default:
			if step.GetNeeded() {
				dot = t.Warning
			}
		}

		isBusy := snap.BusyStep == step.GetId()
		var right []element.Node
		if dest, ok := routeForStep(step); ok && p.OnNavigate != nil {
			right = append(right, kit.SecondaryBtn("setup-open-"+step.GetId(), "Configure", style.ToneAuto, func() {
				p.OnNavigate(dest)
			}))
		}
		if step.GetProves() && svcs != nil && svcs.Setup != nil {
			id := step.GetId()
			verifyLbl := "Verify"
			if isBusy {
				verifyLbl = "Verifying..."
			}
			right = append(right, kit.PrimaryBtn("setup-prove-"+id, verifyLbl, style.Primary, func() {
				if snap.BusyStep != "" {
					return
				}
				update(func(s *setupSnapshot) { s.BusyStep = id })
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					resp, err := svcs.Setup.Prove(bg, &setupv1.ProveRequest{Step: id})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice(fmt.Sprintf("%s: %s", step.GetTitle(), resp.GetSaid()))
					}
					reload()
				}()
			}))
		}
		if svcs != nil && svcs.Setup != nil {
			id := step.GetId()
			switch step.GetState() {
			case setupv1.StepState_STEP_STATE_SKIPPED:
				right = append(right, kit.SecondaryBtn("setup-unskip-"+id, "Restore", style.ToneAuto, func() {
					if snap.BusyStep != "" {
						return
					}
					update(func(s *setupSnapshot) { s.BusyStep = id })
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						_, err := svcs.Setup.Mark(bg, &setupv1.MarkRequest{About: id, Action: setupv1.MarkAction_MARK_ACTION_UNSKIP})
						if err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						reload()
					}()
				}))
			case setupv1.StepState_STEP_STATE_DUE, setupv1.StepState_STEP_STATE_UNSPECIFIED:
				right = append(right, kit.SecondaryBtn("setup-skip-"+id, "Skip", style.ToneAuto, func() {
					if snap.BusyStep != "" {
						return
					}
					update(func(s *setupSnapshot) { s.BusyStep = id })
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						_, err := svcs.Setup.Mark(bg, &setupv1.MarkRequest{About: id, Action: setupv1.MarkAction_MARK_ACTION_SKIP})
						if err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						reload()
					}()
				}))
			}
		}

		desc := strings.TrimSpace(step.GetAbout())
		if found := strings.TrimSpace(step.GetFound().GetSaid()); found != "" && found != desc {
			if desc != "" {
				desc += " · " + found
			} else {
				desc = found
			}
		}
		stepRows = append(stepRows, kit.DotListRow(t, dot, step.GetTitle(), "", desc, right...))
	}
	if len(stepRows) == 0 {
		nodes = append(nodes, kit.GroupCard(t, "", "", nil,
			kit.StatusRow(t.Success, t.Success, "All setup steps complete."),
		))
	} else if card := kit.GroupCard(t, "Checklist", "", nil, stepRows...); card != nil {
		nodes = append(nodes, card)
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1}, nodes...)
})
