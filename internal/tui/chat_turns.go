package tui

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// Dialogs of the turn commands.
const (
	turnSteer      = "steer"
	turnRedirect   = "redirect"
	turnBtw        = "btw"
	turnBackground = "background"
	turnCommand    = "command"
	turnEdit       = "edit"
	turnRewind     = "rewind"
	turnReact      = "react"
	turnMenu       = "menu"
	turnSubagents  = "subagents"
	turnRunning    = "running"
	turnCopy       = "copy"
	turnBranch     = "branch"
	turnRetry      = "retry"
	turnRaw        = "raw"
)

type turnOpen struct {
	Kind string
	SID  string
	Msg  *sessionsv1.Message
	At   style.Point
	Text string
}

type turnSide struct {
	SessionID string
	Result    *agentv1.SideResult
}

type turnState struct {
	Sent   []turnSide      // side questions and background tasks sent from here
	Hidden map[string]bool // dismissed background tasks by task ID
}

// chatTurns holds the shell state of the turn commands: steering, side questions, message actions and subagents.
type chatTurns struct {
	r       *rt.Runtime
	toChat  func()
	open    turnOpen
	setOpen func(turnOpen)
	store   *state.Store[turnState]
	sides   turnState
}

func useChatTurns(c *state.Ctx, r *rt.Runtime, toChat func()) *chatTurns {
	open, setOpen := state.UseState(c, turnOpen{})
	storeRef := state.UseRef(c, state.NewStore(turnState{}))
	sess := state.Use(c, r.SessionStore)

	// Results arrive only while their session is followed, so leaving it forgets what was sent there.
	state.UseEffect(c, func() state.Cleanup {
		storeRef.Current.Update(func(s turnState) turnState {
			s.Sent = nil
			return s
		})
		return nil
	}, state.On(sess.SessionID))
	return &chatTurns{r: r, toChat: toChat, open: open, setOpen: setOpen, store: storeRef.Current, sides: state.Use(c, storeRef.Current)}
}

func (ct *chatTurns) hasOverlay() bool { return ct.open.Kind != "" }

func (ct *chatTurns) close() { ct.setOpen(turnOpen{}) }

// show opens a dialog for the session that is open now.
func (ct *chatTurns) show(open turnOpen) {
	open.SID = ct.r.ActiveSessionID()
	ct.setOpen(open)
}

