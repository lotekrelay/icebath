package chat

import (
	"fmt"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// StreamProps configures the full-width, flush-left conversation transcript stream.
type StreamProps struct {
	Session       rt.SessionSnapshot
	Compact       bool
	ExpandedTools map[string]bool
	OnToggleTool  func(id string)
	OnRemedy      func(*agentv1.Remedy)
	OnExpandSaved func(msgID int64, path string)
	SavedOutputs  map[string]string
}

// Stream renders the full Section 2.3 icebath.Transcript flush-left at 100% terminal width,
// including all 10 typed ToolResult views, collapsed routine tool batches, nested subagent trees,
// structured remedies, and live streaming drafts.
func Stream(t style.Theme, p StreamProps) element.Node {
	tr := p.Session.Transcript

	var items []element.Node
	if tr == nil {
		if p.Session.ErrorText != "" {
			items = append(items, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(p.Session.ErrorText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		return kit.ScrollBody(true, items...)
	}

	entries := tr.Entries()
	renderedResult := make(map[int]bool)
	for _, e := range entries {
		for _, rIdx := range e.Results {
			if rIdx >= 0 {
				renderedResult[rIdx] = true
			}
		}
	}

	for idx, entry := range entries {
		if renderedResult[idx] {
			continue
		}
		if entry.Noted != nil {
			items = append(items, renderNoted(t, entry.Noted))
			continue
		}
		if entry.Stopped != nil && entry.Stopped.GetNotice() != "" {
			items = append(items, component.Text(entry.Stopped.GetNotice(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
			continue
		}
		if entry.Notice != "" {
			items = append(items, component.Text(entry.Notice, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			continue
		}
		msg := entry.Message
		if msg == nil || msg.GetRemoved() || msg.GetModelOnly() {
			continue
		}

		switch msg.GetRole() {
		case sessionsv1.Role_ROLE_USER:
			items = append(items, renderUserTurn(t, msg))
		case sessionsv1.Role_ROLE_ASSISTANT:
			items = append(items, renderAssistantTurn(t, entry, entries, p))
		case sessionsv1.Role_ROLE_TOOL:
			items = append(items, renderToolResult(t, nil, msg, p))
		}
	}

	if subs := tr.Subagents(); len(subs) > 0 {
		items = append(items, renderSubagentTree(t, subs))
	}

	if todos := tr.Todos(); todos != nil && len(todos.GetTodos()) > 0 {
		items = append(items, renderTodosRail(t, todos))
	}

	draftText, draftReason := tr.Draft()
	if draftReason != "" || draftText != "" {
		var draftNodes []element.Node
		if draftReason != "" {
			draftNodes = append(draftNodes, component.Text("◇ Thinking...", style.Style{FG: t.FGDisabled}))
		}
		if draftText != "" {
			draftNodes = append(draftNodes, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start},
				component.Text("●", style.Style{FG: t.Primary, FlexShrink: style.Off}),
				component.Markdown(component.MarkdownProps{
					Props:     component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					Content:   draftText,
					Streaming: true,
					WrapCode:  true,
				}),
			))
		}
		items = append(items, component.Col(component.Props{Width: style.Full, Gap: 1}, draftNodes...))
	}

	if f := tr.Failure(); f != nil && f.GetMessage() != "" {
		items = append(items, renderRemedyCard(t, style.Danger, f.GetMessage(), f.GetRemedies(), p.OnRemedy))
	}
	if si := tr.SignIn(); si != nil && si.GetWords() != "" {
		items = append(items, renderRemedyCard(t, style.Warning, si.GetWords(), si.GetRemedies(), p.OnRemedy))
	}
	if ex := tr.Exhausted(); ex != nil && ex.GetWords() != "" {
		items = append(items, renderRemedyCard(t, style.Warning, ex.GetWords(), ex.GetRemedies(), p.OnRemedy))
	}

	return component.ScrollView(component.ScrollViewProps{
		Props:     kit.FlexFill,
		FollowEnd: true,
	},
		component.Col(component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Bottom: 1},
			Gap:        1,
			FlexShrink: style.Off,
		}, items...),
	)
}

func renderUserTurn(t style.Theme, msg *sessionsv1.Message) element.Node {
	body := msg.GetShown()
	if body == "" {
		body = msg.GetText()
	}
	nodes := []element.Node{
		component.Text(body, style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}),
	}
	if atts := msg.GetAttachments(); len(atts) > 0 {
		var spans []text.Span
		for i, att := range atts {
			if i > 0 {
				spans = append(spans, text.Span{Text: "   "})
			}
			spans = append(spans, text.Span{Text: att.GetReference(), Ink: style.Ink{FG: t.Primary}})
		}
		nodes = append(nodes, component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord}, spans...))
	}
	// Borderless FramePad tonal band (half-row pad + half-row margin, zero 0-pad slab, zero border bleed!)
	return kit.StillPanel(t, -1, 2, 1, nodes...)
}

func renderAssistantTurn(t style.Theme, entry icebath.Entry, all []icebath.Entry, p StreamProps) element.Node {
	msg := entry.Message
	var nodes []element.Node

	if reason := strings.TrimSpace(msg.GetReasoning()); reason != "" {
		rKey := fmt.Sprintf("reason:%d", msg.GetId())
		expanded := p.ExpandedTools[rKey]
		chevron := "▸"
		if expanded {
			chevron = "▾"
		}
		nodes = append(nodes, component.Box(component.Props{
			MouseShape: style.MouseShapePointer,
			OnClick: func(*event.MouseEvent) {
				if p.OnToggleTool != nil {
					p.OnToggleTool(rKey)
				}
			},
		}, component.Text(fmt.Sprintf("◇ Reasoning (%d chars) %s", len(reason), chevron), style.Style{FG: t.FGDisabled})))
		if expanded {
			nodes = append(nodes, component.Text(reason, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
		}
	}

	if txt := strings.TrimSpace(msg.GetText()); txt != "" {
		nodes = append(nodes, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start},
			component.Text("●", style.Style{FG: t.Primary, FlexShrink: style.Off}),
			component.Markdown(component.MarkdownProps{
				Props:    component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				Content:  txt,
				WrapCode: true,
			}),
		))
	}

	calls := msg.GetToolCalls()
	if len(calls) > 0 {
		var routineIDs []string
		var routineReads, routineSearches, routineShells int
		var richNodes []element.Node

		for ci, call := range calls {
			var resMsg *sessionsv1.Message
			if ci < len(entry.Results) && entry.Results[ci] >= 0 && entry.Results[ci] < len(all) {
				resMsg = all[entry.Results[ci]].Message
			}
			if isRoutineCall(call, resMsg) && !p.ExpandedTools["call:"+call.GetId()] {
				routineIDs = append(routineIDs, "call:"+call.GetId())
				switch toolIconKind(call, resMsg) {
				case toolsv1.ToolIcon_TOOL_ICON_READ:
					routineReads++
				case toolsv1.ToolIcon_TOOL_ICON_FIND, toolsv1.ToolIcon_TOOL_ICON_SEARCH:
					routineSearches++
				default:
					routineShells++
				}
				continue
			}
			richNodes = append(richNodes, renderToolResult(t, call, resMsg, p))
		}

		if len(routineIDs) > 0 {
			var parts []string
			if routineReads > 0 {
				parts = append(parts, pluralCount(routineReads, "Read %d file", "Read %d files"))
			}
			if routineSearches > 0 {
				parts = append(parts, pluralCount(routineSearches, "searched %d pattern", "searched %d patterns"))
			}
			if routineShells > 0 {
				parts = append(parts, pluralCount(routineShells, "ran %d command", "ran %d commands"))
			}
			ids := append([]string(nil), routineIDs...)
			nodes = append(nodes, component.Box(component.Props{
				MouseShape: style.MouseShapePointer,
				OnClick: func(*event.MouseEvent) {
					if p.OnToggleTool != nil {
						for _, id := range ids {
							p.OnToggleTool(id)
						}
					}
				},
			}, component.Text("  "+strings.Join(parts, ", ")+" ›", style.Style{FG: t.FGSecondary})))
		}
		nodes = append(nodes, richNodes...)
	}

	if entry.Turn != nil && entry.Turn.GetSummary() != "" {
		nodes = append(nodes, component.Text("  "+entry.Turn.GetSummary(), style.Style{FG: t.FGDisabled}))
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1}, nodes...)
}

func isRoutineCall(call *sessionsv1.ToolCall, res *sessionsv1.Message) bool {
	if call == nil || res == nil || res.GetFailed() {
		return false
	}
	if r := res.GetResult(); r != nil && r.GetKind() == toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF {
		return false
	}
	ic := toolIconKind(call, res)
	return ic == toolsv1.ToolIcon_TOOL_ICON_READ || ic == toolsv1.ToolIcon_TOOL_ICON_FIND || ic == toolsv1.ToolIcon_TOOL_ICON_SEARCH
}

func toolIconKind(call *sessionsv1.ToolCall, res *sessionsv1.Message) toolsv1.ToolIcon {
	if call != nil {
		if labels := call.GetLabels(); len(labels) > 0 && labels[0].GetIcon() != toolsv1.ToolIcon_TOOL_ICON_UNSPECIFIED {
			return labels[0].GetIcon()
		}
	}
	if res != nil && res.GetResult() != nil {
		switch res.GetResult().GetKind() {
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ:
			return toolsv1.ToolIcon_TOOL_ICON_READ
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_SEARCH_RESULTS:
			return toolsv1.ToolIcon_TOOL_ICON_SEARCH
		}
	}
	if call != nil {
		switch strings.ToLower(call.GetName()) {
		case "read_file", "read", "view_file", "cat":
			return toolsv1.ToolIcon_TOOL_ICON_READ
		case "grep", "glob", "find", "search", "grep_search", "find_by_name":
			return toolsv1.ToolIcon_TOOL_ICON_SEARCH
		}
	}
	return toolsv1.ToolIcon_TOOL_ICON_UNSPECIFIED
}

func renderToolResult(t style.Theme, call *sessionsv1.ToolCall, res *sessionsv1.Message, p StreamProps) element.Node {
	title := "Tool"
	preview := ""
	callID := ""
	if call != nil {
		callID = call.GetId()
		title = call.GetName()
		if labels := call.GetLabels(); len(labels) > 0 {
			if txt := labels[0].GetText(); txt != "" {
				title = txt
			}
			preview = labels[0].GetPreview()
		}
	}

	mark := "✓"
	markCol := t.Success
	if res == nil {
		mark = "…"
		markCol = t.Primary
	} else if res.GetFailed() {
		mark = "✕"
		markCol = t.Danger
	}

	header := component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord},
		text.Span{Text: "  " + mark + " ", Ink: style.Ink{FG: markCol, Attrs: style.Bold}},
		text.Span{Text: title, Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
		text.Span{Text: "  " + preview, Ink: style.Ink{FG: t.FGSecondary}},
	)

	if res == nil {
		return header
	}

	tr := res.GetResult()
	var detail element.Node
	if tr != nil {
		switch tr.GetKind() {
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF:
			patch := res.GetShown()
			if patch == "" {
				patch = res.GetText()
			}
			if patch != "" {
				detail = component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
					component.DiffView(component.DiffViewProps{
						Props:    component.Props{Width: style.Full, MaxHeight: style.Cells(10)},
						FileName: preview,
						Patch:    patch,
						WordDiff: true,
					}),
				)
			}
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ:
			body := tr.GetText()
			if body == "" {
				body = res.GetText()
			}
			if len(body) > 1200 {
				body = body[:1200] + "\n..."
			}
			detail = component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
				component.CodeBlock(component.CodeBlockProps{
					Props:       component.Props{Width: style.Full, MaxHeight: style.Cells(10)},
					Code:        body,
					Language:    preview,
					LineNumbers: true,
				}),
			)
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_CONTENT_BLOCKS:
			if raw := tr.GetStructured(); raw != nil {
				detail = component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
					component.Inspector(component.InspectorProps{
						Props:    component.Props{Width: style.Full, MaxHeight: style.Cells(8)},
						Value:    raw.AsInterface(),
						MaxDepth: 3,
					}),
				)
			}
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL,
			toolsv1.ToolViewKind_TOOL_VIEW_KIND_SEARCH_RESULTS,
			toolsv1.ToolViewKind_TOOL_VIEW_KIND_CONNECTIONS,
			toolsv1.ToolViewKind_TOOL_VIEW_KIND_CLARIFY,
			toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_IMAGE,
			toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_VIDEO:
			body := strings.TrimSpace(tr.GetText())
			if body == "" {
				body = strings.TrimSpace(res.GetText())
			}
			if len(body) > 600 {
				body = body[:600] + "..."
			}
			if body != "" {
				detail = component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
					component.CodeBlock(component.CodeBlockProps{
						Props: component.Props{Width: style.Full, MaxHeight: style.Cells(8)},
						Code:  body,
					}),
				)
			}
		}

		if saved := tr.GetSaved(); len(saved) > 0 && p.OnExpandSaved != nil {
			sf := saved[0]
			sKey := fmt.Sprintf("%d:%s", res.GetId(), sf.GetPath())
			if loaded, ok := p.SavedOutputs[sKey]; ok {
				detail = component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
					component.CodeBlock(component.CodeBlockProps{
						Props: component.Props{Width: style.Full, MaxHeight: style.Cells(14)},
						Code:  loaded,
					}),
				)
			} else {
				expBtn := kit.PlainBtn("saved-"+callID, fmt.Sprintf("  ▸ Load saved output (%d chars)", sf.GetChars()), t.Primary, true, func() {
					p.OnExpandSaved(res.GetId(), sf.GetPath())
				})
				if detail == nil {
					detail = expBtn
				} else {
					detail = component.Col(component.Props{Width: style.Full, Gap: 1}, detail, expBtn)
				}
			}
		}
	}

	if detail == nil {
		return header
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1}, header, detail)
}

