package safety

import (
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The settings the approvals service is about, by the names it gives them.
const (
	modeKey    = "approvals.mode"
	allowedKey = "approvals.allowlist"
	blockedKey = "approvals.deny"
)

// off is the mode that never asks, as the approvals service names it.
const off = "off"

// stopKey opens the emergency stop from every page of the window, over a dialog and a question too, also while the person types.
const stopKey = "alt+."

// frame stands every page of the place under the emergency stop.
func frame(page element.Node) element.Node {
	return component.Col(ui.Filling(component.Props{Gap: 1, When: style.When{style.MaxHeight(24): {Gap: style.Zero}}}), stopLine(), page)
}

// standing is how the profile's approvals stand: its rules and mode, and the settings that describe the modes and hold the blocked commands.
type standing struct {
	*approvalsv1.ListResponse
	mode, blocked *configv1.Setting
}

// useStanding is a hook that reads how the profile's approvals stand, and reads it again when anyone changes them.
func useStanding(c *state.Ctx) link.Data[standing] {
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (standing, error) {
		rules, err := approvalsv1connect.NewApprovalsServiceClient(conn).List(ctx, &approvalsv1.ListRequest{})
		if err != nil {
			return standing{}, err
		}
		settings := configv1connect.NewConfigServiceClient(conn)
		mode, err := settings.Get(ctx, &configv1.GetRequest{Key: modeKey})
		if err != nil {
			return standing{}, err
		}
		blocked, err := settings.Get(ctx, &configv1.GetRequest{Key: blockedKey})
		return standing{rules, mode.GetSetting(), blocked.GetSetting()}, err
	})
	useChanges(c, now.Reload, modeKey, allowedKey, blockedKey)
	return now
}

// useChanges is a hook that runs reload each time anyone changes one of the settings.
func useChanges(c *state.Ctx, reload func(), keys ...string) {
	changes := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(int), opts icebath.FollowOptions) error {
		told := 0
		return w.FollowSettings(ctx, "", keys, func([]icebath.Change) {
			told++
			emit(told)
		}, opts)
	}, strings.Join(keys, " "))
	told, _ := changes.Value()
	state.UseEffect(c, func() state.Cleanup {
		if told > 0 {
			reload()
		}
		return nil
	}, state.On(told))
}

// about returns what the server says a mode of the profile does.
func (s standing) about(mode string) string {
	for _, option := range s.mode.GetOptions() {
		if option.GetValue() == mode {
			return sentence(option.GetDescription())
		}
	}
	return ""
}

// title returns the server's title of a mode.
func (s standing) title(mode string) string {
	for _, option := range s.mode.GetOptions() {
		if option.GetValue() == mode {
			return option.GetTitle()
		}
	}
	return mode
}

// lax returns how much a mode lets the agent do unasked: more is less strict. A mode the server does not list counts as the least strict.
func (s standing) lax(mode string) int {
	at := slices.IndexFunc(s.mode.GetOptions(), func(o *configv1.Option) bool { return o.GetValue() == mode })
	if at < 0 {
		return len(s.mode.GetOptions())
	}
	return at
}

// halted is what is known about the emergency stops.
type halted struct {
	*pausev1.GetResponse
	known bool   // The server said it, and the stream that would tell a change is open.
	why   string // Why it is not known, empty while it is read for the first time.
}

// useHalted is a hook that follows the emergency stops as they affect a profile. What was read before the stream or the connection broke does not count as known.
func useHalted(c *state.Ctx, profile string) (halted, func()) {
	server := state.Use(c, state.Use(c, link.Current).Server())
	stops := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*pausev1.GetResponse), opts icebath.FollowOptions) error {
		return w.FollowPause(ctx, &pausev1.GetRequest{Profile: profile}, emit, opts).Wait()
	}, profile)
	value, has := stops.Value()
	h := halted{GetResponse: value, known: has && server.Connected && stops.Phase() == link.Ready && !stops.Refreshing()}
	switch {
	case h.known:
	case !server.Connected:
		h.why = "The server does not answer. " + server.Trouble
	case stops.Err() != nil:
		h.why = link.Sentence(stops.Err())
	case stops.Phase() == link.Ended:
		h.why = "The server stopped telling."
	}
	return h, stops.Reload
}