// commands returns the palette commands that apply to the open session.
func (ct *chatTurns) commands(sess rt.SessionSnapshot, composer state.Binding[string], notice func(string)) []component.Command {
	cmd := func(id, label, desc string, run func()) component.Command {
		return component.Command{Item: component.Item{ID: id, Label: label, Description: desc, Group: "Session"}, Run: run}
	}
	// Sends the composer's text, or asks for the text when the composer is empty.
	send := func(kind string) func() {
		return func() {
			text := strings.TrimSpace(composer.Get())
			if text == "" {
				ct.show(turnOpen{Kind: kind})
				return
			}
			composer.Set("")
			go func() {
				if why := ct.send(kind, sess.SessionID, text, notice); why != "" {
					notice(why)
					composer.Set(text)
				}
			}()
		}
	}

	var cmds []component.Command
	if sess.SessionID != "" {
		if sess.Busy && !sess.ReadOnly() {
			cmds = append(cmds,
				cmd("turn-steer", "Steer reply", "Injected before the next step", send(turnSteer)),
				cmd("turn-redirect", "Correct reply", "Restarts the current step", send(turnRedirect)),
			)
		}
		if !sess.ReadOnly() {
			cmds = append(cmds,
				cmd("turn-btw", "Side question", "Not added to the conversation", send(turnBtw)),
				cmd("turn-background", "Background task", "Runs in its own session", send(turnBackground)),
			)
		}
		if msg := lastMessage(sess, sessionsv1.Role_ROLE_USER); msg != nil && !sess.Busy && !sess.ReadOnly() {
			cmds = append(cmds, cmd("turn-edit", "Edit last message", "", func() {
				ct.show(turnOpen{Kind: turnEdit, Msg: msg})
			}))
		}
		if msg := lastMessage(sess, sessionsv1.Role_ROLE_ASSISTANT); msg != nil && !sess.ReadOnly() {
			cmds = append(cmds, cmd("turn-react", "React to last reply", "", func() {
				ct.show(turnOpen{Kind: turnReact, Msg: msg})
			}))
		}
		sid := sess.SessionID
		cmds = append(cmds,
			cmd("turn-subagents", "Subagents", "", ct.openSubagents),
			cmd("turn-renew", "Restart session", "Ends this session and starts a new one", func() {
				ct.toChat() // the server's confirmation shows in chat
				go func() {
					said, err := ct.r.Renew(ct.r.Ctx())
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					notice(said)
				}()
			}),
			cmd("turn-leave", "Leave session", "Release this window's hold on the session", func() {
				go func() {
					bg, cancel := context.WithTimeout(ct.r.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := ct.r.Leave(bg, sid, "client_leave")
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					if len(resp.GetMessages()) > 0 {
						notice(strings.Join(resp.GetMessages(), "\n"))
					} else if resp.GetPending() {
						notice("Left session (ends after active work)")
					} else if resp.GetEnded() {
						notice("Left and ended session")
					} else {
						notice("Left session")
					}
				}()
			}),
			cmd("turn-shut", "Stop running session", "Close the session runtime on the server", func() {
				go func() {
					bg, cancel := context.WithTimeout(ct.r.Ctx(), 10*time.Second)
					defer cancel()
					if err := ct.r.Shut(bg, sid, false); err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					notice("Stopped running session")
				}()
			}),
			cmd("turn-end", "End session", "Run session end hooks and close this session", func() {
				go func() {
					bg, cancel := context.WithTimeout(ct.r.Ctx(), 15*time.Second)
					defer cancel()
					msgs, err := ct.r.End(bg, sid)
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					if len(msgs) > 0 {
						notice(strings.Join(msgs, "\n"))
					} else {
						notice("Ended session")
					}
				}()
			}),
		)
	}
	return append(cmds,
		cmd("turn-running", "Running sessions", "", func() { ct.show(turnOpen{Kind: turnRunning}) }),
		cmd("turn-command", "Run slash command", "Not posted to the session", func() {
			open := turnOpen{Kind: turnCommand}
			if text := strings.TrimSpace(composer.Get()); strings.HasPrefix(text, "/") {
				open.Text = text
			}
			ct.show(open)
		}),
	)
}

func (ct *chatTurns) openSession(id string) {
	ct.toChat()
	ct.r.OpenSession(id)
}

func (ct *chatTurns) openSubagents() { ct.show(turnOpen{Kind: turnSubagents}) }

func (ct *chatTurns) openMenu(msg *sessionsv1.Message, at style.Point) {
	ct.show(turnOpen{Kind: turnMenu, Msg: msg, At: at})
}

// send delivers text to the session and returns the reason when the server did not take it.
func (ct *chatTurns) send(kind, sid, text string, notice func(string)) string {
	svcs := ct.r.Services()
	if svcs == nil || svcs.Agent == nil {
		return "Disconnected from server"
	}
	bg, cancel := context.WithTimeout(ct.r.Ctx(), 15*time.Second)
	defer cancel()

	switch kind {
	case turnSteer:
		resp, err := svcs.Agent.Steer(bg, &agentv1.SteerRequest{SessionId: sid, Text: text, RequestId: rand.Text()})
		if err != nil {
			return rt.DescribeError(err).Message
		}
		if !resp.GetQueued() {
			return resp.GetReason()
		}
	case turnRedirect:
		resp, err := svcs.Agent.Redirect(bg, &agentv1.RedirectRequest{SessionId: sid, Text: text, RequestId: rand.Text()})
		if err != nil {
			return rt.DescribeError(err).Message
		}
		switch resp.GetStatus() {
		case "rejected":
			return "No response is running. Send it as a normal message instead."
		case "queued":
			notice("Message queued for next reply")
		}
	case turnBtw:
		resp, err := svcs.Agent.Btw(bg, &agentv1.BtwRequest{SessionId: sid, Text: text, RequestId: rand.Text()})
		if err != nil {
			return rt.DescribeError(err).Message
		}
		ct.sent(sid, resp.GetTaskId(), kind, text)
	case turnBackground:
		resp, err := svcs.Agent.Background(bg, &agentv1.BackgroundRequest{SessionId: sid, Text: text, RequestId: rand.Text()})
		if err != nil {
			return rt.DescribeError(err).Message
		}
		ct.sent(sid, resp.GetTaskId(), kind, text)
	}
	return ""
}

func (ct *chatTurns) sent(sid, taskID, kind, question string) {
	ct.store.Update(func(s turnState) turnState {
		s.Sent = append(append([]turnSide(nil), s.Sent...), turnSide{
			SessionID: sid,
			Result:    &agentv1.SideResult{TaskId: taskID, Kind: kind, Question: question},
		})
		return s
	})
}

func (ct *chatTurns) dismissSide(taskID string) {
	ct.store.Update(func(s turnState) turnState {
		hidden := make(map[string]bool, len(s.Hidden)+1)
		for k, v := range s.Hidden {
			hidden[k] = v
		}
		hidden[taskID] = true
		s.Hidden = hidden
		return s
	})
}

// sideResults returns finished background tasks with a session to open, then what is still running.
func (ct *chatTurns) sideResults(sess rt.SessionSnapshot) []*agentv1.SideResult {
	if sess.Transcript == nil {
		return nil
	}
	var out []*agentv1.SideResult
	done := map[string]bool{}
	for _, side := range sess.Transcript.Sides() {
		done[side.GetTaskId()] = true
		if side.GetSessionId() != "" && !ct.sides.Hidden[side.GetTaskId()] {
			out = append(out, side)
		}
	}
	for _, s := range ct.sides.Sent {
		if s.SessionID == sess.SessionID && !done[s.Result.GetTaskId()] {
			out = append(out, s.Result)
		}
	}
	return out
}

// edit rewinds to msg and sends text in its place, or only rewinds when text is empty.
func (ct *chatTurns) edit(sid string, msg *sessionsv1.Message, text string, notice func(string)) string {
	svcs := ct.r.Services()
	if svcs == nil || svcs.Agent == nil {
		return "Disconnected from server"
	}
	bg, cancel := context.WithTimeout(ct.r.Ctx(), 20*time.Second)
	defer cancel()
	resp, err := svcs.Agent.Edit(bg, &agentv1.EditRequest{SessionId: sid, MessageId: msg.GetId(), Text: text, RequestId: rand.Text()})
	if err != nil {
		return rt.DescribeError(err).Message
	}
	if hint := resp.GetUndoHint().GetText(); hint != "" {
		notice(hint)
	} else if text == "" {
		notice("Removed " + kit.Plural(int(resp.GetRemoved()), "message", "messages"))
	}
	return ""
}

// branchFrom forks the session before msg.GetId() via SessionService.Branch and opens the new branch.
func (ct *chatTurns) branchFrom(sid string, msg *sessionsv1.Message, notice func(string)) {
	svcs := ct.r.Services()
	if svcs == nil || svcs.Sessions == nil || sid == "" {
		return
	}
	beforeID := int64(0)
	if msg != nil {
		beforeID = msg.GetId()
	}
	go func() {
		bg, cancel := context.WithTimeout(ct.r.Ctx(), 15*time.Second)
		defer cancel()
		resp, err := svcs.Sessions.Branch(bg, &sessionsv1.BranchRequest{
			Id:        sid,
			Before:    beforeID,
			RequestId: rand.Text(),
		})
		if err != nil {
			notice(rt.DescribeError(err).Message)
			return
		}
		ct.r.RefreshSessions()
		if br := resp.GetSession(); br != nil && br.GetId() != "" {
			ct.openSession(br.GetId())
			notice("Branched into " + br.GetTitle())
		} else {
			notice("Created branch")
		}
	}()
}

func (ct *chatTurns) react(sid string, msg *sessionsv1.Message, emoji string, notice func(string)) {
	svcs := ct.r.Services()
	if svcs == nil || svcs.Agent == nil {
		return
	}
	req := &agentv1.ReactRequest{SessionId: sid, MessageId: msg.GetId(), RequestId: rand.Text()}
	if emoji = strings.TrimSpace(emoji); emoji != "" {
		req.Emoji = &emoji
	}
	go func() {
		bg, cancel := context.WithTimeout(ct.r.Ctx(), 10*time.Second)
		defer cancel()
		if _, err := svcs.Agent.React(bg, req); err != nil {
			notice(rt.DescribeError(err).Message)
		}
	}()
}

// overlay returns the open dialog of the turn commands, or nil.
func (ct *chatTurns) overlay(t style.Theme, curApp *app.App, sess rt.SessionSnapshot, composer state.Binding[string], onRetry func(), notice func(string), onOpenShell, onOpenTrees func()) element.Node {
	open := ct.open
	sid := open.SID
	ask := func(title, placeholder, submit string) element.Node {
		return turnTextDialog(turnTextProps{
			Title: title, Placeholder: placeholder, Submit: submit, OnClose: ct.close,
			OnSubmit: func(text string) string { return ct.send(open.Kind, sid, text, notice) },
		})
	}
	switch open.Kind {
	case turnSteer:
		return ask("Steer reply", "New instructions for this reply", "Steer")
	case turnRedirect:
		return ask("Correct reply", "How should the response change?", "Correct")
	case turnBtw:
		return ask("Side question", "Ask about this session", "Ask")
	case turnBackground:
		return ask("Background task", "What should run in the background?", "Start")
	case turnCommand:
		return turnCommandDialog(turnCommandProps{
			Runtime: ct.r, Line: open.Text, Composer: composer, OnClose: ct.close, OnNotice: notice,
			OnShowPrompt: func() {
				ct.close()
				ct.toChat()
			},
		})
	case turnSubagents:
		return engines.SubagentsDialog(engines.SubagentsDialogProps{
			Runtime: ct.r, SessionID: sid, OnClose: ct.close, OnNotice: notice, OnOpenSession: ct.openSession,
		})
	case turnRunning:
		initTab := strings.TrimSpace(open.Text)
		if initTab == "" {
			initTab = "running"
		}
		return engines.ActivityDialog(engines.ActivityDialogProps{
			Runtime:       ct.r,
			InitialTab:    initTab,
			OnClose:       ct.close,
			OnNotice:      notice,
			OnOpenSession: ct.openSession,
			OnOpenShell:   onOpenShell,
			OnOpenTrees:   onOpenTrees,
			OnOpenAgents:  func() { ct.show(turnOpen{Kind: turnSubagents}) },
		})
	case turnMenu:
		lastAsst := lastMessage(sess, sessionsv1.Role_ROLE_ASSISTANT)
		lastAsstID := int64(0)
		if lastAsst != nil {
			lastAsstID = lastAsst.GetId()
		}
		return turnMenuPopover(t, open, sess.Busy, sess.ReadOnly(), lastAsstID, func(next turnOpen) {
			switch next.Kind {
			case turnCopy:
				ct.close()
				txt := messageText(next.Msg)
				if curApp != nil {
					if err := curApp.Clipboard().Write(txt); err != nil {
						notice("Copied (in-app clipboard only)")
					} else {
						notice("Copied message")
					}
				}
			case turnBranch:
				ct.close()
				ct.branchFrom(next.SID, next.Msg, notice)
			case turnRetry:
				ct.close()
				if onRetry != nil {
					onRetry()
				}
			default:
				ct.setOpen(next)
			}
		})
	case turnRaw:
		return turnRawDialog(turnRawProps{
			Message: open.Msg,
			CurApp:  curApp,
			OnClose: ct.close,
			Notice:  notice,
		})
	case turnReact:
		return turnReactDialog(turnReactProps{
			Message: open.Msg, OnClose: ct.close,
			OnReact: func(emoji string) {
				ct.close()
				ct.react(sid, open.Msg, emoji, notice)
			},
		})
	case turnEdit:
		return turnEditDialog(turnEditProps{
			Runtime: ct.r,
			SID:     sid,
			Message: open.Msg,
			OnClose: ct.close,
			OnSubmit: func(text string) string {
				return ct.edit(sid, open.Msg, text, notice)
			},
			OnBranch: func() {
				ct.close()
				ct.branchFrom(sid, open.Msg, notice)
			},
		})
	case turnRewind:
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "turn-rewind-dialog",
			Title:        "Rewind to this message?",
			Message:      "This removes the message and everything after it.",
			Detail:       clipLine(messageText(open.Msg), 160),
			ConfirmLabel: "Rewind",
			ConfirmTone:  style.Danger,
			OnCancel:     ct.close,
			OnConfirm: func() {
				ct.close()
				go func() {
					if why := ct.edit(sid, open.Msg, "", notice); why != "" {
						notice(why)
						return
					}
					if strings.TrimSpace(composer.Get()) == "" {
						composer.Set(messageText(open.Msg))
					}
				}()
			},
		})
	}
	return nil
}

