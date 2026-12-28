package sessions

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// previewLines and previewRunes limit a message's text in a list.
const (
	previewLines = 5
	previewRunes = 600
)

// roleOf returns the label and color for a message's author.
func roleOf(m *sessionsv1.Message) (string, style.Tone) {
	if m.GetSummary() {
		return kit.T("Summary"), style.Warning
	}
	switch m.GetRole() {
	case sessionsv1.Role_ROLE_USER:
		if m.GetDisplay() == "steer" {
			return kit.T("You, while it was working"), style.Primary
		}
		return kit.T("You"), style.Primary
	case sessionsv1.Role_ROLE_ASSISTANT:
		return kit.T("Agent"), style.Success
	case sessionsv1.Role_ROLE_TOOL:
		return kit.T("Tool"), style.Secondary
	case sessionsv1.Role_ROLE_SYSTEM:
		return kit.T("System"), style.Neutral
	}
	return kit.T("Message"), style.Neutral
}

// wordsOf returns a message's readable text.
func wordsOf(m *sessionsv1.Message) string {
	return strings.TrimSpace(kit.Or(m.GetShown(), m.GetResult().GetText(), m.GetText()))
}

// callText describes a tool call.
func callText(call *sessionsv1.ToolCall) string {
	var said []string
	for _, l := range call.GetLabels() {
		said = append(said, strings.TrimSpace(l.GetText()+" "+line(l.GetPreview())))
	}
	if len(said) == 0 {
		return call.GetName()
	}
	return strings.Join(said, ", ")
}

// marksOf lists a message's special properties, for example that it failed or was taken back.
func marksOf(m *sessionsv1.Message) string {
	var marks []string
	add := func(on bool, said string) {
		if on {
			marks = append(marks, said)
		}
	}
	add(m.GetFailed(), kit.T("failed"))
	add(m.GetRemoved(), kit.T("taken back"))
	add(m.GetCompacted(), kit.T("summarized"))
	add(m.GetTruncated(), kit.T("cut short"))
	add(m.GetModelOnly(), kit.T("for the model only"))
	add(m.GetDisplay() == "hidden", kit.T("hidden"))
	add(m.GetRefused() != "", kit.T("refused by the model"))
	n := len(m.GetMedia())
	add(n > 0, kit.N(n, "%d picture", "%d pictures", n))
	if n := m.GetCompactedMessages(); n > 0 {
		marks = append(marks, kit.N(n, "replaces %d message", "replaces %d messages", n))
	}
	return strings.Join(marks, ", ")
}

// short returns the beginning of a text, cut to the length limits for a list.
func short(said string) string {
	lines := strings.Split(strings.TrimSpace(said), "\n")
	cut := len(lines) > previewLines
	if cut {
		lines = lines[:previewLines]
	}
	runes := []rune(strings.Join(lines, "\n"))
	if len(runes) > previewRunes {
		runes, cut = runes[:previewRunes], true
	}
	if cut {
		return strings.TrimRight(string(runes), " \n") + " ..."
	}
	return string(runes)
}

// messageRow draws a message in a list.
func messageRow(e component.Entry[*sessionsv1.Message]) element.Node {
	m := e.Item
	who, tone := roleOf(m)
	var calls []element.Node
	for _, call := range m.GetToolCalls() {
		calls = append(calls, component.Text("→ "+callText(call), style.Style{TextWrap: style.WrapTruncate}))
	}
	var said element.Node
	if words := short(wordsOf(m)); words != "" {
		said = component.Text(words)
	} else if len(calls) == 0 {
		said = kit.Quiet(kit.T("No text."))
	}
	return component.Col(component.Props{Padding: style.Edges{Bottom: 1}},
		component.Row(component.Props{Gap: 1},
			kit.Badge(who, tone), kit.Quiet(sum(m.GetToolName(), when(m.GetTime()), marksOf(m)))),
		said, element.Fragment(calls...),
	)
}

