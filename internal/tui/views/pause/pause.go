// Package pause is the emergency stop view. It shows the current stops and the work they hold back, and has the actions for
// stopping and resuming the agent.
package pause

import (
	"context"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: "pause", Title: kit.T("Emergency stop"), Group: kit.T("Safety"),
		About:    kit.T("Stop all of the agent's work at once, and resume it later"),
		Keywords: []string{"unpause", "halt", "kill switch"},
		Render:   func(string) element.Node { return view() },
	}}
}

var view = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	client := pausev1connect.NewPauseServiceClient(env.Conn())
	// The server sends the stops when the view opens, and again whenever a stop is set or lifted.
	stops := kit.UseFollow(c, func(ctx context.Context, each func(*pausev1.GetResponse)) *icebath.Follower {
		return env.Client.FollowPause(ctx, &pausev1.GetRequest{}, each, icebath.FollowOptions{}).Follower
	})
	now := stops.Value
	stopped := now.GetHolding() != nil

	pause := kit.Action{
		Label: kit.T("Stop the agent"), Key: "p", Tone: style.Danger, Primary: !stopped, Disabled: stopped,
		Do: func() {
			env.Ask(kit.T("Stop the agent"), kit.FormProps{
				Message: &pausev1.PauseRequest{}, Yes: kit.T("Stop"), Tone: style.Danger,
				Labels: map[string]string{"everything": kit.T("Every profile"), "reason": kit.T("Reason")},
				OnSubmit: func(ctx context.Context, m proto.Message) error {
					answer, err := client.Pause(ctx, m.(*pausev1.PauseRequest))
					if err == nil {
						env.Notify(style.Warning, kit.T("The agent is stopped"), answer.GetSaid())
					}
					return err
				},
			})
		},
	}
	resume := kit.Action{
		Label: kit.T("Resume the agent"), Key: "u", Tone: style.Success, Primary: stopped, Disabled: !stopped,
		Confirm: kit.T("Lift every stop on this profile?"),
		Run: func(ctx context.Context) error {
			answer, err := client.Unpause(ctx, &pausev1.UnpauseRequest{})
			if err == nil {
				env.Notify(style.Success, kit.T("The agent has resumed"), answer.GetSaid())
			}
			return err
		},
	}
	return kit.Body(kit.BodyProps{
		About:   kit.T("The emergency stop pauses every reply, subagent, scheduled job and chat app message until you lift it."),
		Actions: []kit.Action{pause, resume},
	},
		kit.Load(stops, func(r *pausev1.GetResponse) element.Node {
			return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
				standing(r),
				kit.Section(kit.T("Stops"), kit.Table(kit.TableProps[*pausev1.Stop]{
					Label: kit.T("Stops"), Items: r.GetStops(), Empty: kit.T("Nothing is stopped."),
					Key: func(s *pausev1.Stop) string { return s.GetScope() + "/" + s.GetProfile() },
					Columns: []kit.Column[*pausev1.Stop]{
						{Title: kit.T("Scope"), Width: 14, Text: func(s *pausev1.Stop) string { return s.GetScope() }},
						{Title: kit.T("Profile"), Width: 16, Text: func(s *pausev1.Stop) string { return s.GetProfile() }},
						{Title: kit.T("By"), Width: 16, Text: func(s *pausev1.Stop) string { return s.GetBy() }},
						{Title: kit.T("Since"), Width: 22, Text: func(s *pausev1.Stop) string { return kit.Ago(s.GetAt().AsTime()) }},
						{Title: kit.T("Reason"), Width: style.Fr(1), Text: func(s *pausev1.Stop) string { return s.GetReason() }},
					},
					Rows: 6,
				})),
				kit.Section(kit.T("Held work"), kit.Table(kit.TableProps[*pausev1.Hold]{
					Label: kit.T("Held work"), Items: r.GetHolds(),
					Key: func(h *pausev1.Hold) string { return h.GetTitle() },
					Columns: []kit.Column[*pausev1.Hold]{
						{Title: kit.T("Work"), Width: 26, Text: func(h *pausev1.Hold) string { return h.GetTitle() }},
						{Title: kit.T("Waiting"), Width: 9, Align: style.End, Text: waiting},
						{Title: kit.T("When it resumes"), Width: style.Fr(1), Quiet: true, Text: func(h *pausev1.Hold) string { return h.GetResume() }},
					},
				})),
			)
		}),
	)
})

// standing shows in one line whether the profile is stopped.
func standing(r *pausev1.GetResponse) element.Node {
	stop := r.GetHolding()
	if stop == nil {
		return kit.Banner(style.Success, kit.T("This profile is not stopped. The agent can work."))
	}
	return kit.Banner(style.Danger, kit.Or(stop.GetNotice(), kit.T("This profile is stopped.")))
}

// waiting returns the amount of work that waits for a stop to be lifted. The server sends -1 for work that it drops instead of
// keeping.
func waiting(h *pausev1.Hold) string {
	if h.GetWaiting() < 0 {
		return "-"
	}
	return kit.Number(h.GetWaiting())
}