func lastMessage(sess rt.SessionSnapshot, role sessionsv1.Role) *sessionsv1.Message {
	if sess.Transcript == nil {
		return nil
	}
	entries := sess.Transcript.Entries()
	for i := len(entries) - 1; i >= 0; i-- {
		msg := entries[i].Message
		if msg == nil || msg.GetId() == 0 || msg.GetRemoved() || msg.GetModelOnly() || msg.GetRole() != role {
			continue
		}
		if messageText(msg) != "" {
			return msg
		}
	}
	return nil
}

func messageText(msg *sessionsv1.Message) string {
	if txt := strings.TrimSpace(msg.GetShown()); txt != "" {
		return txt
	}
	return strings.TrimSpace(msg.GetText())
}

func clipLine(s string, n int) string {
	line := []rune(strings.Join(strings.Fields(s), " "))
	if len(line) <= n {
		return string(line)
	}
	return string(line[:n]) + "..."
}

// turnMenuPopover is the message menu, opened where the message was clicked or triggered via keyboard.
func turnMenuPopover(t style.Theme, open turnOpen, busy, readOnly bool, lastAsstID int64, setOpen func(turnOpen)) element.Node {
	_ = t
	pick := func(kind string) func() {
		return func() {
			setOpen(turnOpen{Kind: kind, SID: open.SID, Msg: open.Msg})
		}
	}
	var items []kit.ActionMenuItem
	if open.Msg.GetRole() == sessionsv1.Role_ROLE_USER {
		if !busy && !readOnly {
			items = append(items,
				kit.ActionMenuItem{ID: turnEdit, Label: "Edit", Run: pick(turnEdit)},
				kit.ActionMenuItem{ID: turnRewind, Label: "Rewind to here", Run: pick(turnRewind)},
			)
		}
		if !readOnly {
			items = append(items, kit.ActionMenuItem{ID: turnReact, Label: "React", DividerBefore: len(items) > 0, Run: pick(turnReact)})
		}
	} else {
		if !readOnly {
			items = append(items, kit.ActionMenuItem{ID: turnReact, Label: "React", Run: pick(turnReact)})
		}
		if open.Msg.GetRole() == sessionsv1.Role_ROLE_ASSISTANT && !busy && !readOnly && open.Msg.GetId() == lastAsstID {
			items = append(items, kit.ActionMenuItem{ID: turnRetry, Label: "Retry", Run: pick(turnRetry)})
		}
	}
	items = append(items,
		kit.ActionMenuItem{ID: turnCopy, Label: "Copy", DividerBefore: len(items) > 0, Run: pick(turnCopy)},
		kit.ActionMenuItem{ID: turnBranch, Label: "Branch from here", Run: pick(turnBranch)},
		kit.ActionMenuItem{ID: turnRaw, Label: "View raw", Run: pick(turnRaw)},
	)

	return component.Popover(component.PopoverProps{
		Props: component.Props{
			ID:        "msg-menu",
			Label:     "Message actions",
			Material:  style.Panel,
			Elevation: 2,
			Border:    style.Border{Frame: style.FrameNone},
			Padding:   style.All(0),
			Width:     style.Cells(22),
		},
		Anchor: style.Rect{Point: open.At, Size: style.Size{W: 1, H: 1}},
		Side:   style.Bottom,
		Open: state.Bind(true, func(on bool) {
			if !on {
				setOpen(turnOpen{})
			}
		}),
		Content: kit.ActionMenu(kit.ActionMenuProps{
			ID:    "msg-menu-list",
			Label: "Message actions",
			Items: items,
		}),
	}, component.Box(component.Props{Height: style.Zero, FlexShrink: style.Off}))
}

