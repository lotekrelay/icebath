package kit

import (
	"context"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/style"
)

// Surface is the surface that the client reports when it sends a message or runs a command.
const Surface = "tui"

// WidgetView is the widget view's ID. Its argument is the extension, the widget and the widget's own argument, each on a separate
// line.
const WidgetView = "widget"

// SettingsView is the settings view's ID. Its argument is a section key or a setting key.
const SettingsView = "settings"

// Act carries out the action in a slash command's answer: it opens a view, the settings or a widget, or opens a link in this
// computer's browser. It reports whether there was something to do.
func (e *Env) Act(action *slashv1.UiAction) bool {
	if action == nil {
		return false
	}
	switch action.GetKind() {
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW:
		return e.Open(action.GetTarget(), action.GetArgument())
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_AREA, slashv1.UiActionKind_UI_ACTION_KIND_OPEN_SETTING:
		return e.Open(SettingsView, action.GetTarget())
	case slashv1.UiActionKind_UI_ACTION_KIND_OPEN_WIDGET:
		return e.Open(WidgetView, action.GetExtension()+"\n"+action.GetTarget()+"\n"+action.GetArgument())
	case slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION:
		opened, err := icebath.OpenAction(e.life, action, func(_ context.Context, link string) error {
			if p := e.program.Load(); p != nil {
				return p.Open(link)
			}
			return nil
		})
		if err != nil {
			e.Notify(style.Warning, T("Could not open the link"), Said(err))
		}
		return opened
	}
	return false
}

// Command runs a slash command on the server and returns its answer. It runs in the chat's session, if there is a session. It also
// carries out the answer's action, for example opening a view.
func (e *Env) Command(ctx context.Context, line string) (*agentv1.CommandResponse, error) {
	if !strings.HasPrefix(line, "/") {
		line = "/" + line
	}
	answer, err := agentv1connect.NewAgentServiceClient(e.Conn()).Command(ctx, &agentv1.CommandRequest{
		SessionId: e.Session().ID, Line: line, Surface: Surface, Folder: or(e.Session().Folder, e.Folder),
		RequestId: uuid.NewString(),
	})
	if err != nil {
		return nil, err
	}
	e.Act(answer.GetUiAction())
	return answer, nil
}

// RunCommand runs a slash command on the server in the background and shows its output in a dialog. A view uses it for features
// that the server only offers as a command.
func (e *Env) RunCommand(line string) {
	e.Go(line, func(ctx context.Context) error {
		answer, err := e.Command(ctx, line)
		if err != nil {
			return err
		}
		if said := strings.TrimSpace(answer.GetOutput()); said != "" {
			e.Show(line, component.Markdown(component.MarkdownProps{Content: said}))
		}
		return nil
	})
}
