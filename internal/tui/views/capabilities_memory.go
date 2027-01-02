package views

import (
	"context"
	"fmt"
	"strings"
	"time"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// memoryDialogState names the open memory dialog: "add", "edit", "remove", "reset", "service", "builtin" or "node".
type memoryDialogState struct {
	Kind    string
	Target  string
	Title   string
	Entry   string
	Service *memoryv1.Service
	Node    *memoryv1.Node
}

type memoryDialogProps struct {
	Runtime  *rt.Runtime
	Dialog   *memoryDialogState
	OnReload func()
	OnClose  func()
	OnNotice func(string)
}

// memoryDialog renders the entry editor, reset confirm, service setup and journey item dialogs.
var memoryDialog = component.New(func(c *state.Ctx, p memoryDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	dlg := p.Dialog
	svcs := p.Runtime.Services()

	text, setText := state.UseState(c, dlg.Entry)
	values, setValues := state.UseState(c, map[string]string{})
	loaded, setLoaded := state.UseState(c, dlg.Kind != "node" && dlg.Kind != "reset")
	loadErr, setLoadErr := state.UseState(c, "")
	preview, setPreview := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	confirmDelete, setConfirmDelete := state.UseState(c, false)

	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Memory == nil || (dlg.Kind != "node" && dlg.Kind != "reset") {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			if dlg.Kind == "reset" {
				resp, err := svcs.Memory.Reset(bg, &memoryv1.ResetRequest{Target: dlg.Target, Preview: true})
				if bg.Err() == context.Canceled {
					return
				}
				if err != nil {
					notice(rt.DescribeError(err).Message)
					p.OnClose()
					return
				}
				if len(resp.GetErased()) == 0 {
					notice(resp.GetMessage())
					p.OnClose()
					return
				}
				setPreview(resp.GetMessage())
				setLoaded(true)
				return
			}
			resp, err := svcs.Memory.Node(bg, &memoryv1.NodeRequest{Id: dlg.Node.GetId()})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
			} else {
				setText(resp.GetText())
			}
			setLoaded(true)
		}()
		return func() { cancel() }
	}, state.On(dlg))

	if svcs == nil || svcs.Memory == nil {
		return nil
	}

	// submit runs one memory change and closes the dialog, or keeps it open with the error.
	submit := func(timeout time.Duration, fn func(context.Context) (string, error)) {
		if busy {
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), timeout)
			defer cancel()
			msg, err := fn(bg)
			if err != nil {
				setBusy(false)
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			notice(msg)
			p.OnClose()
			p.OnReload()
		}()
	}

	editor := func(rows, maxRows int) element.Node {
		editorBG := kit.CodeEditorBG(t)
		still := style.When{
			style.Hovered:      {BG: editorBG},
			style.Focused:      {BG: editorBG},
			style.FocusVisible: {BG: editorBG},
		}
		return component.Box(component.Props{Width: style.Full, BG: editorBG, Padding: style.XY(1, 0), When: still},
			component.TextArea(component.TextAreaProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID:        "mem-editor",
							Width:     style.Full,
							BG:        editorBG,
							Border:    style.Border{Frame: style.FrameNone},
							AutoFocus: true,
							When:      still,
						},
						Value: state.Bind(text, setText),
					},
					Placeholder: "Entry text",
				},
				Rows:           rows,
				MaxRows:        maxRows,
				ExternalEditor: true,
			}))
	}
	saveLabel := "Save"
	if busy {
		saveLabel = "Saving..."
	}
	errRow := func(body []element.Node) []element.Node {
		if errMsg == "" {
			return body
		}
		return append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	switch dlg.Kind {
	case "add", "edit":
		save := func() {
			if strings.TrimSpace(text) == "" {
				setErrMsg("Enter some text.")
				return
			}
			submit(15*time.Second, func(ctx context.Context) (string, error) {
				if dlg.Kind == "add" {
					resp, err := svcs.Memory.Add(ctx, &memoryv1.AddRequest{Target: dlg.Target, Text: text})
					return resp.GetMessage(), err
				}
				resp, err := svcs.Memory.Edit(ctx, &memoryv1.EditRequest{Target: dlg.Target, Entry: dlg.Entry, Text: text})
				return resp.GetMessage(), err
			})
		}
		title := "Edit entry"
		if dlg.Kind == "add" {
			title = "Add entry"
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "mem-entry-dialog",
			Title:    title,
			Subtitle: dlg.Title,
			MaxWidth: 72,
			OnClose:  p.OnClose,
			Actions: []element.Node{
				kit.SecondaryBtn("mem-entry-cancel", "Cancel", style.ToneAuto, p.OnClose),
				kit.PrimaryBtn("mem-entry-save", saveLabel, style.Primary, save),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, errRow([]element.Node{editor(4, 12)})...))

	case "remove":
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mem-rm-confirm",
			Title:        "Remove entry from " + dlg.Title + "?",
			Message:      dlg.Entry,
			Detail:       errMsg,
			ConfirmLabel: "Remove",
			OnCancel:     p.OnClose,
			OnConfirm: func() {
				submit(15*time.Second, func(ctx context.Context) (string, error) {
					resp, err := svcs.Memory.Remove(ctx, &memoryv1.RemoveRequest{Target: dlg.Target, Entry: dlg.Entry})
					return resp.GetMessage(), err
				})
			},
		})

	case "reset":
		if !loaded {
			return nil
		}
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mem-reset-confirm",
			Title:        "Reset " + dlg.Title + "?",
			Message:      preview,
			Detail:       errMsg,
			ConfirmLabel: "Reset",
			OnCancel:     p.OnClose,
			OnConfirm: func() {
				submit(15*time.Second, func(ctx context.Context) (string, error) {
					resp, err := svcs.Memory.Reset(ctx, &memoryv1.ResetRequest{Target: dlg.Target})
					return resp.GetMessage(), err
				})
			},
		})

	case "builtin":
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mem-builtin-confirm",
			Title:        "Turn off " + dlg.Title + "?",
			Message:      "New sessions use the built-in notes only.",
			Detail:       errMsg,
			ConfirmLabel: "Turn off",
			ConfirmTone:  style.Warning,
			OnCancel:     p.OnClose,
			OnConfirm: func() {
				submit(15*time.Second, func(ctx context.Context) (string, error) {
					resp, err := svcs.Memory.Setup(ctx, &memoryv1.SetupRequest{})
					return resp.GetMessage(), err
				})
			},
		})

	case "service":
		svc := dlg.Service
		save := func() {
			submit(5*time.Minute, func(ctx context.Context) (string, error) {
				resp, err := svcs.Memory.Setup(ctx, &memoryv1.SetupRequest{Service: svc.GetName(), Values: values})
				return resp.GetMessage(), err
			})
		}
		var body []element.Node
		if svc.GetSite() != "" {
			body = append(body, component.Text("Website: "+svc.GetSite(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if tools := svc.GetTools(); len(tools) > 0 {
			body = append(body, component.Text("Tools: "+strings.Join(tools, ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if svc.GetProgram() != "" && !svc.GetInstalled() {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, "Saving installs "+svc.GetProgram()+"."))
		}
		for i, f := range svc.GetFields() {
			field := f
			key := field.GetKey()
			val, typed := values[key]
			if !typed {
				val = field.GetValue()
			}
			ph := ""
			var mask rune
			if field.GetSecret() {
				mask = '•'
				if field.GetSet() {
					ph = "Saved. Enter a new value to replace it."
				}
			}
			col := []element.Node{
				component.Text(field.GetTitle(), style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{
								ID:        fmt.Sprintf("mem-svc-field-%d", i),
								Width:     style.Full,
								Material:  style.Panel,
								Elevation: style.Flat,
								AutoFocus: i == 0,
							},
							Value: state.Bind(val, func(next string) {
								upd := make(map[string]string, len(values)+1)
								for k, v := range values {
									upd[k] = v
								}
								upd[key] = next
								// A saved secret is kept when its input is left empty.
								if next == field.GetValue() || (field.GetSecret() && next == "") {
									delete(upd, key)
								}
								setValues(upd)
							}),
						},
						Placeholder: ph,
						OnSubmit:    func(string) { save() },
					},
					Mask: mask,
				}),
				kit.TextOrNil(field.GetAbout(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0}, col...))
		}
		if len(svc.GetFields()) == 0 && len(body) == 0 {
			body = append(body, component.Text("No settings needed.", style.Style{FG: t.FGSecondary}))
		}
		if busy {
			body = append(body, kit.LoadingRow(t, "Setting up "+svc.GetTitle()+"..."))
		}
		label := "Use service"
		if svc.GetActive() {
			label = "Save"
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "mem-service-dialog",
			Title:    svc.GetTitle(),
			Subtitle: svc.GetAbout(),
			OnClose:  p.OnClose,
			Actions: []element.Node{
				kit.SecondaryBtn("mem-svc-cancel", "Cancel", style.ToneAuto, p.OnClose),
				kit.PrimaryBtn("mem-svc-save", label, style.Primary, save),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, errRow(body)...))

	case "node":
		node := dlg.Node
		isSkill := node.GetKind() == "skill"
		var body []element.Node
		switch {
		case !loaded:
			body = append(body, kit.LoadingRow(t, "Loading text..."))
		case loadErr != "":
			body = append(body, kit.StatusRow(t.Danger, t.FG, loadErr))
		case isSkill:
			body = append(body, editor(16, 22))
		default:
			body = append(body, editor(4, 12))
		}
		if rel := node.GetRelated(); len(rel) > 0 {
			body = append(body, component.Text("Linked skills: "+strings.Join(rel, ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		rmLabel := "Remove"
		if isSkill {
			rmLabel = "Archive"
		}
		actions := []element.Node{
			kit.SecondaryBtn("mem-node-rm", rmLabel, style.Danger, func() { setConfirmDelete(true) }),
			kit.SecondaryBtn("mem-node-cancel", "Cancel", style.ToneAuto, p.OnClose),
		}
		if loaded && loadErr == "" {
			actions = append(actions, kit.PrimaryBtn("mem-node-save", saveLabel, style.Primary, func() {
				submit(20*time.Second, func(ctx context.Context) (string, error) {
					resp, err := svcs.Memory.EditNode(ctx, &memoryv1.EditNodeRequest{Id: node.GetId(), Text: text})
					return resp.GetMessage(), err
				})
			}))
		}
		mainDlg := kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "mem-node-dialog",
			Title:    node.GetName(),
			Subtitle: node.GetKindTitle(),
			MaxWidth: 88,
			OnClose:  p.OnClose,
			Actions:  actions,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, errRow(body)...))
		var confirmNode element.Node
		if confirmDelete {
			title, msg, label := "Remove "+node.GetName()+"?", "This permanently removes the entry from "+node.GetKindTitle()+".", "Remove"
			if isSkill {
				title, msg, label = "Archive "+node.GetName()+"?", "Moves the skill to the archive. The skill curator can restore it.", "Archive"
			}
			confirmNode = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
				ID:           "mem-node-rm-confirm",
				Title:        title,
				Message:      msg,
				Detail:       errMsg,
				ConfirmLabel: label,
				OnCancel: func() {
					setErrMsg("")
					setConfirmDelete(false)
				},
				OnConfirm: func() {
					submit(20*time.Second, func(ctx context.Context) (string, error) {
						resp, err := svcs.Memory.DeleteNode(ctx, &memoryv1.DeleteNodeRequest{Id: node.GetId()})
						return resp.GetMessage(), err
					})
				},
			})
		}
		return component.Col(component.Props{}, mainDlg, confirmNode)
	}
	return nil
})

