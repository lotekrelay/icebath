package ground

import (
	"context"
	"slices"
	"strings"

	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1/workspacev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type pickerProps struct {
	open  bool
	close func()
	start string // The folder it opens on.
	home  string
	pick  func(folder string)
}

// picker chooses a folder on the computer the files are on, by its path or by walking there.
func picker(p pickerProps) element.Node { return pickerDialog(p) }

var pickerDialog = component.New(func(c *state.Ctx, p pickerProps) element.Node {
	return ui.Dialog(component.DialogProps{Title: "Choose a folder", Width: style.Clamp(40, style.Full-6, 84), Open: state.Bind(p.open, func(bool) { p.close() })}, walk(p))
})

// walk is what the picker shows: the path to type, and the folders in it to walk to.
var walk = component.New(func(c *state.Ctx, p pickerProps) element.Node {
	chat := state.Use(c, thread.Current)
	at, enter := state.UseState(c, p.start)
	typed, setTyped := state.UseState(c, tilde(p.start, p.home))
	in := scope(chat)
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*workspacev1.ListResponse, error) {
		return workspacev1connect.NewWorkspaceServiceClient(conn).List(ctx, &workspacev1.ListRequest{Scope: in, Path: at, Hidden: []string{".git"}})
	}, in.GetProfile(), in.GetSessionId(), in.GetFolder(), at)
	step := func(to string) { enter(to); setTyped(tilde(to, p.home)) }
	take := func() {
		if now, has := listed.Value(); has && listed.Phase() == link.Ready {
			p.close()
			p.pick(now.GetPath())
		}
	}
	use := ui.Can("Use this folder", "ctrl+s", take)
	use.Global = true
	use.Disabled = listed.Phase() != link.Ready
	ui.UseCommands(c, use)
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
		component.Input(component.InputProps{TextField: component.TextField{Placeholder: "A path, such as ~/code/site", OnSubmit: func(text string) {
			if text = strings.TrimSpace(text); text == "" {
				return
			}
			if now, has := listed.Value(); has && listed.Phase() == link.Ready && (text == now.GetPath() || text == tilde(now.GetPath(), p.home)) {
				take()
				return
			}
			step(text)
		}, Field: component.Field[string]{Props: component.Props{Label: "Folder", AutoFocus: true}, Hint: "Enter goes there, and once more takes it. Tab goes to the folders in it.", Value: state.Bind(typed, setTyped)}}}),
		component.Col(component.Props{Height: 10, MinHeight: 3}, ui.Show(listed, func(l *workspacev1.ListResponse) element.Node {
			folders := slices.DeleteFunc(slices.Clone(l.GetEntries()), func(e *workspacev1.Entry) bool { return !e.GetFolder() })
			slices.SortStableFunc(folders, func(a, b *workspacev1.Entry) int { return hiddenLast(a) - hiddenLast(b) })
			if up := parent(l.GetPath()); up != l.GetPath() {
				folders = append([]*workspacev1.Entry{{Name: "..", Path: up, Folder: true}}, folders...)
			}
			if len(folders) == 0 {
				return ui.Quiet("There is no folder in here.")
			}
			return component.List(component.ListProps[*workspacev1.Entry]{Label: "Folders", Items: folders, ItemKey: (*workspacev1.Entry).GetPath, ItemText: (*workspacev1.Entry).GetName, Style: ui.Fill,
				Selected: state.Default(folders[0].GetPath()), OnActivate: func(e component.Entry[*workspacev1.Entry]) { step(e.Key) },
				Render: func(e component.Entry[*workspacev1.Entry]) element.Node {
					name := e.Item.GetName() + "/"
					if e.Item.GetName() == ".." {
						return ui.Quiet("../  up to "+tilde(e.Key, p.home), ui.Line)
					}
					return component.Text(name, ui.Line)
				}})
		})),
		ui.Buttons(true, use))
})

// hiddenLast ranks the entries whose name starts with a dot after the others.
func hiddenLast(e *workspacev1.Entry) int {
	if strings.HasPrefix(e.GetName(), ".") {
		return 1
	}
	return 0
}
