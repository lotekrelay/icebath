package install

import (
	"context"
	"strings"

	"github.com/google/uuid"

	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type channelsProps struct {
	selected string // Channel to select first.
	now      string // Channel in use.
	changed  func() // Called after a switch to another channel.
	plan     func(*updatev1.Options)
}

// channelsTab lists the available update channels and switches between them.
var channelsTab = component.New(func(c *state.Ctx, props channelsProps) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*updatev1.ChannelsResponse, error) {
		return updater(env).Channels(ctx, &updatev1.ChannelsRequest{})
	})
	use := func(ctx context.Context, name string) error {
		answer, err := updater(env).Channel(ctx, &updatev1.ChannelRequest{Name: strings.TrimSpace(name)})
		if err != nil {
			return err
		}
		listed.Reload()
		props.changed()
		tell(env, kit.T("Update channel"), answer.GetSaid())
		return nil
	}
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("Updates come from a channel, such as stable releases or the newest builds.")},
		toolbar([]kit.Action{
			{Label: kit.T("Use another channel"), Key: "n", Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Use another channel"), Label: kit.T("Channel"), Value: props.now, Yes: kit.T("Use this channel"),
					Hint:   kit.T("Enter a channel name. It does not have to be in the list. The next update comes from this channel."),
					Submit: use,
				})
			}},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		}),
		kit.Load(listed, func(r *updatev1.ChannelsResponse) element.Node {
			return column(
				banner(style.Warning, r.GetProblem()),
				lead(kit.Table(kit.TableProps[*updatev1.Channel]{
					Label: kit.T("Channels"), Items: r.GetChannels(), Selected: state.Default(kit.Or(props.selected, props.now)), NoSort: true,
					Key: func(ch *updatev1.Channel) string { return ch.GetName() },
					Columns: []kit.Column[*updatev1.Channel]{
						{Title: kit.T("Channel"), Width: 20, Text: func(ch *updatev1.Channel) string { return ch.GetName() }},
						{Title: kit.T("In use"), Width: 6, Text: func(ch *updatev1.Channel) string { return yes(ch.GetCurrent()) },
							Tone: func(*updatev1.Channel) style.Tone { return style.Success }},
						{Title: kit.T("About"), Width: style.Fr(1), Quiet: true, Text: channelAbout},
					},
					Actions: func(ch *updatev1.Channel) []kit.Action {
						return []kit.Action{
							{Label: kit.T("Use this channel"), Key: "s", Primary: true, Disabled: ch.GetCurrent(),
								Confirm: kit.T("Take updates from the channel %s starting now?", ch.GetName()),
								Run:     func(ctx context.Context) error { return use(ctx, ch.GetName()) }},
							{Label: kit.T("Use it for one update"), Key: "o", Do: func() {
								props.plan(&updatev1.Options{Channel: ch.GetName()})
							}},
						}
					},
				})),
			)
		}),
	)
})

// channelAbout returns a channel's description and mentions its replacement, if any.
func channelAbout(ch *updatev1.Channel) string {
	about := kit.Or(ch.GetAbout(), ch.GetTitle())
	if ch.GetInto() == "" {
		return about
	}
	return strings.TrimSpace(about + " " + kit.T("It is replaced by %s.", ch.GetInto()))
}