// renderMemoryEntries lists the entries of one store with edit and remove actions.
func renderMemoryEntries(t style.Theme, target *memoryv1.Target, open func(*memoryDialogState)) []element.Node {
	var out []element.Node
	written := target.GetWritten()
	for i, ent := range target.GetEntries() {
		entry := ent
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		id := fmt.Sprintf("%s-%d", target.GetName(), i)
		dlg := memoryDialogState{Target: target.GetName(), Title: target.GetTitle(), Entry: entry}
		line := "• " + trimmed
		if i < len(written) {
			if ago := curatorAgo(written[i]); ago != "" {
				line += " (" + ago + ")"
			}
		}
		out = append(out, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
			component.Text(line, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.PlainBtn("mem-edit-"+id, "Edit", t.Primary, true, func() {
				d := dlg
				d.Kind = "edit"
				open(&d)
			}),
			kit.PlainBtn("mem-rm-"+id, "Remove", t.Danger, true, func() {
				d := dlg
				d.Kind = "remove"
				open(&d)
			}),
		))
	}
	return out
}

func capCleanMemoryAbout(about string) string {
	if strings.TrimSpace(about) == "Hosted memory that recalls by meaning and stores files" {
		return "Hosted semantic memory and file storage"
	}
	return about
}

// renderMemoryServices lists external memory services and the ones that can be installed.
func renderMemoryServices(t style.Theme, mem *memoryv1.StateResponse, open func(*memoryDialogState), openExtensions func()) []element.Node {
	var svcRows []element.Node
	svcRows = append(svcRows, kit.DotListRow(t, t.Success, "Built-in notes", "", "Always on, with or without another service"))
	for _, s := range mem.GetServices() {
		svc := s
		dot := t.FGDisabled
		var metaParts []string
		if svc.GetHint() != "" {
			metaParts = append(metaParts, svc.GetHint())
		}
		if n := len(svc.GetTools()); n > 0 {
			metaParts = append(metaParts, kit.Plural(n, "tool", "tools"))
		}
		desc := capCleanMemoryAbout(svc.GetAbout())
		if svc.GetActive() && svc.GetLacks() != "" {
			desc = svc.GetLacks()
		}
		var right []element.Node
		if svc.GetActive() {
			dot = t.Success
			if svc.GetLacks() != "" {
				dot = t.Warning
			}
			right = append(right,
				kit.SecondaryBtn("mem-svc-"+svc.GetName(), "Configure", style.ToneAuto, func() {
					open(&memoryDialogState{Kind: "service", Service: svc})
				}),
				kit.SecondaryBtn("mem-svc-off", "Turn off", style.Danger, func() {
					open(&memoryDialogState{Kind: "builtin", Title: svc.GetTitle()})
				}),
			)
		} else {
			right = append(right, kit.SecondaryBtn("mem-svc-"+svc.GetName(), "Set up", style.Primary, func() {
				open(&memoryDialogState{Kind: "service", Service: svc})
			}))
		}
		svcRows = append(svcRows, kit.DotListRow(t, dot, svc.GetTitle(), strings.Join(metaParts, " · "), desc, right...))
	}
	out := []element.Node{kit.GroupCard(t, "Memory service", "", nil, svcRows...)}
	var offerRows []element.Node
	for _, of := range mem.GetOffers() {
		offer := of
		meta := "not installed"
		desc := "Install this extension to enable the service."
		btnLabel := "Open Extensions"
		if offer.GetOff() {
			meta = "turned off"
			desc = "Turn on this extension in Extensions to use it."
		}
		var right []element.Node
		if openExtensions != nil {
			right = append(right, kit.SecondaryBtn("mem-offer-"+offer.GetName(), btnLabel, style.ToneAuto, openExtensions))
		}
		offerRows = append(offerRows, kit.ListRow(t, offer.GetTitle(), meta, desc, right...))
	}
	if card := kit.GroupCard(t, "Available", "", nil, offerRows...); card != nil {
		out = append(out, card)
	}
	return out
}

