package chat

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

// SessionAction identifies a per-session menu action invoked from the vertical ellipsis (⋮) menu.
type SessionAction string

const (
	SessionActionPin     SessionAction = "pin"
	SessionActionClone   SessionAction = "clone"
	SessionActionCopy    SessionAction = "copy"
	SessionActionExport  SessionAction = "export"
	SessionActionArchive SessionAction = "archive"
	SessionActionDelete  SessionAction = "delete"
)

// SessionSearchHit represents one deduplicated server-side session match (title or full-text transcript snippet).
type SessionSearchHit struct {
	Session    *sessionsv1.Session
	SessionID  string
	Title      string
	Snippet    string // optional transcript excerpt (may contain >>>...<<< match markers)
	MatchCount int
}

// ViewProps configures the primary Chat surface (Welcome Water+Ice Hero vs Active Full-Width Stream).
type ViewProps struct {
	Shell            rt.ShellSnapshot
	Session          rt.SessionSnapshot
	Voice            rt.VoiceSnapshot
	PromptDeck       element.Node
	SessionsOpen     bool
	Composer         state.Binding[string]
	Phase            int
	ExpandedTools    map[string]bool
	SavedOutputs     map[string]string
	WorkspaceDir     string
	OnOpenSession    func(id string)
	OnNewSession     func()
	OnSessionAction  func(sess *sessionsv1.Session, action SessionAction)
	OnSearchSessions func(ctx context.Context, query string) ([]SessionSearchHit, error)
	OnToggleSess     func()
	OnRoute         func(nav.Route)
	OnSubmit        func(string)
	OnStop          func()
	OnToggleTool    func(id string)
	OnRemedy        func(*agentv1.Remedy)
	OnExpandSaved   func(msgID int64, path string)
	OnSteerQueued   func(id string)
	OnEditQueued    func(id, text string)
	OnDropQueued    func(id string)
}