type turnEditProps struct {
	Runtime  *rt.Runtime
	SID      string
	Message  *sessionsv1.Message
	OnClose  func()
	OnSubmit func(text string) string
	OnBranch func()
}

// turnEditDialog checks SessionService.Prompts to detect compacted messages that cannot be edited in place
// and offers "Branch from here" directly when in-place editing is unavailable.
var turnEditDialog = component.New(func(c *state.Ctx, p turnEditProps) element.Node {
	t := state.Use(c, app.Theme)
	text, setText := state.UseState(c, messageText(p.Message))
	busy, setBusy := state.UseState(c, false)
	why, setWhy := state.UseState(c, "")
	compacted, setCompacted := state.UseState(c, p.Message.GetCompacted())

	msgID := p.Message.GetId()
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if p.Message.GetCompacted() || svcs == nil || svcs.Sessions == nil || p.SID == "" || msgID == 0 {
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Sessions.Prompts(ctx, &sessionsv1.PromptsRequest{Id: p.SID, Limit: 200})
			if err != nil || ctx.Err() != nil {
				return
			}
			prompts := resp.GetPrompts()
			if len(prompts) == 0 {
				return
			}
			found := false
			for _, pr := range prompts {
				if pr.GetId() == msgID {
					found = true
					break
				}
			}
			if !found {
				setCompacted(true)
			}
		}()
		return cancel
	}, state.On(p.SID, msgID))

	submit := func() {
		val := strings.TrimSpace(text)
		if val == "" || busy {
			return
		}
		setBusy(true)
		setWhy("")
		go func() {
			said := p.OnSubmit(val)
			setBusy(false)
			if said != "" {
				setWhy(said)
				return
			}
			p.OnClose()
		}()
	}

	var body []element.Node
	if compacted {
		body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text("This message was compacted into an earlier summary and may not support in-place editing. Branch from here to continue from this point.", style.Style{FG: t.FGHighlight, TextWrap: style.WrapWord}),
		))
	}
	body = append(body, component.TextArea(component.TextAreaProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:        "turn-text",
					Width:     style.Full,
					Material:  style.Panel,
					Elevation: style.Flat,
					AutoFocus: true,
					Disabled:  busy,
				},
				Value: state.Bind(text, setText),
			},
			OnSubmit: func(string) { submit() },
		},
		Rows:           3,
		MaxRows:        10,
		SubmitOnEnter:  true,
		ExternalEditor: true,
	}))
	if why != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(why, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	actions := []element.Node{
		kit.SecondaryBtn("turn-text-cancel", "Cancel", style.ToneAuto, p.OnClose),
	}
	if compacted && p.OnBranch != nil {
		actions = append(actions, kit.SecondaryBtn("turn-text-branch", "Branch from here", style.Primary, p.OnBranch))
	}
	actions = append(actions, kit.PrimaryBtn("turn-text-submit", "Resend", style.Primary, submit))

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "turn-text-dialog",
		Title:    "Edit message",
		Subtitle: "Removes this message and everything after it, then sends the new text",
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type turnRawProps struct {
	Message *sessionsv1.Message
	CurApp  *app.App
	OnClose func()
	Notice  func(string)
}

var turnRawDialog = component.New(func(c *state.Ctx, p turnRawProps) element.Node {
	t := state.Use(c, app.Theme)
	raw := formatRawMessage(p.Message)
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "turn-raw-dialog",
		Title:    fmt.Sprintf("Raw message #%d", p.Message.GetId()),
		MaxWidth: 84,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("turn-raw-copy", "Copy", style.ToneAuto, func() {
				if p.CurApp != nil {
					if err := p.CurApp.Clipboard().Write(raw); err != nil {
						p.Notice("Copied (in-app clipboard only)")
					} else {
						p.Notice("Copied raw message")
					}
				}
			}),
			kit.PrimaryBtn("turn-raw-close", "Close", style.Primary, p.OnClose),
		},
	}, component.CodeBlock(component.CodeBlockProps{
		Props: component.Props{Width: style.Full, MaxHeight: style.Cells(22), FlexShrink: style.Off},
		Code:  raw,
	}))
})