func pluralCount(n int, singular, plural string) string {
	if n == 1 {
		return fmt.Sprintf(singular, n)
	}
	return fmt.Sprintf(plural, n)
}

func renderSubagentTree(t style.Theme, subs []*agentv1.Subagent) element.Node {
	running := 0
	for _, s := range subs {
		if s.GetStatus() == "running" || s.GetStatus() == "queued" || s.GetStatus() == "" {
			running++
		}
	}
	head := pluralCount(running, "Running %d agent...", "Running %d agents...")
	if running == 0 {
		head = pluralCount(len(subs), "Completed %d agent", "Completed %d agents")
	}
	rows := []element.Node{
		component.Row(component.Props{Gap: 1},
			component.Text("●", style.Style{FG: t.Primary, FlexShrink: style.Off}),
			component.Text(head, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
		),
	}
	for i, s := range subs {
		last := i == len(subs)-1
		b1, b2 := "├─ ", "│  └─ "
		if last {
			b1, b2 = "└─ ", "   └─ "
		}
		stCol := t.Primary
		status := s.GetText()
		if status == "" {
			status = s.GetPreview()
		}
		if status == "" {
			status = s.GetStatus()
		}
		switch s.GetStatus() {
		case "completed":
			stCol = t.Success
			if s.GetSummary() != "" {
				status = s.GetSummary()
			}
		case "failed", "error", "timeout":
			stCol = t.Danger
			if s.GetFailureWords() != "" {
				status = s.GetFailureWords()
			}
		}
		tok := ""
		if total := s.GetInputTokens() + s.GetOutputTokens(); total > 0 {
			tok = "  · " + formatTokens(total) + " tok"
		}
		rows = append(rows,
			component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord},
				text.Span{Text: "  " + b1, Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: s.GetGoal(), Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
				text.Span{Text: tok, Ink: style.Ink{FG: t.FGSecondary}},
			),
			component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord},
				text.Span{Text: "  " + b2, Ink: style.Ink{FG: t.FGSecondary}},
				text.Span{Text: status, Ink: style.Ink{FG: stCol}},
			),
		)
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0}, rows...)
}

