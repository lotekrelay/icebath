package updates

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1/updatev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type offerProps struct {
	shared
	event icebath.UpdateNotice // The newest event of an update, of any window.
	cut   order                // The update the server's restart cut off.
}

// offer is the first tab: where the installation stands and the one next step, what the update changes, and how the last one went.
var offer = component.New(func(c *state.Ctx, p offerProps) element.Node {
	words := link.Words(c)
	// The keyboard stays with the buttons when another one becomes the next step, and while the page reads from another server. Whether
	// they have it is read before a render replaces them.
	buttons, held := state.UseRef(c, element.FragmentHandle{}), state.UseRef(c, false)
	if len(buttons.Current.Hosts()) > 0 {
		held.Current = buttons.Current.State()&(style.Focused|style.FocusWithin) != 0
	}
	return ui.Show(p.status, func(s *updatev1.StatusResponse) element.Node {
		return standing(standingProps{offerProps: p, now: s, words: words, buttons: buttons, held: held})
	})
})

type standingProps struct {
	offerProps
	now   *updatev1.StatusResponse
	words *lang.Language

	buttons *state.RefObject[element.FragmentHandle]
	held    *state.RefObject[bool] // The buttons had the keyboard before this render.
}

// step is where the installation stands and what to do about it.
type step struct {
	state ui.State
	title string
	text  []string
	do    *ui.Command
}

var standing = component.New(func(c *state.Ctx, p standingProps) element.Node {
	words := p.words
	choosing, choose := state.UseState(c, false)
	moving, move := state.UseState(c, false)
	buttons := p.buttons
	ui.UseArrival(c, func() ui.Target { return buttons.Current })
	auto := turning(c, p.status.Reload)
	l := state.Use(c, link.Current)

	look := ui.Do("Look for a newer version", "c", p.look, struct{}{})
	install := ui.Can("Update", "u", func() { choose(true) })
	finish := ui.Do("Finish the update", "f", p.settle, struct{}{})
	servers := ui.Do("Restart the servers", "o", p.restart, struct{}{})
	next := p.next(look, install, finish, servers)

	commands := []ui.Command{}
	if p.cut.id != "" {
		commands = append(commands, ui.Do("Ask how it ended", "w", p.apply, p.cut))
	}
	if next.do != nil {
		commands = append(commands, *next.do)
	}
	for _, k := range []ui.Command{look, ui.Can("Channel", "h", func() { move(true) })} {
		if next.do == nil || next.do.Label != k.Label {
			commands = append(commands, k)
		}
	}
	if address := p.now.GetOffer().GetPage(); address != "" {
		commands = append(commands, ui.Can("Release notes", "n", func() { l.Follow(address) }))
	}
	label := "Look by itself"
	if p.now.GetLooking() {
		label = "Stop looking by itself"
	}
	commands = append(commands, ui.Do(label, "a", auto, !p.now.GetLooking()))
	last := p.now.GetLast()
	if last != nil {
		commands = append(commands, ui.Can("Last update", "r", func() { p.show("history", last.GetId(), entitled(last)) }))
	}
	if p.apply.Pending() {
		commands = nil
	}
	ui.UseCommands(c, commands...)
	lead := ""
	if len(commands) > 0 {
		lead = commands[0].Label
	}
	state.UseLayoutEffect(c, func() state.Cleanup {
		if p.held.Current && len(buttons.Current.Hosts()) > 0 {
			buttons.Current.Focus()
		}
		return nil
	}, state.On(lead))

	parts := []element.Node{component.Col(component.Props{FlexShrink: style.Off}, ui.Title(next.title), stated(next))}
	if len(commands) > 0 {
		parts = append(parts, element.FragmentWithRef(buttons, ui.Buttons(next.do != nil || p.cut.id != "", commands...)))
	}
	parts = append(parts, ui.Outcome(p.look), ui.Outcome(p.settle), ui.Outcome(p.restart))
	switch {
	case p.apply.Pending():
		parts = append(parts, told(p.apply.State().lines, p.apply.State().status))
	case p.now.GetGoing() != "":
		if p.event.Kind != icebath.UpdateOffered {
			parts = append(parts, told([]string{safetext.CleanText(p.event.Text)}, ""))
		}
	default:
		if out := ui.Outcome(p.apply); out != nil {
			parts = append(parts, out)
		}
		if o := p.now.GetOffer(); p.cut.id == "" && o.GetMoves() && o.GetFailure() == "" && p.now.GetRefusal() == "" {
			parts = append(parts, component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("What the update changes"), preview(previewProps{})))
		}
	}
	if last != nil && resultOf(last).state != ui.Good && !p.apply.Pending() && p.apply.State().receipt.GetId() != last.GetId() {
		is := resultOf(last)
		parts = append(parts, component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("The last update"),
			ui.Sheet(ui.Fact{Label: words.Ago(since(last.GetStarted())), Value: entitled(last) + ": " + is.word, State: is.state,
				Notes: []string{cmp.Or(safetext.CleanText(last.GetReason()), is.said), "Last update shows each step."}})))
	}
	parts = append(parts, component.Col(component.Props{FlexShrink: style.Off}, ui.Heading("This installation"), ui.Sheet(facts(words, p.now)...)))

	var dialog element.Node
	switch {
	case choosing:
		dialog = chooser(chooserProps{status: p.now, close: func() { choose(false) }, start: func(o options) {
			choose(false)
			p.apply.Run(order{options: o, id: rand.Text()})
		}})
	case moving:
		dialog = mover(moverProps{status: p.now, close: func() { move(false) }, moved: func() {
			move(false)
			p.look.Run(struct{}{}) // What was offered belongs to the channel before.
		}})
	}
	return ui.Page(nil, component.ScrollView(component.ScrollViewProps{Label: "Update", Style: ui.Fill},
		component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)), dialog)
})

