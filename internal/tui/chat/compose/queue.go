package compose

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// waiting returns the messages that wait to be read, in the order they go, with why some are held.
func waiting(chat thread.Chat) ([]*agentv1.Pending, string) {
	now, has := chat.Now()
	if !has {
		return nil, ""
	}
	return now.Queue().GetMessages(), now.Queue().GetHeld()
}

// standing says how a waiting message stands.
func standing(p *agentv1.Pending) (ui.State, string) {
	switch p.GetState() {
	case agentv1.PendingState_PENDING_STATE_STEERING:
		switch {
		case p.GetSubagent() != "":
			return ui.Working, "steering " + p.GetSubagent()
		case len(p.GetReached()) > 0:
			return ui.Working, "steering, read by " + strings.Join(p.GetReached(), " and ")
		}
		return ui.Working, "steering"
	case agentv1.PendingState_PENDING_STATE_HELD:
		if p.GetResult() {
			return ui.Attention, "held result"
		}
		return ui.Attention, "held"
	}
	return ui.Plain, "queued"
}

func one(text string) string { return strings.Join(strings.Fields(text), " ") }

type stripProps struct {
	all  []*agentv1.Pending
	held string
	most int
}

// strip shows the messages that wait above the field, the next one first.
func strip(p stripProps) element.Node {
	if len(p.all) == 0 {
		return nil
	}
	shown := p.all[:min(len(p.all), p.most)]
	var rows []element.Node
	for i, m := range shown {
		at, word := standing(m)
		if m.GetState() == agentv1.PendingState_PENDING_STATE_HELD && p.held != "" && i == slices.IndexFunc(p.all, func(m *agentv1.Pending) bool {
			return m.GetState() == agentv1.PendingState_PENDING_STATE_HELD
		}) {
			word += " because " + strings.TrimSuffix(p.held, ".")
		}
		end := ""
		if i == len(shown)-1 {
			if left := len(p.all) - len(shown); left > 0 {
				end = fmt.Sprintf("and %d more, Alt+Q opens the queue", left)
			} else {
				end = "Alt+Q opens the queue"
			}
		}
		rows = append(rows, component.Row(component.Props{Key: m.GetId(), Gap: 1, MinWidth: style.Zero}, ui.Mark(at), ui.Quiet(word, ui.Line, style.Style{MaxWidth: style.Full / 2, FlexShrink: style.Off}),
			component.Text(one(m.GetText()), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero, Padding: style.Edges{Left: 1}}), ui.Quiet(end, ui.Line, style.Style{FlexShrink: style.Off})))
	}
	return component.Col(component.Props{Label: "Waiting messages", Role: "group", FlexShrink: style.Off}, rows...)
}

// waits reports whether a message for the conversation on screen waits for a model. Only one that has not started keeps any.
func waits(chat thread.Chat) bool { return chat.ID == "" && chat.First.Held != "" }

// waitsForModel shows the message that first-run setup keeps until a model answers, and how to get it back. The steps of setup say what
// happens with it while they are on screen.
func waitsForModel(chat thread.Chat) element.Node {
	if !waits(chat) {
		return nil
	}
	at, why := ui.Working, element.Node(ui.Quiet("kept until a model answers", ui.Line, style.Style{FlexShrink: style.Off, Padding: style.Edges{Right: 1}}))
	if chat.First.Due && opening(chat) {
		at, why = ui.Plain, nil
	}
	return component.Row(component.Props{Label: "Kept message", Role: "group", Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, ui.Mark(at), why,
		component.Text(one(chat.First.Held), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}),
		ui.Quiet("Alt+Q takes it back", ui.Line, style.Style{FlexShrink: style.Off}))
}

// takeBack puts the message that waits for a model back into the field, before what is written there.
func (w writing) takeBack() {
	back, now := w.chat.TakeBack(), w.get()
	if back.Empty() {
		return
	}
	if !now.Empty() {
		if slices.ContainsFunc(now.Folds, func(f thread.Fold) bool { return strings.Contains(back.Text, f.Label) }) {
			back = thread.Draft{Text: back.Full()} // Two pastes with one label would stand for the same text.
		}
		back.Text, back.Folds = back.Text+"\n\n"+now.Text, append(slices.Clone(back.Folds), now.Folds...)
	}
	w.set(back)
	w.chat.Field.Current.Focus()
}

