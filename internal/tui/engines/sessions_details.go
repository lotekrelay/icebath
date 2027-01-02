package engines

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const (
	sessionPageSize     = 30
	sessionTimelineSize = 100
	sessionPreviewChars = 600
)

type sessionDetailsState struct {
	Rev        uint64
	Loaded     bool
	Err        string
	Busy       bool
	Session    *sessionsv1.Session
	Recap      *sessionsv1.RecapResponse
	Lost       []*sessionsv1.Admission
	LostLoaded bool
	Discard    string // result of the last discard

	PromptsLoaded bool
	Prompts       []*sessionsv1.TimelineEntry
	PromptTotal   int32
	PromptNext    int64

	MessagesLoaded bool
	Messages       []*sessionsv1.Message
	OlderCursor    string
	NewerOffset    int32 // offset of the first message after the shown ones, or 0 when none follow
	AnchorID       int64
	AnchorRev      int
}

// SessionDetailsDialogProps configures the details dialog of one session.
type SessionDetailsDialogProps struct {
	Runtime    *rt.Runtime
	Session    *sessionsv1.Session
	OnClose    func()
	OnOpen     func(id string)
	OnContinue func(id string)
}

// SessionDetailsDialog shows a session's recap, its prompts, and its stored messages in pages.
var SessionDetailsDialog = component.New(func(c *state.Ctx, p SessionDetailsDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	storeRef := state.UseRef(c, state.NewStore(sessionDetailsState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	seqRef := state.UseRef[uint64](c, 0)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)
	anchorRef := state.UseRef[*element.Host](c, nil)
	section, setSection := state.UseState(c, "summary")
	confirmDiscard, setConfirmDiscard := state.UseState(c, false)

	update := func(fn func(*sessionDetailsState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	id, profile := p.Session.GetId(), p.Session.GetProfile()

	cancelActive := func() {
		muRef.Current.Lock()
		fn := cancelRef.Current
		cancelRef.Current = nil
		muRef.Current.Unlock()
		if fn != nil {
			fn()
		}
	}

	// run cancels any older in-flight call, sequences responses, and reports errors cleanly.
	run := func(call func(ctx context.Context, svcs *rt.Services) error) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Sessions == nil {
			update(func(s *sessionDetailsState) { s.Loaded, s.Err = true, "Disconnected from server" })
			return
		}
		cancelActive()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		muRef.Current.Lock()
		seqRef.Current++
		seq := seqRef.Current
		cancelRef.Current = cancel
		muRef.Current.Unlock()

		update(func(s *sessionDetailsState) { s.Busy, s.Err = true, "" })
		go func() {
			defer cancel()
			err := call(bg, svcs)
			muRef.Current.Lock()
			stale := seqRef.Current != seq || bg.Err() != nil
			muRef.Current.Unlock()
			if stale {
				return
			}
			update(func(s *sessionDetailsState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
			})
		}()
	}

	loadSummary := func() {
		run(func(ctx context.Context, svcs *rt.Services) error {
			recap, err := svcs.Sessions.Recap(ctx, &sessionsv1.RecapRequest{Id: id, Profile: profile})
			// The list fills in the last turn's status, which the sidebar does not ask for.
			listed, listErr := svcs.Sessions.List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{
				Ids: []string{id}, Profile: profile, Status: true, Limit: 1,
				IncludeArchived: true, IncludeHidden: true, IncludeChildren: true, IncludeEmpty: true,
			}})
			lostResp, lostErr := svcs.Sessions.Lost(ctx, &sessionsv1.LostRequest{Session: id, Profile: profile})
			update(func(s *sessionDetailsState) {
				s.Loaded = true
				s.Recap = recap
				if len(listed.GetSessions()) > 0 {
					s.Session = listed.GetSessions()[0]
				}
				s.LostLoaded = lostErr == nil
				s.Lost = lostResp.GetAdmissions()
			})
			if err != nil {
				return err
			}
			return listErr
		})
	}
	loadPrompts := func(after int64) {
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Timeline(ctx, &sessionsv1.TimelineRequest{Id: id, Profile: profile, Limit: sessionTimelineSize, After: after})
			if err != nil {
				return err
			}
			update(func(s *sessionDetailsState) {
				if after == 0 {
					s.Prompts = nil
				}
				s.PromptsLoaded = true
				s.Prompts = append(append([]*sessionsv1.TimelineEntry(nil), s.Prompts...), resp.GetEntries()...)
				s.PromptTotal = resp.GetTotal()
				s.PromptNext = 0
				if resp.GetMore() {
					s.PromptNext = resp.GetNext()
				}
			})
			return nil
		})
	}
	loadLatest := func() {
		run(func(ctx context.Context, svcs *rt.Services) error {
			limit := int32(sessionPageSize)
			resp, err := svcs.Sessions.Page(ctx, &sessionsv1.PageRequest{
				Id: id, Profile: profile, View: "display", Limit: &limit, Latest: true, IncludeLineage: true, ToolPreviewChars: sessionPreviewChars,
			})
			if err != nil {
				return err
			}
			msgs := resp.GetMessages()
			update(func(s *sessionDetailsState) {
				s.MessagesLoaded = true
				s.Messages, s.OlderCursor, s.NewerOffset = msgs, "", 0
				if resp.GetHasMore() {
					s.OlderCursor = resp.GetNextCursor()
				}
				if len(msgs) > 0 {
					s.AnchorID = msgs[len(msgs)-1].GetId()
					s.AnchorRev++
				}
			})
			return nil
		})
	}
	loadOlder := func() {
		cursor := snap.OlderCursor
		run(func(ctx context.Context, svcs *rt.Services) error {
			limit := int32(sessionPageSize)
			resp, err := svcs.Sessions.Page(ctx, &sessionsv1.PageRequest{
				Id: id, Profile: profile, View: "display", Limit: &limit, Latest: true, Before: cursor, IncludeLineage: true, ToolPreviewChars: sessionPreviewChars,
			})
			if err != nil {
				return err
			}
			update(func(s *sessionDetailsState) {
				if len(s.Messages) > 0 {
					s.AnchorID = s.Messages[0].GetId()
					s.AnchorRev++
				}
				s.Messages = append(append([]*sessionsv1.Message(nil), resp.GetMessages()...), s.Messages...)
				s.OlderCursor = ""
				if resp.GetHasMore() {
					s.OlderCursor = resp.GetNextCursor()
				}
			})
			return nil
		})
	}
	loadNewer := func() {
		offset := snap.NewerOffset
		run(func(ctx context.Context, svcs *rt.Services) error {
			limit := int32(sessionPageSize)
			resp, err := svcs.Sessions.Page(ctx, &sessionsv1.PageRequest{
				Id: id, Profile: profile, View: "display", Limit: &limit, Offset: offset, IncludeLineage: true, ToolPreviewChars: sessionPreviewChars,
			})
			if err != nil {
				return err
			}
			update(func(s *sessionDetailsState) {
				s.Messages = append(append([]*sessionsv1.Message(nil), s.Messages...), resp.GetMessages()...)
				s.NewerOffset = 0
				if resp.GetHasMore() {
					s.NewerOffset = offset + int32(len(resp.GetMessages()))
				}
			})
			return nil
		})
	}
	jump := func(message int64) {
		setSection("messages")
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Jump(ctx, &sessionsv1.JumpRequest{Id: id, Profile: profile, Message: message, Limit: sessionPageSize, ToolPreviewChars: sessionPreviewChars})
			if err != nil {
				return err
			}
			if !resp.GetFound() {
				return fmt.Errorf("This prompt is no longer in the session.")
			}
			update(func(s *sessionDetailsState) {
				s.MessagesLoaded = true
				s.Messages, s.OlderCursor, s.NewerOffset = resp.GetMessages(), "", 0
				if resp.GetHasOlder() {
					s.OlderCursor = resp.GetNextCursor()
				}
				if resp.GetHasNewer() {
					s.NewerOffset = resp.GetOffset() + resp.GetReturned()
				}
				if len(s.Messages) > 0 {
					s.AnchorID = s.Messages[0].GetId()
					s.AnchorRev++
				}
			})
			return nil
		})
	}
	expand := func(message int64) {
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Expand(ctx, &sessionsv1.ExpandRequest{Id: id, Profile: profile, Message: message, Lineage: true})
			if err != nil {
				return err
			}
			full := resp.GetMessage()
			if full == nil {
				return fmt.Errorf("This message is no longer in the session.")
			}
			update(func(s *sessionDetailsState) {
				msgs := append([]*sessionsv1.Message(nil), s.Messages...)
				for i, m := range msgs {
					if m.GetId() == message {
						msgs[i] = full
					}
				}
				s.Messages = msgs
			})
			return nil
		})
	}
	discard := func() {
		setConfirmDiscard(false)
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Discard(ctx, &sessionsv1.DiscardRequest{Session: id, Profile: profile, RequestId: rand.Text()})
			if err != nil {
				return err
			}
			said := "Nothing to discard"
			if n := len(resp.GetDiscarded()); n == 1 {
				said = "Discarded 1 interrupted turn"
			} else if n > 1 {
				said = fmt.Sprintf("Discarded %d interrupted turns", n)
			}
			update(func(s *sessionDetailsState) {
				s.Discard = said
				s.Lost = nil
			})
			return nil
		})
	}

	state.UseEffect(c, func() state.Cleanup {
		cancelActive()
		setSection("summary")
		setConfirmDiscard(false)
		storeRef.Current.Set(sessionDetailsState{})
		loadSummary()
		return cancelActive
	}, state.On(p.Runtime, id, profile))

	// Keep the reading position when a page loads.
	state.UseLayoutEffect(c, func() state.Cleanup {
		if anchorRef.Current != nil {
			anchorRef.Current.ScrollIntoView(style.Start)
		}
		return nil
	}, state.On(snap.AnchorRev, section))

	pick := func(next string) {
		setSection(next)
		if next == "prompts" && !snap.PromptsLoaded {
			loadPrompts(0)
		}
		if next == "messages" && !snap.MessagesLoaded {
			loadLatest()
		}
	}

	sess := p.Session
	if snap.Session != nil {
		sess = snap.Session
	}

	tabs := kit.SegmentedBar("sess-details", []kit.SegmentOption{
		{Label: "Summary", Value: "summary"},
		{Label: "Prompts", Value: "prompts"},
		{Label: "Messages", Value: "messages"},
	}, section, pick)
	var body []element.Node
	if snap.Err != "" {
		body = append(body, sessionError(t, snap.Err))
	}

	switch section {
	case "summary":
		if !snap.Loaded {
			body = append(body, kit.LoadingRow(t, "Loading session..."))
			break
		}
		body = append(body, renderSessionSummary(t, sess, snap.Recap)...)
		if snap.Discard != "" {
			body = append(body, component.Text(snap.Discard, style.Style{FG: t.FGSecondary}))
		} else if !sess.GetTurnRunning() && (len(snap.Lost) > 0 || (!snap.LostLoaded && sess.GetStatus() == "interrupted")) {
			title, meta, desc := "Last turn interrupted", "", "Discard it to send new messages."
			if n := len(snap.Lost); n > 0 {
				if n == 1 {
					title = "1 interrupted turn waiting"
				} else {
					title = fmt.Sprintf("%d interrupted turns waiting", n)
				}
				last := snap.Lost[n-1]
				if at := last.GetStarted(); at != nil {
					meta = sessionTime(at.AsTime())
				} else if at := last.GetCreated(); at != nil {
					meta = sessionTime(at.AsTime())
				}
				if snippet := strings.Join(strings.Fields(last.GetText()), " "); snippet != "" {
					desc = snippet + " — Discard to accept new messages, or continue the turn."
				} else {
					desc = "Discard to accept new messages, or continue the turn."
				}
			}
			var lostBtns []element.Node
			if p.OnContinue != nil {
				lostBtns = append(lostBtns, kit.PrimaryBtn("sess-details-continue", "Continue", style.Primary, func() {
					p.OnContinue(id)
				}))
			}
			lostBtns = append(lostBtns, kit.SecondaryBtn("sess-details-discard", "Discard", style.Danger, func() { setConfirmDiscard(true) }))
			body = append(body, kit.ListRow(t, title, meta, desc, lostBtns...))
		}

	case "prompts":
		if !snap.PromptsLoaded {
			if snap.Err == "" {
				body = append(body, kit.LoadingRow(t, "Loading prompts..."))
			}
			break
		}
		if len(snap.Prompts) == 0 {
			body = append(body, kit.EmptyState(t, "No prompts yet", "", nil))
			break
		}
		var rows []element.Node
		for _, e := range snap.Prompts {
			entry := e
			fg := t.FG
			label := strings.Join(strings.Fields(entry.GetPreview()), " ")
			if entry.GetSummary() {
				fg = t.FGSecondary
				label = "Summary: " + label
			}
			rows = append(rows, component.Row(component.Props{
				ID:         fmt.Sprintf("sess-prompt-%d", entry.GetMessage()),
				Label:      label,
				Role:       "button",
				Width:      style.Full,
				Gap:        2,
				FG:         fg,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
				},
				OnClick: func(*event.MouseEvent) { jump(entry.GetMessage()) },
			},
				component.Text(label, style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate}),
				component.Text(sessionTime(entry.GetTime().AsTime()), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))
		if snap.PromptNext > 0 {
			left := int(snap.PromptTotal) - len(snap.Prompts)
			body = append(body,
				kit.Hairline(t, 1),
				kit.PlainBtn("sess-prompts-more", fmt.Sprintf("Load more (%d left)", left), t.Primary, true, func() { loadPrompts(snap.PromptNext) }),
			)
		}

	case "messages":
		if !snap.MessagesLoaded {
			if snap.Err == "" {
				body = append(body, kit.LoadingRow(t, "Loading messages..."))
			}
			break
		}
		if len(snap.Messages) == 0 {
			body = append(body, kit.EmptyState(t, "No messages yet", "", nil))
			break
		}
		if snap.OlderCursor != "" {
			body = append(body, kit.PlainBtn("sess-messages-older", "Load older", t.Primary, true, loadOlder))
		}
		msgCount := 0
		for _, m := range snap.Messages {
			node := renderSessionMessage(t, m, expand)
			if node == nil {
				continue
			}
			if msgCount > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			msgCount++
			props := component.Props{Key: fmt.Sprintf("msg-%d", m.GetId()), Width: style.Full, FlexShrink: style.Off}
			if m.GetId() == snap.AnchorID {
				props.Ref = anchorRef
			}
			body = append(body, component.Box(props, node))
		}
		if snap.NewerOffset > 0 {
			body = append(body, kit.PlainBtn("sess-messages-newer", "Load newer", t.Primary, true, loadNewer))
		}
	}

	var footer element.Node
	if snap.Busy && snap.Loaded {
		footer = component.Text("Loading...", style.Style{FG: t.FGSecondary})
	}
	dialog := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "sess-details-dialog",
		Title:      sessionName(sess),
		SubHeader:  tabs,
		MaxWidth:   92,
		Height:     sessionDialogHeight(vp),
		OnClose:    p.OnClose,
		FooterLeft: footer,
		Actions: []element.Node{
			kit.SecondaryBtn("sess-details-done", "Close", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("sess-details-open", "Open session", style.Primary, func() {
				p.OnClose()
				p.OnOpen(id)
			}),
		},
	}, kit.KeyedScrollBody("sess-details-"+section, false, body...))
	if !confirmDiscard {
		return dialog
	}
	return element.Fragment(dialog, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
		ID:           "sess-discard-confirm",
		Title:        "Discard interrupted turn?",
		Message:      "You won't be able to continue this turn later. Earlier messages are kept.",
		ConfirmLabel: "Discard",
		ConfirmTone:  style.Danger,
		OnCancel:     func() { setConfirmDiscard(false) },
		OnConfirm:    discard,
	}))
})

