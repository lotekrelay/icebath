package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// autoRunRef names one unattended run by its run ID, or by the session it created.
type autoRunRef struct {
	Run     string
	Session string
	Title   string
}

func autoTime(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return ts.AsTime().Local().Format("Jan 2 15:04")
}

func autoDuration(from, to *timestamppb.Timestamp) string {
	if from == nil || to == nil {
		return ""
	}
	return kit.FormatDurationShort(to.AsTime().Sub(from.AsTime()))
}

func autoCount(n int64, one string) string {
	return kit.Plural64(n, one, one+"s")
}

func autoUsage(tokens int64, cost float64) string {
	var parts []string
	if tokens > 0 {
		parts = append(parts, kit.Plural64(tokens, "token", "tokens"))
	}
	if cost > 0 {
		parts = append(parts, fmt.Sprintf("$%.4f", cost))
	}
	return strings.Join(parts, " · ")
}

// autoMeta joins the non-empty parts of a row's meta text.
func autoMeta(parts ...string) string {
	var out []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, " · ")
}

func autoStateDot(t style.Theme, st string) style.Color {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "completed", "done", "delivered":
		return t.Success
	case "claimed", "running", "sending":
		return t.Primary
	case "failed", "refused":
		return t.Danger
	case "cancelled", "canceled", "interrupted", "unknown", "missed", "waiting", "left", "held", "discarded", "deferred":
		return t.Warning
	}
	return t.FGSecondary
}

func autoRunActive(run *runnerv1.Run) bool {
	if run == nil {
		return false
	}
	return slices.Contains([]string{"waiting", "running", "left"}, strings.ToLower(strings.TrimSpace(run.GetState())))
}

// autoStripMarkdownInline removes common inline markdown syntax so list previews read as plain text.
func autoStripMarkdownInline(s string) string {
	s = strings.TrimSpace(s)
	for strings.HasPrefix(s, ">") {
		s = strings.TrimSpace(strings.TrimPrefix(s, ">"))
	}
	if strings.HasPrefix(s, "#") {
		trimmed := strings.TrimLeft(s, "#")
		if strings.HasPrefix(trimmed, " ") {
			s = strings.TrimSpace(trimmed)
		}
	}
	// Replace inline [label](url) links with label.
	for {
		open := strings.IndexByte(s, '[')
		if open < 0 {
			break
		}
		mid := strings.Index(s[open:], "](")
		if mid < 0 {
			break
		}
		mid += open
		end := strings.IndexByte(s[mid+2:], ')')
		if end < 0 {
			break
		}
		end += mid + 2
		s = s[:open] + s[open+1:mid] + s[end+1:]
	}
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s)
}

// autoTruncatePreview collapses multi-paragraph text to a crisp single-line preview for list rows.
func autoTruncatePreview(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var line string
	for _, part := range strings.Split(s, "\n") {
		if part = autoStripMarkdownInline(part); part != "" {
			line = part
			break
		}
	}
	multi := strings.Contains(s, "\n")
	if maxRunes <= 0 {
		maxRunes = 140
	}
	if utf8.RuneCountInString(line) > maxRunes {
		r := []rune(line)
		return strings.TrimSpace(string(r[:maxRunes-1])) + "…"
	}
	if multi {
		return line + " …"
	}
	return line
}

// autoShortTarget shortens long file paths on list rows while leaving short targets intact.
func autoShortTarget(shown string) string {
	shown = strings.TrimSpace(shown)
	if strings.HasPrefix(shown, "File ") {
		raw := strings.TrimSpace(strings.TrimPrefix(shown, "File "))
		if raw != "" && (len(raw) > 28 || strings.Contains(raw, "/")) {
			return "File " + filepath.Base(raw)
		}
	}
	return shown
}

// autoSectionBar renders a full SectionHead on wide viewports and a compact action row on narrow viewports
// where the top section selector already displays the section title.
func autoSectionBar(t style.Theme, compact bool, title, meta string, actions ...element.Node) element.Node {
	if !compact {
		return kit.SectionHead(t, title, meta, actions...)
	}
	var left element.Node
	if meta = strings.TrimSpace(meta); meta != "" {
		left = component.Text(meta, style.Style{FG: t.FGSecondary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate})
	} else {
		left = component.Spacer()
	}
	var right element.Node
	if len(actions) > 0 {
		right = component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, actions...)
	}
	return component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		FlexWrap:       style.On,
		Gap:            1,
		FlexShrink:     style.Off,
	}, left, right)
}

// autoPinnedSection pins a section header above its scrollable body so resizing or focus changes
// never clip top action buttons off-screen.
func autoPinnedSection(header, scrollBody element.Node) element.Node {
	props := kit.FlexFill
	props.Width = style.Full
	props.Height = style.Full
	props.Gap = 1
	var nodes []element.Node
	if header != nil {
		nodes = append(nodes, component.Box(component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Right: 1},
			FlexShrink: style.Off,
		}, header))
	}
	nodes = append(nodes, scrollBody)
	return component.Col(props, nodes...)
}

func autoParseLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

func autoParseCSV(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// autoParseDurationSecs parses empty as 0, plain integers as seconds, or Go durations like "10m" or "1h30m".
func autoParseDurationSecs(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 0 {
			return 0, false
		}
		return n, true
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, false
	}
	return int64(math.Round(d.Seconds())), true
}

func autoFormatDurationSecs(secs int64) string {
	if secs <= 0 {
		return ""
	}
	d := time.Duration(secs) * time.Second
	if secs%3600 == 0 {
		return fmt.Sprintf("%dh", secs/3600)
	}
	if secs%60 == 0 {
		return fmt.Sprintf("%dm", secs/60)
	}
	return d.String()
}

