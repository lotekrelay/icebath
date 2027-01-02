package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"time"

	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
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

// projectsPanelProps configures the current folder, folders without a project, archived projects, and project dialogs.
type projectsPanelProps struct {
	Runtime        *rt.Runtime
	Viewport       style.Size
	List           *projectsv1.ListResponse
	Tree           *projectsv1.TreeResponse
	OpenProject    string
	ReposOpen      bool
	NewOpen        bool
	InitialNewName string
	OnOpen         func(id string)
	OnRepos        func(open bool)
	OnNew          func(open bool)
	OnList         func(*projectsv1.ListResponse)
	OnReload       func()
	OnVerifyFolder func(string)
	OnNavigate     func(nav.Route)
	OnNotice       func(string)
}

// projectsPanel renders the parts of the Projects section below the project list.
var projectsPanel = component.New(func(c *state.Ctx, p projectsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	sess := state.Use(c, p.Runtime.SessionStore)
	here, setHere := state.UseState[*projectsv1.LocateResponse](c, nil)
	openNode, setOpenNode := state.UseState[*projectsv1.TreeNode](c, nil)
	promoting, setPromoting := state.UseState(c, "")
	locatePath, setLocatePath := state.UseState(c, "")
	locateBusy, setLocateBusy := state.UseState(c, false)
	locateErr, setLocateErr := state.UseState(c, "")
	located, setLocated := state.UseState[*projectsv1.LocateResponse](c, nil)
	locatedFacts, setLocatedFacts := state.UseState[*projectsv1.FactsResponse](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Projects == nil {
			return nil
		}
		req := &projectsv1.LocateRequest{Session: sess.SessionID}
		if sess.SessionID == "" {
			req.Folder = p.Runtime.CWD()
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Projects.Locate(ctx, req)
			if err == nil && ctx.Err() == nil {
				setHere(resp)
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, sess.SessionID, p.List))

	svcs := p.Runtime.Services()
	notice := func(msg string) {
		if p.OnNotice != nil && msg != "" {
			p.OnNotice(msg)
		}
	}

	runLocate := func() {
		path := boardLocalPath(strings.TrimSpace(locatePath))
		if path == "" || locateBusy || svcs == nil || svcs.Projects == nil {
			return
		}
		setLocateBusy(true)
		setLocateErr("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			loc, err := svcs.Projects.Locate(bg, &projectsv1.LocateRequest{Folder: path})
			facts, _ := svcs.Projects.Facts(bg, &projectsv1.FactsRequest{Folder: path})
			setLocateBusy(false)
			if err != nil {
				setLocateErr(rt.DescribeError(err).Message)
				return
			}
			setLocated(loc)
			setLocatedFacts(facts)
		}()
	}

	var nodes []element.Node
	if here != nil && here.GetFolder() != "" {
		title := "Workspace folder"
		if sess.SessionID != "" {
			title = "Session folder"
		}
		dot := t.FGDisabled
		desc := "Not in a project"
		var right []element.Node
		if proj := here.GetProject(); proj != nil {
			dot = t.Success
			desc = "Project: " + proj.GetName()
			right = append(right, kit.SecondaryBtn("proj-here-open", "Open", style.ToneAuto, func() { p.OnOpen(proj.GetId()) }))
		}
		if p.OnVerifyFolder != nil {
			folder := here.GetFolder()
			right = append(right, kit.SecondaryBtn("proj-here-verify", "Verify", style.ToneAuto, func() { p.OnVerifyFolder(folder) }))
		}
		nodes = append(nodes, kit.GroupCard(t, title, "", nil, kit.DotListRow(t, dot, projectPath(here.GetFolder()), here.GetBranch(), desc, right...)))
	}

	var other []element.Node
	for i, n := range p.Tree.GetProjects() {
		node := n
		if (!node.GetAuto() && !node.GetHome()) || node.GetCount() == 0 {
			continue
		}
		var right []element.Node
		if node.GetAuto() && node.GetPath() != "" && svcs != nil && svcs.Projects != nil {
			nodePath := node.GetPath()
			nodeLabel := cmp.Or(node.GetLabel(), projectPath(nodePath))
			right = append(right, kit.SecondaryBtn(fmt.Sprintf("proj-node-add-%d", i), "+ Project", style.Primary, func() {
				if promoting == nodePath {
					return
				}
				setPromoting(nodePath)
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					resp, err := svcs.Projects.Create(bg, &projectsv1.CreateRequest{
						Name:      nodeLabel,
						Folders:   []string{nodePath},
						Archived:  true,
						RequestId: rand.Text(),
					})
					setPromoting("")
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					if resp.GetList() != nil {
						p.OnList(resp.GetList())
					}
					notice(cmp.Or(resp.GetMessage(), "Created project "+nodeLabel))
					p.OnReload()
				}()
			}))
		}
		right = append(right, kit.SecondaryBtn(fmt.Sprintf("proj-node-%d", i), "Sessions", style.ToneAuto, func() { setOpenNode(node) }))
		other = append(other, kit.ListRow(t, node.GetLabel(), projectActivity(node), projectPath(node.GetPath()), right...))
	}
	if card := kit.GroupCard(t, "Other folders", "Sessions outside a project", nil, other...); card != nil {
		nodes = append(nodes, card)
	}

	if svcs != nil && svcs.Projects != nil {
		locateRows := []element.Node{
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					projectInput(t, "proj-locate-path", "", "/path/to/inspect", locatePath, setLocatePath, false, runLocate)),
				kit.SecondaryBtn("proj-locate-btn", "Inspect", style.ToneAuto, runLocate),
			),
		}
		if locateBusy {
			locateRows = append(locateRows, kit.LoadingRow(t, "Inspecting folder..."))
		}
		if locateErr != "" {
			locateRows = append(locateRows, boardErr(t, locateErr))
		}
		if located != nil && located.GetFolder() != "" {
			owner := "Not in a project"
			var ownerBtns []element.Node
			if pr := located.GetProject(); pr != nil {
				owner = pr.GetName()
				ownerBtns = append(ownerBtns, kit.SecondaryBtn("proj-locate-open", "Open project", style.ToneAuto, func() { p.OnOpen(pr.GetId()) }))
			}
			if p.OnVerifyFolder != nil {
				f := located.GetFolder()
				ownerBtns = append(ownerBtns, kit.SecondaryBtn("proj-locate-verify", "Verify", style.ToneAuto, func() { p.OnVerifyFolder(f) }))
			}
			locateRows = append(locateRows, kit.ListRow(t, projectPath(located.GetFolder()), located.GetBranch(), "Project: "+owner, ownerBtns...))
			if locatedFacts.GetFound() {
				locateRows = append(locateRows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
					projectFact(t, "Root", projectPath(locatedFacts.GetRoot())),
					projectFact(t, "Manifests", strings.Join(locatedFacts.GetManifests(), ", ")),
					projectFact(t, "Packages", strings.Join(locatedFacts.GetManagers(), ", ")),
					projectFact(t, "Verify", strings.Join(locatedFacts.GetVerify(), "\n")),
					projectFact(t, "Context", strings.Join(locatedFacts.GetContextFiles(), ", ")),
				))
			}
		}
		nodes = append(nodes, kit.GroupCard(t, "Locate folder", "Check which project owns a path and detect markers", nil, locateRows...))
	}

	var archived []element.Node
	for _, pr := range p.List.GetProjects() {
		proj := pr
		if !proj.GetArchived() {
			continue
		}
		archMeta := ""
		if !strings.EqualFold(proj.GetSlug(), proj.GetName()) {
			archMeta = proj.GetSlug()
		}
		archived = append(archived, kit.DotListRow(t, t.FGDisabled, proj.GetName(), archMeta, proj.GetDescription(),
			kit.SecondaryBtn("proj-open-"+proj.GetId(), "Open", style.ToneAuto, func() { p.OnOpen(proj.GetId()) }),
		))
	}
	if card := kit.GroupCard(t, "Archived", "", nil, archived...); card != nil {
		nodes = append(nodes, card)
	}

	// Cards come and go on reload, so dialogs sit beside them to keep their state.
	cards := component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
	nodes = nil

	if p.OpenProject != "" {
		for _, proj := range p.List.GetProjects() {
			if proj.GetId() == p.OpenProject {
				nodes = append(nodes, projectDialog(projectDialogProps{
					Runtime:        p.Runtime,
					Viewport:       p.Viewport,
					Project:        proj,
					Boards:         p.List.GetBoards(),
					OnClose:        func() { p.OnOpen("") },
					OnList:         p.OnList,
					OnReload:       p.OnReload,
					OnVerifyFolder: p.OnVerifyFolder,
					OnNavigate:     p.OnNavigate,
					OnNotice:       p.OnNotice,
				}))
			}
		}
	}
	if p.NewOpen {
		nodes = append(nodes, newProjectDialog(newProjectDialogProps{
			Runtime:     p.Runtime,
			Viewport:    p.Viewport,
			InitialName: p.InitialNewName,
			Boards:      p.List.GetBoards(),
			OnClose:     func() { p.OnNew(false) },
			OnList:      p.OnList,
			OnReload:    p.OnReload,
			OnNotice:    p.OnNotice,
		}))
	}
	if p.ReposOpen {
		nodes = append(nodes, projectReposDialog(projectReposProps{
			Runtime:    p.Runtime,
			Viewport:   p.Viewport,
			Projects:   p.List.GetProjects(),
			OnClose:    func() { p.OnRepos(false) },
			OnReload:   p.OnReload,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		}))
	}
	if openNode != nil {
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "proj-node-dialog",
			Title:    openNode.GetLabel(),
			Subtitle: projectPath(openNode.GetPath()),
			MaxWidth: 84,
			Height:   projectDialogHeight(p.Viewport),
			OnClose:  func() { setOpenNode(nil) },
			Actions:  []element.Node{kit.SecondaryBtn("proj-node-done", "Close", style.ToneAuto, func() { setOpenNode(nil) })},
		}, projectSessions(projectSessionsProps{
			Runtime:    p.Runtime,
			Project:    openNode.GetId(),
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})))
	}
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, append([]element.Node{cards}, nodes...)...)
})