func renderTodosRail(t style.Theme, todos *agentv1.Todos) element.Node {
	items := todos.GetTodos()
	done := 0
	var rows []element.Node
	for _, it := range items {
		mark := "○"
		col := t.FGSecondary
		switch it.GetStatus() {
		case "completed", "done":
			mark = "✓"
			col = t.Success
			done++
		case "in_progress", "running":
			mark = "●"
			col = t.Primary
		}
		rows = append(rows, component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord},
			text.Span{Text: "  " + mark + " ", Ink: style.Ink{FG: col}},
			text.Span{Text: it.GetContent(), Ink: style.Ink{FG: col}},
		))
	}
	head := component.Text(fmt.Sprintf("Tasks (%d/%d)", done, len(items)), style.Style{FG: t.FGSecondary, Attrs: style.Bold})
	return kit.StillPanel(t, -1, 2, 1, head, component.Col(component.Props{Width: style.Full, Gap: 0}, rows...))
}

func renderNoted(t style.Theme, n *agentv1.Notice) element.Node {
	col := t.FGSecondary
	switch n.GetKind() {
	case agentv1.NoticeKind_NOTICE_KIND_WARNING:
		col = t.Warning
	case agentv1.NoticeKind_NOTICE_KIND_FAILED, agentv1.NoticeKind_NOTICE_KIND_REFUSED:
		col = t.Danger
	case agentv1.NoticeKind_NOTICE_KIND_STEERED, agentv1.NoticeKind_NOTICE_KIND_QUEUED:
		col = t.Primary
	}
	return component.Text(n.GetText(), style.Style{FG: col, TextWrap: style.WrapWord})
}

