package engines

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

const tailLines = 300

type subagentsState struct {
	Rev     uint64
	Loaded  bool
	Err     string
	Resp    *agentv1.SubagentsResponse
	TailFor string
	Tail    *agentv1.TailResponse
}

// subagentRow is one subagent of the tree, merged from the followed transcript and the server's live list.
type subagentRow struct {
	ID       string
	ParentID string
	Goal     string
	Model    string
	Status   string
	Line     string
	Tools    int32
	Tokens   int64
	Started  time.Time
	Took     time.Duration
	Steering bool
	Depth    int
}

func (s subagentRow) running() bool {
	return s.Status == "" || s.Status == "running" || s.Status == "queued"
}

// SubagentsDialogProps configures the subagents dialog.
type SubagentsDialogProps struct {
	Runtime       *rt.Runtime
	SessionID     string
	Embedded      bool
	OnClose       func()
	OnNotice      func(string)
	OnOpenSession func(id string)
}

// SubagentsDialog shows a session's subagents, stops, steers and pauses them, and shows a subagent's transcript.
var SubagentsDialog = component.New(func(c *state.Ctx, p SubagentsDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	sess := state.Use(c, p.Runtime.SessionStore)
	storeRef := state.UseRef(c, state.NewStore(subagentsState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)

	selected, setSelected := state.UseState(c, "")
	stopping, setStopping := state.UseState(c, "")
	steer, setSteer := state.UseState(c, "")

	update := func(fn func(*subagentsState)) {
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
	closeDialog := func() {
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	svcs := p.Runtime.Services()
	reload := func() {
		if svcs == nil || svcs.Agent == nil {
			update(func(s *subagentsState) { s.Loaded, s.Err = true, "Disconnected from server" })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Agent.Subagents(bg, &agentv1.SubagentsRequest{SessionId: p.SessionID})
			update(func(s *subagentsState) {
				s.Loaded = true
				s.Err = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Resp = resp
			})
		}()
	}
	loadTail := func(id string) {
		if svcs == nil || svcs.Agent == nil || id == "" {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Agent.Tail(bg, &agentv1.TailRequest{SessionId: p.SessionID, SubagentId: id})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			update(func(s *subagentsState) { s.TailFor, s.Tail = id, resp })
		}()
	}

	var fanout []*agentv1.Subagent
	if sess.SessionID == p.SessionID && sess.Transcript != nil {
		fanout = sess.Transcript.Subagents()
	}
	rows := subagentRows(fanout, snap.Resp)

	// Reload when a subagent of the followed session starts, ends or changes state.
	var sig strings.Builder
	for _, s := range fanout {
		sig.WriteString(s.GetId() + ":" + s.GetStatus() + ";")
	}
	state.UseEffect(c, func() state.Cleanup {
		setSelected("")
		setStopping("")
		setSteer("")
		return nil
	}, state.On(p.SessionID))

	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, p.SessionID, sig.String()))

	var picked *subagentRow
	for i := range rows {
		if rows[i].ID == selected {
			picked = &rows[i]
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		setSteer("")
		loadTail(selected)
		return nil
	}, state.On(selected))
	var every time.Duration
	if picked != nil && picked.running() {
		every = 2 * time.Second
	}
	state.UseInterval(c, every, func() { loadTail(selected) })

	stop := func(id, goal string) {
		if svcs == nil || svcs.Agent == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Agent.Interrupt(bg, &agentv1.InterruptRequest{SessionId: p.SessionID, SubagentId: id, RequestId: rand.Text()})
			switch {
			case err != nil:
				notice(rt.DescribeError(err).Message)
			case !resp.GetFound():
				notice("Subagent is no longer running")
			case resp.GetOutcome() == "dismissed":
				notice("Retry canceled: " + goal)
			default:
				notice("Stopping subagent: " + goal)
			}
			reload()
		}()
	}
	sendSteer := func(id string) {
		text := strings.TrimSpace(steer)
		if text == "" || svcs == nil || svcs.Agent == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Agent.Steer(bg, &agentv1.SteerRequest{SessionId: p.SessionID, SubagentId: id, Text: text, RequestId: rand.Text()})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			if !resp.GetQueued() {
				notice(resp.GetReason())
				return
			}
			setSteer("")
			notice("Subagent steered")
		}()
	}
	setPaused := func(on bool) {
		if svcs == nil || svcs.Agent == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			if _, err := svcs.Agent.Pause(bg, &agentv1.PauseRequest{SessionId: p.SessionID, Paused: on}); err != nil {
				notice(rt.DescribeError(err).Message)
			}
			reload()
		}()
	}

	if stopping != "" {
		goal := stopping
		for _, r := range rows {
			if r.ID == stopping {
				goal = r.Goal
			}
		}
		for _, w := range snap.Resp.GetWaiting() {
			if w.GetId() == stopping {
				goal = w.GetGoal()
			}
		}
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "subagent-stop-dialog",
			Title:        "Stop subagent?",
			Message:      goal,
			ConfirmLabel: "Stop",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setStopping("") },
			OnConfirm: func() {
				setStopping("")
				stop(stopping, goal)
			},
		})
	}

	if picked != nil {
		return subagentDetail(t, vp, *picked, snap, steer, setSteer, subagentDetailActions{
			Back:  func() { setSelected("") },
			Close: closeDialog,
			Stop:  func() { setStopping(picked.ID) },
			Steer: func() { sendSteer(picked.ID) },
			Open: func(id string) {
				closeDialog()
				if p.OnOpenSession != nil {
					p.OnOpenSession(id)
				}
			},
		})
	}

	var body []element.Node
	if !snap.Loaded {
		body = append(body, kit.LoadingRow(t, "Loading subagents..."))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if resp := snap.Resp; resp != nil {
		limits := fmt.Sprintf("Up to %d at once, %d levels deep", resp.GetMaxConcurrentChildren(), resp.GetMaxSpawnDepth())
		if resp.GetMaxSpawnDepth() == 1 {
			limits = fmt.Sprintf("Up to %d at once, 1 level deep", resp.GetMaxConcurrentChildren())
		}
		body = append(body, kit.SettingRow(t, "Pause new subagents", "", limits, component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "subagents-pause"},
				Value: state.Bind(resp.GetPaused(), setPaused),
			},
		}), false))
	}

	if len(rows) > 0 {
		nodes := make([]element.Node, 0, len(rows))
		for _, r := range rows {
			row := r
			btns := []element.Node{kit.SecondaryBtn("subagent-view-"+row.ID, "View", style.ToneAuto, func() { setSelected(row.ID) })}
			if row.running() {
				btns = append(btns, kit.SecondaryBtn("subagent-stop-"+row.ID, "Stop", style.Danger, func() { setStopping(row.ID) }))
			}
			node := kit.DotListRow(t, subagentColor(t, row.Status), row.Goal, subagentMeta(row), row.Line, btns...)
			if row.Depth > 0 {
				node = component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: style.Cells(row.Depth * 2)}, FlexShrink: style.Off}, node)
			}
			nodes = append(nodes, node)
		}
		body = append(body, kit.GroupCard(t, "Current", "", nil, nodes...))
	}

	if waiting := snap.Resp.GetWaiting(); len(waiting) > 0 {
		var nodes []element.Node
		for _, w := range waiting {
			wait := w
			meta := ""
			if at := wait.GetNextAttempt(); at != nil {
				if left := time.Until(at.AsTime()); left > 0 {
					meta = "retries in " + kit.FormatDurationShort(left)
				}
			}
			nodes = append(nodes, kit.DotListRow(t, t.Warning, wait.GetGoal(), meta, wait.GetNote(),
				kit.SecondaryBtn("subagent-stop-"+wait.GetId(), "Cancel retry", style.Danger, func() { setStopping(wait.GetId()) }),
			))
		}
		body = append(body, kit.GroupCard(t, "Waiting", "", nil, nodes...))
	}

	if failed := snap.Resp.GetFailed(); len(failed) > 0 {
		var nodes []element.Node
		for _, f := range failed {
			meta := f.GetStatus()
			if at := f.GetCompleted(); at != nil {
				if ago := kit.FormatDurationShort(time.Since(at.AsTime())); ago != "" {
					meta += " · " + ago + " ago"
				}
			}
			nodes = append(nodes, kit.DotListRow(t, t.Danger, f.GetGoal(), meta, f.GetError()))
		}
		body = append(body, kit.GroupCard(t, "Failed", "", nil, nodes...))
	}

	if snap.Loaded && snap.Err == "" && len(rows)+len(snap.Resp.GetWaiting())+len(snap.Resp.GetFailed()) == 0 {
		body = append(body, kit.EmptyState(t, "No subagents", "", nil))
	}

	if p.Embedded {
		return kit.KeyedScrollBody("subagents-inline", false, body...)
	}
	var dlgHeight style.Dimension
	var content element.Node = component.Col(component.Props{Width: style.Full, Gap: 1}, body...)
	if vp.H < kit.RoomyFrom {
		dlgHeight = sessionDialogHeight(vp)
		content = kit.ScrollBody(false, body...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "subagents-dialog",
		Title:    "Subagents",
		MaxWidth: 88,
		Height:   dlgHeight,
		OnClose:  closeDialog,
		Actions:  []element.Node{kit.SecondaryBtn("subagents-close", "Close", style.ToneAuto, closeDialog)},
	}, content)
})