// next picks the one thing that matters now, the most pressing first.
func (p standingProps) next(look, install, finish, servers ui.Command) step {
	s, o := p.now, p.now.GetOffer()
	switch {
	case p.apply.Pending():
		return step{state: ui.Working, title: "Updating icebath", text: []string{"The update goes on when you leave this page."}}
	case p.cut.id != "":
		return step{title: "How the update ended is not known yet"}
	case s.GetGoing() != "":
		return step{state: ui.Working, title: "An update runs", text: []string{s.GetGoing()}}
	case p.look.Pending():
		return step{state: ui.Working, title: "Looking for a newer version", do: &look}
	case s.GetInterrupted() != "":
		return step{state: ui.Failed, title: "An update stopped halfway", text: []string{s.GetInterrupted(), "Finishing it completes the update or puts the version before back."}, do: &finish}
	case len(s.GetOwed()) > 0:
		text := []string{"The new version is installed. These steps are left:"}
		for _, owed := range s.GetOwed() {
			text = append(text, strings.TrimSpace(named(owed)+". "+safetext.CleanText(s.GetFailures()[owed])))
		}
		return step{state: ui.Attention, title: "The last update is not finished", text: text, do: &finish}
	case len(s.GetStale()) > 0:
		return step{state: ui.Attention, title: "A restart finishes the update", text: s.GetStale(), do: &servers}
	case s.GetRefusal() != "":
		text := []string{s.GetRefusal()}
		at := step{state: ui.Attention, title: "icebath cannot update itself here", do: &look}
		switch {
		case o.GetFailure() != "":
			at.state, text = ui.Failed, append(text, o.GetSaid())
		case o.GetNewer():
			at.title, text = "icebath "+o.GetVersion()+" is available", []string{o.GetSaid()}
		case o.GetVersion() != "":
			text = append(text, o.GetSaid())
		}
		at.text = text
		return at
	case o == nil:
		return step{state: ui.Off, title: "Nobody looked for a newer version yet", text: []string{"The server asks the channel " + s.GetChannel() + " and installs nothing."}, do: &look}
	case o.GetFailure() != "":
		return step{state: ui.Failed, title: "The last check failed", text: []string{o.GetFailure(), "Whether there is a newer version is not known."}, do: &look}
	case o.GetNewer():
		return step{state: ui.Attention, title: "icebath " + o.GetVersion() + " is available", text: []string{p.offered()}, do: &install}
	case o.GetMoves():
		return step{state: ui.Attention, title: "The channel offers an older version", text: []string{o.GetSaid()}, do: &install}
	case o.GetWaits() != "":
		return step{state: ui.Good, title: "Nothing newer", text: []string{o.GetSaid()}}
	}
	return step{state: ui.Good, title: "icebath is up to date", text: []string{o.GetSaid()}}
}