func formatRawMessage(msg *sessionsv1.Message) string {
	if msg == nil {
		return ""
	}
	payload := map[string]any{
		"id":            msg.GetId(),
		"uid":           msg.GetUid(),
		"role":          msg.GetRole().String(),
		"display":       msg.GetDisplay(),
		"finish_reason": msg.GetFinishReason(),
		"tokens":        msg.GetTokens(),
		"compacted":     msg.GetCompacted(),
		"summary":       msg.GetSummary(),
		"text":          msg.GetText(),
	}
	if s := msg.GetShown(); s != "" && s != msg.GetText() {
		payload["shown"] = s
	}
	if r := msg.GetReasoning(); r != "" {
		payload["reasoning"] = r
	}
	if len(msg.GetToolCalls()) > 0 {
		var calls []map[string]any
		for _, tc := range msg.GetToolCalls() {
			calls = append(calls, map[string]any{
				"id":        tc.GetId(),
				"name":      tc.GetName(),
				"arguments": tc.GetArguments(),
			})
		}
		payload["tool_calls"] = calls
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return msg.GetText()
	}
	return string(b)
}

type turnTextProps struct {
	Title       string
	Subtitle    string
	Initial     string
	Placeholder string
	Submit      string
	OnClose     func()
	OnSubmit    func(text string) string // returns why the server did not take it
}

