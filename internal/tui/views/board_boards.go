package views

import (
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// BoardMenuProps configures the button that opens the board dialog.
type BoardMenuProps struct {
	Runtime            *rt.Runtime
	Viewport           style.Size
	Show               bool
	Board              string
	Task               string
	Boards             *kanbanv1.BoardsResponse
	Tasks              *kanbanv1.TasksResponse
	Events             uint64
	OpenSection        string
	OnClearOpenSection func()
	OnBoard            func(string)
	OnTask             func(string)
	OnReload           func()
	OnOpenTaskDialog   func(taskDialogTarget)
	OnOpenMove         func(taskID, verb string)
	OnOpenPlan         func()
	OnNavigate         func(nav.Route)
	OnNotice           func(string)
}

// BoardMenu renders the "Board" button and its dialog with everything that concerns a whole board.
var BoardMenu = component.New(func(c *state.Ctx, p BoardMenuProps) element.Node {
	open, setOpen := state.UseState(c, false)
	initialSec, setInitialSec := state.UseState(c, "boards")

	state.UseEffect(c, func() state.Cleanup {
		if p.OpenSection != "" {
			setInitialSec(p.OpenSection)
			setOpen(true)
			if p.OnClearOpenSection != nil {
				p.OnClearOpenSection()
			}
		}
		return nil
	}, state.On(p.OpenSection))

	if !p.Show {
		return nil
	}
	btn := kit.SecondaryBtn("kanban-board-btn", "Board", style.ToneAuto, func() {
		setInitialSec("boards")
		setOpen(true)
	})
	if !open {
		return btn
	}
	return element.Fragment(btn, boardDialog(boardDialogProps{
		BoardMenuProps: p,
		InitialSection: initialSec,
		OnClose:        func() { setOpen(false) },
	}))
})

type boardDialogProps struct {
	BoardMenuProps
	InitialSection string
	OnClose        func()
}

type boardDialogData struct {
	Rev   uint64
	Tasks *kanbanv1.TasksResponse
}

// boardSectionProps is what every section of the board dialog gets.
type boardSectionProps struct {
	Runtime          *rt.Runtime
	Viewport         style.Size
	Board            string
	Task             string
	Boards           *kanbanv1.BoardsResponse
	Tasks            *kanbanv1.TasksResponse
	Events           uint64 // grows with every board event, so sections reload
	OnBoard          func(string)
	OnTask           func(string)
	OnReload         func()
	OnNavigate       func(nav.Route)
	OnCloseDialog    func()
	OnOpenTaskDialog func(taskDialogTarget)
	OnOpenMove       func(taskID, verb string)
	OnOpenPlan       func()
	OnSection        func(string)
	OnNotice         func(string)
}

var boardDialog = component.New(func(c *state.Ctx, p boardDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(boardDialogData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	section, setSection := state.UseState(c, p.InitialSection)

	state.UseEffect(c, func() state.Cleanup {
		if p.InitialSection != "" {
			setSection(p.InitialSection)
		}
		return nil
	}, state.On(p.InitialSection))

	updateData := func(fn func(*boardDialogData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	// Load unfiltered board tasks when BoardView doesn't already have them for this board.
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			if resp, err := svcs.Kanban.Tasks(bg, &kanbanv1.TasksRequest{Board: p.Board}); err == nil && bg.Err() == nil {
				updateData(func(d *boardDialogData) { d.Tasks = resp })
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board, p.Events, shellSnap.Profile))

	tasks := data.Tasks
	if tasks == nil || (p.Board != "" && tasks.GetBoard() != p.Board) {
		tasks = p.Tasks
	}

	sp := boardSectionProps{
		Runtime:  p.Runtime,
		Viewport: p.Viewport,
		Board:    p.Board,
		Task:     p.Task,
		Boards:   p.Boards,
		Tasks:    tasks,
		Events:   p.Events,
		OnBoard:  p.OnBoard,
		OnTask: func(id string) {
			if p.OnTask != nil {
				p.OnTask(id)
			}
			p.OnClose()
		},
		OnReload:         p.OnReload,
		OnNavigate:       p.OnNavigate,
		OnCloseDialog:    p.OnClose,
		OnOpenTaskDialog: p.OnOpenTaskDialog,
		OnOpenMove:       p.OnOpenMove,
		OnOpenPlan:       p.OnOpenPlan,
		OnSection:        setSection,
		OnNotice: func(msg string) {
			if p.OnNotice != nil && msg != "" {
				p.OnNotice(msg)
			}
		},
	}

	// Focused board-management modal (Swarms, Workers, Activity, and Diagnostics now live directly in Work → Swarms).
	opts := []kit.SegmentOption{
		{Label: "Boards", Value: "boards"},
		{Label: "Overview", Value: "overview"},
		{Label: "Subscriptions", Value: "subscriptions"},
	}
	if section == "workers" || section == "swarms" || section == "activity" || section == "diagnostics" {
		opts = append(opts, kit.SegmentOption{Label: strings.ToUpper(section[:1]) + section[1:], Value: section})
	}
	var tabs element.Node
	if p.Viewport.W < kit.WideFrom {
		choices := make([]component.Choice[string], 0, len(opts))
		for _, o := range opts {
			choices = append(choices, component.Choice[string]{Item: component.Item{Label: o.Label}, Value: o.Value})
		}
		tabs = boardSelect("kb-sec", section, setSection, choices, style.Full)
	} else {
		tabs = kit.SegmentedBar("kb-sec", opts, section, setSection)
	}

	var body element.Node
	switch section {
	case "overview":
		body = boardOverview(sp)
	case "activity":
		body = boardActivity(sp)
	case "workers":
		body = boardWorkers(sp)
	case "diagnostics":
		body = boardDiagnostics(sp)
	case "swarms":
		body = boardSwarms(sp)
	case "subscriptions":
		body = boardSubscriptions(sp)
	default:
		body = boardList(sp)
	}

	title := "Board"
	if tasks != nil && tasks.GetName() != "" {
		title += " · " + tasks.GetName()
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "kb-dialog",
		Title:     title,
		SubHeader: tabs,
		MaxWidth:  108,
		Height:    boardModalHeight(p.Viewport, 38),
		OnClose:   p.OnClose,
	}, kit.KeyedScrollBody("kb-"+section, false, body))
})

// boardField renders a form label above its control.
func boardField(t style.Theme, label string, control element.Node) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary}),
		control,
	)
}

