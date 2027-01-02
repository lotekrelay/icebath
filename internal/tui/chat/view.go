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

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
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
	SessionActionRename  SessionAction = "rename"
	SessionActionDetails SessionAction = "details"
	SessionActionUpload  SessionAction = "upload"
	SessionActionEnd     SessionAction = "end"
	SessionActionShut    SessionAction = "shut"
	SessionActionLeave   SessionAction = "leave"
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
	ModelsOpen       bool
	ModelGroups      []ProviderGroup
	ModelsLoading    bool
	ModelsErr        string
	Composer         state.Binding[string]
	Phase            int
	ExpandedTools    map[string]bool
	SavedOutputs     map[string]string
	SavedHasMore     map[string]bool
	WorkspaceDir     string
	SetupDismissed   bool
	OnOpenSession    func(id string)
	OnNewSession     func()
	OnNewInFolder    func()
	OnImportSessions func()
	OnArchiveOld     func()
	OnLoadMoreSess   func()
	OnSessionAction  func(sess *sessionsv1.Session, action SessionAction)
	OnSearchSessions func(ctx context.Context, query string) ([]SessionSearchHit, error)
	OnToggleSess     func()
	OnToggleModels   func()
	OnSelectModel    func(provider, model string)
	OnRefreshModels  func()
	OnRoute          func(nav.Route)
	OnSubmit         func(string)
	OnStop           func()
	OnToggleTool     func(id string)
	OnRemedy         func(*agentv1.Remedy)
	OnExpandSaved    func(msgID int64, path string)
	OnLoadMoreSaved  func(msgID int64, path string)
	OnSteerQueued    func(id string)
	OnDropQueued     func(id string)
	OnDismissSetup   func()
	OnContinueLost   func()
	OnDiscardLost    func()
	OnCloneSession   func()
	OnOpenContext    func()
	OnOpenSessCfg    func()
	OnOpenFiles      func()
	OnOpenUndo       func()
	OnOpenDetails    func()
	OnOpenPalette    func()
	BackRoute        *nav.Route // Optional return link when Chat was opened from Work.
	Compose          ComposeProps

	Sides         []*agentv1.SideResult
	OnDismissSide func(taskID string)
	OnMessageMenu func(msg *sessionsv1.Message, at style.Point)
	OnSubagents   func()
}

type chatViewArgs struct {
	Theme style.Theme
	VP    style.Size
	Props ViewProps
}

// View renders the primary Chat workspace — full-width flush-left conversation with optional Sessions sidebar.
func View(t style.Theme, vp style.Size, p ViewProps) *element.Element {
	return chatViewComp(chatViewArgs{Theme: t, VP: vp, Props: p})
}

