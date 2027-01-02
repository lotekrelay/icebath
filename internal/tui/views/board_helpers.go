package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// boardModalHeight clamps a modal's height to the viewport with room for margins.
func boardModalHeight(vp style.Size, maxH int) style.Dimension {
	if vp.H <= 0 {
		return style.Cells(maxH)
	}
	return style.Cells(max(min(vp.H-4, maxH), 16))
}

// boardCompactHeight clamps tall modals on compact viewports while letting roomy viewports auto-size.
func boardCompactHeight(vp style.Size, maxH int) style.Dimension {
	if vp.H > 0 && vp.H < kit.RoomyFrom {
		return boardModalHeight(vp, maxH)
	}
	if vp.H > 0 && maxH > 0 && vp.H-4 < maxH {
		return boardModalHeight(vp, maxH)
	}
	return 0
}

// boardPinnedBody keeps a header (such as status banners) fixed above an independently scrollable modal body.
func boardPinnedBody(key string, header []element.Node, body ...element.Node) element.Node {
	var top []element.Node
	for _, n := range header {
		if n != nil {
			top = append(top, n)
		}
	}
	if len(top) == 0 {
		return kit.KeyedScrollBody(key, false, body...)
	}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinHeight: style.Zero,
		Gap:       1,
	},
		component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, top...),
		kit.KeyedScrollBody(key, false, body...),
	)
}

// boardAutoTextArea renders a uniform auto-growing TextArea via kit.AutoTextArea.
func boardAutoTextArea(id, value string, set func(string), placeholder string, minRows, maxRows int, autoFocus, disabled, inModal, submitOnEnter bool, onSubmit func()) element.Node {
	props := kit.AutoTextAreaProps{
		ID:            id,
		Value:         state.Bind(value, set),
		Placeholder:   placeholder,
		MinRows:       minRows,
		MaxRows:       maxRows,
		SubmitOnEnter: submitOnEnter,
		AutoFocus:     autoFocus,
		Disabled:      disabled,
		InModal:       inModal,
	}
	if onSubmit != nil {
		props.OnSubmit = func(string) { onSubmit() }
	}
	return kit.AutoTextArea(props)
}

// boardSeparateWithHairlines interleaves subtle surface-blended hairlines between non-nil rows.
func boardSeparateWithHairlines(t style.Theme, elev style.Elevation, rows []element.Node) []element.Node {
	var out []element.Node
	for _, r := range rows {
		if r == nil {
			continue
		}
		if len(out) > 0 {
			out = append(out, kit.Hairline(t, elev))
		}
		out = append(out, r)
	}
	return out
}

var (
	boardStuckPassesRe = regexp.MustCompile(`for (\d+) pass(?:es)?`)
	boardGCRe          = regexp.MustCompile(`(?i)gc complete:\s*(\d+)\s*workspace\(s\),\s*(\d+)\s*event row\(s\),\s*(\d+)\s*log file\(s\)\s*removed`)
	boardUnlinkHintRe  = regexp.MustCompile(`\s*Use ` + "`" + `/kanban [^` + "`" + `]+` + "`" + `[^.\n]*\.?`)
	boardRawBytesRe    = regexp.MustCompile(`\(attachment\s+\d+,\s*(\d+)\s*bytes\)`)
)

// boardConciseWait rewrites verbose server dispatch wait messages into single-line plain English without CLI commands.
func boardConciseWait(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	switch {
	case strings.Contains(low, "unassigned") && strings.Contains(low, "fallback"):
		return "Ready tasks are unassigned and have no fallback profile"
	case strings.Contains(low, "start tasks is disabled"):
		return "Auto-dispatch is off — ready tasks are waiting"
	case strings.HasPrefix(s, "Profile ") && strings.Contains(low, "does not exist locally"):
		name, _, _ := strings.Cut(strings.TrimPrefix(s, "Profile "), " does not exist")
		name = strings.TrimSpace(name)
		if name != "" {
			return "Profile " + name + " not found — reassign its ready tasks"
		}
		return "Assigned profile not found — reassign its ready tasks"
	case strings.HasPrefix(s, "Profile ") && strings.Contains(low, "not in allowed profiles"):
		name, _, _ := strings.Cut(strings.TrimPrefix(s, "Profile "), " is not in")
		name = strings.TrimSpace(name)
		if name != "" {
			return "Profile " + name + " isn't in Allowed profiles"
		}
		return "Assigned profile isn't in Allowed profiles"
	case strings.HasPrefix(s, "No running icebath server serves profile "):
		rest := strings.TrimPrefix(s, "No running icebath server serves profile ")
		name, _, _ := strings.Cut(rest, ",")
		name, _, _ = strings.Cut(name, ".")
		name = strings.TrimSpace(name)
		if name != "" {
			return "No running server serves profile " + name
		}
		return "No running server serves this profile"
	default:
		return boardSanitizeCLIHint(s)
	}
}