func autoField(t style.Theme, label string, ctrl element.Node, extra ...element.Node) element.Node {
	nodes := make([]element.Node, 0, 2+len(extra))
	if label != "" {
		nodes = append(nodes, component.Text(label, style.Style{FG: t.FGSecondary}))
	}
	if ctrl != nil {
		nodes = append(nodes, ctrl)
	}
	for _, n := range extra {
		if n != nil {
			nodes = append(nodes, n)
		}
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, nodes...)
}

func autoSwitchRow(t style.Theme, id, label, hint string, val bool, set func(bool)) element.Node {
	return kit.SettingRow(t, label, "", hint, component.Switch(component.ToggleProps{
		Field: component.Field[bool]{
			Props: component.Props{ID: id},
			Value: state.Bind(val, set),
		},
	}), false)
}

func autoInput(id, val string, set func(string), placeholder string, autoFocus bool, onSubmit func()) element.Node {
	tf := component.TextField{
		Field: component.Field[string]{
			Props: component.Props{ID: id, Width: style.Full, Elevation: style.Flat, AutoFocus: autoFocus},
			Value: state.Bind(val, set),
		},
		Placeholder: placeholder,
	}
	if onSubmit != nil {
		tf.OnSubmit = func(string) { onSubmit() }
	}
	return component.Input(component.InputProps{TextField: tf})
}

func autoGrowInput(id, val string, set func(string), placeholder string, autoFocus bool, onSubmit func()) element.Node {
	var sub func(string)
	if onSubmit != nil {
		sub = func(string) { onSubmit() }
	}
	return kit.AutoTextArea(kit.AutoTextAreaProps{
		ID:            id,
		Value:         state.Bind(val, set),
		Placeholder:   placeholder,
		MinRows:       1,
		MaxRows:       4,
		SubmitOnEnter: true,
		AutoFocus:     autoFocus,
		InModal:       true,
		OnSubmit:      sub,
	})
}

func autoTextArea(id, val string, set func(string), placeholder string, rows int, autoFocus bool) element.Node {
	if rows <= 0 {
		rows = 3
	}
	return kit.AutoTextArea(kit.AutoTextAreaProps{
		ID:          id,
		Value:       state.Bind(val, set),
		Placeholder: placeholder,
		MinRows:     rows,
		MaxRows:     max(rows+4, 8),
		AutoFocus:   autoFocus,
		InModal:     true,
	})
}

// autoDialogRows stacks rows inside a modal with hairlines between them.
func autoDialogRows(t style.Theme, rows ...element.Node) element.Node {
	var out []element.Node
	for _, row := range rows {
		if row == nil {
			continue
		}
		if len(out) > 0 {
			out = append(out, kit.Hairline(t, 1))
		}
		out = append(out, row)
	}
	if len(out) == 0 {
		return nil
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, out...)
}

func autoErrorPanel(t style.Theme, msg string) element.Node {
	return kit.TintPanel(t, style.Danger, 2, 0,
		component.Text(msg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
	)
}

func autoWarnPanel(t style.Theme, msg string, actions ...element.Node) element.Node {
	nodes := []element.Node{component.Text(msg, style.Style{FG: t.Warning, TextWrap: style.WrapWord})}
	var valid []element.Node
	for _, a := range actions {
		if a != nil {
			valid = append(valid, a)
		}
	}
	if len(valid) > 0 {
		nodes = append(nodes, component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, valid...))
	}
	return kit.TintPanel(t, style.Warning, 2, 1, nodes...)
}

// renderQueuedRows renders queued deliveries with their Details, Resend, and Drop actions.
func renderQueuedRows(t style.Theme, queued []*runnerv1.Queued, canAct bool, onRun func(autoRunRef), onResend, onDrop func(*runnerv1.Queued)) []element.Node {
	var rows []element.Node
	for _, item := range queued {
		q := item
		title := cmp.Or(q.GetShown(), q.GetAddress())
		if onRun != nil {
			title = autoShortTarget(title)
		}
		second := autoTime(q.GetCreated())
		if strings.EqualFold(q.GetState(), "waiting") && q.GetNext() != nil {
			second = "next try " + autoTime(q.GetNext())
		}
		var desc []string
		if q.GetTitle() != "" && onRun != nil {
			desc = append(desc, q.GetTitle())
		}
		if q.GetFailure() {
			desc = append(desc, "Failure notice")
		}
		if q.GetError() != "" {
			desc = append(desc, q.GetError())
		}
		if q.GetHeld() != "" {
			desc = append(desc, q.GetHeld())
		}
		var right []element.Node
		if q.GetRun() != "" && onRun != nil {
			right = append(right, kit.SecondaryBtn("dlv-run-"+q.GetId(), "Details", style.ToneAuto, func() {
				onRun(autoRunRef{Run: q.GetRun(), Title: q.GetTitle()})
			}))
		}
		if canAct && q.GetResendable() {
			right = append(right, kit.SecondaryBtn("dlv-resend-"+q.GetId(), "Resend", style.Primary, func() { onResend(q) }))
		}
		if canAct && q.GetDroppable() {
			right = append(right, kit.SecondaryBtn("dlv-drop-"+q.GetId(), "Drop", style.Danger, func() { onDrop(q) }))
		}
		rows = append(rows, kit.DotListRow(t, autoStateDot(t, q.GetState()), title,
			autoMeta(q.GetState(), second), strings.Join(desc, "\n"), right...))
	}
	return rows
}

