package views

import (
	"cmp"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// RouterProps passes shared navigation, return-stack, sign-in, widget, session, and toast handlers into any active Live Canvas.
type RouterProps struct {
	Runtime       *rt.Runtime
	Viewport      style.Size
	Route         nav.Route
	ReturnLabel   string
	OnReturn      func()
	RefreshRev    int
	OnNavigate    func(nav.Route)
	OnReplace     func(nav.Route)
	OnSignIn      func(engines.SignInRequest)
	OnOpenWidget  func(w *extensionsv1.Widget, arg string)
	OnOpenSession func(id string)
	OnNotice      func(string)
}

// Render dispatches any non-primary-Chat Live Canvas Route across Conversations, Work, Automations, and Activity.
// Settings routes are rendered directly by internal/tui/settings.View.
func Render(p RouterProps) element.Node {
	switch p.Route.EffectiveView() {
	case nav.ViewConversations:
		return conversationsCanvas(p)
	case nav.ViewWork:
		return workCanvas(p)
	case nav.ViewAutomations:
		return automationsCanvas(p)
	case nav.ViewActivity:
		return activityCanvas(p)
	default:
		return activityCanvas(p)
	}
}

type canvasSubBarProps struct {
	ID             string
	Tabs           []kit.SegmentOption
	Active         string
	OnSelect       func(string)
	ReturnLabel    string
	OnReturn       func()
	ConfigureLabel string
	OnConfigure    func()
}

// canvasSubBar renders the 1-row 1-word sub-view switcher + optional <- Return + borderless Configure -> link
// for Work, Automations, Activity, and non-Chat Conversations (TUI_SPEC.md Section 4).
func canvasSubBar(t style.Theme, sp canvasSubBarProps) element.Node {
	var left element.Node
	if sp.ReturnLabel != "" && sp.OnReturn != nil {
		left = component.Box(component.Props{
			ID:         sp.ID + "-return",
			Label:      "Return to " + sp.ReturnLabel,
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.Primary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) { sp.OnReturn() },
		}, component.Text("← "+sp.ReturnLabel, style.Style{TextWrap: style.WrapNone}))
	}
	var right element.Node
	if sp.ConfigureLabel != "" && sp.OnConfigure != nil {
		right = component.Box(component.Props{
			ID:         sp.ID + "-configure",
			Label:      sp.ConfigureLabel,
			Role:       "button",
			Focusable:  false,
			FlexShrink: style.Off,
			MouseShape: style.MouseShapePointer,
			FG:         t.Primary,
			When: style.When{
				style.Hovered: {Ink: style.Ink{FG: t.FGHighlight, Underline: style.UnderlineSingle}},
			},
			OnClick: func(*event.MouseEvent) { sp.OnConfigure() },
		}, component.Text(sp.ConfigureLabel+" →", style.Style{TextWrap: style.WrapNone}))
	}
	bar := kit.SegmentedBar(sp.ID, sp.Tabs, sp.Active, sp.OnSelect)
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			Gap:            2,
			Padding:        style.Edges{Left: 2, Right: 2, Top: 1, Bottom: 1},
			FlexWrap:       style.On,
			FlexShrink:     style.Off,
		},
			component.Row(component.Props{Gap: 2, AlignItems: style.Center, FlexWrap: style.On, FlexShrink: style.Off}, left, bar),
			right,
		),
		kit.Hairline(t, 0),
	)
}

func pickReplace(p RouterProps) func(nav.Route) {
	if p.OnReplace != nil {
		return p.OnReplace
	}
	return p.OnNavigate
}