// View renders the primary Chat workspace — full-width flush-left conversation with optional Sessions sidebar.
func View(t style.Theme, vp style.Size, p ViewProps) *element.Element {
	compact := vp.H <= 26
	inWelcome := p.Session.SessionID == "" && p.Session.Transcript == nil

	var mainContent element.Node
	if inWelcome {
		mainContent = renderWelcome(t, vp, p)
	} else {
		mainContent = Stream(t, StreamProps{
			Session:       p.Session,
			Compact:       compact,
			ExpandedTools: p.ExpandedTools,
			SavedOutputs:  p.SavedOutputs,
			OnToggleTool:  p.OnToggleTool,
			OnRemedy:      p.OnRemedy,
			OnExpandSaved: p.OnExpandSaved,
		})
	}

	topPad := style.Cells(1)
	if p.SessionsOpen && vp.W >= kit.WideFrom {
		topPad = 0 // kit.Workbench already adds Top: 1 on the right pane
	}
	var centerNodes []element.Node
	centerNodes = append(centerNodes, mainContent)
	if p.PromptDeck != nil {
		centerNodes = append(centerNodes, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off}, p.PromptDeck))
	}

	// Zero-gap dock binding queued messages directly above Composer so "↱" rises seamlessly from the chat input!
	var dockNodes []element.Node
	if p.Session.Transcript != nil {
		if q := p.Session.Transcript.Queue(); q != nil && len(q.GetMessages()) > 0 {
			msgs := q.GetMessages()
			for i, qm := range msgs {
				msg := qm
				label := "Queued"
				if len(msgs) > 1 {
					label = fmt.Sprintf("Queued %d/%d", i+1, len(msgs))
				}
				dockNodes = append(dockNodes, component.Row(component.Props{
					Width:          style.Full,
					JustifyContent: style.SpaceBetween,
					AlignItems:     style.Center,
					Gap:            2,
					Padding:        style.XY(2, 0),
					FlexShrink:     style.Off,
				},
					component.RichText(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate},
						text.Span{Text: "↱ " + label + "  ", Ink: style.Ink{FG: t.FGSecondary, Attrs: style.Bold}},
						text.Span{Text: `"` + msg.GetText() + `"`, Ink: style.Ink{FG: t.FGSecondary}},
					),
					component.Row(component.Props{Gap: 2, FlexShrink: style.Off},
						kit.PlainBtn("queue-force-"+msg.GetId(), "Force", t.Primary, true, func() {
							if p.OnSteerQueued != nil {
								p.OnSteerQueued(msg.GetId())
							}
						}),
						kit.PlainBtn("queue-edit-"+msg.GetId(), "Edit", t.FGSecondary, true, func() {
							if p.OnEditQueued != nil {
								p.OnEditQueued(msg.GetId(), msg.GetText())
							}
						}),
						kit.PlainBtn("queue-drop-"+msg.GetId(), "Cancel", t.FGSecondary, true, func() {
							if p.OnDropQueued != nil {
								p.OnDropQueued(msg.GetId())
							}
						}),
					),
				))
			}
		}
	}
	dockNodes = append(dockNodes, Composer(t, ComposerProps{
		Value:    p.Composer,
		Shell:    p.Shell,
		Session:  p.Session,
		Voice:    p.Voice,
		Phase:    p.Phase,
		Compact:  vp.W < kit.WideFrom,
		OnSubmit: p.OnSubmit,
		OnStop:   p.OnStop,
	}))
	centerNodes = append(centerNodes, component.Col(component.Props{
		Width:      style.Full,
		Padding:    style.Edges{Right: 1},
		Gap:        0,
		FlexShrink: style.Off,
	}, dockNodes...))

	center := component.Col(component.Props{
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Gap:       1,
		Padding:   style.Edges{Top: topPad},
	}, centerNodes...)

	if p.SessionsOpen {
		sidebar := sessionsSidebar(sessionsSidebarProps{
			Sessions:         p.Shell.Sessions,
			ActiveID:         p.Session.SessionID,
			OnOpenSession:    p.OnOpenSession,
			OnNewSession:     p.OnNewSession,
			OnSessionAction:  p.OnSessionAction,
			OnSearchSessions: p.OnSearchSessions,
		})
		if vp.W >= kit.WideFrom {
			return kit.WorkbenchCols("chat-sessions-split", vp, 34, sidebar, center)
		}
		return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero},
			center,
			component.Dialog(component.DialogProps{
				Props: component.Props{ID: "chat-sessions-drawer", Width: style.Cells(36), Height: style.Full},
				Open: state.Bind(true, func(open bool) {
					if !open && p.OnToggleSess != nil {
						p.OnToggleSess()
					}
				}),
				Side:  style.Left,
				Parts: component.Parts{Title: "Sessions"},
			}, sidebar),
		)
	}
	return center
}

