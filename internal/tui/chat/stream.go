package chat

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// StreamProps configures the full-width, flush-left conversation transcript stream.
type StreamProps struct {
	Session         rt.SessionSnapshot
	Compact         bool
	ExpandedTools   map[string]bool
	OnToggleTool    func(id string)
	OnRemedy        func(*agentv1.Remedy)
	OnExpandSaved   func(msgID int64, path string)
	OnLoadMoreSaved func(msgID int64, path string)
	SavedOutputs    map[string]string
	SavedHasMore    map[string]bool

	Sides         []*agentv1.SideResult // side questions and background tasks
	OnDismissSide func(taskID string)
	OnOpenSession func(id string)
	OnMessageMenu func(msg *sessionsv1.Message, at style.Point)
	OnSubagents   func()
	OnRoute       func(nav.Route)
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
		} else if p.Session.SessionID != "" {
			items = append(items, kit.LoadingRow(t, "Loading session..."))
		}
		return kit.KeyedScrollBody("stream-"+p.Session.SessionID, true, items...)
	}

	if ctrl := tr.Control(); ctrl != nil {
		if node := renderSessionControl(t, ctrl, p.OnRoute); node != nil {
			items = append(items, node)
		}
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
		if msg.GetDisplay() == "hidden" {
			continue
		}
		if msg.GetDisplay() == "extension_card" {
			items = append(items, renderExtensionCard(t, msg))
			continue
		}
		if msg.GetSummary() {
			items = append(items, renderCompactionSummary(t, msg))
			continue
		}

		switch msg.GetRole() {
		case sessionsv1.Role_ROLE_USER:
			items = append(items, messageTarget(t, msg, p, renderUserTurn(t, msg, p)))
		case sessionsv1.Role_ROLE_ASSISTANT:
			items = append(items, messageTarget(t, msg, p, renderAssistantTurn(t, entry, entries, p)))
		case sessionsv1.Role_ROLE_TOOL:
			items = append(items, renderToolResult(t, nil, msg, p))
		}
	}

	if progress := tr.Progress(); len(progress) > 0 {
		items = append(items, renderToolProgress(t, progress))
	}

	if mix := tr.Mixture(); mix != nil && mix.GetKind() != "" {
		if node := renderMixtureStatus(t, mix); node != nil {
			items = append(items, node)
		}
	}

	if subs := tr.Subagents(); len(subs) > 0 {
		items = append(items, renderSubagentTree(t, subs, p.OnSubagents))
	}

	if todos := tr.Todos(); todos != nil && len(todos.GetTodos()) > 0 {
		items = append(items, renderTodosRail(t, todos))
	}

	for _, side := range p.Sides {
		items = append(items, renderSide(t, side, p))
	}

	draftText, draftReason := tr.Draft()
	if act := strings.TrimSpace(p.Session.Activity); act != "" && !isGenericActivity(act) && (p.Session.Busy || draftText == "") {
		items = append(items, component.Text("◇ "+act, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}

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

	// Suppress duplicate generic Failure card when SignIn or Exhausted already explains the failure with tailored remedies.
	si := tr.SignIn()
	ex := tr.Exhausted()
	hasSpecific := (si != nil && si.GetWords() != "") || (ex != nil && ex.GetWords() != "")
	if f := tr.Failure(); f != nil && f.GetMessage() != "" && !hasSpecific {
		items = append(items, renderRemedyCard(t, style.Danger, f.GetMessage(), f.GetRemedies(), p.OnRemedy))
	}
	if si != nil && si.GetWords() != "" {
		items = append(items, renderRemedyCard(t, style.Warning, si.GetWords(), si.GetRemedies(), p.OnRemedy))
	}
	if ex != nil && ex.GetWords() != "" {
		words := ex.GetWords()
		if r := ex.GetResets(); r != nil {
			at := r.AsTime().Local().Format("15:04")
			if !strings.Contains(words, at) {
				words += " Resets at " + at + "."
			}
		}
		items = append(items, renderRemedyCard(t, style.Warning, words, ex.GetRemedies(), p.OnRemedy))
	}

	return kit.KeyedScrollBody("stream-"+p.Session.SessionID, true, items...)
}

func renderSessionControl(t style.Theme, ctrl *agentv1.SessionControl, onRoute func(nav.Route)) element.Node {
	var goalText string
	if g := ctrl.GetGoal(); g != nil && g.GetText() != "" && g.GetStatus() != "cleared" {
		status := strings.TrimSpace(g.GetStatus())
		desc := "Goal: " + g.GetText()
		if status != "" {
			desc += " (" + status + ")"
		}
		if g.GetMaxTurns() > 0 {
			desc += fmt.Sprintf(" · turn %d/%d", g.GetTurnsUsed(), g.GetMaxTurns())
		}
		if w := strings.TrimSpace(g.GetWaiting()); w != "" {
			desc += " · waiting: " + w
		}
		goalText = desc
	}
	var autoBtn element.Node
	if n := len(ctrl.GetAutomations()); n > 0 {
		lbl := kit.Plural(n, "active automation", "active automations")
		if onRoute != nil {
			autoBtn = kit.PlainBtn("chat-active-automations", lbl+" →", t.Primary, true, func() {
				onRoute(nav.CanvasRoute(nav.ViewAutomations, "schedules", "", "cron", ""))
			})
		} else {
			autoBtn = component.Text(lbl, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off})
		}
	}
	var goalNode element.Node
	if goalText != "" {
		if onRoute != nil {
			goalNode = component.Box(component.Props{
				ID:         "chat-active-goal",
				Label:      goalText,
				Tooltip:    "Open Goals in Work",
				Role:       "button",
				Focusable:  false,
				FlexGrow:   1,
				FlexBasis:  style.Zero,
				MinWidth:   style.Cells(20),
				MouseShape: style.MouseShapePointer,
				FG:         t.FGSecondary,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.Primary, Underline: style.UnderlineSingle}},
				},
				OnClick: func(*event.MouseEvent) {
					onRoute(nav.CanvasRoute(nav.ViewWork, "goals", "", "goals", ""))
				},
			}, component.Text(goalText, style.Style{TextWrap: style.WrapWord}))
		} else {
			goalNode = component.Text(goalText, style.Style{FG: t.FGSecondary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(20), TextWrap: style.WrapWord})
		}
	}
	if goalNode == nil && autoBtn == nil {
		return nil
	}
	if goalNode == nil {
		return kit.StillPanel(t, -1, 2, 0, autoBtn)
	}
	if autoBtn == nil {
		return kit.StillPanel(t, -1, 2, 0, goalNode)
	}
	return kit.StillPanel(t, -1, 2, 0,
		component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            2,
			FlexWrap:       style.On,
		},
			goalNode,
			autoBtn,
		),
	)
}