func renderRemedyCard(t style.Theme, tone style.Tone, words string, remedies []*agentv1.Remedy, onRemedy func(*agentv1.Remedy)) element.Node {
	nodes := []element.Node{
		component.Text(words, style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}),
	}
	if len(remedies) > 0 {
		var btns []element.Node
		for i, rem := range remedies {
			r := rem
			if i == 0 {
				btns = append(btns, kit.PrimaryBtn("rem-"+r.GetLabel(), r.GetLabel(), style.Primary, func() {
					if onRemedy != nil {
						onRemedy(r)
					}
				}))
			} else {
				btns = append(btns, kit.SecondaryBtn("rem-"+r.GetLabel(), r.GetLabel(), style.Neutral, func() {
					if onRemedy != nil {
						onRemedy(r)
					}
				}))
			}
		}
		nodes = append(nodes, component.Row(component.Props{Gap: 1, FlexWrap: style.On}, btns...))
	}
	return kit.TintPanel(t, tone, 2, 0, nodes...)
}

func formatTokens(n int64) string {
	if n >= 1_000_000 {
		if n%1_000_000 == 0 {
			return fmt.Sprintf("%dM", n/1_000_000)
		}
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		if n%1_000 == 0 {
			return fmt.Sprintf("%dk", n/1_000)
		}
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}