// fleetTab lists the icebath processes on the server's computer with their builds, and restarts the outdated servers. Its argument
// reloads the status.
var fleetTab = component.New(func(c *state.Ctx, changed func()) element.Node {
	env := kit.Use(c)
	doing, setDoing := state.UseState(c, "")
	fleet := kit.UseQuery(c, func(ctx context.Context) (*updatev1.FleetResponse, error) {
		return updater(env).Fleet(ctx, &updatev1.FleetRequest{})
	})
	stale := 0
	for _, m := range fleet.Value.GetMembers() {
		if m.GetState() == "stale" {
			stale++
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("Every icebath process on the server's computer and the build it runs.")},
		toolbar([]kit.Action{
			{Label: kit.T("Restart outdated servers"), Key: "t", Tone: style.Warning, Primary: stale > 0, Disabled: doing != "",
				Confirm: kit.T("Restart every server that a service manager runs and that still has an older build? Clients lose their " +
					"connection until their server is back."),
				Run: func(ctx context.Context) error {
					setDoing(kit.T("Restarting outdated servers"))
					defer setDoing("")
					answer, err := updater(env).Restart(ctx, &updatev1.RestartRequest{RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					fleet.Reload()
					changed()
					tell(env, kit.T("Restart outdated servers"), answer.GetSaid()...)
					return nil
				}},
			{Label: kit.T("Reload"), Key: "r", Do: fleet.Reload},
		}),
		working(doing),
		kit.Load(fleet, func(r *updatev1.FleetResponse) element.Node {
			installed := kit.T("The installed program cannot be read, so there is no way to know which processes are outdated.")
			if r.GetInstalled() != nil {
				installed = kit.T("The installed build is %s.", kit.Or(r.GetInstalled().GetLine(), r.GetInstalled().GetShown()))
			}
			return column(
				kit.Quiet(installed),
				lead(kit.Table(kit.TableProps[*updatev1.Member]{
					Label: kit.T("Processes"), Items: r.GetMembers(), Empty: kit.T("No icebath process has registered itself."),
					Key: func(m *updatev1.Member) string { return pid(m.GetPid()) },
					Columns: []kit.Column[*updatev1.Member]{
						{Title: kit.T("Process"), Width: 9, Align: style.End, Text: func(m *updatev1.Member) string { return pid(m.GetPid()) }},
						{Title: kit.T("Role"), Width: style.Fr(2), Text: func(m *updatev1.Member) string {
							if m.GetSelf() {
								return kit.T("%s, this process", role(m.GetPurpose()))
							}
							return role(m.GetPurpose())
						}},
						{Title: kit.T("Build"), Width: style.Fr(2), Text: func(m *updatev1.Member) string { return m.GetBuild().GetShown() }},
						{Title: kit.T("State"), Width: 20, Text: func(m *updatev1.Member) string { words, _ := memberState(m); return words },
							Tone: func(m *updatev1.Member) style.Tone { _, tone := memberState(m); return tone }},
						{Title: kit.T("Run by"), Width: style.Fr(2), Quiet: true, Text: func(m *updatev1.Member) string { return m.GetSupervisor() }},
					},
					OnOpen: func(m *updatev1.Member) { showMember(env, m) },
				})),
			)
		}),
	)
})

// memberState describes whether a process runs the installed build.
func memberState(m *updatev1.Member) (string, style.Tone) {
	switch m.GetState() {
	case "current":
		return kit.T("Up to date"), style.Success
	case "stale":
		return kit.T("Older build"), style.Warning
	case "external":
		return kit.T("Other installation"), style.Neutral
	}
	return kit.Humanize(m.GetState()), style.Neutral
}

// showMember shows every known detail about an icebath process.
func showMember(env *kit.Env, m *updatev1.Member) {
	words, tone := memberState(m)
	env.Show(kit.T("Process %s", pid(m.GetPid())), kit.Facts(
		kit.Fact{Label: kit.T("Role"), Value: role(m.GetPurpose())},
		kit.Fact{Label: kit.T("State"), Value: words, Tone: tone},
		kit.Fact{Label: kit.T("Build"), Value: kit.Or(m.GetBuild().GetLine(), m.GetBuild().GetShown())},
		kit.Fact{Label: kit.T("Program"), Value: m.GetProgram()},
		kit.Fact{Label: kit.T("Profile"), Value: m.GetProfile()},
		kit.Fact{Label: kit.T("Run by"), Value: kit.Or(m.GetSupervisor(), kit.T("Started manually"))},
		kit.Fact{Label: kit.T("Since"), Value: when(m.GetSince())},
	))
}