func renderExtensionCard(t style.Theme, msg *sessionsv1.Message) element.Node {
	var card struct {
		Extension string `json:"extension"`
		Title     string `json:"title"`
		Text      string `json:"text"`
	}
	raw := cmp.Or(msg.GetShown(), msg.GetText())
	_ = json.Unmarshal([]byte(raw), &card)
	title := strings.TrimSpace(card.Title)
	ext := strings.TrimSpace(card.Extension)
	body := strings.TrimSpace(card.Text)
	if body == "" {
		body = strings.TrimSpace(msg.GetText())
	}
	var headParts []string
	if ext != "" {
		headParts = append(headParts, ext)
	}
	if title != "" {
		headParts = append(headParts, title)
	}
	if len(headParts) == 0 {
		headParts = append(headParts, "Extension")
	}
	var nodes []element.Node
	nodes = append(nodes, component.Text(strings.Join(headParts, " · "), style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapWord}))
	if body != "" {
		nodes = append(nodes, component.Markdown(component.MarkdownProps{
			Props:    component.Props{Width: style.Full},
			Content:  body,
			WrapCode: true,
		}))
	}
	return kit.StillPanel(t, -1, 2, 1, nodes...)
}

func renderCompactionSummary(t style.Theme, msg *sessionsv1.Message) element.Node {
	head := "Context summary"
	if n := int(msg.GetCompactedMessages()); n > 0 {
		head = fmt.Sprintf("Context summary (%s compacted)", kit.Plural(n, "message", "messages"))
	}
	body := strings.TrimSpace(cmp.Or(msg.GetShown(), msg.GetText()))
	var nodes []element.Node
	nodes = append(nodes, component.Text(head, style.Style{FG: t.FGSecondary, Attrs: style.Bold}))
	if body != "" {
		nodes = append(nodes, component.Markdown(component.MarkdownProps{
			Props:    component.Props{Width: style.Full},
			Content:  body,
			WrapCode: true,
		}))
	}
	return kit.StillPanel(t, -1, 2, 1, nodes...)
}

