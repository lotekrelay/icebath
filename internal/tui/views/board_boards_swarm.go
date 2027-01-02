package views

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	messagingv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// boardSwarms lists the board's swarms and creates new ones.
var boardSwarms = component.New(func(c *state.Ctx, p boardSectionProps) element.Node {
	t := state.Use(c, app.Theme)
	creating, setCreating := state.UseState(c, false)
	reading, setReading := state.UseState[*kanbanv1.Row](c, nil)

	var rows []element.Node
	newSwarmBtn := kit.PrimaryBtn("kb-swarm-new", "+ New swarm", style.Primary, func() { setCreating(true) })
	if !p.HideHead {
		rows = append(rows, kit.SectionHead(t, "Active swarms", "Run parallel workers, verify results, and combine output", newSwarmBtn))
	} else {
		rows = append(rows, component.Row(component.Props{Width: style.Full, JustifyContent: style.End, AlignItems: style.Center, FlexShrink: style.Off}, newSwarmBtn))
	}
	var found []element.Node
	for _, tk := range p.Tasks.GetTasks() {
		if tk.GetRole() != "swarm_root" {
			continue
		}
		root := tk
		meta := root.GetId() + " · " + root.GetStatus()
		if n := root.GetChildren(); n > 0 {
			meta += " · " + kit.Plural(int(n), "child", "children")
		}
		if root.GetCreated() != nil {
			meta += " · " + boardAgo(root.GetCreated().AsTime())
		}
		found = append(found, kit.AlignedListRow(t, root.GetTitle(), "", "", boardMeta(t, meta), 0,
			kit.SecondaryBtn("kb-swarm-board-"+root.GetId(), "Shared notes", style.ToneAuto, func() { setReading(root) }),
			kit.SecondaryBtn("kb-swarm-open-"+root.GetId(), "Open task", style.ToneAuto, func() { p.OnTask(root.GetId()) }),
		))
	}
	switch {
	case p.Tasks == nil:
		rows = append(rows, kit.LoadingRow(t, "Loading swarms..."))
	case len(found) == 0:
		rows = append(rows, kit.EmptyState(t, "No swarms yet", "A swarm splits one goal across several workers.", nil))
	default:
		rows = append(rows, kit.GroupCard(t, "", "", nil, found...))
	}
	if creating {
		rows = append(rows, boardSwarmForm(boardSwarmFormProps{boardSectionProps: p, OnClose: func() { setCreating(false) }}))
	}
	if reading != nil {
		rows = append(rows, boardBlackboard(boardBlackboardProps{boardSectionProps: p, Root: reading, OnClose: func() { setReading(nil) }}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})

type boardSwarmWorker struct {
	Key      int
	Profile  string
	Title    string
	Body     string
	Priority string
	Limit    string
	Skills   []string
}

type boardSwarmFormProps struct {
	boardSectionProps
	OnClose func()
}

// boardSwarmForm creates a swarm from a goal and a list of workers.
var boardSwarmForm = component.New(func(c *state.Ctx, p boardSwarmFormProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	names := p.Tasks.GetAssignees()
	first := ""
	if len(names) > 0 {
		first = names[0]
	}
	if slices.Contains(names, shellSnap.Profile) {
		first = shellSnap.Profile
	}
	goal, setGoal := state.UseState(c, "")
	title, setTitle := state.UseState(c, "")
	workers, setWorkers := state.UseState(c, []boardSwarmWorker{{Key: 1, Profile: first}, {Key: 2, Profile: first}})
	verifier, setVerifier := state.UseState(c, first)
	synthesizer, setSynthesizer := state.UseState(c, first)
	project, setProject := state.UseState(c, "")
	priority, setPriority := state.UseState(c, "")
	advanced, setAdvanced := state.UseState(c, false)
	workspace, setWorkspace := state.UseState(c, "")
	folder, setFolder := state.UseState(c, "")
	branch, setBranch := state.UseState(c, "")
	effort, setEffort := state.UseState(c, "")
	tenant, setTenant := state.UseState(c, "")
	creator, setCreator := state.UseState(c, "")
	swarmKey, setSwarmKey := state.UseState(c, "")
	efforts, setEfforts := state.UseState[[]component.Choice[string]](c, nil)
	skills, setSkills := state.UseState[map[string][]component.Choice[string]](c, nil)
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

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if !advanced || svcs == nil || svcs.Config == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: "agent.reasoning_effort"})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			var levels []component.Choice[string]
			for _, o := range resp.GetSetting().GetOptions() {
				if o.GetValue() != "" {
					levels = append(levels, component.Choice[string]{Item: component.Item{ID: o.GetValue(), Label: o.GetTitle()}, Value: o.GetValue()})
				}
			}
			setEfforts(levels)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, advanced))

	var staff []string
	for _, w := range workers {
		if w.Profile != "" && !slices.Contains(staff, w.Profile) {
			staff = append(staff, w.Profile)
		}
	}
	slices.Sort(staff)
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if !advanced || svcs == nil || svcs.Skills == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			next := map[string][]component.Choice[string]{}
			for _, name := range staff {
				resp, err := svcs.Skills.List(bg, &skillsv1.ListRequest{Scope: &skillsv1.Scope{Profile: name}})
				if bg.Err() == context.Canceled {
					return
				}
				if err != nil {
					setErrMsg(rt.DescribeError(err).Message)
					continue
				}
				for _, sk := range resp.GetSkills() {
					// Board workers run on the "kanban" surface.
					if sk.GetEnabled() && !slices.Contains(sk.GetDisabledOn(), "kanban") {
						next[name] = append(next[name], component.Choice[string]{Item: component.Item{ID: sk.GetName(), Label: sk.GetName()}, Value: sk.GetName()})
					}
				}
			}
			setSkills(next)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, advanced, strings.Join(staff, "\n")))

	submit := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil || busy {
			return
		}
		rankOf := func(text string) (int32, bool) {
			if text = strings.TrimSpace(text); text == "" {
				return 0, true
			}
			n, err := strconv.ParseInt(text, 10, 32)
			return int32(n), err == nil
		}
		rank, ok := rankOf(priority)
		if !ok {
			setErrMsg("Priority must be a number")
			return
		}
		req := &kanbanv1.SwarmRequest{
			Board:       p.Board,
			Goal:        strings.TrimSpace(goal),
			Title:       strings.TrimSpace(title),
			Verifier:    verifier,
			Synthesizer: synthesizer,
			Project:     project,
			Priority:    rank,
			Workspace:   workspace,
			Effort:      effort,
			Tenant:      strings.TrimSpace(tenant),
			CreatedBy:   strings.TrimSpace(creator),
			Key:         strings.TrimSpace(swarmKey),
			RequestId:   rand.Text(),
		}
		if path := strings.TrimSpace(folder); path != "" && (workspace == "worktree" || workspace == "dir") {
			req.Workspace += ":" + path
		}
		if workspace == "worktree" {
			req.Branch = strings.TrimSpace(branch)
		}
		for _, w := range workers {
			if strings.TrimSpace(w.Title) == "" && strings.TrimSpace(w.Body) == "" {
				continue
			}
			workerRank, ok := rankOf(w.Priority)
			if !ok {
				setErrMsg("Priority must be a number")
				return
			}
			var limit time.Duration
			if text := strings.TrimSpace(w.Limit); text != "" {
				d, err := time.ParseDuration(text)
				if err != nil || d < time.Second {
					setErrMsg("Time limit must be a duration such as 30m or 2h")
					return
				}
				limit = d
			}
			req.Workers = append(req.Workers, &kanbanv1.SwarmWorker{
				Profile:           w.Profile,
				Title:             strings.TrimSpace(w.Title),
				Body:              strings.TrimSpace(w.Body),
				Skills:            w.Skills,
				Priority:          workerRank,
				MaxRuntimeSeconds: int64(limit / time.Second),
			})
		}
		setBusy(true)
		setErrMsg("")
		cancelSubmit()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Swarm(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			msg := fmt.Sprintf("Created swarm %s with %s", resp.GetRoot(), boardCount(len(resp.GetWorkers()), "worker"))
			// A key in use returns the swarm that has it.
			if slices.ContainsFunc(p.Tasks.GetTasks(), func(tk *kanbanv1.Row) bool { return tk.GetId() == resp.GetRoot() }) {
				msg = "Swarm " + resp.GetRoot() + " already uses this key"
			}
			p.OnNotice(msg)
			p.OnClose()
		}()
	}

	profiles := make([]component.Choice[string], 0, len(names))
	for _, n := range names {
		profiles = append(profiles, component.Choice[string]{Item: component.Item{Label: n}, Value: n})
	}
	projects := []component.Choice[string]{
		{Item: component.Item{ID: "default", Label: "Board default"}, Value: ""},
		{Item: component.Item{ID: "none", Label: "None"}, Value: "none"},
	}
	for _, pr := range p.Tasks.GetProjects() {
		projects = append(projects, component.Choice[string]{Item: component.Item{ID: pr.GetId(), Label: pr.GetName()}, Value: pr.GetId()})
	}

	change := func(key int, fn func(*boardSwarmWorker)) {
		if errMsg != "" {
			setErrMsg("")
		}
		next := slices.Clone(workers)
		for i := range next {
			if next[i].Key == key {
				fn(&next[i])
			}
		}
		setWorkers(next)
	}
	var list []element.Node
	for i, w := range workers {
		key := w.Key
		id := fmt.Sprintf("kb-swarm-worker-%d", i+1)
		line := []element.Node{
			boardSelect(id+"-profile", w.Profile, func(v string) { change(key, func(w *boardSwarmWorker) { w.Profile, w.Skills = v, nil }) }, profiles, style.Cells(16)),
			component.Box(component.Props{FlexGrow: 2, FlexBasis: style.Zero, MinWidth: style.Zero},
				boardInput(id+"-title", w.Title, func(v string) { change(key, func(w *boardSwarmWorker) { w.Title = v }) }, "Task title", false, nil)),
			component.Box(component.Props{FlexGrow: 3, FlexBasis: style.Zero, MinWidth: style.Zero},
				boardAutoTextArea(id+"-body", w.Body, func(v string) { change(key, func(w *boardSwarmWorker) { w.Body = v }) }, "Details (optional)", 1, 5, false, busy, true, false, nil)),
		}
		if len(workers) > 1 {
			line = append(line, kit.PlainBtn(id+"-remove", "×", t.FGSecondary, false, func() {
				setWorkers(slices.DeleteFunc(slices.Clone(workers), func(w boardSwarmWorker) bool { return w.Key == key }))
			}))
		}
		list = append(list, component.Row(component.Props{Key: strconv.Itoa(key), Width: style.Full, Gap: 1, AlignItems: style.Start, FlexShrink: style.Off}, line...))
	}
	half := func(nodes ...element.Node) element.Node {
		var cells []element.Node
		for _, n := range nodes {
			cells = append(cells, component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, n))
		}
		return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start, FlexShrink: style.Off}, cells...)
	}

	body := []element.Node{
		boardField(t, "Goal", boardAutoTextArea("kb-swarm-goal", goal, clearErr(setGoal), "Compare three caching libraries", 1, 6, true, busy, true, false, nil)),
		boardField(t, "Workers", component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, list...)),
		component.Row(component.Props{FlexShrink: style.Off}, kit.SecondaryBtn("kb-swarm-add", "+ Worker", style.ToneAuto, func() {
			next := 1
			for _, w := range workers {
				next = max(next, w.Key+1)
			}
			setWorkers(append(slices.Clone(workers), boardSwarmWorker{Key: next, Profile: first}))
		})),
		half(
			boardField(t, "Verifier", boardSelect("kb-swarm-verifier", verifier, setVerifier, profiles, style.Full)),
			boardField(t, "Synthesizer", boardSelect("kb-swarm-synthesizer", synthesizer, setSynthesizer, profiles, style.Full)),
		),
		half(
			boardField(t, "Project", boardSelect("kb-swarm-project", project, setProject, projects, style.Full)),
			boardField(t, "Priority", boardInput("kb-swarm-priority", priority, clearErr(setPriority), "0", false, nil)),
		),
		boardField(t, "Title (optional)", boardInput("kb-swarm-title", title, clearErr(setTitle), "From the goal", false, submit)),
		kit.SettingRow(t, "Advanced", "", "", boardSwitch("kb-swarm-advanced", advanced, setAdvanced), false),
	}
	if advanced {
		body = append(body,
			kit.Hairline(t, 1),
			half(
				boardField(t, "Workspace", boardSelect("kb-swarm-workspace", workspace, setWorkspace, []component.Choice[string]{
					{Item: component.Item{ID: "default", Label: "Default"}, Value: ""},
					{Item: component.Item{ID: "scratch", Label: "Scratch folder"}, Value: "scratch"},
					{Item: component.Item{ID: "worktree", Label: "Git worktree"}, Value: "worktree"},
					{Item: component.Item{ID: "dir", Label: "Existing folder"}, Value: "dir"},
				}, style.Full)),
				boardField(t, "Reasoning effort", boardSelect("kb-swarm-effort", effort, setEffort,
					append([]component.Choice[string]{{Item: component.Item{ID: "default", Label: "Profile default"}, Value: ""}}, efforts...), style.Full)),
			),
		)
		folderField := boardField(t, "Folder on server", boardInput("kb-swarm-folder", folder, clearErr(setFolder), "Project default", false, nil))
		switch workspace {
		case "worktree":
			body = append(body, half(folderField, boardField(t, "Branch", boardInput("kb-swarm-branch", branch, clearErr(setBranch), "Auto-generated from task", false, nil))))
		case "dir":
			body = append(body, folderField)
		}
		body = append(body, half(
			boardField(t, "Tenant", boardInput("kb-swarm-tenant", tenant, clearErr(setTenant), "Optional", false, nil)),
			boardField(t, "Creator", boardInput("kb-swarm-creator", creator, clearErr(setCreator), shellSnap.Profile, false, nil)),
			boardField(t, "Idempotency key", boardInput("kb-swarm-key", swarmKey, clearErr(setSwarmKey), "Optional", false, nil)),
		))
		// A worker without a priority takes the swarm's.
		inherited := strings.TrimSpace(priority)
		if inherited == "" {
			inherited = "0"
		}
		for i, w := range workers {
			key := w.Key
			id := fmt.Sprintf("kb-swarm-worker-%d", i+1)
			small := func(id, label, value, placeholder string, set func(string)) element.Node {
				return component.Box(component.Props{Width: style.Cells(14), FlexShrink: style.Off}, boardField(t, label, boardInput(id, value, set, placeholder, false, nil)))
			}
			opts := []component.Choice[string]{{Item: component.Item{ID: "add", Label: "Add skill"}, Value: ""}}
			for _, sk := range skills[w.Profile] {
				if !slices.Contains(w.Skills, sk.Value) {
					opts = append(opts, sk)
				}
			}
			var picked []element.Node
			for _, name := range w.Skills {
				picked = append(picked, kit.PlainBtn(id+"-skill-"+name, name+" ×", t.FGSecondary, true, func() {
					change(key, func(w *boardSwarmWorker) {
						w.Skills = slices.DeleteFunc(slices.Clone(w.Skills), func(s string) bool { return s == name })
					})
				}))
			}
			var chosen element.Node
			if len(picked) > 0 {
				chosen = component.Row(component.Props{Width: style.Full, Gap: 2, FlexWrap: style.On, FlexShrink: style.Off}, picked...)
			}
			body = append(body,
				kit.Hairline(t, 1),
				component.Col(component.Props{Key: "options-" + strconv.Itoa(key), Width: style.Full, Gap: 0, FlexShrink: style.Off},
					component.Text(fmt.Sprintf("Worker %d", i+1), style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
					component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start, FlexShrink: style.Off},
						small(id+"-priority", "Priority", w.Priority, inherited, func(v string) { change(key, func(w *boardSwarmWorker) { w.Priority = v }) }),
						small(id+"-limit", "Time limit", w.Limit, "None", func(v string) { change(key, func(w *boardSwarmWorker) { w.Limit = v }) }),
						boardField(t, "Skills", taskSelect(id+"-skills", "", func(v string) {
							if v != "" {
								change(key, func(w *boardSwarmWorker) { w.Skills = append(slices.Clone(w.Skills), v) })
							}
						}, opts, nil)),
					),
					chosen,
				),
			)
		}
	}
	create := "Create"
	if busy {
		create = "Creating..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "kb-swarm-form",
		Title:      "New swarm",
		MaxWidth:   88,
		Height:     boardCompactHeight(p.Viewport, 38),
		OnClose:    closeForm,
		FooterLeft: boardFormErr(t, errMsg),
		Actions: []element.Node{
			kit.SecondaryBtn("kb-swarm-cancel", "Cancel", style.ToneAuto, closeForm),
			kit.PrimaryBtn("kb-swarm-create", create, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type boardBlackboardProps struct {
	boardSectionProps
	Root    *kanbanv1.Row
	OnClose func()
}

type boardBlackboardData struct {
	Rev   uint64
	Posts *kanbanv1.BlackboardResponse
	Err   string
}

// boardBlackboard shows and posts shared key/value entries on a swarm's blackboard.
var boardBlackboard = component.New(func(c *state.Ctx, p boardBlackboardProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(boardBlackboardData{}))
	data := state.Use(c, storeRef.Current)
	postKey, setPostKey := state.UseState(c, "")
	postVal, setPostVal := state.UseState(c, "")
	postBusy, setPostBusy := state.UseState(c, false)
	postErr, setPostErr := state.UseState(c, "")
	postCancelRef := state.UseRef[context.CancelFunc](c, nil)
	svcs := p.Runtime.Services()

	cancelPost := func() {
		if postCancelRef.Current != nil {
			postCancelRef.Current()
			postCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelPost() }
	}, state.OnMount)
	closeBB := func() {
		cancelPost()
		p.OnClose()
	}
	clearPostErr := func(fn func(string)) func(string) {
		return func(v string) {
			if postErr != "" {
				setPostErr("")
			}
			fn(v)
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Blackboard(bg, &kanbanv1.BlackboardRequest{Board: p.Board, Root: p.Root.GetId()})
			if bg.Err() == context.Canceled {
				return
			}
			next := boardBlackboardData{Rev: storeRef.Current.Get().Rev + 1, Posts: resp}
			if err != nil {
				next.Err = rt.DescribeError(err).Message
			}
			storeRef.Current.Set(next)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board, p.Root.GetId(), p.Events))

	post := func() {
		if svcs == nil || svcs.Kanban == nil || postBusy {
			return
		}
		k := strings.TrimSpace(postKey)
		v := strings.TrimSpace(postVal)
		if k == "" {
			setPostErr("Key is required")
			return
		}
		if v == "" {
			setPostErr("Value is required")
			return
		}
		setPostBusy(true)
		setPostErr("")
		cancelPost()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		postCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Post(bg, &kanbanv1.PostRequest{
				Board:     p.Board,
				Root:      p.Root.GetId(),
				Key:       k,
				Value:     v,
				RequestId: rand.Text(),
			})
			if bg.Err() == context.Canceled {
				return
			}
			setPostBusy(false)
			if err != nil {
				setPostErr(rt.DescribeError(err).Message)
				return
			}
			setPostKey("")
			setPostVal("")
			storeRef.Current.Set(boardBlackboardData{Rev: storeRef.Current.Get().Rev + 1, Posts: resp})
			if p.OnNotice != nil {
				p.OnNotice(fmt.Sprintf("Posted %q to blackboard", k))
			}
		}()
	}

	var entries []element.Node
	for _, e := range data.Posts.GetEntries() {
		by := ""
		if e.GetAuthor() != "" {
			by = "by " + e.GetAuthor()
		}
		entries = append(entries, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(e.GetKey(), style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			kit.TextOrNil(by, style.Style{FG: t.FGSecondary}),
			boardPosted(t, e.GetValue()),
		))
	}
	var body []element.Node
	if len(entries) > 0 {
		body = append(body, boardSeparateWithHairlines(t, 1, entries)...)
	}
	switch {
	case data.Err != "":
		body = append(body, boardErr(t, data.Err))
	case data.Posts == nil:
		body = append(body, kit.LoadingRow(t, "Loading blackboard..."))
	case len(entries) == 0:
		body = append(body, component.Text("Nothing posted yet", style.Style{FG: t.FGSecondary}))
	}
	if svcs != nil && svcs.Kanban != nil {
		postLbl := "Post"
		if postBusy {
			postLbl = "Posting..."
		}
		body = append(body,
			kit.Hairline(t, 1),
			component.Text("Post to blackboard", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			boardField(t, "Key", boardInput("kb-bb-key", postKey, clearPostErr(setPostKey), "decision", false, nil)),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					boardField(t, "Value (JSON or text)", boardAutoTextArea("kb-bb-value", postVal, clearPostErr(setPostVal), `{"winner": "ristretto"}`, 1, 6, false, postBusy, true, false, nil))),
				kit.PrimaryBtn("kb-bb-post", postLbl, style.Primary, post),
			),
		)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "kb-blackboard",
		Title:      "Blackboard · " + p.Root.GetId(),
		Subtitle:   p.Root.GetTitle(),
		MaxWidth:   80,
		Height:     boardCompactHeight(p.Viewport, 34),
		OnClose:    closeBB,
		FooterLeft: boardFormErr(t, postErr),
		Actions: []element.Node{
			kit.SecondaryBtn("kb-bb-done", "Close", style.ToneAuto, closeBB),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

// boardPosted renders a posted JSON value, an object as one line per field.
func boardPosted(t style.Theme, value string) element.Node {
	plain := func(v any) string {
		if s, ok := v.(string); ok {
			return s
		}
		if list, ok := v.([]any); ok {
			parts := make([]string, 0, len(list))
			for _, item := range list {
				if s, ok := item.(string); ok {
					parts = append(parts, s)
				} else if raw, err := json.Marshal(item); err == nil {
					parts = append(parts, string(raw))
				}
			}
			return strings.Join(parts, ", ")
		}
		raw, _ := json.Marshal(v)
		return string(raw)
	}
	var parsed any
	if json.Unmarshal([]byte(value), &parsed) != nil {
		return component.Text(value, style.Style{FG: t.FG, TextWrap: style.WrapWord})
	}
	fields, ok := parsed.(map[string]any)
	if !ok {
		return component.Text(plain(parsed), style.Style{FG: t.FG, TextWrap: style.WrapWord})
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	pairs := make([][2]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, [2]string{k, plain(fields[k])})
	}
	return boardFacts(t, pairs...)
}

type boardSubsData struct {
	Rev   uint64
	Subs  []*kanbanv1.Subscription
	Homes []*kanbanv1.HomeChannel
	Chats *messagingv1.TargetsResponse
	Ready bool
	Err   string
}

// boardSubscriptions subscribes chats and sessions to a task and lists the board's subscriptions.
var boardSubscriptions = component.New(func(c *state.Ctx, p boardSectionProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(boardSubsData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	picked, setPicked := state.UseState(c, p.Task)
	reload, setReload := state.UseState(c, 0)
	adding, setAdding := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	opCancelRef := state.UseRef[context.CancelFunc](c, nil)
	cancelOp := func() {
		if opCancelRef.Current != nil {
			opCancelRef.Current()
			opCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelOp() }
	}, state.OnMount)

	task := ""
	names := map[string]string{}
	var tasks []component.Choice[string]
	for _, tk := range p.Tasks.GetTasks() {
		names[tk.GetId()] = tk.GetTitle()
		tasks = append(tasks, component.Choice[string]{Item: component.Item{ID: tk.GetId(), Label: tk.GetTitle()}, Value: tk.GetId()})
		if task == "" || tk.GetId() == picked {
			task = tk.GetId()
		}
	}

	updateData := func(fn func(*boardSubsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()
	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			subs, err := svcs.Kanban.Subscriptions(bg, &kanbanv1.SubscriptionsRequest{Board: p.Board})
			var homes *kanbanv1.HomeChannelsResponse
			if err == nil {
				homes, err = svcs.Kanban.HomeChannels(bg, &kanbanv1.HomeChannelsRequest{Board: p.Board, Id: task})
			}
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *boardSubsData) {
				d.Ready = true
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Err = ""
				d.Subs = subs.GetSubscriptions()
				d.Homes = homes.GetChannels()
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board, p.Events, task, reload))

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Messaging == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			// Without chat apps the form offers sessions only.
			if resp, err := svcs.Messaging.Targets(bg, &messagingv1.TargetsRequest{}); err == nil && bg.Err() == nil {
				updateData(func(d *boardSubsData) { d.Chats = resp })
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile))

	setHome := func(home *kanbanv1.HomeChannel, on bool) {
		if svcs == nil || svcs.Kanban == nil || busy {
			return
		}
		setBusy(true)
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		opCancelRef.Current = cancel
		go func() {
			defer cancel()
			req := &kanbanv1.HomeSubscribeRequest{Board: p.Board, Id: task, App: home.GetApp(), RequestId: rand.Text()}
			call := svcs.Kanban.HomeSubscribe
			if !on {
				call = svcs.Kanban.HomeUnsubscribe
			}
			resp, err := call(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			p.OnNotice(resp.GetMessage())
			setReload(reload + 1)
		}()
	}
	unsubscribe := func(sub *kanbanv1.Subscription) {
		if svcs == nil || svcs.Kanban == nil || busy {
			return
		}
		req := &kanbanv1.UnsubscribeRequest{Board: p.Board, Id: sub.GetTask(), RequestId: rand.Text()}
		if sub.GetApp() == "session" {
			req.Session = sub.GetChat()
		} else {
			req.App, req.Chat, req.Thread = sub.GetApp(), sub.GetChat(), sub.GetThread()
		}
		setBusy(true)
		cancelOp()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		opCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Unsubscribe(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			p.OnNotice(resp.GetMessage())
			setReload(reload + 1)
		}()
	}

	if task == "" {
		if p.Tasks == nil {
			return kit.LoadingRow(t, "Loading subscriptions...")
		}
		return kit.EmptyState(t, "No tasks yet", "Add a task to subscribe to it.", nil)
	}

	rows := []element.Node{kit.SectionHead(t, "Subscriptions", "Notify a chat or session about a task",
		kit.PrimaryBtn("kb-sub-new", "+ Subscribe", style.Primary, func() { setAdding(true) }))}
	if n := boardErr(t, data.Err); n != nil {
		rows = append(rows, n)
	}

	rows = append(rows, boardField(t, "Task", boardSelect("kb-sub-task", task, setPicked, tasks, style.Full)))
	var homes []element.Node
	for _, h := range data.Homes {
		home := h
		app := home.GetAppTitle()
		if app == "" {
			app = home.GetApp()
		}
		homes = append(homes, kit.SettingRow(t, app, "", home.GetName(), boardSwitch("kb-home-"+home.GetApp(), home.GetSubscribed(), func(on bool) { setHome(home, on) }), false))
	}
	if data.Ready && len(data.Homes) == 0 {
		var openAppsBtn element.Node
		if p.OnNavigate != nil {
			openAppsBtn = kit.SecondaryBtn("kb-home-chatapps", "Chat apps", style.ToneAuto, func() {
				if p.OnCloseDialog != nil {
					p.OnCloseDialog()
				}
				p.OnNavigate(nav.SettingsRoute(nav.SettingsIntegrations, "channels", "chatapps", ""))
			})
		}
		homes = append(homes, kit.ListRow(t, "No home chats", "", "Mark a chat as home in Chat apps or a chat session.", openAppsBtn))
	}
	if card := kit.GroupCard(t, "Home chats", "", nil, homes...); card != nil {
		rows = append(rows, card)
	}

	sessions := map[string]string{}
	for _, s := range shellSnap.Sessions {
		sessions[s.GetId()] = s.GetTitle()
	}
	var subs []element.Node
	for i, s := range data.Subs {
		sub := s
		title := names[sub.GetTask()]
		if title == "" {
			title = sub.GetTask()
		}
		where := sub.GetApp() + " · " + sub.GetChat()
		if sub.GetApp() == "session" {
			name := sessions[sub.GetChat()]
			if name == "" {
				name = sub.GetChat()
			}
			where = "Session · " + name
		}
		if sub.GetThread() != "" {
			where += " · thread " + sub.GetThread()
		}
		if n := sub.GetFailures(); n > 0 {
			where += " · " + kit.Plural(int(n), "failed delivery", "failed deliveries")
		}
		mode := boardSubModes[sub.GetMode()]
		if mode == "" {
			mode = sub.GetMode()
		}
		var subActs []element.Node
		if sub.GetApp() == "session" && sub.GetChat() != "" && p.OnNavigate != nil {
			sid := sub.GetChat()
			subActs = append(subActs, kit.SecondaryBtn(fmt.Sprintf("kb-sub-open-%d", i), "Open chat", style.ToneAuto, func() {
				if p.OnCloseDialog != nil {
					p.OnCloseDialog()
				}
				boardOpenChat(p.Runtime, p.OnNavigate, sid)
			}))
		}
		subActs = append(subActs, kit.SecondaryBtn(fmt.Sprintf("kb-unsub-%d", i), "Remove", style.ToneAuto, func() { unsubscribe(sub) }))
		subs = append(subs, kit.AlignedListRow(t, title, "", "", boardMeta(t, where+" · "+strings.ToLower(mode)), 0, subActs...))
	}
	switch {
	case len(subs) > 0:
		rows = append(rows, kit.GroupCard(t, "On this board", boardCount(len(subs), "subscription"), nil, subs...))
	case data.Ready:
		rows = append(rows, kit.GroupCard(t, "On this board", "", nil, component.Text("No subscriptions yet", style.Style{FG: t.FGSecondary})))
	default:
		rows = append(rows, kit.LoadingRow(t, "Loading subscriptions..."))
	}
	if adding {
		rows = append(rows, boardSubForm(boardSubFormProps{
			boardSectionProps: p,
			For:               task,
			Name:              names[task],
			Chats:             data.Chats,
			OnClose:           func() { setAdding(false) },
			OnSaved:           func() { setReload(reload + 1) },
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})

var boardSubModes = map[string]string{"notify": "Notify", "wake": "Wake agent", "notify+wake": "Notify and wake agent"}

type boardSubFormProps struct {
	boardSectionProps
	For     string
	Name    string
	Chats   *messagingv1.TargetsResponse
	OnClose func()
	OnSaved func()
}

type boardSubOwnerData struct {
	Owner    string
	Chats    *messagingv1.TargetsResponse
	Sessions []*sessionsv1.Session
}

type boardKnownChat struct {
	Raw    string
	Chat   string
	Thread string
	Kind   string
}

// splitBoardChatTarget separates a messaging Target suffix (after "<app>:") into chat ID and thread ID
// according to the chat app's address format.
func splitBoardChatTarget(app, rest string) (chatID, threadID string) {
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(strings.TrimSpace(app)) {
	case "matrix":
		if at := strings.LastIndex(rest, ":$"); at > 0 {
			return strings.TrimSpace(rest[:at]), strings.TrimSpace(rest[at+1:])
		}
		return rest, ""
	case "teams":
		if at := strings.LastIndexByte(rest, ':'); at > 0 && at < len(rest)-1 &&
			strings.Trim(rest[at+1:], "0123456789") == "" && strings.Contains(rest[:at], ":") {
			return strings.TrimSpace(rest[:at]), rest[at+1:]
		}
		return rest, ""
	case "photon", "raft", "simplex", "yuanbao":
		return rest, ""
	default:
		if id, th, ok := strings.Cut(rest, ":"); ok && strings.TrimSpace(id) != "" && strings.TrimSpace(th) != "" {
			return strings.TrimSpace(id), strings.TrimSpace(th)
		}
		return rest, ""
	}
}

// boardSubKinds are the chat kinds the server accepts.
var boardSubKinds = []component.Choice[string]{
	{Item: component.Item{ID: "dm", Label: "Direct message"}, Value: "dm"},
	{Item: component.Item{ID: "group", Label: "Group"}, Value: "group"},
	{Item: component.Item{ID: "channel", Label: "Channel"}, Value: "channel"},
	{Item: component.Item{ID: "thread", Label: "Thread"}, Value: "thread"},
}

// boardSubForm subscribes one session or chat to a task.
var boardSubForm = component.New(func(c *state.Ctx, p boardSubFormProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	kind, setKind := state.UseState(c, "session")
	owner, setOwner := state.UseState(c, shellSnap.Profile)
	other, setOther := state.UseState(c, boardSubOwnerData{})
	session, setSession := state.UseState(c, "")
	chatApp, setChatApp := state.UseState(c, "")
	chat, setChat := state.UseState(c, "")
	thread, setThread := state.UseState(c, "")
	chatKind, setChatKind := state.UseState(c, "")
	user, setUser := state.UseState(c, "")
	scope, setScope := state.UseState(c, "")
	advanced, setAdvanced := state.UseState(c, false)
	mode, setMode := state.UseState(c, "notify")
	errMsg, setErrMsg := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	submitCancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelSubSubmit := func() {
		if submitCancelRef.Current != nil {
			submitCancelRef.Current()
			submitCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelSubSubmit() }
	}, state.OnMount)
	closeSubForm := func() {
		cancelSubSubmit()
		p.OnClose()
	}
	clearSubErr := func(fn func(string)) func(string) {
		return func(v string) {
			if errMsg != "" {
				setErrMsg("")
			}
			fn(v)
		}
	}

	// The dialog already has the active profile's chats and sessions.
	own := owner == shellSnap.Profile
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if own || svcs == nil || svcs.Sessions == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			next := boardSubOwnerData{Owner: owner}
			list, err := svcs.Sessions.List(bg, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Profile: owner, Tree: true, IncludeArchived: true, Limit: 80}})
			if svcs.Messaging != nil {
				// Without chat apps the form offers sessions only.
				next.Chats, _ = svcs.Messaging.Targets(bg, &messagingv1.TargetsRequest{Profile: owner})
			}
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
			}
			next.Sessions = list.GetSessions()
			setOther(next)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, owner, own))

	chats, sessions, ready := p.Chats, shellSnap.Sessions, true
	if !own {
		chats, sessions, ready = other.Chats, other.Sessions, other.Owner == owner
		if !ready {
			chats, sessions = nil, nil
		}
	}
	apps := chats.GetPlatforms()
	if len(apps) == 0 {
		kind, chatApp = "session", ""
	} else if !slices.Contains(apps, chatApp) {
		chatApp = apps[0]
	}
	if !slices.ContainsFunc(sessions, func(s *sessionsv1.Session) bool { return s.GetId() == session }) {
		session = ""
		if len(sessions) > 0 {
			session = sessions[0].GetId()
		}
	}
	var known []string
	var knownChats []boardKnownChat
	shownKind := "dm"
	trimmedChat, trimmedThread := strings.TrimSpace(chat), strings.TrimSpace(thread)
	for _, target := range chats.GetTargets() {
		if raw, ok := strings.CutPrefix(target.GetTarget(), chatApp+":"); ok && target.GetPlatform() == chatApp {
			cid, tid := splitBoardChatTarget(chatApp, raw)
			known = append(known, raw)
			knownChats = append(knownChats, boardKnownChat{Raw: raw, Chat: cid, Thread: tid, Kind: target.GetKind()})
			matched := raw == trimmedChat || (cid == trimmedChat && tid == trimmedThread)
			if matched && slices.ContainsFunc(boardSubKinds, func(k component.Choice[string]) bool { return k.Value == target.GetKind() }) {
				shownKind = target.GetKind()
			}
		}
	}
	if chatKind != "" {
		shownKind = chatKind
	}
	onChatChange := func(v string) {
		trimmed := strings.TrimSpace(v)
		for _, kc := range knownChats {
			if kc.Raw == trimmed && kc.Thread != "" {
				setChat(kc.Chat)
				setThread(kc.Thread)
				return
			}
		}
		setChat(v)
	}

	submit := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil || busy {
			return
		}
		req := &kanbanv1.SubscribeRequest{Board: p.Board, Id: p.For, Mode: mode, Owner: owner}
		if kind == "chat" {
			req.App, req.Chat, req.Thread = chatApp, strings.TrimSpace(chat), strings.TrimSpace(thread)
			if req.Thread == "" {
				for _, kc := range knownChats {
					if kc.Raw == req.Chat && kc.Thread != "" {
						req.Chat, req.Thread = kc.Chat, kc.Thread
						break
					}
				}
			}
			req.Kind, req.User, req.Scope = shownKind, strings.TrimSpace(user), strings.TrimSpace(scope)
			if req.Chat == "" {
				setErrMsg("Chat ID is required")
				return
			}
		} else {
			req.Session = session
			if session == "" {
				setErrMsg("Session is required")
				return
			}
		}
		setBusy(true)
		setErrMsg("")
		cancelSubSubmit()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		submitCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Subscribe(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			p.OnNotice(resp.GetMessage())
			p.OnSaved()
			p.OnClose()
		}()
	}

	var body []element.Node
	if names := p.Tasks.GetAssignees(); len(names) > 1 {
		var owners []component.Choice[string]
		if !slices.Contains(names, owner) {
			owners = append(owners, component.Choice[string]{Item: component.Item{Label: owner}, Value: owner})
		}
		for _, n := range names {
			owners = append(owners, component.Choice[string]{Item: component.Item{Label: n}, Value: n})
		}
		body = append(body, boardField(t, "Owner profile", boardSelect("kb-sub-owner", owner, func(v string) {
			if v == owner {
				return
			}
			setOwner(v)
			setChatApp("")
			setChat("")
			setThread("")
			setChatKind("")
			setSession("")
			setErrMsg("")
		}, owners, style.Full)))
	}
	if len(apps) > 0 {
		body = append(body,
			kit.SegmentedBar("kb-sub-kind", []kit.SegmentOption{{Label: "Session", Value: "session"}, {Label: "Chat", Value: "chat"}}, kind, func(v string) {
				setErrMsg("")
				setKind(v)
			}),
			kit.Hairline(t, 1),
		)
	}
	if kind == "chat" {
		var choices []component.Choice[string]
		for _, a := range apps {
			choices = append(choices, component.Choice[string]{Item: component.Item{Label: a}, Value: a})
		}
		body = append(body,
			boardField(t, "Chat app", boardSelect("kb-sub-app", chatApp, func(v string) {
				if v == chatApp {
					return
				}
				setChatApp(v)
				setChat("")
				setThread("")
				setChatKind("")
				setErrMsg("")
			}, choices, style.Full)),
			boardField(t, "Chat ID", component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "kb-sub-chat", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
						Value: state.Bind(chat, clearSubErr(onChatChange)),
					},
					Placeholder: "Chat or channel ID",
					OnSubmit:    func(string) { submit() },
				},
				Suggestions: known,
			})),
			boardField(t, "Thread ID (optional)", boardInput("kb-sub-thread", thread, clearSubErr(setThread), "Optional thread ID", false, submit)),
		)
	} else if !ready {
		body = append(body, kit.LoadingRow(t, "Loading sessions..."))
	} else if len(sessions) == 0 {
		body = append(body, component.Text("No sessions yet", style.Style{FG: t.FGSecondary}))
	} else {
		var choices []component.Choice[string]
		for _, s := range sessions {
			label := s.GetTitle()
			if label == "" {
				label = s.GetId()
			}
			choices = append(choices, component.Choice[string]{Item: component.Item{ID: s.GetId(), Label: label}, Value: s.GetId()})
		}
		body = append(body, boardField(t, "Session", boardSelect("kb-sub-session", session, setSession, choices, style.Full)))
	}
	var modes []component.Choice[string]
	for _, m := range []string{"notify", "wake", "notify+wake"} {
		modes = append(modes, component.Choice[string]{Item: component.Item{ID: m, Label: boardSubModes[m]}, Value: m})
	}
	body = append(body, boardField(t, "Delivery", boardSelect("kb-sub-mode", mode, setMode, modes, style.Full)))
	if kind == "chat" {
		body = append(body, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, FlexShrink: style.Off},
			component.Text("Advanced", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			boardSwitch("kb-sub-advanced", advanced, setAdvanced),
		))
		if advanced {
			body = append(body,
				boardField(t, "Chat kind", boardSelect("kb-sub-chat-kind", shownKind, setChatKind, boardSubKinds, style.Full)),
				boardField(t, "User ID (optional)", boardInput("kb-sub-user", user, clearSubErr(setUser), "Optional user ID", false, submit)),
				boardField(t, "Server or workspace ID (optional)", boardInput("kb-sub-scope", scope, clearSubErr(setScope), "Optional workspace ID", false, submit)),
			)
		}
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "kb-sub-form",
		Title:      "Subscribe",
		Subtitle:   p.Name,
		MaxWidth:   60,
		Height:     boardCompactHeight(p.Viewport, 36),
		OnClose:    closeSubForm,
		FooterLeft: boardFormErr(t, errMsg),
		Actions: []element.Node{
			kit.SecondaryBtn("kb-sub-cancel", "Cancel", style.ToneAuto, closeSubForm),
			kit.PrimaryBtn("kb-sub-save", "Subscribe", style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})