func dropDeliveryConfirm(t style.Theme, q *runnerv1.Queued, onCancel, onConfirm func()) element.Node {
	target := q.GetShown()
	if target == "" {
		target = q.GetAddress()
	}
	return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
		ID:           "dlv-drop-confirm",
		Title:        "Drop delivery to " + target + "?",
		Message:      "This delivery will not be sent.",
		ConfirmLabel: "Drop",
		ConfirmTone:  style.Danger,
		OnCancel:     onCancel,
		OnConfirm:    onConfirm,
	})
}

func autoResendDeliveryConfirm(t style.Theme, q *runnerv1.Queued, onCancel, onConfirm func()) element.Node {
	target := q.GetShown()
	if target == "" {
		target = q.GetAddress()
	}
	msg := "Sends this delivery again."
	if !q.GetKeyed() {
		msg = "Sends this delivery again. Targets that do not deduplicate messages may receive a duplicate."
	}
	return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
		ID:           "dlv-resend-confirm",
		Title:        "Resend delivery to " + target + "?",
		Message:      msg,
		ConfirmLabel: "Resend",
		ConfirmTone:  style.Primary,
		OnCancel:     onCancel,
		OnConfirm:    onConfirm,
	})
}

type runDetailDialogProps struct {
	Runtime       *rt.Runtime
	Ref           autoRunRef
	Live          *runnerv1.ListResponse
	OnClose       func()
	OnOpenSession func(string)
	OnOpenOrigin  func(source, origin string)
	OnCancelRun   func(*runnerv1.Run)
	OnNotice      func(string)
}

func autoFindLiveRun(live *runnerv1.ListResponse, runID, session string) *runnerv1.Run {
	if live == nil {
		return nil
	}
	for _, list := range [][]*runnerv1.Run{live.GetLive(), live.GetRecent()} {
		for _, r := range list {
			if runID != "" && r.GetId() == runID {
				return r
			}
			if runID == "" && session != "" && r.GetSession() == session {
				return r
			}
		}
	}
	return nil
}