func renderWelcome(t style.Theme, vp style.Size, p ViewProps) element.Node {
	grad := theme.BrandGradient(t)
	red := theme.Crimson(t)
	simPhase := float64(p.Phase) * 0.036

	ver := p.Shell.Version
	if ver == "" {
		ver = "v2.0"
	}
	canvasH := 12
	if vp.H < 34 {
		canvasH = 9
	}
	if vp.H < 28 {
		canvasH = 6
	}

	hero := component.Col(component.Props{
		Width:      style.Full,
		Material:   style.Plain,
		Border:     style.Border{Frame: style.FrameRounded, Gradient: grad, GradientOffset: (p.Phase / 4) % 48},
		Padding:    style.Edges{Left: 2, Right: 2, Top: 1, Bottom: 1},
		Gap:        1,
		FlexShrink: style.Off,
	},
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
			component.RichText(component.Props{TextWrap: style.WrapNone, FlexShrink: style.Off},
				text.Span{Text: "i c e ", Ink: style.Ink{FG: t.Primary, Attrs: style.Bold}},
				text.Span{Text: "┃", Ink: style.Ink{FG: red, Attrs: style.Bold}},
				text.Span{Text: " b a t h", Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}},
			),
			component.Text(ver, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		),
		component.Canvas(component.CanvasProps{
			Props:  component.Props{Label: "Icebath water simulation", Width: style.Full, Height: style.Cells(canvasH), FlexShrink: style.Off},
			Deps:   state.On(p.Phase, t.Scheme),
			Cells:  func(b *graphics.Buffer) { theme.DrawIceBathBraille(b, t, simPhase) },
			Pixels: func(fb *graphics.Framebuffer) { theme.DrawIceBathPixels(fb, t, simPhase) },
		}),
	)

	wsLabel := ""
	if p.WorkspaceDir != "" {
		wsLabel = "workspace: " + filepath.Base(p.WorkspaceDir)
	}
	var sessionRows []element.Node
	shown := 0
	for _, s := range p.Shell.Sessions {
		if s == nil || s.GetArchived() {
			continue
		}
		sessionRows = append(sessionRows, renderRecentSessionRow(t, s, shown == 0, p.OnOpenSession))
		shown++
		if shown >= 5 {
			break
		}
	}
	if shown == 0 {
		sessionRows = append(sessionRows, component.Text("No sessions yet — type a message below to begin.", style.Style{FG: t.FGSecondary}))
	}

	recent := component.Col(component.Props{Width: style.Full, Gap: 1},
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, Gap: 2},
			component.Text("Recent sessions", style.Style{FG: t.FGSecondary, Attrs: style.Bold, FlexShrink: style.Off}),
			component.Text(wsLabel, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate, FlexShrink: style.Off}),
		),
		component.Col(component.Props{Width: style.Full, Gap: 0}, sessionRows...),
	)

	return component.ScrollView(component.ScrollViewProps{
		Props: kit.FlexFill,
	},
		component.Col(component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Bottom: 1},
			Gap:        1,
			FlexShrink: style.Off,
		}, hero, recent),
	)
}

func renderRecentSessionRow(t style.Theme, s *sessionsv1.Session, primary bool, onOpen func(string)) element.Node {
	icon := "·"
	if s.GetPinned() {
		icon = "★"
	}
	title := s.GetTitle()
	if title == "" {
		title = s.GetId()
	}
	fg := t.FG
	if primary {
		fg = t.FGHighlight
	}
	meta := fmt.Sprintf("%d messages", s.GetMessages())
	if br := s.GetGitBranch(); br != "" {
		meta = br + " · " + meta
	}
	when := ""
	if ts := s.GetUpdated(); ts != nil {
		when = relativeAge(ts.AsTime())
	}
	sid := s.GetId()

	return component.Box(component.Props{
		ID:         "recent-" + sid,
		Width:      style.Full,
		MouseShape: style.MouseShapePointer,
		OnClick: func(*event.MouseEvent) {
			if onOpen != nil {
				onOpen(sid)
			}
		},
	}, component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            2,
		Padding:        style.XY(1, 0),
	},
		component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
			component.Text(icon, style.Style{FG: t.Primary, FlexShrink: style.Off}),
			component.Text(title, style.Style{FG: fg, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
			component.Text("· "+meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate}),
		),
		component.Text(when, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
	))
}

type sessionsSidebarProps struct {
	Sessions         []*sessionsv1.Session
	ActiveID         string
	OnOpenSession    func(id string)
	OnNewSession     func()
	OnSessionAction  func(sess *sessionsv1.Session, action SessionAction)
	OnSearchSessions func(ctx context.Context, query string) ([]SessionSearchHit, error)
}

type sessMenuOpt struct {
	ID     string
	Label  string
	Action SessionAction
}

type sessionEntry struct {
	Session *sessionsv1.Session
	Snippet string
}

