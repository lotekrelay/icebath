package ui

import (
	"encoding/json"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// entryProps are the inputs for drawing one transcript row.
type entryProps struct {
	app    *core.App
	router *router
	it     item
	// open shows the row's whole body, and chosen marks the row the keys act on
	open, chosen bool
	// toggle expands or collapses the given transcript item
	toggle func(it item)
}

// entry draws one transcript row. It draws again only when what it shows changed.
var entry = m.Memo(func(c *m.Ctx, p entryProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	it := p.it
	var body m.Node
	switch it.kind {
	case itemUser:
		body = userRow(th, w, it.message, false)
	case itemUnsent:
		body = userBlock(th, it.text, nil, true)
	case itemReply:
		body = replyRow(th, w, it.message.GetText(), reasoningOf(it.message), p.open, false, it.message)
	case itemDraft:
		body = replyRow(th, w, it.text, it.more, true, true, nil)
	case itemCall, itemResult:
		body = callRow(callProps{app: p.app, router: p.router, it: it, open: p.open})
	case itemNotice:
		body = noticeRow(th, it)
	case itemAnswer:
		body = answerRow(th, it)
	case itemSummary:
		body = summaryRow(th, w, it, p.open)
	case itemPosted:
		body = postedRow(th, it)
	case itemTurn:
		body = m.Text(kit.OneLine(it.text), m.NewStyle().FGColor(kit.Faint(th)).WrapMode(m.WrapWord).PadXY(1, 0))
	case itemTrouble:
		body = troubleRow(troubleProps{app: p.app, router: p.router, trouble: it.trouble})
	case itemLine:
		body = lineRow(th, w, it.line, p.open)
	}
	mark := m.NewStyle().W(1).Fixed()
	if p.chosen {
		mark = mark.BGColor(th.Primary)
	}
	toggle := func(*m.MouseEvent) {
		if foldable(it) {
			p.toggle(it)
		}
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).MaxW(measure).SelfAlign(m.AlignCenter).PadTRBL(it.gap, 0, 0, 0), OnClick: toggle},
		m.Box(m.Props{Style: mark}),
		m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(0)}, body),
	)
}, func(a, b entryProps) bool {
	return a.open == b.open && a.chosen == b.chosen && a.it.same(b.it)
})

// foldable reports whether a row has a body to fold away.
func foldable(it item) bool {
	switch it.kind {
	case itemCall, itemResult, itemSummary, itemLine:
		return true
	case itemReply:
		return strings.TrimSpace(reasoningOf(it.message)) != ""
	}
	return false
}

// opensByDefault reports whether a row shows its whole body before the user folds it: a change to files does, since users read such
// a call to see the change, and so does a call that failed.
func opensByDefault(it item) bool {
	switch it.kind {
	case itemCall, itemResult:
		if it.stale {
			return false
		}
		if it.result.GetFailed() {
			return true
		}
		return it.result.GetResult().GetKind() == toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF
	case itemLine:
		return true
	}
	return false
}

// userText returns the text a client shows for a user's message.
func userText(message *sessionsv1.Message) string {
	if shown := message.GetShown(); shown != "" {
		return shown
	}
	return message.GetText()
}

// userRow draws a message the user sent, with notes on its images and attachments and on what the session did with it.
func userRow(th m.Theme, w *lang.Language, message *sessionsv1.Message, pending bool) m.Node {
	var notes []string
	if n := len(message.GetMedia()); n > 0 {
		notes = append(notes, w.N(n, "%d image", "%d images", n))
	}
	for _, attached := range message.GetAttachments() {
		if reference := attached.GetReference(); reference != "" {
			notes = append(notes, reference)
		}
	}
	if message.GetDisplay() == "steer" {
		notes = append(notes, w.T("steered"))
	}
	if refused := message.GetRefused(); refused != "" {
		notes = append(notes, kit.OneLine(refused))
	}
	if withheld := message.GetWithheld(); withheld != "" {
		notes = append(notes, w.T("withheld by a hook"))
	}
	return userBlock(th, userText(message), notes, pending)
}