type newProjectDialogProps struct {
	Runtime     *rt.Runtime
	Viewport    style.Size
	InitialName string
	Boards      []*projectsv1.Board
	OnClose     func()
	OnList      func(*projectsv1.ListResponse)
	OnReload    func()
	OnNotice    func(string)
}

// newProjectDialog creates a project with custom folder(s), slug, description, board binding, and active-default toggle.
var newProjectDialog = component.New(func(c *state.Ctx, p newProjectDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	name, setName := state.UseState(c, p.InitialName)
	slug, setSlug := state.UseState(c, "")
	desc, setDesc := state.UseState(c, "")
	folders, setFolders := state.UseState(c, p.Runtime.CWD())
	board, setBoard := state.UseState(c, "")
	use, setUse := state.UseState(c, true)
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelCreate := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelCreate() }
	}, state.OnMount)
	closeNewProj := func() {
		cancelCreate()
		p.OnClose()
	}
	clearErr := func(fn func(string)) func(string) {
		return func(v string) {
			if errMsg != "" {
				setErrMsg("")
			}
			fn(v)
		}
	}

	submit := func() {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.Projects == nil {
			return
		}
		n := strings.TrimSpace(name)
		if n == "" {
			setErrMsg("Name is required")
			return
		}
		var dirList []string
		for _, ln := range strings.Split(folders, "\n") {
			if ln = boardLocalPath(strings.TrimSpace(ln)); ln != "" {
				dirList = append(dirList, ln)
			}
		}
		setBusy(true)
		setErrMsg("")
		cancelCreate()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Projects.Create(bg, &projectsv1.CreateRequest{
				Name:        n,
				Slug:        strings.TrimSpace(slug),
				Description: strings.TrimSpace(desc),
				Folders:     dirList,
				Board:       board,
				Use:         use,
				Session:     p.Runtime.ActiveSessionID(),
				Archived:    true,
				RequestId:   rand.Text(),
			})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if resp.GetList() != nil && p.OnList != nil {
				p.OnList(resp.GetList())
			}
			if p.OnNotice != nil {
				p.OnNotice(cmp.Or(resp.GetMessage(), "Created project "+n))
			}
			if p.OnReload != nil {
				p.OnReload()
			}
			p.OnClose()
		}()
	}

	boardOpts := []component.Choice[string]{{Item: component.Item{ID: "none", Label: "None"}, Value: ""}}
	for _, b := range p.Boards {
		boardOpts = append(boardOpts, component.Choice[string]{
			Item:  component.Item{ID: b.GetSlug(), Label: cmp.Or(b.GetName(), b.GetSlug())},
			Value: b.GetSlug(),
		})
	}
	createLbl := "Create project"
	if busy {
		createLbl = "Creating..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "proj-new-dialog",
		Title:      "New project",
		MaxWidth:   68,
		Height:     boardCompactHeight(p.Viewport, 34),
		OnClose:    closeNewProj,
		FooterLeft: boardFormErr(t, errMsg),
		Actions: []element.Node{
			kit.SecondaryBtn("proj-form-cancel", "Cancel", style.ToneAuto, closeNewProj),
			kit.PrimaryBtn("proj-form-submit", createLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		projectInput(t, "proj-form-name", "Name", "API service", name, clearErr(setName), true, submit),
		projectInput(t, "proj-form-slug", "Slug (optional)", "Derived from name", slug, clearErr(setSlug), false, submit),
		boardField(t, "Description (optional)", boardAutoTextArea("proj-form-desc", desc, clearErr(setDesc), "Short summary...", 1, 5, false, busy, true, false, nil)),
		boardField(t, "Folders, one per line (first is main)", boardAutoTextArea("proj-form-folders", folders, clearErr(setFolders), "/path/to/repo", 2, 6, false, busy, true, false, nil)),
		boardField(t, "Bind task board (optional)", boardSelect("proj-form-board", board, setBoard, boardOpts, style.Full)),
		kit.SettingRow(t, "Set as active default project", "", "New sessions open in this project by default", boardSwitch("proj-form-use", use, setUse), false),
	))
})

