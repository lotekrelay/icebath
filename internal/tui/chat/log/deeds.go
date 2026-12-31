package log

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// deeds is what the commands of the transcript work with.
type deeds struct {
	chat     thread.Chat
	now      link.Talk
	has      bool
	past     bool // An earlier part shows.
	rows     []*row
	on       *row // The row the arrows are on.
	read     func(*row)
	react    func(message int64)
	copy     func(text string)
	aloud    speak.Aloud
	activate func()
}

// spot names a message of a session.
type spot struct {
	profile, session string
	message          int64
}

// prompt is a message of the person to edit, and the most messages of theirs there can be.
type prompt struct {
	spot
	message *sessionsv1.Message
	most    int
}

// editID returns the ID an edit of a message takes, 0 when the model no longer reads the message. prompts are the messages of the person that
// it reads.
//
// This is a workaround. The messages a summary leaves in place are stored again under new IDs, and the server shows them under the old
// one while an edit takes the new one. Their time stays, though the store rounds it to less than a microsecond, so it finds the message
// where the ID does not. A server that gives one ID for both needs none of this.
func editID(prompts []*sessionsv1.Prompt, m *sessionsv1.Message) int64 {
	for _, p := range prompts {
		if p.GetId() == m.GetId() {
			return p.GetId()
		}
	}
	for _, p := range prompts {
		if m.GetTime() != nil && p.GetTime().AsTime().Sub(m.GetTime().AsTime()).Abs() < time.Millisecond {
			return p.GetId()
		}
	}
	return 0
}

// useDeeds is a hook that returns what can be done with the row the arrows are on.
func useDeeds(c *state.Ctx, d deeds) []ui.Command {
	branch := link.Task(c, link.Job[spot, struct{}]{Name: "Branch from here",
		Run: func(ctx context.Context, w *icebath.Client, at spot, _ func(struct{})) (link.Outcome, error) {
			got, err := sessionsv1connect.NewSessionServiceClient(link.ConnOf(ctx, w)).Get(ctx, &sessionsv1.GetRequest{Id: at.session, Profile: at.profile})
			if err != nil {
				return link.Outcome{}, err
			}
			made, err := thread.Branch(ctx, w, got.GetSession(), at.message)
			if err != nil {
				return link.Outcome{}, err
			}
			d.chat.Open(made.GetProfile(), made.GetId())
			return link.Did("This is a branch of the conversation up to there. The first one stays as it is."), nil
		}})
	edit := link.Do(c, link.Act[prompt]{Name: "Edit the message", Call: func(ctx context.Context, conn link.Conn, p prompt) (link.Outcome, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Prompts(ctx, &sessionsv1.PromptsRequest{Id: p.session, Profile: p.profile, Limit: int32(p.most)})
		if err != nil {
			return link.Outcome{}, err
		}
		id := editID(got.GetPrompts(), p.message)
		if id == 0 {
			return link.Judge(false, "A summary took the place of this message, so it cannot be sent again from there.", "Branch from here goes on from this point in a new conversation."), nil
		}
		draft := draftOf(p.message)
		draft.Edits = id
		d.chat.Write(draft)
		return link.Outcome{}, nil
	}})
	on := d.on
	if on == nil {
		return nil
	}
	var asked, answered *sessionsv1.Message
	last := ""
	after := int64(0) // The message that starts the turn after this one, before which a branch from here ends.
	for _, r := range d.rows {
		if r.kind == askedRow {
			if last = r.turn; r.turn == on.turn {
				asked = r.message
			} else if asked != nil && after == 0 {
				after = r.message.GetId()
			}
		}
		if r.turn == on.turn && r.kind == answerRow && r.message != nil {
			answered = r.message
		}
	}
	var all []ui.Command
	add := func(can bool, label, key string, run func()) {
		if can {
			all = append(all, ui.Can(label, key, run))
		}
	}
	does := ""
	switch on.kind {
	case workRow:
		does = map[bool]string{false: "Unfold", true: "Fold"}[on.open]
	case agentRow:
		does = "Open"
	case sideRow:
		if on.side.GetSessionId() != "" {
			does = "Open"
		}
	case moreRow, headRow:
		if on.folds || on.kind == moreRow {
			does = "Read on"
		}
	default:
		if on.folds {
			does = map[bool]string{false: "Unfold", true: "Fold"}[on.open]
		}
	}
	add(does != "", does, "enter", d.activate)
	add(aboutOf(on) != "", "Read all", "o", func() { d.read(on) })
	switch on.kind {
	case callRow:
		add(on.result != nil, "Copy the output", "y", func() { r := contentOf(on.call, on.result, on.dir); d.copy(r.whole()) })
	case noticeRow, sideRow, postRow, thoughtRow, summaryRow, heardRow, saidRow, steerRow, eventRow:
		add(true, "Copy this", "y", func() { d.copy(on.text) })
	}
	add(answered != nil, "Copy the answer", "c", func() { d.copy(answered.GetText()) })
	add(asked != nil, "Copy the question", "u", func() { d.copy(asked.GetText()) })
	mine := d.chat.Mine() && !d.past
	add(asked.GetId() != 0 && mine, "Edit and send again", "e", func() { edit.Run(prompt{spot{profile: d.chat.Profile, session: d.chat.ID}, asked, len(d.rows) + 1}) })
	add(asked.GetId() != 0 && !d.past, "Branch from here", "b", func() { branch.Run(spot{d.chat.Profile, d.chat.ID, after}) })
	add(on.turn == last && last != "" && mine && !d.chat.Busy(), "Try again", "t", func() { d.chat.Say("/retry") })
	target := asked.GetId()
	if on.kind != askedRow && answered.GetId() != 0 {
		target = answered.GetId()
	}
	add(target != 0 && !d.past, "React", "r", func() { d.react(target) })
	switch text := strings.TrimSpace(answered.GetText()); {
	case d.aloud.On:
		add(true, "Stop reading", "l", d.aloud.Stop)
	case text != "":
		add(true, "Read aloud", "l", func() { d.aloud.Read(text) })
	}
	return all
}