// boardConciseStuck rewrites the server stuck-board notice into concise plain English without raw slash commands.
func boardConciseStuck(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := boardStuckPassesRe.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		return "Ready tasks haven't started after " + kit.Plural(n, "pass", "passes") + " — check Diagnostics"
	}
	return boardSanitizeCLIHint(s)
}

// boardSanitizeCLIHint strips raw slash-command instructions and awkward server grammar for TUI display.
func boardSanitizeCLIHint(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if strings.Contains(low, "helper job task estimates") {
		return "No helper model configured for task estimates — connect a provider or pick a helper model in Settings"
	}
	if strings.Contains(low, "helper model") && strings.Contains(low, "/providers") && strings.Contains(low, "/settings") {
		return "No helper model configured — connect a provider or pick a helper model in Settings"
	}
	s = boardUnlinkHintRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "Check /kanban diagnostics.", "Check Diagnostics.")
	s = strings.ReplaceAll(s, "/kanban diagnostics", "Diagnostics")
	s = strings.ReplaceAll(s, "in /providers", "in Providers")
	s = strings.ReplaceAll(s, "in /settings", "in Settings")
	s = strings.ReplaceAll(s, "/providers", "Providers")
	s = strings.ReplaceAll(s, "/settings", "Settings")
	s = strings.ReplaceAll(s, " 1 times", " 1 time")
	s = strings.TrimSpace(s)
	return s
}

// boardFormatGCMessage formats the server's GC complete string into plain, grammatical English.
func boardFormatGCMessage(raw string) string {
	s := strings.TrimSpace(raw)
	if m := boardGCRe.FindStringSubmatch(s); m != nil {
		ws, _ := strconv.Atoi(m[1])
		ev, _ := strconv.Atoi(m[2])
		lg, _ := strconv.Atoi(m[3])
		return fmt.Sprintf("Cleanup complete: %s, %s, %s removed",
			kit.Plural(ws, "workspace", "workspaces"),
			kit.Plural(ev, "event", "events"),
			kit.Plural(lg, "log", "logs"),
		)
	}
	s = strings.ReplaceAll(s, "GC complete", "Cleanup complete")
	s = strings.ReplaceAll(s, "(s)", "s")
	return s
}

// boardMoveSubtitle maps a server-declared Move verb to crisp plain English for the move modal subtitle.
func boardMoveSubtitle(mv *kanbanv1.Move) string {
	if mv == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(mv.GetVerb())) {
	case "block":
		return "Pause task until a blocker is resolved"
	case "schedule":
		return "Defer task until a scheduled time"
	case "unblock":
		return "Move task back to Ready"
	case "complete":
		return "Mark task complete"
	case "request-changes", "request_changes", "changes":
		return "Return task to assignee with requested changes"
	case "review", "request-review", "request_review":
		return "Send task for review"
	case "approve":
		return "Approve and complete task"
	case "retry":
		return "Retry task in Ready"
	case "reopen":
		return "Move task back to active work"
	case "ready", "promote":
		return "Move task to Ready"
	case "start":
		return "Start working on this task"
	case "todo":
		return "Move task to Todo"
	case "triage":
		return "Move task to Triage"
	}
	about := strings.TrimSpace(mv.GetAbout())
	if about == "" {
		return ""
	}
	return strings.ToUpper(about[:1]) + about[1:]
}

// boardFormatWorktreeBase formats a session worktree's base description without awkward capitalization.
func boardFormatWorktreeBase(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return ""
	}
	low := strings.ToLower(base)
	if strings.Contains(low, "your local head") && strings.Contains(low, "remote could not be reached") {
		return "Base: local HEAD (remote unreachable)"
	}
	if rest, ok := strings.CutPrefix(base, "Your "); ok {
		return "Base: " + rest
	}
	return "Base: " + base
}