func renderToolProgress(t style.Theme, progress map[string]*agentv1.Progress) element.Node {
	keys := make([]string, 0, len(progress))
	for k := range progress {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var rows []element.Node
	for _, k := range keys {
		pr := progress[k]
		if pr == nil {
			continue
		}
		name := humanizeToolName(pr.GetName())
		if name == "" {
			name = "Tool"
		}
		var parts []string
		parts = append(parts, name)
		if tot := pr.GetTotal(); tot > 0 {
			pct := int((pr.GetProgress() / tot) * 100)
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			parts = append(parts, fmt.Sprintf("%d%%", pct))
		}
		if msg := strings.TrimSpace(pr.GetMessage()); msg != "" {
			parts = append(parts, msg)
		}
		rows = append(rows, component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord},
			text.Span{Text: "  … ", Ink: style.Ink{FG: t.Primary, Attrs: style.Bold}},
			text.Span{Text: strings.Join(parts, " · "), Ink: style.Ink{FG: t.FGSecondary}},
		))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0}, rows...)
}

func renderMixtureStatus(t style.Theme, mix *agentv1.Mixture) element.Node {
	var parts []string
	if preset := strings.TrimSpace(mix.GetPreset()); preset != "" {
		parts = append(parts, "Mixture: "+preset)
	} else {
		parts = append(parts, "Mixture")
	}
	switch mix.GetKind() {
	case "asking":
		if mix.GetCount() > 0 {
			parts = append(parts, fmt.Sprintf("asking %s", kit.Plural(int(mix.GetCount()), "adviser", "advisers")))
		}
	case "progress", "reference":
		if mix.GetCount() > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d advisers done", mix.GetDone(), mix.GetCount()))
		}
		if lbl := strings.TrimSpace(mix.GetLabel()); lbl != "" {
			if mix.GetFailed() {
				parts = append(parts, lbl+" failed")
			} else {
				parts = append(parts, lbl)
			}
		}
	case "acting":
		if lbl := strings.TrimSpace(mix.GetLabel()); lbl != "" {
			parts = append(parts, "synthesizing with "+lbl)
		} else {
			parts = append(parts, "synthesizing")
		}
	default:
		if lbl := strings.TrimSpace(mix.GetLabel()); lbl != "" {
			parts = append(parts, lbl)
		}
	}
	return component.Text("◇ "+strings.Join(parts, " · "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord})
}

func renderInjections(t style.Theme, injections []*sessionsv1.Injection) element.Node {
	if len(injections) == 0 {
		return nil
	}
	var rows []element.Node
	for _, inj := range injections {
		if inj == nil {
			continue
		}
		src := cmp.Or(strings.TrimSpace(inj.GetFrom()), "external content")
		threats := strings.Join(inj.GetThreats(), ", ")
		if threats == "" {
			threats = "prompt injection"
		}
		line := fmt.Sprintf("▲ Security notice: %s in %s", threats, src)
		if did := strings.TrimSpace(inj.GetDid()); did != "" {
			line += " (" + did + ")"
		}
		rows = append(rows, component.Text(line, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
	}
	if len(rows) == 0 {
		return nil
	}
	return component.Col(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}, Gap: 0}, rows...)
}