func sessionTime(at time.Time) string {
	if at.Unix() <= 0 {
		return ""
	}
	return at.Local().Format("2006-01-02 15:04")
}

func renderSessionSummary(t style.Theme, s *sessionsv1.Session, recap *sessionsv1.RecapResponse) []element.Node {
	var rows []element.Node
	add := func(label, value string) {
		if value = strings.TrimSpace(value); value == "" {
			return
		}
		rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(12), TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Text(value, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
		))
	}

	add("Folder", s.GetDirectory())
	add("Branch", s.GetGitBranch())
	model := s.GetModel()
	if s.GetProvider() != "" && model != "" {
		model += " · " + s.GetProvider()
	}
	add("Model", model)
	if s.GetCreated() != nil {
		add("Created", sessionTime(s.GetCreated().AsTime()))
	}
	if s.GetUpdated() != nil {
		add("Last active", sessionTime(s.GetUpdated().AsTime()))
	}
	if u := s.GetUsage(); u.GetInput()+u.GetOutput() > 0 {
		add("Tokens", fmt.Sprintf("%d in · %d out", u.GetInput(), u.GetOutput()))
	}
	add("Session ID", s.GetId())

	if recap != nil {
		add("Messages", fmt.Sprintf("%d user · %d assistant · %d tool results", recap.GetUserTurns(), recap.GetAssistantTurns(), recap.GetToolResults()))
		var tools []string
		for _, tool := range recap.GetTools() {
			tools = append(tools, fmt.Sprintf("%s (%d)", tool.GetName(), tool.GetCalls()))
		}
		add("Tools", strings.Join(tools, ", "))
		add("Files", strings.Join(recap.GetFiles(), "\n"))
		add("Last prompt", recap.GetLastAsk())
		add("Last reply", recap.GetLastReply())
	}
	return []element.Node{component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...)}
}