// offered says where the newer version comes from. The server's own sentence sends the person to a slash command, which the button stands for.
func (p standingProps) offered() string {
	o := p.now.GetOffer()
	if o.GetPublished() == nil {
		return "The channel " + o.GetChannel() + " has it."
	}
	return "The channel " + o.GetChannel() + " has it, published " + p.words.Ago(since(o.GetPublished())) + "."
}

// stated shows the mark of a step beside what it says.
func stated(s step) element.Node {
	if len(s.text) == 0 {
		return nil
	}
	return component.Row(component.Props{MaxWidth: 90}, ui.Status(s.state, safetext.CleanText(strings.Join(s.text, "\n"))))
}

// told shows the newest lines of an update and its passing status.
func told(lines []string, status string) element.Node {
	const most = 12
	lines = slices.DeleteFunc(slices.Clone(lines[max(0, len(lines)-most):]), func(l string) bool { return l == "" })
	var now element.Node
	if status != "" {
		now = ui.Status(ui.Working, status)
	}
	if len(lines) == 0 && now == nil {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off, Role: "log", Label: "The update"}, component.Text(strings.Join(lines, "\n"), ui.Prose), now)
}

// facts says what is installed, where it came from and when somebody last looked.
func facts(words *lang.Language, s *updatev1.StatusResponse) []ui.Fact {
	all := []ui.Fact{{Label: "Version", Value: build(s.GetBuild())}}
	add := func(label, value string, notes ...string) {
		if value != "" {
			all = append(all, ui.Fact{Label: label, Value: value, Notes: notes})
		}
	}
	if s.GetBuild().GetTime() != nil {
		add("Built", words.When(s.GetBuild().GetTime().AsTime().Local()))
	}
	add("Channel", s.GetChannel(), map[string][]string{"record": {"Chosen here."}, "stamp": {"Chosen when icebath was installed."}, "default": {"The default. Nobody chose one."}}[s.GetFrom()]...)
	if o := s.GetOffer(); o != nil {
		newest := o.GetVersion()
		if newest != "" && o.GetPublished() != nil {
			newest += ", published " + words.Ago(since(o.GetPublished()))
		}
		add("Newest there", newest, noted(o.GetPage())...)
		add("Last looked", words.Ago(time.Since(o.GetChecked().AsTime())))
	}
	add("Looks by itself", map[bool]string{true: "Yes", false: "No"}[s.GetLooking()])
	add("Updates by", map[string]string{"release": "Downloading a published release", "checkout": "Building the source checkout"}[s.GetRoute()])
	add("Installed by", cmp.Or(s.GetInstall().GetSteward(), s.GetInstall().GetMethod()))
	add("Program", s.GetInstall().GetProgram())
	add("Source checkout", s.GetInstall().GetCheckout())
	add("Verification", s.GetChecked())
	if !s.GetKeyed() {
		all = append(all, ui.Fact{Label: "Signing key", Value: "This build has none, so it cannot check signatures", State: ui.Attention})
	}
	return all
}