var sessionsSidebar = component.New(func(c *state.Ctx, p sessionsSidebarProps) element.Node {
	t := state.Use(c, app.Theme)
	openMenuID, setOpenMenuID := state.UseState(c, "")
	showArchived, setShowArchived := state.UseState(c, false)
	filterQuery, setFilterQuery := state.UseState(c, "")
	remoteHits, setRemoteHits := state.UseState[[]SessionSearchHit](c, nil)
	searching, setSearching := state.UseState(c, false)
	reqSeq := state.UseRef[uint64](c, 0)

	qTrim := strings.TrimSpace(filterQuery)

	// Debounced server-side search across BOTH session titles and full-text transcript contents.
	state.UseEffect(c, func() state.Cleanup {
		if len(qTrim) < 2 || p.OnSearchSessions == nil {
			reqSeq.Current++
			setRemoteHits(nil)
			setSearching(false)
			return nil
		}
		reqSeq.Current++
		seq := reqSeq.Current
		ctx, cancel := context.WithCancel(context.Background())
		setSearching(true)
		timer := time.AfterFunc(180*time.Millisecond, func() {
			hits, err := p.OnSearchSessions(ctx, qTrim)
			if ctx.Err() != nil || reqSeq.Current != seq {
				return
			}
			setSearching(false)
			if err != nil {
				return
			}
			setRemoteHits(hits)
		})
		return func() {
			timer.Stop()
			cancel()
		}
	}, state.On(qTrim))

	// Build fast lookup of loaded sessions by ID so server search hits can attach full session metadata.
	byID := make(map[string]*sessionsv1.Session, len(p.Sessions))
	archivedCount := 0
	for _, s := range p.Sessions {
		if s == nil {
			continue
		}
		byID[s.GetId()] = s
		if s.GetArchived() {
			archivedCount++
		}
	}

	var entries []sessionEntry
	if qTrim == "" {
		// Default browse view: active sessions first; optional inline archived disclosure at bottom of scroll list.
		for _, s := range p.Sessions {
			if s == nil || s.GetArchived() {
				continue
			}
			entries = append(entries, sessionEntry{Session: s})
		}
		if showArchived {
			for _, s := range p.Sessions {
				if s == nil || !s.GetArchived() {
					continue
				}
				entries = append(entries, sessionEntry{Session: s})
			}
		}
	} else {
		// Hybrid instant local filter + merged server List/Search (full-text transcript) hits.
		qLow := strings.ToLower(qTrim)
		onlyArchived := strings.Contains(qLow, "is:archived") || strings.HasPrefix(qLow, "archived:")
		onlyPinned := strings.Contains(qLow, "is:pinned") || strings.HasPrefix(qLow, "pinned:")
		cleanQ := strings.TrimSpace(strings.NewReplacer(
			"is:archived", "", "archived:", "", "is:pinned", "", "pinned:", "",
		).Replace(qLow))
		compactQ := strings.NewReplacer("-", "", "_", "", " ", "").Replace(cleanQ)

		seen := make(map[string]int)
		for _, s := range p.Sessions {
			if s == nil {
				continue
			}
			if onlyArchived && !s.GetArchived() {
				continue
			}
			if onlyPinned && !s.GetPinned() {
				continue
			}
			if cleanQ == "" || matchesLocalSession(s, cleanQ, compactQ) {
				seen[s.GetId()] = len(entries)
				entries = append(entries, sessionEntry{Session: s})
			}
		}
		for _, h := range remoteHits {
			sid := h.SessionID
			if sid == "" && h.Session != nil {
				sid = h.Session.GetId()
			}
			if sid == "" {
				continue
			}
			sess := h.Session
			if sess == nil {
				sess = byID[sid]
			}
			if sess == nil {
				sess = &sessionsv1.Session{Id: sid, Title: h.Title}
			}
			if onlyArchived && !sess.GetArchived() {
				continue
			}
			if onlyPinned && !sess.GetPinned() {
				continue
			}
			if idx, ok := seen[sid]; ok {
				if entries[idx].Snippet == "" && h.Snippet != "" {
					entries[idx].Snippet = h.Snippet
				}
				continue
			}
			seen[sid] = len(entries)
			entries = append(entries, sessionEntry{Session: sess, Snippet: h.Snippet})
		}
	}

	buildRow := func(ent sessionEntry) element.Node {
		sess := ent.Session
		sid := sess.GetId()
		title := sess.GetTitle()
		if title == "" {
			title = sid
		}
		prefix := ""
		if sess.GetPinned() {
			prefix = "★ "
		} else if sess.GetParentId() != "" {
			prefix = "  ├─ "
		}
		isActive := sid == p.ActiveID

		pinLabel := "Pin"
		if sess.GetPinned() {
			pinLabel = "Unpin"
		}
		archLabel := "Archive"
		if sess.GetArchived() {
			archLabel = "Unarchive"
		}
		opts := []sessMenuOpt{
			{ID: "pin", Label: pinLabel, Action: SessionActionPin},
			{ID: "clone", Label: "Clone session", Action: SessionActionClone},
			{ID: "copy", Label: "Copy transcript", Action: SessionActionCopy},
			{ID: "export", Label: "Export to file", Action: SessionActionExport},
			{ID: "archive", Label: archLabel, Action: SessionActionArchive},
			{ID: "delete", Label: "Delete", Action: SessionActionDelete},
		}

		menuList := component.List(component.ListProps[sessMenuOpt]{
			Collection: component.Collection[sessMenuOpt]{
				Props: component.Props{
					ID:        "sess-menu-list-" + sid,
					Label:     title + " actions",
					Width:     style.Full,
					AutoFocus: true,
				},
				Items:    opts,
				ItemKey:  func(o sessMenuOpt) string { return o.ID },
				ItemText: func(o sessMenuOpt) string { return o.Label },
				OnActivate: func(e component.Entry[sessMenuOpt]) {
					setOpenMenuID("")
					if p.OnSessionAction != nil {
						p.OnSessionAction(sess, e.Item.Action)
					}
				},
			},
		})

		ellipsisFG := t.FGSecondary
		navMat := style.Plain
		navTone := style.ToneAuto
		navFG := t.FGSecondary
		var rowWhen style.When
		if isActive {
			navMat = style.Tint
			navTone = style.Primary
			navFG = t.Primary
			ellipsisFG = t.Primary
			surf := style.Surface{Material: navMat, Tone: navTone}
			bg, fg, _ := t.Paint(surf, 0)
			lock := style.Style{Ink: style.Ink{BG: bg, FG: fg}}
			rowWhen = style.When{
				style.Hovered: lock,
				style.Pressed: lock,
			}
		}

		ellipsisBtn := component.Box(component.Props{
			ID:         "side-sess-menu-" + sid,
			Label:      "⋮",
			Tooltip:    "Session actions",
			Role:       "button",
			TabIndex:   -1,
			Padding:    style.XY(1, 0),
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         ellipsisFG,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
		}, component.Text("⋮", style.Style{TextWrap: style.WrapNone}))

		labelColNodes := []element.Node{
			component.Text(prefix+title, style.Style{TextWrap: style.WrapTruncate}),
		}
		if ent.Snippet != "" {
			labelColNodes = append(labelColNodes, renderSnippetLine(t, ent.Snippet))
		} else if sess.GetArchived() && qTrim != "" {
			labelColNodes = append(labelColNodes, component.Text("archived", style.Style{FG: t.FGDisabled, TextWrap: style.WrapTruncate}))
		}

		sessionBtn := component.Col(component.Props{
			ID:         "side-sess-" + sid,
			Label:      prefix + title,
			Role:       "button",
			FlexGrow:   1,
			FlexBasis:  style.Zero,
			MinWidth:   style.Zero,
			Gap:        0,
			MouseShape: style.MouseShapePointer,
			FG:         navFG,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
			OnClick: func(*event.MouseEvent) {
				if p.OnOpenSession != nil {
					p.OnOpenSession(sid)
				}
			},
		}, labelColNodes...)

		return component.Row(component.Props{
			Width:      style.Full,
			Material:   navMat,
			Tone:       navTone,
			Border:     style.Border{Frame: style.FramePad},
			Padding:    style.Edges{Left: 1},
			Gap:        0,
			AlignItems: style.Center,
			FlexShrink: style.Off,
			When:       rowWhen,
		},
			sessionBtn,
			component.Popover(component.PopoverProps{
				Props: component.Props{
					ID:    "side-sess-pop-" + sid,
					Label: title + " menu",
					Width: style.Cells(26),
				},
				Side: style.Right,
				Open: state.Bind(openMenuID == sid, func(open bool) {
					if open {
						setOpenMenuID(sid)
					} else if openMenuID == sid {
						setOpenMenuID("")
					}
				}),
				Content: menuList,
			}, ellipsisBtn),
		)
	}

	var rows []element.Node
	for _, ent := range entries {
		rows = append(rows, buildRow(ent))
	}
	if len(rows) == 0 {
		emptyTxt := "No sessions"
		if qTrim != "" {
			if searching {
				emptyTxt = "Searching sessions..."
			} else {
				emptyTxt = "No matching sessions"
			}
		}
		rows = append(rows, component.Text(emptyTxt, style.Style{FG: t.FGDisabled, Padding: style.XY(1, 1)}))
	}
	// Quiet inline disclosure inside scroll list ONLY when archived sessions actually exist (no static bottom footer!).
	if qTrim == "" && archivedCount > 0 {
		chev := "▸"
		if showArchived {
			chev = "▾"
		}
		rows = append(rows, component.Box(component.Props{
			ID:         "side-toggle-archived",
			Padding:    style.Edges{Left: 1, Top: 1},
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			OnClick:    func(*event.MouseEvent) { setShowArchived(!showArchived) },
		}, component.Text(fmt.Sprintf("%s Archived (%d)", chev, archivedCount), style.Style{FG: t.FGDisabled})))
	}

	// Recessed 3-row filter input directly under Sessions header — exact same width & FramePad height as active session pill.
	filterBox := component.Box(component.Props{
		Width:      style.Full,
		Padding:    style.Edges{Right: 1},
		FlexShrink: style.Off,
	}, component.Input(component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:    "side-sess-filter",
					Width: style.Full,
				},
				Value: state.Bind(filterQuery, setFilterQuery),
			},
			Placeholder: "Filter sessions...",
			OnSubmit: func(string) {
				if len(entries) > 0 && p.OnOpenSession != nil {
					p.OnOpenSession(entries[0].Session.GetId())
				}
			},
		},
		Prefix: component.IconSearch.Glyph(),
	}))

	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Padding:   style.Edges{Top: 1},
		Gap:       0,
	},
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 1, Padding: style.Edges{Left: 1, Right: 2}, FlexShrink: style.Off},
			component.Text("Sessions", style.Style{FG: t.FGHighlight, Attrs: style.Bold, FlexShrink: style.Off}),
			kit.PlainBtn("side-new", "+ New", t.Primary, true, p.OnNewSession),
		),
		filterBox,
		component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill},
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...),
		),
	)
})