// Queue is the panel of the messages that wait.
func Queue() element.Node { return queueView() }

// moving names a message and the place it goes to.
type moving struct {
	id string
	to int
}

var queueView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	all, held := waiting(chat)
	list := state.UseRef(c, component.ListHandle{})
	chosen, choose := state.UseState(c, chat.About)
	place := state.UseRef(c, 0)
	id, profile := chat.ID, chat.Profile

	remove := link.Do(c, link.Act[string]{Name: "Take the message out", Inline: true, Call: func(ctx context.Context, conn link.Conn, message string) (link.Outcome, error) {
		_, err := agentv1connect.NewAgentServiceClient(conn).RemoveQueued(ctx, &agentv1.RemoveQueuedRequest{SessionId: id, Profile: profile, Id: message, RequestId: rand.Text()})
		return link.Outcome{}, err
	}})
	move := link.Do(c, link.Act[moving]{Name: "Move the message", Inline: true, Call: func(ctx context.Context, conn link.Conn, m moving) (link.Outcome, error) {
		_, err := agentv1connect.NewAgentServiceClient(conn).MoveQueued(ctx, &agentv1.MoveQueuedRequest{SessionId: id, Profile: profile, Id: m.id, To: int32(m.to)})
		return link.Outcome{}, err
	}})
	steer := link.Do(c, link.Act[string]{Name: "Steer with the message", Inline: true, Call: func(ctx context.Context, conn link.Conn, message string) (link.Outcome, error) {
		_, err := agentv1connect.NewAgentServiceClient(conn).SteerQueued(ctx, &agentv1.SteerQueuedRequest{SessionId: id, Profile: profile, Id: message, RequestId: rand.Text()})
		return link.Outcome{}, err
	}})
	release := link.Do(c, link.Act[struct{}]{Name: "Send the held messages", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := agentv1connect.NewAgentServiceClient(conn).ReleaseQueue(ctx, &agentv1.ReleaseQueueRequest{SessionId: id, Profile: profile, RequestId: rand.Text()})
		return link.Did(done.GetSaid()), err
	}})
	clear := link.Do(c, link.Act[struct{}]{Name: "Clear the queue", Inline: true,
		Ask: func(struct{}) *link.Question {
			return &link.Question{Title: "Clear the queue?", Text: fmt.Sprintf("%s will not be sent.", count(len(all), "waiting message")), Yes: "Clear", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).ClearQueue(ctx, &agentv1.ClearQueueRequest{SessionId: id, Profile: profile})
			return link.Did(done.GetSaid()), err
		}})

	// The choice stays at its place when its message goes.
	at := slices.IndexFunc(all, func(m *agentv1.Pending) bool { return m.GetId() == chosen })
	if at < 0 {
		at = max(0, min(place.Current, len(all)-1))
	}
	state.UseLayoutEffect(c, func() state.Cleanup { place.Current = at; return nil }, state.On(at))

	// Each press moves a message on from where it is going, also before the server has said that it got there.
	goal, head := state.UseState(c, moving{})
	aim, sent := state.UseRef(c, moving{}), state.UseRef(c, moving{})
	stands := slices.IndexFunc(all, func(m *agentv1.Pending) bool { return m.GetId() == goal.id }) + 1
	travel := state.UseEffectEvent(c, func() {
		if goal.id == "" || move.Pending() {
			return
		}
		out, over := move.Outcome()
		switch {
		case stands > 0 && sent.Current != goal && (sent.Current.id != "" || stands != goal.to):
			sent.Current = goal
			move.Run(goal)
		case stands == 0, stands == goal.to, over && !out.OK():
			aim.Current, sent.Current = moving{}, moving{}
			head(moving{})
		}
	})
	state.UseEffect(c, func() state.Cleanup { travel(); return nil }, state.On(goal, stands, move.Pending()))

	var outcomes []element.Node
	for _, out := range []element.Node{ui.Outcome(remove), ui.Outcome(move), ui.Outcome(steer), ui.Outcome(release), ui.Outcome(clear)} {
		if out != nil {
			outcomes = append(outcomes, out)
		}
	}
	var went element.Node
	if len(outcomes) > 0 {
		went = component.Col(component.Props{FlexShrink: style.Off}, outcomes...)
	}
	if len(all) == 0 {
		why := "A message you send while a reply runs can wait here until the reply is done."
		return component.Col(ui.Filling(component.Props{Gap: 1}), component.Col(component.Props{FlexShrink: style.Off}, ui.Empty("Nothing waits", why, ui.Can("Write a message", "w", chat.Field.Current.Focus))), went)
	}
	now := all[at]
	first := slices.IndexFunc(all, func(m *agentv1.Pending) bool { return m.GetState() != agentv1.PendingState_PENDING_STATE_STEERING })
	edit := ui.Can("Edit", "e", func() { chat.Write(thread.Draft{Text: now.GetText(), Queued: now.GetId()}) })
	edit.Disabled = now.GetResult()
	spot := at + 1
	if goal.id == now.GetId() {
		spot = goal.to
	}
	shift := func(by int) func() {
		return func() {
			from := at + 1
			if aim.Current.id == now.GetId() {
				from = aim.Current.to
			}
			choose(now.GetId())
			aim.Current = moving{now.GetId(), min(max(from+by, first+1), len(all))}
			head(aim.Current)
		}
	}
	up, down := ui.Can("Earlier", "[", shift(-1)), ui.Can("Later", "]", shift(1))
	up.Disabled = first < 0 || at < first || spot <= first+1
	down.Disabled = first < 0 || at < first || spot >= len(all)
	push := ui.Do("Steer now", "s", steer, now.GetId())
	push.Disabled = push.Disabled || now.GetState() == agentv1.PendingState_PENDING_STATE_STEERING || now.GetResult() || !chat.Busy()
	commands := []ui.Command{edit, ui.Do("Take out", "x", remove, now.GetId()), up, down, push}
	if held != "" || slices.ContainsFunc(all, func(m *agentv1.Pending) bool { return m.GetState() == agentv1.PendingState_PENDING_STATE_HELD }) {
		commands = append(commands, ui.Do("Send the held now", "r", release, struct{}{}))
	}
	commands = append(commands, ui.Do("Clear", "shift+x", clear, struct{}{}))
	// Only the last thing done says how it went.
	for i := range commands {
		run := commands[i].Run
		commands[i].Run = func() {
			remove.Clear()
			move.Clear()
			steer.Clear()
			release.Clear()
			clear.Clear()
			run()
		}
	}
	var why element.Node
	if held != "" {
		why = ui.Status(ui.Attention, "Held because "+strings.TrimSuffix(held, ".")+".")
	}
	props := component.ListProps[*agentv1.Pending]{Ref: list, Label: "Waiting messages", Items: all, ItemKey: (*agentv1.Pending).GetId, ItemText: (*agentv1.Pending).GetText,
		Selected: state.Bind(now.GetId(), choose), OnActivate: func(component.Entry[*agentv1.Pending]) {
			if !edit.Disabled {
				edit.Run()
			}
		},
		Render: func(e component.Entry[*agentv1.Pending]) element.Node {
			how, word := standing(e.Item)
			return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(how), component.Text(one(e.Item.GetText()), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}),
				ui.Quiet(word, ui.Line, style.Style{FlexShrink: style.Off, MaxWidth: style.Full / 2}))
		}}
	props.Style = listed(len(all))
	return component.Col(ui.Filling(component.Props{Gap: 1}), why, arrive(arriving{list, component.List(props)}), commandRow(commands), went,
		component.ScrollView(component.ScrollViewProps{Label: "The whole message", Style: ui.Fill}, component.Text(now.GetText(), ui.Prose)))
})

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