// boardFormatAttachedNotice formats an attachment upload confirmation with human-readable byte size.
func boardFormatAttachedNotice(name string, size int64, raw string) string {
	name = strings.TrimSpace(name)
	if name != "" && size > 0 {
		return fmt.Sprintf("Attached %s (%s)", name, kit.FormatBytes(size))
	}
	if m := boardRawBytesRe.FindStringSubmatch(raw); m != nil {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			return boardRawBytesRe.ReplaceAllString(raw, "("+kit.FormatBytes(n)+")")
		}
	}
	return strings.TrimSpace(raw)
}

// boardOpenChat opens the given session and switches the view to Chat.
func boardOpenChat(runtime *rt.Runtime, onNavigate func(nav.Route), sid string) {
	if runtime == nil || strings.TrimSpace(sid) == "" {
		return
	}
	runtime.OpenSession(sid)
	if onNavigate != nil {
		onNavigate(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
	}
}

// boardClaimHolder strips internal hand-claim prefixes and host/pid suffixes for display.
func boardClaimHolder(claim string) string {
	holder := strings.TrimPrefix(strings.TrimSpace(claim), "hand:")
	if i := strings.LastIndex(holder, "@"); i > 0 {
		holder = holder[:i]
	}
	return cmp.Or(holder, "manual claim")
}

// boardGuardReason maps a server dispatch guard enum to plain English.
func boardGuardReason(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "infrastructure_cooldown":
		return "infrastructure cooldown"
	case "rate_limit_cooldown":
		return "rate-limit cooldown"
	case "blocker_auth":
		return "authentication blocked"
	case "recent_success":
		return "recently completed"
	case "active_pr":
		return "open pull request"
	default:
		return strings.ReplaceAll(strings.TrimSpace(reason), "_", " ")
	}
}

// boardBlockKindLabel maps a task block_kind enum to plain English.
func boardBlockKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "needs_input":
		return "Needs input"
	case "dependency":
		return "Waiting on dependency"
	case "capability":
		return "Missing capability"
	case "transient":
		return "Temporary error"
	default:
		return strings.ReplaceAll(strings.TrimSpace(kind), "_", " ")
	}
}

// boardVerifyStatusLabel maps a VerifyService status enum to plain English.
func boardVerifyStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "":
		return "Idle"
	case "not_applicable":
		return "Not applicable"
	case "unverified":
		return "Not verified"
	case "disabled":
		return "Tracking disabled"
	case "stale":
		return "Stale (files changed)"
	case "passed":
		return "Passed"
	case "failed":
		return "Failed"
	default:
		return strings.ToUpper(status[:1]) + strings.ReplaceAll(status[1:], "_", " ")
	}
}

// boardFormatTimestamp formats a protobuf timestamp concisely in local time.
func boardFormatTimestamp(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return at.AsTime().Local().Format("2006-01-02 15:04")
}

// boardEventPayload extracts the human-readable summary string from a JSON event payload.
func boardEventPayload(ev *kanbanv1.Event) string {
	if ev == nil {
		return ""
	}
	raw := strings.TrimSpace(ev.GetPayload())
	if raw == "" {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) != nil || obj == nil {
		return ""
	}
	for _, key := range []string{"reason", "summary", "error", "note", "message", "text", "result"} {
		if val, ok := obj[key].(string); ok {
			val = strings.TrimSpace(val)
			if val != "" && !boardLooksSnakeEnum(val) {
				return val
			}
		}
	}
	return ""
}

func boardLooksSnakeEnum(s string) bool {
	if !strings.Contains(s, "_") || strings.ContainsAny(s, " \t\n") {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && r != '_' {
			return false
		}
	}
	return true
}

// boardSlashToRoute maps a diagnostic slash remedy (e.g. "/providers", "/settings kanban_dispatch") to a TUI route.
func boardSlashToRoute(slash string) (nav.Route, bool) {
	slash = strings.TrimSpace(slash)
	if slash == "" {
		return nav.Route{}, false
	}
	cmd, arg, _ := strings.Cut(strings.TrimPrefix(slash, "/"), " ")
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	arg = strings.TrimSpace(arg)
	switch cmd {
	case "providers":
		return nav.SettingsRoute(nav.SettingsIntegrations, "providers", "providers", ""), true
	case "profiles":
		return nav.SettingsRoute(nav.SettingsSecurity, "profiles", "profiles", ""), true
	case "settings":
		return nav.ResolveConfigRoute(arg, ""), true
	case "":
		return nav.Route{}, false
	default:
		return nav.ResolveOpenView(cmd, arg), true
	}
}

