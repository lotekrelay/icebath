package engines

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type stopState struct {
	Rev       uint64
	Loaded    bool
	Busy      bool
	Err       string
	Status    *pausev1.GetResponse
	Interrupt *configv1.Setting
}

// StopDialogProps configures the emergency stop dialog.
type StopDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
}

// StopDialog pauses everything or the active profile, shows what is held while paused, and resumes.
var StopDialog = component.New(func(c *state.Ctx, p StopDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(stopState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	openedFor := state.UseRef(c, shell.Profile)

	scope, setScope := state.UseState(c, "all")
	reason, setReason := state.UseState(c, "")

	update := func(fn func(*stopState)) {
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
	closeDialog := func() {
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	profile := openedFor.Current
	moved := shell.Profile != profile

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		svcs := p.Runtime.Services()
		if cli == nil {
			update(func(s *stopState) { s.Loaded = true })
			return nil
		}
		pf := cli.FollowPause(p.Runtime.Ctx(), &pausev1.GetRequest{Profile: profile}, func(resp *pausev1.GetResponse) {
			update(func(s *stopState) {
				s.Loaded = true
				s.Status = resp
			})
		}, icebath.FollowOptions{})
		if svcs != nil && svcs.Config != nil {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
				defer cancel()
				if resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: "pause.interrupt", Profile: profile}); err == nil {
					update(func(s *stopState) { s.Interrupt = resp.GetSetting() })
				}
			}()
		}
		return func() { pf.Stop() }
	}, state.On(p.Runtime, profile))

	// The stop belongs to the profile it was opened for.
	state.UseEffect(c, func() state.Cleanup {
		if moved {
			if snap.Busy || strings.TrimSpace(reason) != "" {
				notice("Profile changed to " + shell.Profile + " — emergency stop canceled")
			}
			closeDialog()
		}
		return nil
	}, state.On(moved))
	if moved {
		return nil
	}

	svcs := p.Runtime.Services()

	pauseNow := func() {
		if svcs == nil || svcs.Pause == nil || snap.Busy {
			return
		}
		everything := scope != "profile"
		why := strings.TrimSpace(reason)
		update(func(s *stopState) { s.Busy, s.Err = true, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			_, err := svcs.Pause.Pause(bg, &pausev1.PauseRequest{Profile: profile, Everything: everything, Reason: why, RequestId: rand.Text()})
			update(func(s *stopState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
			})
			if err != nil {
				return
			}
			setReason("")
			if everything {
				notice("Paused everything")
			} else {
				notice("Paused profile " + profile)
			}
		}()
	}

	resume := func(stop *pausev1.Stop) {
		if svcs == nil || svcs.Pause == nil || snap.Busy {
			return
		}
		target := stop.GetProfile()
		update(func(s *stopState) { s.Busy, s.Err = true, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			_, err := svcs.Pause.Unpause(bg, &pausev1.UnpauseRequest{Profile: target, OnlyProfile: target != "", Everything: target == "", RequestId: rand.Text()})
			update(func(s *stopState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
			})
			if err != nil {
				return
			}
			scopeLbl := strings.TrimSpace(stop.GetScope())
			if scopeLbl == "" {
				scopeLbl = "everything"
			}
			notice("Resumed " + scopeLbl)
		}()
	}

	stopRows := func(stops []*pausev1.Stop) []element.Node {
		rows := make([]element.Node, 0, len(stops))
		for i, s := range stops {
			stop := s
			meta := ""
			if at := stop.GetAt(); at != nil {
				if since := time.Since(at.AsTime()); since < time.Minute {
					meta = "just now"
				} else if ago := kit.FormatDurationShort(since); ago != "" {
					meta = ago + " ago"
				}
			}
			desc := strings.TrimSpace(stop.GetReason())
			if by := strings.TrimSpace(stop.GetBy()); by != "" {
				if desc != "" {
					desc += " · "
				}
				desc += "by " + by
			}
			rows = append(rows, kit.DotListRow(t, t.Warning, stop.GetScope(), meta, desc,
				kit.SecondaryBtn(fmt.Sprintf("stop-resume-%d", i), "Resume", style.Primary, func() { resume(stop) }),
			))
		}
		return rows
	}

	var stops []*pausev1.Stop
	var holding *pausev1.Stop
	if snap.Status != nil {
		stops = snap.Status.GetStops()
		holding = snap.Status.GetHolding()
	}

	var subHeader element.Node
	var body []element.Node
	var actions []element.Node

	switch {
	case !snap.Loaded:
		body = append(body, kit.LoadingRow(t, "Checking pause state..."))
		actions = append(actions, kit.SecondaryBtn("stop-cancel", "Cancel", style.ToneAuto, closeDialog))

	case holding != nil:
		if card := kit.GroupCard(t, "Paused", "", nil, stopRows(stops)...); card != nil {
			body = append(body, card)
		}
		// Holds with queued items get a row; the rest are named on one line.
		var holdRows []element.Node
		var idle []string
		for _, h := range snap.Status.GetHolds() {
			if n := h.GetWaiting(); n > 0 {
				holdRows = append(holdRows, kit.ListRow(t, h.GetTitle(), fmt.Sprintf("%d waiting", n), h.GetResume()))
			} else if h.GetTitle() != "" {
				idle = append(idle, h.GetTitle())
			}
		}
		if len(holdRows) > 0 {
			if card := kit.GroupCard(t, "Waiting", "", nil, holdRows...); card != nil {
				body = append(body, card)
			}
		}
		if len(idle) > 0 {
			if len(body) > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			body = append(body, component.Text("Paused: "+strings.Join(idle, ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		actions = append(actions, kit.SecondaryBtn("stop-leave", "Close", style.ToneAuto, closeDialog))

	default:
		opts := []kit.SegmentOption{
			{ID: "stop-scope-all", Label: "Everything", Value: "all"},
			{ID: "stop-scope-profile", Label: "Profile " + profile, Value: "profile"},
		}
		subHeader = kit.SegmentedBar("stop-scope", opts, scope, setScope)
		body = append(body,
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Reason (optional)", style.Style{FG: t.FGSecondary}),
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:            "stop-reason",
					Value:         state.Bind(reason, setReason),
					Placeholder:   "Shown to anyone who sends a request while paused",
					MinRows:       1,
					MaxRows:       4,
					SubmitOnEnter: true,
					AutoFocus:     true,
					Disabled:      snap.Busy,
					InModal:       true,
					OnSubmit:      func(string) { pauseNow() },
				}),
			),
		)
		if st := snap.Interrupt; st != nil && st.GetTitle() != "" {
			line := st.GetTitle()
			if shown := strings.TrimSpace(st.GetShown()); shown != "" {
				line += ": " + shown
			}
			body = append(body, component.Text(line, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if len(stops) > 0 {
			if card := kit.GroupCard(t, "Active pauses", "", nil, stopRows(stops)...); card != nil {
				body = append(body, card)
			}
		}
		actions = append(actions,
			kit.SecondaryBtn("stop-cancel", "Cancel", style.ToneAuto, closeDialog),
			kit.PrimaryBtn("stop-pause", "Pause now", style.Danger, pauseNow),
		)
	}

	if snap.Busy {
		body = append(body, kit.LoadingRow(t, "Working..."))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "stop-dialog",
		Title:     "Emergency stop",
		SubHeader: subHeader,
		MaxWidth:  68,
		OnClose:   closeDialog,
		Actions:   actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