var conversationsCanvas = component.New(func(c *state.Ctx, p RouterProps) element.Node {
	t := state.Use(c, app.Theme)
	leaf := p.Route.EffectiveLeaf()
	tabs := []kit.SegmentOption{
		{ID: "conv-tab-chat", Label: "Chat", Value: "chat"},
		{ID: "conv-tab-rooms", Label: "Rooms", Value: "rooms"},
		{ID: "conv-tab-bots", Label: "Bots", Value: "bots"},
		{ID: "conv-tab-meetings", Label: "Meetings", Value: "meetings"},
	}
	replace := pickReplace(p)
	onSelect := func(val string) {
		if replace != nil {
			replace(nav.CanvasRoute(nav.ViewConversations, val, "", val, ""))
		}
	}

	cfgLabel := "Configure channels"
	cfgDest := nav.SettingsRoute(nav.SettingsIntegrations, "channels", "chatapps", "")
	var body element.Node
	switch leaf {
	case "bots":
		body = RoomsView(RoomsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "bots",
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case "meetings":
		cfgLabel = "Configure meetings"
		cfgDest = nav.SettingsRoute(nav.SettingsIntegrations, "meetings", "meet", "")
		body = IntegrationsView(IntegrationsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "meet",
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	default:
		body = RoomsView(RoomsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "rooms",
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	}
	var onCfg func()
	if p.OnNavigate != nil {
		dest := cfgDest
		onCfg = func() { p.OnNavigate(dest) }
	}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	},
		canvasSubBar(t, canvasSubBarProps{
			ID:             "conv-sub",
			Tabs:           tabs,
			Active:         leaf,
			OnSelect:       onSelect,
			ReturnLabel:    p.ReturnLabel,
			OnReturn:       p.OnReturn,
			ConfigureLabel: cfgLabel,
			OnConfigure:    onCfg,
		}),
		body,
	)
})

var workCanvas = component.New(func(c *state.Ctx, p RouterProps) element.Node {
	t := state.Use(c, app.Theme)
	leaf := p.Route.EffectiveLeaf()
	tabs := []kit.SegmentOption{
		{ID: "work-tab-boards", Label: "Boards", Value: "boards"},
		{ID: "work-tab-projects", Label: "Projects", Value: "projects"},
		{ID: "work-tab-files", Label: "Files", Value: "files"},
		{ID: "work-tab-checkpoints", Label: "Checkpoints", Value: "checkpoints"},
		{ID: "work-tab-goals", Label: "Goals", Value: "goals"},
	}
	replace := pickReplace(p)
	onSelect := func(val string) {
		if replace != nil {
			replace(nav.CanvasRoute(nav.ViewWork, val, "", val, ""))
		}
	}

	cfgLabel := "Configure defaults"
	cfgDest := nav.SettingsRoute(nav.SettingsGeneral, "defaults", "kanban", "")
	var body element.Node
	if leaf == "checkpoints" {
		cfgLabel = "Configure storage"
		cfgDest = nav.SettingsRoute(nav.SettingsData, "storage", "tools.checkpoints", "")
		body = ConsoleView(ConsoleViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "rollback",
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	} else {
		initSec := "kanban"
		switch leaf {
		case "boards":
			if p.Route.Tab == "swarms" {
				initSec = "swarms"
			}
		case "projects":
			cfgDest = nav.SettingsRoute(nav.SettingsGeneral, "defaults", "projects", "")
			if p.Route.Tab == "verify" {
				initSec = "verify"
			} else {
				initSec = "projects"
			}
		case "files":
			cfgLabel = "Configure worktrees"
			cfgDest = nav.SettingsRoute(nav.SettingsGeneral, "defaults", "tools.worktrees", "")
			initSec = "worktrees"
		case "goals":
			cfgDest = nav.SettingsRoute(nav.SettingsGeneral, "defaults", "agent.goals", "")
			initSec = "goals"
		}
		body = BoardView(BoardViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: initSec,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	}
	var onCfg func()
	if p.OnNavigate != nil {
		dest := cfgDest
		onCfg = func() { p.OnNavigate(dest) }
	}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	},
		canvasSubBar(t, canvasSubBarProps{
			ID:             "work-sub",
			Tabs:           tabs,
			Active:         leaf,
			OnSelect:       onSelect,
			ReturnLabel:    p.ReturnLabel,
			OnReturn:       p.OnReturn,
			ConfigureLabel: cfgLabel,
			OnConfigure:    onCfg,
		}),
		body,
	)
})

var automationsCanvas = component.New(func(c *state.Ctx, p RouterProps) element.Node {
	t := state.Use(c, app.Theme)
	leaf := p.Route.EffectiveLeaf()
	tabs := []kit.SegmentOption{
		{ID: "auto-tab-schedules", Label: "Schedules", Value: "schedules"},
		{ID: "auto-tab-loops", Label: "Loops", Value: "loops"},
		{ID: "auto-tab-webhooks", Label: "Webhooks", Value: "webhooks"},
		{ID: "auto-tab-batches", Label: "Batches", Value: "batches"},
	}
	replace := pickReplace(p)
	onSelect := func(val string) {
		if replace != nil {
			replace(nav.CanvasRoute(nav.ViewAutomations, val, "", val, ""))
		}
	}

	initSec := "cron"
	cfgLabel := "Configure defaults"
	cfgDest := nav.SettingsRoute(nav.SettingsGeneral, "defaults", "cron", "")
	switch leaf {
	case "schedules":
		if p.Route.Tab == "inbox" {
			initSec = "inbox"
		}
	case "loops":
		cfgDest = nav.SettingsRoute(nav.SettingsGeneral, "defaults", "loops", "")
		initSec = "loops"
	case "webhooks":
		cfgLabel = "Configure relays"
		cfgDest = nav.SettingsRoute(nav.SettingsIntegrations, "relays", "webhook_listener", "")
		initSec = "webhooks"
	case "batches":
		cfgLabel = "Configure storage"
		cfgDest = nav.SettingsRoute(nav.SettingsData, "storage", "batch", "")
		initSec = "batch"
	}
	var onCfg func()
	if p.OnNavigate != nil {
		dest := cfgDest
		onCfg = func() { p.OnNavigate(dest) }
	}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	},
		canvasSubBar(t, canvasSubBarProps{
			ID:             "auto-sub",
			Tabs:           tabs,
			Active:         leaf,
			OnSelect:       onSelect,
			ReturnLabel:    p.ReturnLabel,
			OnReturn:       p.OnReturn,
			ConfigureLabel: cfgLabel,
			OnConfigure:    onCfg,
		}),
		AutomationView(AutomationViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: initSec,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		}),
	)
})