// turnTextDialog edits one text and sends it; it stays open when the server refuses.
var turnTextDialog = component.New(func(c *state.Ctx, p turnTextProps) element.Node {
	t := state.Use(c, app.Theme)
	text, setText := state.UseState(c, p.Initial)
	busy, setBusy := state.UseState(c, false)
	why, setWhy := state.UseState(c, "")

	submit := func() {
		val := strings.TrimSpace(text)
		if val == "" || busy {
			return
		}
		setBusy(true)
		setWhy("")
		go func() {
			said := p.OnSubmit(val)
			setBusy(false)
			if said != "" {
				setWhy(said)
				return
			}
			p.OnClose()
		}()
	}

	body := []element.Node{component.TextArea(component.TextAreaProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:        "turn-text",
					Width:     style.Full,
					Material:  style.Panel,
					Elevation: style.Flat,
					AutoFocus: true,
					Disabled:  busy,
				},
				Value: state.Bind(text, setText),
			},
			Placeholder: p.Placeholder,
			OnSubmit:    func(string) { submit() },
		},
		Rows:           3,
		MaxRows:        10,
		SubmitOnEnter:  true,
		ExternalEditor: true,
	})}
	if why != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(why, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "turn-text-dialog",
		Title:    p.Title,
		Subtitle: p.Subtitle,
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("turn-text-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("turn-text-submit", p.Submit, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type turnReactProps struct {
	Message *sessionsv1.Message
	OnClose func()
	OnReact func(emoji string) // empty removes the user's reaction
}

// turnReactDialog sets or removes the user's reaction on a message.
var turnReactDialog = component.New(func(c *state.Ctx, p turnReactProps) element.Node {
	t := state.Use(c, app.Theme)
	other, setOther := state.UseState(c, "")
	mine := ""
	for _, r := range p.Message.GetReactions() {
		if by := r.GetAuthor(); by == "" || by == "user" {
			mine = r.GetEmoji()
		}
	}

	var picks []element.Node
	for _, e := range []string{"👍", "👎", "♥", "★", "✓", "?"} {
		emoji := e
		tone := style.ToneAuto
		if emoji == mine {
			tone = style.Primary
		}
		picks = append(picks, kit.SecondaryBtn("react-"+emoji, emoji, tone, func() { p.OnReact(emoji) }))
	}
	actions := []element.Node{kit.SecondaryBtn("react-cancel", "Cancel", style.ToneAuto, p.OnClose)}
	if mine != "" {
		actions = append(actions, kit.SecondaryBtn("react-remove", "Remove "+mine, style.Danger, func() { p.OnReact("") }))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "react-dialog",
		Title:    "React",
		Subtitle: clipLine(messageText(p.Message), 90),
		MaxWidth: 60,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1},
		component.Row(component.Props{Width: style.Full, Gap: 1, FlexWrap: style.On}, picks...),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "react-other",
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: true,
					},
					Value: state.Bind(other, setOther),
				},
				Placeholder: "Other emoji",
				OnSubmit: func(val string) {
					if strings.TrimSpace(val) != "" {
						p.OnReact(val)
					}
				},
			},
		}),
	))
})