// messagesProps are the props for messages.
type messagesProps struct {
	sessionProps
	items    []*sessionsv1.Message
	selected *state.Store[string]
	end      bool    // Starts at the newest message
	first    []int64 // Message IDs to select first, in order of preference
}

// keyOf returns a message's key in a list.
func keyOf(m *sessionsv1.Message) string {
	return strconv.FormatInt(m.GetId(), 10) + "/" + m.GetUid()
}

// start returns the message to select when nothing is selected.
func (p messagesProps) start() *sessionsv1.Message {
	for _, id := range p.first {
		for _, m := range p.items {
			if id > 0 && m.GetId() == id {
				return m
			}
		}
	}
	if p.end {
		return p.items[len(p.items)-1]
	}
	return p.items[0]
}

// messages lists a session's messages. Enter opens the complete message, and the other keys act on the selected message.
var messages = component.New(func(c *state.Ctx, props messagesProps) element.Node {
	env := kit.Use(c)
	selected := state.Use(c, props.selected.Binding())
	state.UseEffect(c, func() state.Cleanup {
		if len(props.items) > 0 && !slices.ContainsFunc(props.items, func(m *sessionsv1.Message) bool { return keyOf(m) == props.selected.Get() }) {
			props.selected.Set(keyOf(props.start()))
		}
		return nil
	}, state.On(props.items))
	var current *sessionsv1.Message
	for _, m := range props.items {
		if keyOf(m) == selected.Get() {
			current = m
		}
	}
	open := func(m *sessionsv1.Message) {
		who, _ := roleOf(m)
		env.Push(who, message(messageProps{sessionProps: props.sessionProps, listed: m}))
	}
	actions := []kit.Action{
		{Label: kit.T("View message"), Key: "o", Disabled: current == nil, Do: func() { open(current) }},
		{Label: kit.T("Copy"), Key: "y", Disabled: current == nil, Do: func() { copyWhole(env, props.sessionProps, current) }},
		{Label: kit.T("Branch before it"), Key: "b", Disabled: current.GetId() == 0, Do: func() {
			env.Go(kit.T("Branch the session"), func(ctx context.Context) error { return branchBefore(ctx, env, props.sessionProps, current.GetId()) })
		}},
	}
	kit.UseActions(c, kit.T("Message"), actions...)
	if len(props.items) == 0 {
		return kit.Empty(kit.T("There are no messages here."))
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		component.List(component.ListProps[*sessionsv1.Message]{
			Collection: component.Collection[*sessionsv1.Message]{
				Props: component.Props{Label: kit.T("Messages"), Style: kit.Fill}, Items: props.items, ItemKey: keyOf, ItemText: wordsOf,
				Selected: selected, FollowEnd: props.end, ScrollMargin: 1,
				OnActivate: func(e component.Entry[*sessionsv1.Message]) { open(e.Item) },
			},
			Render: messageRow,
			RowHeight: func(m *sessionsv1.Message, width int) int {
				return 3 + min(len(wordsOf(m))/max(width, 1), previewLines)
			},
		}),
		kit.Buttons(actions...),
	)
})

// branchBefore looks up a session and asks for a branch title. The branch ends right before the given message, or has every message if
// before is zero.
func branchBefore(ctx context.Context, env *kit.Env, at sessionProps, before int64) error {
	found, err := stored(env).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: at.id, Profile: at.profile})
	if err != nil {
		return err
	}
	branch(env, found.GetSession(), before)
	return nil
}

// whole reads a complete message, which a list may have cut short.
func whole(ctx context.Context, env *kit.Env, at sessionProps, id int64) (*sessionsv1.ExpandResponse, error) {
	return stored(env).Expand(ctx, &sessionsv1.ExpandRequest{Id: at.id, Profile: at.profile, Message: id, Lineage: true})
}

// copyWhole copies a message's complete text to the clipboard.
func copyWhole(env *kit.Env, at sessionProps, m *sessionsv1.Message) {
	env.Go(kit.T("Copy the message"), func(ctx context.Context) error {
		if m.GetTruncated() {
			answer, err := whole(ctx, env, at, m.GetId())
			if err != nil {
				return err
			}
			if answer.GetMessage() != nil {
				m = answer.GetMessage()
			}
		}
		env.Copy(wordsOf(m))
		return nil
	})
}