// userBlock draws the user's words on a surface that sets them apart from the model's replies.
func userBlock(th m.Theme, text string, notes []string, pending bool) m.Node {
	ink := th.FGHighlight
	if pending {
		ink = th.FGSecondary
	}
	rows := []m.Node{m.Text(kit.Clean(strings.TrimSpace(text)), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord))}
	if len(notes) > 0 {
		rows = append(rows, m.Text(strings.Join(notes, "  ·  "), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	return m.Surface(m.SurfaceProps{Elevation: 2, Borderless: true, Tinted: true, Role: m.RolePrimary, Rounded: m.RadiusMD,
		Style: m.NewStyle().WPct(100).PadXY(2, 0).Col()}, rows...)
}

// replyRow draws what the model wrote. Its reasoning shows as one quiet line until it is unfolded.
func replyRow(th m.Theme, w *lang.Language, text, reasoning string, open, streaming bool, message *sessionsv1.Message) m.Node {
	var rows []m.Node
	if reasoning = strings.TrimSpace(reasoning); reasoning != "" {
		quiet := m.NewStyle().FGColor(th.FGSecondary).Italic()
		switch {
		case open && !streaming:
			rows = append(rows, m.Text(kit.Clean(reasoning), quiet.WrapMode(m.WrapWord)))
		case streaming && strings.TrimSpace(text) == "":
			rows = append(rows, m.Text(tail(kit.Clean(reasoning), 3), quiet.WrapMode(m.WrapWord)))
		default:
			rows = append(rows, m.Text("▸ "+w.T("Reasoning")+"  "+kit.OneLine(firstLine(reasoning)), kit.Line().FGColor(kit.Faint(th)).Italic()))
		}
	}
	if strings.TrimSpace(text) != "" {
		rows = append(rows, m.Markdown(m.MarkdownProps{Content: text, Streaming: streaming, SoftWrapCode: true, Style: m.NewStyle().WPct(100)}))
	}
	if message.GetFinishReason() == "length" {
		rows = append(rows, m.Text(w.T("Reply reached the model's output limit."), m.NewStyle().FGColor(th.Warning)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).PadXY(1, 0).GapAll(1)}, rows...)
}

// firstLine returns the first line of text that says something.
func firstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// tail returns the last n lines of text.
func tail(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// noticeRow draws a notice the session sent between its messages, in the color for its kind. A slash command's answer shows under the
// command.
func noticeRow(th m.Theme, it item) m.Node {
	text := strings.TrimSpace(it.text)
	if it.notice != nil && it.notice.GetText() != "" {
		text = strings.TrimSpace(it.notice.GetText())
	}
	ink, mark := th.FGSecondary, "·"
	switch it.notice.GetKind() {
	case agentv1.NoticeKind_NOTICE_KIND_WARNING:
		ink, mark = th.Warning, "!"
	case agentv1.NoticeKind_NOTICE_KIND_FAILED, agentv1.NoticeKind_NOTICE_KIND_REFUSED:
		ink, mark = th.Error, "×"
	case agentv1.NoticeKind_NOTICE_KIND_QUEUED:
		mark = "↧"
	case agentv1.NoticeKind_NOTICE_KIND_STEERED, agentv1.NoticeKind_NOTICE_KIND_REDIRECTED:
		mark = "↳"
	case agentv1.NoticeKind_NOTICE_KIND_STOPPING:
		mark = "■"
	}
	if it.stopped != nil {
		mark = "■"
	}
	if command, answer, ok := commanded(text, it.notice.GetCommand()); ok {
		return answerBlock(th, command, answer, it.notice.GetKind() == agentv1.NoticeKind_NOTICE_KIND_REFUSED ||
			it.notice.GetKind() == agentv1.NoticeKind_NOTICE_KIND_FAILED)
	}
	if !strings.ContainsAny(text, "\n*`#[") {
		return m.Row(m.Props{Style: m.NewStyle().WPct(100).PadXY(1, 0).GapAll(1)},
			m.Text(mark, m.NewStyle().FGColor(ink).W(1).Fixed()),
			m.Text(kit.Clean(text), m.NewStyle().FGColor(ink).WrapMode(m.WrapWord).Flex(1).MinW(0)),
		)
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).PadXY(1, 0).GapAll(1)},
		m.Text(mark, m.NewStyle().FGColor(ink).W(1).Fixed()),
		m.Markdown(m.MarkdownProps{Content: text, SoftWrapCode: true, Style: m.NewStyle().Flex(1).MinW(0).FGColor(ink)}),
	)
}

// commanded splits what a slash command said into the command and its answer. A notice from a snapshot has no kind, and shows the
// command in a code span on its own line with the answer under it.
func commanded(text, command string) (string, string, bool) {
	command = strings.TrimSpace(command)
	if command != "" {
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "`"+command+"`"), command))
		return command, rest, true
	}
	first, rest, _ := strings.Cut(text, "\n")
	first = strings.TrimSpace(first)
	if len(first) > 3 && strings.HasPrefix(first, "`/") && strings.HasSuffix(first, "`") && strings.Count(first, "`") == 2 {
		return strings.Trim(first, "`"), strings.TrimSpace(rest), true
	}
	return "", "", false
}

// answerRow draws what a slash command said, under the command that said it.
func answerRow(th m.Theme, it item) m.Node {
	command, answer, _ := commanded(strings.TrimSpace(it.notice.GetText()), it.notice.GetCommand())
	return answerBlock(th, command, answer, false)
}