var chatViewComp = component.New(func(c *state.Ctx, args chatViewArgs) element.Node {
	t, vp, p := args.Theme, args.VP, args.Props
	sessHint := keys.Hint(c, keys.CmdSessions)
	modelsHint := keys.Hint(c, keys.CmdModels)
	paletteHint := keys.Hint(c, keys.CmdPalette)
	compact := vp.H <= 26
	inWelcome := p.Session.SessionID == "" && p.Session.Transcript == nil

	var mainContent element.Node
	if inWelcome {
		mainContent = renderWelcome(t, vp, p, paletteHint)
	} else {
		mainContent = Stream(t, StreamProps{
			Session:         p.Session,
			Compact:         compact,
			ExpandedTools:   p.ExpandedTools,
			SavedOutputs:    p.SavedOutputs,
			SavedHasMore:    p.SavedHasMore,
			OnToggleTool:    p.OnToggleTool,
			OnRemedy:        p.OnRemedy,
			OnExpandSaved:   p.OnExpandSaved,
			OnLoadMoreSaved: p.OnLoadMoreSaved,
			Sides:           p.Sides,
			OnDismissSide:   p.OnDismissSide,
			OnOpenSession:   p.OnOpenSession,
			OnMessageMenu:   p.OnMessageMenu,
			OnSubagents:     p.OnSubagents,
			OnRoute:         p.OnRoute,
		})
	}

	wide := vp.W >= kit.WideFrom
	padX := 2
	if !wide {
		padX = 1
	}
	bannerPad := style.Edges{Left: style.Cells(padX), Right: style.Cells(padX)}
	// ScrollView/Stream reserve 1 cell on the right for the scrollbar track, so Right: padX-1 yields
	// pixel-symmetric left/right margins matching the HeaderBar on both edges.
	mainPad := style.Edges{Top: 1, Left: style.Cells(padX), Right: style.Cells(padX - 1)}

	var centerNodes []element.Node
	showSetup := p.Shell.Connected && p.Shell.SetupDue && !p.Shell.SetupReady && !p.SetupDismissed && p.Shell.PrimaryModel == "" && p.Session.Model == ""
	if showSetup {
		setupPad := bannerPad
		setupPad.Top = 1
		mainPad.Top = 0
		centerNodes = append(centerNodes, component.Box(component.Props{Key: "chat-setup", Width: style.Full, Padding: setupPad, FlexShrink: style.Off},
			renderSetupBanner(t, p),
		))
	}
	// Compact interactive Chat <-> Work context strip when inside an active session.
	if !inWelcome {
		if strip := renderSessionContextBar(t, vp, p); strip != nil {
			stripPad := bannerPad
			stripPad.Top = 1
			mainPad.Top = 0
			centerNodes = append(centerNodes, component.Box(component.Props{Key: "chat-context-bar", Width: style.Full, Padding: stripPad, FlexShrink: style.Off}, strip))
		}
	}
	centerNodes = append(centerNodes, component.Col(component.Props{
		Key:       "chat-main",
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Padding:   mainPad,
		Gap:       0,
	}, mainContent))
	if p.PromptDeck != nil {
		centerNodes = append(centerNodes, component.Box(component.Props{Key: "chat-prompt-deck", Width: style.Full, Padding: bannerPad, FlexShrink: style.Off}, p.PromptDeck))
	}
	if lost := p.Session.Lost; lost != nil && len(lost.GetAdmissions()) > 0 {
		centerNodes = append(centerNodes, component.Box(component.Props{Key: "chat-lost", Width: style.Full, Padding: bannerPad, FlexShrink: style.Off},
			renderLostBanner(t, lost, p),
		))
	}
	if p.Session.ReadOnly() {
		centerNodes = append(centerNodes, component.Box(component.Props{Key: "chat-readonly", Width: style.Full, Padding: bannerPad, FlexShrink: style.Off},
			renderReadOnlyBanner(t, p.Session, p.OnCloneSession),
		))
	}

	// Zero-gap dock binding queued messages directly above the full-width edge-to-edge Composer.
	centerNodes = append(centerNodes, component.Box(component.Props{
		Key:        "chat-dock",
		Width:      style.Full,
		FlexShrink: style.Off,
	}, composerDock(composerDockProps{
		View:    p,
		Compact: !wide,
		PadX:    padX,
	})))

	center := component.Col(component.Props{
		Key:       "chat-center-body",
		Width:     style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Gap:       1,
	}, centerNodes...)

	canCreate := p.Shell.Connected && HasModel(p.Shell, p.Session)
	var wideSidebar, compactDrawer element.Node
	if p.SessionsOpen {
		sbProps := sessionsSidebarProps{
			Sessions:         p.Shell.Sessions,
			SessionsMore:     p.Shell.SessionsMore,
			ActiveID:         p.Session.SessionID,
			InDrawer:         !wide,
			PadLeft:          padX,
			Connected:        p.Shell.Connected,
			CanCreate:        canCreate,
			OnToggleSess:     p.OnToggleSess,
			OnOpenSession:    p.OnOpenSession,
			OnNewSession:     p.OnNewSession,
			OnNewInFolder:    p.OnNewInFolder,
			OnImportSessions: p.OnImportSessions,
			OnArchiveOld:     p.OnArchiveOld,
			OnLoadMore:       p.OnLoadMoreSess,
			OnSessionAction:  p.OnSessionAction,
			OnSearchSessions: p.OnSearchSessions,
			OnRoute:          p.OnRoute,
		}
		sidebar := sessionsSidebar(sbProps)
		if wide {
			wideSidebar = sidebar
		} else {
			compactDrawer = component.Dialog(component.DialogProps{
				Props: component.Props{
					ID:        "chat-sessions-drawer",
					Material:  style.Panel,
					Elevation: 1,
					Border:    style.Border{Frame: style.FrameNone},
					Width:     style.Cells(36),
					Height:    style.Full,
				},
				Open: state.Bind(true, func(open bool) {
					if !open && p.OnToggleSess != nil {
						p.OnToggleSess()
					}
				}),
				Side:    style.Left,
				NoClose: true,
				Parts: component.Parts{
					Header: component.Row(component.Props{
						Width:          style.Full,
						JustifyContent: style.SpaceBetween,
						AlignItems:     style.Center,
						Gap:            2,
						FlexShrink:     style.Off,
					},
						component.Text("Sessions", style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
						component.Box(component.Props{
							ID:         "chat-sessions-drawer-close",
							Label:      "Close sessions",
							Tooltip:    "Hide sessions",
							Shortcut:   sessHint,
							Role:       "button",
							TabIndex:   -1,
							FlexShrink: style.Off,
							MouseShape: style.MouseShapePointer,
							FG:         t.FGSecondary,
							When: style.When{
								style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
								style.Pressed: {Ink: style.Ink{FG: t.Primary}},
							},
							OnClick: func(*event.MouseEvent) {
								if p.OnToggleSess != nil {
									p.OnToggleSess()
								}
							},
						}, component.Text("×", style.Style{TextWrap: style.WrapNone})),
					),
				},
			}, sidebar)
		}
	}

	var wideModels, compactModelsDrawer element.Node
	if p.ModelsOpen {
		mp := modelsSidebarProps{
			Groups:          p.ModelGroups,
			Loading:         p.ModelsLoading,
			Err:             p.ModelsErr,
			ActiveProvider:  p.Session.Provider,
			ActiveModel:     p.Session.Model,
			PrimaryProvider: p.Shell.PrimaryProvider,
			PrimaryModel:    p.Shell.PrimaryModel,
			InDrawer:        !wide,
			PadRight:        padX,
			Connected:       p.Shell.Connected,
			ReadOnly:        p.Session.ReadOnly(),
			OnSelectModel:   p.OnSelectModel,
			OnRefresh:       p.OnRefreshModels,
			OnRoute:         p.OnRoute,
		}
		mbar := modelsSidebar(mp)
		if wide {
			wideModels = mbar
		} else {
			compactModelsDrawer = component.Dialog(component.DialogProps{
				Props: component.Props{
					ID:        "chat-models-drawer",
					Material:  style.Panel,
					Elevation: 1,
					Border:    style.Border{Frame: style.FrameNone},
					Width:     style.Cells(36),
					Height:    style.Full,
				},
				Open: state.Bind(true, func(open bool) {
					if !open && p.OnToggleModels != nil {
						p.OnToggleModels()
					}
				}),
				Side:    style.Right,
				NoClose: true,
				Parts: component.Parts{
					Header: component.Row(component.Props{
						Width:          style.Full,
						JustifyContent: style.SpaceBetween,
						AlignItems:     style.Center,
						Gap:            2,
						FlexShrink:     style.Off,
					},
						component.Text("Models", style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate}),
						component.Box(component.Props{
							ID:         "chat-models-drawer-close",
							Label:      "Close models",
							Tooltip:    "Hide models",
							Shortcut:   modelsHint,
							Role:       "button",
							TabIndex:   -1,
							FlexShrink: style.Off,
							MouseShape: style.MouseShapePointer,
							FG:         t.FGSecondary,
							When: style.When{
								style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
								style.Pressed: {Ink: style.Ink{FG: t.Primary}},
							},
							OnClick: func(*event.MouseEvent) {
								if p.OnToggleModels != nil {
									p.OnToggleModels()
								}
							},
						}, component.Text("×", style.Style{TextWrap: style.WrapNone})),
					),
				},
			}, mbar)
		}
	}

	// Route Chat through ResponsiveDualWorkbenchFlushCollapsible with adaptive sidebar widths
	// so opening both Sessions and Models on 104–120 col terminals never crushes the center transcript.
	sideW := min(34, max(24, vp.W/4))
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Gap:       0,
	},
		kit.ResponsiveDualWorkbenchFlushCollapsible("chat-sessions-split", "chat-models-split", vp, sideW, sideW, wideSidebar, center, wideModels, p.OnToggleSess, p.OnToggleModels),
		compactDrawer,
		compactModelsDrawer,
	)
})