// runDetailDialog shows the output, attempts, and queued deliveries of one unattended run.
var runDetailDialog = component.New(func(c *state.Ctx, p runDetailDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	runID, setRunID := state.UseState(c, p.Ref.Run)
	loaded, setLoaded := state.UseState(c, false)
	loadErr, setLoadErr := state.UseState(c, "")
	attempts, setAttempts := state.UseState[*runnerv1.AttemptsResponse](c, nil)
	queued, setQueued := state.UseState[*runnerv1.DeliveriesResponse](c, nil)
	replyText, setReplyText := state.UseState(c, "")
	replyWhole, setReplyWhole := state.UseState(c, false)
	dropping, setDropping := state.UseState[*runnerv1.Queued](c, nil)
	resending, setResending := state.UseState[*runnerv1.Queued](c, nil)
	rev, bumpRev := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)

	// Reset cached state whenever the target run reference changes.
	state.UseEffect(c, func() state.Cleanup {
		setRunID(p.Ref.Run)
		setLoaded(false)
		setLoadErr("")
		setAttempts(nil)
		setQueued(nil)
		setReplyText("")
		setReplyWhole(false)
		setDropping(nil)
		setResending(nil)
		return nil
	}, state.On(p.Ref))

	liveRun := autoFindLiveRun(p.Live, runID, p.Ref.Session)
	liveState := ""
	liveReply := ""
	if liveRun != nil {
		liveState = liveRun.GetState()
		liveReply = strings.TrimSpace(liveRun.GetReply())
	}
	isActive := autoRunActive(liveRun)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Runner == nil {
			setLoaded(true)
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			fail := func(err error) {
				if bg.Err() == context.Canceled {
					return
				}
				setLoadErr(rt.DescribeError(err).Message)
				setLoaded(true)
			}
			id := p.Ref.Run
			if id == "" && p.Ref.Session != "" {
				of, err := svcs.Runner.RunOf(bg, &runnerv1.RunOfRequest{Session: p.Ref.Session})
				if err != nil {
					fail(err)
					return
				}
				id = of.GetAttempt().GetRun()
			}
			var att *runnerv1.AttemptsResponse
			var dlv *runnerv1.DeliveriesResponse
			if id != "" {
				var err error
				att, err = svcs.Runner.Attempts(bg, &runnerv1.AttemptsRequest{Run: id})
				if err != nil {
					fail(err)
					return
				}
				dlv, err = svcs.Runner.Deliveries(bg, &runnerv1.DeliveriesRequest{Run: id})
				if err != nil {
					fail(err)
					return
				}
			}

			sess := p.Ref.Session
			source := ""
			origin := ""
			var started *timestamppb.Timestamp
			if liveRun != nil {
				if sess == "" {
					sess = liveRun.GetSession()
				}
				source = liveRun.GetSource()
				started = liveRun.GetStarted()
			}
			for _, a := range att.GetAttempts() {
				if a.GetKind() != "run" {
					continue
				}
				if sess == "" && a.GetSession() != "" {
					sess = a.GetSession()
				}
				if source == "" && a.GetSource() != "" {
					source = a.GetSource()
				}
				if origin == "" && a.GetOrigin() != "" {
					origin = a.GetOrigin()
				}
				if started == nil {
					if a.GetStarted() != nil {
						started = a.GetStarted()
					} else {
						started = a.GetClaimed()
					}
				}
			}

			// Upgrade truncated live reply to full Markdown output from SessionService.Get or CronService.Output.
			outText := liveReply
			outWhole := false
			if !isActive {
				if sess != "" && svcs.Sessions != nil {
					if got, err := svcs.Sessions.Get(bg, &sessionsv1.GetRequest{Id: sess}); err == nil {
						var head string
						if liveReply != "" {
							r := []rune(liveReply)
							if len(r) > 60 {
								r = r[:60]
							}
							head = string(r)
						}
						var lastAssistant, matched string
						for _, m := range got.GetMessages() {
							if m.GetRole() != sessionsv1.Role_ROLE_ASSISTANT {
								continue
							}
							txt := strings.TrimSpace(m.GetText())
							if txt == "" {
								continue
							}
							lastAssistant = txt
							if head != "" && strings.HasPrefix(txt, head) {
								matched = txt
							}
						}
						if matched != "" {
							outText, outWhole = matched, true
						} else if lastAssistant != "" {
							outText, outWhole = lastAssistant, true
						}
					}
				}
				if !outWhole && source == "cron" && origin != "" && started != nil && svcs.Cron != nil {
					if outs, err := svcs.Cron.Outputs(bg, &cronv1.JobRequest{Id: origin}); err == nil {
						var near *cronv1.Output
						bestDiff := 2 * time.Minute
						startTime := started.AsTime()
						for _, o := range outs.GetOutputs() {
							if o.GetAt() == nil {
								continue
							}
							diff := o.GetAt().AsTime().Sub(startTime)
							if diff < 0 {
								diff = -diff
							}
							if diff <= bestDiff {
								bestDiff = diff
								near = o
							}
						}
						if near != nil {
							if read, err := svcs.Cron.Output(bg, &cronv1.OutputRequest{Id: origin, Path: near.GetPath()}); err == nil && strings.TrimSpace(read.GetText()) != "" {
								outText, outWhole = read.GetText(), true
							}
						}
					}
				}
			}

			if bg.Err() == context.Canceled {
				return
			}
			if id != "" {
				setRunID(id)
			}
			setAttempts(att)
			setQueued(dlv)
			setReplyText(outText)
			setReplyWhole(outWhole)
			setLoadErr("")
			setLoaded(true)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Ref, liveState, liveReply, rev))

	svcs := p.Runtime.Services()
	canAct := svcs != nil && svcs.Runner != nil
	execResend := func(q *runnerv1.Queued) {
		if svcs == nil || svcs.Runner == nil || q == nil {
			return
		}
		runnerSvc := svcs.Runner
		reqID := rand.Text()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := runnerSvc.Resend(bg, &runnerv1.ResendRequest{Id: q.GetId(), RequestId: reqID})
			if err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			} else if p.OnNotice != nil && resp.GetDone() != "" {
				p.OnNotice(resp.GetDone())
			}
			bumpRev(0)
		}()
	}

	var body []element.Node
	if loadErr != "" {
		body = append(body, autoErrorPanel(t, loadErr))
	}
	session := p.Ref.Session
	if session == "" && liveRun != nil {
		session = liveRun.GetSession()
	}
	originSrc, originID := "", ""
	if liveRun != nil {
		originSrc = liveRun.GetSource()
	}
	heading := style.Style{FG: t.FGHighlight, Attrs: style.Bold}

	if !loaded {
		body = append(body, kit.LoadingRow(t, "Loading run..."))
	} else {
		shownReply := replyText
		if shownReply == "" {
			shownReply = liveReply
		}
		if shownReply != "" {
			outHdr := component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, FlexShrink: style.Off},
				component.Text("Output", heading),
				kit.SecondaryBtn("run-detail-copy", "Copy output", style.ToneAuto, func() {
					if curApp != nil {
						_ = curApp.Clipboard().Write(shownReply)
					}
					if p.OnNotice != nil {
						p.OnNotice("Output copied")
					}
				}),
			)
			body = append(body, outHdr, component.Markdown(component.MarkdownProps{
				Props:    component.Props{ID: "run-detail-output", Width: style.Full},
				Content:  shownReply,
				WrapCode: true,
			}))
			if !replyWhole && !isActive {
				body = append(body, component.Text("Preview only; the full transcript is no longer available.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
		} else if isActive {
			body = append(body, component.Text("Output will appear here once the run finishes.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}

		if len(attempts.GetAttempts()) == 0 && loadErr == "" && shownReply == "" {
			body = append(body, kit.EmptyState(t, "No run history", "No attempts recorded for this run.", nil))
		} else if len(attempts.GetAttempts()) > 0 {
			var runRows, tryRows []element.Node
			for _, a := range attempts.GetAttempts() {
				when := a.GetStarted()
				if when == nil {
					when = a.GetClaimed()
				}
				var desc []string
				for _, line := range []string{a.GetError(), a.GetHalt()} {
					if line != "" && !slices.Contains(desc, line) {
						desc = append(desc, line)
					}
				}
				if a.GetKind() == "delivery" {
					tryRows = append(tryRows, kit.DotListRow(t, autoStateDot(t, a.GetStatus()), a.GetAddress(),
						autoMeta(a.GetStatus(), autoTime(when), fmt.Sprintf("try %d", a.GetNumber())), strings.Join(desc, "\n")))
					continue
				}
				if session == "" && a.GetSession() != "" {
					session = a.GetSession()
				}
				if originSrc == "" && a.GetSource() != "" {
					originSrc = a.GetSource()
				}
				if originID == "" && a.GetOrigin() != "" {
					originID = a.GetOrigin()
				}
				exit := ""
				if a.GetExited() && a.GetExit() != 0 {
					exit = fmt.Sprintf("exit code %d", a.GetExit())
				}
				sched := ""
				if a.GetScheduled() != nil {
					sched = "scheduled " + autoTime(a.GetScheduled())
				}
				prog := ""
				if a.GetFinished() == nil && a.GetProgress() != nil {
					prog = "progress " + autoTime(a.GetProgress())
				}
				pid := ""
				if a.GetFinished() == nil && a.GetPid() > 0 {
					pid = fmt.Sprintf("PID %d", a.GetPid())
				}
				cause := ""
				if a.GetCause() != "" {
					cause = "cause: " + strings.ReplaceAll(a.GetCause(), "_", " ")
				}
				reason := ""
				if a.GetReason() != "" && a.GetReason() != a.GetCause() {
					reason = "reason: " + strings.ReplaceAll(a.GetReason(), "_", " ")
				}
				extraLine := autoMeta(exit, autoUsage(a.GetInputTokens()+a.GetOutputTokens(), a.GetCost()), a.GetOutcome(), sched, prog, cause, reason, pid)
				if extraLine != "" {
					desc = append(desc, extraLine)
				}
				runRows = append(runRows, kit.DotListRow(t, autoStateDot(t, a.GetStatus()), fmt.Sprintf("Attempt %d", a.GetNumber()),
					autoMeta(a.GetStatus(), autoTime(when), autoDuration(a.GetStarted(), a.GetFinished())), strings.Join(desc, "\n")))
			}
			appendSection := func(secTitle string, secRows []element.Node) {
				if len(secRows) == 0 {
					return
				}
				if len(body) > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				body = append(body, component.Text(secTitle, heading), autoDialogRows(t, secRows...))
			}
			appendSection("Attempts", runRows)
			appendSection("Deliveries", renderQueuedRows(t, queued.GetDeliveries(), canAct, nil, setResending, setDropping))
			appendSection("Delivery attempts", tryRows)
		}
	}

	var actions []element.Node
	if isActive && canAct && p.OnCancelRun != nil {
		actions = append(actions, kit.SecondaryBtn("run-detail-cancel", "Cancel run", style.Danger, func() { p.OnCancelRun(liveRun) }))
	}
	if originID != "" && p.OnOpenOrigin != nil && slices.Contains([]string{"cron", "webhook", "loop", "heartbeat"}, originSrc) {
		lbl := "Open source"
		switch originSrc {
		case "cron":
			lbl = "View cron job"
		case "webhook":
			lbl = "View webhook"
		case "loop":
			lbl = "View loop"
		case "heartbeat":
			lbl = "View heartbeat"
		}
		actions = append(actions, kit.SecondaryBtn("run-detail-origin", lbl, style.ToneAuto, func() {
			p.OnClose()
			p.OnOpenOrigin(originSrc, originID)
		}))
	}
	if session != "" && p.OnOpenSession != nil {
		actions = append(actions, kit.SecondaryBtn("run-detail-chat", "Open chat", style.ToneAuto, func() { p.OnOpenSession(session) }))
	}
	actions = append(actions, kit.PrimaryBtn("run-detail-done", "Done", style.Primary, p.OnClose))

	title := p.Ref.Title
	if title == "" {
		title = "Run details"
	}
	subtitle := ""
	if runID != "" {
		subtitle = "Run " + runID
	}
	if liveState != "" {
		subtitle = autoMeta(subtitle, liveState)
	}
	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "run-detail-modal",
		Title:    title,
		Subtitle: subtitle,
		MaxWidth: 84,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))}
	if resending != nil {
		q := resending
		nodes = append(nodes, autoResendDeliveryConfirm(t, q, func() { setResending(nil) }, func() {
			setResending(nil)
			execResend(q)
		}))
	}
	if dropping != nil {
		q := dropping
		nodes = append(nodes, dropDeliveryConfirm(t, q, func() { setDropping(nil) }, func() {
			setDropping(nil)
			if svcs == nil || svcs.Runner == nil {
				return
			}
			runnerSvc := svcs.Runner
			reqID := rand.Text()
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := runnerSvc.Drop(bg, &runnerv1.DropRequest{Id: q.GetId(), RequestId: reqID})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil && resp.GetDone() != "" {
					p.OnNotice(resp.GetDone())
				}
				bumpRev(0)
			}()
		}))
	}
	return element.Fragment(nodes...)
})