type previewProps struct {
	options
	plan func(*updatev1.PlanResponse) // Hears each plan.
}

// preview shows the server's plan of an update.
var preview = component.New(func(c *state.Ctx, p previewProps) element.Node {
	plan := link.Load(c, func(ctx context.Context, conn link.Conn) (*updatev1.PlanResponse, error) {
		return updatev1connect.NewUpdateServiceClient(conn).Plan(ctx, &updatev1.PlanRequest{Options: p.request(false)})
	}, p.channel, p.branch)
	got, has := plan.Value()
	sure := has && plan.Err() == nil
	state.UseEffect(c, func() state.Cleanup {
		if p.plan != nil {
			if sure {
				p.plan(got)
			} else {
				p.plan(nil)
			}
		}
		return nil
	}, state.On(got, sure))
	return ui.Show(plan, func(r *updatev1.PlanResponse) element.Node {
		at := ui.Plain
		if r.GetRefusal() != "" {
			at = ui.Failed
		} else if r.GetBack() {
			at = ui.Attention
		}
		lines := slices.Clone(r.GetSaid())
		if r.GetPage() != "" {
			lines = append(lines, "Release notes: "+r.GetPage())
		}
		return ui.Status(at, safetext.CleanText(strings.Join(lines, "\n")))
	})
})

type chooserProps struct {
	status *updatev1.StatusResponse
	start  func(options)
	close  func()
}

// chooser shows what an update would do and takes how it runs. Nothing starts before its button.
var chooser = component.New(func(c *state.Ctx, p chooserProps) element.Node {
	chosen := state.UseBinding(c, state.Default(options{}))
	plan, hear := state.UseState[*updatev1.PlanResponse](c, nil)
	// The plan is asked again once the person stops typing.
	branch := state.UseDebounce(c, chosen.Get().branch, 500*time.Millisecond)
	channels := link.Load(c, listChannels)
	listed, _ := channels.Value()
	picks := []component.Choice[string]{{Item: component.Item{Label: "The one followed now, " + p.status.GetChannel()}}}
	for _, ch := range listed.GetChannels() {
		picks = append(picks, component.Choice[string]{Item: component.Item{Label: cmp.Or(ch.GetTitle(), ch.GetName()), Description: ch.GetAbout()}, Value: ch.GetName()})
	}
	backups := []component.Choice[string]{{Item: component.Item{Label: "As the settings say"}}, {Item: component.Item{Label: "Snapshot"}, Value: "snapshot"},
		{Item: component.Item{Label: "Full backup"}, Value: "full"}, {Item: component.Item{Label: "No backup"}, Value: "off"}}
	box := func(label string, at func(*options) *bool) element.Node {
		return component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: label}, Value: chosen.Field(at)}})
	}
	var source element.Node
	if p.status.GetRoute() == "checkout" {
		source = element.Fragment(box("Switch the checkout to the branch of the channel", func(o *options) *bool { return &o.switchBranch }),
			box("Leave stashed changes in the stash", func(o *options) *bool { return &o.stowed }))
	}
	start := ui.Can("Update", "", func() { p.start(chosen.Get()) })
	start.Disabled = !plan.GetMoves() || plan.GetRefusal() != "" || branch != chosen.Get().branch
	return ui.Dialog(component.DialogProps{Title: "Update icebath", Width: style.Clamp(40, style.Full-6, 88), MaxHeight: style.Full - 2, Open: state.Bind(true, func(bool) { p.close() })},
		component.ScrollView(component.ScrollViewProps{Props: component.Props{Label: "Update icebath", TabIndex: -1, FlexShrink: 1, MinHeight: style.Zero}},
			component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
				preview(previewProps{options: options{channel: chosen.Get().channel, branch: branch}, plan: hear}),
				component.Row(component.Props{ColumnGap: 2, FlexWrap: style.On},
					ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: backups}, Field: component.Field[string]{
						Props: component.Props{Label: "Backup first", Width: 28}, Value: chosen.Field(func(o *options) *string { return &o.backup })}}),
					ui.Select(component.SelectProps[string]{Choices: component.Choices[string]{Options: picks}, Field: component.Field[string]{
						Props: component.Props{Label: "Channel, for this update", Width: 36}, Value: chosen.Field(func(o *options) *string { return &o.channel })}})),
				component.Input(component.InputProps{TextField: component.TextField{Placeholder: "The channel decides", Field: component.Field[string]{
					Props: component.Props{Label: "Branch, for this update", Width: 38}, Value: chosen.Field(func(o *options) *string { return &o.branch })}}}),
				component.Col(component.Props{}, box("Leave other servers on their version until they restart", func(o *options) *bool { return &o.still }),
					box("Stop work in progress at once", func(o *options) *bool { return &o.now }), source),
				ui.Quiet("Servers that a service manager runs restart on the new version. A server started by hand finishes its work and stops.", ui.Prose))),
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off, Padding: style.Edges{Top: 1}}, ui.Button(ui.Can("Cancel", "", p.close), false), ui.Button(start, true)))
})