func renderUserTurn(t style.Theme, msg *sessionsv1.Message, p StreamProps) element.Node {
	body := msg.GetShown()
	if body == "" {
		body = msg.GetText()
	}

	var topRight []element.Node
	if msg.GetCompacted() {
		topRight = append(topRight, component.Text("Compacted", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}))
	}
	if trig := messageActionTrigger(t, msg, p); trig != nil {
		topRight = append(topRight, trig)
	}

	var nodes []element.Node
	if len(topRight) > 0 {
		nodes = append(nodes, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Start, Gap: 2},
			component.Text(body, style.Style{FG: t.FGHighlight, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, topRight...),
		))
	} else {
		nodes = append(nodes, component.Text(body, style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}))
	}

	// Deduplicate @file:/@ref badges that are already displayed verbatim inside body.
	if atts := msg.GetAttachments(); len(atts) > 0 {
		var spans []text.Span
		for _, att := range atts {
			ref := strings.TrimSpace(att.GetReference())
			fail := strings.TrimSpace(att.GetFailure())
			if ref != "" && strings.Contains(body, ref) && fail == "" {
				continue
			}
			if len(spans) > 0 {
				spans = append(spans, text.Span{Text: "   "})
			}
			if fail != "" {
				lbl := ref
				if lbl == "" {
					lbl = "Attachment"
				}
				spans = append(spans, text.Span{Text: lbl + " (" + fail + ")", Ink: style.Ink{FG: t.Danger}})
			} else if ref != "" {
				spans = append(spans, text.Span{Text: ref, Ink: style.Ink{FG: t.Primary}})
			}
		}
		if len(spans) > 0 {
			nodes = append(nodes, component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord}, spans...))
		}
	}

	if media := msg.GetMedia(); len(media) > 0 {
		var mParts []string
		for _, m := range media {
			mime := cmp.Or(strings.TrimSpace(m.GetMimeType()), "media")
			if sz := int64(len(m.GetData())); sz > 0 {
				mParts = append(mParts, fmt.Sprintf("[%s · %s]", mime, kit.FormatBytes(sz)))
			} else {
				mParts = append(mParts, fmt.Sprintf("[%s]", mime))
			}
		}
		nodes = append(nodes, component.Text(strings.Join(mParts, "  "), style.Style{FG: t.Primary, TextWrap: style.WrapWord}))
	}

	if refused := strings.TrimSpace(msg.GetRefused()); refused != "" {
		nodes = append(nodes, component.Text("Refused: "+refused, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
	}
	if withheld := strings.TrimSpace(msg.GetWithheld()); withheld != "" {
		nodes = append(nodes, component.Text("Withheld: "+withheld, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
	}

	// Borderless FramePad tonal band (half-row pad + half-row margin, zero 0-pad slab, zero border bleed!)
	return kit.StillPanel(t, -1, 2, 1, nodes...)
}

func renderAssistantTurn(t style.Theme, entry icebath.Entry, all []icebath.Entry, p StreamProps) element.Node {
	msg := entry.Message
	sid := p.Session.SessionID
	var nodes []element.Node

	if msg.GetCompacted() {
		nodes = append(nodes, component.Text("  Compacted", style.Style{FG: t.FGDisabled}))
	}

	reason := strings.TrimSpace(cmp.Or(msg.GetShownReasoning(), msg.GetReasoning()))
	if reason != "" {
		rKey := fmt.Sprintf("%s:reason:%d", sid, msg.GetId())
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
		}, component.Text(fmt.Sprintf("◇ Reasoning (%d chars) %s", utf8.RuneCountInString(reason), chevron), style.Style{FG: t.FGDisabled})))
		if expanded {
			nodes = append(nodes, component.Text(reason, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
		}
	}

	if txt := strings.TrimSpace(msg.GetText()); txt != "" {
		nodes = append(nodes, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start},
			messageDot(t, msg, p),
			component.Markdown(component.MarkdownProps{
				Props:    component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				Content:  txt,
				WrapCode: true,
			}),
		))
	}

	if media := msg.GetMedia(); len(media) > 0 {
		var mParts []string
		for _, m := range media {
			mime := cmp.Or(strings.TrimSpace(m.GetMimeType()), "media")
			if sz := int64(len(m.GetData())); sz > 0 {
				mParts = append(mParts, fmt.Sprintf("[%s · %s]", mime, kit.FormatBytes(sz)))
			} else {
				mParts = append(mParts, fmt.Sprintf("[%s]", mime))
			}
		}
		nodes = append(nodes, component.Text("  "+strings.Join(mParts, "  "), style.Style{FG: t.Primary, TextWrap: style.WrapWord}))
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
			callKey := fmt.Sprintf("%s:call:%s", sid, call.GetId())
			if isRoutineCall(call, resMsg) && !p.ExpandedTools[callKey] {
				routineIDs = append(routineIDs, callKey)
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
				parts = append(parts, pluralCount(routineReads, "read %d file", "read %d files"))
			}
			if routineSearches > 0 {
				parts = append(parts, pluralCount(routineSearches, "searched %d pattern", "searched %d patterns"))
			}
			if routineShells > 0 {
				parts = append(parts, pluralCount(routineShells, "ran %d command", "ran %d commands"))
			}
			summary := capitalizeFirst(strings.Join(parts, ", "))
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
			}, component.Text("  "+summary+" ›", style.Style{FG: t.FGSecondary})))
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
	if len(res.GetInjections()) > 0 {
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
		title = humanizeToolName(call.GetName())
		if labels := call.GetLabels(); len(labels) > 0 {
			if txt := strings.TrimSpace(labels[0].GetText()); txt != "" {
				title = txt
			}
			preview = labels[0].GetPreview()
		}
	} else if res != nil && res.GetToolName() != "" {
		title = humanizeToolName(res.GetToolName())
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
	var detailNodes []element.Node
	if tr != nil {
		if errTxt := strings.TrimSpace(tr.GetError()); errTxt != "" {
			detailNodes = append(detailNodes, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
				component.Text(errTxt, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		switch tr.GetKind() {
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF:
			patch := res.GetShown()
			if patch == "" {
				patch = res.GetText()
			}
			if patch != "" {
				detailNodes = append(detailNodes, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
					component.DiffView(component.DiffViewProps{
						Props:    component.Props{Width: style.Full, MaxHeight: style.Cells(10), Overflow: style.OverflowScroll},
						FileName: preview,
						Patch:    patch,
						WordDiff: true,
					}),
				))
			}
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ:
			body := tr.GetText()
			if body == "" {
				body = res.GetText()
			}
			body = truncateRunes(body, 1200, "\n...")
			detailNodes = append(detailNodes, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
				component.CodeBlock(component.CodeBlockProps{
					Props:       component.Props{Width: style.Full, MaxHeight: style.Cells(10), Overflow: style.OverflowScroll},
					Code:        body,
					Language:    preview,
					LineNumbers: true,
				}),
			))
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_CONTENT_BLOCKS:
			if raw := tr.GetStructured(); raw != nil {
				detailNodes = append(detailNodes, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
					component.Inspector(component.InspectorProps{
						Props:    component.Props{Width: style.Full, MaxHeight: style.Cells(8), Overflow: style.OverflowScroll},
						Value:    raw.AsInterface(),
						MaxDepth: 3,
					}),
				))
			}
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_TASK_LIST:
			var todos []struct {
				Content string `json:"content"`
				Title   string `json:"title"`
				Status  string `json:"status"`
			}
			raw := cmp.Or(strings.TrimSpace(tr.GetText()), strings.TrimSpace(res.GetText()))
			if raw != "" {
				var wrap struct {
					Todos []struct {
						Content string `json:"content"`
						Title   string `json:"title"`
						Status  string `json:"status"`
					} `json:"todos"`
				}
				if json.Unmarshal([]byte(raw), &wrap) == nil {
					todos = wrap.Todos
				}
			}
			if len(todos) > 0 {
				var tRows []element.Node
				for _, td := range todos {
					lbl := cmp.Or(strings.TrimSpace(td.Content), strings.TrimSpace(td.Title))
					if lbl == "" {
						continue
					}
					mark, fg := "○ ", t.FGSecondary
					switch strings.ToLower(strings.TrimSpace(td.Status)) {
					case "done", "completed":
						mark, fg = "✓ ", t.Success
					case "in_progress", "running":
						mark, fg = "● ", t.Primary
					case "blocked", "failed":
						mark, fg = "✕ ", t.Danger
					}
					tRows = append(tRows, component.Text(mark+lbl, style.Style{FG: fg, TextWrap: style.WrapWord}))
				}
				if len(tRows) > 0 {
					detailNodes = append(detailNodes, component.Col(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}, Gap: 0}, tRows...))
				}
			}
		case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DELEGATION:
			if del := tr.GetDelegation(); del != nil {
				var dRows []element.Node
				headBits := []string{}
				if act := strings.TrimSpace(del.GetAction()); act != "" {
					headBits = append(headBits, act)
				}
				if st := strings.TrimSpace(del.GetStatus()); st != "" {
					headBits = append(headBits, st)
				}
				if del.GetTotalSeconds() > 0 {
					headBits = append(headBits, fmt.Sprintf("%.1fs", del.GetTotalSeconds()))
				}
				if len(headBits) > 0 || del.GetNote() != "" {
					line := strings.Join(headBits, " · ")
					if n := strings.TrimSpace(del.GetNote()); n != "" {
						if line != "" {
							line += " — " + n
						} else {
							line = n
						}
					}
					dRows = append(dRows, component.Text(line, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				for _, g := range del.GetGoals() {
					if g = strings.TrimSpace(g); g != "" {
						dRows = append(dRows, component.Text("• "+g, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
					}
				}
				if len(dRows) > 0 {
					detailNodes = append(detailNodes, component.Col(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}, Gap: 0}, dRows...))
				}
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
			body = truncateRunes(body, 600, "...")
			if body != "" {
				detailNodes = append(detailNodes, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
					component.CodeBlock(component.CodeBlockProps{
						Props: component.Props{Width: style.Full, MaxHeight: style.Cells(8), Overflow: style.OverflowScroll},
						Code:  body,
					}),
				))
			}
		}

		if saved := tr.GetSaved(); len(saved) > 0 && p.OnExpandSaved != nil {
			sid := p.Session.SessionID
			for si, savedFile := range saved {
				sf := savedFile
				sKey := fmt.Sprintf("%s:%d:%s", sid, res.GetId(), sf.GetPath())
				if loaded, ok := p.SavedOutputs[sKey]; ok {
					var sCol []element.Node
					if len(saved) > 1 && sf.GetPath() != "" {
						sCol = append(sCol, component.Text(sf.GetPath(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}))
					}
					sCol = append(sCol, component.CodeBlock(component.CodeBlockProps{
						Props: component.Props{Width: style.Full, MaxHeight: style.Cells(14), Overflow: style.OverflowScroll},
						Code:  loaded,
					}))
					if p.SavedHasMore[sKey] && p.OnLoadMoreSaved != nil {
						sCol = append(sCol, kit.PlainBtn(fmt.Sprintf("saved-more-%s-%d", callID, si), "Load more output", t.Primary, true, func() {
							p.OnLoadMoreSaved(res.GetId(), sf.GetPath())
						}))
					}
					detailNodes = append(detailNodes, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 4}},
						component.Col(component.Props{Width: style.Full, Gap: 0}, sCol...),
					))
				} else {
					lbl := fmt.Sprintf("  ▸ Load saved output (%d chars)", sf.GetChars())
					if len(saved) > 1 && sf.GetPath() != "" {
						lbl = fmt.Sprintf("  ▸ Load %s (%d chars)", filepath.Base(sf.GetPath()), sf.GetChars())
					}
					btnID := "saved-" + callID
					if si > 0 {
						btnID = fmt.Sprintf("saved-%s-%d", callID, si)
					}
					detailNodes = append(detailNodes, component.Box(component.Props{
						ID:         btnID,
						Label:      lbl,
						Tooltip:    sf.GetPath(),
						Role:       "button",
						Focusable:  false,
						Width:      style.Full,
						FlexShrink: style.On,
						MinWidth:   style.Zero,
						MouseShape: style.MouseShapePointer,
						OnClick: func(*event.MouseEvent) {
							p.OnExpandSaved(res.GetId(), sf.GetPath())
						},
					}, component.Text(lbl, style.Style{FG: t.Primary, TextWrap: style.WrapTruncate})))
				}
			}
		}
	}

	if injNode := renderInjections(t, res.GetInjections()); injNode != nil {
		detailNodes = append(detailNodes, injNode)
	}

	if len(detailNodes) == 0 {
		return header
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1}, append([]element.Node{header}, detailNodes...)...)
}