// saidBy returns the words of a row, for the links in them.
func saidBy(r *row) string {
	switch {
	case r == nil:
		return ""
	case r.kind == callRow && r.result != nil:
		d := contentOf(r.call, r.result, r.dir)
		return label(r.call).GetPreview() + "\n" + d.whole()
	case r.kind == callRow:
		return label(r.call).GetPreview()
	}
	return r.text
}

// moods are the reactions offered at once. Any other can be typed.
var moods = []string{"👍", "👎", "❤️", "🎉", "😄", "🤔", "👀"}

type reactProps struct {
	chat    thread.Chat
	message int64 // 0 while the dialog is closed.
	close   func()
}

// reaction is what the person puts on a message. An empty emoji takes theirs away.
type reaction struct {
	spot
	emoji string
}

// reactDialog has the person choose a reaction.
var reactDialog = component.New(func(c *state.Ctx, p reactProps) element.Node {
	typed, write := state.UseState(c, "")
	put := link.Do(c, link.Act[reaction]{Name: "React", Inline: true, Done: func(reaction, link.Outcome) { write(""); p.close() },
		Call: func(ctx context.Context, conn link.Conn, r reaction) (link.Outcome, error) {
			request := &agentv1.ReactRequest{SessionId: r.session, Profile: r.profile, MessageId: r.message, RequestId: rand.Text()}
			if r.emoji != "" {
				request.Emoji = &r.emoji
			}
			_, err := agentv1connect.NewAgentServiceClient(conn).React(ctx, request)
			return link.Outcome{}, err
		}})
	send := func(emoji string) { put.Run(reaction{spot{p.chat.Profile, p.chat.ID, p.message}, emoji}) }
	if p.message == 0 {
		return nil
	}
	var buttons []element.Node
	for i, mood := range moods {
		props := component.ButtonProps{Label: mood, OnClick: func(*event.MouseEvent) { send(mood) }, Disabled: put.Pending()}
		props.Key, props.AutoFocus = mood, i == 0
		buttons = append(buttons, component.Button(props))
	}
	field := component.InputProps{}
	field.Label, field.Placeholder, field.Value, field.Width = "Another one", "Another one, then Enter", state.Bind(typed, write), 28
	field.OnSubmit = func(text string) {
		if text = strings.TrimSpace(text); text != "" {
			send(text)
		}
	}
	return ui.Dialog(component.DialogProps{Parts: component.Parts{Title: "React"},
		Open: state.Bind(true, func(open bool) {
			if !open {
				p.close()
			}
		})},
		component.Col(component.Props{Gap: 1, AlignItems: style.Start}, ui.Quiet("The agent sees it with your next message. The same one again takes it away."), component.Row(component.Props{Gap: 1, FlexWrap: style.On}, buttons...), component.Input(field),
			ui.Button(ui.Can("Take mine away", "", func() { send("") }), false), ui.Outcome(put)))
})

// screenSize is the room command output has in the transcript.
type screenSize struct{ columns, rows int }

// reportSize tells the server how much room command output has, for the commands of a session this window holds.
func reportSize(c *state.Ctx, chat thread.Chat, list *state.RefObject[component.ListHandle]) {
	size := state.UseDebounce(c, state.Use(c, state.Select(element.WatchLayout(list), func(l element.Layout) screenSize {
		return screenSize{max(l.Content.W-8, 0), l.Content.H}
	})), 400*time.Millisecond)
	type report struct {
		at   spot
		size screenSize
	}
	send := link.Do(c, link.Act[report]{Name: "Tell the server the size of the window", Call: func(ctx context.Context, conn link.Conn, r report) (link.Outcome, error) {
		_, err := agentv1connect.NewAgentServiceClient(conn).Resize(ctx, &agentv1.ResizeRequest{SessionId: r.at.session, Profile: r.at.profile,
			Columns: int32(r.size.columns), Rows: int32(r.size.rows)})
		if err != nil {
			// The person did not ask for this and can do nothing about it, so the failure has no words. The next size is told again.
			return link.Outcome{Tone: link.Broke, Err: err}, nil
		}
		return link.Outcome{}, nil
	}})
	now := chat.State()
	talk, has := chat.Now()
	// A stored session that only shows is not opened for this.
	mine := has && chat.Talk.Phase() == link.Ready && talk.Live() && now.GetMine() && chat.ID != ""
	pending := send.Pending()
	told := state.UseRef(c, report{})
	state.UseEffect(c, func() state.Cleanup {
		next := report{spot{profile: chat.Profile, session: chat.ID}, size}
		switch {
		case !mine:
			told.Current = report{} // Another window can set its own size meanwhile.
		case pending, next == told.Current, size.columns <= 0, size.rows <= 0:
		case int(now.GetColumns()) != size.columns || int(now.GetRows()) != size.rows:
			told.Current = next
			send.Run(next)
		}
		return nil
	}, state.On(chat.ID, mine, size, pending))
}