type projectDialogProps struct {
	Runtime        *rt.Runtime
	Viewport       style.Size
	Project        *projectsv1.Project
	Boards         []*projectsv1.Board
	OnClose        func()
	OnList         func(*projectsv1.ListResponse)
	OnReload       func()
	OnVerifyFolder func(string)
	OnNavigate     func(nav.Route)
	OnNotice       func(string)
}

// projectDialog shows one project's folders, sessions, boards, and settings.
var projectDialog = component.New(func(c *state.Ctx, p projectDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	proj := p.Project
	tab, setTab := state.UseState(c, "folders")
	name, setName := state.UseState(c, proj.GetName())
	desc, setDesc := state.UseState(c, proj.GetDescription())
	newPath, setNewPath := state.UseState(c, "")
	newLabel, setNewLabel := state.UseState(c, "")
	newMain, setNewMain := state.UseState(c, false)
	labelFolder, setLabelFolder := state.UseState[*projectsv1.Folder](c, nil)
	labelText, setLabelText := state.UseState(c, "")
	removeFolder, setRemoveFolder := state.UseState[*projectsv1.Folder](c, nil)
	archiveConfirm, setArchiveConfirm := state.UseState(c, false)
	deleteConfirm, setDeleteConfirm := state.UseState(c, false)
	movePickOpen, setMovePickOpen := state.UseState(c, false)
	moveSessionID, setMoveSessionID := state.UseState(c, "")
	factsFolder, setFactsFolder := state.UseState(c, "")
	facts, setFacts := state.UseState[*projectsv1.FactsResponse](c, nil)
	branch, setBranch := state.UseState(c, "")

	state.UseEffect(c, func() state.Cleanup {
		setName(proj.GetName())
		setDesc(proj.GetDescription())
		return nil
	}, state.On(proj.GetId(), proj.GetName(), proj.GetDescription()))

	inspectFolder := factsFolder
	validFolder := false
	for _, f := range proj.GetFolders() {
		if f.GetPath() == inspectFolder {
			validFolder = true
			break
		}
	}
	if !validFolder {
		inspectFolder = ""
		if len(proj.GetFolders()) > 0 {
			inspectFolder = proj.GetFolders()[0].GetPath()
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Projects == nil || inspectFolder == "" {
			setFacts(nil)
			setBranch("")
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			f, err := svcs.Projects.Facts(ctx, &projectsv1.FactsRequest{Folder: inspectFolder})
			loc, locErr := svcs.Projects.Locate(ctx, &projectsv1.LocateRequest{Folder: inspectFolder})
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				setFacts(f)
			} else {
				setFacts(nil)
			}
			if locErr == nil {
				setBranch(loc.GetBranch())
			} else {
				setBranch("")
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, inspectFolder))

	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Projects == nil {
		return nil
	}
	notice := func(msg string) {
		if p.OnNotice != nil && msg != "" {
			p.OnNotice(msg)
		}
	}
	change := func(done string, after func(), fn func(context.Context) (*projectsv1.ChangeResponse, error)) {
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := fn(bg)
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			p.OnList(resp.GetList())
			if msg := resp.GetMessage(); msg != "" {
				done = msg
			}
			notice(done)
			if after != nil {
				after()
			}
			p.OnReload()
		}()
	}
	pid := proj.GetId()

	moveSession := func(targetSID string) {
		if targetSID == "" {
			notice("Select a session first")
			return
		}
		change("Session moved to "+proj.GetName(), func() {
			p.Runtime.RefreshSessions()
			boardOpenChat(p.Runtime, p.OnNavigate, targetSID)
		}, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
			return svcs.Projects.Enter(ctx, &projectsv1.EnterRequest{
				Project:   pid,
				Session:   targetSID,
				Archived:  true,
				RequestId: rand.Text(),
			})
		})
	}

	if labelFolder != nil {
		path := labelFolder.GetPath()
		save := func() {
			setLabelFolder(nil)
			change("Label saved", nil, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
				return svcs.Projects.Label(ctx, &projectsv1.FolderRequest{
					Project: pid, Path: path, Label: strings.TrimSpace(labelText), Session: sess.SessionID, Archived: true, RequestId: rand.Text(),
				})
			})
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "proj-label-dialog",
			Title:    "Folder label",
			Subtitle: projectPath(path),
			MaxWidth: 60,
			OnClose:  func() { setLabelFolder(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("proj-label-cancel", "Cancel", style.ToneAuto, func() { setLabelFolder(nil) }),
				kit.PrimaryBtn("proj-label-save", "Save", style.Primary, save),
			},
		}, projectInput(t, "proj-label-input", "Label", "web, api, docs...", labelText, setLabelText, true, save))
	}
	if removeFolder != nil {
		path := removeFolder.GetPath()
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "proj-folder-rm-confirm",
			Title:        "Remove folder?",
			Message:      "This removes " + projectPath(path) + " from " + proj.GetName() + ". Files on disk are not deleted.",
			ConfirmLabel: "Remove",
			OnCancel:     func() { setRemoveFolder(nil) },
			OnConfirm: func() {
				setRemoveFolder(nil)
				change("Folder removed", nil, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
					return svcs.Projects.RemoveFolder(ctx, &projectsv1.FolderRequest{
						Project: pid, Path: path, Session: sess.SessionID, Archived: true, RequestId: rand.Text(),
					})
				})
			},
		})
	}
	if archiveConfirm {
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "proj-archive-confirm",
			Title:        "Archive " + proj.GetName() + "?",
			Message:      "New sessions can't start in an archived project. You can restore it later.",
			ConfirmLabel: "Archive",
			OnCancel:     func() { setArchiveConfirm(false) },
			OnConfirm: func() {
				setArchiveConfirm(false)
				change("Archived "+proj.GetName(), nil, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
					return svcs.Projects.Archive(ctx, &projectsv1.ArchiveRequest{Project: pid, Session: sess.SessionID, Archived: true, RequestId: rand.Text()})
				})
			},
		})
	}
	if deleteConfirm {
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "proj-delete-confirm",
			Title:        "Delete " + proj.GetName() + "?",
			Message:      "This permanently deletes the project. Its folders and sessions are kept.",
			ConfirmLabel: "Delete",
			OnCancel:     func() { setDeleteConfirm(false) },
			OnConfirm: func() {
				setDeleteConfirm(false)
				change("Deleted "+proj.GetName(), p.OnClose, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
					return svcs.Projects.Delete(ctx, &projectsv1.DeleteRequest{Project: pid, Session: sess.SessionID, Archived: true, RequestId: rand.Text()})
				})
			},
		})
	}
	if movePickOpen {
		var sessChoices []component.Choice[string]
		picked := moveSessionID
		for _, s := range shellSnap.Sessions {
			if picked == "" {
				picked = s.GetId()
			}
			sessChoices = append(sessChoices, component.Choice[string]{
				Item:  component.Item{ID: s.GetId(), Label: cmp.Or(s.GetTitle(), s.GetId())},
				Value: s.GetId(),
			})
		}
		var pickBody element.Node
		if len(sessChoices) == 0 {
			pickBody = component.Text("No sessions available yet. Start a chat session first.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord})
		} else {
			pickBody = boardField(t, "Session", boardSelect("proj-move-session-select", picked, setMoveSessionID, sessChoices, style.Full))
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "proj-move-session-dialog",
			Title:    "Move session to " + proj.GetName(),
			MaxWidth: 60,
			OnClose:  func() { setMovePickOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("proj-move-cancel", "Cancel", style.ToneAuto, func() { setMovePickOpen(false) }),
				kit.PrimaryBtn("proj-move-confirm", "Move session", style.Primary, func() {
					if picked == "" {
						return
					}
					setMovePickOpen(false)
					moveSession(picked)
				}),
			},
		}, pickBody)
	}

	var body []element.Node
	switch tab {
	case "sessions":
		if proj.GetArchived() {
			body = append(body, kit.EmptyState(t, "Project is archived", "Restore the project to see its sessions.", nil))
		} else {
			body = append(body, projectSessions(projectSessionsProps{
				Runtime:    p.Runtime,
				Project:    pid,
				OnNavigate: p.OnNavigate,
				OnNotice:   p.OnNotice,
			}))
		}

	case "boards":
		var rows []element.Node
		for _, b := range p.Boards {
			board := b
			title := board.GetName()
			if title == "" {
				title = board.GetSlug()
			}
			meta := ""
			if board.GetProject() != "" && board.GetProject() != pid {
				meta = "in another project"
			}
			rows = append(rows, kit.ListRow(t, title, meta, "", component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "proj-board-" + board.GetSlug(), Disabled: proj.GetArchived()},
					Value: state.Bind(board.GetProject() == pid, func(on bool) {
						target, done := "", "Unbound "+title
						if on {
							target, done = pid, "Bound "+title
						}
						change(done, nil, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
							return svcs.Projects.Bind(ctx, &projectsv1.BindRequest{
								Project: target, Board: board.GetSlug(), Session: sess.SessionID, Archived: true,
							})
						})
					}),
				},
			})))
		}
		if len(rows) == 0 {
			body = append(body, kit.EmptyState(t, "No boards", "Task boards appear here.", nil))
		} else {
			body = append(body, boardSeparateWithHairlines(t, 1, rows)...)
		}

	case "settings":
		if proj.GetArchived() {
			body = append(body,
				kit.TintPanel(t, style.Warning, 2, 0,
					component.Text("Restore this project to edit its name or description.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				),
				component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
					projectFact(t, "Name", proj.GetName()),
					projectFact(t, "Description", proj.GetDescription()),
				),
			)
		} else {
			save := func() {
				n, d := strings.TrimSpace(name), strings.TrimSpace(desc)
				if n == "" {
					notice("Name is required")
					return
				}
				change("Project saved", nil, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
					return svcs.Projects.Change(ctx, &projectsv1.ChangeRequest{
						Project: pid, Name: &n, Description: &d, Session: sess.SessionID, Archived: true,
					})
				})
			}
			body = append(body,
				projectInput(t, "proj-edit-name", "Name", "Project name...", name, setName, false, save),
				boardField(t, "Description", boardAutoTextArea("proj-edit-desc", desc, setDesc, "Short summary...", 1, 5, false, false, true, false, nil)),
				component.Row(component.Props{Width: style.Full, JustifyContent: style.End, FlexShrink: style.Off},
					kit.PrimaryBtn("proj-edit-save", "Save", style.Primary, save),
				),
			)
		}
		body = append(body, kit.Hairline(t, 1))
		if len(proj.GetFolders()) > 1 {
			var folderOpts []component.Choice[string]
			for i, f := range proj.GetFolders() {
				lbl := projectPath(f.GetPath())
				if f.GetLabel() != "" {
					lbl = f.GetLabel() + " · " + lbl
				} else if i == 0 {
					lbl += " (main)"
				}
				folderOpts = append(folderOpts, component.Choice[string]{Item: component.Item{ID: f.GetPath(), Label: lbl}, Value: f.GetPath()})
			}
			body = append(body, boardField(t, "Folder facts", boardSelect("proj-facts-folder", inspectFolder, setFactsFolder, folderOpts, style.Full)))
		}
		info := []element.Node{projectFact(t, "Slug", proj.GetSlug()), projectFact(t, "Branch", branch)}
		if facts.GetFound() {
			info = append(info,
				projectFact(t, "Root", projectPath(facts.GetRoot())),
				projectFact(t, "Manifests", strings.Join(facts.GetManifests(), ", ")),
				projectFact(t, "Packages", strings.Join(facts.GetManagers(), ", ")),
				projectFact(t, "Verify", strings.Join(facts.GetVerify(), "\n")),
				projectFact(t, "Context", strings.Join(facts.GetContextFiles(), ", ")),
			)
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, info...))

	default:
		if proj.GetArchived() {
			body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text("Restore this project to edit its folders.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
		}
		var folderRows []element.Node
		for i, f := range proj.GetFolders() {
			folder := f
			dot := t.Success
			var meta []string
			if i == 0 {
				meta = append(meta, "main")
			}
			if folder.GetLabel() != "" {
				meta = append(meta, folder.GetLabel())
			}
			if folder.GetMissing() {
				dot = t.Danger
				meta = append(meta, "missing")
			}
			var right []element.Node
			if p.OnVerifyFolder != nil && !folder.GetMissing() {
				fp := folder.GetPath()
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("proj-folder-verify-%d", i), "Verify", style.ToneAuto, func() {
					p.OnClose()
					p.OnVerifyFolder(fp)
				}))
			}
			if !proj.GetArchived() {
				rmOpt := kit.SplitOption{ID: "remove", Label: "Remove", Danger: true, DividerBefore: i > 0, Run: func() { setRemoveFolder(folder) }}
				opts := []kit.SplitOption{rmOpt}
				if i > 0 {
					opts = append([]kit.SplitOption{{ID: "main", Label: "Make main", Run: func() {
						change("Main folder changed", nil, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
							return svcs.Projects.MainFolder(ctx, &projectsv1.FolderRequest{
								Project: pid, Path: folder.GetPath(), Session: sess.SessionID, Archived: true, RequestId: rand.Text(),
							})
						})
					}}}, opts...)
				}
				right = append(right, kit.SplitButton(kit.SplitButtonProps{
					ID:    fmt.Sprintf("proj-folder-%d", i),
					Label: "Label",
					OnDefault: func() {
						setLabelText(folder.GetLabel())
						setLabelFolder(folder)
					},
					Options: opts,
				}))
			}
			folderRows = append(folderRows, kit.DotListRow(t, dot, projectPath(folder.GetPath()), strings.Join(meta, " · "), "", right...))
		}
		if len(folderRows) > 0 {
			body = append(body, boardSeparateWithHairlines(t, 1, folderRows)...)
		}
		if len(proj.GetFolders()) == 0 {
			body = append(body, kit.EmptyState(t, "No folders", "Add a folder to start sessions in this project.", nil))
		}
		if !proj.GetArchived() {
			addFolder := func() {
				path := strings.TrimSpace(newPath)
				if path == "" {
					return
				}
				change("Folder added", func() {
					setNewPath("")
					setNewLabel("")
					setNewMain(false)
				}, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
					return svcs.Projects.AddFolder(ctx, &projectsv1.FolderRequest{
						Project: pid, Path: path, Label: strings.TrimSpace(newLabel), Main: newMain, Session: sess.SessionID, Archived: true, RequestId: rand.Text(),
					})
				})
			}
			body = append(body,
				kit.Hairline(t, 1),
				component.Row(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 3, FlexBasis: style.Zero, MinWidth: style.Zero},
						projectInput(t, "proj-folder-path", "Folder", "/path/to/folder", newPath, setNewPath, false, addFolder)),
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						projectInput(t, "proj-folder-label", "Label", "Optional", newLabel, setNewLabel, false, addFolder)),
				),
				component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, JustifyContent: style.SpaceBetween, FlexShrink: style.Off},
					component.Checkbox(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "proj-folder-main", Label: "Main folder"},
							Value: state.Bind(newMain, setNewMain),
						},
					}),
					kit.SecondaryBtn("proj-folder-add", "+ Folder", style.Primary, addFolder),
				),
			)
		}
	}

	var footer element.Node
	actions := []element.Node{kit.SecondaryBtn("proj-dialog-done", "Close", style.ToneAuto, p.OnClose)}
	if proj.GetArchived() {
		footer = kit.SecondaryBtn("proj-delete", "Delete", style.Danger, func() { setDeleteConfirm(true) })
		actions = append(actions, kit.PrimaryBtn("proj-restore", "Restore", style.Primary, func() {
			change("Restored "+proj.GetName(), nil, func(ctx context.Context) (*projectsv1.ChangeResponse, error) {
				return svcs.Projects.Archive(ctx, &projectsv1.ArchiveRequest{Project: pid, Restore: true, Session: sess.SessionID, Archived: true, RequestId: rand.Text()})
			})
		}))
	} else {
		footer = kit.SecondaryBtn("proj-archive", "Archive", style.Danger, func() { setArchiveConfirm(true) })
		if sess.SessionID != "" {
			var moveOpts []kit.SplitOption
			if len(shellSnap.Sessions) > 1 {
				moveOpts = append(moveOpts, kit.SplitOption{ID: "pick", Label: "Pick another session...", Run: func() {
					setMoveSessionID(sess.SessionID)
					setMovePickOpen(true)
				}})
			}
			if len(moveOpts) > 0 {
				actions = append(actions, kit.SplitButton(kit.SplitButtonProps{
					ID:        "proj-enter",
					Label:     "Move session here",
					OnDefault: func() { moveSession(sess.SessionID) },
					Options:   moveOpts,
				}))
			} else {
				actions = append(actions, kit.PrimaryBtn("proj-enter", "Move session here", style.Primary, func() { moveSession(sess.SessionID) }))
			}
		} else if len(shellSnap.Sessions) > 0 {
			actions = append(actions, kit.PrimaryBtn("proj-enter", "Move session here", style.Primary, func() {
				setMoveSessionID(shellSnap.Sessions[0].GetId())
				setMovePickOpen(true)
			}))
		}
	}

	tabs := kit.SegmentedBar("proj-tab", []kit.SegmentOption{
		{Label: "Folders", Value: "folders"},
		{Label: "Sessions", Value: "sessions"},
		{Label: "Boards", Value: "boards"},
		{Label: "Settings", Value: "settings"},
	}, tab, setTab)
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "proj-dialog",
		Title:      proj.GetName(),
		Subtitle:   proj.GetDescription(),
		SubHeader:  tabs,
		MaxWidth:   84,
		Height:     projectDialogHeight(p.Viewport),
		OnClose:    p.OnClose,
		FooterLeft: footer,
		Actions:    actions,
	}, kit.KeyedScrollBody("proj-"+tab, false, body...))
})

