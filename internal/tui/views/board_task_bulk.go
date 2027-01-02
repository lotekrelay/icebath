package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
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
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type taskBulkData struct {
	Rev       uint64
	Assignees []*kanbanv1.Assignee
	Models    []component.Choice[string]
	Busy      bool
	Results   []*kanbanv1.BulkOutcome
	Titles    map[string]string
	Err       string
}

// bulkKeep marks a field the bulk edit leaves unchanged.
const bulkKeep = "\x00keep"

// KanbanBulkDialogProps configures the bulk edit dialog of the Kanban board.
type KanbanBulkDialogProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	Board    string
	Task     string
	Tasks    []*kanbanv1.Row
	Columns  []*kanbanv1.Column
	OnChange func()
	OnClose  func()
}

// KanbanBulkDialog applies one change to many tasks and lists the outcome of each.
var KanbanBulkDialog = component.New(func(c *state.Ctx, p KanbanBulkDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(taskBulkData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	sendCancelRef := state.UseRef[context.CancelFunc](c, nil)
	data := state.Use(c, storeRef.Current)

	cancelSend := func() {
		if sendCancelRef.Current != nil {
			sendCancelRef.Current()
			sendCancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelSend() }
	}, state.OnMount)
	closeBulk := func() {
		cancelSend()
		p.OnClose()
	}

	picked, setPicked := state.UseState(c, []string{p.Task})
	status, setStatus := state.UseState(c, bulkKeep)
	assignee, setAssignee := state.UseState(c, bulkKeep)
	reclaim, setReclaim := state.UseState(c, false)
	priority, setPriority := state.UseState(c, "")
	model, setModel := state.UseState(c, bulkKeep)
	effort, setEffort := state.UseState(c, bulkKeep)
	summary, setSummary := state.UseState(c, "")
	result, setResult := state.UseState(c, "")
	metadata, setMetadata := state.UseState(c, "")
	confirm, setConfirm := state.UseState(c, "")

	updateData := func(fn func(*taskBulkData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Assignees(bg, &kanbanv1.AssigneesRequest{Board: p.Board})
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *taskBulkData) {
				d.Assignees = resp.GetAssignees()
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				}
			})
			models := loadTaskModels(bg, svcs)
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *taskBulkData) { d.Models = models })
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.Board))

	chosen := map[string]bool{}
	for _, id := range picked {
		chosen[id] = true
	}
	var ids []string
	running := false
	titles := map[string]string{}
	reach := map[string]bool{}
	var taskRows []element.Node
	for _, tk := range p.Tasks {
		titles[tk.GetId()] = tk.GetTitle()
		id := tk.GetId()
		taskRows = append(taskRows, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				component.Checkbox(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "tkb-task-" + id, Label: tk.GetTitle(), FlexShrink: style.Off},
						Value: state.Bind(chosen[id], func(on bool) {
							if data.Err != "" {
								updateData(func(d *taskBulkData) { d.Err = "" })
							}
							next := slices.DeleteFunc(slices.Clone(picked), func(other string) bool { return other == id })
							if on {
								next = append(next, id)
							}
							setPicked(next)
						}),
					},
				}),
			),
			component.Text(tk.GetStatus(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		))
		if !chosen[tk.GetId()] {
			continue
		}
		ids = append(ids, tk.GetId())
		running = running || tk.GetLive()
		for _, mv := range tk.GetMoves() {
			reach[mv.GetTo()] = true
		}
	}

	effectiveStatus := status
	if effectiveStatus != bulkKeep && (!reach[effectiveStatus] || effectiveStatus == "running" || effectiveStatus == "archived") {
		effectiveStatus = bulkKeep
	}
	state.UseEffect(c, func() state.Cleanup {
		if status != bulkKeep && effectiveStatus == bulkKeep {
			setStatus(bulkKeep)
		}
		return nil
	}, state.On(status, effectiveStatus))

	resetChanges := func() {
		setStatus(bulkKeep)
		setAssignee(bulkKeep)
		setReclaim(false)
		setPriority("")
		setModel(bulkKeep)
		setEffort(bulkKeep)
		setSummary("")
		setResult("")
		setMetadata("")
	}

	send := func(req *kanbanv1.BulkRequest) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil || storeRef.Current.Get().Busy {
			return
		}
		updateData(func(d *taskBulkData) { d.Busy = true; d.Err = ""; d.Results = nil; d.Titles = titles })
		cancelSend()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		sendCancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.Bulk(bg, req)
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *taskBulkData) {
				d.Busy = false
				d.Results = resp.GetResults()
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				}
			})
			if err == nil {
				// Tasks that refused the change stay selected.
				var left []string
				for _, out := range resp.GetResults() {
					if !out.GetOk() {
						left = append(left, out.GetId())
					}
				}
				setPicked(left)
				resetChanges()
			}
			if p.OnChange != nil {
				p.OnChange()
			}
		}()
	}

	fail := func(msg string) { updateData(func(d *taskBulkData) { d.Err = msg; d.Results = nil }) }
	apply := func(confirmed bool) {
		req := &kanbanv1.BulkRequest{Board: p.Board, Ids: ids, RequestId: rand.Text()}
		changes := false
		if effectiveStatus != bulkKeep {
			st := effectiveStatus
			req.Status = &st
			changes = true
			if text := strings.TrimSpace(summary); text != "" && (effectiveStatus == "done" || effectiveStatus == "review") {
				req.Summary = &text
			}
			if text := strings.TrimSpace(result); text != "" && effectiveStatus == "done" {
				req.Result = &text
			}
			if text := strings.TrimSpace(metadata); text != "" && effectiveStatus == "done" {
				var object map[string]any
				if json.Unmarshal([]byte(text), &object) != nil || object == nil {
					fail("Metadata must be a JSON object")
					return
				}
				req.Metadata = &text
			}
		}
		if assignee != bulkKeep {
			req.Assignee = &assignee
			req.Reclaim = reclaim && running
			changes = true
		}
		if text := strings.TrimSpace(priority); text != "" {
			n, err := strconv.ParseInt(text, 10, 32)
			if err != nil {
				fail("Priority must be a whole number")
				return
			}
			value := int32(n)
			req.Priority = &value
			changes = true
		}
		if model != bulkKeep {
			provider, name, _ := strings.Cut(model, taskModelSep)
			req.Model, req.Provider = &name, &provider
			changes = true
		}
		if effort != bulkKeep {
			req.Effort = &effort
			changes = true
		}
		switch {
		case len(ids) == 0:
			fail("Select at least one task")
			return
		case !changes:
			fail("Nothing to change")
			return
		case req.Reclaim && !confirmed:
			setConfirm("reclaim")
			return
		}
		send(req)
	}

	keepOpt := component.Choice[string]{Item: component.Item{ID: "keep", Label: "No change"}, Value: bulkKeep}
	statusOpts := []component.Choice[string]{keepOpt}
	for _, col := range p.Columns {
		if reach[col.GetKey()] && col.GetKey() != "running" && col.GetKey() != "archived" {
			statusOpts = append(statusOpts, component.Choice[string]{Item: component.Item{Label: col.GetLabel()}, Value: col.GetKey()})
		}
	}
	assigneeOpts := append([]component.Choice[string]{keepOpt, {Item: component.Item{Label: "Unassigned"}}}, taskAssigneeChoices(data.Assignees, "")...)
	modelOpts := append([]component.Choice[string]{keepOpt, {Item: component.Item{Label: "Profile default"}}}, data.Models...)
	effortOpts := append([]component.Choice[string]{keepOpt, {Item: component.Item{Label: "Profile default"}}}, taskEffortChoices()...)

	var body []element.Node
	switch {
	case data.Busy:
		body = append(body, kit.LoadingRow(t, "Updating tasks..."))
	case data.Err != "":
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case len(data.Results) > 0:
		failed := 0
		var outRows []element.Node
		for _, out := range data.Results {
			dot, note := t.Success, "updated"
			if !out.GetOk() {
				failed++
				dot, note = t.Danger, out.GetError()
			}
			outRows = append(outRows, kit.StatusRow(dot, t.FGSecondary, cmp.Or(data.Titles[out.GetId()], out.GetId())+": "+note))
		}
		sub := fmt.Sprintf("%d updated", len(data.Results)-failed)
		if failed > 0 {
			sub += fmt.Sprintf(" · %d failed", failed)
		}
		body = append(body, kit.GroupCard(t, "Result", sub, nil,
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, outRows...),
		))
	}

	allLbl := "Select all"
	if len(ids) == len(p.Tasks) {
		allLbl = "Clear"
	}
	maxTaskH := 6
	if p.Viewport.H > 0 && p.Viewport.H < kit.RoomyFrom {
		maxTaskH = 3
	}
	clearErr := func(fn func(string)) func(string) {
		return func(v string) {
			if data.Err != "" {
				updateData(func(d *taskBulkData) { d.Err = "" })
			}
			fn(v)
		}
	}
	body = append(body,
		kit.SectionHead(t, "Tasks", fmt.Sprintf("%d selected", len(ids)), kit.SecondaryBtn("tkb-all", allLbl, style.ToneAuto, func() {
			if data.Err != "" {
				updateData(func(d *taskBulkData) { d.Err = "" })
			}
			var next []string
			if len(ids) < len(p.Tasks) {
				for _, tk := range p.Tasks {
					next = append(next, tk.GetId())
				}
			}
			setPicked(next)
		})),
		component.ScrollView(component.ScrollViewProps{Props: component.Props{
			Width:      style.Full,
			Height:     style.Cells(max(min(len(taskRows), maxTaskH), 1)),
			FlexShrink: style.Off,
		}}, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, taskRows...)),
		kit.Hairline(t, 1),
	)
	changeRows := []element.Node{
		kit.SettingRow(t, "Move to", "", "", taskSelect("tkb-status", effectiveStatus, clearErr(setStatus), statusOpts, nil), false),
	}
	if effectiveStatus == "done" || effectiveStatus == "review" {
		changeRows = append(changeRows, taskField(t, "Summary", boardAutoTextArea("tkb-summary", summary, clearErr(setSummary), "Optional", 1, 5, false, false, true, false, nil)))
	}
	if effectiveStatus == "done" {
		changeRows = append(changeRows,
			taskField(t, "Result", boardAutoTextArea("tkb-result", result, clearErr(setResult), "Optional", 1, 6, false, false, true, false, nil)),
			taskField(t, "Metadata", boardAutoTextArea("tkb-metadata", metadata, clearErr(setMetadata), `{"tests": 12}`, 2, 6, false, false, true, false, nil)),
		)
	}
	changeRows = append(changeRows, kit.SettingRow(t, "Assignee", "", "", taskSelect("tkb-assignee", assignee, clearErr(setAssignee), assigneeOpts, nil), false))
	if assignee != bulkKeep && running {
		changeRows = append(changeRows, kit.SettingRow(t, "Stop running attempts", "", "Running tasks cannot be reassigned otherwise.",
			component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "tkb-reclaim"},
					Value: state.Bind(reclaim, setReclaim),
				},
			}), false))
	}
	changeRows = append(changeRows,
		kit.SettingRow(t, "Priority", "", "", kit.MarkTall(component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "tkb-priority", Width: style.Cells(32)},
					Value: state.Bind(priority, clearErr(setPriority)),
				},
				Placeholder: "No change",
				OnSubmit:    func(string) { apply(false) },
			},
		})), false),
		kit.SettingRow(t, "Model", "", "", taskSelect("tkb-model", model, clearErr(setModel), modelOpts, func(q string) {
			if q = strings.TrimSpace(q); q != "" {
				clearErr(setModel)(taskModelSep + q)
			}
		}), false),
		kit.SettingRow(t, "Reasoning effort", "", "", taskSelect("tkb-effort", effort, clearErr(setEffort), effortOpts, nil), false),
	)
	body = append(body, kit.GroupCard(t, "Changes", "", nil, changeRows...))

	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "tkb-dialog",
		Title:    "Bulk edit",
		MaxWidth: 84,
		Height:   boardCompactHeight(p.Viewport, 36),
		OnClose:  closeBulk,
		Actions: []element.Node{
			kit.SecondaryBtn("tkb-archive", "Archive", style.Danger, func() {
				if len(ids) == 0 {
					fail("Select at least one task")
					return
				}
				setConfirm("archive")
			}),
			kit.SecondaryBtn("tkb-cancel", "Close", style.ToneAuto, closeBulk),
			kit.PrimaryBtn("tkb-apply", "Apply", style.Primary, func() { apply(false) }),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))}

	if confirm != "" {
		title := fmt.Sprintf("Archive %s?", kit.Plural(len(ids), "task", "tasks"))
		msg := "This stops their running attempts and hides them from active columns."
		label := "Archive"
		if confirm == "reclaim" {
			title = "Reassign running tasks?"
			msg = "This stops the running attempts of the selected tasks."
			label = "Stop and assign"
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "tkb-confirm",
			Title:        title,
			Message:      msg,
			ConfirmLabel: label,
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm("") },
			OnConfirm: func() {
				archive := confirm == "archive"
				setConfirm("")
				if archive {
					send(&kanbanv1.BulkRequest{Board: p.Board, Ids: ids, Archive: true, RequestId: rand.Text()})
					return
				}
				apply(true)
			},
		}))
	}
	return element.Fragment(nodes...)
})
