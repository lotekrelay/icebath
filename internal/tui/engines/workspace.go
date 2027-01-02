package engines

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// workspaceFile is one opened file. Reason says why it can't be edited here.
type workspaceFile struct {
	Path   string
	Size   int64
	Stamp  string
	Text   string
	CRLF   bool
	Reason string
	New    bool
}

type workspaceState struct {
	Rev     uint64
	Loaded  bool
	Writing bool
	Err     string
	Where   *workspacev1.WhereResponse
	Path    string
	Entries []*workspacev1.Entry
	Git     *workspacev1.GitResponse
	File    *workspaceFile
}

// WorkspaceDialogProps configures the unified workspace files & attachments dialog.
type WorkspaceDialogProps struct {
	Runtime           *rt.Runtime
	SessionID         string
	OnClose           func()
	OnNotice          func(string)
	OnInsert          func(string)
	OnAttach          func(path, pages string)
	OnAttachClipboard func()
}

const workspaceMaxReadBytes = 2 << 20

// WorkspaceDialog browses the session's folder and views, edits, and renames its files.
var WorkspaceDialog = component.New(func(c *state.Ctx, p WorkspaceDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(workspaceState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	seqRef := state.UseRef[uint64](c, 0)
	snap := state.Use(c, storeRef.Current)
	scope := &workspacev1.Scope{Profile: shell.Profile, SessionId: p.SessionID}
	if p.SessionID == "" {
		scope.Folder = p.Runtime.CWD()
	}

	draft, setDraft := state.UseState(c, "")
	renaming, setRenaming := state.UseState(c, "") // path of the entry being renamed
	naming, setNaming := state.UseState(c, false)  // naming a new file
	name, setName := state.UseState(c, "")
	filter, setFilter := state.UseState(c, "")
	leave, setLeave := state.UseState[func()](c, nil)

	update := func(fn func(*workspaceState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	svcs := p.Runtime.Services()

	// call runs one request at a time. Its result is dropped when a newer one started.
	call := func(fn func(ctx context.Context) (func(*workspaceState), error)) {
		if svcs == nil || svcs.Workspace == nil {
			update(func(s *workspaceState) { s.Loaded, s.Err = true, "Disconnected from server" })
			return
		}
		muRef.Current.Lock()
		seqRef.Current++
		seq := seqRef.Current
		muRef.Current.Unlock()
		update(func(s *workspaceState) { s.Err = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			apply, err := fn(bg)
			update(func(s *workspaceState) {
				if seqRef.Current != seq {
					return
				}
				s.Loaded, s.Writing = true, false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				apply(s)
			})
		}()
	}

	list := func(ctx context.Context, path string) (func(*workspaceState), error) {
		resp, err := svcs.Workspace.List(ctx, &workspacev1.ListRequest{Scope: scope, Path: path, Hidden: []string{".git", ".DS_Store"}})
		if err != nil {
			return nil, err
		}
		git, _ := svcs.Workspace.Git(ctx, &workspacev1.GitRequest{Scope: scope, Path: resp.GetPath()})
		return func(s *workspaceState) {
			s.Path, s.Entries, s.Git = resp.GetPath(), resp.GetEntries(), git
		}, nil
	}
	openFolder := func(path string) {
		setFilter("")
		setRenaming("")
		setNaming(false)
		call(func(ctx context.Context) (func(*workspaceState), error) { return list(ctx, path) })
	}
	openFile := func(path string) {
		setRenaming("")
		setNaming(false)
		call(func(ctx context.Context) (func(*workspaceState), error) {
			st, err := svcs.Workspace.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: path})
			if err != nil {
				return nil, err
			}
			if st.GetSize() > workspaceMaxReadBytes {
				f := &workspaceFile{
					Path:   path,
					Size:   st.GetSize(),
					Stamp:  st.GetStamp(),
					Reason: fmt.Sprintf("File too large to edit here (%s, limit 2 MiB)", kit.FormatBytes(st.GetSize())),
				}
				return func(s *workspaceState) {
					s.File = f
					setDraft("")
				}, nil
			}
			resp, err := svcs.Workspace.Read(ctx, &workspacev1.ReadRequest{Scope: scope, Path: path})
			if err != nil {
				return nil, err
			}
			f := &workspaceFile{Path: path, Size: resp.GetSize(), Stamp: st.GetStamp()}
			data := resp.GetData()
			if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
				f.Reason = "Binary file"
			} else {
				f.Text = string(data)
				if crlf := strings.Count(f.Text, "\r\n"); crlf > 0 || strings.Contains(f.Text, "\r") {
					if crlf == strings.Count(f.Text, "\n") && crlf == strings.Count(f.Text, "\r") {
						f.CRLF = true
					} else {
						f.Reason = "Read-only: mixed line endings"
					}
					f.Text = strings.ReplaceAll(f.Text, "\r\n", "\n")
				}
			}
			return func(s *workspaceState) {
				s.File = f
				setDraft(f.Text)
			}, nil
		})
	}

	state.UseEffect(c, func() state.Cleanup {
		update(func(s *workspaceState) { *s = workspaceState{Rev: s.Rev} })
		setDraft("")
		setRenaming("")
		setNaming(false)
		setFilter("")
		setLeave(nil)
		call(func(ctx context.Context) (func(*workspaceState), error) {
			where, err := svcs.Workspace.Where(ctx, &workspacev1.WhereRequest{Scope: scope})
			if err != nil {
				return nil, err
			}
			apply, err := list(ctx, where.GetFolder())
			if err != nil {
				return nil, err
			}
			return func(s *workspaceState) { s.Where = where; apply(s) }, nil
		})
		return nil
	}, state.On(p.Runtime, shell.Profile, p.SessionID))

	file := snap.File
	changed := file != nil && (draft != file.Text || file.New)
	// guarded asks before unsaved edits are dropped.
	guarded := func(next func()) func() {
		return func() {
			if changed {
				setLeave(next)
				return
			}
			next()
		}
	}
	closeDialog := func() {
		if p.OnClose != nil {
			p.OnClose()
		}
	}
	backToList := func() {
		update(func(s *workspaceState) { s.File, s.Err = nil, "" })
		setRenaming("")
		openFolder(snap.Path)
	}

	save := func() {
		if file == nil || file.Reason != "" || snap.Writing {
			return
		}
		f := *file
		body := draft
		update(func(s *workspaceState) { s.Writing = true })
		call(func(ctx context.Context) (func(*workspaceState), error) {
			st, err := svcs.Workspace.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: f.Path})
			if f.New {
				if err == nil {
					return nil, fmt.Errorf("%s already exists.", baseName(f.Path))
				}
				if !isWorkspaceNotFound(err) {
					return nil, err
				}
			} else {
				if err != nil {
					return nil, err
				}
				if st.GetStamp() != f.Stamp {
					return nil, fmt.Errorf("%s changed on disk. Go back and reopen it.", baseName(f.Path))
				}
			}
			out := body
			if f.CRLF {
				out = strings.ReplaceAll(out, "\n", "\r\n")
			}
			resp, err := svcs.Workspace.Write(ctx, &workspacev1.WriteRequest{Scope: scope, Path: f.Path, Text: out})
			if err != nil {
				return nil, err
			}
			f.Size, f.Text, f.New = resp.GetSize(), body, false
			if st, statErr := svcs.Workspace.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: f.Path}); statErr == nil {
				f.Stamp = st.GetStamp()
			} else {
				f.Stamp = ""
			}
			notice("Saved " + baseName(f.Path))
			return func(s *workspaceState) { s.File = &f }, nil
		})
	}
	rename := func() {
		if snap.Writing {
			return
		}
		from, to := renaming, strings.TrimSpace(name)
		if to == "" || to == baseName(from) {
			setRenaming("")
			return
		}
		update(func(s *workspaceState) { s.Writing = true })
		call(func(ctx context.Context) (func(*workspaceState), error) {
			resp, err := svcs.Workspace.Rename(ctx, &workspacev1.RenameRequest{Scope: scope, Path: from, Name: to, RequestId: rand.Text()})
			if err != nil {
				return nil, err
			}
			apply, err := list(ctx, snap.Path)
			if err != nil {
				return nil, err
			}
			setRenaming("")
			return func(s *workspaceState) {
				apply(s)
				if s.File != nil {
					f := *s.File
					f.Path = resp.GetPath()
					s.File = &f
				}
			}, nil
		})
	}
	insert := func(path string, folder bool) {
		call(func(ctx context.Context) (func(*workspaceState), error) {
			resp, err := svcs.References.Reference(ctx, &referencesv1.ReferenceRequest{Path: path, Folder: folder})
			if err != nil {
				return nil, err
			}
			if p.OnInsert != nil {
				p.OnInsert(resp.GetText())
			}
			notice("Referenced " + baseName(path))
			return func(*workspaceState) {}, nil
		})
	}
	startRename := func(path string) {
		setNaming(false)
		setName(baseName(path))
		setRenaming(path)
	}
	createFile := func() {
		n := strings.TrimSpace(name)
		if n == "" {
			return
		}
		if strings.ContainsAny(n, `/\`) {
			update(func(s *workspaceState) { s.Err = "The file name can't contain a slash." })
			return
		}
		setNaming(false)
		setDraft("")
		update(func(s *workspaceState) {
			s.Err = ""
			s.File = &workspaceFile{Path: joinPath(s.Path, n), New: true}
		})
	}

	nameRow := func(id, label, action string, run, cancel func()) element.Node {
		return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Label: label, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(name, setName),
					},
					Placeholder: label,
					OnSubmit:    func(string) { run() },
				},
			}),
			kit.SecondaryBtn(id+"-cancel", "Cancel", style.ToneAuto, cancel),
			kit.PrimaryBtn(id+"-save", action, style.Primary, run),
		)
	}

	canRename := snap.Where.GetRenames()
	rowsMax := max(6, min(16, vp.H-20))
	title := "Workspace files"
	var body []element.Node
	var actions []element.Node

	if file == nil {
		meta := "No git repository"
		if g := snap.Git; g.GetRoot() != "" {
			meta = g.GetBranch()
			if meta == "" {
				meta = "detached HEAD"
			}
		}
		if term := snap.Where.GetTerminal(); term != "" && !snap.Where.GetLocal() {
			meta = term + " · " + meta
		}
		if snap.Path != "" {
			up := parentPath(snap.Path)
			right := []element.Node{component.Text(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone})}
			if up != snap.Path {
				right = append(right, kit.PlainBtn("ws-up", "Up", t.Primary, true, func() { openFolder(up) }))
			}
			room := min(88, vp.W-6) - 4 - text.Width(meta) - 6
			body = append(body,
				component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, Gap: 2, FlexShrink: style.Off},
					component.Text(shortenPath(snap.Path, snap.Where.GetHome(), room), style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
					component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, right...),
				),
				kit.Hairline(t, 1),
			)
		}
		switch {
		case !snap.Loaded:
			body = append(body, kit.LoadingRow(t, "Loading files..."))
		case snap.Path != "" && len(snap.Entries) == 0:
			body = append(body, kit.EmptyState(t, "Empty folder", "", nil))
		case len(snap.Entries) > 0:
			// Clicks on the row's text buttons must not open the row.
			rowBtn := func(id, label string, fn func()) element.Node {
				return component.Box(component.Props{
					ID:         id,
					Label:      label,
					Role:       "button",
					FlexShrink: style.Off,
					MouseShape: style.MouseShapePointer,
					FG:         t.FGSecondary,
					When:       style.When{style.Hovered: {Ink: style.Ink{FG: t.FGHighlight}}},
					OnMouseDown: func(ev *event.MouseEvent) {
						ev.StopPropagation()
					},
					OnClick: func(ev *event.MouseEvent) {
						ev.StopPropagation()
						fn()
					},
				}, component.Text(label, style.Style{TextWrap: style.WrapNone}))
			}
			if len(snap.Entries) > rowsMax {
				body = append(body,
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "ws-filter", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
								Value: state.Bind(filter, setFilter),
							},
							Placeholder: "Filter files...",
						},
						Prefix: "⌕ ",
					}),
					kit.Hairline(t, 1),
				)
			}
			// One row per file.
			dense := t
			dense.Density = style.Compact
			body = append(body, element.Provide(app.Theme, dense, component.List(component.ListProps[*workspacev1.Entry]{
				Collection: component.Collection[*workspacev1.Entry]{
					Props:        component.Props{ID: "ws-list", Label: "Files", Width: style.Full, Height: style.Cells(min(len(snap.Entries), rowsMax)), AutoFocus: true},
					Items:        snap.Entries,
					ItemKey:      func(e *workspacev1.Entry) string { return e.GetPath() },
					ItemText:     func(e *workspacev1.Entry) string { return e.GetName() },
					Filter:       component.Filter{Query: state.Bind(filter, setFilter)},
					ScrollMargin: 1,
					OnActivate: func(e component.Entry[*workspacev1.Entry]) {
						if e.Item.GetFolder() {
							openFolder(e.Item.GetPath())
						} else {
							openFile(e.Item.GetPath())
						}
					},
				},
				Render: func(e component.Entry[*workspacev1.Entry]) element.Node {
					it := e.Item
					label := it.GetName()
					look := style.Style{FG: t.FG, TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}
					if it.GetFolder() {
						label += "/"
						look.Ink = style.Ink{FG: t.FGHighlight, Attrs: style.Bold}
					}
					var btns []element.Node
					if !it.GetFolder() && p.OnAttach != nil {
						btns = append(btns, rowBtn("ws-attach-"+it.GetName(), "Attach", func() {
							p.OnAttach(it.GetPath(), "")
							closeDialog()
						}))
					}
					btns = append(btns, rowBtn("ws-ref-"+it.GetName(), "Reference", func() { insert(it.GetPath(), it.GetFolder()) }))
					if canRename {
						btns = append(btns, rowBtn("ws-rename-"+it.GetName(), "Rename", func() { startRename(it.GetPath()) }))
					}
					return component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center},
						component.Text(label, look),
						component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, btns...),
					)
				},
			})))
		}
		if naming {
			body = append(body, nameRow("ws-new-name", "File name", "Create", createFile, func() { setNaming(false) }))
		} else if snap.Path != "" && renaming == "" {
			actions = append(actions, kit.SecondaryBtn("ws-new", "New file", style.ToneAuto, func() {
				setName("")
				setNaming(true)
			}))
		}
		if p.OnAttachClipboard != nil {
			actions = append(actions, kit.SecondaryBtn("ws-clip-img", "Paste image", style.ToneAuto, func() {
				p.OnAttachClipboard()
				closeDialog()
			}))
		}
		actions = append(actions, kit.SecondaryBtn("ws-done", "Close", style.ToneAuto, closeDialog))
	} else {
		title = baseName(file.Path)
		meta := kit.FormatBytes(file.Size)
		if file.New {
			meta = "New file"
		}
		if file.Reason != "" {
			meta += " · " + file.Reason
		}
		body = append(body,
			component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapTruncate, FlexShrink: style.Off},
				text.Span{Text: shortenPath(file.Path, snap.Where.GetHome(), min(88, vp.W-6)-4-text.Width(meta)-2), Ink: style.Ink{FG: t.FG}},
				text.Span{Text: "  " + meta, Ink: style.Ink{FG: t.FGSecondary}},
			),
			kit.Hairline(t, 1),
		)
		if file.Reason == "" || file.Reason == "Read-only: mixed line endings" {
			editorBG := kit.CodeEditorBG(t)
			still := style.When{
				style.Hovered:      {BG: editorBG},
				style.Focused:      {BG: editorBG},
				style.FocusVisible: {BG: editorBG},
			}
			body = append(body, component.Box(component.Props{Width: style.Full, BG: editorBG, Padding: style.XY(1, 0), When: still},
				component.TextArea(component.TextAreaProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{
								ID:        "ws-editor",
								Width:     style.Full,
								BG:        editorBG,
								Border:    style.Border{Frame: style.FrameNone},
								AutoFocus: true,
								When:      still,
							},
							Value:    state.Bind(draft, setDraft),
							ReadOnly: file.Reason != "",
						},
					},
					Lines:          component.Lines{LineNumbers: true},
					Rows:           rowsMax,
					MaxRows:        rowsMax,
					ActiveLine:     true,
					ExternalEditor: true,
				})))
		}
		actions = append(actions, kit.SecondaryBtn("ws-back", "Back", style.ToneAuto, guarded(backToList)))
		if !file.New {
			actions = append(actions, kit.SecondaryBtn("ws-file-ref", "Reference", style.ToneAuto, func() { insert(file.Path, false) }))
			if canRename && !changed {
				actions = append(actions, kit.SecondaryBtn("ws-file-rename", "Rename", style.ToneAuto, func() { startRename(file.Path) }))
			}
		}
		if file.Reason == "" {
			actions = append(actions, kit.PrimaryBtn("ws-save", "Save", style.Primary, save))
		}
	}
	if renaming != "" {
		body = append(body, nameRow("ws-rename", "New name", "Rename", rename, func() { setRenaming("") }))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	dialog := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "workspace-dialog",
		Title:    title,
		MaxWidth: 88,
		OnClose:  guarded(closeDialog),
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	if leave == nil {
		return dialog
	}
	return element.Fragment(dialog, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
		ID:           "workspace-discard-dialog",
		Title:        "Discard changes?",
		Message:      "Your changes to " + title + " are not saved.",
		ConfirmLabel: "Discard",
		CancelLabel:  "Keep editing",
		ConfirmTone:  style.Danger,
		OnCancel:     func() { setLeave(nil) },
		OnConfirm: func() {
			next := leave
			setLeave(nil)
			next()
		},
	}))
})

func isWorkspaceNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	return connect.CodeOf(err) == connect.CodeNotFound
}

func baseName(p string) string {
	return p[strings.LastIndexAny(p, `/\`)+1:]
}

func parentPath(p string) string {
	i := strings.LastIndexAny(p, `/\`)
	switch {
	case i < 0:
		return p
	case i == 0:
		return p[:1]
	case p[i-1] == ':':
		return p[:i+1]
	}
	return p[:i]
}

func joinPath(dir, name string) string {
	sep := "/"
	if strings.Contains(dir, `\`) && !strings.HasPrefix(dir, "/") {
		sep = `\`
	}
	return strings.TrimSuffix(dir, sep) + sep + name
}

// shortenPath writes the home folder as ~ and drops leading folders until p fits in width cells.
func shortenPath(p, home string, width int) string {
	if home != "" && home != "/" && (p == home || strings.HasPrefix(p, home+"/")) {
		p = "~" + p[len(home):]
	}
	for text.Width(p) > width {
		i := strings.IndexAny(strings.TrimPrefix(p, "…/"), `/\`)
		rest := strings.TrimPrefix(p, "…/")
		if i < 0 || i == len(rest)-1 {
			break
		}
		p = "…/" + rest[i+1:]
	}
	return p
}