type composerDockProps struct {
	View    ViewProps
	Compact bool
	PadX    int
}

var composerDock = component.New(func(c *state.Ctx, dp composerDockProps) element.Node {
	t := state.Use(c, app.Theme)
	dockRef := state.UseRef[*element.Host](c, nil)
	p := dp.View
	var stripItems []stripItem
	if p.Session.Transcript != nil {
		stripItems = append(stripItems, queueStripItems(t, p.Session.Transcript.Queue(), p)...)
		stripItems = append(stripItems, attachmentStripItems(t, p.Session.Transcript.Attached().GetStaged(), p)...)
	}
	var topStrip element.Node
	if rows := renderStripRows(t, stripItems); len(rows) > 0 {
		topStrip = component.Col(component.Props{
			Key:        "chat-dock-strip",
			Width:      style.Full,
			Padding:    style.Edges{Left: style.Cells(dp.PadX), Right: style.Cells(dp.PadX)},
			Gap:        0,
			FlexShrink: style.Off,
		}, rows...)
	}
	return component.Col(component.Props{
		ID:         "chat-composer-dock",
		Ref:        dockRef,
		Width:      style.Full,
		Gap:        0,
		FlexShrink: style.Off,
	},
		topStrip,
		Composer(t, ComposerProps{
			Value:                 p.Composer,
			Shell:                 p.Shell,
			Session:               p.Session,
			Voice:                 p.Voice,
			Phase:                 p.Phase,
			Compact:               dp.Compact,
			DockRef:               dockRef,
			SessionsOpen:          p.SessionsOpen,
			OnToggleSess:          p.OnToggleSess,
			ModelsOpen:            p.ModelsOpen,
			OnToggleModels:        p.OnToggleModels,
			OnOpenFiles:           p.OnOpenFiles,
			OnSubmit:              p.OnSubmit,
			OnStop:                p.OnStop,
			OnOpenContext:         p.OnOpenContext,
			OnOpenSessionSettings: p.OnOpenSessCfg,
			OnRoute:               p.OnRoute,
			Compose:               p.Compose,
		}),
	)
})

func renderSetupBanner(t style.Theme, p ViewProps) element.Node {
	return kit.TintPanel(t, style.Primary, 2, 0,
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexWrap: style.On},
			component.Text("Finish first-run setup to configure a provider and default model.", style.Style{FG: t.FGHighlight, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(24), TextWrap: style.WrapWord}),
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.PrimaryBtn("chat-setup-start", "Start setup", style.Primary, func() {
					if p.OnRoute != nil {
						p.OnRoute(nav.SettingsRoute(nav.SettingsGeneral, "setup", "setup", ""))
					}
				}),
				kit.SecondaryBtn("chat-setup-dismiss", "Dismiss", style.Neutral, p.OnDismissSetup),
			),
		),
	)
}

func renderLostBanner(t style.Theme, lost *sessionsv1.LostResponse, p ViewProps) element.Node {
	n := len(lost.GetAdmissions())
	msg := fmt.Sprintf("Interrupted turn (%s)", kit.Plural(n, "unfinished message", "unfinished messages"))
	return kit.TintPanel(t, style.Warning, 2, 0,
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexWrap: style.On},
			component.Text("▲ "+msg, style.Style{FG: t.FGHighlight, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(24), TextWrap: style.WrapWord}),
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.PrimaryBtn("chat-lost-continue", "Continue", style.Primary, p.OnContinueLost),
				kit.SecondaryBtn("chat-lost-discard", "Discard", style.Danger, p.OnDiscardLost),
			),
		),
	)
}