// renderSessionMessage renders one stored message with the chat stream's marks. onExpand may be nil.
func renderSessionMessage(t style.Theme, m *sessionsv1.Message, onExpand func(int64)) element.Node {
	if m == nil || m.GetRemoved() || m.GetModelOnly() {
		return nil
	}
	body := strings.TrimSpace(m.GetShown())
	if body == "" || m.GetDisplay() == "extension_card" {
		body = strings.TrimSpace(m.GetText())
	}

	mark, markFG := "●", t.Primary
	var nodes []element.Node
	switch {
	case m.GetSummary():
		mark, markFG = "◇", t.FGSecondary
		nodes = append(nodes,
			component.Text("Summary", style.Style{FG: t.FGSecondary, Attrs: style.Bold}),
			kit.TextOrNil(body, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		)
	case m.GetRole() == sessionsv1.Role_ROLE_USER:
		mark = "❯"
		nodes = append(nodes, kit.TextOrNil(body, style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}))
	case m.GetRole() == sessionsv1.Role_ROLE_TOOL:
		mark, markFG = "✓", t.Success
		if m.GetFailed() {
			mark, markFG = "✕", t.Danger
		}
		name := m.GetToolName()
		if name == "" {
			name = "Tool"
		}
		nodes = append(nodes,
			component.Text(name, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			kit.TextOrNil(body, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		)
	default:
		if body != "" {
			nodes = append(nodes, component.Markdown(component.MarkdownProps{
				Props:    component.Props{Width: style.Full},
				Content:  body,
				WrapCode: true,
			}))
		}
		for _, call := range m.GetToolCalls() {
			title, preview := call.GetName(), ""
			if labels := call.GetLabels(); len(labels) > 0 {
				if txt := labels[0].GetText(); txt != "" {
					title = txt
				}
				preview = labels[0].GetPreview()
			}
			nodes = append(nodes, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text(title, style.Style{FG: t.FGSecondary, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
				kit.TextOrNil(strings.TrimSpace(preview), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			))
		}
		if len(nodes) == 0 {
			return nil
		}
	}
	if m.GetTruncated() && onExpand != nil {
		id := m.GetId()
		nodes = append(nodes, kit.PlainBtn(fmt.Sprintf("sess-expand-%d", id), fmt.Sprintf("Show all (%d characters)", m.GetContentChars()), t.Primary, true, func() { onExpand(id) }))
	}
	return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start, FlexShrink: style.Off},
		component.Text(mark, style.Style{FG: markFG, FlexShrink: style.Off}),
		component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, nodes...),
	)
}
