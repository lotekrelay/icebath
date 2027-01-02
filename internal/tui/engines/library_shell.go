package engines

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	linesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const shellOutputMax = 64 * 1024

type shellLineState struct {
	Rev     uint64
	Loaded  bool
	Running string
	Output  string
	Err     string
	Lines   []*linesv1.Line
	Shown   *linesv1.Line
}

// ShellLineDialogProps configures the shell command dialog. A non-empty Line runs when the dialog opens.
type ShellLineDialogProps struct {
	Runtime  *rt.Runtime
	Line     string
	OnClose  func()
	OnNotice func(string)
}

// ShellLineDialog runs shell commands in the open session's folder and lists the ones already run there.
var ShellLineDialog = component.New(func(c *state.Ctx, p ShellLineDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	shell := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	prompts := state.Use(c, p.Runtime.Prompts.Store)
	storeRef := state.UseRef(c, state.NewStore(shellLineState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)
	line, setLine := state.UseState(c, "")

	profile, session := shell.Profile, sess.SessionID
	svcs := p.Runtime.Services()

	update := func(fn func(*shellLineState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	stop := func() {
		muRef.Current.Lock()
		fn := cancelRef.Current
		cancelRef.Current = nil
		muRef.Current.Unlock()
		if fn != nil {
			fn()
		}
	}
	list := func(ctx context.Context) ([]*linesv1.Line, error) {
		bg, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		resp, err := svcs.Lines.List(bg, &linesv1.ListRequest{SessionId: session, Profile: profile})
		return resp.GetLines(), err
	}

	run := func(command string) {
		command = strings.TrimSpace(command)
		if command == "" || storeRef.Current.Get().Running != "" {
			return
		}
		if svcs == nil || svcs.Lines == nil {
			update(func(s *shellLineState) { s.Err = "Disconnected from server" })
			return
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		muRef.Current.Lock()
		cancelRef.Current = cancel
		muRef.Current.Unlock()
		started := timestamppb.Now()
		update(func(s *shellLineState) { s.Running, s.Output, s.Err, s.Shown = command, "", "", nil })
		setLine("")
		go func() {
			defer cancel()
			var done *linesv1.Line
			stream, err := svcs.Lines.Run(ctx, &linesv1.RunRequest{SessionId: session, Profile: profile, Line: command, Folder: p.Runtime.CWD()})
			if err == nil {
				defer stream.Close()
				for {
					ev, recvErr := stream.Receive()
					if recvErr != nil {
						if !errors.Is(recvErr, io.EOF) {
							err = recvErr
						}
						break
					}
					if ev.GetDone() != nil {
						done = ev.GetDone()
						continue
					}
					update(func(s *shellLineState) {
						if s.Running != command {
							return
						}
						s.Output += ev.GetOutput()
						if over := len(s.Output) - shellOutputMax; over > 0 {
							s.Output = strings.ToValidUTF8(s.Output[over:], "")
						}
					})
				}
			}
			stopped := done == nil && ctx.Err() != nil
			update(func(s *shellLineState) {
				if s.Running != command {
					return
				}
				s.Running = ""
				if stopped {
					done = &linesv1.Line{Time: started, Command: command, Output: s.Output, Code: 130, Stopped: true}
				} else if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
				if done != nil {
					s.Shown = done
					s.Lines = append(s.Lines[:len(s.Lines):len(s.Lines)], done)
				}
			})
		}()
	}

	// A running command belongs to the session it was started in.
	state.UseEffect(c, func() state.Cleanup {
		update(func(s *shellLineState) { *s = shellLineState{Rev: s.Rev} })
		if svcs == nil || svcs.Lines == nil {
			update(func(s *shellLineState) { s.Loaded, s.Err = true, "Disconnected from server" })
			return nil
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		go func() {
			lines, err := list(ctx)
			if ctx.Err() != nil {
				return
			}
			update(func(s *shellLineState) {
				s.Loaded = true
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				// A command that ended while the list loaded can be in both.
				for _, ln := range s.Lines {
					if !slices.ContainsFunc(lines, func(k *linesv1.Line) bool {
						return k.GetCommand() == ln.GetCommand() && k.GetTime().AsTime().Equal(ln.GetTime().AsTime())
					}) {
						lines = append(lines, ln)
					}
				}
				s.Lines = lines
			})
		}()
		return func() {
			cancel()
			stop()
		}
	}, state.On(p.Runtime, profile, session))

	state.UseEffect(c, func() state.Cleanup {
		if p.Line != "" {
			run(p.Line)
		}
		return nil
	}, state.On(p.Line))

	closeDialog := func() {
		if snap.Running != "" {
			notice("Stopped " + snap.Running)
		}
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	runBtn := kit.PrimaryBtn("shell-line-run", "Run", style.Primary, func() { run(line) })
	if snap.Running != "" {
		runBtn = kit.PrimaryBtn("shell-line-stop", "Stop", style.Danger, stop)
	}
	cmdBar := component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        "shell-line-input",
						FlexGrow:  1,
						FlexBasis: style.Zero,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: true,
					},
					Value: state.Bind(line, setLine),
				},
				Placeholder: "Enter a command...",
				OnSubmit:    run,
			},
			Prefix: "$ ",
		}),
		runBtn,
	)
	var body []element.Node

	// Approvals for this command are answered here because the prompt dock is behind the dialog.
	if snap.Running != "" {
		for _, it := range prompts.Items {
			if it.Kind != rt.PromptApproval || it.SessionID != session {
				continue
			}
			ap := it.Approval
			answer := func(scope agentv1.ApprovalScope, deny bool) {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					var (
						count int32
						err   error
					)
					if deny {
						var resp *agentv1.DenyResponse
						resp, err = svcs.Agent.Deny(bg, &agentv1.DenyRequest{SessionId: session, Id: ap.GetId(), RequestId: rand.Text()})
						count = resp.GetCount()
					} else {
						var resp *agentv1.ApproveResponse
						resp, err = svcs.Agent.Approve(bg, &agentv1.ApproveRequest{SessionId: session, Id: ap.GetId(), Scope: scope, RequestId: rand.Text()})
						count = resp.GetCount()
					}
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else if count == 0 {
						notice("Approval already resolved")
					}
				}()
			}
			reason := ap.GetTitle()
			if reason == "" {
				reason = ap.GetReason()
			}
			body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text("Approval · "+reason, style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapWord}),
				component.Text(ap.GetCommand(), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				component.Row(component.Props{Gap: 1, AlignItems: style.Center},
					kit.PrimaryBtn("shell-line-allow", "Allow once", style.Primary, func() {
						answer(agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE, false)
					}),
					kit.SecondaryBtn("shell-line-allow-session", "Session", style.Neutral, func() {
						answer(agentv1.ApprovalScope_APPROVAL_SCOPE_SESSION, false)
					}),
					kit.SecondaryBtn("shell-line-allow-always", "Always", style.Neutral, func() {
						answer(agentv1.ApprovalScope_APPROVAL_SCOPE_ALWAYS, false)
					}),
					kit.SecondaryBtn("shell-line-deny", "Deny", style.Danger, func() { answer(0, true) }),
				),
			))
			break
		}
	}

	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	command, output := snap.Running, snap.Output
	status, dot := "running", t.Primary
	if snap.Running == "" && snap.Shown != nil {
		command, output = snap.Shown.GetCommand(), snap.Shown.GetOutput()
		status, dot = shellLineStatus(t, snap.Shown)
	}
	if command != "" {
		body = append(body, kit.DotListRow(t, dot, command, status, ""))
		if shown := snap.Shown; shown != nil && snap.Running == "" {
			if shown.GetError() != "" {
				body = append(body, component.Text(shown.GetError(), style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
			}
			if shown.GetCut() {
				body = append(body, component.Text("Output truncated (showing last lines)", style.Style{FG: t.FGSecondary}))
			}
		}
		text := strings.TrimRight(output, "\n")
		if text == "" && snap.Running == "" && snap.Shown.GetError() == "" {
			text = "(no output)"
		}
		if text != "" {
			content := strings.Split(text, "\n")
			editorBG := kit.CodeEditorBG(t)
			body = append(body, component.Box(component.Props{
				Width:      style.Full,
				BG:         editorBG,
				Border:     style.Border{Frame: style.FramePad},
				Padding:    style.XY(1, 0),
				FlexShrink: style.Off,
				When:       style.When{style.Hovered: {BG: editorBG}},
			}, component.Stream(component.StreamProps{
				Props: component.Props{
					ID:     "shell-line-output",
					Width:  style.Full,
					Height: style.Cells(min(len(content), 12)),
					BG:     editorBG,
				},
				Content: content,
				ANSI:    true,
			})))
		}
	}

	if !snap.Loaded {
		body = append(body, kit.LoadingRow(t, "Loading history..."))
	} else if len(snap.Lines) > 0 {
		var rows []element.Node
		for i := len(snap.Lines) - 1; i >= 0; i-- {
			ln := snap.Lines[i]
			status, dot := shellLineStatus(t, ln)
			if at := ln.GetTime(); at != nil {
				if since := time.Since(at.AsTime()); since < time.Minute {
					status += " · just now"
				} else {
					status += " · " + kit.FormatDurationShort(since) + " ago"
				}
			}
			rows = append(rows, kit.DotListRow(t, dot, ln.GetCommand(), "", status,
				kit.SecondaryBtn(fmt.Sprintf("shell-line-show-%d", i), "Output", style.ToneAuto, func() {
					update(func(s *shellLineState) { s.Shown, s.Err = ln, "" })
				}),
				kit.SecondaryBtn(fmt.Sprintf("shell-line-again-%d", i), "Run again", style.ToneAuto, func() { run(ln.GetCommand()) }),
			))
		}
		body = append(body, kit.GroupCard(t, "History", "", nil, rows...))
	}

	var dlgHeight style.Dimension
	var content element.Node
	if vp.H < kit.RoomyFrom || len(snap.Lines) > 2 || command != "" {
		dlgHeight = sessionDialogHeight(vp)
		var scrollPart element.Node
		if len(body) > 0 {
			scrollPart = kit.ScrollBody(false, body...)
		}
		content = component.Col(component.Props{
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinHeight: style.Zero,
			Gap:       1,
		}, cmdBar, kit.Hairline(t, 1), scrollPart)
	} else {
		all := []element.Node{cmdBar}
		if len(body) > 0 {
			all = append(all, kit.Hairline(t, 1))
			all = append(all, body...)
		}
		content = component.Col(component.Props{Width: style.Full, Gap: 1}, all...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "shell-line-dialog",
		Title:    "Run shell command",
		Subtitle: "The model does not see the command or its output",
		MaxWidth: 88,
		Height:   dlgHeight,
		OnClose:  closeDialog,
		Actions:  []element.Node{kit.SecondaryBtn("shell-line-close", "Close", style.ToneAuto, closeDialog)},
	}, content)
})

func shellLineStatus(t style.Theme, ln *linesv1.Line) (string, style.Color) {
	switch {
	case ln.GetStopped():
		return "stopped", t.FGSecondary
	case ln.GetError() != "" && ln.GetCode() == 0:
		return "failed", t.Danger
	case ln.GetCode() != 0:
		return fmt.Sprintf("exit %d", ln.GetCode()), t.Danger
	}
	return "exit 0", t.Success
}