// answerBlock draws a slash command and what it answered on the carved surface that sets it apart from the conversation.
func answerBlock(th m.Theme, command, answer string, failed bool) m.Node {
	ink := th.Primary
	if failed {
		ink = th.Error
	}
	rows := make([]m.Node, 0, 2)
	if command != "" {
		rows = append(rows, m.Text(kit.OneLine(command), kit.Line().FGColor(ink).Bold()))
	}
	if answer != "" {
		rows = append(rows, m.Markdown(m.MarkdownProps{Content: answer, SoftWrapCode: true, Style: m.NewStyle().WPct(100)}))
	}
	return m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusMD, Style: m.NewStyle().WPct(100).PadXY(2, 0).Col()},
		rows...)
}

// summaryRow draws the summary that stands for a long session's older messages.
func summaryRow(th m.Theme, w *lang.Language, it item, open bool) m.Node {
	head := w.T("Earlier messages summarized")
	if n := it.message.GetCompactedMessages(); n > 0 {
		head = w.N(n, "%d earlier message summarized", "%d earlier messages summarized", n)
	}
	mark := "▸ "
	if open {
		mark = "▾ "
	}
	rows := []m.Node{m.Text(mark+head, kit.Line().FGColor(th.FGSecondary))}
	if open {
		rows = append(rows, m.Markdown(m.MarkdownProps{Content: it.message.GetText(), SoftWrapCode: true,
			Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2)}))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).PadXY(1, 0)}, rows...)
}

// card is the JSON body of a message that an extension shows as a card.
type card struct {
	Extension string `json:"extension"`
	Title     string `json:"title"`
	Text      string `json:"text"`
}

// postedRow draws a message an extension shows in the session.
func postedRow(th m.Theme, it item) m.Node {
	head, text := it.posted.Extension, it.posted.Text
	var shown card
	if json.Unmarshal([]byte(text), &shown) == nil && shown.Text != "" {
		text = shown.Text
		if shown.Title != "" {
			head = shown.Title
		}
	}
	return m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusMD, Style: m.NewStyle().WPct(100).PadXY(2, 0).Col()},
		m.Text(kit.OneLine(head), kit.Line().FGColor(th.Secondary).Bold()),
		m.Markdown(m.MarkdownProps{Content: text, SoftWrapCode: true, Style: m.NewStyle().WPct(100)}),
	)
}

// troubleProps are the inputs for drawing a failed reply.
type troubleProps struct {
	app     *core.App
	router  *router
	trouble trouble
}

// troubleRow draws why the last reply failed and offers each thing the user can do about it.
var troubleRow = m.Component(func(c *m.Ctx, p troubleProps) m.Node {
	th := m.UseTheme(c)
	buttons := make([]m.Node, 0, len(p.trouble.remedies))
	for n, remedy := range p.trouble.remedies {
		if remedy.GetLabel() == "" {
			continue
		}
		variant := m.ButtonFlat
		if n == 0 {
			variant = m.ButtonSolid
		}
		buttons = append(buttons, m.Button(m.ButtonProps{
			ID: "remedy-" + strconv.Itoa(n) + "-" + remedy.GetKind().String(), Label: remedy.GetLabel(), Variant: variant, Compact: true,
			OnClick: func() { remedyOf(p.app, p.router, remedy) },
		}))
	}
	rows := []m.Node{m.Text(kit.Clean(strings.TrimSpace(p.trouble.words)), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))}
	if len(buttons) > 0 {
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).WrapItems()}, buttons...))
	}
	return m.Surface(m.SurfaceProps{Elevation: 1, Role: m.RoleDanger, Tinted: true, Rounded: m.RadiusMD,
		Style: m.NewStyle().WPct(100).PadXY(2, 0).Col().GapAll(1)}, rows...)
})

// remedyOf does one thing a failed reply offers: it sends the line the remedy carries, or does what its kind asks for.
func remedyOf(app *core.App, router *router, remedy *agentv1.Remedy) {
	if line := strings.TrimSpace(remedy.GetLine()); line != "" {
		app.Send(core.Outgoing{Text: line}, func(err error) { app.Fail(line, err) })
		return
	}
	switch remedy.GetKind() {
	case agentv1.RemedyKind_REMEDY_KIND_SIGN_IN, agentv1.RemedyKind_REMEDY_KIND_CHANGE_KEY, agentv1.RemedyKind_REMEDY_KIND_ADD_ACCOUNT,
		agentv1.RemedyKind_REMEDY_KIND_CONNECT_PROVIDER, agentv1.RemedyKind_REMEDY_KIND_OPEN_PROVIDERS,
		agentv1.RemedyKind_REMEDY_KIND_SWITCH_ACCOUNT, agentv1.RemedyKind_REMEDY_KIND_ADD_CREDIT,
		agentv1.RemedyKind_REMEDY_KIND_CHECK_ENDPOINT:
		router.open("providers", remedy.GetProvider())
	case agentv1.RemedyKind_REMEDY_KIND_PICK_MODEL:
		router.open("model", "")
	case agentv1.RemedyKind_REMEDY_KIND_RUN_DOCTOR:
		router.open("doctor", "")
	case agentv1.RemedyKind_REMEDY_KIND_NEW_SESSION:
		app.New()
	}
}
