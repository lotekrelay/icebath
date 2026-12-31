package safety

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Stop is the emergency stop: a dialog that pauses icebath, or the profile that is on screen as it opens, and shows what is paused and the way to
// go on. close puts it away. It works for the profile it was opened in alone: once the window works in another profile or on another server it
// closes by itself, says so and pauses nothing.
func Stop(close func()) element.Node { return stop(close) }

var stop = component.New(func(c *state.Ctx, close func()) element.Node {
	l := state.Use(c, link.Current)
	here := state.Use(c, l.Server())
	opened := state.UseRef(c, here).Current
	moved := here.Profile != opened.Profile || here.Reach.Server != opened.Reach.Server
	now, _ := useHalted(c, opened.Profile)
	state.UseEffect(c, func() state.Cleanup {
		if moved {
			l.Tell(link.Notice{ID: "stop-moved", Tone: link.Warned, Title: "The emergency stop closed",
				Body: "It was open for the profile " + opened.Profile + " on " + opened.Name() + ", and this window works in the profile " + here.Profile + " on " + here.Name() + " now. Nothing was paused as it closed. Open it again to pause here."})
			close()
		}
		return nil
	}, state.On(moved))
	if moved {
		return nil
	}
	return stopping(stoppingProps{now: now, profile: opened.Profile, close: close})
})

type stoppingProps struct {
	now     halted
	profile string // The profile on screen as the dialog opened.
	close   func()
}

// halt is a stop to put in force.
type halt struct {
	alone  bool // Stops the profile alone and not everything.
	reason string
}

// lift is a stop to take away: that of a profile, or the one of everything for an empty name.
type lift struct{ profile, scope string }

// stopping is the emergency stop. It opens on the button that pauses, so the key and Enter are enough. Once something is paused it shows
// what the server says is held, and the way to go on, which the keyboard has to be moved to.
var stopping = component.New(func(c *state.Ctx, p stoppingProps) element.Node {
	words := link.Words(c)
	pause := link.Do(c, link.Act[halt]{Name: "Pause", Inline: true, Call: func(ctx context.Context, conn link.Conn, h halt) (link.Outcome, error) {
		done, err := pausev1connect.NewPauseServiceClient(conn).Pause(ctx, &pausev1.PauseRequest{Profile: p.profile, Everything: !h.alone, Reason: strings.TrimSpace(h.reason), RequestId: rand.Text()})
		out := link.Did(done.GetSaid())
		if done.GetAlready() {
			out.Tone = link.Note
		}
		return out, err
	}})
	resume := link.Do(c, link.Act[lift]{Name: "Resume", Done: func(lift, link.Outcome) { p.close() }, Call: func(ctx context.Context, conn link.Conn, l lift) (link.Outcome, error) {
		done, err := pausev1connect.NewPauseServiceClient(conn).Unpause(ctx, &pausev1.UnpauseRequest{Profile: l.profile, OnlyProfile: l.profile != "", Everything: l.profile == "", RequestId: rand.Text()})
		out := link.Did(done.GetSaid())
		if len(done.GetLifted()) == 0 {
			out.Tone = link.Warned
		}
		return out, err
	}})

	var body, unknown element.Node
	if !p.now.known {
		unknown = ui.Status(ui.Failed, joined("It is not known whether icebath is paused.", p.now.why))
	}
	switch {
	case p.now.known && p.now.GetHolding() != nil:
		body = component.Col(component.Props{Key: "held", Gap: 1, MinHeight: style.Zero}, ui.Outcome(pause), ui.Outcome(resume), heldUp(words, p.now.GetResponse),
			component.Row(component.Props{ColumnGap: 1, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off},
				component.Button(component.ButtonProps{Label: "Leave it paused", AutoFocus: true, OnClick: func(*event.MouseEvent) { p.close() }}),
				element.Fragment(resumes(p.now.GetStops(), resume)...)))
	default:
		body = pausing(pausingProps{profile: p.profile, others: p.now.GetStops(), pause: pause, resume: resume}).Key("free")
	}
	return ui.Dialog(component.DialogProps{Title: "Emergency stop", Width: style.Clamp(40, style.Full-4, 80), Open: state.Bind(true, func(bool) { p.close() })},
		component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, unknown, body))
})