type projectSessionsProps struct {
	Runtime    *rt.Runtime
	Project    string
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// projectSessions lists the sessions of one project tree node, newest first, a page at a time.
var projectSessions = component.New(func(c *state.Ctx, p projectSessionsProps) element.Node {
	t := state.Use(c, app.Theme)
	loaded, setLoaded := state.UseState(c, false)
	loadingMore, setLoadingMore := state.UseState(c, false)
	loadErr, setLoadErr := state.UseState(c, "")
	pages, setPages := state.UseState[[]*projectsv1.TreeNode](c, nil)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelLoad := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}

	load := func(prev []*projectsv1.TreeNode, cursor string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Projects == nil {
			return
		}
		if cursor != "" && loadingMore {
			return
		}
		cancelLoad()
		if cursor != "" {
			setLoadingMore(true)
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			page := int32(25)
			resp, err := svcs.Projects.Sessions(bg, &projectsv1.SessionsRequest{Project: p.Project, Page: &page, Cursor: cursor})
			if bg.Err() == context.Canceled {
				return
			}
			setLoaded(true)
			setLoadingMore(false)
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
				return
			}
			setLoadErr("")
			if node := resp.GetProject(); node != nil {
				setPages(append(append([]*projectsv1.TreeNode(nil), prev...), node))
			}
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		setLoaded(false)
		setLoadingMore(false)
		setPages(nil)
		load(nil, "")
		return func() { cancelLoad() }
	}, state.On(p.Runtime, p.Project))

	var sessRows []element.Node
	seen := map[string]bool{}
	for _, node := range pages {
		lanes := map[string]string{}
		byID := map[string]*sessionsv1.Session{}
		for _, s := range node.GetShelf() {
			byID[s.GetId()] = s
		}
		for _, repo := range node.GetRepos() {
			for _, lane := range repo.GetLanes() {
				for _, s := range lane.GetSessions() {
					lanes[s.GetId()] = lane.GetLabel()
					byID[s.GetId()] = s
				}
			}
		}
		for _, sid := range node.GetSessionIds() {
			s := byID[sid]
			if s == nil || seen[sid] {
				continue
			}
			seen[sid] = true
			title := s.GetTitle()
			if title == "" {
				title = s.GetPreview()
			}
			if title == "" {
				title = sid
			}
			meta := projectJoin(lanes[sid], projectAge(s.GetUpdated()), projectCount(s.GetMessages(), "message"))
			sessRows = append(sessRows, kit.ListRow(t, title, meta, "", kit.SecondaryBtn("proj-sess-"+sid, "Open", style.ToneAuto, func() {
				p.Runtime.OpenSession(sid)
				if p.OnNavigate != nil {
					p.OnNavigate(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
				} else if p.OnNotice != nil {
					p.OnNotice("Opened " + title)
				}
			})))
		}
	}
	rows := boardSeparateWithHairlines(t, 1, sessRows)
	if loadErr != "" {
		rows = append(rows, kit.StatusRow(t.Danger, t.Danger, loadErr))
	}
	if len(rows) == 0 {
		if !loaded {
			return kit.LoadingRow(t, "Loading sessions...")
		}
		return kit.EmptyState(t, "No sessions yet", "Sessions started in this project's folders appear here.", nil)
	}
	if len(pages) > 0 {
		if next := pages[len(pages)-1].GetCursor(); next != "" {
			lbl := "Load more"
			if loadingMore {
				lbl = "Loading..."
			}
			rows = append(rows, kit.Hairline(t, 1), kit.SecondaryBtn("proj-sess-more", lbl, style.ToneAuto, func() { load(pages, next) }))
		}
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})

type projectReposProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	Projects   []*projectsv1.Project
	OnClose    func()
	OnReload   func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// projectReposDialog lists repositories known to the server and creates projects from them.
var projectReposDialog = component.New(func(c *state.Ctx, p projectReposProps) element.Node {
	t := state.Use(c, app.Theme)
	resp, setResp := state.UseState[*projectsv1.ReposResponse](c, nil)
	busy, setBusy := state.UseState(c, true)
	creatingRoot, setCreatingRoot := state.UseState(c, "")
	filter, setFilter := state.UseState(c, "")
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	createCancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelLoad := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
		if createCancelRef.Current != nil {
			createCancelRef.Current()
			createCancelRef.Current = nil
		}
	}
	closeDialog := func() {
		cancelLoad()
		p.OnClose()
	}

	svcs := p.Runtime.Services()
	load := func(scan bool) {
		if svcs == nil || svcs.Projects == nil {
			setBusy(false)
			return
		}
		cancelLoad()
		setBusy(true)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			got, err := svcs.Projects.Repos(bg, &projectsv1.ReposRequest{Scan: scan})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setResp(got)
			if scan && p.OnNotice != nil {
				p.OnNotice("Found " + kit.Plural(len(got.GetRepos()), "repository", "repositories"))
			}
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		load(false)
		return func() { cancelLoad() }
	}, state.On(p.Runtime))

	owners := map[string]string{}
	for _, proj := range p.Projects {
		for _, f := range proj.GetFolders() {
			owners[f.GetPath()] = proj.GetName()
		}
	}
	query := strings.ToLower(strings.TrimSpace(filter))
	var rows []element.Node
	for i, r := range resp.GetRepos() {
		repo := r
		root := repo.GetRoot()
		if query != "" && !strings.Contains(strings.ToLower(repo.GetLabel()+" "+root), query) {
			continue
		}
		meta := projectAge(repo.GetActive())
		if n := repo.GetSessions(); n > 0 {
			meta = projectJoin(projectCount(n, "session"), meta)
		}
		var right []element.Node
		if owner, ok := owners[root]; ok {
			meta = projectJoin(meta, "in "+owner)
		} else {
			lbl := "+ Project"
			if creatingRoot == root {
				lbl = "Adding..."
			}
			right = append(right, kit.SecondaryBtn(fmt.Sprintf("proj-repo-add-%d", i), lbl, style.Primary, func() {
				if creatingRoot != "" {
					return
				}
				setCreatingRoot(root)
				if createCancelRef.Current != nil {
					createCancelRef.Current()
				}
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				createCancelRef.Current = cancel
				go func() {
					defer cancel()
					made, err := svcs.Projects.Create(bg, &projectsv1.CreateRequest{
						Name:      repo.GetLabel(),
						Folders:   []string{root},
						Archived:  true,
						RequestId: rand.Text(),
					})
					if bg.Err() == context.Canceled {
						return
					}
					setCreatingRoot("")
					if p.OnNotice != nil {
						if err != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if made.GetMessage() != "" {
							p.OnNotice(made.GetMessage())
						} else {
							p.OnNotice("Created project " + repo.GetLabel())
						}
					}
					p.OnReload()
				}()
			}))
		}
		rows = append(rows, kit.ListRow(t, repo.GetLabel(), meta, projectPath(root), right...))
	}
	var listRows []element.Node
	if len(rows) > 0 {
		listRows = boardSeparateWithHairlines(t, 1, rows)
	} else if !busy {
		listRows = append(listRows, kit.EmptyState(t, "No repositories found", "Scan the disk to look for git repositories.", nil))
	}
	head := []element.Node{
		projectInput(t, "proj-repo-filter", "", "Filter repositories...", filter, setFilter, true, nil),
		kit.Hairline(t, 1),
	}
	if busy {
		head = append(head, kit.LoadingRow(t, "Looking for repositories..."))
	}

	subtitle := ""
	actions := []element.Node{kit.SecondaryBtn("proj-repos-done", "Close", style.ToneAuto, closeDialog)}
	if p.OnNavigate != nil {
		actions = append(actions, kit.SecondaryBtn("proj-repos-settings", "Scan settings", style.ToneAuto, func() {
			closeDialog()
			p.OnNavigate(nav.ResolveConfigRoute("projects.roots", "projects"))
		}))
	}
	if policy := resp.GetPolicy(); policy != nil {
		if !policy.GetEnabled() {
			subtitle = "Disk scan is off in Settings"
		} else if len(policy.GetRoots()) == 0 {
			subtitle = "No scan folders in Settings"
		} else {
			var roots []string
			for _, root := range policy.GetRoots() {
				roots = append(roots, projectPath(root))
			}
			subtitle = "Scan folders: " + strings.Join(roots, ", ")
			actions = append(actions, kit.PrimaryBtn("proj-repos-scan", "Scan disk", style.Primary, func() {
				if !busy {
					load(true)
				}
			}))
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "proj-repos-dialog",
		Title:    "Repositories",
		Subtitle: subtitle,
		MaxWidth: 84,
		Height:   projectDialogHeight(p.Viewport),
		OnClose:  closeDialog,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, append(head, listRows...)...))
})

