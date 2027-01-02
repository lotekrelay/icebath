package views

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type extProjectsState struct {
	Rev  uint64
	Busy bool
	Err  string
	Said string
	Resp *extensionsv1.ProjectsResponse
}

type extensionProjectsProps struct {
	Runtime    *rt.Runtime
	OnNavigate func(nav.Route)
	OnClose    func()
}

// extensionProjectsDialog lists the extensions of the current project and saved approvals for other projects.
var extensionProjectsDialog = component.New(func(c *state.Ctx, p extensionProjectsProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(extProjectsState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	openDir, setOpenDir := state.UseState(c, "")
	forgetExt, setForgetExt := state.UseState[*extensionsv1.ProjectExtension](c, nil)
	edits, setEdits := state.UseState(c, map[string]string{})
	folder, setFolder := state.UseState(c, p.Runtime.CWD())
	folderInput, setFolderInput := state.UseState(c, p.Runtime.CWD())

	update := func(fn func(*extProjectsState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()

	// run performs an optional change, then reads the project list again.
	run := func(targetFolder, said string, fn func(context.Context) error) {
		if svcs == nil || svcs.Extensions == nil {
			update(func(s *extProjectsState) { s.Err = "Disconnected from server" })
			return
		}
		update(func(s *extProjectsState) { s.Busy, s.Err, s.Said = true, "", "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			var err error
			if fn != nil {
				err = fn(bg)
			}
			resp, listErr := svcs.Extensions.Projects(bg, &extensionsv1.ProjectsRequest{Folder: targetFolder})
			update(func(s *extProjectsState) {
				s.Busy = false
				if listErr == nil {
					s.Resp = resp
				} else if err == nil {
					err = listErr
				}
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Said = said
			})
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		run(folder, "", nil)
		return nil
	}, state.On(p.Runtime, folder))

	extFolder := func(ex *extensionsv1.ProjectExtension) string {
		if ex.GetRoot() != "" {
			return ex.GetRoot()
		}
		return folder
	}
	allow := func(ex *extensionsv1.ProjectExtension, on bool) {
		said := ex.GetTitle() + " allowed"
		if !on {
			said = ex.GetTitle() + " denied"
		}
		run(folder, said, func(bg context.Context) error {
			_, err := svcs.Extensions.AllowProject(bg, &extensionsv1.ProjectExtensionRequest{Folder: extFolder(ex), Dir: ex.GetDir(), On: on})
			return err
		})
	}
	turn := func(id string, ex *extensionsv1.ProjectExtension) element.Node {
		return component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id, Tooltip: "Enable or disable " + ex.GetTitle()},
				Value: state.Bind(ex.GetState() == "on", func(on bool) {
					run(folder, "", func(bg context.Context) error {
						_, err := svcs.Extensions.TurnProject(bg, &extensionsv1.TurnProjectRequest{Dir: ex.GetDir(), On: on})
						return err
					})
				}),
			},
		})
	}
	saveSetting := func(ex *extensionsv1.ProjectExtension, st *extensionsv1.ProjectSetting, value string) {
		said := "Saved " + st.GetTitle()
		if value == "" {
			said = "Reset " + st.GetTitle()
		}
		run(folder, said, func(bg context.Context) error {
			_, err := svcs.Extensions.SetProjectSetting(bg, &extensionsv1.SetProjectSettingRequest{Folder: extFolder(ex), Dir: ex.GetDir(), Key: st.GetKey(), Value: value})
			return err
		})
		next := map[string]string{}
		for k, v := range edits {
			if k != st.GetKey() {
				next[k] = v
			}
		}
		setEdits(next)
	}
	stateDot := func(ex *extensionsv1.ProjectExtension) style.Color {
		switch ex.GetState() {
		case "on":
			return t.Success
		case "waiting", "changed":
			return t.Warning
		case "broken":
			return t.Danger
		}
		return t.FGDisabled
	}
	stateMeta := func(ex *extensionsv1.ProjectExtension) string {
		parts := []string{}
		if ex.GetVersion() != "" {
			parts = append(parts, ex.GetVersion())
		}
		if ex.GetRunning() {
			return strings.Join(append(parts, "running"), " · ")
		}
		return strings.Join(append(parts, ex.GetState()), " · ")
	}

	var cur *extensionsv1.ProjectExtension
	if openDir != "" {
		for _, ex := range snap.Resp.GetExtensions() {
			if ex.GetDir() == openDir {
				cur = ex
				break
			}
		}
		if cur == nil {
			for _, ex := range snap.Resp.GetAgreed() {
				if ex.GetDir() == openDir {
					cur = ex
					break
				}
			}
		}
	}

	title, subtitle := "Project extensions", snap.Resp.GetRoot()
	var body, actions []element.Node
	add := func(n element.Node) {
		if n != nil {
			body = append(body, n)
		}
	}
	add(extMessage(t, style.Danger, snap.Err))
	add(extMessage(t, style.Success, snap.Said))

	switch {
	case snap.Resp == nil:
		if snap.Err == "" {
			add(kit.LoadingRow(t, "Loading project extensions..."))
		}
	case cur != nil:
		ex := cur
		approved := ex.GetState() == "on" || ex.GetState() == "off" || ex.GetState() == "changed"
		title, subtitle = ex.GetTitle(), ex.GetDir()
		add(kit.TextOrNil(ex.GetDescription(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		add(kit.DotListRow(t, stateDot(ex), "Status", stateMeta(ex), ex.GetWhy()))
		if ex.GetReplaces() {
			add(extMessage(t, style.Warning, "Overrides the installed extension with the same name in this project"))
		}
		add(extGroup(t, "Permissions", extBullets(t, ex.GetReview())...))
		var settingRows []element.Node
		for _, s := range ex.GetSettings() {
			st := s
			key := st.GetKey()
			if !approved {
				settingRows = append(settingRows, kit.ListRow(t, st.GetTitle(), st.GetValue(), st.GetAbout()))
				continue
			}
			value, edited := edits[key]
			if !edited {
				value = st.GetTyped()
			}
			right := []element.Node{kit.SecondaryBtn("ext-proj-save-"+key, "Save", style.Primary, func() {
				saveSetting(ex, st, strings.TrimSpace(value))
			})}
			if st.GetKept() {
				right = append(right, kit.SecondaryBtn("ext-proj-reset-"+key, "Reset", style.ToneAuto, func() { saveSetting(ex, st, "") }))
			}
			input := component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID: "ext-proj-set-" + key,
					Value: state.Bind(value, func(v string) {
						next := map[string]string{key: v}
						for k, old := range edits {
							if k != key {
								next[k] = old
							}
						}
						setEdits(next)
					}),
					Placeholder:   st.GetValue(),
					MinRows:       1,
					MaxRows:       4,
					SubmitOnEnter: true,
					InModal:       true,
					OnSubmit:      func(v string) { saveSetting(ex, st, strings.TrimSpace(v)) },
				}),
			)
			settingRows = append(settingRows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				kit.ListRow(t, st.GetTitle(), "", st.GetAbout()),
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, append([]element.Node{input}, right...)...),
			))
		}
		add(extGroup(t, "Settings", settingRows...))
		actions = append(actions, kit.SecondaryBtn("ext-proj-back", "Back", style.ToneAuto, func() {
			setOpenDir("")
			setEdits(map[string]string{})
		}))
		if approved {
			actions = append(actions, kit.SecondaryBtn("ext-proj-forget", "Forget", style.Danger, func() { setForgetExt(ex) }))
		}
		if ex.GetState() == "waiting" || ex.GetState() == "changed" {
			actions = append(actions,
				kit.SecondaryBtn("ext-proj-deny", "Deny", style.Danger, func() { allow(ex, false) }),
				kit.PrimaryBtn("ext-proj-allow", "Allow", style.Primary, func() { allow(ex, true) }),
			)
		}
	default:
		if !snap.Resp.GetOn() {
			var openSetting element.Node
			if p.OnNavigate != nil {
				openSetting = kit.PlainBtn("ext-proj-setting", "Open setting", t.Primary, true, func() {
					p.OnClose()
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: "extensions.projects"})
				})
			}
			add(kit.TintBar(t, style.Warning, 2,
				component.Text("Project extensions are turned off in this profile.", style.Style{FG: t.Warning}),
				openSetting,
			))
		}
		loadFolder := func() {
			next := strings.TrimSpace(folderInput)
			if next == folder {
				run(next, "", nil)
				return
			}
			setFolder(next)
		}
		add(component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Project folder on the server", style.Style{FG: t.FGSecondary}),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "ext-proj-folder", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat},
							Value: state.Bind(folderInput, setFolderInput),
						},
						Placeholder: "/path/to/project",
						OnSubmit:    func(string) { loadFolder() },
					},
				}),
				kit.SecondaryBtn("ext-proj-load", "Load", style.ToneAuto, loadFolder),
			),
		))
		if snap.Resp.GetOn() {
			var rows []element.Node
			for i, e := range snap.Resp.GetExtensions() {
				ex := e
				lbl := "Details"
				var right []element.Node
				switch ex.GetState() {
				case "waiting", "changed":
					lbl = "Review"
				case "on", "off":
					right = append(right, turn(fmt.Sprintf("ext-proj-turn-%d", i), ex))
				}
				right = append([]element.Node{kit.SecondaryBtn(fmt.Sprintf("ext-proj-open-%d", i), lbl, style.ToneAuto, func() {
					setOpenDir(ex.GetDir())
					setEdits(map[string]string{})
				})}, right...)
				desc := ex.GetDescription()
				if ex.GetState() != "on" || desc == "" {
					desc = ex.GetWhy()
				}
				rows = append(rows, kit.DotListRow(t, stateDot(ex), ex.GetTitle(), stateMeta(ex), desc, right...))
			}
			if len(rows) == 0 {
				add(kit.EmptyState(t, "No extensions in this project", "Extensions in .icebath/plugins appear here.", nil))
			} else {
				add(extRows(t, rows))
			}
			var refused []element.Node
			for _, r := range snap.Resp.GetRefused() {
				refused = append(refused, kit.StatusRow(t.Danger, t.FG, r.GetDir()+": "+r.GetWhy()))
			}
			add(extGroup(t, "Skipped", refused...))
		}
		var others []element.Node
		for i, e := range snap.Resp.GetAgreed() {
			ex := e
			lbl := "Details"
			var toggleNode element.Node
			switch ex.GetState() {
			case "waiting", "changed":
				lbl = "Review"
			case "on", "off":
				toggleNode = turn(fmt.Sprintf("ext-proj-other-%d", i), ex)
			}
			right := []element.Node{
				kit.SecondaryBtn(fmt.Sprintf("ext-proj-other-open-%d", i), lbl, style.ToneAuto, func() {
					setOpenDir(ex.GetDir())
					setEdits(map[string]string{})
				}),
				kit.SecondaryBtn(fmt.Sprintf("ext-proj-other-forget-%d", i), "Forget", style.Danger, func() { setForgetExt(ex) }),
			}
			if toggleNode != nil {
				right = append(right, toggleNode)
			}
			others = append(others, kit.DotListRow(t, stateDot(ex), ex.GetTitle(), stateMeta(ex), ex.GetRoot(), right...))
		}
		add(extRowGroup(t, "Other projects", others))
	}
	if cur == nil {
		actions = append(actions, kit.SecondaryBtn("ext-proj-close", "Close", style.ToneAuto, p.OnClose))
		if snap.Resp != nil {
			actions = append(actions, kit.SecondaryBtn("ext-proj-refresh", "Refresh", style.ToneAuto, func() { run(folder, "", nil) }))
		}
	}

	dlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "ext-projects-dialog",
		Title:    title,
		Subtitle: subtitle,
		MaxWidth: 84,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	var confirmNode element.Node
	if forgetExt != nil {
		ex := forgetExt
		confirmNode = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "ext-proj-forget-confirm",
			Title:        "Forget " + ex.GetTitle() + "?",
			Message:      "Removes the saved approval and settings for " + ex.GetTitle() + " in " + ex.GetRoot() + ".",
			ConfirmLabel: "Forget",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setForgetExt(nil) },
			OnConfirm: func() {
				setForgetExt(nil)
				run(folder, "Forgot "+ex.GetTitle(), func(bg context.Context) error {
					_, err := svcs.Extensions.ForgetProject(bg, &extensionsv1.ProjectExtensionRequest{Folder: extFolder(ex), Dir: ex.GetDir()})
					return err
				})
			},
		})
	}
	return component.Box(component.Props{}, dlg, confirmNode)
})