func pluralCount(n int, singular, plural string) string {
	if n == 1 {
		return fmt.Sprintf(singular, n)
	}
	return fmt.Sprintf(plural, n)
}

func capitalizeFirst(s string) string {
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[size:]
}

// humanizeToolName turns raw snake_case or dotted tool identifiers (e.g. "edit_file") into plain English ("Edit file").
func humanizeToolName(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return "Tool"
	}
	if !strings.ContainsAny(s, "_-.") && unicode.IsUpper(rune(s[0])) {
		return s
	}
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == '.'
	})
	if len(parts) == 0 {
		return s
	}
	joined := strings.Join(parts, " ")
	return capitalizeFirst(joined)
}

// truncateRunes trims s to at most maxRunes Unicode runes without splitting multibyte UTF-8 sequences.
func truncateRunes(s string, maxRunes int, suffix string) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i] + suffix
		}
		count++
	}
	return s
}

func renderSubagentTree(t style.Theme, subs []*agentv1.Subagent, onOpen func()) element.Node {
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
		component.Row(component.Props{
			ID:         "chat-subagents",
			Label:      head,
			Tooltip:    "Manage subagents",
			Role:       "button",
			Gap:        1,
			AlignItems: style.Center,
			MouseShape: style.MouseShapePointer,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.Primary}},
			},
			OnClick: func(*event.MouseEvent) {
				if onOpen != nil {
					onOpen()
				}
			},
		},
			component.Text("●", style.Style{FG: t.Primary, FlexShrink: style.Off}),
			component.Text(head, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			component.Text("Manage ›", style.Style{FG: t.Primary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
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
	parentByID := make(map[string]string, len(items))
	for _, it := range items {
		if id := it.GetId(); id != "" {
			parentByID[id] = it.GetParent()
		}
	}
	depthOf := func(it *agentv1.Todo) int {
		d := 0
		cur := it.GetParent()
		seen := map[string]bool{it.GetId(): true}
		for cur != "" && d < 4 && !seen[cur] {
			seen[cur] = true
			d++
			cur = parentByID[cur]
		}
		return d
	}

	done := 0
	var rows []element.Node
	for _, it := range items {
		mark := "○"
		col := t.FGSecondary
		var attrs style.Attr
		switch strings.ToLower(strings.TrimSpace(it.GetStatus())) {
		case "completed", "done":
			mark = "✓"
			col = t.Success
			done++
		case "in_progress", "running":
			mark = "●"
			col = t.Primary
		case "cancelled", "canceled":
			mark = "✕"
			col = t.FGDisabled
			attrs = style.Strikethrough
		}
		indent := strings.Repeat("  ", depthOf(it)+1)
		rows = append(rows, component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord},
			text.Span{Text: indent + mark + " ", Ink: style.Ink{FG: col}},
			text.Span{Text: it.GetContent(), Ink: style.Ink{FG: col, Attrs: attrs}},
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

func isGenericActivity(s string) bool {
	switch strings.ToLower(strings.TrimRight(strings.TrimSpace(s), ".…")) {
	case "flowing", "working":
		return true
	default:
		return false
	}
}
