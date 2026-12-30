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
		return engines.SettingsView(engines.SettingsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			FocusKey:   p.Route.Target,
			NavSeq:     p.Route.NavSeq,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewModels:
		return ModelsView(ModelsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewTasks:
		return BoardView(BoardViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			NavSeq:     p.Route.NavSeq,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewSchedules:
		return AutomationView(AutomationViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			NavSeq:     p.Route.NavSeq,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewRooms:
		return RoomsView(RoomsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			NavSeq:     p.Route.NavSeq,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewTools:
		return ToolsView(ToolsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			NavSeq:     p.Route.NavSeq,
			RefreshRev: p.RefreshRev,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewCapabilities:
		return CapabilitiesView(CapabilitiesViewProps{
			Runtime:      p.Runtime,
			Viewport:     p.Viewport,
			InitialSec:   p.Route.Section,
			NavSeq:       p.Route.NavSeq,
			OnNavigate:   p.OnNavigate,
			OnOpenWidget: p.OnOpenWidget,
			OnNotice:     p.OnNotice,
		})
	case nav.ViewIntegrations:
		return IntegrationsView(IntegrationsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			NavSeq:     p.Route.NavSeq,
			OnNavigate: p.OnNavigate,
			OnSignIn:   p.OnSignIn,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewSecurity:
		return SecurityView(SecurityViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			NavSeq:     p.Route.NavSeq,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	case nav.ViewConsole:
		return ConsoleView(ConsoleViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: p.Route.Section,
			NavSeq:     p.Route.NavSeq,
			OnNotice:   p.OnNotice,
		})
	default:
		return engines.SettingsView(engines.SettingsViewProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			InitialSec: "config",
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	}
}
