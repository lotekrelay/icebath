package hooks

import (
	"cmp"
	"context"
	"crypto/rand"
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	nemorelayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1/nemorelayv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// marks are the glyphs of the server's marks.
var marks = map[statusv1.Mark]ui.State{statusv1.Mark_MARK_GOOD: ui.Good, statusv1.Mark_MARK_OFF: ui.Off, statusv1.Mark_MARK_WARN: ui.Attention, statusv1.Mark_MARK_BAD: ui.Failed}

// offKey is the setting that keeps plugins of NeMo Relay out.
const offKey = "nemo_relay.off"

// relay shows NeMo Relay, which runs plugins around every prompt, reply and tool call, and turns it on or off.
var relay = component.View(func(c *state.Ctx) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	now := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*nemorelayv1.StatusResponse), opts icebath.FollowOptions) error {
		return w.FollowNemoRelay(ctx, nil, emit, opts).Wait()
	})
	got, _ := now.Value()
	s := got.GetStanding()
	turn := link.Task(c, link.Job[bool, []string]{Name: "Turn NeMo Relay on or off", Inline: true,
		Ask: func(on bool) *link.Question {
			q := link.Question{Title: "Turn NeMo Relay off?", Text: kit.Plain(s.GetConfirm()), Yes: "Turn off"}
			if on {
				q.Title, q.Yes, q.Danger = "Turn NeMo Relay on?", "Turn on", true
				if !strings.Contains(q.Text, s.GetWarning()) {
					q.Text += "\n" + kit.Plain(s.GetWarning())
				}
			}
			return &q
		},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, on bool) (icebath.Stream[nemorelayv1.SwitchEvent], error) {
			return nemorelayv1connect.NewNemoRelayServiceClient(conn).Switch(ctx, &nemorelayv1.SwitchRequest{On: on})
		}, func(_ bool, lines []string, e *nemorelayv1.SwitchEvent) ([]string, *link.Outcome) {
			line := kit.Plain(e.GetLine())
			if e.GetDone() {
				out := link.Judge(e.GetOk(), cmp.Or(line, map[bool]string{true: "NeMo Relay is changed."}[e.GetOk()]), "")
				return lines, &out
			}
			if line != "" {
				lines = append(slices.Clip(lines), line)
			}
			return lines, nil
		})})
	restart := link.Do(c, link.Act[struct{}]{Name: "Restart NeMo Relay", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := runnerv1connect.NewRunnerServiceClient(conn).Control(ctx, &runnerv1.ControlRequest{Name: "nemo-relay", Unit: "runtime", Verb: "restart", RequestId: rand.Text()})
		if done.GetRefusal() != "" {
			return link.Outcome{Tone: link.Broke, Said: kit.Plain(done.GetRefusal()), Detail: kit.Plain(done.GetDone()), Next: kit.Plain(done.GetHint())}, err
		}
		return link.Did(kit.Plain(done.GetDone())), err
	}})
	web := ui.UseInBrowser(c, "Plugins file", "w", "hooks", "nemorelay")

	label := "Turn on"
	if s.GetOn() {
		label = "Turn off"
	}
	commands := []ui.Command{ui.Do(label, "o", turn, !s.GetOn())}
	if turn.Pending() {
		commands = append(commands, ui.Can("Stop", "x", turn.Cancel))
	}
	if s.GetOn() {
		commands = append(commands, ui.Do("Restart", "r", restart, struct{}{}))
	}
	if _, ok := nav.Registry().Area(offKey); ok {
		commands = append(commands, ui.Can("Keep plugins out", "p", func() { nav.Setting(offKey) }))
	}
	if _, ok := nav.Registry().Target("logs"); ok && s.GetLog() != "" && s.GetOn() {
		commands = append(commands, ui.Can("Read its log", "l", func() { nav.Open("logs", s.GetLog()) }))
	}
	commands = append(commands, web)
	ui.UseCommands(c, commands...)

	var steps element.Node
	if turn.Pending() {
		lines := turn.State()
		steps = component.Col(component.Props{FlexShrink: style.Off}, ui.Status(ui.Working, "Working"), ui.Quiet(strings.Join(lines[max(0, len(lines)-5):], "\n"), ui.Prose))
	}
	at := marks[s.GetMark()]
	if at == ui.Plain && (s.GetPhase() == "installing" || s.GetPhase() == "starting") {
		at = ui.Working
	}
	return ui.Show(now, func(*nemorelayv1.StatusResponse) element.Node {
		return component.Col(ui.Filling(component.Props{Gap: 1}), ui.Status(at, kit.Plain(s.GetHeadline())),
			signin.Buttons(false, commands...), steps, ui.Outcome(turn), ui.Outcome(restart),
			component.ScrollView(component.ScrollViewProps{Label: "NeMo Relay", Style: ui.Fill}, standing(words, s)))
	})
})

func standing(words *lang.Language, s *nemorelayv1.Standing) element.Node {
	var facts kit.Facts
	facts.Mark(ui.Attention, "What it can do", s.GetWarning())
	facts.Mark(ui.Attention, "Changes wait", s.GetRestartSaid())
	facts.Add("Runtime", s.GetPhaseSaid(), s.GetWhy(), kit.At(words, s.GetSince()))
	facts.Add("Starts again", kit.At(words, s.GetNextStart()))
	facts.Add("Installed", s.GetInstalledSaid(), s.GetUnsupported())
	facts.Add("Plugins", s.GetPluginsSaid())
	facts.Add("Version", s.GetRelay())
	facts.Add("Plugins file", s.GetPluginsFile())
	parts := []element.Node{ui.Sheet(facts...)}
	if len(s.GetPlugins()) > 0 {
		var plugins kit.Facts
		for _, p := range s.GetPlugins() {
			at := map[string]ui.State{"loaded": ui.Good, "kept_off": ui.Off, "refused": ui.Attention, "off": ui.Off, "not_selected": ui.Off, "failed": ui.Failed}[p.GetState()]
			plugins.Mark(at, kit.Plain(p.GetTitle()), p.GetSaid())
		}
		parts = append(parts, kit.Section("Plugins", ui.Sheet(plugins...)))
	}
	if n := s.GetCounts(); n.GetStarts() > 0 {
		var counts kit.Facts
		count := func(label string, at ui.State, n int32) {
			if n > 0 {
				counts.Mark(at, label, words.Number(n))
			}
		}
		count("Tool calls", ui.Plain, n.GetTools())
		count("Model requests", ui.Plain, n.GetModels()+n.GetStreams())
		count("Refused by a plugin", ui.Attention, n.GetRefusals())
		count("Went on without it", ui.Attention, n.GetFallbacks())
		count("Records lost", ui.Attention, n.GetLost())
		count("Starts", ui.Plain, n.GetStarts())
		count("Ended by itself", ui.Failed, n.GetExits())
		parts = append(parts, kit.Section("Since the server started", ui.Sheet(counts...)))
	}
	if len(s.GetFailures()) > 0 {
		var failures kit.Facts
		for _, f := range slices.Backward(s.GetFailures()) {
			failures.Mark(ui.Failed, kit.Away(words, f.GetAt()), f.GetWhat())
		}
		parts = append(parts, kit.Section("Failures, the newest first", ui.Sheet(failures...)))
	}
	if len(s.GetEventCounts()) > 0 {
		var events kit.Facts
		for _, kind := range slices.Sorted(maps.Keys(s.GetEventCounts())) {
			events.Add(kit.Plain(kind), words.Number(s.GetEventCounts()[kind]))
		}
		parts = append(parts, kit.Section("Events of its plugins", ui.Sheet(events...)))
	}
	return kit.Stack(parts...)
}