// stopLine is the line at the top of every page: whether icebath is paused, the emergency stop, and that the agent acts without asking where
// that is so. It never says that icebath runs unless the server said so and would tell a change.
var stopLine = component.View(func(c *state.Ctx) element.Node {
	now, again := useHalted(c, state.Use(c, state.Use(c, link.Current).Server()).Profile)
	rules := useStanding(c)
	// The buttons of the line press the window's own command, so there is one emergency stop and it is the one the key opens.
	all := ui.Commands(c)
	show := func() {
		if at := slices.IndexFunc(all, func(k component.Command) bool { return slices.Contains(k.Keys, stopKey) }); at >= 0 {
			all[at].Run()
		}
	}
	button := func(label string) element.Node {
		return component.Button(component.ButtonProps{Label: label, Tone: style.Danger, FlexShrink: style.Off, OnClick: func(*event.MouseEvent) { show() }},
			component.Text(event.KeyName(stopKey), style.Style{Attrs: style.Dim, TextWrap: style.WrapNone}))
	}
	line := func(s ui.State, words string, buttons ...element.Node) element.Node {
		return component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexShrink: style.Off, AlignItems: style.Start},
			append([]element.Node{component.Row(ui.Filling(component.Props{}), ui.Status(s, words))}, buttons...)...)
	}

	var first element.Node
	switch {
	case now.known && now.GetHolding() != nil:
		first = line(ui.Attention, now.GetHolding().GetNotice(), button("Paused. See and resume"))
	case now.known && len(now.GetStops()) > 0:
		var others []string
		for _, stop := range now.GetStops() {
			others = append(others, stop.GetScope())
		}
		first = line(ui.Plain, "This profile is not paused. Paused elsewhere: "+strings.Join(others, ", ")+".", button("Emergency stop"))
	case now.known:
		first = line(ui.Good, "Not paused", button("Emergency stop"))
	case now.why == "":
		first = line(ui.Working, "Reading whether icebath is paused", button("Emergency stop"))
	default:
		first = line(ui.Failed, "It is not known whether icebath is paused. "+now.why, ui.Button(ui.Can("Read it again", "", again), false), button("Emergency stop"))
	}
	var unasked element.Node
	if value, has := rules.Value(); has && value.GetEffectiveMode() == off {
		why := value.GetWinning()
		if why == "" {
			why = value.about(off)
		}
		unasked = ui.Status(ui.Attention, "The agent acts without asking you in this profile. "+why)
	} else if rules.Err() != nil {
		unasked = ui.Status(ui.Failed, "It is not known whether the agent asks before risky commands. "+link.Sentence(rules.Err()))
	}
	return component.Col(component.Props{FlexShrink: style.Off, Label: "Emergency stop", Role: "group"}, first, unasked)
})

// urgent is the emergency stop as the window keeps it: the key that opens it from every page, over a dialog and a question too, since whoever
// has to stop an agent does not close a question first, and the dialog. The key only opens the dialog, and pausing takes Enter on its button,
// so nothing happens behind the person's back.
func urgent(c *state.Ctx, _ shell.Nav) ([]component.Command, element.Node) {
	open, show := state.UseState(c, false)
	var dialog element.Node
	if open {
		dialog = Stop(func() { show(false) })
	}
	return []component.Command{{Label: "Emergency stop", Keys: []string{stopKey}, Global: true, Run: func() { show(true) }}}, dialog
}

// plain writes text of a model, a tool or another person with its hidden and deceiving characters as escapes.
func plain(text string) string { return safetext.Reveal(text) }

// named returns what the argument of a slash command names, such as the store of "on bitwarden", and nothing for one that names none.
func named(argument string, verbs ...string) string {
	words := strings.Fields(argument)
	if len(words) == 0 {
		return ""
	}
	last := words[len(words)-1]
	if strings.HasPrefix(last, "@") || slices.Contains(verbs, last) {
		return ""
	}
	return last
}

// sentence ends words of the server that are not a whole sentence with a period.
func sentence(words string) string {
	words = strings.TrimSpace(words)
	if words == "" || strings.ContainsAny(words[len(words)-1:], ".!?:") {
		return words
	}
	return words + "."
}

// joined joins the parts that say something with a space.
func joined(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return strings.TrimSpace(p) == "" }), " ")
}

// lined joins the parts that say something, one per line.
func lined(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return strings.TrimSpace(p) == "" }), "\n")
}

// told shows how the actions of a page went, one below the other, and nothing while there is nothing to say.
func told(outcomes ...element.Node) element.Node {
	shown := slices.DeleteFunc(outcomes, func(n element.Node) bool { return n == nil })
	if len(shown) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, shown...)
}