type boardWarningHandlers struct {
	Prefix      string
	Board       string
	TaskID      string
	Runtime     *rt.Runtime
	OnNavigate  func(nav.Route)
	OnNotice    func(string)
	OnReload    func()
	OnOpenTab   func(taskID, tab, workspace string)
	OnOpenBoard func(section string)
	OnFocusNote func(taskID string)
	OnOpenMove  func(taskID, verb string)
}

func boardWarningActionLabel(a *kanbanv1.Action) string {
	lbl := strings.TrimSpace(a.GetLabel())
	if len(lbl) <= 28 {
		return lbl
	}
	switch a.GetKind() {
	case "reclaim":
		return "Reclaim"
	case "reassign":
		return "Change assignee"
	case "comment":
		return "Add comment"
	case "workspace":
		return "Set workspace"
	}
	if s := strings.TrimSpace(a.GetSlash()); s != "" {
		cmd, _, _ := strings.Cut(strings.TrimPrefix(s, "/"), " ")
		switch strings.ToLower(cmd) {
		case "settings":
			return "Open settings"
		case "providers":
			return "Open providers"
		case "profiles":
			return "Open profiles"
		}
	}
	if cmd := strings.TrimSpace(a.GetCommand()); cmd != "" {
		verb, _, _ := strings.Cut(cmd, " ")
		if verb != "" {
			return strings.ToUpper(verb[:1]) + strings.ToLower(verb[1:])
		}
	}
	return "Fix"
}