var activityCanvas = component.New(func(c *state.Ctx, p RouterProps) element.Node {
	t := state.Use(c, app.Theme)
	leaf := p.Route.EffectiveLeaf()
	tabs := []kit.SegmentOption{
		{ID: "act-tab-overview", Label: "Overview", Value: "overview"},
		{ID: "act-tab-subagents", Label: "Subagents", Value: "subagents"},
		{ID: "act-tab-processes", Label: "Processes", Value: "processes"},
		{ID: "act-tab-peers", Label: "Peers", Value: "peers"},
		{ID: "act-tab-logs", Label: "Logs", Value: "logs"},
		{ID: "act-tab-desktop", Label: "Desktop", Value: "desktop"},
	}
	replace := pickReplace(p)
	onSelect := func(val string) {
		if replace != nil {
			replace(nav.CanvasRoute(nav.ViewActivity, val, "", val, ""))
		}
	}

	cfgLabel := "Configure diagnostics"
	cfgDest := nav.SettingsRoute(nav.SettingsSystem, "diagnostics", "doctor", "")
	var body element.Node
	switch leaf {
	case "subagents":
		cfgLabel = "Configure defaults"
		cfgDest = nav.SettingsRoute(nav.SettingsGeneral, "defaults", "delegation", "")
		body = engines.ActivitySubagentsPanel(engines.ActivitySubagentsPanelProps{
			Runtime:       p.Runtime,
			OnNotice:      p.OnNotice,
			OnOpenSession: p.OnOpenSession,
		})
	case "processes":
		cfgLabel = "Configure sandbox"
		cfgDest = nav.SettingsRoute(nav.SettingsSecurity, "sandbox", "terminal", "")
		body = ConsoleView(ConsoleViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "processes",
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case "peers":
		cfgLabel = "Configure peers"
		cfgDest = nav.SettingsRoute(nav.SettingsIntegrations, "peers", "peers", "")
		body = IntegrationsView(IntegrationsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "peers",
			Argument:   cmp.Or(p.Route.Argument, "runs"),
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	case "logs":
		cfgLabel = "Configure telemetry"
		cfgDest = nav.SettingsRoute(nav.SettingsSystem, "telemetry", "logging", "")
		body = ConsoleView(ConsoleViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "logs",
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case "desktop":
		cfgLabel = "Configure desktop"
		cfgDest = nav.SettingsRoute(nav.SettingsExtensions, "desktop", "bot_desktop", "")
		body = IntegrationsView(IntegrationsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "desktop",
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			Embedded:   true,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	default:
		ovTab := p.Route.Tab
		var ovBody element.Node
		switch ovTab {
		case "services":
			ovBody = ConsoleView(ConsoleViewProps{
				Runtime:    p.Runtime,
				Viewport:   p.Viewport,
				InitialSec: "services",
				Argument:   p.Route.Argument,
				Target:     p.Route.Target,
				NavSeq:     p.Route.NavSeq,
				Embedded:   true,
				OnNavigate: p.OnNavigate,
				OnNotice:   p.OnNotice,
			})
		case "runs", "deliveries":
			ovBody = AutomationView(AutomationViewProps{
				Runtime:    p.Runtime,
				Viewport:   p.Viewport,
				InitialSec: ovTab,
				Argument:   p.Route.Argument,
				Target:     p.Route.Target,
				NavSeq:     p.Route.NavSeq,
				Embedded:   true,
				OnNavigate: p.OnNavigate,
				OnNotice:   p.OnNotice,
			})
		case "teams-pipeline":
			ovBody = IntegrationsView(IntegrationsViewProps{
				Runtime:    p.Runtime,
				Viewport:   p.Viewport,
				InitialSec: "teams",
				Argument:   p.Route.Argument,
				Target:     p.Route.Target,
				NavSeq:     p.Route.NavSeq,
				RefreshRev: p.RefreshRev,
				Embedded:   true,
				OnNavigate: p.OnNavigate,
				OnSignIn:   p.OnSignIn,
				OnNotice:   p.OnNotice,
			})
		default:
			ovTab = "overview"
			ovBody = engines.ActivityOverviewPanel(engines.ActivityOverviewPanelProps{
				Runtime:       p.Runtime,
				OnNotice:      p.OnNotice,
				OnOpenSession: p.OnOpenSession,
			})
		}
		ovBar := component.Row(component.Props{
			Width:      style.Full,
			Padding:    style.Edges{Left: 2, Right: 2, Top: 1},
			FlexShrink: style.Off,
		}, kit.SegmentedBar("act-ov-tab", []kit.SegmentOption{
			{ID: "act-ov-tab-overview", Label: "Overview", Value: "overview"},
			{ID: "act-ov-tab-runs", Label: "Runs", Value: "runs"},
			{ID: "act-ov-tab-services", Label: "Services", Value: "services"},
			{ID: "act-ov-tab-deliveries", Label: "Deliveries", Value: "deliveries"},
		}, ovTab, func(next string) {
			if replace == nil {
				return
			}
			tabVal := next
			if tabVal == "overview" {
				tabVal = ""
			}
			replace(nav.CanvasRoute(nav.ViewActivity, "overview", tabVal, next, ""))
		}))
		body = component.Col(component.Props{
			Width:     style.Full,
			Height:    style.Full,
			FlexGrow:  1,
			FlexBasis: style.Zero,
			MinWidth:  style.Zero,
			MinHeight: style.Zero,
		}, ovBar, ovBody)
	}

	var onCfg func()
	if p.OnNavigate != nil {
		dest := cfgDest
		onCfg = func() { p.OnNavigate(dest) }
	}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	},
		canvasSubBar(t, canvasSubBarProps{
			ID:             "act-sub",
			Tabs:           tabs,
			Active:         leaf,
			OnSelect:       onSelect,
			ReturnLabel:    p.ReturnLabel,
			OnReturn:       p.OnReturn,
			ConfigureLabel: cfgLabel,
			OnConfigure:    onCfg,
		}),
		body,
	)
})