type deliveriesPanelProps struct {
	Runtime        *rt.Runtime
	Live           *runnerv1.ListResponse
	Compact        bool
	Inline         bool
	Filter         string
	OnFilter       func(string)
	OnOpenRun      func(autoRunRef)
	OnOpenSettings func()
	OnNotice       func(string)
}

// deliveriesPanel lists queued deliveries, unreachable targets, and the target kinds a job can deliver to.
var deliveriesPanel = component.New(func(c *state.Ctx, p deliveriesPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	subTab, setSubTab := state.UseState(c, "deliveries")
	localFilter, setLocalFilter := state.UseState(c, "")
	filter := localFilter
	setFilter := setLocalFilter
	if p.OnFilter != nil {
		filter = p.Filter
		setFilter = p.OnFilter
	}
	loaded, setLoaded := state.UseState(c, false)
	loadErr, setLoadErr := state.UseState(c, "")
	queued, setQueued := state.UseState[*runnerv1.DeliveriesResponse](c, nil)
	dead, setDead := state.UseState[*runnerv1.DeadTargetsResponse](c, nil)
	targets, setTargets := state.UseState[*runnerv1.TargetsResponse](c, nil)
	checkAddr, setCheckAddr := state.UseState(c, "")
	dropping, setDropping := state.UseState[*runnerv1.Queued](c, nil)
	resending, setResending := state.UseState[*runnerv1.Queued](c, nil)
	rev, bumpRev := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)

	// Reset cached data and dialogs on profile switch.
	state.UseEffect(c, func() state.Cleanup {
		setLoaded(false)
		setLoadErr("")
		setQueued(nil)
		setDead(nil)
		setTargets(nil)
		setDropping(nil)
		setResending(nil)
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Runner == nil {
			setLoaded(true)
			return nil
		}
		runnerSvc := svcs.Runner
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		go func() {
			defer cancel()
			req := &runnerv1.DeliveriesRequest{}
			if filter != "" {
				req.States = []string{filter}
			}
			var errs []string
			dlv, err := runnerSvc.Deliveries(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				errs = append(errs, rt.DescribeError(err).Message)
			}
			gone, err := runnerSvc.DeadTargets(bg, &runnerv1.DeadTargetsRequest{})
			if err != nil && bg.Err() != context.Canceled {
				errs = append(errs, rt.DescribeError(err).Message)
			}
			kinds, err := runnerSvc.Targets(bg, &runnerv1.TargetsRequest{})
			if err != nil && bg.Err() != context.Canceled {
				errs = append(errs, rt.DescribeError(err).Message)
			}
			if bg.Err() == context.Canceled {
				return
			}
			if dlv != nil {
				setQueued(dlv)
			}
			if gone != nil {
				setDead(gone)
			}
			if kinds != nil {
				setTargets(kinds)
			}
			setLoadErr(strings.Join(errs, "\n"))
			setLoaded(true)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Live, filter, rev))

	svcs := p.Runtime.Services()
	canAct := svcs != nil && svcs.Runner != nil
	act := func(fn func(context.Context, *rt.Services) (string, error)) {
		if svcs == nil || svcs.Runner == nil {
			return
		}
		curSvcs := svcs
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			done, err := fn(bg, curSvcs)
			if err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			} else if p.OnNotice != nil && done != "" {
				p.OnNotice(done)
			}
			bumpRev(0)
		}()
	}

	var headActs []element.Node
	if !p.Inline {
		if p.OnOpenSettings != nil {
			headActs = append(headActs, kit.SplitButton(kit.SplitButtonProps{
				ID:        "dlv-refresh",
				Label:     "Refresh",
				OnDefault: func() { bumpRev(0) },
				Options: []kit.SplitOption{
					{ID: "dlv-settings", Label: "Delivery settings", Run: p.OnOpenSettings},
				},
			}))
		} else {
			headActs = append(headActs, kit.SecondaryBtn("dlv-refresh", "Refresh", style.ToneAuto, func() { bumpRev(0) }))
		}
	}

	subBar := kit.SegmentedBar("dlv-subtab", []kit.SegmentOption{
		{Label: "Deliveries", Value: "deliveries"},
		{Label: "Targets", Value: "targets"},
	}, subTab, setSubTab)

	var header element.Node
	var rows []element.Node
	if p.Inline {
		header = kit.SectionHead(t, "Deliveries", "Queued outputs and delivery targets", subBar)
	} else if p.Compact {
		header = component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			FlexWrap:       style.On,
			Gap:            1,
			FlexShrink:     style.Off,
		}, subBar, component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, headActs...))
	} else {
		header = kit.SectionHead(t, "Deliveries", "Run results sent to chats, files, and other targets", headActs...)
		rows = append(rows, subBar)
	}

	if loadErr != "" {
		rows = append(rows, autoErrorPanel(t, loadErr))
	}

	if subTab == "targets" {
		if !loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading delivery targets..."))
		} else {
			var targetRows []element.Node
			if canAct {
				targetRows = append(targetRows, autoField(t, "Test a delivery address",
					kit.AutoTextArea(kit.AutoTextAreaProps{
						ID:            "dlv-check-addr",
						Value:         state.Bind(checkAddr, setCheckAddr),
						Placeholder:   "e.g. notice, inbox, file:~/digest.md",
						MinRows:       1,
						MaxRows:       4,
						SubmitOnEnter: true,
						InModal:       false,
					}),
					deliverCheck(deliverCheckProps{Runtime: p.Runtime, Addresses: checkAddr, ShowValid: true}),
				))
			}
			for _, target := range targets.GetTargets() {
				addr := target.GetKind()
				if target.GetRest() != "" {
					addr += ":" + target.GetRest()
				}
				targetRows = append(targetRows, kit.ListRow(t, target.GetTitle(), addr, target.GetAbout()))
			}
			if card := kit.GroupCard(t, "Delivery targets", "", nil, targetRows...); card != nil {
				rows = append(rows, card)
			} else {
				rows = append(rows, kit.EmptyState(t, "No delivery targets", "", nil))
			}
		}
	} else {
		rows = append(rows, kit.SegmentedBar("dlv-filter", []kit.SegmentOption{
			{Label: "All", Value: ""},
			{Label: "Waiting", Value: "waiting"},
			{Label: "Sending", Value: "sending"},
			{Label: "Failed", Value: "failed"},
			{Label: "Unknown", Value: "unknown"},
			{Label: "Delivered", Value: "delivered"},
		}, filter, setFilter))

		if !loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading deliveries..."))
		} else {
			qRows := renderQueuedRows(t, queued.GetDeliveries(), canAct, p.OnOpenRun, setResending, setDropping)
			if card := kit.GroupCard(t, "", "", nil, qRows...); card != nil {
				rows = append(rows, card)
			} else if filter != "" {
				rows = append(rows, kit.EmptyState(t, "No "+filter+" deliveries", "", nil))
			} else {
				rows = append(rows, kit.EmptyState(t, "No deliveries", "Results sent by cron jobs, webhooks, and loops appear here.", nil))
			}

			var deadRows []element.Node
			for _, item := range dead.GetTargets() {
				target := item
				var right []element.Node
				if canAct {
					right = append(right, kit.SecondaryBtn("dlv-revive-"+target.GetKey(), "Re-enable", style.Primary, func() {
						reqID := rand.Text()
						act(func(bg context.Context, s *rt.Services) (string, error) {
							resp, err := s.Runner.Revive(bg, &runnerv1.ReviveRequest{Target: target.GetKey(), RequestId: reqID})
							return resp.GetDone(), err
						})
					}))
				}
				until := ""
				if target.GetExpires() != nil {
					until = "skipped until " + autoTime(target.GetExpires())
				}
				deadRows = append(deadRows, kit.DotListRow(t, t.Danger, target.GetAddress(), autoMeta("since "+autoTime(target.GetMarked()), until), target.GetReason(), right...))
			}
			if card := kit.GroupCard(t, "Unreachable targets", fmt.Sprintf("%d skipped", len(deadRows)), nil, deadRows...); card != nil {
				rows = append(rows, card)
			}
		}
	}

	var bodyNode element.Node
	if p.Inline {
		inlineItems := append([]element.Node{header}, rows...)
		bodyNode = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, inlineItems...)
	} else {
		bodyNode = autoPinnedSection(header, kit.KeyedScrollBody("auto-body-deliveries-"+subTab, false, rows...))
	}
	nodes := []element.Node{bodyNode}
	if resending != nil {
		q := resending
		nodes = append(nodes, autoResendDeliveryConfirm(t, q, func() { setResending(nil) }, func() {
			setResending(nil)
			reqID := rand.Text()
			act(func(bg context.Context, s *rt.Services) (string, error) {
				resp, err := s.Runner.Resend(bg, &runnerv1.ResendRequest{Id: q.GetId(), RequestId: reqID})
				return resp.GetDone(), err
			})
		}))
	}
	if dropping != nil {
		q := dropping
		nodes = append(nodes, dropDeliveryConfirm(t, q, func() { setDropping(nil) }, func() {
			setDropping(nil)
			reqID := rand.Text()
			act(func(bg context.Context, s *rt.Services) (string, error) {
				resp, err := s.Runner.Drop(bg, &runnerv1.DropRequest{Id: q.GetId(), RequestId: reqID})
				return resp.GetDone(), err
			})
		}))
	}
	return element.Fragment(nodes...)
})

