package sessions

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// promptsMost is how many of the user's newest messages the server numbers for /rewind, and how many it returns in full.
const promptsMost = 500

// prompt is a message that the user sent.
type prompt struct {
	entry  *sessionsv1.TimelineEntry
	number int                // The message's number in /rewind, or 0 if it is in an earlier part of the conversation
	full   *sessionsv1.Prompt // The complete message, or nil if it is no longer in the model's context
}

// key returns the prompt's key in a list.
func (p prompt) key() string { return strconv.FormatInt(p.entry.GetMessage(), 10) }

// text returns the prompt's complete text, or its preview if the complete text is not available.
func (p prompt) text() string { return kit.Or(p.full.GetText(), p.entry.GetPreview()) }

// prompts are the user's messages in a conversation, oldest first.
type prompts struct {
	session *sessionsv1.Session
	all     []prompt
}

// readPrompts reads the user's messages in a session's whole conversation.
func readPrompts(ctx context.Context, env *kit.Env, at sessionProps) (*prompts, error) {
	entries, err := timeline(ctx, env, at)
	if err != nil {
		return nil, err
	}
	sent, err := stored(env).Prompts(ctx, &sessionsv1.PromptsRequest{Id: at.id, Profile: at.profile, Limit: promptsMost})
	if err != nil {
		return nil, err
	}
	got, err := stored(env).Get(ctx, &sessionsv1.GetRequest{Id: at.id, Profile: at.profile})
	if err != nil {
		return nil, err
	}
	full := map[int64]*sessionsv1.Prompt{}
	for _, p := range sent.GetPrompts() {
		full[p.GetId()] = p
	}
	numbers := numbered(got.GetMessages())
	out := &prompts{session: got.GetSession()}
	for _, e := range entries {
		out.all = append(out.all, prompt{entry: e, number: numbers[e.GetMessage()], full: full[e.GetMessage()]})
	}
	return out, nil
}

// timeline reads all prompts in a conversation, page by page.
func timeline(ctx context.Context, env *kit.Env, at sessionProps) ([]*sessionsv1.TimelineEntry, error) {
	var all []*sessionsv1.TimelineEntry
	for after := int64(0); ; {
		page, err := stored(env).Timeline(ctx, &sessionsv1.TimelineRequest{Id: at.id, Profile: at.profile, After: after})
		if err != nil {
			return nil, err
		}
		all = append(all, page.GetEntries()...)
		if !page.GetMore() || page.GetNext() <= after {
			return all, nil
		}
		after = page.GetNext()
	}
}

// numbered returns the user's message numbers in /history and /rewind, by message ID. The server numbers the messages that the session
// shows, starting with the oldest. If there are more than promptsMost, it numbers only the newest messages.
func numbered(shown []*sessionsv1.Message) map[int64]int {
	var ids []int64
	for _, m := range shown {
		if m.GetRole() == sessionsv1.Role_ROLE_USER && !m.GetRemoved() && m.GetDisplay() != "hidden" && m.GetDisplay() != "extension_card" {
			ids = append(ids, m.GetId())
		}
	}
	ids = ids[max(len(ids)-promptsMost, 0):]
	out := make(map[int64]int, len(ids))
	for i, id := range ids {
		out[id] = i + 1
	}
	return out
}

// sentProps are the props for sent.
type sentProps struct {
	sessionProps
	at *place
}