// boardInput renders a full-width text input for the board dialogs.
func boardInput(id, value string, set func(string), placeholder string, autoFocus bool, submit func()) element.Node {
	field := component.TextField{
		Field: component.Field[string]{
			Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: autoFocus},
			Value: state.Bind(value, set),
		},
		Placeholder: placeholder,
	}
	if submit != nil {
		field.OnSubmit = func(string) { submit() }
	}
	return component.Input(component.InputProps{TextField: field})
}

func boardSelect(id, value string, set func(string), choices []component.Choice[string], width style.Dimension) element.Node {
	return kit.MarkTall(component.Select(component.SelectProps[string]{
		Field: component.Field[string]{
			Props: component.Props{ID: id, Width: width},
			Value: state.Bind(value, set),
		},
		Choices: component.Choices[string]{Options: choices},
	}))
}

func boardSwitch(id string, on bool, set func(bool)) element.Node {
	return component.Switch(component.ToggleProps{
		Field: component.Field[bool]{
			Props: component.Props{ID: id},
			Value: state.Bind(on, set),
		},
	})
}

func boardErr(t style.Theme, msg string) element.Node {
	if msg == "" {
		return nil
	}
	return kit.TintPanel(t, style.Danger, 2, 0, component.Text(msg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
}

// boardMeta is the quiet second line of a row whose title can wrap.
func boardMeta(t style.Theme, meta string) []element.Node {
	return []element.Node{component.Text(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord})}
}

// boardFormErr renders a form error beside the dialog buttons, where it stays visible while the form scrolls.
func boardFormErr(t style.Theme, msg string) element.Node {
	return kit.TextOrNil(msg, style.Style{FG: t.Danger, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord})
}

// boardFacts renders label and value pairs in two columns, omitting empty values.
func boardFacts(t style.Theme, pairs ...[2]string) element.Node {
	var lines []element.Node
	for _, kv := range pairs {
		if strings.TrimSpace(kv[1]) == "" {
			continue
		}
		lines = append(lines, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
			component.Text(kv[0], style.Style{FG: t.FGSecondary, Width: style.Cells(18), TextWrap: style.WrapWord, FlexShrink: style.Off}),
			component.Text(kv[1], style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
		))
	}
	if len(lines) == 0 {
		return nil
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...)
}

func boardCount(n int, noun string) string {
	return kit.Plural(n, noun, noun+"s")
}

// boardStatuses lists the counted statuses in column order with the column labels.
func boardStatuses(tasks *kanbanv1.TasksResponse, counts map[string]int32) [][2]string {
	var out [][2]string
	seen := map[string]bool{}
	add := func(key, label string) {
		if n := counts[key]; n > 0 && !seen[key] {
			out = append(out, [2]string{label, strconv.Itoa(int(n))})
		}
		seen[key] = true
	}
	for _, col := range tasks.GetColumns() {
		add(col.GetKey(), col.GetLabel())
	}
	rest := make([]string, 0, len(counts))
	for key := range counts {
		if key != "" {
			rest = append(rest, key)
		}
	}
	slices.Sort(rest)
	for _, key := range rest {
		add(key, strings.ToUpper(key[:1])+key[1:])
	}
	return out
}

// boardList lists every board, archived ones included, with its actions.
var boardList = component.New(func(c *state.Ctx, p boardSectionProps) element.Node {
	t := state.Use(c, app.Theme)
	editing, setEditing := state.UseState[*kanbanv1.Board](c, nil)
	exporting, setExporting := state.UseState[*kanbanv1.Board](c, nil)
	removing, setRemoving := state.UseState[*kanbanv1.Board](c, nil)
	importing, setImporting := state.UseState(c, false)

	svcs := p.Runtime.Services()
	call := func(fn func(context.Context) (*kanbanv1.BoardsResponse, error)) {
		if svcs == nil || svcs.Kanban == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := fn(bg)
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			p.OnNotice(resp.GetMessage())
		}()
	}

	rows := []element.Node{
		kit.SectionHead(t, "Boards", "New tasks go to the default board",
			kit.SecondaryBtn("kb-import", "Import", style.ToneAuto, func() { setImporting(true) }),
			kit.PrimaryBtn("kb-new", "+ New board", style.Primary, func() { setEditing(&kanbanv1.Board{}) }),
		),
	}
	if p.Boards == nil {
		rows = append(rows, kit.LoadingRow(t, "Loading boards..."))
	} else {
		var active, archived []element.Node
		for _, b := range p.Boards.GetBoards() {
			brd := b
			name := brd.GetName()
			if name == "" {
				name = brd.GetSlug()
			}
			slug := brd.GetSlug()
			if brd.GetArchived() {
				archMeta := ""
				if !strings.EqualFold(slug, name) {
					archMeta = slug
				}
				archived = append(archived, kit.ListRow(t, name, archMeta, brd.GetDescription(),
					kit.SecondaryBtn("kb-restore-"+slug, "Restore", style.Primary, func() {
						call(func(bg context.Context) (*kanbanv1.BoardsResponse, error) {
							return svcs.Kanban.SaveBoard(bg, &kanbanv1.SaveBoardRequest{Slug: slug, Create: true, RequestId: rand.Text()})
						})
					}),
					kit.SecondaryBtn("kb-delete-"+slug, "Delete", style.Danger, func() { setRemoving(brd) }),
				))
				continue
			}
			dot := t.FGDisabled
			var metaParts []string
			if brd.GetCurrent() {
				dot = t.Success
				metaParts = append(metaParts, "default")
			}
			metaParts = append(metaParts, boardCount(int(brd.GetTotal()), "task"))
			if brd.GetProjectName() != "" {
				metaParts = append(metaParts, brd.GetProjectName())
			}
			meta := strings.Join(metaParts, " · ")
			menu := []kit.SplitOption{}
			if !brd.GetCurrent() {
				menu = append(menu, kit.SplitOption{ID: "use", Label: "Set as default", Run: func() {
					call(func(bg context.Context) (*kanbanv1.BoardsResponse, error) {
						return svcs.Kanban.UseBoard(bg, &kanbanv1.UseBoardRequest{Slug: slug})
					})
				}})
			}
			label, run := "Open", func() {
				if p.OnBoard != nil {
					p.OnBoard(slug)
				}
			}
			if slug == p.Board {
				label, run = "Edit", func() { setEditing(brd) }
			} else {
				menu = append(menu, kit.SplitOption{ID: "edit", Label: "Edit", Run: func() { setEditing(brd) }})
			}
			menu = append(menu, kit.SplitOption{ID: "export", Label: "Export", Run: func() { setExporting(brd) }})
			if slug != "default" {
				menu = append(menu, kit.SplitOption{ID: "archive", Label: "Archive", DividerBefore: true, Danger: true, Run: func() { setRemoving(brd) }})
			}
			active = append(active, kit.DotListRow(t, dot, name, meta, brd.GetDescription(), kit.SplitButton(kit.SplitButtonProps{
				ID:        "kb-row-" + slug,
				Label:     label,
				OnDefault: run,
				Options:   menu,
			})))
		}
		if card := kit.GroupCard(t, "", "", nil, active...); card != nil {
			rows = append(rows, card)
		}
		if card := kit.GroupCard(t, "Archived", "", nil, archived...); card != nil {
			rows = append(rows, card)
		}
	}

	if editing != nil {
		rows = append(rows, boardForm(boardFormProps{
			Runtime:  p.Runtime,
			Viewport: p.Viewport,
			Board:    editing,
			Projects: p.Boards.GetProjects(),
			OnClose:  func() { setEditing(nil) },
			OnNotice: p.OnNotice,
		}))
	}
	if exporting != nil {
		rows = append(rows, boardExport(boardExportProps{Runtime: p.Runtime, Viewport: p.Viewport, Board: exporting, OnClose: func() { setExporting(nil) }}))
	}
	if importing {
		rows = append(rows, boardImport(boardImportProps{Runtime: p.Runtime, Viewport: p.Viewport, OnBoard: p.OnBoard, OnNotice: p.OnNotice, OnClose: func() { setImporting(false) }}))
	}
	if removing != nil {
		brd := removing
		name := brd.GetName()
		if name == "" {
			name = brd.GetSlug()
		}
		verb, msg := "Archive", "Tasks on this board pause until it is restored."
		if brd.GetArchived() {
			verb, msg = "Delete", "This permanently deletes the board with its tasks, comments, and attachments."
		}
		rows = append(rows, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "kb-remove-confirm",
			Title:        verb + " " + name + "?",
			Message:      msg,
			ConfirmLabel: verb,
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setRemoving(nil) },
			OnConfirm: func() {
				setRemoving(nil)
				call(func(bg context.Context) (*kanbanv1.BoardsResponse, error) {
					resp, err := svcs.Kanban.RemoveBoard(bg, &kanbanv1.RemoveBoardRequest{Slug: brd.GetSlug(), Delete: brd.GetArchived(), RequestId: rand.Text()})
					// The view cannot stay on a board that is gone.
					if err == nil && brd.GetSlug() == p.Board && p.OnBoard != nil {
						p.OnBoard(resp.GetCurrent())
					}
					return resp, err
				})
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})

type boardFormProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	Board    *kanbanv1.Board
	Projects []*kanbanv1.Project
	OnClose  func()
	OnNotice func(string)
}

// boardForm creates a board, or edits one that has a slug.
var boardForm = component.New(func(c *state.Ctx, p boardFormProps) element.Node {
	t := state.Use(c, app.Theme)
	b := p.Board
	isNew := b.GetSlug() == ""
	oldFolders := strings.Join(b.GetWritable(), "\n")
	name, setName := state.UseState(c, b.GetName())
	slug, setSlug := state.UseState(c, "")
	about, setAbout := state.UseState(c, b.GetDescription())
	project, setProject := state.UseState(c, b.GetProject())
	workdir, setWorkdir := state.UseState(c, b.GetWorkdir())
	folders, setFolders := state.UseState(c, oldFolders)
	use, setUse := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelSubmit := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelSubmit() }
	}, state.OnMount)

	closeForm := func() {
		cancelSubmit()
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

	autoSlug := strings.Trim(strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "-"), "-")

	submit := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil || busy {
			return
		}
		req := &kanbanv1.SaveBoardRequest{Slug: b.GetSlug(), Create: isNew, Use: use, RequestId: rand.Text()}
		if isNew {
			req.Slug = strings.TrimSpace(slug)
			if req.Slug == "" {
				req.Slug = autoSlug
			}
			if req.Slug == "" {
				setErrMsg("Name is required")
				return
			}
		}
		// Unset fields keep what the board has, so only changes are sent.
		changed := func(value, old string) *string {
			value = strings.TrimSpace(value)
			if value == old {
				return nil
			}
			return &value
		}
		req.Name = changed(name, b.GetName())
		req.Description = changed(about, b.GetDescription())
		req.Workdir = changed(workdir, b.GetWorkdir())
		req.Project = changed(project, b.GetProject())
		if strings.TrimSpace(folders) != oldFolders {
			req.Writable = &kanbanv1.Folders{}
			for _, line := range strings.Split(folders, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					req.Writable.Folders = append(req.Writable.Folders, line)
				}
			}
		}
		setBusy(true)
		setErrMsg("")
		cancelSubmit()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.SaveBoard(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			p.OnNotice(resp.GetMessage())
			p.OnClose()
		}()
	}

	projects := []component.Choice[string]{{Item: component.Item{ID: "none", Label: "None"}, Value: ""}}
	known := b.GetProject() == ""
	for _, pr := range p.Projects {
		projects = append(projects, component.Choice[string]{Item: component.Item{ID: pr.GetId(), Label: pr.GetName()}, Value: pr.GetId()})
		known = known || pr.GetId() == b.GetProject()
	}
	if !known {
		projects = append(projects, component.Choice[string]{Item: component.Item{ID: b.GetProject(), Label: b.GetProjectName()}, Value: b.GetProject()})
	}

	title, save := "Edit "+b.GetName(), "Save"
	if isNew {
		title, save = "New board", "Create"
	} else if b.GetName() == "" {
		title = "Edit " + b.GetSlug()
	}
	body := []element.Node{boardField(t, "Name", boardInput("kb-form-name", name, clearErr(setName), "Release work", true, submit))}
	if isNew {
		hint := autoSlug
		if hint == "" {
			hint = "release-work"
		}
		body = append(body, boardField(t, "Slug (optional)", boardInput("kb-form-slug", slug, clearErr(setSlug), hint, false, submit)))
	}
	body = append(body,
		boardField(t, "Description", boardAutoTextArea("kb-form-about", about, clearErr(setAbout), "What this board tracks...", 1, 5, false, busy, true, false, nil)),
		boardField(t, "Project", boardSelect("kb-form-project", project, setProject, projects, style.Full)),
		boardField(t, "Repository for worktrees", boardInput("kb-form-workdir", workdir, clearErr(setWorkdir), "/path/on/server", false, submit)),
		boardField(t, "Writable folders, one per line", boardAutoTextArea("kb-form-folders", folders, clearErr(setFolders), "/path/on/server", 2, 6, false, busy, true, false, nil)),
	)
	if !b.GetCurrent() {
		body = append(body, kit.SettingRow(t, "Default board", "", "", boardSwitch("kb-form-use", use, setUse), false))
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "kb-form",
		Title:      title,
		MaxWidth:   64,
		Height:     boardCompactHeight(p.Viewport, 36),
		OnClose:    closeForm,
		FooterLeft: boardFormErr(t, errMsg),
		Actions: []element.Node{
			kit.SecondaryBtn("kb-form-cancel", "Cancel", style.ToneAuto, closeForm),
			kit.PrimaryBtn("kb-form-save", save, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type boardOverviewData struct {
	Rev       uint64
	Show      *kanbanv1.ShowBoardResponse
	Stats     *kanbanv1.StatsResponse
	Assignees []*kanbanv1.Assignee
	Fix       *kanbanv1.RepairResponse
	Swept     string
	Err       string
}

// boardOverview shows one board's settings, task counts and maintenance.
var boardOverview = component.New(func(c *state.Ctx, p boardSectionProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(boardOverviewData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	opCancelRef := state.UseRef[context.CancelFunc](c, nil)
	data := state.Use(c, storeRef.Current)
	busy, setBusy := state.UseState(c, "")
	eventDays, setEventDays := state.UseState(c, "30")
	logDays, setLogDays := state.UseState(c, "30")
	gcConfirm, setGcConfirm := state.UseState(c, false)

	updateData := func(fn func(*boardOverviewData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	cancelOp := func() {
		if opCancelRef.Current != nil {
			opCancelRef.Current()
			opCancelRef.Current = nil
		}
	}

	svcs := p.Runtime.Services()
	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			show, err := svcs.Kanban.ShowBoard(bg, &kanbanv1.ShowBoardRequest{Slug: p.Board})
			var stats *kanbanv1.StatsResponse
			var assignees *kanbanv1.AssigneesResponse
			if err == nil {
				stats, err = svcs.Kanban.Stats(bg, &kanbanv1.StatsRequest{Board: p.Board})
				assignees, _ = svcs.Kanban.Assignees(bg, &kanbanv1.AssigneesRequest{Board: p.Board})
			}
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *boardOverviewData) {
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				} else {
					d.Err = ""
				}
				if show != nil {
					d.Show = show
				}
				if stats != nil {
					d.Stats = stats
				}
				if assignees != nil {
					d.Assignees = assignees.GetAssignees()
				}
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board, p.Events, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		cancelOp()
		setBusy("")
		updateData(func(d *boardOverviewData) { d.Fix, d.Swept = nil, "" })
		return func() { cancelOp() }
	}, state.On(p.Board, shellSnap.Profile))

	days := func(text string) (int32, bool) {
		n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 32)
		return int32(n), err == nil && n >= 0
	}
	askClean := func() {
		_, okEvents := days(eventDays)
		_, okLogs := days(logDays)
		if !okEvents || !okLogs {
			p.OnNotice("Days must be 0 or more")
			return
		}
		setGcConfirm(true)
	}
	clean := func() {
		setGcConfirm(false)
		if svcs == nil || svcs.Kanban == nil || busy != "" {
			return
		}
		events, _ := days(eventDays)
		logs, _ := days(logDays)
		boardSlug := p.Board
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
		opCancelRef.Current = cancel
		setBusy("gc")
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Gc(bg, &kanbanv1.GcRequest{Board: boardSlug, EventDays: &events, LogDays: &logs, RequestId: rand.Text()})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy("")
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			updateData(func(d *boardOverviewData) { d.Swept = boardFormatGCMessage(resp.GetMessage()) })
		}()
	}
	repair := func() {
		if svcs == nil || svcs.Kanban == nil || busy != "" {
			return
		}
		boardSlug := p.Board
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
		opCancelRef.Current = cancel
		setBusy("repair")
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Repair(bg, &kanbanv1.RepairRequest{Board: boardSlug, RequestId: rand.Text()})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy("")
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			updateData(func(d *boardOverviewData) { d.Fix = resp })
		}()
	}

	var rows []element.Node
	if n := boardErr(t, data.Err); n != nil {
		rows = append(rows, n)
	}
	if data.Show == nil {
		if data.Err == "" {
			rows = append(rows, kit.LoadingRow(t, "Loading board..."))
		}
	} else {
		b := data.Show.GetBoard()
		created := ""
		if at := b.GetCreated(); at != nil {
			created = at.AsTime().Local().Format("2006-01-02 15:04")
		}
		var detailsAct element.Node
		if p.OnNavigate != nil {
			detailsAct = kit.SecondaryBtn("kb-overview-settings", "Settings", style.ToneAuto, func() {
				if p.OnCloseDialog != nil {
					p.OnCloseDialog()
				}
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: "kanban"})
			})
		}
		rows = append(rows, kit.GroupCard(t, "Details", "", detailsAct, boardFacts(t,
			[2]string{"Slug", b.GetSlug()},
			[2]string{"Description", b.GetDescription()},
			[2]string{"Project", b.GetProjectName()},
			[2]string{"Repository", b.GetWorkdir()},
			[2]string{"Writable folders", strings.Join(b.GetWritable(), "\n")},
			[2]string{"Created", created},
			[2]string{"Database", b.GetFile()},
		)))

		counts := boardStatuses(p.Tasks, data.Show.GetCounts())
		if sec := data.Stats.GetOldestReadySeconds(); sec > 0 {
			counts = append(counts, [2]string{"Oldest ready", kit.FormatDurationShort(time.Duration(sec) * time.Second)})
		}
		var planAct element.Node
		if data.Show.GetCounts()["triage"] > 0 && p.OnOpenPlan != nil {
			planAct = kit.SecondaryBtn("kb-overview-plan", "Plan triage", style.ToneAuto, func() {
				if p.OnCloseDialog != nil {
					p.OnCloseDialog()
				}
				p.OnOpenPlan()
			})
		}
		if len(counts) == 0 {
			rows = append(rows, kit.GroupCard(t, "Tasks", "", planAct, component.Text("No tasks yet", style.Style{FG: t.FGSecondary})))
		} else {
			rows = append(rows, kit.GroupCard(t, "Tasks", "", planAct, boardFacts(t, counts...)))
		}

		onDisk := map[string]bool{}
		for _, a := range data.Assignees {
			onDisk[a.GetName()] = a.GetOnDisk()
		}
		var who [][2]string
		names := make([]string, 0, len(data.Stats.GetByAssignee()))
		for name := range data.Stats.GetByAssignee() {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			var parts []string
			if ok, known := onDisk[name]; known && !ok {
				parts = append(parts, "missing profile")
			}
			for _, kv := range boardStatuses(p.Tasks, data.Stats.GetByAssignee()[name].GetCounts()) {
				parts = append(parts, kv[1]+" "+strings.ToLower(kv[0]))
			}
			who = append(who, [2]string{name, strings.Join(parts, " · ")})
		}
		if card := kit.GroupCard(t, "Assignees", "", nil, boardFacts(t, who...)); len(who) > 0 && card != nil {
			rows = append(rows, card)
		}
	}

	dayInput := func(id, label, value string, set func(string)) element.Node {
		return component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
			component.Input(component.InputProps{TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: id, Width: style.Cells(9), Material: style.Panel, Elevation: style.Flat},
					Value: state.Bind(value, set),
				},
				MaxLength: 5,
				OnSubmit:  func(string) { askClean() },
			}}),
		)
	}
	cleanLbl, checkLbl := "Clean up", "Check"
	if busy == "gc" {
		cleanLbl = "Cleaning..."
	}
	if busy == "repair" {
		checkLbl = "Checking..."
	}
	var swept element.Node
	if data.Swept != "" {
		swept = kit.StatusRow(t.Success, t.FG, data.Swept)
	}
	maintenance := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			kit.ListRow(t, "Clean up", "", "Removes workspaces of archived tasks, plus old events and logs",
				kit.SecondaryBtn("kb-gc", cleanLbl, style.Danger, askClean)),
			component.Row(component.Props{Gap: 3, FlexWrap: style.On, FlexShrink: style.Off},
				dayInput("kb-gc-events", "Event days", eventDays, setEventDays),
				dayInput("kb-gc-logs", "Log days", logDays, setLogDays),
			),
			swept,
		),
		kit.ListRow(t, "Database", "", "Checks the database and rebuilds damaged indexes",
			kit.SecondaryBtn("kb-repair", checkLbl, style.ToneAuto, repair)),
	}
	if fix := data.Fix; fix != nil {
		dot := t.Danger
		switch fix.GetStatus() {
		case "ok", "repaired":
			dot = t.Success
		case "missing":
			dot = t.Warning
		}
		maintenance = append(maintenance, kit.StatusRow(dot, t.FG, fix.GetMessage()))
		var fixFacts [][2]string
		if fix.GetBackup() != "" {
			fixFacts = append(fixFacts, [2]string{"Backup", projectPath(fix.GetBackup())})
		}
		if len(fix.GetReindexed()) > 0 {
			fixFacts = append(fixFacts, [2]string{"Reindexed", strings.Join(fix.GetReindexed(), ", ")})
		}
		if len(fix.GetMessages()) > 0 {
			fixFacts = append(fixFacts, [2]string{"Before repair", strings.Join(fix.GetMessages(), "; ")})
		}
		if len(fix.GetAfter()) > 0 {
			fixFacts = append(fixFacts, [2]string{"After repair", strings.Join(fix.GetAfter(), "; ")})
		}
		if f := boardFacts(t, fixFacts...); f != nil {
			maintenance = append(maintenance, f)
		}
	}
	rows = append(rows, kit.GroupCard(t, "Maintenance", "", nil, maintenance...))

	if gcConfirm {
		rows = append(rows, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "kb-gc-confirm",
			Title:        "Clean up this board?",
			Message:      "Delete archived task workspaces and logs older than the retention window.",
			ConfirmLabel: "Clean up",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setGcConfirm(false) },
			OnConfirm:    clean,
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})