type autoLedgerPanelProps struct {
	Runtime   *rt.Runtime
	Live      *runnerv1.ListResponse
	OnOpenRun func(autoRunRef)
	OnNotice  func(string)
}

const autoLedgerPage = 50

// autoLedgerPanel lists global execution attempts (runs and delivery tries) and supports RunOf lookup by session ID.
var autoLedgerPanel = component.New(func(c *state.Ctx, p autoLedgerPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	kind, setKind := state.UseState(c, "")
	status, setStatus := state.UseState(c, "")
	offset, setOffset := state.UseState(c, 0)
	loaded, setLoaded := state.UseState(c, false)
	loadErr, setLoadErr := state.UseState(c, "")
	resp, setResp := state.UseState[*runnerv1.AttemptsResponse](c, nil)
	lookupOpen, setLookupOpen := state.UseState(c, false)
	lookupSess, setLookupSess := state.UseState(c, "")
	lookupErr, setLookupErr := state.UseState(c, "")
	lookupBusy, setLookupBusy := state.UseState(c, false)
	rev, bumpRev := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)

	state.UseEffect(c, func() state.Cleanup {
		setLoaded(false)
		setLoadErr("")
		setResp(nil)
		setOffset(0)
		setLookupOpen(false)
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Runner == nil {
			setLoaded(true)
			return nil
		}
		runnerSvc := svcs.Runner
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		go func() {
			defer cancel()
			got, err := runnerSvc.Attempts(bg, &runnerv1.AttemptsRequest{
				Kind:   kind,
				Status: status,
				Limit:  autoLedgerPage,
				Offset: int32(offset),
			})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
			} else {
				setLoadErr("")
				setResp(got)
			}
			setLoaded(true)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Live, kind, status, offset, rev))

	svcs := p.Runtime.Services()
	var rows []element.Node
	rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off},
		kit.SegmentedBar("ledger-kind", []kit.SegmentOption{
			{Label: "All", Value: ""},
			{Label: "Runs", Value: "run"},
			{Label: "Deliveries", Value: "delivery"},
		}, kind, func(v string) {
			setKind(v)
			setOffset(0)
		}),
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "ledger-status", Width: style.Cells(20)},
				Value: state.Bind(status, func(v string) {
					setStatus(v)
					setOffset(0)
				}),
			},
			Choices: component.Choices[string]{Options: []component.Choice[string]{
				{Item: component.Item{Label: "Any status"}, Value: ""},
				{Item: component.Item{Label: "Completed"}, Value: "completed"},
				{Item: component.Item{Label: "Running"}, Value: "running"},
				{Item: component.Item{Label: "Failed"}, Value: "failed"},
				{Item: component.Item{Label: "Canceled"}, Value: "cancelled"},
				{Item: component.Item{Label: "Interrupted"}, Value: "interrupted"},
				{Item: component.Item{Label: "Missed"}, Value: "missed"},
				{Item: component.Item{Label: "Unknown"}, Value: "unknown"},
			}},
		}),
		kit.SecondaryBtn("ledger-find-btn", "Find by session", style.ToneAuto, func() {
			setLookupSess("")
			setLookupErr("")
			setLookupBusy(false)
			setLookupOpen(true)
		}),
		kit.SecondaryBtn("ledger-refresh", "Refresh", style.ToneAuto, func() { bumpRev(0) }),
	))

	if loadErr != "" {
		rows = append(rows, autoErrorPanel(t, loadErr))
	}
	if !loaded {
		rows = append(rows, kit.LoadingRow(t, "Loading attempts..."))
	} else if len(resp.GetAttempts()) == 0 {
		rows = append(rows, kit.EmptyState(t, "No recorded attempts", "Run and delivery attempts appear here.", nil))
	} else {
		var cardRows []element.Node
		for _, item := range resp.GetAttempts() {
			a := item
			when := a.GetStarted()
			if when == nil {
				when = a.GetClaimed()
			}
			title := a.GetTitle()
			if title == "" {
				title = a.GetSource()
			}
			if a.GetKind() == "delivery" && a.GetAddress() != "" {
				title = autoMeta(title, a.GetAddress())
			}
			var right []element.Node
			if a.GetRun() != "" && p.OnOpenRun != nil {
				right = append(right, kit.SecondaryBtn("ledger-open-"+a.GetId(), "Details", style.ToneAuto, func() {
					p.OnOpenRun(autoRunRef{Run: a.GetRun(), Session: a.GetSession(), Title: a.GetTitle()})
				}))
			}
			var descParts []string
			if a.GetNumber() > 1 {
				if a.GetKind() == "delivery" {
					descParts = append(descParts, fmt.Sprintf("try %d", a.GetNumber()))
				} else {
					descParts = append(descParts, fmt.Sprintf("attempt %d", a.GetNumber()))
				}
			}
			if a.GetError() != "" {
				descParts = append(descParts, a.GetError())
			}
			cardRows = append(cardRows, kit.DotListRow(t, autoStateDot(t, a.GetStatus()), title,
				autoMeta(a.GetKind(), a.GetStatus(), autoTime(when)),
				strings.Join(descParts, "\n"), right...))
		}
		if card := kit.GroupCard(t, "", fmt.Sprintf("%d total", resp.GetTotal()), nil, cardRows...); card != nil {
			rows = append(rows, card)
		}
		if total := int(resp.GetTotal()); total > autoLedgerPage {
			pager := []element.Node{component.Text(fmt.Sprintf("%d–%d of %d", offset+1, min(offset+autoLedgerPage, total), total), style.Style{FG: t.FGSecondary})}
			if offset > 0 {
				pager = append(pager, kit.SecondaryBtn("ledger-prev", "Previous", style.ToneAuto, func() { setOffset(max(offset-autoLedgerPage, 0)) }))
			}
			if offset+autoLedgerPage < total {
				pager = append(pager, kit.SecondaryBtn("ledger-next", "Next", style.ToneAuto, func() { setOffset(offset + autoLedgerPage) }))
			}
			rows = append(rows, component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, pager...))
		}
	}

	if lookupOpen {
		submitLookup := func() {
			if lookupBusy {
				return
			}
			sid := strings.TrimSpace(lookupSess)
			if sid == "" {
				setLookupErr("Enter a session ID.")
				return
			}
			if svcs == nil || svcs.Runner == nil {
				setLookupErr("Runner service is unavailable.")
				return
			}
			runnerSvc := svcs.Runner
			setLookupBusy(true)
			setLookupErr("")
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				got, err := runnerSvc.RunOf(bg, &runnerv1.RunOfRequest{Session: sid})
				setLookupBusy(false)
				if err != nil {
					setLookupErr(rt.DescribeError(err).Message)
					return
				}
				if !got.GetFound() || got.GetAttempt() == nil {
					setLookupErr("No unattended run found for that session.")
					return
				}
				setLookupOpen(false)
				if p.OnOpenRun != nil {
					p.OnOpenRun(autoRunRef{
						Run:     got.GetAttempt().GetRun(),
						Session: sid,
						Title:   got.GetAttempt().GetTitle(),
					})
				}
			}()
		}
		var mBody []element.Node
		if lookupErr != "" {
			mBody = append(mBody, autoErrorPanel(t, lookupErr))
		}
		mBody = append(mBody, autoField(t, "Session ID",
			autoInput("ledger-lookup-sess", lookupSess, setLookupSess, "Enter a session ID (including deleted sessions)", true, submitLookup),
		))
		lbl := "Find run"
		if lookupBusy {
			lbl = "Searching..."
		}
		rows = append(rows, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "ledger-lookup-modal",
			Title:    "Find run by session",
			Subtitle: "Look up the unattended run that created a session",
			MaxWidth: 60,
			OnClose:  func() { setLookupOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("ledger-lookup-cancel", "Cancel", style.ToneAuto, func() { setLookupOpen(false) }),
				kit.PrimaryBtn("ledger-lookup-submit", lbl, style.Primary, submitLookup),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, mBody...)))
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})