func renderReadOnlyBanner(t style.Theme, s rt.SessionSnapshot, onClone func()) element.Node {
	title := "Read-only session"
	detail := "Owned by another window — clone to continue here."
	switch s.WriteBar {
	case sessionsv1.WriteBar_WRITE_BAR_HELD:
		title = "Held by another window"
		detail = "Watching live — clone to reply here."
	case sessionsv1.WriteBar_WRITE_BAR_CLAIMED:
		title = "Reserved briefly"
		if !s.ClaimedUntil.IsZero() {
			if rem := time.Until(s.ClaimedUntil); rem > 0 {
				detail = fmt.Sprintf("Previous window disconnected (%s left) — clone to take over.", kit.FormatDurationShort(rem))
			} else {
				detail = "Reservation expired — ready shortly or clone now."
			}
		} else {
			detail = "Previous window disconnected — clone to reply now."
		}
	case sessionsv1.WriteBar_WRITE_BAR_SERVER:
		title = "Server-managed session"
		detail = "Owned by a schedule, board, or chat app — clone to edit."
	case sessionsv1.WriteBar_WRITE_BAR_PROCESS:
		title = "Held by another process"
		detail = "Active in another process — clone to reply here."
	}
	return kit.TintPanel(t, style.Warning, 2, 0,
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexWrap: style.On},
			component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(24), Gap: 0},
				component.Text(title, style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapWord}),
				component.Text(detail, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			),
			kit.PrimaryBtn("chat-held-clone", "Clone session", style.Primary, onClone),
		),
	)
}

func renderSessionContextBar(t style.Theme, vp style.Size, p ViewProps) element.Node {
	var left, right []element.Node
	if p.BackRoute != nil && p.OnRoute != nil {
		br := *p.BackRoute
		backLbl := "← " + br.Title()
		if lf := br.EffectiveLeaf(); lf != "" && !strings.EqualFold(lf, br.Title()) {
			backLbl = "← " + nav.LeafTitle(br.EffectiveView(), br.Category, lf)
		}
		left = append(left, component.Box(component.Props{
			ID:         "chat-back-work",
			Label:      backLbl,
			Tooltip:    "Return to " + br.Title(),
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.Primary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) { p.OnRoute(br) },
		}, component.Text(backLbl, style.Style{Attrs: style.Bold, TextWrap: style.WrapNone})))
		left = append(left, component.Text("·", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}))
	}
	sessTitle := strings.TrimSpace(p.Session.Title)
	if sessTitle == "" {
		sessTitle = "Session"
	}
	if p.OnOpenDetails != nil {
		left = append(left, component.Box(component.Props{
			ID:         "chat-session-title",
			Label:      sessTitle,
			Tooltip:    "Inspect session details and history",
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.On,
			MinWidth:   style.Zero,
			MouseShape: style.MouseShapePointer,
			FG:         t.FGHighlight,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.Primary, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) { p.OnOpenDetails() },
		}, component.Text(sessTitle, style.Style{Attrs: style.Bold, TextWrap: style.WrapTruncate})))
	} else {
		left = append(left, component.Text(sessTitle, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate}))
	}

	if p.OnOpenUndo != nil {
		right = append(right, component.Box(component.Props{
			ID:         "chat-file-undo",
			Label:      "File undo",
			Tooltip:    "Inspect file diffs and revert agent edits",
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.FGSecondary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) { p.OnOpenUndo() },
		}, component.Text("File undo", style.Style{TextWrap: style.WrapNone})))
		if p.WorkspaceDir != "" && p.OnRoute != nil && vp.W >= 80 {
			right = append(right, component.Text("·", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}))
		}
	}
	if p.WorkspaceDir != "" && p.OnRoute != nil && vp.W >= 80 {
		dirBase := filepath.Base(p.WorkspaceDir)
		right = append(right, component.Box(component.Props{
			ID:         "chat-work-project",
			Label:      dirBase,
			Tooltip:    p.WorkspaceDir + " · Open Projects",
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.FGSecondary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) {
				p.OnRoute(nav.CanvasRoute(nav.ViewWork, "projects", "", "projects", ""))
			},
		}, component.Text(dirBase, style.Style{TextWrap: style.WrapNone})))
		right = append(right, component.Text("·", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off}))
		right = append(right, component.Box(component.Props{
			ID:         "chat-work-boards",
			Label:      "Boards",
			Tooltip:    "Open Kanban boards and tasks",
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.Primary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) {
				p.OnRoute(nav.CanvasRoute(nav.ViewWork, "boards", "kanban", "kanban", ""))
			},
		}, component.Text("Boards →", style.Style{TextWrap: style.WrapNone})))
	}
	if len(left) == 0 && len(right) == 0 {
		return nil
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            2,
			FlexShrink:     style.Off,
		},
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, left...),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, right...),
		),
		kit.Hairline(t, 0),
	)
}