func listChannels(ctx context.Context, conn link.Conn) (*updatev1.ChannelsResponse, error) {
	return updatev1connect.NewUpdateServiceClient(conn).Channels(ctx, &updatev1.ChannelsRequest{})
}

type moverProps struct {
	status *updatev1.StatusResponse
	moved  func()
	close  func()
}

// mover chooses the channel the installation follows.
var mover = component.New(func(c *state.Ctx, p moverProps) element.Node {
	channels := link.Load(c, listChannels)
	turn := link.Do(c, link.Act[string]{Name: "Change the channel", Inline: true, Done: func(string, link.Outcome) { p.moved() },
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			done, err := updatev1connect.NewUpdateServiceClient(conn).Channel(ctx, &updatev1.ChannelRequest{Name: name})
			return link.Did(done.GetSaid()), err
		}})
	return ui.Dialog(component.DialogProps{Title: "Channel to follow", Width: style.Clamp(40, style.Full-6, 80), Open: state.Bind(true, func(bool) { p.close() })},
		component.Col(component.Props{Gap: 1}, ui.Show(channels, func(r *updatev1.ChannelsResponse) element.Node {
			var trouble element.Node
			if r.GetProblem() != "" {
				trouble = ui.Status(ui.Attention, "The other channels could not be listed. "+safetext.CleanText(r.GetProblem()))
			}
			return component.Col(component.Props{Gap: 1}, trouble,
				component.List(component.ListProps[*updatev1.Channel]{Label: "Channels", AutoFocus: true, Items: r.GetChannels(), MaxHeight: 10, MinHeight: 2, ItemKey: (*updatev1.Channel).GetName,
					ItemText: (*updatev1.Channel).GetTitle, Selected: state.Default(p.status.GetChannel()), OnActivate: func(e component.Entry[*updatev1.Channel]) { turn.Run(e.Key) },
					Render: func(e component.Entry[*updatev1.Channel]) element.Node {
						mark, about := ui.Plain, e.Item.GetAbout()
						if on, busy := turn.On(); busy && on == e.Key {
							mark = ui.Working
						} else if e.Item.GetCurrent() {
							mark = ui.Good
						}
						if e.Item.GetInto() != "" {
							about = "Closed. It leads to " + e.Item.GetInto() + "."
						}
						return component.Row(component.Props{Gap: 1, FlexGrow: 1}, ui.Mark(mark), component.Text(cmp.Or(e.Item.GetTitle(), e.Key), style.Style{Width: 16, FlexShrink: style.Off}, ui.Line),
							ui.Quiet(about, ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}))
					}}))
		}), ui.Outcome(turn), ui.Quiet("Enter follows the channel. Nothing is installed until you update.")))
})