type turnCommandProps struct {
	Runtime      *rt.Runtime
	Line         string
	Composer     state.Binding[string]
	OnClose      func()
	OnNotice     func(string)
	OnShowPrompt func()
}

type turnCommandState struct {
	Running bool
	Line    string
	Failed  bool
	Output  string
}

// turnCommandDialog runs slash commands and shows their output without posting it to the session.
var turnCommandDialog = component.New(func(c *state.Ctx, p turnCommandProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	asks := state.Use(c, p.Runtime.Prompts.Store)
	line, setLine := state.UseState(c, p.Line)
	storeRef := state.UseRef(c, state.NewStore(turnCommandState{}))
	snap := state.Use(c, storeRef.Current)
	closed := state.UseRef(c, &atomic.Bool{})

	state.UseEffect(c, func() state.Cleanup {
		return func() { closed.Current.Store(true) }
	}, state.OnMount)

	run := func() {
		val := strings.TrimSpace(line)
		if val == "" || snap.Running {
			return
		}
		if !strings.HasPrefix(val, "/") {
			val = "/" + val
		}
		storeRef.Current.Set(turnCommandState{Running: true, Line: val})
		go func() {
			resp, err := p.Runtime.RunCommand(p.Runtime.Ctx(), val)
			next := turnCommandState{Line: val, Output: strings.TrimSpace(resp.GetOutput())}
			outcome := strings.ToLower(strings.TrimSpace(resp.GetOutcome()))
			isFailedOutcome := false
			switch outcome {
			case "failed", "error", "denied", "refused", "rejected", "unknown", "invalid":
				isFailedOutcome = true
			}
			switch {
			case err != nil:
				next.Failed, next.Output = true, rt.DescribeError(err).Message
			case isFailedOutcome:
				next.Failed = true
			case resp.GetReleased():
				next.Output = strings.TrimSpace(next.Output + "\nSession is now controlled by another client.")
			case resp.GetQueued():
				next.Output = strings.TrimSpace(next.Output + "\nSent to the model")
			}
			if next.Output == "" {
				if next.Failed {
					next.Output = "Command did not run"
				} else {
					next.Output = "Done"
				}
			}
			if err == nil && strings.TrimSpace(p.Composer.Get()) == p.Line {
				p.Composer.Set("")
			}
			if closed.Current.Load() {
				p.OnNotice(val + ": " + clipLine(next.Output, 200))
				return
			}
			storeRef.Current.Set(next)
			if err == nil && resp.GetUiAction() != nil {
				p.OnClose()
			}
		}()
	}

	inputBox := component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					Key:        "turn-cmd-input",
					ID:         "turn-command",
					Width:      style.Full,
					Material:   style.Panel,
					Elevation:  style.Flat,
					AutoFocus:  true,
					FlexShrink: style.Off,
				},
				Value: state.Bind(line, setLine),
			},
			Placeholder: "/status",
			OnSubmit:    func(string) { run() },
		},
	})
	var height style.Dimension
	var outArea element.Node
	if snap.Running || snap.Output != "" {
		if vp.H < kit.RoomyFrom {
			height = style.Cells(vp.H)
		} else {
			height = style.Cells(min(vp.H-8, 34))
		}
		var outNode element.Node
		switch {
		case snap.Running && len(asks.Items) > 0:
			outNode = component.Text("Waiting for an answer in chat", style.Style{FG: t.Warning})
		case snap.Running:
			outNode = kit.LoadingRow(t, "Running "+snap.Line+"...")
		case snap.Failed:
			outNode = component.Text(snap.Output, style.Style{FG: t.Danger, TextWrap: style.WrapWord})
		default:
			outNode = component.Markdown(component.MarkdownProps{
				Props:    component.Props{Width: style.Full},
				Content:  snap.Output,
				WrapCode: true,
			})
		}
		outArea = component.Col(component.Props{
			Width:     style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinHeight: style.Zero,
			Gap:       1,
		}, kit.Hairline(t, 1), kit.ScrollBody(false, outNode))
	}

	actions := []element.Node{kit.SecondaryBtn("turn-command-close", "Close", style.ToneAuto, p.OnClose)}
	if snap.Running && len(asks.Items) > 0 {
		actions = append(actions, kit.PrimaryBtn("turn-command-prompt", "Show prompt", style.Primary, p.OnShowPrompt))
	} else {
		actions = append(actions, kit.PrimaryBtn("turn-command-run", "Run", style.Primary, run))
	}
	colProps := component.Props{Width: style.Full, Gap: 1}
	if height != 0 {
		colProps = component.Props{Width: style.Full, Height: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero, Gap: 1}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "turn-command-dialog",
		Title:    "Run slash command",
		MaxWidth: 88,
		Height:   height,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(colProps, inputBox, outArea))
})
