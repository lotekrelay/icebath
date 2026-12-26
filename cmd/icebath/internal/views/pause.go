package views

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	pausev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// pauseSection is the settings section for emergency stop.
const pauseSection = "pause"

// pauseView is the emergency stop view. A stop pauses all automatic background work until lifted.
func pauseView() View {
	return View{
		Target: "pause", Title: "Emergency stop",
		About: "Stop all automatic background work at once, and resume it later",
		Group: GroupSafety, Words: "pause stop halt freeze kill switch resume unpause panic",
		Render: func(open Open) m.Node { return pausePage(open) },
	}
}

// pausePage shows active stops and paused background work, lets you pause immediately, and asks confirmation before resuming.
var pausePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	state, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*pausev1.GetResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowPause(ctx, &pausev1.GetRequest{}, each, icebath.FollowOptions{}).Stop
	})

	stop := func(everything bool, reason string) {
		run.Do(w.T("Emergency stop"), func(ctx context.Context, conn core.Conn) error {
			answer, err := pausev1connect.NewPauseServiceClient(conn).Pause(ctx, &pausev1.PauseRequest{Everything: everything, Reason: reason,
				RequestId: uuid.NewString()})
			if err == nil {
				app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Emergency stop"), Text: answer.GetSaid(), Key: "pause"})
			}
			return err
		})
	}
	resume := func(title, detail string, request *pausev1.UnpauseRequest) {
		about := w.T("Scheduled jobs, chat messages, and other automatic background work will run again.")
		waiting := int32(0)
		for _, hold := range state.GetHolds() {
			waiting += max(0, hold.GetWaiting())
		}
		if waiting > 0 {
			about += " " + w.N(waiting, "%d waiting item runs too.", "%d waiting items run too.", waiting)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, Detail: detail, About: about, Action: w.T("Resume"), Close: close,
				Run: func(context.Context) error {
					request.RequestId = uuid.NewString()
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*pausev1.UnpauseResponse, error) {
						return pausev1connect.NewPauseServiceClient(conn).Unpause(ctx, request)
					})
					if err == nil {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Emergency stop"), Text: answer.GetSaid(), Key: "pause"})
					}
					return err
				}})
		})
	}

	holding := state.GetHolding()
	global := false
	for _, each := range state.GetStops() {
		if each.GetProfile() == "" {
			global = true
		}
	}
	toggle := kit.Action{Key: "space", Title: w.T("pause"), Main: true, Run: func() { stop(false, "") }}
	if holding != nil {
		var lifted []string
		for _, each := range state.GetStops() {
			if each.GetProfile() == "" || each.GetProfile() == link.Reach.Profile {
				lifted = append(lifted, pauseScope(w, each))
			}
		}
		toggle = kit.Action{Key: "space", Title: w.T("resume"), Main: true, Run: func() {
			resume(w.T("Resume automatic work?"), w.T("Lifts the stops for %s.", w.List(lifted...)), &pausev1.UnpauseRequest{})
		}}
	}
	actions := []kit.Action{
		toggle,
		{Key: "P", Title: w.T("pause every profile"), Off: off(global, w.T("Every profile is paused already.")), Run: func() { stop(true, "") }},
		{Key: "e", Title: w.T("edit reason"), Off: off(holding == nil, w.T("Nothing is paused.")), Run: func() {
			everything := holding.GetProfile() == ""
			nav.Ask(func(close func()) m.Node {
				return kit.Prompt(kit.PromptProps{Title: w.T("Why is it paused?"), Value: holding.GetReason(), Action: w.T("Save"), Close: close,
					About: w.T("This reason is shown to anyone inspecting the emergency stop."), Hint: w.T("Checking a runaway job"),
					Submit: func(_ context.Context, reason string) error {
						answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*pausev1.PauseResponse, error) {
							return pausev1connect.NewPauseServiceClient(conn).Pause(ctx, &pausev1.PauseRequest{Everything: everything,
								Reason: strings.TrimSpace(reason), RequestId: uuid.NewString()})
						})
						if err == nil {
							app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Emergency stop"), Text: answer.GetSaid(), Key: "pause"})
						}
						return err
					}})
			})
		}},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(pauseSection) }},
	}
	note := ""
	if profile := link.Reach.Profile; profile != "" {
		note = w.T("Profile %s", profile)
	}
	page := kit.PageProps{Title: w.T("Emergency stop"), Note: note, Actions: actions, Close: open.Close, Busy: run.Busy}
	if !ready {
		page.Note = ""
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
	}

	heading := w.T("Nothing is paused")
	about := w.T("Pause all automatic background work in this profile, including scheduled jobs and incoming chat messages.")
	var held []kit.Fact
	if holding != nil {
		heading = w.T("%s is paused", w.Capital(pauseScope(w, holding)))
		about = w.T("Automatic background work stays paused until you resume.")
		held = []kit.Fact{
			{Name: w.T("Paused by"), Value: holding.GetBy()},
			{Name: w.T("Since"), Value: pauseSince(w, holding.GetAt())},
			{Name: w.T("Reason"), Value: holding.GetReason()},
		}
	}
	// A single stop that holds this profile back is the heading itself, so the list of stops shows only when it says more.
	listed := state.GetStops()
	if len(listed) == 1 && holding != nil {
		listed = nil
	}
	stops := make([]m.Node, 0, len(listed))
	for n, each := range listed {
		scope := pauseScope(w, each)
		request := &pausev1.UnpauseRequest{Everything: true}
		if each.GetProfile() != "" {
			request = &pausev1.UnpauseRequest{Profile: each.GetProfile(), OnlyProfile: true}
		}
		said := []string{}
		for _, part := range []string{each.GetBy(), pauseSince(w, each.GetAt()), each.GetReason()} {
			if part != "" {
				said = append(said, part)
			}
		}
		lift := kit.Action{Title: w.T("Resume %s", scope), Run: func() {
			resume(w.T("Resume %s?", scope), each.GetReason(), request)
		}}
		mark := core.ToneWarn
		if each.GetProfile() == link.Reach.Profile || each.GetProfile() == "" {
			mark = core.ToneError
		}
		stops = append(stops, m.Col(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100)},
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Dot(th, mark),
				m.Text(kit.OneLine(w.Capital(scope)), kit.Line().Bold().FGColor(th.FG).Shrink(1).MinW(8)),
				m.Text(kit.OneLine(strings.Join(said, ", ")), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			),
			kit.Buttons("pause-stop-"+strconv.Itoa(n), lift),
		))
	}
	holds := make([]kit.Fact, 0, len(state.GetHolds()))
	for _, hold := range state.GetHolds() {
		said := hold.GetResume()
		tone := core.ToneInfo
		if waiting := hold.GetWaiting(); waiting > 0 {
			said, tone = w.N(waiting, "%d item waiting.", "%d items waiting.", waiting)+" "+said, core.ToneWarn
		}
		holds = append(holds, kit.Fact{Name: kit.OneLine(hold.GetTitle()), Value: said, Tone: tone})
	}
	holdsTitle := w.T("Held back during a stop")
	if holding != nil {
		holdsTitle = w.T("Held back now")
	}
	// The stop's facts and the work it holds back share one name column.
	width := kit.FactsWidth(held, holds)
	var holdsPart m.Node
	if len(holds) > 0 {
		holdsPart = kit.Part(th, holdsTitle, kit.FactsWide(holds, width))
	}
	var heldPart m.Node
	if len(held) > 0 {
		heldPart = kit.FactsWide(held, width)
	}
	return kit.Page(page, kit.Scroll("pause",
		kit.Heading(th, kit.OneLine(heading), about),
		heldPart,
		kit.Buttons("pause-act", actions[:3]...),
		kit.Part(th, w.T("Stops in force"), stops...),
		holdsPart,
	))
})

// pauseScope formats a stop scope: every profile for a server-wide stop, or the named profile.
func pauseScope(w *lang.Language, stop *pausev1.Stop) string {
	if stop.GetProfile() == "" {
		return w.T("every profile")
	}
	return w.T("the profile %s", stop.GetProfile())
}

// pauseSince formats how long ago a stop started, or returns empty when at is nil.
func pauseSince(w *lang.Language, at *timestamppb.Timestamp) string {
	return kit.Since(w, kit.At(at))
}