// resumes returns a button for each stop. The stop that is lifted is named on it.
func resumes(stops []*pausev1.Stop, resume link.Doing[lift, struct{}]) []element.Node {
	all := make([]element.Node, len(stops))
	for i, stop := range stops {
		to := lift{profile: stop.GetProfile(), scope: stop.GetScope()}
		all[i] = ui.Button(ui.Do("Resume "+stop.GetScope(), "", resume, to), false)
	}
	return all
}

// heldUp shows each stop with who set it, and what waits until it is lifted, in the server's words.
func heldUp(words *lang.Language, now *pausev1.GetResponse) element.Node {
	var facts []ui.Fact
	for _, stop := range now.GetStops() {
		f := ui.Fact{Label: "Paused", Value: stop.GetScope(), State: ui.Attention, Notes: []string{joined("By "+plain(stop.GetBy())+",", words.Ago(time.Since(stop.GetAt().AsTime()))+".")}}
		if stop.GetReason() != "" {
			f.Notes = append(f.Notes, "Reason: "+plain(stop.GetReason()))
		}
		facts = append(facts, f)
	}
	var waits []ui.Fact
	for _, hold := range now.GetHolds() {
		f := ui.Fact{Label: hold.GetTitle(), Value: hold.GetResume()}
		if hold.GetWaiting() > 0 {
			f.Notes = []string{fmt.Sprintf("%d waiting now.", hold.GetWaiting())}
		}
		waits = append(waits, f)
	}
	var list element.Node
	if len(waits) > 0 {
		list = component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("What waits until then"), ui.Sheet(waits...))
	}
	return component.ScrollView(component.ScrollViewProps{Label: "What is paused", MinHeight: 3, FlexShrink: style.On},
		component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Sheet(facts...), list))
}

type pausingProps struct {
	profile string
	others  []*pausev1.Stop
	pause   link.Doing[halt, struct{}]
	resume  link.Doing[lift, struct{}]
}

// pausing asks what to pause.
var pausing = component.New(func(c *state.Ctx, p pausingProps) element.Node {
	rule := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.Setting, error) {
		got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Profile: p.profile, Key: "pause.interrupt"})
		return got.GetSetting(), err
	}, p.profile)
	// What the server says becomes of the work that runs now.
	var active element.Node
	if x, has := rule.Value(); has {
		active = ui.Sheet(ui.Fact{Label: x.GetTitle(), Value: x.GetShown(), Notes: []string{x.GetDescription(), x.GetHelp()}})
	}
	var elsewhere element.Node
	if len(p.others) > 0 {
		elsewhere = component.Row(component.Props{ColumnGap: 1, FlexWrap: style.On}, resumes(p.others, p.resume)...)
	}
	return component.Form(component.FormProps[halt]{Action: p.pause.Submit, Field: component.Field[halt]{Value: state.Default(halt{})}, Render: func(h state.Binding[halt]) element.Node {
		return component.Col(component.Props{Gap: 1},
			component.Text("Nothing starts by itself any more until you resume.", ui.Prose), active,
			component.RadioGroup(component.RadioGroupProps[bool]{Field: component.Field[bool]{Label: "What to pause", Value: h.Field(func(h *halt) *bool { return &h.alone })},
				Choices: component.Choices[bool]{Options: []component.Choice[bool]{{Item: component.Item{ID: "all", Label: "Everything"}}, {Item: component.Item{ID: "profile", Label: "The profile " + p.profile}, Value: true}}}}),
			component.Input(component.InputProps{Label: "Reason", Hint: "Everyone who asks sees it. You can leave it empty.", Value: h.Field(func(h *halt) *string { return &h.reason })}),
			component.Row(component.Props{ColumnGap: 1}, component.Button(component.ButtonProps{Label: "Pause now", Submit: true, AutoFocus: true, Tone: style.Danger, Material: style.Solid})), elsewhere)
	}})
})