type subagentDetailActions struct {
	Back  func()
	Close func()
	Stop  func()
	Steer func()
	Open  func(sessionID string)
}

// subagentDetail shows one subagent with the end of its transcript.
func subagentDetail(t style.Theme, vp style.Size, row subagentRow, snap subagentsState, steer string, setSteer func(string), do subagentDetailActions) element.Node {
	status := row.Status
	if status == "" {
		status = "running"
	}
	line := status
	if meta := subagentMeta(row); meta != "" {
		line += " · " + meta
	}
	body := []element.Node{kit.StatusRow(subagentColor(t, row.Status), t.FGSecondary, line)}
	if row.Line != "" {
		body = append(body, component.Text(row.Line, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}

	var tail *agentv1.TailResponse
	if snap.TailFor == row.ID {
		tail = snap.Tail
	}
	switch {
	case tail == nil:
		body = append(body, kit.LoadingRow(t, "Loading transcript..."))
	case !tail.GetAvailable() || strings.TrimSpace(tail.GetText()) == "":
		body = append(body, component.Text("No transcript yet", style.Style{FG: t.FGSecondary}))
	default:
		lines := strings.Split(strings.TrimRight(tail.GetText(), "\n"), "\n")
		if tail.GetTruncated() || len(lines) > tailLines {
			lines = append([]string{"..."}, lines[max(0, len(lines)-tailLines):]...)
		}
		body = append(body, kit.StillPanel(t, -1, 1, 0,
			component.ScrollView(component.ScrollViewProps{
				Props:     component.Props{ID: "subagent-tail", Width: style.Full, MaxHeight: style.Cells(14)},
				FollowEnd: true,
			}, component.Text(strings.Join(lines, "\n"), style.Style{FG: t.FG, TextWrap: style.WrapWord})),
		))
	}

	if row.running() && row.Steering {
		body = append(body,
			kit.Hairline(t, 1),
			kit.AutoTextArea(kit.AutoTextAreaProps{
				ID:            "subagent-steer",
				Value:         state.Bind(steer, setSteer),
				Placeholder:   "Steer this subagent...",
				MinRows:       1,
				MaxRows:       5,
				SubmitOnEnter: true,
				AutoFocus:     true,
				InModal:       true,
				OnSubmit:      func(string) { do.Steer() },
			}),
		)
	}

	actions := []element.Node{kit.SecondaryBtn("subagent-back", "Back", style.ToneAuto, do.Back)}
	if child := tail.GetChildSessionId(); child != "" {
		actions = append(actions, kit.SecondaryBtn("subagent-open", "Open session", style.Primary, func() { do.Open(child) }))
	}
	if row.running() {
		actions = append(actions, kit.SecondaryBtn("subagent-stop", "Stop", style.Danger, do.Stop))
	}
	var dlgHeight style.Dimension
	var content element.Node = component.Col(component.Props{Width: style.Full, Gap: 1}, body...)
	if vp.H < kit.RoomyFrom {
		dlgHeight = sessionDialogHeight(vp)
		content = kit.ScrollBody(false, body...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "subagents-dialog",
		Title:    row.Goal,
		MaxWidth: 88,
		Height:   dlgHeight,
		OnClose:  do.Close,
		Actions:  actions,
	}, content)
}

// subagentRows merges the followed fan-out with the server's answer and orders it parent before child.
func subagentRows(fanout []*agentv1.Subagent, resp *agentv1.SubagentsResponse) []subagentRow {
	byID := map[string]*subagentRow{}
	var order []string
	add := func(s *agentv1.Subagent) {
		if s.GetId() == "" || byID[s.GetId()] != nil {
			return
		}
		row := &subagentRow{
			ID: s.GetId(), ParentID: s.GetParentId(), Goal: s.GetGoal(), Model: s.GetModel(), Status: s.GetStatus(),
			Tools: s.GetToolCount(), Tokens: s.GetInputTokens() + s.GetOutputTokens(),
			Took: time.Duration(s.GetDurationSeconds() * float64(time.Second)),
		}
		if at := s.GetStarted(); at != nil {
			row.Started = at.AsTime()
		}
		for _, line := range []string{s.GetFailureWords(), s.GetSummary(), s.GetText(), strings.TrimSpace(s.GetTool() + " " + s.GetPreview())} {
			if line = strings.TrimSpace(line); line != "" {
				row.Line = line
				break
			}
		}
		byID[row.ID] = row
		order = append(order, row.ID)
	}
	for _, s := range fanout {
		add(s)
	}
	for _, s := range resp.GetCurrent().GetSubagents() {
		add(s)
	}
	for _, s := range resp.GetSubagents() {
		row := byID[s.GetId()]
		if row == nil {
			row = &subagentRow{ID: s.GetId(), ParentID: s.GetParentId(), Goal: s.GetGoal(), Model: s.GetModel(), Status: s.GetStatus(), Tools: s.GetToolCount(), Line: s.GetLastTool()}
			if at := s.GetStarted(); at != nil {
				row.Started = at.AsTime()
			}
			byID[row.ID] = row
			order = append(order, row.ID)
		}
		row.Steering = s.GetSteering()
	}

	children := map[string][]string{}
	for _, id := range order {
		parent := byID[id].ParentID
		if byID[parent] == nil || parent == id {
			parent = ""
		}
		children[parent] = append(children[parent], id)
	}
	out := make([]subagentRow, 0, len(order))
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		for _, id := range children[parent] {
			row := *byID[id]
			row.Depth = depth
			if row.Goal == "" {
				row.Goal = row.ID
			}
			out = append(out, row)
			walk(id, depth+1)
		}
	}
	walk("", 0)
	return out
}

func subagentColor(t style.Theme, status string) style.Color {
	switch status {
	case "completed":
		return t.Success
	case "failed", "error", "timeout":
		return theme.Crimson(t)
	case "interrupted":
		return t.Warning
	}
	return t.Primary
}

func subagentMeta(row subagentRow) string {
	var parts []string
	if row.Model != "" {
		parts = append(parts, row.Model)
	}
	took := row.Took
	if row.running() && !row.Started.IsZero() {
		took = time.Since(row.Started)
	}
	if d := kit.FormatDurationShort(took); d != "" {
		parts = append(parts, d)
	}
	if row.Tools > 0 {
		parts = append(parts, kit.Plural(int(row.Tools), "tool call", "tool calls"))
	}
	if row.Tokens > 0 {
		parts = append(parts, formatTokenCount(row.Tokens)+" tokens")
	}
	return strings.Join(parts, " · ")
}