// sent lists the user's messages in a session, with the actions for going back to each message.
var sent = component.New(func(c *state.Ctx, props sentProps) element.Node {
	env := kit.Use(c)
	chat := kit.UseSession(c)
	selected := props.at.sent
	read := kit.UseQuery(c, func(ctx context.Context) (*prompts, error) {
		return readPrompts(ctx, env, props.sessionProps)
	}, props.sessionProps)
	useChanged(c, props.id, read.Reload)
	state.UseEffect(c, func() state.Cleanup {
		if read.Value == nil || len(read.Value.all) == 0 {
			return nil
		}
		all := read.Value.all
		if slices.ContainsFunc(all, func(p prompt) bool { return p.key() == selected.Get() }) {
			return nil
		}
		at := all[len(all)-1]
		for _, p := range all {
			if props.at.number > 0 && p.number == props.at.number {
				at = p
			}
		}
		selected.Set(at.key())
		return nil
	}, state.On(read.Value))
	return kit.Body(kit.BodyProps{
		About: kit.T("These are the messages you sent, oldest first. Going back to a message removes it and everything after it from the session."),
		Plain: true, Group: kit.T("This session"),
		Actions: []kit.Action{
			{Label: kit.T("Undo last message"), Key: "z", Hidden: props.id != chat.ID, Tone: style.Danger,
				Disabled: read.Value == nil || len(read.Value.all) == 0,
				Confirm:  kit.T("Take back your last message and its reply?"),
				Do: func() {
					env.Send("/undo")
					env.Home()
				}},
			{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
		},
	}, kit.Load(read, func(r *prompts) element.Node {
		if len(r.all) == 0 {
			return kit.Empty(kit.T("You have not sent a message in this session yet."))
		}
		return promptTable(promptTableProps{sessionProps: props.sessionProps, read: r, selected: selected, chat: chat.ID == props.id, reload: read.Reload})
	}))
})

// promptTableProps are the props for promptTable.
type promptTableProps struct {
	sessionProps
	read     *prompts
	selected *state.Store[string]
	chat     bool // The chat shows this session
	reload   func()
}

// promptTable lists the user's messages and shows the selected message's complete text.
var promptTable = component.New(func(c *state.Ctx, props promptTableProps) element.Node {
	env := kit.Use(c)
	selected := state.Use(c, props.selected.Binding())
	var current *prompt
	for i := range props.read.all {
		if props.read.all[i].key() == selected.Get() {
			current = &props.read.all[i]
		}
	}
	table := kit.Table(kit.TableProps[prompt]{
		Label: kit.T("Your messages"), Items: props.read.all, Key: prompt.key, Selected: selected, NoSort: true,
		OnOpen: func(p prompt) {
			env.Push(kit.T("Transcript"), kit.Body(kit.BodyProps{},
				transcript(startingAt(props.sessionProps, p.entry.GetMessage(), 0))))
		},
		Actions: func(p prompt) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Edit and resend"), Key: "e", Primary: true, Disabled: p.full == nil || p.full.GetMedia(),
					Do: func() { rewind(env, props.sessionProps, p, props.reload) }},
				{Label: kit.T("Take back"), Key: "u", Tone: style.Danger, Disabled: p.full == nil,
					Confirm: kit.T("Remove this message and everything after it from the session? Nothing is sent in its place."),
					Run: func(ctx context.Context) error {
						return edit(ctx, env, &agentv1.EditRequest{
							SessionId: props.id, Profile: props.profile, MessageId: p.entry.GetMessage(), RequestId: newRequest(),
						}, props.reload)
					}},
				{Label: kit.T("Branch before it"), Key: "b", Do: func() {
					if props.chat && p.number > 0 {
						env.Send("/rewind clone " + strconv.Itoa(p.number))
						env.Home()
						return
					}
					branch(env, props.read.session, p.entry.GetMessage())
				}},
				{Label: kit.T("Copy"), Key: "y", Do: func() { env.Copy(p.text()) }},
			}
		},
		Columns: []kit.Column[prompt]{
			{Title: kit.T("No."), Width: 5, Align: style.End, Text: func(p prompt) string {
				if p.number == 0 {
					return "-"
				}
				return strconv.Itoa(p.number)
			}},
			{Title: kit.T("Message"), Width: style.Fr(1), Text: func(p prompt) string { return p.entry.GetPreview() }},
			{Title: kit.T("Sent"), Width: 16, Quiet: true, Text: func(p prompt) string { return ago(p.entry.GetTime()) }},
		},
	})
	var beside element.Node
	if current != nil {
		beside = kit.Panel(promptTitle(*current), component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
			component.Selectable(component.SelectableProps{}, component.Text(current.text()))))
	}
	return kit.Split("sent-messages", 0.6, focused(table), beside)
})

// promptTitle returns the title for the text beside the table.
func promptTitle(p prompt) string {
	switch {
	case p.full.GetMedia():
		return kit.T("This message has a picture, so you cannot edit it")
	case p.full == nil:
		return kit.T("Summarized, or in an earlier part")
	}
	return kit.T("Message %d", p.number)
}

// rewind asks for a new text to send instead of a message.
func rewind(env *kit.Env, at sessionProps, p prompt, done func()) {
	env.Ask(kit.T("Edit and resend the message"), kit.FormProps{
		Message: &agentv1.EditRequest{SessionId: at.id, Profile: at.profile, MessageId: p.entry.GetMessage(), Text: p.full.GetText()},
		Only:    []string{"text", "interrupted", "heard"}, Lines: []string{"text"}, Yes: kit.T("Go back and send"),
		Labels: map[string]string{
			"text": kit.T("New text"), "interrupted": kit.T("You cut off a spoken reply"), "heard": kit.T("The part you heard"),
		},
		Hints: map[string]string{
			"text":        kit.T("It replaces the message and everything after it. If you leave it empty, nothing is sent."),
			"interrupted": kit.T("Tells the agent that you stopped it while it was speaking."),
			"heard":       kit.T("Only used when you cut off a spoken reply."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			return edit(ctx, env, m.(*agentv1.EditRequest), done)
		},
	})
}

// edit takes a session back to a message. If the request has a new text, the chat shows the reply to it. Otherwise edit shows how many
// messages were removed, and how to restore the files that the replies changed.
func edit(ctx context.Context, env *kit.Env, request *agentv1.EditRequest, done func()) error {
	answer, err := agent(env).Edit(ctx, request)
	if err != nil {
		return err
	}
	removed := kit.N(answer.GetRemoved(), "%d message was removed from the session.", "%d messages were removed from the session.", answer.GetRemoved())
	if strings.TrimSpace(request.GetText()) != "" {
		env.Notify(style.Success, kit.T("The new text was sent"), removed)
		env.OpenSession(request.GetSessionId(), request.GetProfile())
		return nil
	}
	done()
	hint := answer.GetUndoHint()
	if hint.GetText() == "" {
		env.Notify(style.Success, kit.T("Taken back"), removed)
		return nil
	}
	files := make([]element.Node, len(hint.GetFiles()))
	for i, file := range hint.GetFiles() {
		files[i] = component.Text(file)
	}
	env.Show(kit.T("Taken back"), component.Col(component.Props{Gap: 1}, component.Text(removed), component.Text(hint.GetText()),
		kit.Section(kit.T("Files changed by the replies"), files...)))
	return nil
}
