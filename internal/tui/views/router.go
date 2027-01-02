package views

import (
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// RouterProps passes shared navigation, sign-in, widget, and toast handlers into any active domain view.
type RouterProps struct {
	Runtime      *rt.Runtime
	Viewport     style.Size
	Route        nav.Route
	RefreshRev   int
	OnNavigate   func(nav.Route)
	OnSignIn     func(engines.SignInRequest)
	OnOpenWidget func(w *extensionsv1.Widget, arg string)
	OnNotice     func(string)
}

// Render dispatches any non-Chat nav.Route to its isolated Matrix functional component view.
func Render(p RouterProps) element.Node {
	switch p.Route.View {
	case nav.ViewSettings:
		if p.Route.Section == "server" || p.Route.Section == "webapp" {
			return ConnectWorkspace(p)
		}
		return SystemWorkspace(p)
	case nav.ViewModels:
		return ModelsView(ModelsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewTasks:
		return BoardView(BoardViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewSchedules:
		return AutomationView(AutomationViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			Argument:   p.Route.Argument,
			Target:     p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewRooms:
		return ConnectWorkspace(p)
	case nav.ViewTools:
		if p.Route.Section == "sandbox" {
			return SystemWorkspace(p)
		}
		return ToolsWorkspace(p)
	case nav.ViewCapabilities:
		return ToolsWorkspace(p)
	case nav.ViewIntegrations:
		switch p.Route.Section {
		case "media", "relay":
			return ModelsView(ModelsViewProps{
				Runtime:    p.Runtime,
				Viewport:   p.Viewport,
				InitialSec: p.Route.Section,
				Argument:   p.Route.Argument,
				Target:     p.Route.Target,
				NavSeq:     p.Route.NavSeq,
				RefreshRev: p.RefreshRev,
				OnNavigate: p.OnNavigate,
				OnSignIn:   p.OnSignIn,
				OnNotice:   p.OnNotice,
			})
		case "peers", "meet", "teams":
			return ConnectWorkspace(p)
		default:
			return ToolsWorkspace(p)
		}
	case nav.ViewSecurity, nav.ViewConsole:
		return SystemWorkspace(p)
	default:
		return SystemWorkspace(p)
	}
}