type memoryJourneyProps struct {
	Runtime  *rt.Runtime
	Memory   *memoryv1.StateResponse
	OnOpen   func(*memoryDialogState)
	OnNotice func(string)
}

// memoryJourney lists learned skills and note entries, and the timeline of how they changed.
var memoryJourney = component.New(func(c *state.Ctx, p memoryJourneyProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	kind, setKind := state.UseState(c, "")
	query, setQuery := state.UseState(c, "")
	resp, setResp := state.UseState[*memoryv1.JourneyResponse](c, nil)
	loadErr, setLoadErr := state.UseState(c, "")

	nodeKind := kind
	if kind == "timeline" {
		nodeKind = ""
	}
	debouncedQuery := state.UseDebounce(c, strings.TrimSpace(query), 200*time.Millisecond)
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Memory == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Memory.Journey(bg, &memoryv1.JourneyRequest{Kind: nodeKind, Query: debouncedQuery})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
				return
			}
			setLoadErr("")
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Memory, nodeKind, debouncedQuery))

	opts := []kit.SegmentOption{{Label: "All", Value: ""}}
	for _, k := range resp.GetNodeKinds() {
		opts = append(opts, kit.SegmentOption{Label: k.GetTitle(), Value: k.GetKind()})
	}
	opts = append(opts, kit.SegmentOption{Label: "Timeline", Value: "timeline"})

	out := []element.Node{
		kit.SegmentedBar("mem-journey-kind", opts, kind, setKind),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "mem-journey-search", Width: style.Full, FlexShrink: style.Off},
					Value: state.Bind(query, setQuery),
				},
				Placeholder: "Search skills and notes...",
			},
			Prefix: "⌕ ",
		}),
	}
	var rows []element.Node
	title, sub := "", ""
	switch {
	case loadErr != "":
		out = append(out, kit.StatusRow(t.Danger, t.FG, loadErr))
	case resp == nil:
		out = append(out, kit.LoadingRow(t, "Loading journey..."))
	case kind == "timeline":
		names := map[string]string{}
		for _, h := range resp.GetHappenings() {
			names[h.GetKind()] = h.GetTitle()
		}
		events := resp.GetEvents()
		for i := len(events) - 1; i >= 0; i-- {
			ev := events[i]
			var metaParts []string
			if kTitle := names[ev.GetKind()]; kTitle != "" {
				metaParts = append(metaParts, kTitle)
			}
			if ago := curatorAgo(ev.GetAt()); ago != "" {
				metaParts = append(metaParts, ago)
			}
			rows = append(rows, kit.ListRow(t, ev.GetName(), strings.Join(metaParts, " · "), ev.GetWhat()))
		}
	default:
		var cats []string
		for _, cat := range resp.GetCategories() {
			cats = append(cats, fmt.Sprintf("%s %d", cat.GetTitle(), cat.GetCount()))
		}
		if len(cats) > 0 {
			title, sub = "Learned", strings.Join(cats, " · ")
		}
		for i, n := range resp.GetNodes() {
			node := n
			meta := []string{node.GetKindTitle()}
			if node.GetState() != "" && node.GetState() != "active" {
				meta = append(meta, node.GetState())
			}
			if node.GetPinned() {
				meta = append(meta, "pinned")
			}
			if ago := curatorAgo(node.GetWhen()); ago != "" {
				meta = append(meta, ago)
			}
			desc := node.GetDetail()
			if desc == node.GetName() {
				desc = ""
			}
			rows = append(rows, kit.ListRow(t, node.GetName(), strings.Join(meta, " · "), desc,
				kit.SecondaryBtn(fmt.Sprintf("mem-node-%d", i), "Open", style.ToneAuto, func() {
					p.OnOpen(&memoryDialogState{Kind: "node", Node: node})
				}),
			))
		}
	}
	if card := kit.GroupCard(t, title, sub, nil, rows...); card != nil {
		out = append(out, card)
	} else if resp != nil && loadErr == "" {
		if strings.TrimSpace(query) != "" {
			out = append(out, kit.EmptyState(t, "No matches for \""+query+"\"", "", nil))
		} else {
			out = append(out, kit.EmptyState(t, "Nothing learned yet", "Skills and notes the agent saves appear here.", nil))
		}
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, out...)
})