// messageProps are the props for message.
type messageProps struct {
	sessionProps
	listed *sessionsv1.Message // The list's copy of the message
}

// message is the page for a single message and shows everything about it.
var message = component.New(func(c *state.Ctx, props messageProps) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.ExpandResponse, error) {
		return whole(ctx, env, props.sessionProps, props.listed.GetId())
	}, props.id, props.listed.GetId())
	m := props.listed
	var note element.Node
	switch {
	case read.Value.GetMessage() != nil:
		m = read.Value.GetMessage()
	case read.Err != nil:
		note = kit.Banner(style.Warning, kit.Said(read.Err))
	case !read.Pending:
		note = kit.Banner(style.Warning, kit.T("The transcript no longer shows this message. This is the copy from the list."))
	}
	return kit.Body(kit.BodyProps{
		Scroll: true,
		Actions: []kit.Action{
			{Label: kit.T("Copy"), Key: "y", Do: func() { env.Copy(wordsOf(m)) }},
			{Label: kit.T("Open the session"), Key: "o", Do: openSession(env, props.id, props.profile)},
		},
	}, note, element.Fragment(contents(m)...))
})

// contents returns a message's parts in display order.
func contents(m *sessionsv1.Message) []element.Node {
	who, tone := roleOf(m)
	out := []element.Node{component.Row(component.Props{Gap: 1},
		kit.Badge(who, tone), kit.Quiet(sum(m.GetToolName(), when(m.GetTime()), marksOf(m))))}
	section := func(title string, node element.Node) {
		if node != nil {
			out = append(out, kit.Section(title, node))
		}
	}
	if why := kit.Or(m.GetResult().GetError(), m.GetRefused()); why != "" {
		out = append(out, kit.Banner(style.Danger, why))
	}
	for _, media := range m.GetMedia() {
		if len(media.GetData()) > 0 {
			out = append(out, kit.Picture(media.GetData(), media.GetMimeType(), style.Style{Height: 14}))
		}
	}
	if think := strings.TrimSpace(kit.Or(m.GetShownReasoning(), m.GetReasoning())); think != "" {
		section(kit.T("Reasoning"), kit.Quiet(think))
	}
	switch words := wordsOf(m); {
	case words == "":
	case m.GetResult().GetKind() == toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF && m.GetShown() != "":
		section(kit.T("Changes"), component.DiffView(component.DiffViewProps{Patch: m.GetShown()}))
	case m.GetRole() == sessionsv1.Role_ROLE_ASSISTANT || m.GetSummary():
		out = append(out, component.Markdown(component.MarkdownProps{Content: words}))
	default:
		out = append(out, component.Selectable(component.SelectableProps{}, component.Text(words)))
	}
	for _, call := range m.GetToolCalls() {
		section(callText(call), component.CodeBlock(component.CodeBlockProps{
			Code: indented(kit.Or(call.GetShown(), call.GetArguments())), Language: "json",
		}))
	}
	if sent := strings.TrimSpace(m.GetSent()); sent != "" && sent != wordsOf(m) {
		section(kit.T("Text sent to the model"), component.Selectable(component.SelectableProps{}, component.Text(sent)))
	}
	section(kit.T("Everything the server knows"), kit.Detail(kit.DetailProps{Message: m, Skip: []string{
		"text", "shown", "sent", "reasoning", "shown_reasoning", "media", "carriers", "tool_calls", "result.text", "result.diff", "result.data",
	}}))
	return out
}

// indented formats JSON over several lines and returns any other text unchanged.
func indented(raw string) string {
	var out strings.Builder
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		return raw
	}
	pretty := json.NewEncoder(&out)
	pretty.SetEscapeHTML(false)
	pretty.SetIndent("", "  ")
	if pretty.Encode(value) != nil {
		return raw
	}
	return strings.TrimSpace(out.String())
}
