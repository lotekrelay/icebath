package engines

import (
	"context"
	"slices"
	"strings"
	"time"

	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type shellPathSnapshot struct {
	Rev     uint64
	Busy    bool
	Err     string
	Lines   []*shellpathv1.Line
	Running string
}

// ShellPathDialogProps configures the shell PATH report dialog.
type ShellPathDialogProps struct {
	Runtime *rt.Runtime
	Report  *shellpathv1.ReportResponse
	Err     string
	OnClose func()
	Reload  func()
}

// ShellPathDialog renders ShellPathService.Report and repairs the files the report lists.
var ShellPathDialog = component.New(func(c *state.Ctx, p ShellPathDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(shellPathSnapshot{}))
	snap := state.Use(c, storeRef.Current)
	pending, setPending := state.UseState[[]string](c, nil)

	repair := func(files []string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.ShellPath == nil || storeRef.Current.Get().Busy {
			return
		}
		storeRef.Current.Set(shellPathSnapshot{Rev: storeRef.Current.Get().Rev + 1, Busy: true})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.ShellPath.SetUp(bg, &shellpathv1.SetUpRequest{Files: files})
			next := shellPathSnapshot{
				Rev:     storeRef.Current.Get().Rev + 1,
				Lines:   resp.GetLines(),
				Running: resp.GetRunning(),
			}
			if err != nil {
				next.Err = rt.DescribeError(err).Message
			}
			storeRef.Current.Set(next)
			p.Reload()
		}()
	}

	dotFor := func(s string) style.Color {
		switch s {
		case "good":
			return t.Success
		case "warn":
			return t.Warning
		case "bad":
			return t.Danger
		}
		return t.FGSecondary
	}

	var body []element.Node
	for _, msg := range []string{p.Err, snap.Err} {
		if msg != "" {
			body = append(body, kit.StatusRow(t.Danger, t.Danger, msg))
		}
	}
	if snap.Busy {
		body = append(body, kit.LoadingRow(t, "Repairing shell PATH..."))
	}
	runningAdvice := snap.Running
	if runningAdvice == "" {
		runningAdvice = p.Report.GetRunning()
	}
	if len(snap.Lines) > 0 {
		var lines []element.Node
		for _, l := range snap.Lines {
			lines = append(lines, kit.StatusRow(dotFor(l.GetState()), t.FG, l.GetText()))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, lines...), kit.Hairline(t, 1))
	}
	if p.Report == nil && p.Err == "" {
		body = append(body, kit.LoadingRow(t, "Loading shell PATH report..."))
	}
	if s := p.Report.GetSettling(); s != "" {
		body = append(body, kit.StatusRow(t.Primary, t.FG, "Still running: "+s))
	}
	if runningAdvice != "" {
		advice := runningAdvice
		if p.Report != nil && !p.Report.GetHere() {
			advice = "On the server host: " + advice
		}
		body = append(body, kit.StatusRow(t.Primary, t.FG, advice))
	}

	programPath := ""
	for _, item := range p.Report.GetItems() {
		if item.GetKey() == "program" {
			programPath = strings.TrimSpace(item.GetValue())
			break
		}
	}

	var all []string
	group := ""
	for _, item := range p.Report.GetItems() {
		it := item
		if it.GetGroup() != group {
			if group != "" {
				body = append(body, kit.Hairline(t, 1))
			}
			group = it.GetGroup()
			body = append(body, component.Text(group, style.Style{FG: t.FGHighlight, Attrs: style.Bold}))
		}
		var acts []element.Node
		if it.GetRepairs() && len(it.GetFiles()) > 0 && !snap.Busy {
			for _, f := range it.GetFiles() {
				if !slices.Contains(all, f) {
					all = append(all, f)
				}
			}
			acts = append(acts, kit.SecondaryBtn("path-repair-"+it.GetKey(), "Repair", style.Primary, func() { setPending(it.GetFiles()) }))
		}
		switch {
		case it.GetKey() == "other":
			lines := []element.Node{
				kit.StatusDot(dotFor(it.GetState()), t.FGHighlight, it.GetTitle()),
				component.Text("PATH resolves to a different binary than this icebath.", style.Style{FG: t.FG, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}),
				component.Text("On PATH: "+it.GetValue(), style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}),
			}
			if programPath != "" {
				lines = append(lines, component.Text("This icebath: "+programPath, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
			}
			if fix := strings.TrimSpace(it.GetFix()); fix != "" {
				lines = append(lines, component.Text("Fix: "+fix, style.Style{FG: t.FGDisabled, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
			}
			leftCol := component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, lines...)
			if len(acts) > 0 {
				body = append(body, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
					leftCol,
					component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...),
				))
			} else {
				body = append(body, leftCol)
			}
		case it.GetKey() == "link" && it.GetState() == "warn":
			summary := it.GetDetail()
			if strings.Contains(summary, "not a link") {
				summary = "A separate file exists here instead of a symlink to this icebath."
			}
			lines := []element.Node{
				kit.StatusDot(dotFor(it.GetState()), t.FGHighlight, it.GetTitle()),
				component.Text(summary, style.Style{FG: t.FG, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}),
				component.Text("Path: "+it.GetValue(), style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}),
			}
			if fix := strings.TrimSpace(it.GetFix()); fix != "" {
				lines = append(lines, component.Text("Fix: "+fix, style.Style{FG: t.FGDisabled, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
			}
			leftCol := component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0}, lines...)
			if len(acts) > 0 {
				body = append(body, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
					leftCol,
					component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...),
				))
			} else {
				body = append(body, leftCol)
			}
		default:
			desc := it.GetDetail()
			if it.GetKey() == "program" {
				desc = strings.TrimSuffix(strings.TrimPrefix(desc, "How it was installed: "), ".")
			}
			if it.GetFix() != "" {
				desc = strings.TrimSpace(desc + " Fix: " + it.GetFix())
			}
			body = append(body, kit.DotListRow(t, dotFor(it.GetState()), it.GetTitle(), it.GetValue(), desc, acts...))
		}
	}

	acts := []element.Node{kit.SecondaryBtn("path-close", "Close", style.ToneAuto, p.OnClose)}
	if len(all) > 0 {
		acts = append(acts, kit.PrimaryBtn("path-repair-all", "Repair all", style.Primary, func() { setPending(all) }))
	}
	nodes := []element.Node{
		kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "server-path-dialog",
			Title:    "Shell PATH",
			MaxWidth: 84,
			OnClose:  p.OnClose,
			Actions:  acts,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)),
	}
	if len(pending) > 0 {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "path-repair-confirm",
			Title:        "Repair shell PATH?",
			Message:      "This updates these files on the server host:",
			Detail:       strings.Join(pending, "\n"),
			ConfirmLabel: "Repair",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setPending(nil) },
			OnConfirm: func() {
				files := pending
				setPending(nil)
				repair(files)
			},
		}))
	}
	return component.Col(component.Props{}, nodes...)
})