type deliverCheckProps struct {
	Runtime   *rt.Runtime
	Addresses string
	ShowValid bool
}

// deliverCheck validates delivery addresses as they are typed.
var deliverCheck = component.New(func(c *state.Ctx, p deliverCheckProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	addrs := state.UseDebounce(c, strings.TrimSpace(p.Addresses), 250*time.Millisecond)
	result, setResult := state.UseState[*runnerv1.CheckResponse](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if addrs == "" || svcs == nil || svcs.Runner == nil {
			setResult(nil)
			return nil
		}
		runnerSvc := svcs.Runner
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := runnerSvc.Check(bg, &runnerv1.CheckRequest{Addresses: addrs})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				resp = &runnerv1.CheckResponse{Problem: rt.DescribeError(err).Message}
			}
			setResult(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, addrs))

	if result == nil {
		return nil
	}
	if result.GetProblem() != "" {
		return component.Text(result.GetProblem(), style.Style{FG: t.Danger, Padding: style.Edges{Bottom: 1}, TextWrap: style.WrapWord})
	}
	if !p.ShowValid {
		return nil
	}
	var shown []string
	for _, a := range result.GetAddresses() {
		shown = append(shown, a.GetShown())
	}
	if len(shown) == 0 {
		return nil
	}
	return component.Text("→ "+strings.Join(shown, ", "), style.Style{FG: t.FGSecondary, Padding: style.Edges{Bottom: 1}, TextWrap: style.WrapWord})
})