func matchesLocalSession(s *sessionsv1.Session, cleanQ, compactQ string) bool {
	hay := strings.ToLower(s.GetTitle() + " " + s.GetId() + " " + s.GetGitBranch() + " " + s.GetWorkspace() + " " + s.GetPreview())
	if strings.Contains(hay, cleanQ) {
		return true
	}
	if compactQ != "" {
		compactHay := strings.NewReplacer("-", "", "_", "", " ", "").Replace(hay)
		if strings.Contains(compactHay, compactQ) {
			return true
		}
	}
	return false
}

// renderSnippetLine formats a SessionService.Search snippet (with >>>...<<< match markers) as a quiet 1-line preview.
func renderSnippetLine(t style.Theme, snippet string) element.Node {
	clean := strings.Join(strings.Fields(snippet), " ")
	var spans []text.Span
	rest := clean
	for len(rest) > 0 {
		start := strings.Index(rest, ">>>")
		if start < 0 {
			spans = append(spans, text.Span{Text: rest, Ink: style.Ink{FG: t.FGDisabled}})
			break
		}
		if start > 0 {
			spans = append(spans, text.Span{Text: rest[:start], Ink: style.Ink{FG: t.FGDisabled}})
		}
		rest = rest[start+3:]
		end := strings.Index(rest, "<<<")
		if end < 0 {
			spans = append(spans, text.Span{Text: rest, Ink: style.Ink{FG: t.FGSecondary, Attrs: style.Bold}})
			break
		}
		spans = append(spans, text.Span{Text: rest[:end], Ink: style.Ink{FG: t.FGSecondary, Attrs: style.Bold}})
		rest = rest[end+3:]
	}
	return component.RichText(component.Props{TextWrap: style.WrapTruncate}, spans...)
}

func relativeAge(ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	d := time.Since(ts)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