// boardRenderWarningCard renders one diagnostic warning with all typed server remedy actions clickable.
func boardRenderWarningCard(t style.Theme, w *kanbanv1.Warning, h boardWarningHandlers) element.Node {
	if w == nil {
		return nil
	}
	dot := t.Danger
	tone := style.Danger
	if w.GetSeverity() == "warning" {
		dot = t.Warning
		tone = style.Warning
	}
	meta := cmp.Or(w.GetSeverity(), "warning")
	if w.GetCount() > 1 {
		meta += " · " + kit.Plural(int(w.GetCount()), "time", "times")
	}
	if w.GetLast() != nil {
		meta += " · " + boardAgo(w.GetLast().AsTime())
	}

	notice := func(msg string) {
		if h.OnNotice != nil && msg != "" {
			h.OnNotice(msg)
		}
	}
	reclaim := func() {
		svcs := h.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(h.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Kanban.Reclaim(bg, &kanbanv1.ReclaimRequest{
				Board:     h.Board,
				Id:        h.TaskID,
				RequestId: rand.Text(),
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			notice(cmp.Or(resp.GetMessage(), "Reclaimed "+h.TaskID))
			if h.OnReload != nil {
				h.OnReload()
			}
		}()
	}

	runAction := func(a *kanbanv1.Action) {
		switch a.GetKind() {
		case "reclaim":
			reclaim()
			return
		case "reassign":
			if h.OnOpenTab != nil {
				h.OnOpenTab(h.TaskID, "setup", "")
				return
			}
		case "comment":
			if h.OnFocusNote != nil {
				h.OnFocusNote(h.TaskID)
				return
			}
		case "workspace":
			if h.OnOpenTab != nil {
				h.OnOpenTab(h.TaskID, "setup", a.GetWorkspace())
				return
			}
		}
		if s := strings.TrimSpace(a.GetSlash()); s != "" {
			if route, ok := boardSlashToRoute(s); ok && h.OnNavigate != nil {
				h.OnNavigate(route)
				return
			}
		}
		if cmd := strings.TrimSpace(a.GetCommand()); cmd != "" {
			verb, _, _ := strings.Cut(cmd, " ")
			switch strings.ToLower(verb) {
			case "log":
				if h.OnOpenTab != nil {
					h.OnOpenTab(h.TaskID, "log", "")
					return
				}
			case "context":
				if h.OnOpenTab != nil {
					h.OnOpenTab(h.TaskID, "context", "")
					return
				}
			case "assign", "model", "workspace", "edit", "save", "setup":
				if h.OnOpenTab != nil {
					h.OnOpenTab(h.TaskID, "setup", "")
					return
				}
			case "attach", "detach", "files":
				if h.OnOpenTab != nil {
					h.OnOpenTab(h.TaskID, "files", "")
					return
				}
			case "plan", "specify", "decompose", "estimate":
				if h.OnOpenTab != nil {
					h.OnOpenTab(h.TaskID, "plan", "")
					return
				}
			case "comment", "note":
				if h.OnFocusNote != nil {
					h.OnFocusNote(h.TaskID)
					return
				}
			case "events", "activity":
				if h.OnOpenBoard != nil {
					h.OnOpenBoard("activity")
					return
				}
			case "workers", "dispatch":
				if h.OnOpenBoard != nil {
					h.OnOpenBoard("workers")
					return
				}
			case "diagnostics":
				if h.OnOpenBoard != nil {
					h.OnOpenBoard("diagnostics")
					return
				}
			case "overview", "stats":
				if h.OnOpenBoard != nil {
					h.OnOpenBoard("overview")
					return
				}
			case "swarms":
				if h.OnOpenBoard != nil {
					h.OnOpenBoard("swarms")
					return
				}
			case "subscriptions":
				if h.OnOpenBoard != nil {
					h.OnOpenBoard("subscriptions")
					return
				}
			case "boards":
				if h.OnOpenBoard != nil {
					h.OnOpenBoard("boards")
					return
				}
			case "unlink", "link":
				if h.OnOpenTab != nil {
					h.OnOpenTab(h.TaskID, "links", "")
					return
				}
			case "reclaim":
				reclaim()
				return
			case "complete", "unblock", "retry", "reopen", "block", "schedule", "approve", "request-changes", "review", "start", "todo", "triage":
				if h.OnOpenMove != nil {
					h.OnOpenMove(h.TaskID, strings.ToLower(verb))
					return
				}
			}
			if h.OnOpenTab != nil {
				h.OnOpenTab(h.TaskID, "setup", "")
				return
			}
			notice("Open this task to resolve")
			return
		}
		if strings.TrimSpace(a.GetSlash()) != "" {
			if h.OnOpenTab != nil {
				h.OnOpenTab(h.TaskID, "setup", "")
				return
			}
			notice("Open this task to resolve")
		}
	}

	var actionBtns []element.Node
	var notes []string
	for i, act := range w.GetActions() {
		a := act
		lbl := strings.TrimSpace(a.GetLabel())
		if lbl == "" {
			continue
		}
		btnLbl := boardWarningActionLabel(a)
		if btnLbl != lbl {
			notes = append(notes, boardSanitizeCLIHint(lbl))
		}
		btnTone := style.ToneAuto
		if a.GetSuggested() {
			btnTone = style.Primary
		}
		actionBtns = append(actionBtns, kit.SecondaryBtn(
			fmt.Sprintf("%s-act-%s-%d", h.Prefix, w.GetKind(), i),
			btnLbl,
			btnTone,
			func() { runAction(a) },
		))
	}

	rows := []element.Node{
		kit.StatusRow(dot, t.FGHighlight, w.GetTitle()),
		component.Text(meta, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}),
	}
	if detail := boardSanitizeCLIHint(w.GetDetail()); detail != "" {
		rows = append(rows, component.Text(detail, style.Style{FG: t.FG, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
	}
	if len(notes) > 0 {
		rows = append(rows, component.Text(strings.Join(notes, " · "), style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
	}
	if len(actionBtns) > 0 {
		rows = append(rows, component.Row(component.Props{
			Width:      style.Full,
			Gap:        1,
			FlexWrap:   style.On,
			Padding:    style.Edges{Left: 2},
			FlexShrink: style.Off,
		}, actionBtns...))
	}
	return kit.TintPanel(t, tone, 2, 0, rows...)
}

// boardWorktreeRepoRoot maps a managed worktree path (.../.worktrees/<name>) back to its main repository root.
func boardWorktreeRepoRoot(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	clean := filepath.Clean(dir)
	parent := filepath.Dir(clean)
	if filepath.Base(parent) == ".worktrees" {
		root := filepath.Dir(parent)
		if root != "" && root != "." && root != parent {
			return root
		}
	}
	return clean
}

// boardFolderChoices builds deduplicated folder options from projects, session folder, and runtime CWD.
func boardFolderChoices(projects *projectsv1.ListResponse, sessionFolder, cwd, current string) []component.Choice[string] {
	var out []component.Choice[string]
	seen := map[string]bool{}
	add := func(path, label, group string) {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		if label == "" {
			label = projectPath(path)
		}
		out = append(out, component.Choice[string]{
			Item:  component.Item{ID: path, Label: label, Description: projectPath(path), Group: group},
			Value: path,
		})
	}
	if sessionFolder != "" {
		add(sessionFolder, "Session folder · "+projectPath(sessionFolder), "Active")
	}
	if projects != nil {
		for _, pr := range projects.GetProjects() {
			if pr.GetArchived() {
				continue
			}
			for i, f := range pr.GetFolders() {
				if f.GetMissing() {
					continue
				}
				lbl := pr.GetName()
				if f.GetLabel() != "" {
					lbl += " (" + f.GetLabel() + ")"
				} else if i > 0 {
					lbl += " · " + projectPath(f.GetPath())
				}
				add(f.GetPath(), lbl, "Projects")
			}
		}
	}
	if cwd != "" {
		add(cwd, "Working folder · "+projectPath(cwd), "Active")
	}
	if current != "" {
		add(current, projectPath(current), "Custom")
	}
	return out
}

// boardResolveFolder returns the effective target folder for Worktrees and Verify.
func boardResolveFolder(picked, sessionFolder string, projects *projectsv1.ListResponse, cwd string) string {
	if p := strings.TrimSpace(picked); p != "" {
		return p
	}
	if s := strings.TrimSpace(sessionFolder); s != "" {
		return s
	}
	if projects != nil {
		active := projects.GetActive()
		for _, pr := range projects.GetProjects() {
			if !pr.GetArchived() && active != "" && (pr.GetId() == active || pr.GetSlug() == active) {
				if len(pr.GetFolders()) > 0 && pr.GetFolders()[0].GetPath() != "" {
					return pr.GetFolders()[0].GetPath()
				}
			}
		}
	}
	return strings.TrimSpace(cwd)
}

type boardFolderPickerProps struct {
	ID       string
	Value    string
	Choices  []component.Choice[string]
	Viewport style.Size
	OnChange func(string)
}

// boardFolderPicker lets the user switch between project/session folders or enter any custom path.
var boardFolderPicker = component.New(func(c *state.Ctx, p boardFolderPickerProps) element.Node {
	t := state.Use(c, app.Theme)
	draft, setDraft := state.UseState(c, p.Value)
	editing, setEditing := state.UseState(c, false)

	state.UseEffect(c, func() state.Cleanup {
		setDraft(p.Value)
		return nil
	}, state.On(p.Value))

	apply := func() {
		next := boardLocalPath(strings.TrimSpace(draft))
		if next == "" {
			return
		}
		setEditing(false)
		if p.OnChange != nil {
			p.OnChange(next)
		}
	}

	if editing {
		return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        p.ID + "-input",
							FlexGrow:  1,
							FlexBasis: style.Zero,
							Material:  style.Panel,
							Elevation: style.Flat,
							AutoFocus: true,
						},
						Value: state.Bind(draft, setDraft),
					},
					Placeholder: "/path/to/repository",
					OnSubmit:    func(string) { apply() },
				},
			}),
			kit.PrimaryBtn(p.ID+"-apply", "Use", style.Primary, apply),
			kit.SecondaryBtn(p.ID+"-cancel", "Cancel", style.ToneAuto, func() {
				setDraft(p.Value)
				setEditing(false)
			}),
		)
	}

	opts := p.Choices
	if p.Value != "" && !slices.ContainsFunc(opts, func(o component.Choice[string]) bool { return o.Value == p.Value }) {
		opts = append(opts, component.Choice[string]{
			Item:  component.Item{ID: p.Value, Label: projectPath(p.Value)},
			Value: p.Value,
		})
	}
	return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
		component.Text("Folder", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: p.ID + "-select", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				Value: state.Bind(p.Value, func(v string) {
					if p.OnChange != nil {
						p.OnChange(v)
					}
				}),
			},
			Choices: component.Choices[string]{
				Options: opts,
				Filter:  component.Filter{Show: len(opts) > 6, Placeholder: "Filter folders..."},
			},
			Placeholder: "Choose folder...",
		}),
		kit.SecondaryBtn(p.ID+"-custom", "Custom path", style.ToneAuto, func() {
			setDraft(p.Value)
			setEditing(true)
		}),
	)
})