func renderWelcome(t style.Theme, vp style.Size, p ViewProps, paletteHint string) element.Node {
	grad := theme.BrandGradient(t)
	red := theme.Crimson(t)
	simPhase := float64(p.Phase) * 0.036

	ver := strings.TrimSpace(p.Shell.Version)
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
			kit.TextOrNil(ver, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		),
		component.Canvas(component.CanvasProps{
			Props:  component.Props{Label: "Icebath water simulation", Width: style.Full, Height: style.Cells(canvasH), FlexShrink: style.Off},
			Deps:   state.On(p.Phase, t.Scheme),
			Cells:  func(b *graphics.Buffer) { theme.DrawIceBathBraille(b, t, simPhase) },
			Pixels: func(fb *graphics.Framebuffer) { theme.DrawIceBathPixels(fb, t, simPhase) },
		}),
	)

	var wsBridge element.Node
	if p.WorkspaceDir != "" {
		dirBase := filepath.Base(p.WorkspaceDir)
		if p.OnRoute != nil {
			wsBridge = component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
				component.Box(component.Props{
					ID:         "welcome-project-link",
					Label:      dirBase,
					Tooltip:    p.WorkspaceDir + " · Open Projects",
					Role:       "button",
					Focusable:  false,
					FlexShrink: style.Off,
					MouseShape: style.MouseShapePointer,
					FG:         t.FGSecondary,
					When: style.When{
						style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
					},
					OnClick: func(*event.MouseEvent) {
						p.OnRoute(nav.CanvasRoute(nav.ViewWork, "projects", "", "projects", ""))
					},
				}, component.Text("workspace: "+dirBase, style.Style{TextWrap: style.WrapNone})),
				component.Box(component.Props{
					ID:         "welcome-boards-link",
					Label:      "Boards",
					Tooltip:    "Open Kanban boards and swarms",
					Role:       "button",
					Focusable:  false,
					FlexShrink: style.Off,
					MouseShape: style.MouseShapePointer,
					FG:         t.Primary,
					When: style.When{
						style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
					},
					OnClick: func(*event.MouseEvent) {
						p.OnRoute(nav.CanvasRoute(nav.ViewWork, "boards", "kanban", "kanban", ""))
					},
				}, component.Text("Boards →", style.Style{TextWrap: style.WrapNone})),
			)
		} else {
			wsBridge = component.Text("workspace: "+dirBase, style.Style{FG: t.FGSecondary, TextWrap: style.WrapTruncate, FlexShrink: style.Off})
		}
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
		emptyHint := "No sessions yet — type a message below to begin."
		if p.Shell.Connected && !HasModel(p.Shell, p.Session) {
			emptyHint = "No sessions yet — configure a model to begin."
		}
		sessionRows = append(sessionRows, component.Text(emptyHint, style.Style{FG: t.FGSecondary}))
	}

	recent := component.Col(component.Props{Width: style.Full, Gap: 1},
		component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2},
			component.Text("Recent sessions", style.Style{FG: t.FGSecondary, Attrs: style.Bold, FlexShrink: style.Off}),
			wsBridge,
		),
		component.Col(component.Props{Width: style.Full, Gap: 0}, sessionRows...),
	)

	var welcomeNodes []element.Node
	welcomeNodes = append(welcomeNodes, hero)
	// Calm 1-row quick-jump strip (TUI_SPEC.md Section 4): Work, Automations, Activity, Settings, Palette.
	if p.OnRoute != nil || p.OnOpenPalette != nil {
		jumpBtn := func(id, label string, primary bool, run func()) element.Node {
			fg := t.FGSecondary
			if primary {
				fg = t.Primary
			}
			return component.Box(component.Props{
				ID:         id,
				Label:      label,
				Role:       "button",
				Focusable:  false,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         fg,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
				},
				OnClick: func(*event.MouseEvent) {
					if run != nil {
						run()
					}
				},
			}, component.Text(label, style.Style{TextWrap: style.WrapNone}))
		}
		sep := func() element.Node {
			return component.Text("·", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off})
		}
		var leftJumps []element.Node
		if p.OnRoute != nil {
			leftJumps = append(leftJumps,
				jumpBtn("welcome-jump-work", "Work", false, func() { p.OnRoute(nav.CanvasRoute(nav.ViewWork, "boards", "kanban", "kanban", "")) }),
				sep(),
				jumpBtn("welcome-jump-automations", "Automations", false, func() { p.OnRoute(nav.CanvasRoute(nav.ViewAutomations, "schedules", "", "cron", "")) }),
				sep(),
				jumpBtn("welcome-jump-activity", "Activity", false, func() { p.OnRoute(nav.CanvasRoute(nav.ViewActivity, "overview", "", "runs", "")) }),
				sep(),
				jumpBtn("welcome-jump-settings", "Settings", false, func() { p.OnRoute(nav.SettingsRoute(nav.SettingsGeneral, "preferences", "", "")) }),
			)
		}
		var rightJump element.Node
		if p.OnOpenPalette != nil {
			lbl := "⌕ Jump"
			if paletteHint != "" {
				lbl = "⌕ Jump · " + paletteHint
			}
			rightJump = jumpBtn("welcome-jump-palette", lbl, true, p.OnOpenPalette)
		}
		welcomeNodes = append(welcomeNodes, component.Row(component.Props{
			ID:             "welcome-quick-jump",
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            2,
			FlexWrap:       style.On,
			FlexShrink:     style.Off,
		},
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexWrap: style.On, FlexShrink: style.Off}, leftJumps...),
			rightJump,
		))
	}
	if errTxt := strings.TrimSpace(p.Session.ErrorText); errTxt != "" {
		welcomeNodes = append(welcomeNodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errTxt, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	welcomeNodes = append(welcomeNodes, recent)

	return component.ScrollView(component.ScrollViewProps{
		Props: kit.FlexFill,
	},
		component.Col(component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Bottom: 1},
			Gap:        1,
			FlexShrink: style.Off,
		}, welcomeNodes...),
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
	meta := kit.Plural64(s.GetMessages(), "message", "messages")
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
			component.Text(title, style.Style{FG: fg, Attrs: style.Bold, TextWrap: style.WrapTruncate, FlexShrink: style.On}),
			component.Text("· "+meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		),
		component.Text(when, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
	))
}