func projectDialogHeight(vp style.Size) style.Dimension {
	return style.Cells(max(min(vp.H-4, 32), 16))
}

func projectInput(t style.Theme, id, label, placeholder, value string, set func(string), focus bool, submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		kit.TextOrNil(label, style.Style{FG: t.FGSecondary}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: focus},
					Value: state.Bind(value, set),
				},
				Placeholder: placeholder,
				OnSubmit: func(string) {
					if submit != nil {
						submit()
					}
				},
			},
		}),
	)
}

func projectFact(t style.Theme, label, value string) element.Node {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return component.Row(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(11), TextWrap: style.WrapNone, FlexShrink: style.Off}),
		component.Text(value, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
	)
}

// projectPath shortens the home folder to ~.
func projectPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(os.PathSeparator)); ok {
		return "~" + string(os.PathSeparator) + rest
	}
	return path
}

// projectNode finds a project's node in the tree.
func projectNode(tree *projectsv1.TreeResponse, id string) *projectsv1.TreeNode {
	for _, n := range tree.GetProjects() {
		if n.GetId() == id {
			return n
		}
	}
	return nil
}

func projectActivity(n *projectsv1.TreeNode) string {
	if n.GetCount() == 0 {
		return ""
	}
	cost := ""
	if n.GetCost() >= 0.01 {
		cost = fmt.Sprintf("$%.2f", n.GetCost())
	}
	return projectJoin(projectCount(int64(n.GetCount()), "session"), projectAge(n.GetActive()), cost)
}

func projectCount(n int64, noun string) string {
	return kit.Plural64(n, noun, noun+"s")
}

func projectAge(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	d := time.Since(at.AsTime())
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func projectJoin(parts ...string) string {
	var out []string
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " · ")
}
