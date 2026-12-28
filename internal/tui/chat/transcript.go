package chat

import (
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// line is a single transcript item: a message with its tool results, a notice, a note from the client, the reply in progress, or
// the last reply's failure.
type line struct {
	key     string
	index   int            // Index in the session's entries, or -1
	entry   *icebath.Entry // A message or a notice from the session
	results []*sessionsv1.Message
	latest  []bool
	note    *Note
	draft   string
	think   string
	failed  *failure
}

// failure explains why a reply did not finish, with the available remedies.
type failure struct {
	words    string
	remedies []*agentv1.Remedy
}

// lines returns the transcript's items in order.
func lines(t *icebath.Transcript, notes []Note) []line {
	entries := t.Entries()
	out := make([]line, 0, len(entries)+len(notes)+2)
	next := 0
	said := func(upTo int) {
		for next < len(notes) && notes[next].At <= upTo {
			out = append(out, line{key: "note:" + strconv.Itoa(next), index: -1, note: &notes[next]})
			next++
		}
	}
	for i := range entries {
		said(i)
		e := &entries[i]
		m := e.Message
		switch {
		case m == nil:
			out = append(out, line{key: "notice:" + strconv.Itoa(i), index: i, entry: e})
			continue
		case m.GetRole() == sessionsv1.Role_ROLE_TOOL && e.Answered:
			continue // The result shows with its tool call.
		case m.GetModelOnly() || m.GetRemoved():
			continue
		}
		l := line{key: "message:" + strconv.Itoa(i) + ":" + strconv.FormatInt(m.GetId(), 10), index: i, entry: e}
		for call, at := range e.Results {
			var result *sessionsv1.Message
			if at >= 0 && at < len(entries) {
				result = entries[at].Message
			}
			l.results = append(l.results, result)
			l.latest = append(l.latest, t.Latest(i, call))
		}
		out = append(out, l)
	}
	said(len(entries) + 1<<30)
	if words, thought := t.Draft(); words != "" || thought != "" {
		out = append(out, line{key: "draft", index: -1, draft: words, think: thought})
	}
	switch {
	case t.SignIn() != nil:
		out = append(out, line{key: "failed", index: -1, failed: &failure{t.SignIn().GetWords(), t.SignIn().GetRemedies()}})
	case t.Exhausted() != nil:
		out = append(out, line{key: "failed", index: -1, failed: &failure{t.Exhausted().GetWords(), t.Exhausted().GetRemedies()}})
	case t.Failure() != nil:
		out = append(out, line{key: "failed", index: -1, failed: &failure{t.Failure().GetMessage(), t.Failure().GetRemedies()}})
	}
	return out
}

type transcriptProps struct {
	ctrl *Controller
}

// transcript shows the session's messages with their tool results, the notices between them, and the reply in progress.
var transcript = component.New(func(c *state.Ctx, props transcriptProps) element.Node {
	theme := state.Use(c, app.Theme)
	state.Use(c, props.ctrl.rev)
	notes := state.Use(c, props.ctrl.notes)
	t := props.ctrl.Transcript()
	all := lines(t, notes)
	if len(all) == 0 {
		return welcome(props.ctrl)
	}
	progress := t.Progress()
	return component.List(component.ListProps[line]{
		Collection: component.Collection[line]{
			Props:     component.Props{ID: "transcript", Label: kit.T("Conversation"), Style: kit.Fill},
			Items:     all,
			ItemKey:   func(l line) string { return l.key },
			ItemText:  lineText,
			FollowEnd: true,
			OnActivate: func(e component.Entry[line]) {
				if e.Item.entry != nil && e.Item.entry.Message != nil {
					props.ctrl.env.Push(kit.T("Message"), messageDetail(detailProps{ctrl: props.ctrl, line: e.Item}))
				}
			},
		},
		Render: func(e component.Entry[line]) element.Node {
			return component.Box(component.Props{Padding: style.Edges{Left: 1, Right: 1, Bottom: 1}},
				renderLine(props.ctrl, theme, e.Item, progress))
		},
	})
})

// lineText returns an item's text for the list's search.
func lineText(l line) string {
	switch {
	case l.note != nil:
		return l.note.Text
	case l.entry != nil && l.entry.Message != nil:
		return l.entry.Message.GetText()
	case l.entry != nil:
		return l.entry.Notice
	}
	return l.draft
}

// renderLine draws a single transcript item.
func renderLine(ctrl *Controller, theme style.Theme, l line, progress map[string]*agentv1.Progress) element.Node {
	quiet := style.Style{Ink: style.Ink{FG: theme.FGSecondary}}
	switch {
	case l.failed != nil:
		return failureCard(ctrl, l.failed)
	case l.note != nil:
		return noteCard(ctrl, theme, l.note)
	case l.draft != "" || l.think != "":
		var thought element.Node
		if l.think != "" {
			thought = component.Text(tail(l.think, 4), quiet, style.Style{Ink: style.Ink{Attrs: style.Italic}})
		}
		return component.Col(component.Props{}, thought,
			component.Markdown(component.MarkdownProps{Content: l.draft, Streaming: true}))
	case l.entry.Message == nil:
		return notice(theme, l.entry)
	}
	m := l.entry.Message
	switch m.GetRole() {
	case sessionsv1.Role_ROLE_USER:
		return userMessage(theme, l.entry)
	case sessionsv1.Role_ROLE_TOOL:
		// A result without its call in the transcript, for example after a compaction.
		return component.Col(component.Props{},
			component.Text("● "+kit.Or(m.GetToolName(), kit.T("Tool result")), style.Style{Ink: style.Ink{FG: theme.FGSecondary}}),
			resultBody(theme, m, true))
	case sessionsv1.Role_ROLE_SYSTEM:
		return component.Text(m.GetText(), quiet)
	}
	var parts []element.Node
	if thought := kit.Or(m.GetShownReasoning(), m.GetReasoning()); thought != "" {
		parts = append(parts, component.Text(tail(thought, 3), quiet, style.Style{Ink: style.Ink{Attrs: style.Italic}}))
	}
	if said := m.GetText(); strings.TrimSpace(said) != "" {
		parts = append(parts, component.Markdown(component.MarkdownProps{Content: said}))
	}
	for i, call := range m.GetToolCalls() {
		var result *sessionsv1.Message
		latest := true
		if i < len(l.results) {
			result, latest = l.results[i], l.latest[i]
		}
		parts = append(parts, toolCall(theme, call, result, latest, progress[call.GetId()]))
	}
	if m.GetSummary() {
		parts = append([]element.Node{component.Text(kit.T("Summary of the earlier conversation"), quiet)}, parts...)
	}
	if len(parts) == 0 {
		return nil
	}
	return component.Col(component.Props{}, parts...)
}

// userMessage draws the user's message and a summary of the turn it started.
func userMessage(theme style.Theme, e *icebath.Entry) element.Node {
	m := e.Message
	if m.GetDisplay() == "extension_card" {
		return component.Box(component.Props{Border: style.Border{Frame: style.FrameRounded, Color: theme.Border}, Padding: style.XY(1, 0)},
			component.Markdown(component.MarkdownProps{Content: kit.Or(m.GetShown(), m.GetText())}))
	}
	shown := kit.Or(m.GetShown(), m.GetText())
	var extras []element.Node
	for _, a := range m.GetAttachments() {
		tone := style.Secondary
		if a.GetFailure() != "" {
			tone = style.Danger
		}
		extras = append(extras, kit.Badge(kit.Or(a.GetFailure(), a.GetReference()), tone))
	}
	if n := len(m.GetMedia()); n > 0 {
		extras = append(extras, kit.Badge(kit.N(n, "%d picture", "%d pictures", n), style.Secondary))
	}
	var turn element.Node
	if e.Turn != nil && e.Turn.GetSummary() != "" {
		turn = component.Text(e.Turn.GetSummary(), style.Style{Ink: style.Ink{FG: theme.FGDisabled}})
	}
	return component.Col(component.Props{},
		component.Row(component.Props{Gap: 1},
			component.Text("›", style.Style{Ink: style.Ink{FG: theme.Primary, Attrs: style.Bold}, FlexShrink: style.Off}),
			component.Text(shown, style.Style{Ink: style.Ink{FG: theme.FGHighlight}, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
		),
		component.Row(component.Props{Gap: 1, Padding: style.Edges{Left: 2}}, element.Fragment(extras...), turn),
	)
}

// notice draws a notice from the session.
func notice(theme style.Theme, e *icebath.Entry) element.Node {
	ink := style.Ink{FG: theme.FGSecondary}
	mark := "·"
	if e.Noted != nil {
		switch e.Noted.GetKind() {
		case agentv1.NoticeKind_NOTICE_KIND_ANSWERED:
			return component.Box(component.Props{
				Border:  style.Border{Frame: style.FrameRounded, Color: theme.Border, Title: e.Noted.GetCommand()},
				Padding: style.XY(1, 0),
			}, component.Markdown(component.MarkdownProps{Content: e.Notice}))
		case agentv1.NoticeKind_NOTICE_KIND_FAILED, agentv1.NoticeKind_NOTICE_KIND_REFUSED:
			ink.FG, mark = theme.Danger, "✗"
		case agentv1.NoticeKind_NOTICE_KIND_WARNING:
			ink.FG, mark = theme.Warning, "!"
		case agentv1.NoticeKind_NOTICE_KIND_QUEUED:
			mark = "⧗"
		case agentv1.NoticeKind_NOTICE_KIND_STEERED, agentv1.NoticeKind_NOTICE_KIND_REDIRECTED:
			mark = "↪"
		case agentv1.NoticeKind_NOTICE_KIND_STOPPING:
			mark = "■"
		}
	}
	if e.Stopped != nil {
		ink.FG, mark = theme.Warning, "■"
	}
	if e.Posted != nil || strings.ContainsAny(e.Notice, "\n`*#|") {
		// A command's answer, which arrives as plain text in the opening snapshot.
		return component.Box(component.Props{
			Border: style.Border{Frame: style.FrameRounded, Color: theme.Border}, Padding: style.XY(1, 0),
		}, component.Markdown(component.MarkdownProps{Content: e.Notice}))
	}
	return component.Row(component.Props{Gap: 1},
		component.Text(mark, style.Style{Ink: ink, FlexShrink: style.Off}),
		component.Text(e.Notice, style.Style{Ink: ink, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
	)
}

// noteCard draws a note from the client.
func noteCard(ctrl *Controller, theme style.Theme, n *Note) element.Node {
	edge := theme.Border
	if n.Tone != style.Neutral && n.Tone != style.ToneAuto {
		edge = theme.Tone(n.Tone)
	}
	return component.Col(component.Props{
		Border: style.Border{Frame: style.FrameRounded, Color: edge}, Padding: style.XY(1, 0),
	},
		component.Markdown(component.MarkdownProps{Content: n.Text}),
		kit.Buttons(n.Actions...),
	)
}

// failureCard explains why the last reply failed, with a button for each available remedy.
func failureCard(ctrl *Controller, f *failure) element.Node {
	actions := make([]kit.Action, 0, len(f.remedies))
	for _, r := range f.remedies {
		if r.GetLabel() == "" {
			continue
		}
		actions = append(actions, kit.Action{Label: r.GetLabel(), Do: func() { ctrl.remedy(r) }})
	}
	return component.Card(component.CardProps{
		Props: component.Props{Style: style.Style{Surface: style.Surface{Tone: style.Danger, Elevation: style.Flat}}},
		Parts: component.Parts{Title: kit.T("The reply did not finish")},
	},
		component.Text(kit.Or(f.words, kit.T("The reply failed."))),
		kit.Buttons(actions...),
	)
}

// remedy applies a remedy for a failed reply: it sends the line from the server, or starts the sign-in.
func (c *Controller) remedy(r *agentv1.Remedy) {
	switch {
	case r.GetLine() != "":
		c.Submit(r.GetLine())
	case r.GetKind() == agentv1.RemedyKind_REMEDY_KIND_SIGN_IN:
		c.env.SignIn(kit.SignIn{
			Title:   r.GetProvider(),
			Subject: icebath.SignInSubject{Kind: icebath.SignInProvider, Name: r.GetProvider(), Account: r.GetAccount()},
			Done:    func(*icebath.SignedIn) { c.Submit("/retry") },
		})
	}
}

// icons maps each kind of tool to its symbol.
var icons = map[toolsv1.ToolIcon]string{
	toolsv1.ToolIcon_TOOL_ICON_READ: "◇", toolsv1.ToolIcon_TOOL_ICON_WRITE: "◆", toolsv1.ToolIcon_TOOL_ICON_EDIT: "✎",
	toolsv1.ToolIcon_TOOL_ICON_FIND: "⌕", toolsv1.ToolIcon_TOOL_ICON_SEARCH: "⌕", toolsv1.ToolIcon_TOOL_ICON_SHELL: "$",
	toolsv1.ToolIcon_TOOL_ICON_OUTPUT: "≡", toolsv1.ToolIcon_TOOL_ICON_KILL: "✗", toolsv1.ToolIcon_TOOL_ICON_FETCH: "↓",
	toolsv1.ToolIcon_TOOL_ICON_AGENT: "⇶", toolsv1.ToolIcon_TOOL_ICON_RECORD: "✚", toolsv1.ToolIcon_TOOL_ICON_PLAN: "☰",
	toolsv1.ToolIcon_TOOL_ICON_SERVER: "⚙", toolsv1.ToolIcon_TOOL_ICON_ASK: "?",
}

// toolCall draws a tool call: its name, a preview of its arguments, its progress and its result.
func toolCall(theme style.Theme, call *sessionsv1.ToolCall, result *sessionsv1.Message, latest bool, now *agentv1.Progress) element.Node {
	var label *sessionsv1.ToolLabel
	if labels := call.GetLabels(); len(labels) > 0 {
		label = labels[0]
	}
	name := kit.Or(label.GetText(), label.GetApp(), call.GetName())
	icon := kit.Or(icons[label.GetIcon()], "●")
	mark, tone := "", theme.FGSecondary
	switch {
	case result == nil:
		tone = theme.Primary
	case result.GetFailed():
		mark, tone = "✗", theme.Danger
	default:
		mark, tone = "✓", theme.Success
	}
	head := []text.Span{
		{Text: icon + " ", Ink: style.Ink{FG: tone}},
		{Text: name, Ink: style.Ink{FG: theme.FGHighlight, Attrs: style.Bold}},
	}
	if preview := kit.Or(label.GetPreview(), call.GetShown()); preview != "" {
		head = append(head, text.Span{Text: "  " + oneLine(preview), Ink: style.Ink{FG: theme.FGSecondary}})
	}
	if mark != "" {
		head = append(head, text.Span{Text: "  " + mark, Ink: style.Ink{FG: tone}})
	}
	rows := []element.Node{component.RichText(component.Props{TextWrap: style.WrapTruncate}, head...)}
	switch {
	case result == nil:
		said := kit.T("Running")
		if now != nil && now.GetMessage() != "" {
			said = now.GetMessage()
		}
		rows = append(rows, component.Box(component.Props{Padding: style.Edges{Left: 2}},
			component.Spinner(component.SpinnerProps{Props: component.Props{Label: said}})))
	case label.GetLatestOnly() && !latest:
		// A later call to the same tool shows the current result.
	default:
		if body := resultBody(theme, result, false); body != nil {
			rows = append(rows, body)
		}
	}
	return component.Col(component.Props{}, rows...)
}

// resultBody draws a tool's result, shortened to the first or last few lines unless whole is set. The message's page shows the full
// result.
func resultBody(theme style.Theme, m *sessionsv1.Message, whole bool) element.Node {
	result := m.GetResult()
	said := kit.Or(result.GetText(), m.GetShown(), m.GetText())
	indent := component.Props{Padding: style.Edges{Left: 2}}
	quiet := style.Style{Ink: style.Ink{FG: theme.FGSecondary}}
	most := 6
	if whole {
		most = 1 << 20
	}
	if m.GetFailed() {
		return component.Box(indent, component.Text(head(kit.Or(result.GetError(), said), most), style.Style{Ink: style.Ink{FG: theme.Danger}}))
	}
	switch result.GetKind() {
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF:
		if patch := m.GetShown(); patch != "" {
			look := style.Style{}
			if !whole {
				look.MaxHeight = 16
			}
			return component.Box(indent, component.DiffView(component.DiffViewProps{
				Props: component.Props{Style: look}, Patch: patch, WordDiff: true,
			}))
		}
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL:
		output, exit := terminal(result, said)
		if strings.TrimSpace(output) == "" && exit == "" {
			return nil
		}
		lines := 8
		if whole {
			lines = 1 << 20
		}
		var ended element.Node
		if exit != "" {
			ended = component.Text(exit, style.Style{Ink: style.Ink{FG: theme.Warning}})
		}
		return component.Col(component.Props{
			Margin: style.Edges{Left: 2}, Padding: style.Edges{Left: 1},
			Border: style.Border{Frame: style.FrameSingle, Sides: style.Left, Color: theme.Border},
		}, component.RichText(component.Props{}, text.Parse(tail(output, lines))...), ended)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ, toolsv1.ToolViewKind_TOOL_VIEW_KIND_TASK_LIST:
		if !whole {
			return nil
		}
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_IMAGE:
		for _, media := range m.GetMedia() {
			if strings.HasPrefix(media.GetMimeType(), "image/") && len(media.GetData()) > 0 {
				return component.Box(indent, kit.Picture(media.GetData(), kit.T("A picture"), style.Style{Height: 12}))
			}
		}
	}
	if strings.TrimSpace(said) == "" {
		return nil
	}
	return component.Box(indent, component.Text(head(said, most), quiet))
}

// terminal returns a command's output and, if the command failed, its exit code. The server sends both as fields in the result's
// data. The result's text is the version that the model read.
func terminal(result *toolsv1.ToolResult, said string) (output, exit string) {
	fields := result.GetData().GetStructValue().GetFields()
	if fields == nil {
		return said, ""
	}
	output = strings.TrimRight(fields["output"].GetStringValue(), "\n")
	if failed := fields["error"].GetStringValue(); failed != "" {
		output = strings.TrimSpace(output + "\n" + failed)
	}
	if code, ok := fields["exit_code"]; ok && code.GetNumberValue() != 0 {
		exit = kit.T("The command exited with code %d.", int(code.GetNumberValue()))
	}
	return output, exit
}

// head returns the first lines of text, followed by a count of the remaining lines.
func head(s string, most int) string {
	s = strings.TrimRight(s, "\n")
	all := strings.Split(s, "\n")
	if len(all) <= most {
		return s
	}
	more := len(all) - most
	return strings.Join(all[:most], "\n") + "\n" + kit.N(more, "+%d more line", "+%d more lines", more)
}

// tail returns the last lines of text, preceded by a count of the earlier lines.
func tail(s string, most int) string {
	s = strings.TrimRight(s, "\n")
	all := strings.Split(s, "\n")
	if len(all) <= most {
		return s
	}
	more := len(all) - most
	return kit.N(more, "+%d earlier line", "+%d earlier lines", more) + "\n" + strings.Join(all[more:], "\n")
}

// oneLine returns text as a single line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// welcome is the screen before the first message.
func welcome(ctrl *Controller) element.Node {
	return welcomeView(ctrl)
}

var welcomeView = component.New(func(c *state.Ctx, ctrl *Controller) element.Node {
	theme := state.Use(c, app.Theme)
	reach := ctrl.env.Client.Reach()
	where := kit.T("a server inside this program")
	if reach.Server != "" {
		where = reach.Server
	}
	quiet := style.Style{Ink: style.Ink{FG: theme.FGSecondary}}
	place := kit.T("Profile %s on %s.", kit.Or(reach.Profile, "default"), where)
	if now := state.Use(c, ctrl.standing); now.Ready && now.Model != "" {
		place += " " + kit.T("New sessions use %s.", now.Model)
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{
		Padding: style.XY(3, 1), Gap: 1, JustifyContent: style.Center,
	})},
		component.Text("icebath", style.Style{Ink: style.Ink{FG: theme.Primary, Attrs: style.Bold}}),
		component.Text(place, quiet),
		needs(ctrl),
		component.Col(component.Props{},
			component.Text(kit.T("Type a message to start a session in %s.", ctrl.env.Folder)),
			component.Text(kit.T("Type / for commands, or @ to attach a file or a folder."), quiet),
			component.Text(kit.T("Ctrl+K lists every view and command. Ctrl+R shows earlier sessions."), quiet),
		),
	)
})