type sessionsSidebarProps struct {
	Sessions         []*sessionsv1.Session
	SessionsMore     bool
	ActiveID         string
	InDrawer         bool
	PadLeft          int
	Connected        bool
	CanCreate        bool
	OnToggleSess     func()
	OnOpenSession    func(id string)
	OnNewSession     func()
	OnNewInFolder    func()
	OnImportSessions func()
	OnArchiveOld     func()
	OnLoadMore       func()
	OnSessionAction  func(sess *sessionsv1.Session, action SessionAction)
	OnSearchSessions func(ctx context.Context, query string) ([]SessionSearchHit, error)
	OnRoute          func(nav.Route)
}

type sessionEntry struct {
	Session *sessionsv1.Session
	Snippet string
}

var sessionsSidebar = component.New(func(c *state.Ctx, p sessionsSidebarProps) element.Node {
	t := state.Use(c, app.Theme)
	openMenuID, setOpenMenuID := state.UseState(c, "")
	toolsOpen, setToolsOpen := state.UseState(c, false)
	showArchived, setShowArchived := state.UseState(c, false)
	filterQuery, setFilterQuery := state.UseState(c, "")
	remoteHits, setRemoteHits := state.UseState[[]SessionSearchHit](c, nil)
	searching, setSearching := state.UseState(c, false)
	searchErr, setSearchErr := state.UseState(c, "")
	reqSeq := state.UseRef[uint64](c, 0)

	qTrim := strings.TrimSpace(filterQuery)

	// Debounced server-side search across BOTH session titles and full-text transcript contents.
	state.UseEffect(c, func() state.Cleanup {
		if len(qTrim) < 2 || p.OnSearchSessions == nil {
			reqSeq.Current++
			setRemoteHits(nil)
			setSearching(false)
			setSearchErr("")
			return nil
		}
		reqSeq.Current++
		seq := reqSeq.Current
		ctx, cancel := context.WithCancel(context.Background())
		setSearching(true)
		setSearchErr("")
		timer := time.AfterFunc(180*time.Millisecond, func() {
			hits, err := p.OnSearchSessions(ctx, qTrim)
			if ctx.Err() != nil || reqSeq.Current != seq {
				return
			}
			setSearching(false)
			if err != nil {
				setSearchErr(rt.DescribeError(err).Message)
				return
			}
			setSearchErr("")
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
	var archivedEntries []sessionEntry
	if qTrim == "" {
		// Default browse view: active sessions first; archived rows rendered BELOW the disclosure toggle.
		for _, s := range p.Sessions {
			if s == nil {
				continue
			}
			if s.GetArchived() {
				archivedEntries = append(archivedEntries, sessionEntry{Session: s})
				continue
			}
			entries = append(entries, sessionEntry{Session: s})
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
		depth := int(sess.GetDepth())
		if depth <= 0 && sess.GetParentId() != "" {
			depth = 1
		}
		prefix := ""
		if depth > 0 {
			prefix = strings.Repeat("  ", min(depth, 4)) + "├─ "
		} else if sess.GetPinned() {
			prefix = "★ "
		}
		isActive := sid == p.ActiveID

		var dotColor style.Color
		hasDot := false
		if live := sess.GetLive(); live != nil {
			switch {
			case live.GetWaiting():
				dotColor = t.Warning
				hasDot = true
			case live.GetBusy():
				dotColor = t.Success
				hasDot = true
			case live.GetFailed():
				dotColor = t.Danger
				hasDot = true
			}
		}
		if !hasDot && sess.GetUnread() && !isActive {
			dotColor = t.Primary
			hasDot = true
		}

		pinLabel := "Pin"
		if sess.GetPinned() {
			pinLabel = "Unpin"
		}
		archLabel := "Archive"
		if sess.GetArchived() {
			archLabel = "Unarchive"
		}
		runAction := func(act SessionAction) func() {
			return func() {
				if p.OnSessionAction != nil {
					p.OnSessionAction(sess, act)
				}
			}
		}

		opts := []kit.ActionMenuItem{
			{ID: "pin", Label: pinLabel, Run: runAction(SessionActionPin)},
			{ID: "rename", Label: "Rename", Run: runAction(SessionActionRename)},
			{ID: "details", Label: "Session details", Run: runAction(SessionActionDetails)},
			{ID: "clone", Label: "Clone session", DividerBefore: true, Run: runAction(SessionActionClone)},
			{ID: "copy", Label: "Copy transcript", Run: runAction(SessionActionCopy)},
			{ID: "export", Label: "Export to file", Run: runAction(SessionActionExport)},
			{ID: "upload", Label: "Upload", Run: runAction(SessionActionUpload)},
			{ID: "archive", Label: archLabel, DividerBefore: true, Run: runAction(SessionActionArchive)},
		}
		if sess.GetLive() != nil || isActive {
			opts = append(opts,
				kit.ActionMenuItem{ID: "leave", Label: "Leave session", Run: runAction(SessionActionLeave)},
				kit.ActionMenuItem{ID: "shut", Label: "Stop running", Run: runAction(SessionActionShut)},
				kit.ActionMenuItem{ID: "end", Label: "End session", Run: runAction(SessionActionEnd)},
			)
		}
		opts = append(opts, kit.ActionMenuItem{ID: "delete", Label: "Delete", DividerBefore: true, Danger: true, Run: runAction(SessionActionDelete)})

		menuList := kit.ActionMenu(kit.ActionMenuProps{
			ID:      "sess-menu-list-" + sid,
			Label:   title + " actions",
			Items:   opts,
			OnClose: func() { setOpenMenuID("") },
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
		} else if sess.GetUnread() {
			navFG = t.FGHighlight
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

		var titleSpans []text.Span
		if prefix != "" {
			titleSpans = append(titleSpans, text.Span{Text: prefix, Ink: style.Ink{FG: t.FGSecondary}})
		}
		if hasDot {
			titleSpans = append(titleSpans, text.Span{Text: "● ", Ink: style.Ink{FG: dotColor}})
		}
		titleInk := style.Ink{}
		if sess.GetUnread() && !isActive {
			titleInk.Attrs = style.Bold
		}
		titleSpans = append(titleSpans, text.Span{Text: title, Ink: titleInk})

		labelColNodes := []element.Node{
			component.RichText(component.Props{TextWrap: style.WrapTruncate}, titleSpans...),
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
			Key:        sid,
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
					ID:        "side-sess-pop-" + sid,
					Label:     title + " menu",
					Material:  style.Panel,
					Elevation: 2,
					Border:    style.Border{Frame: style.FrameNone},
					Padding:   style.All(0),
					Width:     style.Cells(24),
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

	sideElev := style.Elevation(0)
	if p.InDrawer {
		sideElev = 1
	}
	sideHair := func() element.Node {
		return component.Box(component.Props{Width: style.Full, Padding: style.Edges{Right: 1}, FlexShrink: style.Off},
			kit.Hairline(t, sideElev),
		)
	}

	var rows []element.Node
	if searchErr != "" {
		rows = append(rows, component.Text("Search failed: "+searchErr, style.Style{FG: t.Danger, Padding: style.XY(1, 0), TextWrap: style.WrapWord}))
	}
	for i, ent := range entries {
		if i > 0 {
			rows = append(rows, sideHair())
		}
		rows = append(rows, buildRow(ent))
	}
	if len(entries) == 0 && searchErr == "" {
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
	if qTrim == "" && p.SessionsMore && p.OnLoadMore != nil {
		if len(rows) > 0 {
			rows = append(rows, sideHair())
		}
		rows = append(rows, component.Box(component.Props{
			ID:         "side-load-more",
			Role:       "button",
			Focusable:  true,
			Padding:    style.Edges{Left: 1, Top: 1, Bottom: 1},
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			OnClick:    func(*event.MouseEvent) { p.OnLoadMore() },
			OnKeyDown: func(ev *event.KeyEvent) {
				if ev.Key == event.KeyEnter || ev.Key == event.KeySpace || ev.Rune == ' ' {
					ev.PreventDefault()
					ev.StopPropagation()
					p.OnLoadMore()
				}
			},
		}, component.Text("Load more sessions", style.Style{FG: t.Primary})))
	}
	// Quiet inline disclosure inside scroll list ONLY when archived sessions actually exist; archived rows appear BELOW toggle.
	if qTrim == "" && archivedCount > 0 {
		if len(rows) > 0 {
			rows = append(rows, sideHair())
		}
		chev := "▸"
		if showArchived {
			chev = "▾"
		}
		rows = append(rows, component.Box(component.Props{
			ID:         "side-toggle-archived",
			Padding:    style.Edges{Left: 1, Top: 1, Bottom: 1},
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			OnClick:    func(*event.MouseEvent) { setShowArchived(!showArchived) },
		}, component.Text(fmt.Sprintf("%s Archived (%d)", chev, archivedCount), style.Style{FG: t.FGDisabled})))
		if showArchived {
			for i, ent := range archivedEntries {
				if i > 0 {
					rows = append(rows, sideHair())
				}
				rows = append(rows, buildRow(ent))
			}
		}
	}

	// Recessed 3-row filter input directly under Sessions header — intercepts Esc so clearing filter never kills a running reply.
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
					OnKeyDown: func(ev *event.KeyEvent) {
						if ev.Key == event.KeyEscape {
							if filterQuery != "" {
								setFilterQuery("")
							}
							ev.PreventDefault()
							ev.StopPropagation()
						}
					},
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

	var toolOpts []kit.ActionMenuItem
	if p.OnNewInFolder != nil {
		noModelTip := ""
		if !p.CanCreate {
			noModelTip = "Configure a model first"
		}
		toolOpts = append(toolOpts, kit.ActionMenuItem{
			ID:       "new-folder",
			Label:    "New in folder / worktree",
			Tooltip:  noModelTip,
			Disabled: !p.CanCreate,
			Run:      p.OnNewInFolder,
		})
	}
	if p.OnImportSessions != nil {
		toolOpts = append(toolOpts, kit.ActionMenuItem{
			ID:       "import",
			Label:    "Import sessions",
			Disabled: !p.Connected,
			Run:      p.OnImportSessions,
		})
	}
	if p.OnArchiveOld != nil {
		archDisabled := !p.Connected || len(p.Sessions) == 0
		archTip := ""
		if p.Connected && len(p.Sessions) == 0 {
			archTip = "No sessions to archive"
		}
		toolOpts = append(toolOpts, kit.ActionMenuItem{
			ID:       "archive-old",
			Label:    "Archive old sessions",
			Tooltip:  archTip,
			Disabled: archDisabled,
			Run:      p.OnArchiveOld,
		})
	}
	var toolsPop element.Node
	if len(toolOpts) > 0 {
		toolsTrigger := component.Box(component.Props{
			ID:         "side-tools-btn",
			Label:      "More session options",
			Tooltip:    "More session options",
			Role:       "button",
			TabIndex:   -1,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.FGSecondary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}},
			},
		}, component.Text("⋮", style.Style{TextWrap: style.WrapNone}))
		toolsPop = component.Popover(component.PopoverProps{
			Props: component.Props{
				ID:        "side-tools-pop",
				Label:     "Session options",
				Material:  style.Panel,
				Elevation: 2,
				Border:    style.Border{Frame: style.FrameNone},
				Padding:   style.All(0),
				Width:     style.Cells(30),
			},
			Side: style.Bottom | style.Right,
			Open: state.Bind(toolsOpen, setToolsOpen),
			Content: kit.ActionMenu(kit.ActionMenuProps{
				ID:      "side-tools-list",
				Label:   "Session options",
				Items:   toolOpts,
				OnClose: func() { setToolsOpen(false) },
			}),
		}, toolsTrigger)
	}

	var headLeft element.Node
	if !p.InDrawer {
		headLeft = component.Text("Sessions", style.Style{FG: t.FGHighlight, Attrs: style.Bold, FlexShrink: style.Off})
	}
	var newBtn element.Node
	if p.CanCreate {
		newBtn = component.Box(component.Props{
			ID:         "side-new",
			Label:      "+ New",
			Tooltip:    "New conversation",
			Shortcut:   keys.Hint(c, keys.CmdNewChat),
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			OnClick: func(*event.MouseEvent) {
				if p.OnNewSession != nil {
					p.OnNewSession()
				}
			},
		}, component.Text("+ New", style.Style{FG: t.Primary, TextWrap: style.WrapNone}))
	} else {
		newBtn = component.Box(component.Props{
			ID:         "side-new",
			Label:      "+ New",
			Tooltip:    "Configure a model first",
			Role:       "button",
			Disabled:   true,
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapeNotAllowed,
		}, component.Text("+ New", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone}))
	}
	headRow := component.Row(component.Props{
		Width:          style.Full,
		JustifyContent: style.SpaceBetween,
		AlignItems:     style.Center,
		Gap:            1,
		Padding:        style.Edges{Left: 1, Right: 2},
		FlexShrink:     style.Off,
	},
		headLeft,
		component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
			newBtn,
			toolsPop,
		),
	)

	sidePad := style.Edges{Top: 1, Left: style.Cells(p.PadLeft), Right: 1}
	if p.InDrawer {
		sidePad = style.Edges{}
	}
	var subViewFooter element.Node
	if p.OnRoute != nil {
		subLink := func(id, label, leaf, target string) element.Node {
			return component.Box(component.Props{
				ID:         id,
				Label:      label,
				Role:       "button",
				Focusable:  false,
				FlexShrink: style.Off,
				MouseShape: style.MouseShapePointer,
				FG:         t.FGSecondary,
				When: style.When{
					style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
				},
				OnClick: func(*event.MouseEvent) {
					p.OnRoute(nav.CanvasRoute(nav.ViewConversations, leaf, "", target, ""))
				},
			}, component.Text(label, style.Style{TextWrap: style.WrapNone}))
		}
		dotSep := func() element.Node {
			return component.Text("·", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone, FlexShrink: style.Off})
		}
		subViewFooter = component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			sideHair(),
			component.Row(component.Props{
				ID:         "side-conv-subviews",
				Width:      style.Full,
				Gap:        1,
				Padding:    style.Edges{Left: 1, Right: 1, Top: 1, Bottom: 1},
				AlignItems: style.Center,
				FlexShrink: style.Off,
			},
				subLink("side-sub-rooms", "Rooms", "rooms", "rooms"),
				dotSep(),
				subLink("side-sub-bots", "Bots", "bots", "bots"),
				dotSep(),
				subLink("side-sub-meetings", "Meetings", "meetings", "meet"),
			),
		)
	}

	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
		Padding:   sidePad,
		Gap:       0,
	},
		headRow,
		sideHair(),
		filterBox,
		sideHair(),
		component.ScrollView(component.ScrollViewProps{Props: kit.FlexFill},
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...),
		),
		subViewFooter,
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
